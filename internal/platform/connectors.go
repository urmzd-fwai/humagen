package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/address"
	"github.com/urmzd/humagen-sdk/orchestration/connector"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/repoguidance"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/authz"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/egressguard"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/integrations/slack"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/reposettings"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// Clients on a surface.
//
// orchestration's connector registry holds one connector per address scheme, and a
// workspace may have several Slack apps or GitHub installations, as may every
// other workspace in the process. So the platform registers one surface per
// scheme and keeps the clients behind it:
//
//	webhook  →  surface  →  the client whose secret verifies it  →  tag
//	event    →  surface  →  the client that raised the run        →  Slack, GitHub
//
// A surface never decides who a request is from. It offers the request to the
// clients whose identity the request states, and the first whose own secret
// verifies the bytes takes it. The tenant, the client and the agents it may
// reach all come from that client's record, never from the event.

// Peer is one client's connector: a trigger, a sink and an actor behind a
// signature-verifying HTTP handler.
type Peer interface {
	connector.Trigger
	connector.Sink
	connector.Actor
	http.Handler
	Ingesting() bool
	Flush(context.Context) error
}

// Connection binds a connector the embedding program built itself to one
// tenant. It is a client the API does not manage: it may route to any agent in
// its tenant, answers every request on its surface that no managed client's
// secret verified, and verifies that request itself. A program that wants
// several clients on a surface creates them through CreateClient.
type Connection struct {
	Tenant string
	Peer   Peer
}

// surfaceStopper is a peer whose surface has a stop control. The platform
// gives it the way to stop a run, bound to the client that owns the session.
type surfaceStopper interface {
	OnStop(func(ctx context.Context, runID, who string) error)
}

// verifier authenticates a raw request body against its headers.
type verifier interface {
	Verify(header http.Header, body []byte) error
}

// maxWebhookBody bounds a request before anything has verified it. It matches
// orchestration's own bound, which the client's connector applies again.
const maxWebhookBody = 4 << 20

// seat is one client on a surface: its record as it was when the connector was
// built, and the connector.
type seat struct {
	slackPoster slack.API
	client      clients.Client
	peer        Peer
	// verifier is nil for a Connection, which verifies inside its handler.
	verifier verifier
	// files reads source at a commit for the console (GitHubSource). Nil
	// for a surface with no files.
	files sourceReader
	// installed keeps the repositories the client's GitHub App installation
	// covers (github_installed.go). Nil for a client that is no
	// installation, which reads only what it names.
	installed *github.InstalledRepos
	// context reads an issue or pull request for the reads a repository's
	// settings ask for (github_repo_settings.go). Nil for a surface without.
	context github.ContextAPI
	// comments reads an issue's or pull request's latest comments through
	// the client's connector (github_context.go). Nil for a surface without.
	comments commentReader
	// commenter posts the note that tells a GitHub user how to link their
	// account (link_prompts.go). Nil for a surface without.
	commenter commenter
	// repos reads one repository through a token limited to it, for a
	// session's checkout (repo_checkout.go). Nil for a client that is no
	// GitHub App.
	repos repoReader
	// pusher reads a pull request's head and pushes a fix to it
	// (github_push_tool.go). Nil for a client that is no GitHub App.
	pusher github.PullPushAPI
	// guidance is the same GitHub client as the connector, for opted-in repository reads.
	guidance repoguidance.GitHubAPI
	// guard holds the client's writes to its surface to the egress policy
	// (egress_guard.go). Nil for a Connection, and for a client whose API
	// the embedding program supplied: their calls are not the platform's.
	guard *egressguard.Guard

	cancel context.CancelFunc
	done   chan struct{}
	// raised counts the requests this seat's connector raised, so a delivery
	// can say whether it became one (logDelivery).
	raised atomic.Int64
}

// surface is every client of one address scheme, in every tenant. It is the
// one connector orchestration's registry and router see for that scheme.
type surface struct {
	name string
	p    *Platform

	mu sync.RWMutex
	// seats are oldest first, which is the order requests are offered in.
	seats []*seat
	// ctx and publish are set while Ingest runs.
	ctx     context.Context
	publish connector.Publish
	// sources are files read at a commit for GitHubSource.
	sources sourceFiles
}

var (
	_ connector.Trigger = (*surface)(nil)
	_ connector.Sink    = (*surface)(nil)
	_ http.Handler      = (*surface)(nil)
)

func (s *surface) Name() string { return s.name }

// Ingest runs every client's trigger and stamps what each raises. It parks
// until ctx is done, and clients added while it runs start at once.
func (s *surface) Ingest(ctx context.Context, publish connector.Publish) error {
	s.mu.Lock()
	if s.publish != nil {
		s.mu.Unlock()
		return fmt.Errorf("platform: surface %s is already ingesting", s.name)
	}
	s.ctx, s.publish = ctx, publish
	for _, st := range s.seats {
		s.start(st)
	}
	s.mu.Unlock()

	<-ctx.Done()
	s.mu.Lock()
	s.ctx, s.publish = nil, nil
	seats := slices.Clone(s.seats)
	s.mu.Unlock()
	for _, st := range seats {
		st.stop()
	}
	return nil
}

// start runs a seat's trigger. The caller holds s.mu.
func (s *surface) start(st *seat) {
	if s.ctx == nil || st.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	st.cancel, st.done = cancel, make(chan struct{})
	go s.pump(ctx, st, s.publish)
}

func (st *seat) stop() {
	if st.cancel == nil {
		return
	}
	st.cancel()
	<-st.done
}

