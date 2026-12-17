package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/address"
	"github.com/urmzd/humagen-sdk/orchestration/connectors"
	ghtransport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/connectors/mention"
	slacktransport "github.com/urmzd/humagen-sdk/orchestration/connectors/slack"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/signature"

	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/internal/repoguidance"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/integrations/slack"
	"github.com/urmzd/humagen/pkg/policy"
)

// ClientInput is a client as someone writes it: the record, and the two
// secrets. A secret left empty on an update keeps what is already there.
type ClientInput struct {
	clients.Client
	Token         clients.SecretInput
	SigningSecret clients.SecretInput
	// Set only by verified native installation callbacks, never decoded from JSON.
	nativeSlack  bool
	nativeGitHub bool
	// Set only by ApplySlackApp, for the app a Platform document has the
	// server start.
	slackApp bool
}

// ClientCaps is how many clients a tenant may have: the defaults, or what its
// own policy says.
func (p *Platform) ClientCaps(tenant string) (clients.Caps, error) {
	caps := clients.DefaultCaps()
	pols, err := p.Policies.For(tenant, nil, "", "")
	if err != nil {
		return clients.Caps{}, err
	}
	for _, pol := range pols {
		if pol.MaxClients > 0 {
			caps.Max = pol.MaxClients
		}
		if pol.MaxClientsPerSurface > 0 {
			caps.MaxPerSurface = pol.MaxClientsPerSurface
		}
	}
	return caps, nil
}

// CreateClient adds a client to a tenant and starts answering through it.
//
// The connector is built before the record is kept, so a client whose options
// its surface would refuse, or whose secrets cannot be found, is never stored.
func (p *Platform) CreateClient(_ context.Context, tenant, by string, in ClientInput) (clients.Client, error) {
	p.clientsMu.Lock()
	defer p.clientsMu.Unlock()
	return p.create(tenant, by, in)
}

// create is CreateClient, with clientsMu held.
func (p *Platform) create(tenant, by string, in ClientInput) (clients.Client, error) {
	c := in.Client
	if c.ID == "" {
		c.ID = clients.Slug(c.Name)
	}
	c.Tenant, c.CreatedBy, c.Version = tenant, by, 0
	if c.Managed == clients.ManagedStatic {
		return clients.Client{}, fmt.Errorf("%w: a static client is not created", clients.ErrInvalid)
	}
	if c.Managed == clients.ManagedInstall && !in.nativeGitHub && !in.nativeSlack {
		return clients.Client{}, clients.ErrManaged
	}
	if (c.Managed == clients.ManagedApp) != in.slackApp {
		return clients.Client{}, clients.ErrManaged
	}
	if err := c.Validate(); err != nil {
		return clients.Client{}, err
	}
	if err := p.checkHome(tenant, c); err != nil {
		return clients.Client{}, err
	}
	if s := p.surfaces[string(c.Surface)]; s.seat(tenant, c.ID) != nil {
		return clients.Client{}, fmt.Errorf("%w: %q", clients.ErrExists, c.ID)
	}
	st, err := p.connect(&c, clients.Credentials{}, in)
	if err != nil {
		return clients.Client{}, err
	}
	caps, err := p.ClientCaps(tenant)
	if err != nil {
		return clients.Client{}, err
	}
	saved, err := p.Clients.Create(tenant, c, caps, p.now())
	if err != nil {
		return clients.Client{}, err
	}
	if err := p.keep(saved, in); err != nil {
		// A client whose secrets were not kept would not verify a request
		// after a restart, so it is not created at all.
		_ = p.secrets.Drop(tenant, saved.ID)
		if derr := p.Clients.Delete(tenant, saved.ID); derr != nil {
			p.log.Error("platform: a client whose secrets were not kept could not be removed", "tenant", tenant, "client", saved.ID, "error", derr)
		}
		return clients.Client{}, err
	}
	p.seat(saved, st)
	p.touchClients()
	p.log.Info("platform: client created", "tenant", tenant, "client", saved.ID, "surface", saved.Surface, "by", by)
	return saved, nil
}

