package platform

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/address"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen-sdk/orchestration/thread"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// A GitHub issue or pull request has one session, as a Slack thread has
// one: keyed by its address, github://<owner>/<repo>/pull/<n> or
// github://<owner>/<repo>/issues/<n>, with every parameter (the head
// commit, a review thread) left out, and owned by the agent that first
// answered there. That key is the one the runtime already keeps the agent's
// conversation on the issue or pull request under (thread.KeyOf), so the
// session the console lists is the conversation the agent continues, and a
// run from before sessions were filed is bound to the same record.
//
// The session is private to the people who asked in it: each person an
// asker acts for (the person who linked their GitHub user id, else the one
// the client's people map names their login, surfacePerson) is added when
// they ask. GitHub lets them read the repository, which Humagen cannot
// check for anyone else, so nobody else reads it, and an asker who acts for
// nobody adds nobody. It is filed where the run is filed: the project the repository
// is linked to, or else the client's home, as Slack files a thread in a
// channel bound to no project. The session's surface is the client's, so
// what an answer may use is held to what a GitHub thread may show
// (corpusAudienceOf), never the asker's own private conversation.

// githubPlace is the issue or pull request a GitHub run was asked on, from
// the address the connector raised it at, and its surface on the client.
// A synthetic event with only a tenant as its source has no place here.
func githubPlace(tag event.Envelope, client string) (string, threads.Surface, bool) {
	at, err := address.Parse(tag.Source)
	if err != nil || at.Connector != runs.OriginGitHub || len(at.Path) != 3 {
		return "", threads.Surface{}, false
	}
	repo, kind, number := at.Path[0], at.Path[1], at.Path[2]
	if kind != "pull" && kind != "issues" {
		return "", threads.Surface{}, false
	}
	if n, err := strconv.Atoi(number); err != nil || n <= 0 || strconv.Itoa(n) != number {
		return "", threads.Surface{}, false
	}
	place := thread.Surface(at)
	if place != (address.Address{Connector: at.Connector, Workspace: at.Workspace, Path: at.Path}).String() {
		return "", threads.Surface{}, false
	}
	sf := threads.Surface{Client: client, Channel: at.Workspace + "/" + repo, TS: kind + "/" + number}
	if client == "" || sf.Validate() != nil {
		return "", threads.Surface{}, false
	}
	return place, sf, true
}

// githubTitle is a GitHub session's title: the issue's or pull request's
// own, or its reference when the event did not carry it.
func githubTitle(tag event.Envelope, sf threads.Surface) string {
	if title := firstWords(wire.GitHubTitleOf(tag), threads.MaxTitle); title != "" {
		return title
	}
	_, number, _ := strings.Cut(sf.TS, "/")
	return firstWords(sf.Channel+"#"+number, threads.MaxTitle)
}

// fileInGitHubSession files a GitHub run in its issue's or pull request's
// session in the run's project, opening the session on the first run there,
// and adds the person it acts for to the session's people. Another agent
// asked there later answers in the same session with a conversation of its
// own, as an agent a Slack message mentions does. A session that cannot be
// filed leaves the run its own conversation rather than lose it; what is
// delivered to GitHub is the same either way.
//
// Every conversation a GitHub run keeps is its project's (githubKey). The
// place's unlabelled conversation, which may hold another project's, is
// never continued.
//
// A thread named in the tag is never believed: the platform names it here.
func (p *Platform) fileInGitHubSession(ctx context.Context, tag event.Envelope, project, client string) event.Envelope {
	wire.DeleteMeta(&tag, runs.MetaThread)
	// Live automatic reviews have a tenant source and a specific PR channel.
	// Resolve only their filing address. Keep the original event and past runs intact.
	filing := tag
	if wire.Meta(tag)[metaGitHubAdmitted] == admittedAutoReview {
		filing.Source = tag.Channel
	}
	place, sf, ok := githubPlace(filing, client)
	if !ok {
		return tag
	}
	person := personOf(wire.ActorOf(tag))
	th, err := p.githubSession(ctx, tag, project, place, sf, person)
	if err != nil {
		p.log.Warn("platform: a GitHub run is a conversation of its own", "place", place, "client", client, "error", err)
		return tag
	}
	if person != "" && !sessionOf(th, person) {
		pt := threads.Participant{Kind: threads.Person, Name: person, At: p.now()}
		if _, err := p.Threads.Participants(tag.Tenant, th.ID, th.Version, []threads.Participant{pt}, nil, func(threads.Participant) bool { return true }, "github", p.now()); err != nil {
			// The run is still filed: they asked, and may be added on
			// their next mention.
			p.log.Warn("platform: a GitHub asker was not added to the session", "place", place, "session", th.ID, "error", err)
		}
	}
	wire.SetMeta(&tag, runs.MetaThread, th.ID)
	return tag
}