// pump carries one client's events to the platform, stamped with where they
// came from.
func (s *surface) pump(ctx context.Context, st *seat, publish connector.Publish) {
	defer close(st.done)
	err := st.peer.Ingest(ctx, func(ctx context.Context, e event.Envelope) error {
		st.raised.Add(1)
		// hand gives a GitHub connector only deliveries whose asker may ask,
		// and names that asker on the request (github.WithAsker): the
		// author the check read, who need not be the event's sender.
		var admit githubAdmission
		if login := strings.TrimSpace(wire.Meta(e)[wire.MetaGitHubAsker]); st.client.Surface == clients.GitHub && login != "" {
			admit = githubAdmission{kind: admittedAsker, by: login}
			admit.authorID, _ = strconv.ParseInt(wire.Meta(e)[wire.MetaGitHubAskerID], 10, 64)
			wire.DeleteMeta(&e, wire.MetaGitHubAskerID)
			if s.p.cfg.RequirePrimaryPerson && !s.p.primaryGitHubAsker(st.client.Tenant, admit.authorID) {
				return nil
			}
			// A signed event supplies the sender's ID. It identifies the
			// admitted author only when those logins match.
			if strings.EqualFold(wire.Meta(e)[metaGitHubSender], login) {
				admit.userID, _ = strconv.ParseInt(wire.Meta(e)[wire.MetaGitHubSenderID], 10, 64)
			}
		}
		for _, t := range s.stamp(ctx, st, e, admit) {
			if err := publish(ctx, t); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case err == nil, errors.Is(err, context.Canceled):
	case ctx.Err() == nil:
		s.p.log.Error("platform: client trigger stopped", "surface", s.name, "tenant", st.client.Tenant, "client", st.client.ID, "error", err)
	default:
		s.p.log.Error("platform: client trigger shutdown failed", "surface", s.name, "tenant", st.client.Tenant, "client", st.client.ID, "error", err)
	}
}

// stamp binds an event to the client that raised it. Whatever the connector
// or the payload said about tenant or client is overwritten here, an event
// from another surface is dropped, and an event for an agent the client may
// not route to goes no further.
//
// stamp also files the run: in the channel its Slack channel is bound to, or
// in the client's home, written over whatever the connector said.
//
// A message that named no agent is untagged, and the place it is filed in
// decides who answers it (untaggedFor). With no default there, or an open
// one, it lands (land): on the entry agent, which answers or calls whoever
// fits, and without one on the agents that take it, each with an event of
// its own, so they answer in the same thread side by side, else on the best
// match. It never waits for a person because no agent took it.
//
// The run acts for the person the client's team maps the surface's user to,
// so it is held to what that person may do where it is filed (mayRaise),
// and goes no further when they may not.
//
// On GitHub, admit is why the client took the run (githubAdmission). It is
// written over whatever the tag said, and a run that acts for nobody may
// reach a model only while that reason still holds (githubClientOwns).
func (s *surface) stamp(ctx context.Context, st *seat, tag event.Envelope, admit githubAdmission) []event.Envelope {
	c := st.client
	if wire.Origin(tag) != s.name {
		s.p.log.Warn("platform: dropped an event from another surface", "surface", s.name, "client", c.ID, "event", tag.ID, "origin", wire.Origin(tag))
		return nil
	}
	current, enabled := s.p.currentInstallation(c)
	if !enabled {
		return nil
	}
	from := wire.SurfaceOf(tag)
	kind := from.SlackEvent
	if c.Surface == clients.GitHub {
		kind = from.GitHubEvent
	}
	if !current.AllowsEvent(kind) {
		return nil
	}
	if direction, bound := s.p.bridgeDirection(current, from.SlackChannel); bound && direction != projects.BridgeTwoWay {
		return nil
	}
	c = current
	// A run on a repository follows what the workspace set for it, else
	// its client (github_repo_settings.go).
	var repo, repoKind string
	var repoNumber int
	var repoSet reposettings.Settings
	onRepo := false
	if c.Surface == clients.GitHub {
		if repo, repoKind, repoNumber, onRepo = channelRepository(tag.Channel); onRepo {
			repoSet, _ = s.p.repoSettingsOf(c, repo)
			repoSet.Repository = repo
			c, _ = inRepo(c, repoSet)
		}
	}
	// On Slack who wrote is decided before anything is kept about where
	// they wrote: someone the team maps to nobody, or who writes from
	// another team, leaves nothing behind.
	person := s.p.surfacePerson(c, tag)
	// Someone who asked on an issue or pull request and linked no account is
	// told how to, once there, whoever the client's map says they are.
	if actor := wire.ActorOf(tag); c.Surface == clients.GitHub && onRepo && repoNumber > 0 && !actor.Bot {
		s.promptGitHubLink(st, c, actor.ID, githubAskerID(tag), repo, repoNumber)
	}
	// A GitHub user whose link acts for nobody (its person left, or may not
	// start runs) starts nothing: the link is not read past to the map, and
	// no run starts for nobody in its place.
	if actor := wire.ActorOf(tag); c.Surface == clients.GitHub && !actor.Bot && person == "" {
		if _, found := s.p.githubLinkFound(c.Tenant, githubAskerID(tag)); found {
			s.p.log.Warn("platform: a client's message was refused", "surface", s.name, "tenant", c.Tenant, "client", c.ID, "event", tag.ID, "why", "the asker's linked account acts for nobody")
			return nil
		}
	}
	if c.Surface == clients.Slack {
		why := ""
		switch {
		case !slackTeamOf(c, tag):
			why = "it is not from the client's Slack team"
		case person == "":
			why = "only people who linked their Slack account, or the client maps, ask through Slack"
		}
		if why != "" {
			s.p.log.Warn("platform: a client's message was refused", "surface", s.name, "tenant", c.Tenant, "client", c.ID, "event", tag.ID, "why", why)
			return nil
		}
	}
	resource, hasResource := clientResource(c, tag)
	if hasResource {
		if err := s.p.observeClientResource(c, resource); err != nil {
			s.p.log.Warn("verified resource relation could not be kept", "client", c.ID, "error", err)
			return nil
		}
	}
	project, channel, bound := s.p.filedFor(c.Tenant, c, from.SlackChannel)
	if hasResource && !bound {
		if target, targetChannel, linked := s.p.linkedClientResource(c, resource); linked {
			project, channel, bound = target, targetChannel, true
		}
	}

	if err := s.p.mayRaise(c, person, project, bound); err != nil {
		s.p.log.Warn("platform: a client's message was refused", "surface", s.name, "tenant", c.Tenant, "client", c.ID, "project", project, "person", person, "event", tag.ID, "why", err.Error())
		return nil
	}
	agent := wire.AgentOf(tag)
	// A request that holds the trigger and names no agent asks the default
	// where it is filed; only a reply without it continues with the agent
	// that answered there before.
	triggered := wire.Meta(tag)[wire.MetaTriggered] != ""
	if agent == "" && !triggered {
		if place, err := address.Parse(tag.Channel); err == nil {
			if prior, ok, err := s.p.resolveSurface(c, place); err == nil && ok {
				if run, err := s.p.Runs.Get(c.Tenant, prior.Run); err == nil && run.Client == c.ID {
					agent = run.Agent
				}
			}
		}
	}
	if agent == "" {
		agent = s.p.untaggedFor(c, project, channel, from.SlackChannel)
	}
	type answer struct{ agent, id, picked string }
	who := []answer{{agent: agent, id: tag.ID}}
	if agent == "" || agent == Open {
		landed, err := s.p.landFor(ctx, c, s.p.clientPlace(c, project, channel, from.SlackChannel), wire.TextOf(tag))
		if err != nil {
			s.p.log.Warn("platform: no agent may answer a client's message where its run is filed", "surface", s.name, "tenant", c.Tenant, "client", c.ID, "project", project, "channel", channel, "event", tag.ID, "why", err.Error())
			return nil
		}
		who = who[:0]
		for _, d := range landed {
			id := tag.ID
			if d.Picked != "" {
				id = joinedTagID(tag.ID, d.Agent)
			}
			who = append(who, answer{agent: d.Agent, id: id, picked: d.Picked})
		}
	}
	// What the repository's settings ask to be read is read once, for every
	// agent that answers.
	read := ""
	if onRepo {
		read = repoReads(ctx, st.context, repoSet, repo, repoKind, repoNumber)
	}
	// What the run answers with is chosen once, from what was asked, and
	// saved on its tag, so a retry answers the same way.
	shape := ""
	if c.Surface == clients.GitHub {
		shape = githubShape(tag, c.Triggers())
	}
	var out []event.Envelope
	for _, a := range who {
		if !c.Routes(a.agent) {
			s.p.log.Warn("platform: client may not route to that agent", "surface", s.name, "tenant", c.Tenant, "client", c.ID, "agent", a.agent, "event", a.id)
			continue
		}
		t := wire.Clone(tag)
		t.ID, t.Tenant = a.id, c.Tenant
		wire.SetAgent(&t, a.agent)
		wire.DeleteMeta(&t, wire.MetaTriggered)
		if shape != "" {
			wire.SetShape(&t, shape)
		}
		if read != "" {
			wire.SetText(&t, wire.TextOf(t)+"\n\n"+read)
		}
		wire.SetMeta(&t, runs.MetaClient, c.ID)
		// Where the run is filed is the binding's: the channel a Slack
		// channel is bound to, or else the client's home. What the connector
		// said is overwritten, and runs.ProjectOf believes only this.
		wire.SetMeta(&t, runs.MetaProject, project)
		wire.SetMeta(&t, runs.MetaChannel, channel)
		if a.picked != "" {
			wire.SetMeta(&t, runs.MetaPicked, a.picked)
		} else {
			wire.DeleteMeta(&t, runs.MetaPicked)
		}
		// Who the run acts for is the person the client's team maps the
		// surface's user to, whatever the connector said.
		actor := wire.ActorOf(t)
		actor.User = person
		wire.SetActor(&t, actor)
		admit.stampOn(&t, c.Surface)
		out = append(out, t)
	}
	return out
}

// mayRaise holds a message a client's own connector raised to what the
// person it acts for may do, as the API holds a surface that asks for a
// person (act_as): starting a run for them takes their own runs:write, and
// filing it in a project takes being a member there. What they hold is what
// the workspace's policy grants their subject.
//
// Slack denies by default: a message, a command or a thread reply starts or
// continues a run only for a person the client's team maps, in any channel.
// On GitHub a Slack channel binding means nothing; there someone the
// installation maps to nobody (an asker GitHubAsker allowed) is answered for
// nobody outside a bound place.
func (p *Platform) mayRaise(c clients.Client, person, project string, bound bool) error {
	if person == "" {
		switch {
		case c.Surface == clients.Slack:
			return fmt.Errorf("%w: only people who linked their Slack account, or the client maps, ask through Slack", ErrForbidden)
		case bound:
			return fmt.Errorf("%w: only people who linked their account, or the client maps, ask in a channel bound to a project", ErrForbidden)
		}
		return nil
	}
	who := p.byPolicy(c.Tenant, person)
	if !who.Can(auth.RunsWrite) {
		return fmt.Errorf("%w: %s may not start runs (asking needs %s)", ErrForbidden, p.NameOf(c.Tenant, person), auth.RunsWrite)
	}
	return p.MayFileIn(who, project)
}

// slackTeamOf reports whether a tag a Slack client's connector raised is
// from the client's own team: the delivery's team, and the team the sender
// belongs to where the connector wrote it (wire.MetaSlackSenderTeam, a Slack
// Connect user's own). The connector checks both when the client names a
// team; this holds every peer to it, an embedding program's own included,
// and refuses a client that names no team.
func slackTeamOf(c clients.Client, tag event.Envelope) bool {
	at, err := address.Parse(tag.Channel)
	if err != nil || c.Identity.Team == "" || at.Workspace != c.Identity.Team {
		return false
	}
	sender := wire.Meta(tag)[wire.MetaSlackSenderTeam]
	return sender == "" || sender == c.Identity.Team
}

// byPolicy is a person known only by their subject, such as the one a
// client's own connector maps a Slack user to: the roles the workspace's
// policy grants that subject, and nothing a sign-in would add.
func (p *Platform) byPolicy(tenant, subject string) auth.Principal {
	if p.activeSubject(tenant, subject) == "" {
		return auth.Principal{}
	}
	pol := p.cfg.Policy
	if pol == nil {
		pol = auth.DefaultPolicy()
	}
	return auth.Principal{Subject: subject, Name: subject, Tenant: tenant, Kind: auth.User, Roles: pol.Roles(authz.Identity{Subject: subject, Tenant: tenant})}.WithPolicy(pol)
}

// untaggedFor is who answers a message a client's in-process connector
// raised naming no agent, where its run is filed: in a bound channel the
// bound channel's chain decides, its default then its project's, as for a
// thread there; elsewhere the client's default comes first (placeIn). "" is
// no default anywhere.
func (p *Platform) untaggedFor(c clients.Client, project, channel, slackChannel string) string {
	return p.DefaultAt(c.Tenant, p.clientPlace(c, project, channel, slackChannel)).Agent
}

// clientPlace is where a client's in-process connector files a message, for
// deciding who answers it: the project and channel, with the client's own
// default nearer than the channel's outside a bound Slack channel.
func (p *Platform) clientPlace(c clients.Client, project, channel, slackChannel string) Place {
	clientDefault := c.DefaultAgent
	if c.Surface == clients.Slack && slackChannel != "" {
		if _, bound := p.Projects.BoundTo(c.Tenant, c.ID, slackChannel); bound {
			clientDefault = ""
		}
	}
	return p.placeIn(c.Tenant, threads.Thread{Project: project, Channel: channel}, clientDefault)
}

// filedFor is where a client's in-process connector files a run: the
// channel its Slack channel is bound to, or the client's home. bound says
// which.
func (p *Platform) filedFor(tenant string, c clients.Client, slackChannel string) (project, channel string, bound bool) {
	if c.Surface == clients.Slack && slackChannel != "" {
		if ch, ok := p.Projects.BoundTo(tenant, c.ID, slackChannel); ok {
			return ch.Project, ch.Name, true
		}
	}
	h := c.HomeOf()
	return h.Project, h.Channel, false
}

// seat returns a tenant's enabled client by id, or nil.
func (s *surface) seat(tenant, id string) *seat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, st := range s.seats {
		if st.client.Tenant == tenant && st.client.ID == id {
			return st
		}
	}
	return nil
}

func (s *surface) all() []*seat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.seats)
}

