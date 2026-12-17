package platform

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/wire"

	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/runctx"
	"github.com/urmzd/humagen/pkg/runs"
	runsettings "github.com/urmzd/humagen/pkg/settings"
)

// The run context (pkg/runctx): who a run acts for, and the ceilings and
// preferences of its place and its person, resolved once at admission and
// pinned to the run's trigger with a digest.
//
//   - Invoke resolves it (pinRunContext) after the run's place is known and
//     before admission, so every attempt reads the same one back.
//   - A run another agent calls inherits its caller's, narrowed by its own
//     place's ceilings, and keeps the caller's person.
//   - Each turn applies it (preferRunContext, boundRunContext): the
//     preferred model in place of the agent's, the ceilings on models and
//     tools, and the history budget.
//   - Each call is held to it (callLimits): the call depth ceiling, and only
//     agents the person the run acts for may read.

// ErrRunContext reports a run its context refuses, or a pinned context that
// cannot be read.
var ErrRunContext = errors.New("platform: run context")

// runLayers is the file's run settings for one workspace: the workspace's
// own and each project's.
type runLayers struct {
	workspace runsettings.Layer
	projects  map[string]runsettings.Layer
}

// runSettings holds each tenant's runLayers, and the tenants whose file
// opts into personal accounts (workspace.run.personal_accounts). The file is
// applied at every start, so they are kept in memory only.
type runSettings struct {
	mu       sync.RWMutex
	by       map[string]runLayers
	personal map[string]bool
}

// SetRunSettings replaces a workspace's run settings: the workspace's level
// and each project's, by name. A project not named sets nothing. They take
// effect for runs admitted from now on.
func (p *Platform) SetRunSettings(tenant string, workspace runsettings.Layer, projectLayers map[string]runsettings.Layer) error {
	if err := workspace.Check(); err != nil {
		return fmt.Errorf("%w: workspace.run: %w", ErrSettings, err)
	}
	for name, l := range projectLayers {
		if err := l.Check(); err != nil {
			return fmt.Errorf("%w: project %q run: %w", ErrSettings, name, err)
		}
	}
	p.runSettings.mu.Lock()
	defer p.runSettings.mu.Unlock()
	if p.runSettings.by == nil {
		p.runSettings.by = map[string]runLayers{}
	}
	p.runSettings.by[tenant] = runLayers{workspace: workspace, projects: maps.Clone(projectLayers)}
	return nil
}

// SetPersonalAccounts turns workspace.run.personal_accounts on or off for a
// workspace. It takes effect for runs admitted, and account calls made, from
// now on.
func (p *Platform) SetPersonalAccounts(tenant string, on bool) {
	p.runSettings.mu.Lock()
	defer p.runSettings.mu.Unlock()
	if p.runSettings.personal == nil {
		p.runSettings.personal = map[string]bool{}
	}
	p.runSettings.personal[tenant] = on
}

// resolveSettings is what a run filed in project, within its ancestors
// (nearest first), acting for person resolves to. Only the project's own
// run.ceilings.credentials grants an account: resolveRunSettings adds the
// personal grant.
func (p *Platform) resolveSettings(tenant, project string, within []string, person string) (runsettings.Resolved, error) {
	return p.resolveGranted(tenant, project, within, person, nil)
}

// resolveRunSettings is resolveSettings for a run of person's own, with the
// one credential grant no file can write: personalAccounts.
func (p *Platform) resolveRunSettings(ctx context.Context, tenant, project string, within []string, person string) (runsettings.Resolved, error) {
	grant, err := p.personalAccounts(ctx, tenant, project, person)
	if err != nil {
		return runsettings.Resolved{}, err
	}
	return p.resolveGranted(tenant, project, within, person, grant)
}

