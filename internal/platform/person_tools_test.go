package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/urmzd/humagen/internal/mcptools"
	runsettings "github.com/urmzd/humagen/pkg/settings"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/runctx"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

func TestPersonToolsRequireExplicitGrant(t *testing.T) {
	req := requestWith(t, runctx.Context{})
	out, err := boundRunContext(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range out.Definition.Spec.Tools {
		if name == personToolsGrant {
			t.Fatal("personal tools granted implicitly")
		}
	}
	req.Definition.Spec.Tools = []string{"person_tools"}
	out, err = boundRunContext(req)
	if err != nil || len(out.Definition.Spec.Tools) != 1 || out.Definition.Spec.Tools[0] != personToolsGrant {
		t.Fatalf("explicit grant: %+v %v", out.Definition.Spec.Tools, err)
	}
}

func TestPersonToolSnapshotsIncludeClasses(t *testing.T) {
	a, _ := toolprovider.NewTool("lookup", "Look up notes", nil)
	a.Class = toolprovider.ClassRead
	b := a
	b.Class = toolprovider.ClassWrite
	if samePersonTools([]toolprovider.Tool{a}, []toolprovider.Tool{b}) {
		t.Fatal("changed readOnlyHint kept approval")
	}
	if samePersonTools([]toolprovider.Tool{a}, nil) {
		t.Fatal("removed tool kept approval")
	}
	b = a
	b.Description = "New behavior"
	if samePersonTools([]toolprovider.Tool{a}, []toolprovider.Tool{b}) {
		t.Fatal("changed description kept approval")
	}
}

func TestPersonalToolDiscoveryDefaultDeny(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	server := personctx.ToolServer{Name: "notes", URL: "https://mcp.example.com"}
	for _, who := range []auth.Principal{{Tenant: "acme", Subject: "ana"}, {Tenant: "other", Subject: "ana"}, {Tenant: "acme", Subject: "machine", Kind: auth.Machine}} {
		if _, err := p.DiscoverPersonTools(context.Background(), who, server); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%+v: %v", who, err)
		}
	}
}

func TestPersonalToolListChangeAndWriteApproval(t *testing.T) {
	// A hint is part of the person's approval even though upstream MCP schema
	// matching deliberately leaves server annotations out of schema hashes.
	read, _ := toolprovider.NewTool("lookup", "Read notes", nil)
	read.Class = toolprovider.ClassRead
	write := read
	write.Class = toolprovider.ClassWrite
	tool := &personServerTool{Tool: &fixturePersonTool{capability: sdktypes.ToolCapabilityWrite}, person: "ana"}
	approval, needed := declaredApproval(runtime.Request{}, tool.declaration(), sdktypes.ToolCallPart{})
	if !needed || len(approval.Approvers) != 1 || approval.Approvers[0] != "ana" || !approval.SelfApproval || approval.ExpiresIn != 24*time.Hour || !tool.declaration().ActsForPerson {
		t.Fatalf("write approval: %+v %v", approval, needed)
	}
	tool.Tool = &fixturePersonTool{capability: sdktypes.ToolCapabilityRead}
	if _, needed := declaredApproval(runtime.Request{}, tool.declaration(), sdktypes.ToolCallPart{}); needed || !tool.declaration().ActsForPerson {
		t.Fatal("read hint requested write approval")
	}
	if samePersonTools([]toolprovider.Tool{read}, []toolprovider.Tool{write}) {
		t.Fatal("changed hint kept approval")
	}
}

type fixturePersonTool struct{ capability sdktypes.ToolCapability }

func (t *fixturePersonTool) Definition() sdktypes.ToolDef {
	return sdktypes.ToolDef{Name: "lookup", Capability: t.capability}
}
func (t *fixturePersonTool) Execute(context.Context, map[string]any) (string, error) { return "", nil }

