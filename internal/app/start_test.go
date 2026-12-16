package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"

	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/spec"

	"github.com/urmzd/humagen/internal/platform"
)

func TestWebDirFindsBothCheckoutLayouts(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	readEnv := func(string) string { return "" }
	for _, name := range []string{"web", "console"} {
		dir := filepath.Join(root, "apps", name, "dist")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<title>Console</title>"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := filepath.Rel(root, webDir(readEnv)); err != nil || got != filepath.Join("apps", name, "dist") {
			t.Fatalf("webDir with %s built: %q, %v", name, got, err)
		}
	}
}

func TestStartWorksWithNothingConfigured(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HUMAGEN_HOME", home)
	t.Setenv(envWebDir, "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addrs := make(chan string, 1)
	done := make(chan error, 1)
	o := Options{ctx: ctx, ready: func(a string) { addrs <- a }}
	go func() { done <- start(o, []string{"-yes", "-addr", "127.0.0.1:0"}, strings.NewReader(""), io.Discard) }()
	var addr string
	select {
	case addr = <-addrs:
	case err := <-done:
		t.Fatalf("start returned before listening: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("start did not listen")
	}
	// Signed in as the developer with no key, the console answers with the
	// agents every workspace has, the entry agent and the approval agent, on
	// the chain they ship with, and no example agent and nothing from the
	// store: they run once an administrator enables a provider.
	var body []byte
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/api/v1/agents")
		if err == nil {
			body, _ = io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("GET /api/v1/agents: %d %s", resp.StatusCode, body)
			}
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(string(body), `"name":"humagen"`) || !strings.Contains(string(body), `"name":"approver"`) || strings.Contains(string(body), `"name":"humagen-writer"`) || strings.Contains(string(body), `"lead"`) {
		t.Errorf("want the entry and approval agents, nothing from the store and no example agent: %s", body)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("start: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("start did not stop")
	}
	if _, err := os.Stat(filepath.Join(home, "humagen.yaml")); !os.IsNotExist(err) {
		t.Errorf("-yes wrote choices nobody made: %v", err)
	}
}

// Help, or a flag start does not know, asks nothing and writes nothing,
// whatever stdin is, and /dev/null is not a terminal to ask on.
func TestStartHelpAsksNothingAndWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HUMAGEN_HOME", home)
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	// The flag set prints its usage to stderr, which the test does not need.
	stderr := os.Stderr
	os.Stderr = devnull
	defer func() { os.Stderr = stderr }()
	if interactive(devnull) {
		t.Errorf("%s is taken for a terminal", os.DevNull)
	}
	for _, args := range [][]string{{"-h"}, {"--help"}, {"-setup", "-h"}, {"-addr", "127.0.0.1:0", "-help"}, {"-setup", "-no-such-flag"}} {
		var out bytes.Buffer
		if err := start(Options{}, args, devnull, &out); err == nil {
			t.Errorf("start %v ran", args)
		}
		if _, err := os.Stat(filepath.Join(home, "humagen.yaml")); !os.IsNotExist(err) {
			t.Fatalf("start %v wrote humagen.yaml: %v", args, err)
		}
		if out.Len() != 0 {
			t.Errorf("start %v said %q", args, out.String())
		}
	}
	// Help asked for is not a failure.
	if code := Execute(Options{}, []string{"start", "-h"}); code != 0 {
		t.Errorf("humagenctl start -h exited %d", code)
	}
}

// Ctrl-C at a first-run question stops humagenctl start there and then, as it
// would anywhere else, and writes nothing: the person asked to stop, not to
// take the defaults.
func TestStartCtrlCAtAQuestionStopsAndWritesNothing(t *testing.T) {
	home := t.TempDir()
	// -setup asks whatever stdin is, so a pipe stands in for the terminal.
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(),
		testCommand+"=start -setup -addr 127.0.0.1:0",
		"HUMAGEN_HOME="+home, envWebDir+"=", "XDG_CACHE_HOME="+t.TempDir())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close() }()
	const question = "What should people see it called?"
	out := &watched{want: question, seen: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// waited is the process's end, read once exited is closed.
	var waited error
	exited := make(chan struct{})
	go func() {
		waited = cmd.Wait()
		close(exited)
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-exited
	}()
	select {
	case <-out.seen:
	case <-exited:
		t.Fatalf("humagenctl start ended before asking: %v\n%s", waited, out)
	case <-time.After(30 * time.Second):
		t.Fatalf("humagenctl start did not ask %q:\n%s", question, out)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
		if waited == nil {
			t.Errorf("humagenctl start exited 0 after Ctrl-C:\n%s", out)
		}
	case <-time.After(10 * time.Second):
		t.Errorf("humagenctl start was still asking 10s after Ctrl-C:\n%s", out)
		// Enter through the rest, as the person might, to see what it does.
		_, _ = io.WriteString(stdin, strings.Repeat("\n", 40))
		time.Sleep(time.Second)
	}
	if _, err := os.Stat(filepath.Join(home, "humagen.yaml")); !os.IsNotExist(err) {
		t.Errorf("humagenctl start wrote humagen.yaml after Ctrl-C: %v", err)
	}
}

// watched keeps what a process writes and says when want first appears.
type watched struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	want string
	seen chan struct{}
	once sync.Once
}