// personalAccounts is the credential grant a Personal project gives its
// owner when the workspace opts in (workspace.run.personal_accounts): with
// primary sign-in, the IDs of every account person connected, [] when they
// connected none. It is nil, no grant, for any other project, for anyone
// but the project's owner, and when the workspace has not opted in.
func (p *Platform) personalAccounts(ctx context.Context, tenant, project, person string) ([]string, error) {
	if !p.personalAccountsOn(tenant) || project == "" || person == "" {
		return nil, nil
	}
	pr, ok := p.Projects.Tree(tenant).Get(project)
	if !ok || pr.PersonalOwner != person || pr.Archived {
		return nil, nil
	}
	creds, err := p.ConnectionAuth.Credentials(ctx, tenant, person)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(creds))
	for _, c := range creds {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

// personalAccountsOn reports whether a workspace's Personal projects may use
// their owners' connected accounts: its file opts in
// (workspace.run.personal_accounts), with primary sign-in.
func (p *Platform) personalAccountsOn(tenant string) bool {
	p.runSettings.mu.RLock()
	defer p.runSettings.mu.RUnlock()
	return p.runSettings.personal[tenant] && p.cfg.RequirePrimaryPerson
}

// resolveGranted is resolveSettings with grant, the run's own personal
// grant (nil for none), standing in for a project list where the project
// has none.
func (p *Platform) resolveGranted(tenant, project string, within []string, person string, grant []string) (runsettings.Resolved, error) {
	p.runSettings.mu.RLock()
	layers := p.runSettings.by[tenant]
	p.runSettings.mu.RUnlock()
	var below []runsettings.Layer
	for _, name := range slices.Backward(chainOf(project, within)) {
		if l, ok := layers.projects[name]; ok {
			below = append(below, l)
		}
	}
	if person != "" {
		// A person's own layer only tightens, so one that cannot be read
		// fails the resolution rather than be left out.
		own, err := p.PersonContexts.Get(tenant, person)
		if err != nil {
			return runsettings.Resolved{}, err
		}
		below = append(below, own.Run)
	}
	resolved := runsettings.Resolve(layers.workspace, below...)
	// A person or ancestor may narrow a project grant. Neither may create
	// one. Without a list of the project's own, the personal grant is the
	// project's, narrowed the same way.
	if project == "" || layers.projects[project].Ceilings.Credentials == nil {
		if grant == nil {
			resolved.Ceilings.Credentials = nil
		} else {
			resolved.Ceilings.Credentials = runsettings.Tighten(runsettings.Ceilings{Credentials: grant}, runsettings.Ceilings{Credentials: resolved.Ceilings.Credentials}).Credentials
		}
	}
	return resolved, nil
}

// pinRunContext writes the run's context into its tag. Whatever the tag
// said about one is dropped first: only the platform pins a context.
func (p *Platform) pinRunContext(ctx context.Context, tag event.Envelope, edge call.Edge, project string, within []string) (event.Envelope, error) {
	var c runctx.Context
	if edge.Parent != "" {
		parent, err := p.callerContext(tag.Tenant, edge.Parent)
		if err != nil {
			return tag, err
		}
		client := runs.ClientOf(tag)
		if parent.SlackDM != nil {
			root, err := p.runOfTag(tag.Tenant, edge.Root)
			if err != nil {
				return tag, ErrForbidden
			}
			client = root.Client
		}
		if err := p.requireRunPerson(ctx, tag.Tenant, parent.Person, wire.Origin(tag), client, project, parent.SlackDM); err != nil {
			return tag, err
		}
		own, err := p.resolveSettings(tag.Tenant, project, within, parent.Person)
		if err != nil {
			return tag, err
		}
		c = parent.Narrow(own.Ceilings)
	} else {
		person := p.operationTagPerson(tag, edge)
		grant, _ := ctx.Value(slackDMKey{}).(*runctx.SlackDM)
		if err := p.requireRunPerson(ctx, tag.Tenant, person, wire.Origin(tag), runs.ClientOf(tag), project, grant); err != nil {
			return tag, err
		}
		var err error
		if c, err = p.newRunContext(ctx, tag.Tenant, project, within, person); err != nil {
			return tag, err
		}
		c.SlackDM = grant
	}
	var err error
	wire.EditMeta(&tag, func(m map[string]string) {
		runctx.Unpin(m)
		err = runctx.Pin(m, c)
	})
	if err != nil {
		return tag, err
	}
	return p.pinPromptLayers(tag, project, c.Person, edge.Parent)
}

// requireRunPerson applies the same identity rule at admission and when a
// worker resumes durable work created under an earlier deployment policy.
func (p *Platform) requireRunPerson(ctx context.Context, tenant, person, origin, client, project string, grant *runctx.SlackDM) error {
	if !p.cfg.RequirePrimaryPerson {
		return nil
	}
	if grant != nil {
		if origin == runs.OriginGitHub {
			return ErrForbidden
		}
		return p.checkSlackDMRun(tenant, person, project, client, grant)
	}
	if person == "" {
		return nil
	}
	if origin == runs.OriginGitHub || origin == runs.OriginSlack || client != "" {
		return fmt.Errorf("%w: a connector cannot act for a person under primary sign-in", ErrForbidden)
	}
	return p.People.RequireActive(ctx, tenant, person)
}

func (p *Platform) checkTurnPerson(ctx context.Context, req runtime.Request, tag event.Envelope) error {
	if !p.cfg.RequirePrimaryPerson {
		return nil
	}
	c, err := requestContext(req)
	if err != nil {
		return err
	}
	person := c.Person
	if person == "" {
		person = personOf(wire.ActorOf(tag))
	}
	if req.Lineage.ParentRun != "" {
		root, err := p.Runs.Get(req.Tenant, req.Lineage.Root)
		if err != nil {
			return fmt.Errorf("%w: cannot verify the root run", ErrForbidden)
		}
		rootPerson := p.operationPerson(root)
		if person != "" && person != rootPerson {
			return fmt.Errorf("%w: the child run cannot change its person", ErrForbidden)
		}
		person = rootPerson
		rootContext, _, err := runctx.Of(wire.Meta(root.Tag()))
		if err != nil {
			return err
		}
		if err := p.requireRunPerson(ctx, req.Tenant, person, root.Origin, root.Client, root.Project, rootContext.SlackDM); err != nil {
			return err
		}
		if rootContext.SlackDM != nil {
			return nil
		}
	} else if person == "" && req.RunID != "" {
		// Older turns can carry the person only in the run ledger.
		_, person = p.operationPlace(req)
	}
	return p.requireRunPerson(ctx, req.Tenant, person, req.Origin, req.Meta[runs.MetaClient], req.Meta[runs.MetaProject], c.SlackDM)
}

func (p *Platform) personContext(tenant, person string) (personctx.Context, error) {
	if person == "" {
		return personctx.Context{}, nil
	}
	return p.PersonContexts.Get(tenant, person)
}

// newRunContext is the context a run filed in project, acting for person,
// resolves to now, the personal grant included (resolveRunSettings).
func (p *Platform) newRunContext(ctx context.Context, tenant, project string, within []string, person string) (runctx.Context, error) {
	resolved, err := p.resolveRunSettings(ctx, tenant, project, within, person)
	if err != nil {
		return runctx.Context{}, err
	}
	own, err := p.personContext(tenant, person)
	if err != nil {
		return runctx.Context{}, err
	}
	return runctx.New(person, resolved, own), nil
}

// callerContext is the context pinned to a calling run, named by its tag.
func (p *Platform) callerContext(tenant, parentTag string) (runctx.Context, error) {
	parent, err := p.runOfTag(tenant, parentTag)
	if err != nil {
		return runctx.Context{}, err
	}
	return p.contextOfRun(parent)
}

// runOfTag is the run a calling run's tag names.
func (p *Platform) runOfTag(tenant, parentTag string) (runs.Run, error) {
	parent, err := p.Runs.Get(tenant, runtime.RunID(tenant, parentTag))
	if err != nil {
		if parent, err = p.Runs.Get(tenant, parentTag); err != nil {
			return runs.Run{}, fmt.Errorf("%w: the calling run %q is not known", ErrRunContext, parentTag)
		}
	}
	return parent, nil
}

// contextOfRun is the context pinned to a run. A run admitted before
// contexts were pinned has none, and gets the one its place and the person
// it acts for resolve to now.
func (p *Platform) contextOfRun(run runs.Run) (runctx.Context, error) {
	c, ok, err := runctx.Of(wire.Meta(run.Tag()))
	if err != nil {
		return runctx.Context{}, fmt.Errorf("%w: %w", ErrRunContext, err)
	}
	if !ok {
		person := personOf(run.Actor)
		return p.newRunContext(context.Background(), run.Tenant, run.Project, run.Within, person)
	}
	return c, nil
}

// RunContext is the context a run was admitted with. ok is false for a run
// admitted before contexts were pinned.
func (p *Platform) RunContext(tenant, runID string) (c runctx.Context, ok bool, err error) {
	run, err := p.Runs.Get(tenant, runID)
	if err != nil {
		return runctx.Context{}, false, err
	}
	c, ok, err = runctx.Of(wire.Meta(run.Tag()))
	if err != nil {
		return runctx.Context{}, true, fmt.Errorf("%w: %w", ErrRunContext, err)
	}
	return c, ok, nil
}

// requestContext is the context a turn's request carries: the one its
// trigger was pinned with. A request with none (a run admitted before
// contexts were pinned) gets the zero context, which narrows nothing.
func requestContext(req runtime.Request) (runctx.Context, error) {
	c, _, err := runctx.Of(req.Meta)
	if err != nil {
		return runctx.Context{}, fmt.Errorf("%w: %w", ErrRunContext, err)
	}
	return c, nil
}

// preferRunContext puts the run's preferred model in place of its agent's,
// before a model policy it names is resolved.
func preferRunContext(req runtime.Request) (runtime.Request, error) {
	c, err := requestContext(req)
	if err != nil {
		return req, err
	}
	if m := c.Settings.Preferences.Model; m != "" {
		provider, model, _ := runsettings.SplitModel(m)
		req.Definition.Spec.Provider, req.Definition.Spec.Model = provider, model
	}
	if n := c.Settings.Preferences.CompactionTokens; n > 0 {
		req.Compaction = &native.Compaction{MaxInputTokens: n}
	}
	return req, nil
}

// boundRunContext holds the turn to the run's ceilings: its model and
// fallbacks to the models allowed, the first allowed becoming the model, and
// its tools to the tools allowed. A run left with no model is refused.
func boundRunContext(req runtime.Request) (runtime.Request, error) {
	c, err := requestContext(req)
	if err != nil {
		return req, err
	}
	ceil := c.Settings.Ceilings
	spec := req.Definition.Spec
	if ceil.Models != nil {
		chain := append([]native.ModelRef{{Provider: spec.Provider, Model: spec.Model, Effort: spec.Effort}}, spec.Fallbacks...)
		chain = slices.DeleteFunc(chain, func(m native.ModelRef) bool { return !ceil.AllowsModel(m.Provider + "/" + m.Model) })
		if len(chain) == 0 {
			return req, fmt.Errorf("%w: agent %q runs on %s/%s, which this run's settings do not allow, and has no allowed fallback", ErrRunContext, spec.Name, spec.Provider, spec.Model)
		}
		spec.Provider, spec.Model, spec.Effort = chain[0].Provider, chain[0].Model, chain[0].Effort
		spec.Fallbacks = nil
		if len(chain) > 1 {
			spec.Fallbacks = chain[1:]
		}
	}
	if ceil.Tools != nil {
		spec.Tools = slices.DeleteFunc(slices.Clone(spec.Tools), func(name string) bool { return !ceil.AllowsTool(name) })
	}
	for i, name := range spec.Tools {
		if name == "person_tools" {
			spec.Tools = slices.Clone(spec.Tools)
			spec.Tools[i] = personToolsGrant
		}
	}
	req.Definition.Spec = spec
	return req, nil
}

// callLimits is the deployment's call limits held to the calling run's
// context, and refuses a call to an agent the person the run acts for may
// not read: a run can do what its agent's grants allow and its requester
// may do, never more.
func (p *Platform) callLimits(parent runs.Run, agent string) (call.Limits, error) {
	lim := p.cfg.Limits
	c, err := p.contextOfRun(parent)
	if err != nil {
		return lim, err
	}
	lim.MaxDepth = c.Settings.Ceilings.Depth(lim.MaxDepth)
	if c.Person != "" && !p.Seer(p.byPolicy(parent.Tenant, c.Person)).Agent(agent) {
		return lim, fmt.Errorf("%w: %s, whom this run acts for, may not read %q", ErrForbidden, p.NameOf(parent.Tenant, c.Person), agent)
	}
	return lim, nil
}

// PersonContext is the caller's own context.
func (p *Platform) PersonContext(who auth.Principal) (personctx.Context, error) {
	if who.Kind == auth.Machine {
		return personctx.Context{}, fmt.Errorf("%w: a machine has no context of its own", ErrForbidden)
	}
	return p.PersonContexts.Get(who.Tenant, who.Subject)
}

// SetPersonContext replaces the caller's own context. Every tool server's
// credential reference must be under one of the caller's own starts, as a
// credential they connect must (System person_refs).
func (p *Platform) SetPersonContext(_ context.Context, who auth.Principal, in personctx.Input) (personctx.Context, error) {
	if who.Kind == auth.Machine {
		return personctx.Context{}, fmt.Errorf("%w: a machine has no context of its own; each person sets theirs", ErrForbidden)
	}
	if err := in.Check(); err != nil {
		return personctx.Context{}, err
	}
	for _, t := range in.ToolServers {
		if t.OAuth != "" {
			endpoint, err := p.oauthResource(who.Tenant, who.Subject, t.OAuth)
			if err != nil || t.URL != endpoint || t.Credential != "" {
				return personctx.Context{}, fmt.Errorf("%w: OAuth connection does not match this server", personctx.ErrInvalid)
			}
		}
		if p.cfg.RequirePrimaryPerson && t.Credential != "" {
			return personctx.Context{}, errCredentialConsent
		}
		if t.Credential != "" && !p.refAllowed(who.Tenant, who.Subject, t.Credential) {
			return personctx.Context{}, fmt.Errorf("%w: MCP %q: %w", personctx.ErrInvalid, t.Name, errPersonRef)
		}
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "person_context.set", Resource: "person_context", ID: who.Subject, Subject: who.Subject, Route: "PUT /api/me/context", Rule: string(auth.RunsWrite)})
	if err != nil {
		return personctx.Context{}, err
	}
	out, err := p.PersonContexts.Set(who.Tenant, who.Subject, in, p.now())
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
	return out, err
}
