package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/threads"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

const personToolsGrant = "mcp:person_tools:write"

// personProviderPrefix starts the provider name of a person's plugin
// server, and so the name of each of its tools (toolprovider.QualifiedName).
const personProviderPrefix = "person-"

// toolPersonalPluginSetup is the tool that says why a person's plugin tool
// is missing, offered beside the tools that work.
const toolPersonalPluginSetup = "personal_plugin_setup"

// errNoPersonTools is a run granted the person's tools for a person who has
// approved none: no connected server, none whose tools they approved, or none
// this workspace allows.
var errNoPersonTools = errors.New("platform: the person has no connected account with approved tools")

// personToolsNote is what the model is told when it has none of the
// person's tools, so it says what to do instead of guessing tool names.
const personToolsNote = "No personal plugin tools, such as Gmail, Google Calendar or Notion, are available to this run. " +
	"If the person asks for one, ask them to check the account and its approved tools in Settings > Plugins."

// actingForNobodyNote is what the model is told when the run acts for no
// person, so it has no person's tools.
const actingForNobodyNote = "These tools use the accounts of the person a request is made for, and this request was made for no one."

// errNotAlone refuses a person's own tools in a conversation someone else
// may read.
var errNotAlone = errors.New("platform: a person's plugins work only in a conversation they alone read")

// notAloneNote is what the model is told when someone besides the person
// may read the conversation, so it says where to ask instead.
const notAloneNote = "The person's plugins work only in a conversation they alone read, and others may read this one, so you have none of their tools here. " +
	"Tell them to ask you in a direct message, or in a private conversation of their own in the console, and you can use their plugins there."

// calledRunNote is what the model is told when another agent called the
// run: a called run acts for nobody, so it has no person's tools, whoever
// started the conversation. The person can ask this agent themselves.
const calledRunNote = "These tools use the accounts of the person a request is made for. Another agent called you, so this request acts for no one and you have none of their tools. " +
	"Tell the agent that called you, so it can use the person's tools itself or tell the person to ask you directly."

// A personal server's MCP client stays in the trusted worker. Credentials use
// the same resolver and person-scoped session option as workspace providers.
func (p *Platform) personToolResolver() mcptools.Resolver {
	if p.cfg.Ext.Resolver != nil {
		return p.cfg.Ext.Resolver
	}
	return mcptools.EnvResolver()
}

type personBearer struct {
	secret mcptools.Secret
	check  func(context.Context) error
	next   http.RoundTripper
}

func (t personBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.check != nil {
		if err := t.check(r.Context()); err != nil {
			return nil, err
		}
	}
	r = r.Clone(r.Context())
	if !t.secret.Empty() {
		r.Header.Set("Authorization", "Bearer "+t.secret.Reveal())
	}
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}
	return next.RoundTrip(r)
}

// DiscoverPersonTools previews a bounded tool list for the authenticated
// caller. Saving that list is the person's explicit approval.
func (p *Platform) DiscoverPersonTools(ctx context.Context, who auth.Principal, server personctx.ToolServer) ([]toolprovider.Tool, error) {
	return p.ReviewPersonTools(ctx, who, server, "")
}

// ReviewPersonTools reviews a server using the signed-in person's selected
// credential. This selection applies only to their interactive review.
func (p *Platform) ReviewPersonTools(ctx context.Context, who auth.Principal, server personctx.ToolServer, credentialID string) ([]toolprovider.Tool, error) {
	if who.Kind == auth.Machine {
		return nil, ErrForbidden
	}
	if err := (personctx.Input{ToolServers: []personctx.ToolServer{server}}).Check(); err != nil {
		return nil, err
	}
	resolved, err := p.resolveSettings(who.Tenant, "", nil, who.Subject)
	if err != nil {
		return nil, err
	}
	if !resolved.Ceilings.AllowsToolServer(server.Host()) {
		return nil, fmt.Errorf("%w: %s", ErrForbidden, p.toolHostRefusal(resolved.Ceilings.ToolServers))
	}
	if p.cfg.RequirePrimaryPerson && server.Credential != "" {
		return nil, errCredentialConsent
	}
	if server.Credential != "" && !p.refAllowed(who.Tenant, who.Subject, server.Credential) {
		return nil, fmt.Errorf("%w: %w", personctx.ErrInvalid, errPersonRef)
	}
	return p.discoverPersonalServer(ctx, who.Tenant, who.Subject, server, credentialID)
}

