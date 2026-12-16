package platform

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

// A turn builds its definitions from approved local schemas. Only an actual
// tool call connects to an MCP server, with the credential named in that call.
type projectAccountTool struct {
	p        *Platform
	req      runtime.Request
	person   string
	server   personctx.ToolServer
	def      sdktypes.ToolDef
	accounts map[string]connectionauth.Credential
	nested   bool
}

// liveProjectCredentials is the accounts a run may use now: only a root run
// acting for person, filed in a project, with the project's credential
// grant, or the personal grant of its owner's Personal project, as resolved
// at this moment.
func (p *Platform) liveProjectCredentials(ctx context.Context, req runtime.Request, person string, server personctx.ToolServer) ([]string, error) {
	run, err := p.Runs.Get(req.Tenant, req.RunID)
	if err != nil {
		return nil, err
	}
	tree := p.Projects.Tree(req.Tenant)
	if run.Parent != "" || personOf(run.Actor) != person || run.Project == "" || !tree.Has(run.Project) {
		return nil, nil
	}
	live, err := p.resolveRunSettings(ctx, req.Tenant, run.Project, tree.Ancestors(run.Project), person)
	if err != nil {
		return nil, err
	}
	if !live.Ceilings.AllowsToolServer(server.Host()) {
		return nil, nil
	}
	return live.Ceilings.Credentials, nil
}

func (p *Platform) projectAccountTools(ctx context.Context, req runtime.Request, person string, server personctx.ToolServer, approved []toolprovider.Tool, pinned []string) ([]sdktypes.Tool, string, error) {
	grantNote := server.Name + " has approved tools but no eligible project credential grant. Use a private conversation in a project that allows the connected account. The workspace operator sets run.ceilings.credentials for that project, or workspace.run.personal_accounts for each person's own Personal project."
	if len(pinned) == 0 {
		return nil, grantNote, nil
	}
	live, err := p.liveProjectCredentials(ctx, req, person, server)
	if err != nil {
		return nil, "", err
	}
	if len(live) == 0 {
		return nil, grantNote, nil
	}
	creds, err := p.ConnectionAuth.Credentials(ctx, req.Tenant, person)
	if err != nil {
		return nil, "", err
	}
	connected := false
	accounts := map[string]connectionauth.Credential{}
	for _, c := range creds {
		if c.Provider != server.OAuth || c.Resource != server.URL {
			continue
		}
		connected = true
		pinnedIndex := slices.Index(pinned, c.ID)
		if pinnedIndex >= 0 && slices.Contains(live, c.ID) {
			selector := c.Label + "/" + c.ID
			if p.cfg.ProtectedChat != nil {
				// Index the durable run's full allow-list. Disconnecting or
				// removing another account cannot move this account's selector.
				selector = fmt.Sprintf("%s #%d", c.Label, pinnedIndex+1)
			}
			accounts[selector] = c
		}
	}
	if !connected {
		return nil, server.Name + " has no connected account for this service. Reconnect in Settings > Plugins.", nil
	}
	if len(accounts) == 0 {
		return nil, grantNote, nil
	}
	server.Tools = approved
	out := make([]sdktypes.Tool, 0, len(approved))
	selectors := slices.Sorted(maps.Keys(accounts))
	for _, tool := range approved {
		def, err := mcptools.ApprovedDefinition(personProviderPrefix+server.Name, tool, slog.New(slog.DiscardHandler))
		if err != nil {
			return nil, "", err
		}
		params := &def.Parameters
		_, nested := params.Properties["account"]
		if nested {
			upstream := sdktypes.PropertyDef{Type: params.Type, Properties: params.Properties, Required: params.Required}
			params.Properties = map[string]sdktypes.PropertyDef{"arguments": upstream}
			params.Required = []string{"arguments"}
		}
		if params.Properties == nil {
			params.Properties = map[string]sdktypes.PropertyDef{}
		}
		params.Properties["account"] = sdktypes.PropertyDef{Type: "string", Enum: selectors, Description: "Select the connected account for this call."}
		params.Required = append(params.Required, "account")
		t := &projectAccountTool{p: p, req: req, person: person, server: server, def: def, accounts: accounts, nested: nested}
		out = append(out, &personServerTool{Tool: t, p: p, req: req, server: server, person: person})
	}
	return out, "", nil
}
func (t *projectAccountTool) Definition() sdktypes.ToolDef { return t.def }