// put seats a client, in place of the one with its id if there is one. The
// old connector is stopped and flushed before the new one is offered anything.
func (s *surface) put(st *seat) {
	s.mu.Lock()
	var old *seat
	i := slices.IndexFunc(s.seats, func(x *seat) bool {
		return x.client.Tenant == st.client.Tenant && x.client.ID == st.client.ID
	})
	if i >= 0 {
		old = s.seats[i]
		s.seats = slices.Delete(s.seats, i, i+1)
	}
	s.mu.Unlock()
	s.retire(old)

	s.mu.Lock()
	// Oldest first, so a replaced client keeps its place in the order.
	at := len(s.seats)
	for j, x := range s.seats {
		if x.client.CreatedAt.After(st.client.CreatedAt) {
			at = j
			break
		}
	}
	s.seats = slices.Insert(s.seats, at, st)
	s.start(st)
	running := s.ctx != nil
	s.mu.Unlock()

	// A webhook that arrives right after a client is created should find it
	// ready rather than be told to retry.
	for deadline := time.Now().Add(time.Second); running && !st.peer.Ingesting() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}

// remove unseats a client.
func (s *surface) remove(tenant, id string) {
	s.mu.Lock()
	var old *seat
	i := slices.IndexFunc(s.seats, func(x *seat) bool { return x.client.Tenant == tenant && x.client.ID == id })
	if i >= 0 {
		old = s.seats[i]
		s.seats = slices.Delete(s.seats, i, i+1)
	}
	s.mu.Unlock()
	s.retire(old)
}