func (p *Platform) discoverPersonToolsFor(ctx context.Context, tenant, person string, server personctx.ToolServer) ([]toolprovider.Tool, error) {
	return p.discoverPersonalServer(ctx, tenant, person, server, "")
}

func (p *Platform) discoverPersonalServer(ctx context.Context, tenant, person string, server personctx.ToolServer, credentialID string) ([]toolprovider.Tool, error) {
	if p.cfg.RequirePrimaryPerson {
		// Saved contexts can predate the provider-confirmed account requirement.
		if server.Credential != "" || (server.OAuth != "" && credentialID == "") {
			return nil, errCredentialConsent
		}
		if err := p.People.RequireActive(ctx, tenant, person); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Snapshot consent before resolving the bearer used by discovery.
	oauthClient := p.personOAuthHTTPClient(tenant, person, server)
	var secret mcptools.Secret
	var check func(context.Context) error
	if credentialID != "" {
		if server.Credential != "" || server.OAuth == "" || strings.HasPrefix(server.OAuth, "workspace-") {
			return nil, personctx.ErrInvalid
		}
		current := func(ctx context.Context) (string, error) {
			return p.ConnectionAuth.CredentialToken(ctx, tenant, person, server.OAuth, server.URL, credentialID)
		}
		value, err := current(ctx)
		if err != nil {
			return nil, err
		}
		secret = mcptools.NewSecret(value)
		// Each request must still have the same grant. A rotated token starts
		// a fresh review so the response filter covers every bearer sent.
		check = func(ctx context.Context) error {
			live, err := current(ctx)
			if err != nil || live != secret.Reveal() {
				return connectionauth.ErrReconnect
			}
			return nil
		}
		// Named accounts do not share the legacy provider-wide health record.
		oauthClient = p.personHTTPClient()
	} else if server.OAuth != "" {
		var err error
		secret, err = p.personalOAuth(ctx, tenant, person, server)
		if err != nil {
			return nil, err
		}
	}
	if server.Credential != "" {
		var err error
		secret, err = p.personToolResolver().Resolve(ctx, server.Credential)
		if err != nil {
			return nil, errors.New("personal tool credential could not be resolved")
		}
	}
	client := &http.Client{Transport: personBearer{secret: secret, check: check, next: oauthClient.Transport}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "humagen", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1, MaxEventSize: 1 << 20}, nil)
	if err != nil {
		return nil, errors.New("your MCP could not be reached")
	}
	defer func() { _ = cs.Close() }()
	out := []toolprovider.Tool{}
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return nil, errors.New("personal tool list could not be read")
		}
		if len(out) >= 64 {
			return nil, fmt.Errorf("%w: at most 64 tools per server", personctx.ErrInvalid)
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return nil, personctx.ErrInvalid
		}
		t, err := toolprovider.NewTool(tool.Name, tool.Description, schema)
		if err != nil {
			return nil, personctx.ErrInvalid
		}
		t.Class = toolprovider.ClassWrite
		if tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
			t.Class = toolprovider.ClassRead
		}
		out = append(out, t)
	}
	if check != nil {
		if err := check(ctx); err != nil {
			return nil, err
		}
	}
	if raw, err := json.Marshal(out); err != nil || (!secret.Empty() && strings.Contains(string(raw), secret.Reveal())) {
		return nil, errors.New("personal tool list contains credential material")
	}
	slices.SortFunc(out, func(a, b toolprovider.Tool) int { return strings.Compare(a.Name, b.Name) })
	// Apply the same bound before the response is returned or pinned to a run.
	if err := (personctx.Input{ToolServers: []personctx.ToolServer{{Name: server.Name, URL: server.URL, Tools: out}}}).Check(); err != nil {
		return nil, err
	}
	return out, nil
}