// errGitHubSessionElsewhere reports an issue's or pull request's session
// that another client on the same repository opened. Each client's runs
// keep to their own surface, so the run stays its own conversation, as it
// was before sessions.
var errGitHubSessionElsewhere = errors.New("another client on this repository holds its session")

// githubRole is which of a GitHub run's conversations a key is for.
type githubRole int

const (
	// githubOwner is a place's session in a project: its transcript.
	githubOwner githubRole = iota
	// githubOwn is the conversation an agent other than the session's
	// owner, or any agent once the session was handed off, keeps there.
	githubOwn
	// githubUnfiled is the conversation of a run filed in no session. It
	// is the key the project's session would have for the run's agent, so
	// a later session there continues it.
	githubUnfiled
)

// githubKey is the key of a GitHub run's conversation: its place (the
// address of its issue or pull request, or of what else it was asked on),
// its agent, and the run's project, labelled for role. It is the one
// constructor of a GitHub run's keys, so no conversation a GitHub run opens
// or continues names no project.
func githubKey(tenant, place, agent, project string, role githubRole) session.Key {
	label := githubHomeLabel(project)
	if role == githubOwn {
		label += "/own"
	}
	return session.Key{Tenant: tenant, Parent: place, Agent: agent, Label: label}.Normalize()
}

// githubHomeLabel is the label of a GitHub run's conversation in project.
func githubHomeLabel(project string) string {
	if project == projects.Root {
		return githubHomePrefix + projects.RootAddress
	}
	return githubHomePrefix + project
}

const githubHomePrefix = "home:"

// githubRunConversation is the conversation a GitHub root run is accepted
// into: the session th it is filed in, with record rec, when the run is
// that session's transcript (its owner's, keyed for the run's project
// exactly); else its own conversation there; and with no session, its
// place's conversation in its project. Every key it gives comes from
// githubKey. ok is false for a run that is not GitHub's, whose conversation
// is chosen as before, and for a GitHub run asked on nothing, whose
// conversation is a one-shot of its own.
func githubRunConversation(tag event.Envelope, th *threads.Thread, rec *session.Record, agent, project string) (key session.Key, transcript, ok bool) {
	if wire.Origin(tag) != runs.OriginGitHub {
		return session.Key{}, false, false
	}
	if th != nil && th.Session != nil && strings.HasPrefix(th.Session.Parent, "github://") {
		owner := githubKey(tag.Tenant, th.Session.Parent, agent, project, githubOwner)
		if rec != nil && rec.Key == owner && wire.Meta(tag)[wire.MetaHandedOff] != "true" {
			return owner, true, true
		}
		return githubKey(tag.Tenant, th.Session.Parent, agent, project, githubOwn), false, true
	}
	at := thread.KeyOf(tag, agent)
	if at.OneShot() {
		return session.Key{}, false, false
	}
	return githubKey(tag.Tenant, at.Surface, at.Agent, project, githubUnfiled), false, true
}

// acceptGitHubConversation accepts a GitHub run into its conversation at
// key (githubRunConversation).
func (p *Platform) acceptGitHubConversation(ctx context.Context, tag event.Envelope, agent string, key session.Key) (runtime.Acceptance, error) {
	rec, err := p.Sessions.Open(ctx, tag.Tenant, session.Open{Parent: key.Parent, Agent: key.Agent, Label: key.Label, Channel: tag.Channel})
	if err != nil {
		return runtime.Acceptance{}, err
	}
	return p.rt.AcceptOwnSession(ctx, tag, agent, rec)
}

// githubSession is the session of an issue or pull request in project
// (githubSessionAt), opened when there is none. Its owner is the agent
// that owns the session the surface finds now, so every project's session
// of a place has one key to look up by; a place with none is owned by the
// run's agent. A session the surface finds that is not project's keeps
// what it holds where it is, and the surface finds the new one from then
// on (threads.Rehome).
func (p *Platform) githubSession(ctx context.Context, tag event.Envelope, project, place string, sf threads.Surface, person string) (threads.Thread, error) {
	got, held, ok, found, err := p.githubSessionAt(ctx, tag.Tenant, place, project, sf)
	if err != nil || ok {
		return got, err
	}
	agent := wire.AgentOf(tag)
	if found && held.Session != nil && held.Session.Agent != "" {
		agent = held.Session.Agent
	}
	return p.openGitHubSession(ctx, tag, project, place, sf, agent, person)
}