func (s *surface) retire(st *seat) {
	if st == nil {
		return
	}
	st.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := st.flush(ctx); err != nil {
		s.p.log.Warn("platform: client flush", "surface", s.name, "tenant", st.client.Tenant, "client", st.client.ID, "error", err)
	}
}

// claim reads what a request says about who it is for, before anything has
// verified it. It only narrows which clients are offered the request: a claim
// that names the wrong client is offered to that client and fails its secret.
func (s *surface) claim(r *http.Request, body []byte) clients.Claim {
	var c clients.Claim
	if s.name == string(clients.Slack) {
		if strings.HasSuffix(r.URL.Path, "/commands") {
			form, err := url.ParseQuery(string(body))
			if err == nil {
				c.Team, c.AppID = form.Get("team_id"), form.Get("api_app_id")
			}
			return c
		}
		var env struct {
			Team string `json:"team_id"`
			App  string `json:"api_app_id"`
		}
		if json.Unmarshal(body, &env) == nil {
			c.Team, c.AppID = env.Team, env.App
		}
		return c
	}
	if r.Header.Get("X-GitHub-Hook-Installation-Target-Type") == "integration" {
		c.AppID = r.Header.Get("X-GitHub-Hook-Installation-Target-ID")
	}
	var hook struct {
		Installation *struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Repository *struct {
			Owner struct {
				Login string `json:"login"`
			} `json:"owner"`
		} `json:"repository"`
	}
	if json.Unmarshal(body, &hook) == nil {
		if hook.Installation != nil && hook.Installation.ID != 0 {
			c.Installation = strconv.FormatInt(hook.Installation.ID, 10)
		}
		if hook.Repository != nil {
			c.Owner = hook.Repository.Owner.Login
		}
	}
	return c
}