// UpdateClient replaces a client's record and rebuilds its connector. The
// run's message handle and accumulated answer survive in DeliveryState. A
// Slack session's local stop tracking is rebuilt by subsequent events.
func (p *Platform) UpdateClient(_ context.Context, tenant, id, by string, in ClientInput) (clients.Client, error) {
	p.clientsMu.Lock()
	defer p.clientsMu.Unlock()

	old, err := p.Clients.Get(tenant, id)
	if err != nil {
		return clients.Client{}, err
	}
	if old.Managed != "" && old.Managed != clients.ManagedInstall && old.Managed != clients.ManagedApp {
		return clients.Client{}, clients.ErrManaged
	}
	c := in.Client
	c.ID, c.Tenant, c.Managed = id, tenant, ""
	if old.Managed == clients.ManagedApp {
		if !in.Token.Empty() || !in.SigningSecret.Empty() {
			return clients.Client{}, clients.ErrManaged
		}
		c = slackAppKeeps(old, c)
	}
	if old.Managed == clients.ManagedInstall {
		if !in.Token.Empty() || !in.SigningSecret.Empty() {
			return clients.Client{}, clients.ErrManaged
		}
		c.Identity, c.Surface, c.Managed = old.Identity, old.Surface, old.Managed
	}
	return p.replace(old, c, by, in)
}

// ApplyClient makes the client a Platform document declares what the document
// says: created when there is none, and replaced when the one an earlier start
// kept differs, so a field added to the document takes effect at the next
// start. An unchanged record keeps its version and its connector. The record
// is marked ManagedFile and its secrets are references, as the file gives
// them. A client of that id the file does not manage is left as it is and
// answers ErrExists.
func (p *Platform) ApplyClient(_ context.Context, tenant, by string, in ClientInput) (clients.Client, error) {
	if in.Token.Ref == "" || in.SigningSecret.Ref == "" || in.Token.Value != "" || in.SigningSecret.Value != "" {
		return clients.Client{}, fmt.Errorf("%w: a client the file declares names its secrets by reference", clients.ErrInvalid)
	}
	p.clientsMu.Lock()
	defer p.clientsMu.Unlock()

	in.Managed = clients.ManagedFile
	if in.ID == "" {
		in.ID = clients.Slug(in.Name)
	}
	old, err := p.Clients.Get(tenant, in.ID)
	if errors.Is(err, clients.ErrNotFound) {
		return p.create(tenant, by, in)
	}
	if err != nil {
		return clients.Client{}, err
	}
	if old.Managed != clients.ManagedFile {
		return clients.Client{}, fmt.Errorf("%w: %q is not the file's", clients.ErrExists, in.ID)
	}
	c := in.Client
	c.Tenant = tenant
	same := c
	same.Credentials = clients.Credentials{
		Token:         clients.SecretRef{Set: true, Ref: in.Token.Ref},
		SigningSecret: clients.SecretRef{Set: true, Ref: in.SigningSecret.Ref},
	}
	same.Version, same.CreatedBy, same.CreatedAt, same.UpdatedAt = old.Version, old.CreatedBy, old.CreatedAt, old.UpdatedAt
	if sameRecord(same, old) {
		return old, nil
	}
	return p.replace(old, c, by, in)
}

// TurnOffClient turns off the client a Platform document declares and turns
// off. The record stays, still the file's, and stops answering. It reads no
// secret, so a section that turns a client off needs nothing else. With no
// client of that id, nothing is made. One already off makes no new version. A
// client of that id the file does not manage is left as it is and answers
// ErrExists.
func (p *Platform) TurnOffClient(_ context.Context, tenant, id, by string) error {
	p.clientsMu.Lock()
	defer p.clientsMu.Unlock()

	old, err := p.Clients.Get(tenant, id)
	switch {
	case errors.Is(err, clients.ErrNotFound):
		return nil
	case err != nil:
		return err
	case old.Managed != clients.ManagedFile:
		return fmt.Errorf("%w: %q is not the file's", clients.ErrExists, id)
	case !old.Enabled:
		return nil
	}
	c := old
	c.Enabled = false
	saved, err := p.Clients.Update(tenant, c, p.now())
	if err != nil {
		return err
	}
	p.seat(saved, nil)
	p.touchClients()
	p.log.Info("platform: client updated", "tenant", tenant, "client", id, "version", saved.Version, "enabled", saved.Enabled, "by", by)
	return nil
}

