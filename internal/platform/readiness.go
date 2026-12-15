package platform

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/people"
)

// Readiness says before anyone sends a message whether a workspace's agents
// can answer now, and if not, the first thing in the way (RFC 0019, slice 2).
// It asks what a turn of the entry agent would find before its first model
// call, the key of each provider it would run on, and the sandbox. It spends
// no tokens and calls no provider.

// Why a workspace's agents cannot answer, in the order they are looked for.
const (
	// ReadyNoProvider: none of the models the entry agent names runs on a
	// provider the deployment declares or the workspace set up and left on.
	ReadyNoProvider = "no_provider"
	// ReadyKeyUnreadable: a provider is set up, but no provider the entry
	// agent would run on has a key that can be read.
	ReadyKeyUnreadable = "key_unreadable"
	// ReadySandboxDown: the deployment's sandbox cannot start the instances
	// an agent's tools run in.
	ReadySandboxDown = "sandbox_down"
)

// Readiness is whether a workspace's agents can answer now.
type Readiness struct {
	OK bool `json:"ok"`
	// Cause is why not: ReadyNoProvider, ReadyKeyUnreadable or
	// ReadySandboxDown. Empty when OK.
	Cause string `json:"cause,omitempty"`
}

// readinessEvery is how long the check of a deployment provider's key, or of
// the sandbox, is reused: either may run a program (a keychain, 1Password,
// the Docker CLI).
const readinessEvery = 30 * time.Second

// readyTimeout bounds one key or sandbox check.
const readyTimeout = 3 * time.Second

// checkedAt is one cached check: when it ran and why it failed.
type checkedAt struct {
	at  time.Time
	err error
}

// Readiness is whether tenant's agents can answer now. A workspace asked
// before anything else read its agents is given its built-in ones first, as
// a read of the agents would.
func (p *Platform) Readiness(ctx context.Context, tenant string) Readiness {
	if err := p.EnsureBuiltinsOnRead(ctx, tenant); err != nil {
		p.log.Warn("platform: the built-in agents could not be brought up to date", "tenant", tenant, "error", err)
	}
	chain, err := p.entryChain(ctx, tenant)
	var unread errEntryUnread
	if errors.As(err, &unread) {
		// The store could not be read: that says nothing about providers, so
		// the person is not sent to set one up. Their first turn says what
		// failed, and no alert is resolved on a guess.
		p.log.Warn("platform: readiness could not read the entry agent", "tenant", tenant, "error", err)
		return Readiness{OK: true}
	}
	if err != nil {
		return Readiness{Cause: ReadyNoProvider}
	}
	if !slices.ContainsFunc(chain, func(provider string) bool { return p.keyReadable(ctx, tenant, provider) }) {
		return Readiness{Cause: ReadyKeyUnreadable}
	}
	if p.sandboxCheck(ctx) != nil {
		return Readiness{Cause: ReadySandboxDown}
	}
	p.resolveTold(tenant)
	return Readiness{OK: true}
}

// entryChain is the providers a turn of the entry agent would run on in
// tenant now, by the names its runtime knows them by, the first one first,
// or why it cannot run on any: its models name no provider the workspace has
// enabled, or a model policy it no longer has (resolveModel).
func (p *Platform) entryChain(ctx context.Context, tenant string) ([]string, error) {
	r, err := p.Catalog().Get(ctx, tenant, p.cfg.EntryAgent, 0)
	if err != nil && !errors.Is(err, wire.ErrNotFound) {
		return nil, errEntryUnread{err}
	}
	if err != nil {
		return nil, err
	}
	def, err := wire.EvaluationDefinition(r.Spec)
	if err != nil {
		return nil, err
	}
	req, err := p.resolveModel(runtime.Request{Tenant: tenant, Definition: def})
	if err != nil {
		return nil, err
	}
	spec := req.Definition.Spec
	out := []string{spec.Provider}
	for _, f := range spec.Fallbacks {
		out = append(out, f.Provider)
	}
	return out, nil
}

// errEntryUnread is a failure to read the entry agent from its store, as
// opposed to an entry agent that names no usable provider.
type errEntryUnread struct{ err error }

func (e errEntryUnread) Error() string { return "platform: reading the entry agent: " + e.err.Error() }
func (e errEntryUnread) Unwrap() error { return e.err }