// githubSessionAt is the place's session in project on surface sf, when
// there is one (ok): the session the surface finds when it is project's,
// else the one at project's key (githubKey) for the agent owning the
// session the surface finds. held is what the surface finds (found).
func (p *Platform) githubSessionAt(ctx context.Context, tenant, place, project string, sf threads.Surface) (got, held threads.Thread, ok, found bool, err error) {
	held, found, err = p.Threads.BySurface(tenant, sf)
	if err != nil || !found {
		return threads.Thread{}, held, false, found, err
	}
	if githubSessionIs(held, project, sf) {
		return held, held, true, true, nil
	}
	if held.Session != nil && held.Session.Agent != "" {
		if th, err := p.threadAtKey(ctx, tenant, githubKey(tenant, place, held.Session.Agent, project, githubOwner)); err == nil && githubSessionIs(th, project, sf) {
			return th, held, true, true, nil
		}
	}
	return threads.Thread{}, held, false, true, nil
}

// githubSessionIs reports whether th is a place's session in project, on
// the surface sf.
func githubSessionIs(th threads.Thread, project string, sf threads.Surface) bool {
	return th.Project == project && th.Session != nil && th.Session.Label == githubHomeLabel(project) && th.Surface != nil && *th.Surface == sf
}

// githubPlaceSession is the session of an issue or pull request a person
// posts to through the API, by its address: the one a GitHub client
// serving its repository keeps in the client's home now (githubSessionAt),
// when who reads it. Only when the place has no session keyed by a project
// at all is a root from before that keying it: the one a client's surface
// still finds, or else the place's root at its unlabelled key for owner
// (one the API itself started), when who reads it. A run posted there is
// filed in that root's project.
func (p *Platform) githubPlaceSession(ctx context.Context, who auth.Principal, place, owner string, c *clients.Client) (threads.Thread, error) {
	at, err := address.Parse(place)
	if err != nil || at.Connector != runs.OriginGitHub || len(at.Path) != 3 {
		return threads.Thread{}, threads.ErrNotFound
	}
	var serving []clients.Client
	if c != nil {
		serving = []clients.Client{*c}
	} else if all, err := p.Clients.List(who.Tenant); err == nil {
		for _, cl := range all {
			if cl.Surface == clients.GitHub && cl.Enabled && cl.Serves(at.Workspace) {
				serving = append(serving, cl)
			}
		}
	}
	keyed := false
	var earlier []threads.Thread
	for _, cl := range serving {
		sf := threads.Surface{Client: cl.ID, Channel: at.Workspace + "/" + at.Path[0], TS: at.Path[1] + "/" + at.Path[2]}
		got, held, ok, found, err := p.githubSessionAt(ctx, who.Tenant, place, cl.HomeOf().Project, sf)
		switch {
		case err != nil:
			keyed = true // what cannot be read may be keyed: no earlier root is taken
		case ok:
			if p.SeesSession(who, got.ID) {
				return got, nil
			}
			keyed = true
		case found && held.Session != nil && held.Session.Label != "":
			keyed = true
		case found && held.Session != nil && held.Session.Parent == place:
			earlier = append(earlier, held)
		}
	}
	if keyed {
		return threads.Thread{}, threads.ErrNotFound
	}
	if owner != "" {
		if th, err := p.threadAtKey(ctx, who.Tenant, session.Key{Tenant: who.Tenant, Parent: place, Agent: owner}); err == nil {
			earlier = append(earlier, th)
		}
	}
	for _, th := range earlier {
		if th.Session != nil && th.Session.Label == "" && p.SeesSession(who, th.ID) {
			return th, nil
		}
	}
	return threads.Thread{}, threads.ErrNotFound
}

// openGitHubSession opens the session of an issue or pull request in a
// project, at its key (githubKey), or finds the one another process opened
// at the same time. It takes the surface from a session the surface finds
// under another key (threads.Rehome).
func (p *Platform) openGitHubSession(ctx context.Context, tag event.Envelope, project, place string, sf threads.Surface, agent, person string) (threads.Thread, error) {
	channel := cmp.Or(wire.Meta(tag)[runs.MetaChannel], runs.DefaultChannel)
	ch, err := p.Projects.Channel(tag.Tenant, project, channel)
	if err != nil {
		return threads.Thread{}, err
	}
	if ch.Archived {
		return threads.Thread{}, errors.New("its channel is archived")
	}
	// The record the runtime opens for this conversation: the same key and
	// the same channel, so either may open it first.
	key := githubKey(tag.Tenant, place, agent, project, githubOwner)
	rec, err := p.Sessions.Open(ctx, tag.Tenant, session.Open{Parent: key.Parent, Agent: key.Agent, Label: key.Label, Channel: tag.Channel})
	if err != nil {
		return threads.Thread{}, err
	}
	th := threads.Thread{
		ID: rec.ID, Project: project, Channel: ch.Name, Title: githubTitle(tag, sf), Visibility: threads.Private,
		CreatedBy: person, Default: agent, Agents: []string{agent}, Surface: &sf,
		Session: &threads.SessionIdentity{Agent: agent, Parent: rec.Key.Parent, Label: rec.Key.Label,
			Automated: wire.Meta(tag)[metaGitHubAdmitted] == admittedAutoReview || wire.Meta(tag)[metaGitHubAdmitted] == admittedAutomation},
	}
	created, err := p.Threads.Rehome(tag.Tenant, th, p.now())
	if !errors.Is(err, threads.ErrExists) {
		return created, err
	}
	// Another process filed the run on this surface first: it is the
	// session, when it is the run's project's. Otherwise the record's thread
	// is another client's.
	if got, found, err := p.Threads.BySurface(tag.Tenant, sf); err != nil || found && githubSessionIs(got, project, sf) {
		return got, err
	}
	if got, err := p.Threads.Get(tag.Tenant, rec.ID); err == nil && githubSessionIs(got, project, sf) {
		return got, nil
	}
	return threads.Thread{}, errGitHubSessionElsewhere
}