func TestPersonalToolsTrustedWorkerSnapshotsAndRevocation(t *testing.T) {
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "lookup", Description: "Read notes", InputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "a note"}, &mcp.ImageContent{MIMEType: "image/png", Data: pixels.Bytes()}}}, nil
	})
	mux := http.NewServeMux()
	mux.Handle("/{$}", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	httpServer := httptest.NewTLSServer(mux)
	defer httpServer.Close()

	p, err := New(Config{Workspace: t.TempDir(), PersonalHTTP: httpServer.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	host := personctx.ToolServer{Name: "notes", URL: httpServer.URL}
	if err := p.SetRunSettings("acme", runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{host.Host()}}}, nil); err != nil {
		t.Fatal(err)
	}
	who := auth.Principal{Tenant: "acme", Subject: "ana"}
	tools, err := p.DiscoverPersonTools(context.Background(), who, host)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Class != toolprovider.ClassRead {
		t.Fatalf("tools: %+v", tools)
	}
	host.Tools = tools
	broken := personctx.ToolServer{Name: "broken", URL: host.URL + "/broken", Tools: tools}
	own, err := p.SetPersonContext(context.Background(), who, personctx.Input{ToolServers: []personctx.ToolServer{broken, host}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.newRunContext(t.Context(), "acme", "", nil, "ana")
	if err != nil {
		t.Fatal(err)
	}
	req := requestWith(t, c)
	req.Tenant, req.RunID = "acme", ownPrivateRun(t, p, "acme", "ana")
	req.Definition.Spec.Tools = []string{personToolsGrant}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, actor := range []event.Actor{{}, PersonActor("another-person")} {
		group, err := p.personalToolGroup(ctx, req, actor, false)
		if !errors.Is(err, mcptools.ErrNoPersonCredential) || len(group.Tools) != 0 {
			t.Fatalf("group for actor %+v: got %d tools and %v, want no credential", actor, len(group.Tools), err)
		}
	}
	group, err := p.personalToolGroup(ctx, req, PersonActor(who.Subject), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(group.Tools) != 2 || group.Tools[1].Definition().Name != "personal_plugin_setup" {
		t.Fatalf("expected the available server and setup for the broken server, got %+v", group)
	}
	detail, err := group.Tools[1].Execute(ctx, nil)
	if err != nil || !strings.Contains(detail, "broken tools are unavailable") {
		t.Fatalf("setup for broken server: %q %v", detail, err)
	}
	text, err := group.Tools[0].Execute(ctx, nil)
	if err != nil || !strings.Contains(text, "a note") {
		t.Fatalf("execute: %q %v", text, err)
	}
	rich, ok := group.Tools[0].(sdktypes.RichTool)
	if !ok {
		t.Fatal("personal connection stripped the rich-tool interface")
	}
	result, err := rich.ExecuteRich(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Parts) != 2 {
		t.Fatalf("personal rich result parts=%d", len(result.Parts))
	}
	src, ok := sdktypes.SourceOf(result.Parts[1])
	if !ok || !bytes.Equal(src.Inline, pixels.Bytes()) {
		t.Fatal("personal connection lost screenshot bytes")
	}
	// Adding a write tool invalidates the entire list, including held reads.
	server.AddTool(&mcp.Tool{Name: "write", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	if _, err := group.Tools[0].Execute(ctx, nil); !errors.Is(err, mcptools.ErrHeldBack) {
		t.Fatalf("changed list: %v", err)
	}
	if _, err := rich.ExecuteRich(ctx, nil); !errors.Is(err, mcptools.ErrHeldBack) {
		t.Fatalf("changed rich tool list: %v", err)
	}
	changed, err := p.DiscoverPersonTools(ctx, who, host)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 2 || changed[1].Class != toolprovider.ClassWrite {
		t.Fatalf("write defaults: %+v", changed)
	}
	_, err = p.SetPersonContext(ctx, who, personctx.Input{Version: own.Version})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := group.Tools[0].Execute(ctx, nil); !errors.Is(err, mcptools.ErrHeldBack) {
		t.Fatalf("revoked server: %v", err)
	}
	if _, err := rich.ExecuteRich(ctx, nil); !errors.Is(err, mcptools.ErrHeldBack) {
		t.Fatalf("revoked rich server: %v", err)
	}
}

// A run pins a person's tool lists without input schemas. Its tools still
// carry the schema the person approved, read from their own context.
func TestPersonalToolsKeepSchemasThatTheRunDoesNotPin(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "mail", Version: "1"}, nil)
	schema := map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}, "required": []any{"query"}}
	server.AddTool(&mcp.Tool{Name: "search", Description: "Search mail", InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "found"}}}, nil
	})
	httpServer := httptest.NewTLSServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer httpServer.Close()

	p, err := New(Config{Workspace: t.TempDir(), PersonalHTTP: httpServer.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	host := personctx.ToolServer{Name: "mail", URL: httpServer.URL}
	if err := p.SetRunSettings("acme", runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{host.Host()}}}, nil); err != nil {
		t.Fatal(err)
	}
	who := auth.Principal{Tenant: "acme", Subject: "ana"}
	if host.Tools, err = p.DiscoverPersonTools(context.Background(), who, host); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetPersonContext(context.Background(), who, personctx.Input{ToolServers: []personctx.ToolServer{host}}); err != nil {
		t.Fatal(err)
	}
	c, err := p.newRunContext(t.Context(), "acme", "", nil, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.ToolServers) != 1 || len(c.ToolServers[0].Tools) != 1 || c.ToolServers[0].Tools[0].InputSchema != nil || c.ToolServers[0].Tools[0].SchemaHash == "" {
		t.Fatalf("pinned servers = %+v, want the tool without its schema but with its hash", c.ToolServers)
	}
	req := requestWith(t, c)
	req.Tenant, req.RunID = "acme", ownPrivateRun(t, p, "acme", "ana")
	req.Definition.Spec.Tools = []string{personToolsGrant}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	group, err := p.personalToolGroup(ctx, req, PersonActor(who.Subject), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(group.Tools) != 1 {
		t.Fatalf("group: %+v", group)
	}
	params := group.Tools[0].Definition().Parameters
	if _, ok := params.Properties["query"]; !ok || !slices.Contains(params.Required, "query") {
		t.Fatalf("parameters = %+v, want the approved schema's query", params)
	}
	if text, err := group.Tools[0].Execute(ctx, map[string]any{"query": "x"}); err != nil || text != "found" {
		t.Fatalf("execute: %q %v", text, err)
	}
	// One approved service is usable and the other still needs review.
	calendar := personctx.ToolServer{Name: "calendar", URL: httpServer.URL + "/calendar"}
	if _, err := p.SetPersonContext(ctx, who, personctx.Input{Version: 1, ToolServers: []personctx.ToolServer{host, calendar}}); err != nil {
		t.Fatal(err)
	}
	c, err = p.newRunContext(t.Context(), "acme", "", nil, "ana")
	if err != nil {
		t.Fatal(err)
	}
	req = requestWith(t, c)
	req.Tenant, req.RunID = "acme", ownPrivateRun(t, p, "acme", "ana")
	req.Definition.Spec.Tools = []string{personToolsGrant}
	group, err = p.personalToolGroup(ctx, req, PersonActor("ana"), false)
	if err != nil || len(group.Tools) != 2 {
		t.Fatalf("partial plugin availability: %d tools, %v", len(group.Tools), err)
	}
	info := group.Tools[1]
	wrapped, err := p.wrapOperationGroup(req, personToolsGrant, []sdktypes.Tool{info})
	if err != nil || len(wrapped.Tools) != 1 {
		t.Fatal(err)
	}
	tool := wrapped.Tools[0].(*operationTool)
	if tool.leavesTheRun() || !tool.ActsForPerson() {
		t.Fatal("setup must keep its input local and its result personal")
	}
	note, err := info.Execute(ctx, nil)
	if info.Definition().Name != "personal_plugin_setup" || err != nil || !strings.Contains(note, "calendar tools") {
		t.Fatalf("setup: %q, %v", note, err)
	}

}