// ServeHTTP gives a webhook to the client it is for.
//
// The request is offered, oldest first, to every client whose identity it
// states, and goes to the first whose secret verifies the exact bytes. A
// request no client claims is a 404, so an unknown client, a disabled one and
// a surface with no clients at all look the same. A request that clients claim
// and none can verify is a 401.
func (s *surface) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.route(w, r, body, true)
}

// route offers a verified-size request to the clients it claims. A request
// no seat claims may be for a client another replica just created: when
// refresh is set, this replica reads the clients' change count, seats what
// changed, and offers the request once more.
func (s *surface) route(w http.ResponseWriter, r *http.Request, body []byte, refresh bool) {
	claim := s.claim(r, body)
	var unmanaged *seat
	offered := 0
	for _, st := range s.all() {
		if !st.client.Claims(claim) {
			continue
		}
		offered++
		if st.verifier == nil {
			if unmanaged == nil {
				unmanaged = st
			}
			continue
		}
		if st.verifier.Verify(r.Header, body) == nil {
			s.hand(st, w, r, body)
			return
		}
	}
	switch {
	case unmanaged != nil:
		s.hand(unmanaged, w, r, body)
	case offered == 0 && refresh && s.p.refreshClients(true):
		s.route(w, r, body, false)
	case offered == 0:
		s.logIgnored(r, body, nil, http.StatusNotFound, fmt.Sprintf("no client claims it (app %q, installation %q, account %q)", claim.AppID, claim.Installation, claim.Owner))
		http.NotFound(w, r)
	default:
		s.logIgnored(r, body, nil, http.StatusUnauthorized, fmt.Sprintf("its signature matches the secret of none of the %d clients that claim it", offered))
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}
}

// automationChannel is where an automation's run answers: the pull request or
// issue that triggered it. An event with neither has no thread, and its answer
// stays in its session.
func automationChannel(rule clients.GitHubAutomation, kind string, body []byte) string {
	if thread, ok := clients.AutomationThread(kind, body); ok {
		return "github://" + rule.Repository + "/" + thread
	}
	return ""
}

// autoReviewTag asks the connection's default agent to review a pull request
// at one commit: the commits after from, or the whole pull request when from
// is empty. Its id names the commit, so the pull request opening and a
// redelivery of it start one review, and each push starts its own. The text
// holds only identifiers: the reviewer reads the pull request with its tools.
func autoReviewTag(c clients.Client, kind string, req clients.AutoReviewRequest, from string) event.Envelope {
	owner, repo, _ := strings.Cut(req.Repository, "/")
	number := strconv.Itoa(req.Number)
	channel := address.Address{Connector: "github", Workspace: owner, Path: []string{repo, "pull", number}}.WithParam("head_sha", req.SHA)
	return wire.NewEvent(wire.Raise{
		ID:     "autoreview/" + url.PathEscape(c.ID) + "/" + url.PathEscape(strings.ToLower(req.Repository)) + "/" + number + "/" + req.SHA,
		Tenant: c.Tenant, Origin: "github", Agent: c.DefaultAgent,
		Channel: channel.String(),
		Text:    autoReviewText(req, from),
		At:      time.Now().UTC(),
		Context: autoReviewContext(kind, owner, repo, req.Author, req.AuthorID),
	})
}

// autoReviewContext is what an automatic review's tag says of where it came
// from, with the pull request's author when the payload named one.
func autoReviewContext(kind, owner, repo, author string, authorID int64) map[string]string {
	m := map[string]string{wire.MetaGitHubEvent: kind, wire.MetaGitHubOwner: owner, wire.MetaGitHubRepo: repo, wire.MetaAnswerShape: wire.ShapeReview}
	if author != "" {
		m[wire.MetaGitHubAuthor] = author
	}
	if authorID > 0 {
		m[wire.MetaGitHubAuthorID] = strconv.FormatInt(authorID, 10)
	}
	return m
}