// keyReadable reports whether the provider a turn's runtime knows by name
// has a key that can be read, or needs none: a workspace's own provider
// reads its stored value or its reference, and a declared one is asked
// through Extensions.Keys, at most every readinessEvery. A provider with no
// check is taken as readable.
func (p *Platform) keyReadable(ctx context.Context, tenant, name string) bool {
	if t, own, ok := parseWorkspaceRef(name); ok {
		m, found := p.workspaceProvider(t, own)
		if !found || t != tenant {
			return false
		}
		_, err := p.modelKey(tenant, m)(ctx)
		return err == nil
	}
	check := p.cfg.Ext.Keys[name]
	if check == nil {
		return true
	}
	return p.cachedCheck(ctx, "key:"+name, check) == nil
}

// sandboxCheck is why the deployment's sandbox cannot start an instance now,
// or nil: asked of a sandbox whose leaser can say (a Check method), at most
// every readinessEvery. An unisolated sandbox starts none and needs none.
func (p *Platform) sandboxCheck(ctx context.Context) error {
	c, ok := p.cfg.Sandbox.Leaser.(interface{ Check(context.Context) error })
	if !ok {
		return nil
	}
	return p.cachedCheck(ctx, "sandbox", c.Check)
}

// cachedCheck runs check, or reuses its result from within readinessEvery.
// The lock is not held while it runs, but callers of a stale check share one
// run of it: every GET /api/me asks, and a check may start a program.
func (p *Platform) cachedCheck(ctx context.Context, key string, check Probe) error {
	b := &p.health.ready
	b.mu.Lock()
	got, ok := b.checks[key]
	b.mu.Unlock()
	now := p.now()
	if ok && now.Sub(got.at) < readinessEvery && !now.Before(got.at) {
		return got.err
	}
	v, _, _ := b.running.Do(key, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readyTimeout)
		defer cancel()
		err := check(ctx)
		b.mu.Lock()
		if b.checks == nil {
			b.checks = map[string]checkedAt{}
		}
		b.checks[key] = checkedAt{at: now, err: err}
		b.mu.Unlock()
		return checkedAt{at: now, err: err}, nil
	})
	return v.(checkedAt).err
}

// Telling the admins. A person whose workspace cannot answer asks its
// admins to fix it with one press: one workspace alert, for role:admin, that
// says why and opens the page that fixes it. While it is open it is the one
// alert, whoever asks, and it resolves itself once agents can answer. One
// person asks at most once a day.

const (
	// tellAdminsEvery is how often one person may tell the admins.
	tellAdminsEvery = 24 * time.Hour
	// tellAdminsKey is the alert's key: one open alert for a workspace.
	tellAdminsKey = "workspace/not-ready"
)

// ErrReady reports a workspace whose agents can answer: there is nothing to
// tell its admins.
var ErrReady = errors.New("platform: agents can answer")

// AdminsTold is what telling the admins came to.
type AdminsTold struct {
	// Cause is why agents cannot answer, as Readiness says it.
	Cause string `json:"cause"`
	// At is when the caller told the admins: now, or earlier within the day,
	// when this ask raised nothing.
	At time.Time `json:"at"`
}

// TellAdmins raises one workspace alert to who's workspace's admins, saying
// why its agents cannot answer. A workspace whose agents can answer is
// ErrReady. A second ask from the same person within a day raises nothing
// and answers when they asked.
func (p *Platform) TellAdmins(ctx context.Context, who auth.Principal) (AdminsTold, error) {
	ready := p.Readiness(ctx, who.Tenant)
	if ready.OK {
		return AdminsTold{}, ErrReady
	}
	now := p.now()
	at, err := p.People.LastAdminAsk(who.Tenant, who.Subject)
	if err != nil {
		return AdminsTold{}, err
	}
	out := AdminsTold{Cause: ready.Cause, At: at}
	if !at.IsZero() && !now.Before(at) && now.Sub(at) < tellAdminsEvery {
		return out, nil
	}
	title, body, action := notReadyWords(ready.Cause)
	if name := p.Names(who.Tenant).Of(who.Subject); name != "" && !strings.Contains(name, "@") {
		body += " " + name + " asked for this."
	}
	raised, ok, err := p.Alerts.Raise(who.Tenant, tellAdminsKey, alerts.Alert{
		Kind: alerts.Workspace, Priority: alerts.Normal, Severity: alerts.Warning, State: alerts.OpenState,
		Title: title, Body: body, Action: action, ResolveWhen: "Agents can answer.",
		Who: []string{alerts.RolePrefix + string(auth.Admin)}, Notify: []string{alerts.RolePrefix + string(auth.Admin)},
		At: p.now(),
	})
	if err != nil {
		return AdminsTold{}, err
	}
	if !ok {
		// A previous request may have raised the alert before its inbox write failed.
		id, err := p.Alerts.OpenRaisedID(who.Tenant, tellAdminsKey)
		if err != nil {
			return AdminsTold{}, err
		}
		if id != "" {
			raised, err = p.Alerts.Alert(who.Tenant, id)
			if err != nil {
				return AdminsTold{}, err
			}
		}
	}
	if raised.ID != "" && raised.Open() {
		if err := p.inboxAlertCompletion(who.Tenant, raised); err != nil {
			return AdminsTold{}, err
		}
	}
	out.At, _, err = p.People.AskAdmins(who.Tenant, who.Subject, now, tellAdminsEvery)
	return out, err
}