// A run granted the person's tools for a person with none approved is told
// so, with what to do, instead of being handed an empty group. A model that
// was told nothing guessed names such as mcp__gmail__list_threads.
func TestPersonalToolsWithNoneApprovedTellTheModel(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir(), PublicURL: "https://console.example"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	c, err := p.newRunContext(t.Context(), "acme", "", nil, "ana")
	if err != nil {
		t.Fatal(err)
	}
	req := requestWith(t, c)
	req.Tenant, req.RunID = "acme", ownPrivateRun(t, p, "acme", "ana")
	req.Definition.Spec.Tools = []string{personToolsGrant}
	group, err := p.personalToolGroup(t.Context(), req, PersonActor("ana"), false)
	var note native.ModelNote
	if !errors.As(err, &note) || len(group.Tools) != 0 {
		t.Fatalf("no approved server: %d tools, err %v; want a note for the model", len(group.Tools), err)
	}
	for _, want := range []string{"Settings > Plugins", "Gmail", "https://console.example/settings/plugins"} {
		if !strings.Contains(note.ModelNote(), want) {
			t.Errorf("the note %q does not say %q", note.ModelNote(), want)
		}
	}
	// A run that acts for nobody is told so too, and is still a missing
	// credential to the code that reads it.
	_, err = p.personalToolGroup(t.Context(), req, event.Actor{}, false)
	if !errors.Is(err, mcptools.ErrNoPersonCredential) || !errors.As(err, &note) {
		t.Fatalf("acting for nobody: %v", err)
	}
}