func samePersonTools(a, b []toolprovider.Tool) bool {
	return slices.EqualFunc(a, b, func(a, b toolprovider.Tool) bool {
		return a.Name == b.Name && a.SchemaHash == b.SchemaHash && a.Description == b.Description && a.Class == b.Class
	})
}

// personalToolGroup is the tools of the servers the person a run acts for
// connected and approved. Only a run a person's own request started gets
// them: a run another agent called (called: a subagent, a handoff or a
// delegation, at any depth) acts for nobody, whatever its caller's person,
// its own grant or its pinned context say (docs/architecture/security.md).
func (p *Platform) personalToolGroup(ctx context.Context, req runtime.Request, actor event.Actor, called bool) (native.ToolGroup, error) {
	if !slices.Contains(req.Definition.Spec.Tools, personToolsGrant) {
		return native.ToolGroup{}, ErrForbidden
	}
	if called {
		return native.ToolGroup{}, &notOffered{err: mcptools.ErrNoPersonCredential, note: calledRunNote}
	}
	// The catalog resolves the run's actor from its record or admission.
	// A pinned context can carry a caller's identity for policy checks only.
	person := personOf(actor)
	if person == "" {
		return native.ToolGroup{}, &notOffered{err: mcptools.ErrNoPersonCredential, note: actingForNobodyNote}
	}
	c, err := requestContext(req)
	if err != nil {
		return native.ToolGroup{}, err
	}
	if c.Person != person {
		return native.ToolGroup{}, mcptools.ErrNoPersonCredential
	}
	if err := p.aloneWith(req, person); err != nil {
		return native.ToolGroup{}, err
	}
	var out []sdktypes.Tool
	var notes []string
	for _, server := range c.ToolServers {
		if !c.Settings.Ceilings.AllowsToolServer(server.Host()) {
			continue
		}
		if len(server.Tools) == 0 {
			notes = append(notes, "Review and approve the "+server.Name+" tools in Settings > Plugins.")
			continue
		}
		// The run pinned the list without input schemas. The person's own
		// copy carries them, provided they have not revoked or changed it.
		own, err := p.PersonContexts.Get(req.Tenant, person)
		if err != nil {
			return native.ToolGroup{}, err
		}
		at := slices.IndexFunc(own.ToolServers, func(s personctx.ToolServer) bool {
			return s.Name == server.Name && s.URL == server.URL && s.Credential == server.Credential && s.OAuth == server.OAuth && samePersonTools(s.Tools, server.Tools)
		})
		if at < 0 {
			continue
		}
		approved := own.ToolServers[at].Tools
		if p.cfg.RequirePrimaryPerson && server.OAuth != "" {
			if strings.HasPrefix(server.OAuth, "workspace-") {
				continue
			}
			named, note, err := p.projectAccountTools(ctx, req, person, server, approved, c.Settings.Ceilings.Credentials)
			if err != nil {
				return native.ToolGroup{}, err
			}
			if note != "" {
				notes = append(notes, note)
			}
			out = append(out, named...)
			continue
		}
		tools, err := p.connectPersonalTools(ctx, req, person, server, approved)
		if err != nil {
			if ctx.Err() != nil {
				return native.ToolGroup{}, ctx.Err()
			}
			note := personServerUnavailable(server, err)
			notes = append(notes, note)
			p.log.Warn("platform: personal tools skipped", "server", server.Name, "reason", note)
			continue
		}
		out = append(out, tools...)
	}
	if len(out) == 0 || len(notes) > 0 {
		note := personToolsNote
		if len(notes) > 0 {
			note = strings.Join(notes, " ")
		}
		if link := p.consoleURL("/settings/plugins"); link != "" {
			note += " Give the person this setup link: " + link
		}
		if len(out) == 0 {
			return native.ToolGroup{}, &notOffered{err: errNoPersonTools, note: note}
		}
		// Other plugins can still work. Make the specific failures discoverable
		// without adding them to an unrelated plugin's schema or description.
		out = append(out, &pluginSetupTool{ToolFunc: sdktypes.ToolFunc{
			Def: sdktypes.ToolDef{Name: toolPersonalPluginSetup, Description: "Check setup for a personal plugin whose requested tool is missing.", Capability: sdktypes.ToolCapabilityRead, Parameters: schema(nil, nil)},
			Fn: func(_ context.Context, _ map[string]any) (string, error) {
				if err := p.aloneWith(req, person); err != nil {
					return "", err
				}
				return note, nil
			},
		}})
	}
	return native.ToolGroup{Name: personToolsGrant, Tools: out}, nil
}

