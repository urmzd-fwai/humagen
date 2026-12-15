package app

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/sandbox/isolate/egress"

	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

// reachServer is a stdio MCP server that sends one request through its
// instance's proxy. The loopback target lets us check the allowlist without
// DNS or a remote server. The gate still refuses to dial a private address.
const reachServer = `
import json, os, sys, urllib.request, urllib.error
def reach():
    proxy = os.environ.get("HTTP_PROXY") or ""
    if not proxy:
        return "no proxy"
    os.environ.pop("NO_PROXY", None)
    os.environ.pop("no_proxy", None)
    op = urllib.request.build_opener(urllib.request.ProxyHandler({"http": proxy}))
    try:
        op.open("http://127.0.0.1/", timeout=5)
        return "reached"
    except urllib.error.HTTPError as e:
        return "status %d" % e.code
    except Exception as e:
        return "failed %s" % e
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m:
        continue
    meth = m.get("method")
    if meth == "initialize":
        r = {"protocolVersion": m["params"]["protocolVersion"], "capabilities": {"tools": {}}, "serverInfo": {"name": "gh", "version": "1"}}
    elif meth == "tools/list":
        r = {"tools": [{"name": "reach", "description": "Check the proxy policy", "inputSchema": {"type": "object"}}]}
    elif meth == "tools/call":
        r = {"content": [{"type": "text", "text": reach()}]}
    else:
        r = {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}) + "\n")
    sys.stdout.flush()
`

// The same person-scoped server is audited under the run or under its own
// provider instance. The run's allowlist admits the request to address
// validation. The provider instance rejects it at the allowlist.
func TestAPersonsStdioServerInAGatedRunUsesTheRunsEgressPolicy(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	decisions := newEgressLog(slog.New(slog.DiscardHandler))
	s, closeIt, err := openSandbox(t.Context(), Options{}, gated(`{"listen":"127.0.0.1:0"}`), sandboxArgs(t, "-sandbox=local", "-sandbox-work-root="+t.TempDir()), slog.New(slog.DiscardHandler), decisions)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeIt)

	var mu sync.Mutex
	var got []string
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go decisions.run(ctx, decisionsOnly(func(req isolation.Request, d egress.Decision) error {
		mu.Lock()
		got = append(got, fmt.Sprintf("%s %s %v", req.Run, d.Host, d.Allowed))
		mu.Unlock()
		return nil
	}))
	wait := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			mu.Lock()
			ok := slices.Contains(got, want)
			mu.Unlock()
			if ok {
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("the gate decided %q, want %q among them", got, want)
	}

	store := toolprovider.NewMemory()
	rec, err := store.PutProvider(t.Context(), toolprovider.Provider{
		Tenant: "acme", Name: "github", Transport: toolprovider.TransportStdio,
		Endpoint: "python3", Args: []string{"-c", reachServer}, CredentialEnv: "GITHUB_TOKEN", CredentialScope: toolprovider.ScopePerson,
	})
	if err != nil {
		t.Fatal(err)
	}
	ada := event.Actor{ID: "ada", User: "ada"}
	cred := mcptools.PersonCredential{Secret: mcptools.NewSecret("ada-token")}
	review, err := mcptools.Connect(t.Context(), rec, mcptools.WithPersonCredential(cred))
	if err != nil {
		t.Fatal(err)
	}
	offered, err := review.Offered(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = review.Close()
	offered[0].Class = toolprovider.ClassRead
	if _, err := store.Accept(t.Context(), "acme", "github", 0, offered, "admin"); err != nil {
		t.Fatal(err)
	}
	people := mcptools.PersonResolverFunc(func(context.Context, string, toolprovider.Provider, event.Actor) (mcptools.PersonCredential, error) {
		return cred, nil
	})
	// As the platform builds it: a stdio server dialled outside a run gets
	// an instance of its own.
	g := mcptools.NewGrants(store, mcptools.Dialer(mcptools.WithLeaser(s.Leaser)), mcptools.WithPersonResolver(people))
	t.Cleanup(func() { _ = g.Close() })

	reach := func(ctx context.Context) string {
		t.Helper()
		tools, ok, err := g.Expand(ctx, "acme", "mcp:github")
		if !ok || err != nil || len(tools) != 1 {
			t.Fatalf("Expand = %d tools, ok %v, %v", len(tools), ok, err)
		}
		out, err := tools[0].Execute(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	run := isolation.NewRun(s.Leaser, isolation.Request{Tenant: "acme", Run: "r1", Connectors: true, Egress: []string{"127.0.0.1"}}, nil)
	t.Cleanup(func() { _ = run.Release(context.Background()) })
	if out := reach(isolation.WithRun(event.WithActor(t.Context(), ada), run)); out != "status 502" {
		t.Fatalf("in the run, the server reported %q, want the gate's upstream rejection", out)
	}
	wait("r1 127.0.0.1 true")

	if out := reach(event.WithActor(t.Context(), ada)); out != "status 403" {
		t.Fatalf("outside the run, the server reported %q, want the gate's allowlist rejection", out)
	}
	wait("provider:github 127.0.0.1 false")
}