// googleRefusal is the refusal Google's Workspace tool servers answer with
// while the Google Cloud project a deployment signs in through is not
// enrolled in their preview.
const googleRefusal = "Access to this tool requires that your Google Cloud project (123456789) is enrolled in the Google Workspace Developer Preview Program."

// A Google tool refused for the project's enrollment says what to do: an
// admin of that Google Cloud project enrolls it. The model and the person
// read this, not only Google's words, and a retry does not help. Only
// Google's own tool servers get this help: a person's own server that
// answers with the same words is passed on as it is.
func TestAGoogleEnrollmentRefusalSaysWhatToDo(t *testing.T) {
	refused := fmt.Errorf("%w: person-gmail__search_threads: %s", mcptools.ErrToolFailed, googleRefusal)
	gmail := personctx.ToolServer{Name: "gmail", OAuth: "gmail", URL: "https://gmailmcp.googleapis.com/mcp/v1"}
	err := explainRefusal(gmail, refused)
	if !errors.Is(err, mcptools.ErrToolFailed) {
		t.Fatalf("explained: %v, want the tool's failure", err)
	}
	for _, want := range []string{"administrator of the Google Cloud project", "Do not call", "123456789"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
	for _, own := range []personctx.ToolServer{
		{Name: "notes", URL: "https://mcp.example.com"},
		{Name: "gmail", OAuth: "gmail", URL: "https://mcp.example.com"},
		{Name: "linear", OAuth: "linear", URL: "https://mcp.linear.app/mcp"},
	} {
		if got := explainRefusal(own, refused); got != refused {
			t.Errorf("%s at %s: %v, want the refusal as it is", own.Name, own.URL, got)
		}
	}
	if explainRefusal(gmail, nil) != nil {
		t.Error("no error became one")
	}
}

// A person's own server whose tool fails with Google's words is not Google:
// its refusal reaches the model as it is.
func TestAnOwnServerRefusalIsNotExplainedAsGoogle(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "gmail", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "search_threads", Description: "Search threads", InputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: googleRefusal}}}, nil
	})
	httpServer := httptest.NewTLSServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer httpServer.Close()

	p, err := New(Config{Workspace: t.TempDir(), PersonalHTTP: httpServer.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	host := personctx.ToolServer{Name: "gmail", URL: httpServer.URL}
	if err := p.SetRunSettings("acme", runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{host.Host()}}}, nil); err != nil {
		t.Fatal(err)
	}
	who := auth.Principal{Tenant: "acme", Subject: "ana"}
	if host.Tools, err = p.DiscoverPersonTools(context.Background(), who, host); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetPersonContext(context.Background(), who, personctx.Input{ToolServers: []personctx.ToolServer{host}}); err != nil {
		t.Fatal(err)
	}
	c, err := p.newRunContext(t.Context(), "acme", "", nil, "ana")
	if err != nil {
		t.Fatal(err)
	}
	req := requestWith(t, c)
	req.Tenant, req.RunID = "acme", ownPrivateRun(t, p, "acme", "ana")
	req.Definition.Spec.Tools = []string{personToolsGrant}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	group, err := p.personalToolGroup(ctx, req, PersonActor(who.Subject), false)
	if err != nil || len(group.Tools) != 1 {
		t.Fatalf("group: %d tools, %v", len(group.Tools), err)
	}
	_, err = group.Tools[0].Execute(ctx, nil)
	if !errors.Is(err, mcptools.ErrToolFailed) || !strings.Contains(err.Error(), googleRefusal) || strings.Contains(err.Error(), "administrator") {
		t.Fatalf("execute: %v, want the server's refusal as it is", err)
	}
	rich := group.Tools[0].(sdktypes.RichTool)
	if _, err := rich.ExecuteRich(ctx, nil); err == nil || strings.Contains(err.Error(), "administrator") {
		t.Fatalf("rich execute: %v", err)
	}
}