func (w *watched) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if strings.Contains(w.buf.String(), w.want) {
		w.once.Do(func() { close(w.seen) })
	}
	return len(p), nil
}

func (w *watched) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// start says it found no console only when it serves none: a console -web
// names is served, and one turned off was turned off on purpose.
func TestStartSaysThereIsNoConsoleOnlyWhenNoneIsServed(t *testing.T) {
	t.Setenv("HUMAGEN_HOME", t.TempDir())
	t.Setenv(envWebDir, "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>the console</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (said, page string) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out bytes.Buffer
		addrs := make(chan string, 1)
		done := make(chan error, 1)
		o := Options{ctx: ctx, ready: func(a string) { addrs <- a }}
		go func() {
			done <- start(o, append([]string{"-yes", "-addr", "127.0.0.1:0"}, args...), strings.NewReader(""), &out)
		}()
		select {
		case addr := <-addrs:
			if resp, err := http.Get("http://" + addr + "/"); err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				page = string(b)
			}
		case err := <-done:
			t.Fatalf("start %v returned before listening: %v", args, err)
		case <-time.After(30 * time.Second):
			t.Fatalf("start %v did not listen", args)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("start %v: %v", args, err)
		}
		return out.String(), page
	}
	const note = "no built console found"
	if said, page := run("-web", web); strings.Contains(said, note) || !strings.Contains(page, "the console") {
		t.Errorf("with -web: said %q, served %q", said, page)
	}
	if said, _ := run(); !strings.Contains(said, note) {
		t.Errorf("with no console anywhere, start said %q", said)
	}
	if said, _ := run("-web="); strings.Contains(said, note) {
		t.Errorf("with the console turned off, start said %q", said)
	}
}

func TestSetupWithNoAnswersWritesAWorkingSpec(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	// Every answer is the default except "y" to a model provider, which
	// takes the first preset with its usual key reference.
	if err := runSetup(bufio.NewReader(strings.NewReader("\n\ny\n\n\n\nn\nn\n")), io.Discard, path); err != nil {
		t.Fatal(err)
	}
	cfg, err := spec.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.System.Spec.Auth.Kind != "dev" || len(cfg.Platforms) != 1 {
		t.Fatalf("config = %+v", cfg)
	}
	m := cfg.Platforms[0].Spec.Models
	blk, _ := spec.Block[spec.ModelBlock](m[0].Slot)
	if len(m) != 1 || m[0].Name != "anthropic" || m[0].Kind != "anthropic" || blk.Key.Ref != "env:ANTHROPIC_API_KEY" {
		t.Errorf("models = %+v %+v", m, blk)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("spec mode %v", st.Mode().Perm())
	}
	// A second run keeps what is there.
	if err := runSetup(bufio.NewReader(strings.NewReader("")), io.Discard, path); err != nil {
		t.Fatal(err)
	}
	if again, _ := spec.Load(path); len(again.Platforms[0].Spec.Models) != 1 {
		t.Errorf("a second setup changed the models: %+v", again.Platforms[0].Spec.Models)
	}
}