func (t *projectAccountTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	result, err := t.ExecuteRich(ctx, args)
	return mcptools.TextProjection(result), err
}

// selectedAccount accepts a legacy selector from a parked tool call as long
// as the exact credential is still eligible. Only the run's aliases are offered.
func (t *projectAccountTool) selectedAccount(selector string) (connectionauth.Credential, bool) {
	if cred, ok := t.accounts[selector]; ok {
		return cred, true
	}
	for _, cred := range t.accounts {
		if selector == cred.Label+"/"+cred.ID {
			return cred, true
		}
	}
	return connectionauth.Credential{}, false
}

func (t *projectAccountTool) ExecuteRich(ctx context.Context, args map[string]any) (result sdktypes.ToolResult, resultErr error) {
	selector, _ := args["account"].(string)
	cred, ok := t.selectedAccount(selector)
	if !ok {
		return result, ErrForbidden
	}
	var upstream map[string]any
	if t.nested {
		var ok bool
		upstream, ok = args["arguments"].(map[string]any)
		if !ok || len(args) != 2 {
			return result, personctx.ErrInvalid
		}
	} else {
		upstream = maps.Clone(args)
		delete(upstream, "account")
	}
	// The initial check happens before discovery. The source repeats it for
	// every authenticated protocol request, including retries and tools/call.
	check := func(ctx context.Context) error {
		live, err := t.p.liveProjectCredentials(ctx, t.req, t.person, t.server)
		if err != nil {
			return err
		}
		if !slices.Contains(live, cred.ID) {
			return ErrForbidden
		}
		return t.p.requireApprovedPersonServer(ctx, t.req, t.person, t.server)
	}
	if err := check(ctx); err != nil {
		return result, err
	}
	info, _ := sdktypes.ToolCallInfoFromContext(ctx)
	change := audit.Change{
		Action: "credential.use", Resource: "credential", ID: cred.ID,
		Subject: t.person, Agent: t.req.Agent(),
		After: map[string]string{"tool": t.def.Name, "run": t.req.RunID, "call": info.ID},
	}
	attempt, err := t.p.BeginAudit(auth.Principal{Kind: auth.User, Tenant: t.req.Tenant, Subject: t.person}, change)
	if err != nil {
		return result, err
	}
	defer func() { t.p.finishOperationsAudit(attempt, resultErr) }()
	source := mcptools.NewTokenSource(func(ctx context.Context) (mcptools.Secret, error) {
		if err := check(ctx); err != nil {
			return mcptools.Secret{}, err
		}
		value, err := t.p.ConnectionAuth.CredentialToken(ctx, t.req.Tenant, t.person, t.server.OAuth, t.server.URL, cred.ID)
		return mcptools.NewSecret(value), err
	})
	prov := toolprovider.Provider{Tenant: t.req.Tenant, Name: personProviderPrefix + t.server.Name, Transport: toolprovider.TransportHTTP, Endpoint: t.server.URL, CredentialScope: toolprovider.ScopePerson}
	session, err := mcptools.Connect(ctx, prov,
		mcptools.WithHTTPClient(t.p.personHTTPClient()),
		mcptools.WithReviewedPersonalTools(t.server.Tools),
		mcptools.WithLogger(slog.New(slog.DiscardHandler)),
		mcptools.WithPersonCredential(mcptools.PersonCredential{Source: source}),
	)
	if err != nil {
		return result, err
	}
	defer func() { _ = session.Close() }()
	tools, err := session.Toolset(ctx, toolprovider.Snapshot{Tenant: prov.Tenant, Provider: prov.Name, Tools: t.server.Tools}, toolprovider.GrantWrite)
	if err != nil {
		return result, err
	}
	tool, err := tools.Lookup(t.def.Name)
	if err != nil {
		return result, err
	}
	rich, ok := tool.(sdktypes.RichTool)
	if !ok {
		return result, mcptools.ErrHeldBack
	}
	return rich.ExecuteRich(ctx, upstream)
}