func autoReviewText(req clients.AutoReviewRequest, from string) string {
	number := strconv.Itoa(req.Number)
	if from == "" {
		return "Review pull request #" + number + " in " + req.Repository + " at commit " + req.SHA + "."
	}
	return "Review the commits pushed to pull request #" + number + " in " + req.Repository + " after " + from + ", up to " + req.SHA + ". Earlier commits were reviewed already."
}

// approvalDismisser is a peer that dismisses the app's approvals of a pull
// request's earlier heads (the GitHub connector).
type approvalDismisser interface {
	DismissApprovalsBefore(ctx context.Context, owner, repo string, number int, head string)
}

// approvalDismissTimeout bounds the dismissal of stale approvals after a
// push.
const approvalDismissTimeout = 30 * time.Second

// dismissApprovalsBefore dismisses, in the background, the app's approvals
// of repo's pull request number on any commit but head.
func (s *surface) dismissApprovalsBefore(st *seat, repo string, number int, head string) {
	d, ok := st.peer.(approvalDismisser)
	owner, name, split := strings.Cut(repo, "/")
	if !ok || !split {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), approvalDismissTimeout)
		defer cancel()
		d.DismissApprovalsBefore(ctx, owner, name, number, head)
	}()
}

// hand passes a request to one client's connector, which verifies it again
// with the same secret before it parses anything.
func (s *surface) hand(st *seat, w http.ResponseWriter, r *http.Request, body []byte) {
	// refused is why someone who may not ask an agent wrote this delivery.
	refused := ""
	// asker is who a GitHub delivery the connector reads was admitted for.
	asker := ""
	// started counts the runs event rules and automatic review start here,
	// beside what the connector raises, for the delivery's log line.
	var started int64
	if st.verifier != nil {
		current, enabled := s.p.currentInstallation(st.client)
		if !enabled {
			s.logIgnored(r, body, &current, http.StatusNotFound, "its client is disabled")
			http.NotFound(w, r)
			return
		}
		if event := webhookEvent(current.Surface, r, body); event != "" && !current.AllowsEvent(event) {
			s.logIgnored(r, body, &current, http.StatusOK, "its client's capabilities do not take "+event)
			w.WriteHeader(http.StatusOK)
			return
		}
		if current.Surface == clients.GitHub {
			kind := r.Header.Get("X-GitHub-Event")
			// A push to a pull request makes the app's approvals of an
			// earlier head stale, whoever pushed: they are dismissed beside
			// the delivery, which never waits on them.
			if repo, number, head, ok := current.PullPushed(kind, body); ok {
				s.dismissApprovalsBefore(st, repo, number, head)
			}
			// Only people who may ask are acted on (GitHubAskerResolved: write
			// access, a linked account or the people map). A comment, a
			// review or a pull request from anyone else starts nothing at
			// all. Only outside primary sign-in can an issue from them meet the client's rules,
			// which are written to read issues, but asks no agent.
			login, allowed, why := s.p.githubAsker(current, kind, body)
			if !allowed {
				if kind != "issues" || s.p.cfg.RequirePrimaryPerson {
					s.logIgnored(r, body, &current, http.StatusOK, why)
					w.WriteHeader(http.StatusOK)
					return
				}
				refused = why
			} else {
				asker = login
				if login != "" && s.p.cfg.RequirePrimaryPerson {
					r = r.WithContext(context.WithValue(r.Context(), wire.GitHubAskerIDKey{}, clients.GitHubAskerID(kind, body)))
				}
			}
			// Automatic review follows the repository's settings, else the
			// client's switch; a repository whose settings cannot be read is
			// not reviewed.
			repo := webhookRepository(body)
			repoSet, repoRead := s.p.repoSettingsOf(current, repo)
			repoSet.Repository = repo
			inRepoClient, review := inRepo(current, repoSet)
			delivery := r.Header.Get("X-GitHub-Delivery")
			if delivery != "" && len(delivery) <= 128 {
				for _, rule := range current.MatchAutomations(kind, body) {
					eventID := delivery
					admission := githubAdmission{kind: admittedAutomation, by: rule.Name, repo: rule.Repository}
					if kind == "workflow_run" {
						eventID = s.p.workflowAdmission(current, body, &admission)
						if eventID == "" {
							continue
						}
					}
					tag := wire.NewEvent(wire.Raise{
						ID:     "automation/" + url.PathEscape(current.ID) + "/" + url.PathEscape(eventID) + "/" + url.PathEscape(rule.Name),
						Tenant: current.Tenant, Origin: "github", Agent: rule.Agent,
						Channel: automationChannel(rule, kind, body),
						Text:    rule.Instructions + "\n\nRepository: " + rule.Repository + "\nEvent: " + kind + clients.AutomationContext(body),
						At:      time.Now().UTC(),
						Context: map[string]string{wire.MetaGitHubEvent: kind, wire.MetaGitHubOwner: strings.SplitN(rule.Repository, "/", 2)[0], wire.MetaGitHubRepo: strings.SplitN(rule.Repository, "/", 2)[1], wire.MetaAnswerShape: rule.AnswerShape()},
					})
					for _, raised := range s.stamp(r.Context(), st, tag, admission) {
						if _, err := s.p.Invoke(r.Context(), raised); err != nil {
							http.Error(w, "automation admission failed", http.StatusServiceUnavailable)
							return
						}
						started++
					}
				}
				if repo, number, ok := current.MentionOnPullRequest(kind, body); ok {
					by, _, _ := s.p.githubAsker(current, kind, body)
					if err := s.p.resumeAutoReview(current, repo, number, by, clients.GitHubAskerID(kind, body)); err != nil {
						http.Error(w, "automatic review could not resume", http.StatusServiceUnavailable)
						return
					}
				}
				// A reviewer from the store that the workspace has not
				// installed reviews nothing; the delivery is still taken.
				req, ok := inRepoClient.MatchAutoReview(kind, body)
				if ok && (!repoRead || req.Push && !review.Pushes || !req.Push && !review.Opened) {
					ok = false
				}
				if ok {
					if why := s.p.NotInstalled(r.Context(), current.Tenant, inRepoClient.DefaultAgent); why != "" {
						s.p.log.Info("platform: automatic review skipped", "tenant", current.Tenant, "client", current.ID, "repository", req.Repository, "pull", req.Number, "why", why)
						ok = false
					}
				}
				if ok {
					from, review, paused, err := s.p.planAutoReview(current, req)
					if err != nil {
						http.Error(w, "automatic review could not be planned", http.StatusServiceUnavailable)
						return
					}
					if paused {
						s.p.log.Info("automatic review paused", "client", current.ID, "repository", req.Repository, "pull", req.Number, "pushes", AutoReviewPushes)
					}
					if review {
						for _, raised := range s.stamp(r.Context(), st, autoReviewTag(inRepoClient, kind, req, from), githubAdmission{kind: admittedAutoReview, repo: req.Repository}) {
							if _, err := s.p.Invoke(r.Context(), raised); err != nil {
								http.Error(w, "automatic review admission failed", http.StatusServiceUnavailable)
								return
							}
							started++
						}
					}
				}
			}
		}
	}
	if st.client.Surface == clients.GitHub && r.Header.Get("X-GitHub-Event") == "workflow_run" {
		s.logDelivery(r, body, st.client, http.StatusOK, started)
		w.WriteHeader(http.StatusOK)
		return
	}
	if refused != "" {
		s.logIgnored(r, body, &st.client, http.StatusOK, refused)
		w.WriteHeader(http.StatusOK)
		return
	}
	r = r.Clone(github.WithAsker(r.Context(), asker))
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	before := st.raised.Load()
	rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	st.peer.ServeHTTP(rec, r)
	s.logDelivery(r, body, st.client, rec.status, st.raised.Load()-before+started)
}