type pluginSetupTool struct{ sdktypes.ToolFunc }

func (*pluginSetupTool) ActsForPerson() bool { return true }

func personServerUnavailable(server personctx.ToolServer, err error) string {
	name := server.Name
	if display, ok := connectionAlertName(server.OAuth); ok {
		name = display
	}
	switch {
	case errors.Is(err, connectionauth.ErrReconnect):
		return name + " needs to reconnect in Settings > Plugins."
	case errors.Is(err, mcptools.ErrHeldBack):
		return "Approve the updated " + name + " tool list in Settings > Plugins."
	default:
		return name + " tools are unavailable."
	}
}

func (p *Platform) connectPersonalTools(ctx context.Context, req runtime.Request, person string, server personctx.ToolServer, approved []toolprovider.Tool) ([]sdktypes.Tool, error) {
	offered, err := p.discoverPersonToolsFor(ctx, req.Tenant, person, server)
	if err != nil {
		return nil, err
	}
	if !samePersonTools(server.Tools, offered) {
		return nil, mcptools.ErrHeldBack
	}
	prov := toolprovider.Provider{Tenant: req.Tenant, Name: personProviderPrefix + server.Name, Transport: toolprovider.TransportHTTP, Endpoint: server.URL}
	opts := []mcptools.Option{mcptools.WithResolver(p.personToolResolver()), mcptools.WithHTTPClient(p.personOAuthHTTPClient(req.Tenant, person, server))}
	if server.OAuth != "" {
		prov.CredentialScope = toolprovider.ScopePerson
		source := mcptools.NewTokenSource(func(ctx context.Context) (mcptools.Secret, error) {
			return p.personalOAuth(ctx, req.Tenant, person, server)
		})
		opts = append(opts, mcptools.WithPersonCredential(mcptools.PersonCredential{Source: source}))
	}
	if server.Credential != "" {
		prov.CredentialScope = toolprovider.ScopePerson
		opts = append(opts, mcptools.WithPersonCredential(mcptools.PersonCredential{Ref: server.Credential}))
	}
	session, err := mcptools.Connect(ctx, prov, opts...)
	if err != nil {
		return nil, err
	}
	tools, err := session.Toolset(ctx, toolprovider.Snapshot{Tenant: req.Tenant, Provider: prov.Name, Tools: approved}, toolprovider.GrantWrite)
	if err != nil {
		_ = session.Close()
		return nil, err
	}
	context.AfterFunc(ctx, func() { _ = session.Close() })
	out := make([]sdktypes.Tool, 0, len(approved))
	for _, tool := range tools.All() {
		out = append(out, &personServerTool{Tool: tool, p: p, req: req, server: server, person: person})
	}
	return out, nil
}

// personServerTool is one tool of a server a person connected, checked
// against what the person approved each time it runs. What it declares
// (declaration) is read by the one wrapper every run tool passes through.
type personServerTool struct {
	sdktypes.Tool
	p      *Platform
	req    runtime.Request
	server personctx.ToolServer
	person string
}

