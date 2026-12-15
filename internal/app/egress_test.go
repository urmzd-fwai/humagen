package app

import (
	"bytes"
	"context"
	"flag"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/sandbox/isolate/egress"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen/pkg/spec"
)

func sandboxArgs(t *testing.T, args ...string) sandboxFlags {
	t.Helper()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	f := addSandboxFlags(fs, "", false)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return f
}

func gated(block string) loaded {
	var l loaded
	l.cfg.System.Spec.Egress = spec.Slot{Kind: "gate", Block: []byte(block)}
	return l
}

// With the gate, a local sandbox's commands are sent to it, a host the run
// may not reach is refused, and the decision reaches the audit log with the
// run it was made for.
func TestALocalSandboxGoesOutThroughTheGate(t *testing.T) {
	decisions := newEgressLog(slog.New(slog.DiscardHandler))
	s, closeIt, err := openSandbox(t.Context(), Options{}, gated(`{"listen":"127.0.0.1:0"}`), sandboxArgs(t, "-sandbox=local", "-sandbox-work-root="+t.TempDir()), slog.New(slog.DiscardHandler), decisions)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeIt)
	if !s.Egress {
		t.Fatal("the sandbox does not say it has egress")
	}

	var mu sync.Mutex
	var got []string
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go decisions.run(ctx, decisionsOnly(func(req isolation.Request, d egress.Decision) error {
		mu.Lock()
		got = append(got, req.Tenant+"/"+req.Run+" "+d.Host+" "+map[bool]string{true: "allowed", false: "denied"}[d.Allowed])
		mu.Unlock()
		return nil
	}))

	inst, err := s.Leaser.Lease(t.Context(), isolation.Request{Tenant: "acme", Run: "r1", Egress: []string{"api.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inst.Close(context.Background()) }()
	var out bytes.Buffer
	if _, err := inst.Exec(t.Context(), isolation.Command{Argv: []string{"sh", "-c", `printf %s "$HTTP_PROXY"`}}, isolation.Stdio{Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	proxy, err := url.Parse(out.String())
	if err != nil || !strings.HasPrefix(proxy.Host, "127.0.0.1:") || strings.HasSuffix(proxy.Host, ":0") {
		t.Fatalf("the command's proxy = %q", out.String())
	}
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	resp, err := c.Get("http://elsewhere.example/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a host the run may not reach = %d", resp.StatusCode)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != "acme/r1 elsewhere.example denied" {
		t.Fatalf("audited %q", got)
	}
}

// A docker sandbox needs an internal network and an address its instances
// can reach; unisolated starts no gate.
func TestTheGateIsRefusedWhereItCouldNotWork(t *testing.T) {
	open := func(l loaded, args ...string) (isolation.Sandbox, error) {
		t.Helper()
		s, closeIt, err := openSandbox(t.Context(), Options{}, l, sandboxArgs(t, args...), slog.New(slog.DiscardHandler), nil)
		if err == nil {
			t.Cleanup(closeIt)
		}
		return s, err
	}
	if _, err := open(gated(`{"listen":"127.0.0.1:0"}`), "-sandbox=docker"); err == nil || !strings.Contains(err.Error(), "needs network") {
		t.Fatalf("docker with no network = %v", err)
	}
	if _, err := open(gated(`{"listen":"127.0.0.1:0","network":"humagen-egress"}`), "-sandbox=docker"); err == nil || !strings.Contains(err.Error(), "can reach") {
		t.Fatalf("docker with a loopback address = %v", err)
	}
	s, err := open(gated(`{"listen":"127.0.0.1:0"}`), "-sandbox=unisolated")
	if err != nil || s.Egress || s.Isolated() {
		t.Fatalf("unisolated with a gate = %+v, %v", s, err)
	}
	// No egress slot: no network, as before.
	s, err = open(loaded{}, "-sandbox=local", "-sandbox-work-root="+t.TempDir())
	if err != nil || s.Egress {
		t.Fatalf("local with no gate = %+v, %v", s, err)
	}
}

// decisionsOnly is a sink that hands each decision to fn and ignores
// ended grants.
type decisionsOnly func(isolation.Request, egress.Decision) error

func (f decisionsOnly) AuditEgress(req isolation.Request, d egress.Decision) error { return f(req, d) }
func (decisionsOnly) EndEgress(isolation.Request) error                            { return nil }

// endsSink records the decisions and the ended grants it is handed, in
// order.
type endsSink struct {
	mu  sync.Mutex
	got []string
}

func (s *endsSink) AuditEgress(req isolation.Request, d egress.Decision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, req.Run+" "+d.Host)
	return nil
}

func (s *endsSink) EndEgress(req isolation.Request) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, req.Tenant+"/"+req.Run+" ended")
	return nil
}

func (s *endsSink) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

// Destroying a run's instance revokes its grant, and the audit log is told
// the run ended after the decisions the gate made for it, so it writes what
// the run did then rather than when the window passes.
func TestDestroyingAnInstanceEndsItsRunsEgress(t *testing.T) {
	decisions := newEgressLog(slog.New(slog.DiscardHandler))
	s, closeIt, err := openSandbox(t.Context(), Options{}, gated(`{"listen":"127.0.0.1:0"}`), sandboxArgs(t, "-sandbox=local", "-sandbox-work-root="+t.TempDir()), slog.New(slog.DiscardHandler), decisions)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeIt)
	sink := &endsSink{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go decisions.run(ctx, sink)

	inst, err := s.Leaser.Lease(t.Context(), isolation.Request{Tenant: "acme", Run: "r1", Egress: []string{"api.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := inst.Exec(t.Context(), isolation.Command{Argv: []string{"sh", "-c", `printf %s "$HTTP_PROXY"`}}, isolation.Stdio{Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	proxy, err := url.Parse(out.String())
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	resp, err := c.Get("http://elsewhere.example/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if err := inst.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"r1 elsewhere.example", "acme/r1 ended"}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(sink.seen()) < len(want); time.Sleep(10 * time.Millisecond) {
	}
	if got := sink.seen(); !slices.Equal(got, want) {
		t.Fatalf("the audit log was handed %q, want %q", got, want)
	}
}

type egressTestGranter map[string]isolation.Request

func (g egressTestGranter) Granted(id string) (isolation.Request, bool) {
	req, ok := g[id]
	return req, ok
}

// When the audit queue reaches its bound, the gate waits for capacity and
// the decision that crossed the bound keeps its run attribution.
func TestTheGateBackpressuresWithoutDroppingAuditDecisions(t *testing.T) {
	e := newEgressLog(slog.New(slog.DiscardHandler))
	req := isolation.Request{Tenant: "acme", Run: "r1"}
	e.from(egressTestGranter{"grant": req})
	for range maxEgressQueue {
		e.add(t.Context(), egress.Decision{Grant: "grant", Host: "queued.example"})
	}

	added := make(chan struct{})
	want := egress.Decision{Grant: "grant", Method: "CONNECT", Host: "preserved.example", Port: 443, Allowed: true}
	go func() {
		e.add(t.Context(), want)
		close(added)
	}()
	select {
	case <-added:
		t.Fatal("a decision passed a full audit queue without backpressure")
	case <-time.After(10 * time.Millisecond):
	}

	type recorded struct {
		req isolation.Request
		d   egress.Decision
	}
	got := make(chan recorded, maxEgressQueue+1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go e.run(ctx, decisionsOnly(func(req isolation.Request, d egress.Decision) error {
		got <- recorded{req: req, d: d}
		return nil
	}))

	select {
	case <-added:
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting decision did not enter the audit queue")
	}
	preserved := false
	deadline := time.After(5 * time.Second)
	for range maxEgressQueue + 1 {
		select {
		case x := <-got:
			if x.req.Tenant != req.Tenant || x.req.Run != req.Run {
				t.Fatalf("decision attributed to %+v, want tenant %q run %q", x.req, req.Tenant, req.Run)
			}
			if x.d.Host == want.Host {
				if x.d.Grant != want.Grant || x.d.Method != want.Method || x.d.Port != want.Port || x.d.Allowed != want.Allowed {
					t.Fatalf("preserved decision = %+v, want %+v", x.d, want)
				}
				preserved = true
			}
		case <-deadline:
			t.Fatal("an audit decision was lost at the queue bound")
		}
	}
	if !preserved {
		t.Fatal("the decision that waited for audit capacity was not recorded")
	}
}

func TestStoppingTheGateReleasesAnAuditProducer(t *testing.T) {
	e := newEgressLog(slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range maxEgressQueue {
		e.add(ctx, egress.Decision{})
	}
	added := make(chan struct{})
	go func() {
		e.add(ctx, egress.Decision{})
		close(added)
	}()
	cancel()
	select {
	case <-added:
	case <-time.After(5 * time.Second):
		t.Fatal("a producer stayed blocked after the gate stopped")
	}
}

func TestANilEgressLogDropsTheDecision(t *testing.T) {
	var nilLog *egressLog
	nilLog.add(t.Context(), egress.Decision{}) // a sandbox opened with no log drops them
}