// errGitHubSessionSince reports a place whose surface found a session, or
// whose past session's id holds one, by the time the backfill opened it.
var errGitHubSessionSince = errors.New("its session was opened since it was read")

// openPastGitHubSession opens the session the backfill files a place's
// past runs in: at the place's key from before sessions were keyed by
// project, which those runs' conversation is at, owned by agent. It never
// gives a session under another key: one the surface found by the time it
// is opened (a mention's, keyed by its project) is errGitHubSessionSince.
func (p *Platform) openPastGitHubSession(ctx context.Context, tag event.Envelope, project, place string, sf threads.Surface, agent, person string) (threads.Thread, error) {
	channel := cmp.Or(wire.Meta(tag)[runs.MetaChannel], runs.DefaultChannel)
	ch, err := p.Projects.Channel(tag.Tenant, project, channel)
	if err != nil {
		return threads.Thread{}, err
	}
	if ch.Archived {
		return threads.Thread{}, errors.New("its channel is archived")
	}
	rec, err := p.Sessions.Open(ctx, tag.Tenant, session.Open{Parent: place, Agent: agent, Channel: tag.Channel})
	if err != nil {
		return threads.Thread{}, err
	}
	th := threads.Thread{
		ID: rec.ID, Project: project, Channel: ch.Name, Title: githubTitle(tag, sf), Visibility: threads.Private,
		CreatedBy: person, Default: agent, Agents: []string{agent}, Surface: &sf,
		Session: &threads.SessionIdentity{Agent: agent, Parent: rec.Key.Parent, Label: rec.Key.Label},
	}
	created, err := p.Threads.Create(tag.Tenant, th, p.now())
	if !errors.Is(err, threads.ErrExists) {
		return created, err
	}
	if got, err := p.Threads.Get(tag.Tenant, rec.ID); err == nil && got.Session != nil && got.Session.Label == "" && got.Surface != nil && *got.Surface == sf {
		if held, found, err := p.Threads.BySurface(tag.Tenant, sf); err == nil && found && held.ID == got.ID {
			return got, nil
		}
	}
	return threads.Thread{}, errGitHubSessionSince
}

// githubSessionOf is the GitHub session a thread belongs to: the thread
// itself, or the root of the session it is a child of.
func (p *Platform) githubSessionOf(tenant, id string) (threads.Thread, bool) {
	for range 64 {
		th, err := p.Threads.Get(tenant, id)
		if err != nil || th.Session == nil {
			return threads.Thread{}, false
		}
		if threads.SessionParent(th.Session.Parent) {
			id = th.Session.Parent
			continue
		}
		return th, th.Surface != nil && strings.HasPrefix(th.Session.Parent, "github://")
	}
	return threads.Thread{}, false
}

// onItsGitHubSession reports that a run belongs to a tree a GitHub client
// raised and is in that client's session of the issue or pull request, or
// a child session of it: the root run, or an agent it called. Its
// conversation is the one on GitHub, so what it posts or does there is
// held to the rules it was held to before GitHub runs were filed, not to a
// private conversation's: the session is private only so that Humagen
// shows it to nobody who did not ask there. A person's reply posted in
// the console is not such a run.
func (p *Platform) onItsGitHubSession(run runs.Run) bool {
	root := run
	if run.Parent != "" {
		top, err := p.Runs.Get(run.Tenant, run.Root)
		if err != nil {
			return false
		}
		root = top
	}
	if root.Origin != runs.OriginGitHub || root.Client == "" || run.Client != root.Client {
		return false
	}
	th, ok := p.githubSessionOf(run.Tenant, run.Thread)
	return ok && th.ID == root.Thread && th.Surface.Client == root.Client
}

// publishesPrivately reports that a run is in a conversation only its
// participants read, and not one on GitHub that it answers on GitHub.
func (p *Platform) publishesPrivately(run runs.Run) bool {
	return p.privateThread(run.Tenant, run.Thread) && !p.onItsGitHubSession(run)
}