// Deliver gives a run's event to the client that carries it.
func (s *surface) Deliver(ctx context.Context, to address.Address, e event.Envelope) error {
	st, err := s.carrierOrRefresh(to, e)
	if err != nil {
		return err
	}

	current, enabled := s.p.currentInstallation(st.client)
	if !enabled || !current.AllowsOutcomes() {
		return nil
	}

	if current.Surface == clients.GitHub {
		run, err := s.p.Runs.Get(e.Tenant, e.Run)
		if err == nil && s.p.RunRequiresReviewedSummary(ctx, run, s.p.RunPlace(e.Tenant, run).Project) {
			return nil
		}
	}
	if current.Surface == clients.Slack && len(to.Path) > 0 {
		if _, bound := s.p.bridgeDirection(current, to.Path[0]); bound {
			if !wire.IsTerminal(e.Type) && !wire.IsParked(e.Type) {
				return nil
			}
			run, err := s.p.Runs.Get(e.Tenant, e.Run)
			if err != nil || !s.p.bridgeMayDeliver(ctx, current, to.Path[0], "", run) {
				return nil
			}
		}
	}

	e, err = s.p.reviewPublication(ctx, e)
	if err != nil {
		return err
	}
	return st.deliver(ctx, to, e)
}

// carrier picks the client an event goes out through. It is the client that
// raised the run when that client is on this surface. Otherwise it is the one
// client in the run's tenant that serves the address and may route to the
// run's agent. No such client, or more than one, and the event goes nowhere.
func (s *surface) carrier(to address.Address, e event.Envelope) (*seat, error) {
	if e.Tenant == "" {
		return nil, fmt.Errorf("%w: event has no tenant", connector.ErrUndeliverable)
	}
	if id := s.p.clientOf(e.Tenant, e.Run); id != "" {
		if st := s.seat(e.Tenant, id); st != nil {
			return st, nil
		}
		// The run's own client is on this surface and is switched off.
		if c, err := s.p.Clients.Get(e.Tenant, id); err == nil && string(c.Surface) == s.name {
			return nil, fmt.Errorf("%w: client %q is disabled", connector.ErrUndeliverable, id)
		}
	}
	var found *seat
	for _, st := range s.all() {
		c := st.client
		if c.Tenant != e.Tenant || !c.Routes(e.Agent) || (c.Managed != clients.ManagedStatic && !c.Serves(to.Workspace)) {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("%w: more than one %s client serves %s", connector.ErrUndeliverable, s.name, to.Workspace)
		}
		found = st
	}
	if found == nil {
		return nil, fmt.Errorf("%w: no %s client serves %s", connector.ErrUndeliverable, s.name, to.Workspace)
	}
	return found, nil
}

// carrierOrRefresh is carrier, read again once after this replica seats
// what another replica changed, when no seat carried the event.
func (s *surface) carrierOrRefresh(to address.Address, e event.Envelope) (*seat, error) {
	st, err := s.carrier(to, e)
	if err != nil && errors.Is(err, connector.ErrUndeliverable) && s.p.refreshClients(true) {
		return s.carrier(to, e)
	}
	return st, err
}