// notReadyWords are the alert's title, body and the page its action opens,
// for a cause.
func notReadyWords(cause string) (title, body, action string) {
	title = "Agents cannot answer yet"
	switch cause {
	case ReadyKeyUnreadable:
		return title, "The model provider's key cannot be read. Check it in Workspace settings.", "/settings/setup"
	case ReadySandboxDown:
		return title, "The sandbox cannot start, so agents cannot use their tools. Health says why.", "/settings/health"
	}
	return title, "No model provider is set up. Set one up in Workspace settings.", "/settings/setup"
}

// resolveTold checks the durable open key so every replica can retry a failed resolution.
func (p *Platform) resolveTold(tenant string) {
	id, err := p.Alerts.OpenRaisedID(tenant, tellAdminsKey)
	if err != nil {
		p.log.Warn("platform: the admins' alert could not be read", "tenant", tenant, "error", err)
		return
	}
	if id != "" {
		if _, err := p.AckAlert(tenant, id, p.cfg.EntryAgent); err != nil {
			p.log.Warn("platform: the admins' alert could not be resolved", "tenant", tenant, "error", err)
		}
	}
}

// SeeWaiting records a person who signed in holding no role, so the
// workspace's admins see them waiting (GET /api/people?view=waiting). A
// machine is not a person, and someone who holds a role is in the directory
// instead.
func (p *Platform) SeeWaiting(who auth.Principal) {
	if who.Kind != auth.User || who.Subject == "" || who.Tenant == "" || len(who.Granted()) > 0 {
		return
	}
	if err := p.People.Wait(who.Tenant, who.Subject, who.Name, p.now()); err != nil {
		p.log.Warn("platform: a person waiting could not be recorded", "tenant", who.Tenant, "error", err)
	}
}

// PeopleWaiting is one page of who signed in to tenant holding no role,
// whoever signed in most recently first, the cursor of the next page, and
// how many wait in all (people.Store.WaitingPage).
func (p *Platform) PeopleWaiting(tenant string, limit int, before string) ([]people.Waiting, string, int, error) {
	return p.People.WaitingPage(tenant, p.now(), limit, before)
}

// ModelKeyEnv are the environment variables humagenctl start reads model
// providers' keys from, in the order it declares them.
var ModelKeyEnv = []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GOOGLE_API_KEY"}

// Fireworks can be selected explicitly without joining the automatic fallback chain.
var workspaceModelKeys = append(slices.Clone(ModelKeyEnv), "FIREWORKS_API_KEY")

// ModelKeyRefs are the references to workspaceModelKeys a workspace's model
// providers may name as their key: the ones the server's configuration
// gives the workspace and that hold a value, as humagenctl start gives what it
// found.
func (p *Platform) ModelKeyRefs(tenant string) []string {
	out := []string{}
	for _, name := range workspaceModelKeys {
		ref := "env:" + name
		if _, ok := p.modelEnvSecret(tenant, ref); ok {
			out = append(out, ref)
		}
	}
	return out
}

// modelEnvSecret reads the key an "env:NAME" reference names for one of
// tenant's model providers: a variable a client may reference (envSecret),
// or a model key variable (workspaceModelKeys) the server's configuration
// gives the workspace (Config.SecretRefs), as humagenctl start gives the ones
// it found.
// A client never sends a model key to its surface: clients.EnvRef, which
// envSecret reads through, refuses any name without the HUMAGEN_ prefix,
// model key names among them.
func (p *Platform) modelEnvSecret(tenant, ref string) (string, bool) {
	if v, ok := p.envSecret(tenant, ref); ok {
		return v, true
	}
	name, ok := strings.CutPrefix(ref, "env:")
	if !ok || tenant == "" || p.cfg.Env == nil || !slices.Contains(workspaceModelKeys, name) || !slices.Contains(p.cfg.SecretRefs[tenant], name) {
		return "", false
	}
	v, _ := p.cfg.Env(name)
	v = mcptools.TrimCredential(v)
	return v, v != ""
}