// The first setup of this machine alone adds a provider for every model key
// it finds and asks nothing for them. A later run keeps the file as it is,
// so a provider taken out stays out and a second workspace is not given a
// name it already uses, and a server others sign in to is asked about.
func TestSetupAddsAProviderForEveryModelKeyOnAFirstRun(t *testing.T) {
	keys := map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test", "OPENAI_API_KEY": "sk-openai-test", "GOOGLE_API_KEY": " "}
	setupEnv = func(name string) string { return keys[name] }
	t.Cleanup(func() { setupEnv = func(string) string { return "" } })
	type got struct{ name, kind, ref string }
	models := func(path string) []got {
		t.Helper()
		cfg, err := spec.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		var out []got
		for _, p := range cfg.Platforms {
			for _, m := range p.Spec.Models {
				b, _ := spec.Block[spec.ModelBlock](m.Slot)
				ref := ""
				if b.Key.Set() {
					ref = b.Key.Ref
				}
				out = append(out, got{m.Name, m.Kind, ref})
			}
		}
		return out
	}
	noKey := func(what string, b []byte) {
		t.Helper()
		for _, k := range keys {
			if k = strings.TrimSpace(k); k != "" && bytes.Contains(b, []byte(k)) {
				t.Fatalf("the %s holds a key value", what)
			}
		}
	}

	// A first run with dev sign-in: every answer is the default.
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	var out bytes.Buffer
	if err := runSetup(bufio.NewReader(strings.NewReader("")), &out, path); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	want := []got{{"anthropic", "anthropic", "env:ANTHROPIC_API_KEY"}, {"openai", "openai", "env:OPENAI_API_KEY"}}
	if m := models(path); !reflect.DeepEqual(m, want) {
		t.Fatalf("models = %+v, want %+v\n%s", m, want, out.String())
	}
	for _, line := range []string{"Added model provider anthropic, its key read from $ANTHROPIC_API_KEY", "Added model provider openai, its key read from $OPENAI_API_KEY", "Add a model provider? [y/N]"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("setup did not say %q:\n%s", line, out.String())
		}
	}
	b, _ := os.ReadFile(path)
	noKey("file", b)
	noKey("output", out.Bytes())

	// A later run keeps the file: openai, taken out, stays out.
	cfg, _ := spec.Load(path)
	cfg.Platforms[0].Spec.Models = cfg.Platforms[0].Spec.Models[:1]
	if err := saveSpec(cfg, path); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runSetup(bufio.NewReader(strings.NewReader("")), &out, path); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if m := models(path); !reflect.DeepEqual(m, want[:1]) || strings.Contains(out.String(), "Added model provider") {
		t.Fatalf("a second run changed the models: %+v\n%s", m, out.String())
	}

	// A file with two workspaces, the second naming openai another way,
	// is kept as it is: setup neither fails nor adds a name. Its own
	// answers are the defaults, which keep the file's.
	multi := filepath.Join(t.TempDir(), "humagen.yaml")
	two := "api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n  auth:\n    kind: oidc\n" +
		"    oidc: {issuer: https://login.example.com, client_id: humagen, client_secret: {ref: env:HUMAGEN_OIDC_CLIENT_SECRET}, audience: humagen}\n" +
		"    tenant: {claim: org}\n---\n" +
		"api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  models:\n  - {name: anthropic, kind: anthropic, anthropic: {key: {ref: \"env:ANTHROPIC_API_KEY\"}}}\n---\n" +
		"api_version: humagen/v1\nkind: Platform\nmetadata: {name: research}\nspec:\n  models:\n  - {name: openai, kind: openai, openai: {key: {ref: \"keychain:openai\"}}}\n"
	if err := os.WriteFile(multi, []byte(two), 0o600); err != nil {
		t.Fatal(err)
	}
	before := models(multi)
	out.Reset()
	if err := runSetup(bufio.NewReader(strings.NewReader("")), &out, multi); err != nil {
		t.Fatalf("two workspaces: %v\n%s", err, out.String())
	}
	if m := models(multi); !reflect.DeepEqual(m, before) {
		t.Fatalf("models = %+v, want %+v", m, before)
	}

	// A first run for a server others sign in to asks, as before.
	fresh := filepath.Join(t.TempDir(), "humagen.yaml")
	in := strings.Join([]string{"", "oidc", "https://login.example.com", "", "", "", "n", "n", "n"}, "\n") + "\n"
	out.Reset()
	if err := runSetup(bufio.NewReader(strings.NewReader(in)), &out, fresh); err != nil {
		t.Fatalf("oidc: %v\n%s", err, out.String())
	}
	if m := models(fresh); len(m) != 0 || !strings.Contains(out.String(), "Add a model provider? [Y/n]") {
		t.Fatalf("an oidc first run added %+v without asking:\n%s", m, out.String())
	}
}

func TestSetupNeverTakesAKeyForAReference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	in := "\ndev\ny\n2\n\nsk-live-abc\n\nn\nn\nn\n"
	var out bytes.Buffer
	if err := runSetup(bufio.NewReader(strings.NewReader(in)), &out, path); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "use env:NAME") {
		t.Errorf("the key was not refused:\n%s", out.String())
	}
	if b, _ := os.ReadFile(path); bytes.Contains(b, []byte("sk-live")) {
		t.Fatal("the key was written")
	}
}