// declaration is what a personal tool declares, as a registry tool would: it
// acts with the person's own account, and a call that is not a read waits
// for that person, who may be the one asking, for a day.
func (t *personServerTool) declaration() SystemTool {
	d := SystemTool{Name: t.Definition().Name, ActsForPerson: true}
	if t.Definition().Capability != sdktypes.ToolCapabilityRead {
		d.Approval = ToolApproval{Mode: ApprovalAlways, Approvers: []string{t.person}, SelfApproval: true, Expires: 24 * time.Hour, Prompt: t.approvalPrompt}
	}
	return d
}

func (t *personServerTool) approvalPrompt(q ApprovalCall) string {
	if named, ok := t.Tool.(*projectAccountTool); ok {
		selector, _ := q.Call.Arguments["account"].(string)
		if cred, ok := named.selectedAccount(selector); ok {
			return fmt.Sprintf("Allow %s to use %s with account %s (%s)?", q.Request.Agent(), q.Tool, cred.Label, cred.ID)
		}
		return "The requested account is unavailable. Reject this call."
	}
	return allowPrompt(q)
}

// aloneWith refuses a person's own tools unless that person alone reads the
// conversation run answers in: their own private console conversation, or
// a direct message with a surface's app (corpusAudienceOf's direct
// audience). Reads need no approval, so this is what keeps what a person's
// account returns from anyone else who reads the answer. A run whose record
// or conversation cannot be read is refused.
//
// What the agent reads must be the person's alone too: a conversation that
// holds a message from anyone else, someone removed from it or a
// conversation shared and then made private again, would let their words
// steer what is read with the person's account.
func (p *Platform) aloneWith(req runtime.Request, person string) error {
	refused := &notOffered{err: errNotAlone, note: notAloneNote}
	a, err := p.corpusAudienceOf(req)
	if err != nil || !a.direct() || a.person != person {
		return refused
	}
	run, err := p.Runs.Get(req.Tenant, req.RunID)
	if err != nil {
		return refused
	}
	if others, err := p.othersPosted(req.Tenant, run.Thread, person); err != nil || others {
		return refused
	}
	return nil
}

// aloneIn is aloneWith made of a conversation rather than a run, so it can
// be asked before the run exists: nil when person alone reads thread and
// nobody else has posted in it.
func (p *Platform) aloneIn(tenant, thread, person string) error {
	refused := &notOffered{err: errNotAlone, note: notAloneNote}
	a, err := p.threadAudience(tenant, thread, person)
	if err != nil || !a.direct() || a.person != person {
		return refused
	}
	if others, err := p.othersPosted(tenant, thread, person); err != nil || others {
		return refused
	}
	return nil
}

// othersPosted reports whether a conversation holds a message anyone but
// person posted: read from the thread's record (threads.PostedOnlyBy), or,
// for a record from before it kept who posted, from its messages, at most
// threads.MaxMessages a page at a time.
func (p *Platform) othersPosted(tenant, thread, person string) (bool, error) {
	if only, known, err := p.Threads.PostedOnlyBy(tenant, thread, person); err != nil {
		return false, err
	} else if known {
		return !only, nil
	}
	after := ""
	for range threads.MaxMessages/threads.MaxPage + 1 {
		msgs, next, err := p.Threads.Messages(tenant, thread, after, threads.MaxPage)
		if err != nil {
			return false, err
		}
		for _, m := range msgs {
			if m.By != person {
				return true, nil
			}
		}
		if next == "" {
			return false, nil
		}
		after = next
	}
	return true, nil
}

func (t *personServerTool) checkCurrent(ctx context.Context) error {
	if err := t.p.requireApprovedPersonServer(ctx, t.req, t.person, t.server); err != nil {
		return err
	}
	if _, named := t.Tool.(*projectAccountTool); named {
		return nil
	}
	offered, err := t.p.discoverPersonToolsFor(ctx, t.req.Tenant, t.person, t.server)
	if err != nil {
		return err
	}
	if !samePersonTools(offered, t.server.Tools) {
		return mcptools.ErrHeldBack
	}
	return nil
}