// actor picks the client whose actions a run gets on this surface: the client
// that raised it, or else the oldest in its tenant that may route to its
// agent.
func (s *surface) actor(tenant, client, agent string) *seat {
	if client != "" {
		if st := s.seat(tenant, client); st != nil {
			return st
		}
	}
	for _, st := range s.all() {
		if st.client.Tenant == tenant && st.client.Routes(agent) {
			return st
		}
	}
	return nil
}

// Webhook serves a surface's signed endpoint. What authorizes a request is a
// client's own secret, independent of browser sessions and of anything in the
// event.
func (p *Platform) Webhook(name string) http.Handler {
	if s, ok := p.surfaces[name]; ok {
		return s
	}
	return http.NotFoundHandler()
}

// IngressHandler exposes only signed integration endpoints, never the console
// or its dev-auth API. Use this listener when forwarding a local trial.
func (p *Platform) IngressHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /connectors/github", p.Webhook("github"))
	mux.Handle("POST /connectors/slack", p.Webhook("slack"))
	mux.Handle("POST /connectors/slack/commands", p.Webhook("slack"))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		seated := 0
		for _, s := range p.surfaces {
			for _, st := range s.all() {
				seated++
				if !st.peer.Ingesting() {
					http.Error(w, "not ready", http.StatusServiceUnavailable)
					return
				}
			}
		}
		if seated == 0 {
			http.Error(w, "no integrations configured", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

// connectorTools gives a turn the actions of its tenant's clients, at most one
// client per surface, and none of another tenant's.
func (p *Platform) connectorTools(req runtime.Request, emit func(event.Action) error) (native.Tools, error) {
	reg := connector.NewRegistry()
	client := p.clientOf(req.Tenant, req.RunID)
	// A run a skill was loaded for acts in its caller's place, routed as
	// its caller was: its reads of that place are its own (use_skill.go).
	// Its record says so; a call's request carries no meta to its tools.
	routes := req.Agent()
	if run, err := p.runRecordOf(req.Tenant, req.RunID); err == nil {
		if l, ok := loadedOf(wire.Meta(run.Tag())); ok {
			req.Source, routes = l.Place, l.Caller
		}
	}
	for _, surface := range clients.Surfaces() {
		st := p.surfaces[string(surface)].actor(req.Tenant, client, routes)
		if st == nil {
			continue
		}
		if err := reg.Register(capabilityActor{p: p, st: st, req: req, routes: routes}); err != nil {
			return nil, err
		}
	}
	return runtime.Connectors(reg)(req, emit)
}

// clientOf is the external client a run was raised by, or "". A run that has
// been admitted and is not recorded yet is known from the admission on the
// process admitting it, and waited for on any other (heard_runs.go), so its
// first events go out through the client that raised it.
func (p *Platform) clientOf(tenant, runID string) string {
	if tenant == "" {
		return ""
	}
	if run, err := p.Runs.Get(tenant, runID); err == nil {
		return run.Client
	}
	if v, ok := p.admitting.Load(runID); ok {
		if a := v.(admitted); a.tenant == tenant {
			return a.client
		}
	}
	if run, err := p.recordHeard(tenant, runID); err == nil {
		return run.Client
	}
	return ""
}

// admitted is what is known of a run between its admission and its record:
// its tenant, the client that raised it, and where it lives, so its first
// event reaches only those who may read it.
type admitted struct {
	person         string
	operationMeta  map[string]string
	actor          event.Actor
	tenant, client string
	origin         string
	place          Place
	// settled is closed once the run's admission is over: its record
	// written, or the run refused (awaitAdmitted).
	settled chan struct{}
}

func (p *Platform) flushConnections(ctx context.Context) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			for name, s := range p.surfaces {
				for _, st := range s.all() {
					// A client whose writes are held (a rate limit, an open
					// circuit, a backoff) is left alone until they resume:
					// this loop is what turned one refused write into one a
					// second.
					if _, held := st.held(); held {
						continue
					}
					// Durable delivery holds a database row lock through the
					// surface request. Bound each flush so a stalled API releases
					// its connection and lets the next client make progress.
					flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					err := st.flush(flushCtx)
					if err == nil {
						err = p.pollSurfaceFeedback(flushCtx, st)
					}
					cancel()
					if err != nil && !errors.Is(err, context.Canceled) {
						p.log.Warn("connector flush", "connector", name, "client", st.client.ID, "error", err)
					}
				}
			}
		}
	}
}

func (p *Platform) workflowAdmission(c clients.Client, body []byte, admission *githubAdmission) string {
	type actor struct {
		ID          int64
		Login, Type string
	}
	var payload struct {
		Workflow struct {
			ID      int64
			Attempt int `json:"run_attempt"`
			Actor   actor
			Trigger actor `json:"triggering_actor"`
		} `json:"workflow_run"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	run := payload.Workflow
	for _, who := range []actor{run.Actor, run.Trigger} {
		if who.Type != "User" || who.Login == "" || who.ID <= 0 || (p.cfg.RequirePrimaryPerson && !p.primaryGitHubAsker(c.Tenant, who.ID)) {
			return ""
		}
		if len(c.GitHub.Askers) > 0 && !slices.ContainsFunc(c.GitHub.Askers, func(user string) bool { return strings.EqualFold(user, who.Login) }) {
			return ""
		}
	}
	admission.authorID, admission.triggerID = run.Actor.ID, run.Trigger.ID
	return fmt.Sprintf("workflow-%d-%d", run.ID, run.Attempt)
}