// connect settles a client's secrets onto its record and builds its
// connector. The Slack app a server starts has neither: it holds no secret
// and nothing reaches it here.
func (p *Platform) connect(c *clients.Client, had clients.Credentials, in ClientInput) (*seat, error) {
	if c.Managed == clients.ManagedApp {
		c.Credentials = clients.Credentials{}
		return nil, nil
	}
	creds, secrets, err := p.credentials(c.Tenant, c.ID, had, in)
	if err != nil {
		return nil, err
	}
	c.Credentials = creds
	return p.dial(*c, secrets)
}

// sameRecord reports two client records that read the same once written.
func sameRecord(a, b clients.Client) bool {
	ja, err := json.Marshal(a)
	if err != nil {
		return false
	}
	jb, err := json.Marshal(b)
	return err == nil && a.Tenant == b.Tenant && bytes.Equal(ja, jb)
}

// replace puts c in the place of old, with clientsMu held: the record, its
// secrets and its connector.
func (p *Platform) replace(old, c clients.Client, by string, in ClientInput) (clients.Client, error) {
	if c.Capabilities == nil {
		c.Capabilities = old.Capabilities
	}
	tenant, id := old.Tenant, old.ID
	if c.Surface == "" {
		c.Surface = old.Surface
	}
	if err := c.Validate(); err != nil {
		return clients.Client{}, err
	}
	if err := p.checkHome(tenant, c); err != nil {
		return clients.Client{}, err
	}
	c.Tenant, c.ID = tenant, id
	st, err := p.connect(&c, old.Credentials, in)
	if err != nil {
		return clients.Client{}, err
	}
	saved, err := p.Clients.Update(tenant, c, p.now())
	if err != nil {
		return clients.Client{}, err
	}
	if err := p.keep(saved, in); err != nil {
		// The record is put back, so it does not name secrets that were
		// not kept. Its connector is left as it was.
		if _, uerr := p.Clients.Update(tenant, old, p.now()); uerr != nil {
			p.log.Error("platform: a client whose secrets were not kept could not be put back", "tenant", tenant, "client", id, "error", uerr)
		}
		return clients.Client{}, err
	}
	p.seat(saved, st)
	p.touchClients()
	p.log.Info("platform: client updated", "tenant", tenant, "client", id, "version", saved.Version, "enabled", saved.Enabled, "by", by)
	return saved, nil
}

// DeleteClient removes a client, its secrets and its limits. Runs it raised
// keep their record of it.
func (p *Platform) DeleteClient(_ context.Context, tenant, id, by string) error {
	p.clientsMu.Lock()
	defer p.clientsMu.Unlock()

	old, err := p.Clients.Get(tenant, id)
	if err != nil {
		return err
	}
	if old.Managed != "" {
		return clients.ErrManaged
	}
	if err := p.Clients.Delete(tenant, id); err != nil {
		return err
	}
	p.surfaces[string(old.Surface)].remove(tenant, id)
	p.touchClients()
	if err := p.secrets.Drop(tenant, id); err != nil {
		return err
	}
	if err := p.RepoSettings.DeleteClient(tenant, id); err != nil {
		return err
	}
	if err := p.Policies.Delete(tenant, policy.Scope{Kind: policy.Client, Name: id}, by, p.now()); err != nil && !errors.Is(err, policy.ErrNotFound) {
		return err
	}
	p.log.Info("platform: client deleted", "tenant", tenant, "client", id, "by", by)
	return nil
}