func (p *Platform) requireApprovedPersonServer(ctx context.Context, req runtime.Request, person string, server personctx.ToolServer) error {
	if p.cfg.RequirePrimaryPerson {
		if err := p.People.RequireActive(ctx, req.Tenant, person); err != nil {
			return err
		}
	}
	// The conversation may have been shared, or joined, since the tools
	// were offered.
	if err := p.aloneWith(req, person); err != nil {
		return err
	}
	own, err := p.PersonContexts.Get(req.Tenant, person)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(own.ToolServers, func(s personctx.ToolServer) bool {
		return s.Name == server.Name && s.URL == server.URL && s.Credential == server.Credential && s.OAuth == server.OAuth && samePersonTools(s.Tools, server.Tools)
	}) {
		return mcptools.ErrHeldBack
	}
	return nil
}

func (t *personServerTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	if err := t.checkCurrent(ctx); err != nil {
		return "", err
	}
	text, err := t.Tool.Execute(ctx, args)
	return text, explainRefusal(t.server, err)
}

func (t *personServerTool) ExecuteRich(ctx context.Context, args map[string]any) (sdktypes.ToolResult, error) {
	if err := t.checkCurrent(ctx); err != nil {
		return sdktypes.ToolResult{}, err
	}
	if rich, ok := t.Tool.(sdktypes.RichTool); ok {
		result, err := rich.ExecuteRich(ctx, args)
		return result, explainRefusal(t.server, err)
	}
	text, err := t.Tool.Execute(ctx, args)
	return sdktypes.TextResult(text), explainRefusal(t.server, err)
}

// googleEnrollment matches the refusal Google's Workspace tool servers
// (Gmail, Calendar, Drive, Docs, Sheets, Slides) answer every call with
// while the Google Cloud project a deployment signs in through is not
// enrolled in their preview. It is a setting of that project at Google.
var googleEnrollment = regexp.MustCompile(`(?i)requires that your Google Cloud project .{0,40}enrolled in the Google Workspace`)

// googleEnrollmentHelp says what to do about a googleEnrollment refusal, to
// the model and to the person who reads the failed step.
const googleEnrollmentHelp = "Google refused this tool because the Google Cloud project this workspace signs in to Google through is not enrolled in Google's Workspace preview for these tools. " +
	"An administrator of the Google Cloud project must enroll it at Google; Humagen cannot change this, and trying again does not help. " +
	"Do not call this account's tools again for this request. Tell the person, and ask them to pass this to their Google Cloud administrator."

// googleToolServer reports whether server is one of Google's Workspace tool
// servers: connected through a preset that signs in with the deployment's
// Google application, at that preset's own host. A person's own server is
// not, whatever it answers.
func googleToolServer(server personctx.ToolServer) bool {
	pr, ok := preset(server.OAuth)
	if !ok || pr.client != GoogleClient {
		return false
	}
	at, err := url.Parse(server.URL)
	want, werr := url.Parse(pr.Endpoint)
	return err == nil && werr == nil && at.Hostname() != "" && strings.EqualFold(at.Hostname(), want.Hostname())
}

// explainRefusal adds what to do to a refusal from one of Google's tool
// servers that a person can act on, keeping the tool's own words and error.
// Any other error, and any error from another server, is returned as it is.
func explainRefusal(server personctx.ToolServer, err error) error {
	if err != nil && googleToolServer(server) && googleEnrollment.MatchString(err.Error()) {
		return fmt.Errorf("%s Google said: %w", googleEnrollmentHelp, err)
	}
	return err
}

var _ sdktypes.RichTool = (*personServerTool)(nil)

func (p *Platform) personHTTPClient() *http.Client {
	base := http.DefaultClient
	if p.cfg.PersonalHTTP != nil {
		base = p.cfg.PersonalHTTP
	}
	client := *base
	client.Timeout = 30 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}