// Under OIDC the Slack app calls humagen's API as a machine, so setup asks
// where that machine's credentials are, and the spec it writes is one a
// check takes.
func TestSetupGivesTheSlackAppACredentialUnderOIDC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	in := strings.Join([]string{
		"", "oidc", "https://login.example.com", "", "", "", // name, sign-in, issuer, client id, secret, audience
		"n", "n", // no model, no tool
		"y", "T1", "", "", // Slack: team, bot token, app token
		"https://login.example.com/oauth2/v1/token", "", "", // the app's token URL, client id, secret
	}, "\n") + "\n"
	if err := runSetup(bufio.NewReader(strings.NewReader(in)), io.Discard, path); err != nil {
		t.Fatal(err)
	}
	cfg, err := spec.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sl := cfg.Platforms[0].Spec.Surfaces.Slack
	if sl == nil || !sl.Enabled || sl.HumagenClient == nil {
		t.Fatalf("slack = %+v", sl)
	}
	if c := sl.HumagenClient; c.TokenURL != "https://login.example.com/oauth2/v1/token" || c.ClientID != "humagen-slack" || c.ClientSecret.Ref != "env:HUMAGEN_SLACK_CLIENT_SECRET" {
		t.Errorf("humagen_client = %+v", c)
	}
}

// serveFor runs serve with args until the test ends and returns its address.
func serveFor(t *testing.T, o Options, args ...string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	addrs := make(chan string, 1)
	done := make(chan error, 1)
	o.ctx, o.ready = ctx, func(a string) { addrs <- a }
	go func() { done <- serve(o, args, serveDefaults{}) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	})
	select {
	case a := <-addrs:
		return a
	case err := <-done:
		// The cleanup waits on done, so what serve returned is put back.
		done <- nil
		t.Fatalf("serve returned before listening: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not listen")
	}
	return ""
}

func get(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d %s", url, resp.StatusCode, b)
	}
	return string(b)
}

func TestASpecFileRunsThePlatform(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "humagen.yaml")
	if err := os.WriteFile(path, []byte(`api_version: humagen/v1
kind: System
metadata: {name: acme-agents, display_name: Acme Agents}
spec:
  server: {addr: "127.0.0.1:1"}
  blobs: {kind: memory}
  execution: {max_depth: 2}
---
api_version: humagen/v1
kind: Platform
metadata: {name: default, display_name: Acme}
spec:
  workspace:
    agents: {enable: ["*"], default: greeter}
    projects: [{name: Launch}]
  models:
    - {name: house, kind: house-model, house-model: {voice: calm}}
  agents:
    - spec: {name: greeter, provider: house, model: h1, system_prompt: Greet.}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	var gotBlock string
	o := Options{Kinds: map[string]map[string]Factory{spec.SlotModels: {"house-model": func(_ context.Context, b json.RawMessage) (any, error) {
		gotBlock = string(b)
		return native.ProviderFunc(func(native.Spec) (sdktypes.Provider, error) { return nil, nil }), nil
	}}}}
	// The file says 127.0.0.1:1; the flag wins.
	addr := serveFor(t, o, "-f", path, "-addr", "127.0.0.1:0")
	if !strings.Contains(gotBlock, "calm") {
		t.Errorf("the registered kind got %q", gotBlock)
	}
	if body := get(t, "http://"+addr+"/api/v1/agents"); !strings.Contains(body, `"greeter"`) {
		t.Errorf("the file's agent is not there: %s", body)
	}
	if body := get(t, "http://"+addr+"/api/v1/settings"); !strings.Contains(body, `"workspace_name":"Acme"`) {
		t.Errorf("the file's workspace is not applied: %s", body)
	}
	if body := get(t, "http://"+addr+"/api/v1/projects/~/agents"); !strings.Contains(body, `"default":"greeter"`) {
		t.Errorf("the file's workspace default is not applied: %s", body)
	}
}

func TestAnUnregisteredKindStopsStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nspec:\n  blobs: {kind: azure, azure: {container: b}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := serve(Options{}, []string{"-f", path, "-addr", "127.0.0.1:0"}, serveDefaults{})
	if err == nil || !strings.Contains(err.Error(), "disk, gcs, memory, s3") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigPrintFillsTheDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: System\nmetadata: {name: acme}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := configCmd(Options{}, []string{"print", "-f", path}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: acme", "kind: dev", "max_fan_out: 16"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("print lacks %q:\n%s", want, out.String())
		}
	}
}

func TestTheSlackManifestIsWhatHumagenGenerates(t *testing.T) {
	var got bytes.Buffer
	if err := slackCmd([]string{"manifest"}, &got); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "apps", "slack", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal(got.Bytes(), &a)
	_ = json.Unmarshal(want, &b)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("apps/slack/manifest.json is out of date: run `go run ./cmd/humagenctl slack manifest > apps/slack/manifest.json`\n%s", got.String())
	}
}

func TestTheSlackManifestTakesItsNameFromTheSpec(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	if err := os.WriteFile(path, []byte(`api_version: humagen/v1
kind: Platform
metadata: {name: default, display_name: Acme}
spec:
  surfaces:
    slack: {enabled: true, team: T1, bot_token: {ref: "env:B"}, app_token: {ref: "env:A"}, command: /acme}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := slackCmd([]string{"manifest", "-f", path}, &got); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.String(), `"name": "Acme"`) || strings.Contains(got.String(), `slash_commands`) {
		t.Errorf("manifest:\n%s", got.String())
	}
}