// errSecretRef refuses a secret reference. It is one message for every
// reason: not a reference, not given to this tenant, given to another, unset
// or empty. Telling them apart would let a caller probe the server's
// environment and what other tenants hold.
var errSecretRef = fmt.Errorf("%w: that secret reference cannot be used by this workspace", clients.ErrInvalid)

// envSecret reads the secret an "env:NAME" reference names, for one tenant.
// The environment is the whole process's, so a name is read only when the
// server's configuration gives that exact name to that tenant. No entry for a
// tenant means it may reference nothing.
func (p *Platform) envSecret(tenant, ref string) (string, bool) {
	name, err := clients.EnvRef(ref)
	if err != nil || tenant == "" || p.cfg.Env == nil || !slices.Contains(p.cfg.SecretRefs[tenant], name) {
		return "", false
	}
	// The same rule as credref's: a value stored with a trailing newline
	// is read without it (mcptools.TrimCredential).
	v, _ := p.cfg.Env(name)
	v = mcptools.TrimCredential(v)
	return v, v != ""
}

// resolved is a client's two secrets, in hand only while its connector is
// being built.
type resolved struct{ token, signing string }

// credentials settles where a client's secrets are and reads them. An empty
// input keeps what the client had.
func (p *Platform) credentials(tenant, id string, had clients.Credentials, in ClientInput) (clients.Credentials, resolved, error) {
	trustedGitHub := in.nativeGitHub
	if !trustedGitHub && p.Clients != nil {
		if held, err := p.Clients.Get(tenant, id); err == nil && held.Managed == clients.ManagedInstall && held.Surface == clients.GitHub && p.cfg.GitHubInstall != nil && held.Identity.AppID == p.cfg.GitHubInstall.AppID {
			trustedGitHub = true
		}
	}
	one := func(name, what string, had clients.SecretRef, in clients.SecretInput) (clients.SecretRef, string, error) {
		switch {
		case in.Value != "" && in.Ref != "":
			return clients.SecretRef{}, "", fmt.Errorf("%w: give the %s as a value or a reference, not both", clients.ErrInvalid, what)
		case in.Value != "":
			return clients.SecretRef{Set: true}, in.Value, nil
		case in.Ref != "":
			had = clients.SecretRef{Set: true, Ref: in.Ref}
		case !had.Set:
			return clients.SecretRef{}, "", fmt.Errorf("%w: a client needs a %s", clients.ErrInvalid, what)
		}
		if cfg := p.cfg.GitHubInstall; cfg != nil && trustedGitHub && (in.Ref == "" || (name == clients.SecretToken && in.Ref == cfg.PrivateKeyRef) || (name == clients.SecretSigning && in.Ref == cfg.SigningSecretRef)) {
			if name == clients.SecretToken && had.Ref == cfg.PrivateKeyRef && had.Ref != "" {
				return had, cfg.PrivateKey, nil
			}
			if name == clients.SecretSigning && had.Ref == cfg.SigningSecretRef && had.Ref != "" {
				return had, cfg.SigningSecret, nil
			}
		}
		if had.Ref == "" {
			v, ok := p.secrets.Get(tenant, id, name)
			if !ok || v == "" {
				return clients.SecretRef{}, "", fmt.Errorf("%w: the %s is no longer held and has to be written again", clients.ErrInvalid, what)
			}
			return had, v, nil
		}
		// Checked here, where the secret is read, so a record that carries a
		// reference its tenant was never given fails closed however it got
		// into the store. Every write goes through here too.
		v, ok := p.envSecret(tenant, had.Ref)
		if !ok {
			return clients.SecretRef{}, "", errSecretRef
		}
		return had, v, nil
	}
	var creds clients.Credentials
	var secrets resolved
	var err error
	if in.Token.Ref == slackOAuthRef || in.SigningSecret.Ref == slackSigningRef {
		return clients.Credentials{}, resolved{}, clients.ErrInvalid
	}
	if in.nativeSlack || (had.Token.Ref == slackOAuthRef && in.Token.Empty()) {
		creds.Token = clients.SecretRef{Set: true, Ref: slackOAuthRef}
		secrets.token = slackOAuthRef
	} else if creds.Token, secrets.token, err = one(clients.SecretToken, "token", had.Token, in.Token); err != nil {
		return clients.Credentials{}, resolved{}, err
	}
	if in.nativeSlack || (had.SigningSecret.Ref == slackSigningRef && in.SigningSecret.Empty()) {
		secrets.signing = p.ConnectionAuth.SigningSecret("slack")
		if secrets.signing == "" {
			return clients.Credentials{}, resolved{}, clients.ErrInvalid
		}
		creds.SigningSecret = clients.SecretRef{Set: true, Ref: slackSigningRef}
	} else if creds.SigningSecret, secrets.signing, err = one(clients.SecretSigning, "signing secret", had.SigningSecret, in.SigningSecret); err != nil {
		return clients.Credentials{}, resolved{}, err
	}
	return creds, secrets, nil
}

// appLoginReader reads the login of a GitHub App's bot account from GitHub.
type appLoginReader interface {
	AppLogin(ctx context.Context) (string, error)
}

// keep stores the secret values that were written, and forgets a stored value
// that a reference has replaced.
func (p *Platform) keep(c clients.Client, in ClientInput) error {
	for name, pair := range map[string]struct {
		ref clients.SecretRef
		in  clients.SecretInput
	}{
		clients.SecretToken:   {c.Credentials.Token, in.Token},
		clients.SecretSigning: {c.Credentials.SigningSecret, in.SigningSecret},
	} {
		var err error
		switch {
		case pair.in.Value != "":
			err = p.secrets.Put(c.Tenant, c.ID, name, pair.in.Value)
		case pair.ref.Ref != "":
			err = p.secrets.Put(c.Tenant, c.ID, name, "")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// seat puts a client's connector on its surface, in place of the one it had.
// A disabled client is unseated: it answers nothing and carries nothing.
func (p *Platform) seat(c clients.Client, st *seat) {
	p.seeMapped(c)
	s := p.surfaces[string(c.Surface)]
	if !c.Enabled || c.Managed == clients.ManagedApp {
		s.remove(c.Tenant, c.ID)
		return
	}
	st.client = c
	p.bind(s, st)
	s.put(st)
}

// bind gives a client's connector the way to stop a run. It can stop only runs
// its own client raised, in its own tenant.
func (p *Platform) bind(s *surface, st *seat) {
	stopper, ok := st.peer.(surfaceStopper)
	if !ok {
		return
	}
	tenant, client, name := st.client.Tenant, st.client.ID, s.name
	stopper.OnStop(func(ctx context.Context, runID, who string) error {
		err := p.stopFromSurface(ctx, tenant, client, name, runID, who)
		if errors.Is(err, ErrForbidden) {
			p.log.Info("platform: a stop from a surface was refused", "surface", name, "tenant", tenant, "client", client, "run", runID, "user", who, "why", err.Error())
			return fmt.Errorf("%w: %w", slack.ErrStopRefused, err)
		}
		if errors.Is(err, errNothingToStop) {
			return fmt.Errorf("%w: %w", slack.ErrNothingToStop, err)
		}
		return err
	})
}

// dial builds the connector for a client. Nothing is started.
func (p *Platform) dial(c clients.Client, secrets resolved) (*seat, error) {
	agents := clientAgents{store: p.Agents, client: c}
	refused := func(err error) error { return fmt.Errorf("%w: %v", clients.ErrInvalid, err) }
	switch c.Surface {
	case clients.Slack:
		guard := p.guardFor(c)
		var api slack.API = slack.NewHTTPAPI(secrets.token, guarded(p.clientHTTP(), guard, slack.Classifier{}))
		var tokenSource func(context.Context) (string, error)
		if c.Credentials.Token.Ref == slackOAuthRef {
			var err error
			tokenSource, err = p.slackClientToken(c)
			if err != nil {
				return nil, refused(err)
			}
			api = slack.NewHTTPAPI("", guarded(p.slackOAuthClient(c, tokenSource), guard, slack.Classifier{}))
		}
		if p.cfg.SlackAPI != nil {
			api, guard = p.cfg.SlackAPI(secrets.token), nil
		}
		deliveryState := p.cfg.Backends.DeliveryState
		if guard != nil {
			deliveryState = guard.Store(deliveryState)
		}
		cfg := slack.Config{
			API: api, Verifier: signature.NewSlack(secrets.signing), Team: c.Identity.Team,
			Tenant: c.Tenant, Files: connectors.Files{Store: p.files, Log: p.log}, FileToken: secrets.token,
			Bots: c.Bots, Agents: agents,
			Interval: p.cfg.ClientInterval, Log: p.log,
			DeliveryState: deliveryState, DeliveryScope: clientDeliveryScope(c),
		}
		cfg.Feedback, cfg.ObserveDelivery = p.feedbackFor(c), p.deliveredFor(c)
		cfg.Sender = func(team, user string) bool { return p.slackSender(c, team, user) }
		// Someone refused is told how to link their Slack account, once in
		// each conversation, while linking is configured (link_prompts.go).
		cfg.NotConnected = func(team string) string { return p.slackNotConnected(c, team) }
		cfg.NotLinked = func(team, user, channel, thread string) (string, bool) {
			return p.slackNotLinked(c, team, user, channel, thread)
		}
		// An API the embedding program supplied posts them only when it
		// can itself.
		if e, ok := api.(slack.EphemeralAPI); ok {
			cfg.Ephemeral = e
		} else if p.cfg.SlackAPI != nil {
			cfg.Ephemeral = nil
		} else if tokenSource != nil {
			cfg.Ephemeral = slack.NewHTTPEphemeral("", guarded(p.slackOAuthClient(c, tokenSource), guard, slack.Classifier{}))
		} else {
			cfg.Ephemeral = slack.NewHTTPEphemeral(secrets.token, guarded(p.clientHTTP(), guard, slack.Classifier{}))
		}
		cfg.ContinueThread = func(team, channel, thread string) bool {
			return p.continueSurface(c, address.Address{Connector: "slack", Workspace: team, Path: []string{channel}}.WithParam("thread", thread))
		}
		_, cfg.StatusReactions = api.(slacktransport.ReactionAPI)
		cfg.FileTokenSource = tokenSource
		if c.Slack != nil {
			cfg.Sessions = c.Slack.Sessions
			cfg.ActionChannels = c.Slack.ActionChannels
			for _, cmd := range c.Slack.Commands {
				cfg.Commands = append(cfg.Commands, slack.Command{Name: cmd.Name, Description: cmd.Description, ArgumentHint: cmd.ArgumentHint})
			}
		}
		peer, err := slack.New(cfg)
		if err != nil {
			return nil, refused(err)
		}
		return &seat{client: c, peer: peer, verifier: cfg.Verifier, guard: guard, slackPoster: api}, nil
	case clients.GitHub:
		guard := p.guardFor(c)
		var api github.API
		app := github.IsPrivateKeyPEM(secrets.token)
		if app {
			appAPI, err := github.NewAppHTTPAPI(p.observeGitHubAppAuth(c, github.AppConfig{
				AppID:          c.Identity.AppID,
				InstallationID: c.Identity.Installation,
				PrivateKey:     secrets.token,
				HTTPClient:     p.clientHTTP(),
				Clock:          p.now,
				Wrap: func(authenticated http.RoundTripper) http.RoundTripper {
					return guard.Transport(authenticated, github.Classifier{})
				},
			}))
			if err != nil {
				return nil, refused(err)
			}
			api = appAPI
		} else {
			api = github.NewHTTPAPI(secrets.token, guarded(p.clientHTTP(), guard, github.Classifier{}))
		}
		// Each delivery's status reactions are its own, by the id GitHub
		// gave it, so another run, client, person or app on the same comment
		// never changes them. The guard names the delivery a call is for.
		if h, ok := api.(*github.HTTPAPI); ok && guard != nil && c.GitHub != nil && c.GitHub.Login != "" {
			h.KeepReactionOwners(p.reactionOwners, c.GitHub.Login)
		}
		if p.cfg.GitHubAPI != nil {
			api, guard = p.cfg.GitHubAPI(secrets.token), nil
		}
		deliveryState := p.cfg.Backends.DeliveryState
		if guard != nil {
			deliveryState = guard.Store(deliveryState)
		}
		cfg := github.Config{
			API: api, Verifier: signature.NewGitHub(secrets.signing), Owners: c.Identity.Owners,
			Bots: c.Bots, Agents: agents, Interval: p.cfg.ClientInterval,
			// A fix is authorized by a grant signed with the client's own
			// webhook secret, so one client's grant is worth nothing to another.
			MutationSecret: []byte(secrets.signing),
			Tenant:         c.Tenant,
			DeliveryState:  deliveryState, DeliveryScope: clientDeliveryScope(c),
		}
		// Only the trigger asks ("@humagen", or the app's login): a comment
		// that holds it and names no agent after it is raised naming none,
		// and stamp decides who answers it where it is filed. An agent's
		// name alone asks nobody, since on GitHub it may be someone's account.
		cfg.Triggers = c.Triggers()
		if g := c.GitHub; g != nil {
			cfg.Checks, cfg.Guides, cfg.Mutations, cfg.ReadRepositories = g.Checks, g.Guides, g.Mutations, g.ReadRepositories
			cfg.Login = g.Login
			cfg.ActionRepositories = g.ActionRepositories
			cfg.FixPullRequests = g.FixPullRequests
		}
		cfg.Feedback, cfg.ObserveDelivery = p.feedbackFor(c), p.deliveredFor(c)
		cfg.AuthorizeFixPull = p.authorizeFixPull(c, api)
		cfg.FixPullContext = p.fixPullContext(c)
		cfg.ContinueThread = func(a address.Address) bool { return p.continueSurface(c, a) }
		_, cfg.StatusReactions = api.(ghtransport.ReactionAPI)
		cfg.StatusReactions = cfg.StatusReactions && cfg.Login != ""
		cfg.ReviewText = func(v ghtransport.View) (string, error) { return p.reviewView(c, v) }
		cfg.RepositoryGuidance = func(v ghtransport.View) *event.ContextLoaded { return p.githubRepositoryGuidance(c, v) }
		cfg.AsksReview = func(v ghtransport.View) (bool, error) { return p.asksReview(c, v) }
		// DeliveredReview is left unset: a submitted review is posted by
		// the submit_review executor alone (submit_review.go), and the sink
		// posts no review at delivery.
		cfg.ReviewPolicy = func(ctx context.Context, v ghtransport.View) (github.ReviewGrant, error) {
			return p.reviewGrant(ctx, c, v)
		}
		// One approval of each commit is claimed in the store every
		// replica shares; without it nothing approves.
		cfg.ApprovalClaims, cfg.Log = p.approvalClaims, p.log
		// Only a client that authenticates as a GitHub App approves, and
		// only when GitHub names its bot account as the client's login. Its
		// own checks are told apart by its ID as well as its login. A token
		// client posts as the token's person, and never approves.
		if app {
			if id, err := strconv.ParseInt(strings.TrimSpace(c.Identity.AppID), 10, 64); err == nil && id > 0 {
				cfg.AppID = id
			}
			if reader, ok := api.(appLoginReader); ok {
				cfg.AppLogin = reader.AppLogin
			}
		}
		cfg.SessionLink = func(v ghtransport.View) string { return p.runSessionLink(c.Tenant, v.Tenant, v.RunID) }
		cfg.PostedSessionLink = func(v ghtransport.View) string { return p.runSessionURL(c.Tenant, v.Tenant, v.RunID) }
		installed := p.installedRepos(c, api, app)
		if installed != nil {
			cfg.MayRead = installed.Covers
		}
		// A repository its settings keep to its own runs is read by no other
		// run, whatever grants it (github_repo_settings.go).
		cfg.ReadRefused = func(_ context.Context, owner, repo string) bool {
			return !p.readableElsewhere(c.Tenant, owner+"/"+repo)
		}
		peer, err := github.New(cfg)
		if err != nil {
			return nil, refused(err)
		}
		st := &seat{client: c, peer: peer, verifier: cfg.Verifier, guard: guard, installed: installed, commenter: api}
		if r, ok := api.(repoReader); ok && (app || p.cfg.GitHubAPI != nil) {
			st.repos = r
		}
		if pusher, ok := api.(github.PullPushAPI); ok && (app || p.cfg.GitHubAPI != nil) {
			st.pusher = pusher
		}
		st.guidance, _ = api.(repoguidance.GitHubAPI)
		if files, ok := api.(github.FileAPI); ok {
			st.files = files
		}
		// The reads the platform makes for a run on an issue or pull request
		// go through the connector, as the run's own reads do, so a redirect
		// to another repository is decided by the same grants.
		if _, ok := api.(github.ContextAPI); ok {
			st.context = peer.PlaceReader()
		}
		if _, ok := api.(github.LatestCommentsAPI); ok {
			st.comments = peer
		}
		return st, nil
	}
	return nil, fmt.Errorf("%w: unknown surface %q", clients.ErrInvalid, c.Surface)
}

// Recovery lists pending messages by scope, so the scope names the tenant as
// well as the installation. JSON preserves boundaries even in unusual IDs.
func clientDeliveryScope(c clients.Client) string {
	key, _ := json.Marshal([3]string{c.Tenant, string(c.Surface), c.ID})
	return string(key)
}

// clientAgents is the agents a client may name in text: those in its tenant's
// registry that it may route to.
type clientAgents struct {
	store  wire.AgentStore
	client clients.Client
}

func (a clientAgents) Lookup(token string) (string, bool) {
	if !mention.Valid(token) {
		return "", false
	}
	rev, err := a.store.Get(context.Background(), a.client.Tenant, token, 0)
	if err != nil || !a.client.Routes(rev.Spec.Name) {
		return "", false
	}
	return rev.Spec.Name, true
}

// restore seats every enabled client a store already holds. One that cannot be
// built is left unseated and said so: it answers nothing until it is fixed.
func (p *Platform) restore() {
	for _, surface := range clients.Surfaces() {
		on, err := p.Clients.On(surface)
		if err != nil {
			p.log.Error("platform: clients could not be read, so none on this surface were started", "surface", surface, "error", err)
			continue
		}
		for _, c := range on {
			if c.Managed == clients.ManagedApp {
				continue
			}
			_, secrets, err := p.credentials(c.Tenant, c.ID, c.Credentials, ClientInput{})
			var st *seat
			if err == nil {
				st, err = p.dial(c, secrets)
			}
			if err == nil {
				p.seat(c, st)
			} else {
				p.log.Error("platform: client could not be started", "tenant", c.Tenant, "client", c.ID, "surface", c.Surface, "error", err)
			}
		}
	}
}

// static seats a connector the embedding program built. It may route to any
// agent in its tenant and verifies its own requests.
func (p *Platform) static(conn Connection) error {
	if conn.Tenant == "" || conn.Peer == nil {
		return fmt.Errorf("platform: connection needs tenant and peer")
	}
	s, ok := p.surfaces[conn.Peer.Name()]
	if !ok {
		return fmt.Errorf("platform: no surface for connector %q", conn.Peer.Name())
	}
	id := "static-" + s.name
	if s.seat(conn.Tenant, id) != nil {
		return fmt.Errorf("platform: tenant %q already has a static %s connection", conn.Tenant, s.name)
	}
	st := &seat{peer: conn.Peer, client: clients.Client{
		ID: id, Tenant: conn.Tenant, Name: s.name, Surface: clients.Surface(s.name),
		Agents: []string{clients.AnyAgent}, Enabled: true, Managed: clients.ManagedStatic,
	}}
	p.bind(s, st)
	s.put(st)
	return nil
}