func TestTheSlackManifestTakesItsCopyFromTheSpec(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	if err := os.WriteFile(path, []byte(`api_version: humagen/v1
kind: Platform
metadata: {name: default, display_name: Acme}
spec:
  surfaces:
    slack:
      enabled: true
      team: T1
      bot_token: {ref: "env:B"}
      app_token: {ref: "env:A"}
      description: Acme's field agents in Slack
      background_color: "#1A1A2E"
      command_description: Ask Acme's agents
      command_usage_hint: "[question]"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := slackCmd([]string{"manifest", "-f", path}, &got); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"description": "Acme's field agents in Slack"`, `"background_color": "#1a1a2e"`} {
		if !strings.Contains(got.String(), want) {
			t.Errorf("manifest lacks %s:\n%s", want, got.String())
		}
	}
	got.Reset()
	if err := slackCmd([]string{"manifest"}, &got); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.String(), `"background_color": "#2b50c8"`) || strings.Contains(got.String(), "Ask about this") || strings.Contains(got.String(), `"shortcuts"`) || strings.Contains(got.String(), `"commands"`) || strings.Contains(got.String(), `slash_commands`) {
		t.Errorf("with nothing set, the manifest is Humagen's:\n%s", got.String())
	}
}

// Opening code channels is off by default, and the manifest asks for the
// feature and its scopes only when the Slack surface turns it on: a default
// manifest is unchanged, so nobody reinstalls for a setting they left off.
func TestTheSlackManifestAsksForCodeChannelsOnlyWhenTheSpecTurnsThemOn(t *testing.T) {
	manifest := func(slack string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		if err := os.WriteFile(path, []byte("api_version: humagen/v1\nkind: Platform\nmetadata: {name: default, display_name: Humagen}\nspec:\n  surfaces:\n    slack: {enabled: true, team: T1, bot_token: {ref: \"env:B\"}, app_token: {ref: \"env:A\"}"+slack+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if err := slackCmd([]string{"manifest", "-f", path}, &got); err != nil {
			t.Fatal(err)
		}
		return got.String()
	}
	var plain bytes.Buffer
	if err := slackCmd([]string{"manifest"}, &plain); err != nil {
		t.Fatal(err)
	}
	for _, off := range []string{manifest(""), manifest(", code_channels: false")} {
		if off != plain.String() {
			t.Errorf("with code channels off the manifest is not the default one:\n%s", off)
		}
	}
	if strings.Contains(plain.String(), "code_channels") || strings.Contains(plain.String(), "groups:read") {
		t.Errorf("the default manifest asks for code channels:\n%s", plain.String())
	}
	on := manifest(", code_channels: true")
	var m SlackManifest
	if err := json.Unmarshal([]byte(on), &m); err != nil {
		t.Fatal(err)
	}
	if m.Features.CodeChannels == nil || !m.Features.CodeChannels.Enabled {
		t.Errorf("with code channels on the manifest lacks the feature:\n%s", on)
	}
	for _, body := range []string{plain.String(), on} {
		if strings.Count(body, `"channels:read"`) != 1 {
			t.Errorf("expected exactly one public channel metadata scope: %s", body)
		}
	}
	for _, scope := range slackCodeChannelScopes {
		if !slices.Contains(m.OAuth.Scopes.Bot, scope) {
			t.Errorf("with code channels on the manifest lacks %s", scope)
		}
	}
	// Nothing else changes: the same events, and every scope the default has.
	var d SlackManifest
	_ = json.Unmarshal(plain.Bytes(), &d)
	if !reflect.DeepEqual(m.Settings, d.Settings) || !reflect.DeepEqual(m.OAuth.Scopes.Bot[:len(d.OAuth.Scopes.Bot)], d.OAuth.Scopes.Bot) {
		t.Errorf("code channels changed more than the feature and its scopes:\n%s", on)
	}
}

// Linking a Slack account signs in with Slack through the workspace's own
// app, which needs the deployment's callback as a redirect URL and the
// user scopes the sign-in asks for. CI builds the manifest without a spec,
// so the URL is a flag; without it the manifest asks for neither.
func TestTheSlackManifestAsksForAccountLinkingOnlyWithARedirectURL(t *testing.T) {
	var plain, linked bytes.Buffer
	if err := slackCmd([]string{"manifest"}, &plain); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain.String(), "redirect_urls") || strings.Contains(plain.String(), `"user"`) {
		t.Errorf("without a redirect URL the manifest asks for linking:\n%s", plain.String())
	}
	const callback = "https://platform.example.com/connections/callback"
	if err := slackCmd([]string{"manifest", "--redirect-url", callback}, &linked); err != nil {
		t.Fatal(err)
	}
	var m, d SlackManifest
	if err := json.Unmarshal(linked.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(plain.Bytes(), &d)
	if !slices.Equal(m.OAuth.RedirectURLs, []string{callback}) || !slices.Equal(m.OAuth.Scopes.User, []string{"openid", "profile"}) {
		t.Errorf("with a redirect URL the manifest lacks it or the user scopes:\n%s", linked.String())
	}
	// The scopes are the ones the link's sign-in asks for.
	if want := platform.NativeConnectionProvider(platform.SlackAccount).Scopes; !slices.Equal(m.OAuth.Scopes.User, want) {
		t.Errorf("manifest user scopes %v, the link asks for %v", m.OAuth.Scopes.User, want)
	}
	// Nothing else changes, and PKCE stays off: the app is a confidential client.
	m.OAuth.RedirectURLs, m.OAuth.Scopes.User = nil, nil
	if !reflect.DeepEqual(m, d) || m.OAuth.PKCE {
		t.Errorf("a redirect URL changed more than the redirect and the user scopes:\n%s", linked.String())
	}
	for _, bad := range []string{
		"platform.example.com/connections/callback", "ftp://x/cb", "http://x/cb", "https://", "https://x", "https://x/",
		"https://user:pw@x/cb", "https://x/cb?next=y", "https://x/cb#y", "https://x/cb?",
	} {
		if err := slackCmd([]string{"manifest", "--redirect-url", bad}, io.Discard); err == nil {
			t.Errorf("--redirect-url %q was taken", bad)
		}
	}
}

// The slack-mcp connection signs a person in through the workspace's own
// app, so with -slack-mcp the manifest turns on Slack's MCP server for the
// app and asks for the user scopes that connection requests: Slack grants
// only the user scopes an app declares, and a push would turn off a switch
// set by hand. It needs the redirect URL the connection returns to, and
// without the flag nothing changes.
func TestTheSlackManifestTurnsOnSlackMCPOnlyWhenAsked(t *testing.T) {
	const callback = "https://platform.example.com/connections/callback"
	var linked, mcp bytes.Buffer
	if err := slackCmd([]string{"manifest", "-redirect-url", callback}, &linked); err != nil {
		t.Fatal(err)
	}
	if err := slackCmd([]string{"manifest", "-redirect-url", callback, "-slack-mcp"}, &mcp); err != nil {
		t.Fatal(err)
	}
	var m, d SlackManifest
	if err := json.Unmarshal(mcp.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(linked.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Settings.MCP || !strings.Contains(linked.String(), `"is_mcp_enabled": false`) {
		t.Errorf("without -slack-mcp the manifest turns on the MCP server:\n%s", linked.String())
	}
	if !m.Settings.MCP || !strings.Contains(mcp.String(), `"is_mcp_enabled": true`) {
		t.Errorf("with -slack-mcp the manifest leaves the MCP server off:\n%s", mcp.String())
	}
	// The linking scopes stay, and every scope the connection asks for is declared once.
	want := append(slices.Clone(platform.NativeConnectionProvider(platform.SlackAccount).Scopes), connectionauth.SlackMCPProvider().Scopes...)
	if !slices.Equal(m.OAuth.Scopes.User, want) {
		t.Errorf("manifest user scopes %v, want the link's and the connection's %v", m.OAuth.Scopes.User, want)
	}
	if !slices.Equal(m.OAuth.RedirectURLs, []string{callback}) || m.OAuth.PKCE {
		t.Errorf("-slack-mcp dropped the redirect URL or turned PKCE on:\n%s", mcp.String())
	}
	// Nothing else changes: no bot scope, event or other setting.
	m.Settings.MCP, m.OAuth.Scopes.User, d.OAuth.Scopes.User = false, nil, nil
	if !reflect.DeepEqual(m, d) {
		t.Errorf("-slack-mcp changed more than the MCP switch and the user scopes:\n%s", mcp.String())
	}
	var out bytes.Buffer
	if err := slackCmd([]string{"manifest", "-slack-mcp"}, &out); err == nil || !strings.Contains(err.Error(), "-redirect-url") {
		t.Errorf("-slack-mcp without -redirect-url: got %v, want an error naming -redirect-url", err)
	}
	if out.Len() != 0 {
		t.Errorf("a refused manifest was printed:\n%s", out.String())
	}
}

// A manifest built for a push must keep account linking: with
// -require-redirect-url, a missing or invalid redirect URL prints nothing and
// fails, and a valid one keeps the redirect URL and the openid and profile
// user scopes the live app has.
func TestTheSlackManifestForAPushFailsClosedWithoutAValidRedirectURL(t *testing.T) {
	for _, bad := range []string{
		"", "https://:443/cb", "platform.example.com/connections/callback", "http://x/cb", "https://", "https://x", "https://x/",
		"https://user:pw@x/cb", "https://x/cb?next=y", "https://x/cb#y",
	} {
		var out bytes.Buffer
		err := slackCmd([]string{"manifest", "-require-redirect-url", "-redirect-url", bad}, &out)
		if err == nil {
			t.Errorf("-require-redirect-url took -redirect-url %q", bad)
		} else if strings.Contains(err.Error(), "user:pw") || strings.Contains(err.Error(), "next=y") {
			t.Error("error echoed a rejected URL that could contain credentials")
		}
		if out.Len() != 0 {
			t.Errorf("-redirect-url %q: a refused manifest was printed:\n%s", bad, out.String())
		}
	}
	if err := slackCmd([]string{"manifest", "-require-redirect-url"}, io.Discard); err == nil || !strings.Contains(err.Error(), "SLACK_REDIRECT_URL") {
		t.Errorf("without -redirect-url: got %v, want an error naming SLACK_REDIRECT_URL", err)
	}
	const callback = "https://platform.example.com/connections/callback"
	var out bytes.Buffer
	if err := slackCmd([]string{"manifest", "-require-redirect-url", "-redirect-url", callback}, &out); err != nil {
		t.Fatal(err)
	}
	var m SlackManifest
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.OAuth.RedirectURLs, []string{callback}) || !slices.Equal(m.OAuth.Scopes.User, []string{"openid", "profile"}) || m.OAuth.PKCE {
		t.Errorf("a push manifest lost account linking or turned PKCE on:\n%s", out.String())
	}
}

// Every path that sends the manifest to Slack builds it with
// -require-redirect-url and SLACK_REDIRECT_URL: the Slack CLI hook, which
// validate and install call, and make slack-push before any Slack call.
// make slack-diff builds what a push would send.
func TestEverySlackPushPathRequiresTheRedirectURL(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "slack", ".slack", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var hooks struct {
		Hooks map[string]string `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &hooks); err != nil {
		t.Fatal(err)
	}
	if hook := hooks.Hooks["get-manifest"]; !strings.Contains(hook, `slack manifest -require-redirect-url -redirect-url "$SLACK_REDIRECT_URL"`) {
		t.Errorf("the get-manifest hook does not require the redirect URL: %s", hook)
	}
	mk, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	const check = `go run ./cmd/humagenctl slack manifest -require-redirect-url -redirect-url "$$SLACK_REDIRECT_URL"`
	recipe := func(target string) string {
		_, rest, ok := strings.Cut(string(mk), "\n"+target+":\n")
		if !ok {
			t.Fatalf("Makefile has no %s target", target)
		}
		body, _, _ := strings.Cut(rest, "\n\n")
		return body
	}
	push := recipe("slack-push")
	at, slack := strings.Index(push, check), strings.Index(push, "slack manifest validate")
	if at < 0 || slack < 0 || at > slack {
		t.Errorf("slack-push does not check the redirect URL before calling Slack:\n%s", push)
	}
	diff := recipe("slack-diff")
	if at, remote := strings.Index(diff, check), strings.Index(diff, "slack manifest info"); at < 0 || remote < 0 || at > remote {
		t.Errorf("slack-diff does not build the push manifest before reading the live app:\n%s", diff)
	}
	if strings.Contains(push+diff+hooks.Hooks["get-manifest"], "SLACK_REDIRECT_URL:+") {
		t.Error("a push path makes the redirect URL optional again")
	}
}

// Slack's App Directory asks for a long description of 175 to 4,000
// characters, and a push that Slack refuses leaves the live app on its old
// manifest.
func TestTheSlackManifestHasALongDescriptionSlackAccepts(t *testing.T) {
	for _, name := range []string{"Humagen", "A"} {
		long := slackManifest(name, slackCopy{}).DisplayInformation.LongDescription
		if n := utf8.RuneCountInString(long); n < 175 || n > 4000 {
			t.Errorf("the long description for %q is %d characters, outside 175 to 4000", name, n)
		}
		if !strings.Contains(long, "@"+name) || strings.Contains(long, "/agent") || strings.Contains(long, "/skill") {
			t.Errorf("the long description names the mention and no slash command:\n%s", long)
		}
		if !strings.Contains(long, "\n@"+name+" [your question or task]\n") {
			t.Errorf("the long description has no line that shows how to ask:\n%s", long)
		}
	}
}

// Projects moved from runs:* to projects:*, so config check warns about a
// configured machine that reads runs but not projects.
func TestConfigCheckWarnsOfAMachineThatReadsRunsButNotProjects(t *testing.T) {
	t.Setenv("HUMAGEN_TEST_B", "x")
	t.Setenv("HUMAGEN_TEST_A", "x")
	t.Setenv("HUMAGEN_TEST_C", "x")
	check := func(scopes string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		doc := "api_version: humagen/v1\nkind: System\nspec:\n  auth: {kind: oidc, oidc: {issuer: 'https://login.example.com', client_id: humagen, audience: humagen}}\n---\n" +
			"api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  surfaces:\n    slack: {enabled: true, team: T1, bot_token: {ref: env:HUMAGEN_TEST_B}, app_token: {ref: env:HUMAGEN_TEST_A}," +
			" humagen_client: {token_url: 'https://login.example.com/token', client_id: humagen-slack, client_secret: {ref: env:HUMAGEN_TEST_C}, scopes: [" + scopes + "]}}\n"
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := configCmd(Options{}, []string{"check", "-f", path}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := check("humagen:runs:read, humagen:runs:write"); !strings.Contains(got, `warning: platform "default": the Slack app's humagen_client has humagen:runs:read but not humagen:projects:read`) || !strings.Contains(got, "ok: ") {
		t.Fatalf("check said:\n%s", got)
	}
	for _, scopes := range []string{"humagen:runs:read, humagen:projects:read", "humagen:agents:read"} {
		if got := check(scopes); strings.Contains(got, "warning") {
			t.Fatalf("scopes %s: check said:\n%s", scopes, got)
		}
	}
}

// A file already on IAP keeps it, block and all, when setup's answers are the
// defaults; setup does not offer iap to a file that is not on it.
func TestSetupKeepsAnExistingIAPSignIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	doc := "api_version: humagen/v1\nkind: System\nmetadata: {name: acme, display_name: Acme}\nspec:\n" +
		"  auth: {kind: iap, iap: {audience: /projects/1/global/backendServices/2, domain: urmzd.com}}\n"
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runSetup(bufio.NewReader(strings.NewReader("")), &out, path); err != nil {
		t.Fatalf("setup with every default: %v\n%s", err, out.String())
	}
	cfg, err := spec.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := spec.Block[spec.IAP](cfg.System.Spec.Auth.Slot)
	if cfg.System.Spec.Auth.Kind != "iap" || b.Audience != "/projects/1/global/backendServices/2" || b.Domain != "urmzd.com" {
		t.Fatalf("auth after setup = %+v %+v", cfg.System.Spec.Auth, b)
	}
	if !strings.Contains(out.String(), "iap (as configured)") {
		t.Errorf("setup did not offer the file's iap:\n%s", out.String())
	}

	fresh := filepath.Join(t.TempDir(), "humagen.yaml")
	out.Reset()
	_ = runSetup(bufio.NewReader(strings.NewReader("\niap\n")), &out, fresh)
	if !strings.Contains(out.String(), "one of dev, tailscale, oidc") {
		t.Errorf("setup took iap for a file not on it:\n%s", out.String())
	}
}

func TestSetupIfMissingKeepsAValidFileAndRefusesAnInvalidOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	if err := runSetup(bufio.NewReader(strings.NewReader("")), io.Discard, path); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	var out bytes.Buffer
	if err := setupCmd(Options{}, []string{"-if-missing", "-o", path}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("a valid file: %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) || out.Len() != 0 {
		t.Fatalf("-if-missing changed the file or asked: %q", out.String())
	}
	bad := filepath.Join(t.TempDir(), "humagen.yaml")
	if err := os.WriteFile(bad, []byte("api_version: humagen/v1\nkind: Sys\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setupCmd(Options{}, []string{"-if-missing", "-o", bad}, strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatalf("an invalid file: %v", err)
	}
}

func TestSetupWarnsAboutMemoryStorageOnlyOnMemory(t *testing.T) {
	for kind, stores := range map[string]string{
		"memory":   "{kind: memory}",
		"postgres": "{kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}}}",
	} {
		warns := kind == "memory"
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		doc := "api_version: humagen/v1\nkind: System\nmetadata: {name: acme}\nspec:\n  stores: " + stores + "\n"
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := runSetup(bufio.NewReader(strings.NewReader("")), &out, path); err != nil {
			t.Fatalf("%s: %v\n%s", kind, err, out.String())
		}
		if got := strings.Contains(out.String(), "Memory storage loses runs"); got != warns {
			t.Errorf("%s stores: memory warning shown %v, want %v", kind, got, warns)
		}
	}
}
