package egressguard_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/deliverystate"

	"github.com/urmzd/humagen/pkg/egressguard"
	"github.com/urmzd/humagen/pkg/integrations/github"
)

// provider answers each request with the next status of its script, and 201
// once the script is spent.
type provider struct {
	mu     sync.Mutex
	script []int
	sent   []string
	fail   error
}

func (p *provider) RoundTrip(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, r.Method)
	if p.fail != nil {
		return nil, p.fail
	}
	status := http.StatusCreated
	if len(p.script) > 0 {
		status, p.script = p.script[0], p.script[1:]
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message":"scripted"}`))}, nil
}

func (p *provider) requests() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sent)
}

type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

// harness is a guard between a connector-shaped caller and a provider: each
// write of a message happens inside the store's Update, as the runtime's
// connector does it.
type harness struct {
	t       *testing.T
	guard   *egressguard.Guard
	store   deliverystate.Store
	inner   *deliverystate.Memory
	http    *http.Client
	api     *provider
	clock   *clock
	stopped []egressguard.Refusal
	health  []egressguard.Health
}

func newHarness(t *testing.T, policy egressguard.Policy, script ...int) *harness {
	return newHarnessConfig(t, egressguard.Config{Policy: policy}, script...)
}

// newHarnessConfig is a harness whose guard is built from cfg, with the
// harness's clock and callbacks.
func newHarnessConfig(t *testing.T, cfg egressguard.Config, script ...int) *harness {
	h := &harness{t: t, api: &provider{script: script}, clock: &clock{at: time.Unix(1_800_000_000, 0)}, inner: deliverystate.NewMemory()}
	if cfg.Policy.Jitter == nil {
		cfg.Policy.Jitter = func() float64 { return 1 }
	}
	cfg.Clock = h.clock.now
	cfg.OnStopped = func(_ context.Context, _ deliverystate.Key, r egressguard.Refusal) { h.stopped = append(h.stopped, r) }
	cfg.OnHealth = func(s egressguard.Health) { h.health = append(h.health, s) }
	h.guard = egressguard.New(cfg)
	h.store = h.guard.Store(h.inner)
	h.http = &http.Client{Transport: h.guard.Transport(h.api, github.Classifier{})}
	return h
}

func key(run string) deliverystate.Key {
	return deliverystate.Key{Tenant: "t", Scope: "comments:client", Run: run, Channel: "github://o/r/issues/1", Target: "github://o/r/issues/1"}
}

// write is one delivery of a message: the connector marks it pending, then
// writes it inside Update. It reports whether a request reached the provider.
func (h *harness) write(k deliverystate.Key, method string) (sent bool, covered bool, err error) {
	h.t.Helper()
	before := h.api.requests()
	ctx, attempt := h.guard.Begin(h.t.Context())
	var writeErr error
	err = h.store.Update(ctx, k, func(data []byte) ([]byte, bool, error) {
		req, _ := http.NewRequestWithContext(ctx, method, "https://api.github.com/repos/o/r/issues/1/comments", nil)
		resp, doErr := h.http.Do(req)
		if doErr != nil {
			writeErr = doErr
			return []byte("pending"), true, nil
		}
		_ = resp.Body.Close()
		if resp.StatusCode > 299 {
			writeErr = fmt.Errorf("status %d", resp.StatusCode)
			return []byte("pending"), true, nil
		}
		return []byte("written"), false, nil
	})
	if err == nil {
		err = writeErr
	}
	return h.api.requests() > before, attempt.Covers(err), err
}

func (h *harness) pending() []deliverystate.Key {
	h.t.Helper()
	keys, err := h.store.Pending(h.t.Context(), "comments:client", 256)
	if err != nil {
		h.t.Fatal(err)
	}
	return keys
}

// A message the provider refuses for good is stopped by its first write:
// it leaves the pending list, takes no further event and sends nothing more.
func TestAPermanentRefusalStopsItsMessage(t *testing.T) {
	h := newHarness(t, egressguard.Policy{}, 403)
	sent, covered, err := h.write(key("run"), http.MethodPost)
	if !sent || !covered || err == nil {
		t.Fatalf("the refused write: sent=%v covered=%v err=%v", sent, covered, err)
	}
	if len(h.stopped) != 1 || h.stopped[0].Class != egressguard.Permanent || h.stopped[0].Status != 403 {
		t.Fatalf("stopped: %+v", h.stopped)
	}
	if got := h.pending(); len(got) != 0 {
		t.Fatalf("a stopped message is still pending: %v", got)
	}
	if inner, _ := h.inner.Pending(t.Context(), "comments:client", 256); len(inner) != 0 {
		t.Fatalf("a stopped message is still pending in the store itself: %v", inner)
	}
	for range 10 {
		if sent, _, err := h.write(key("run"), http.MethodPost); sent || err != nil {
			t.Fatalf("a stopped message was written again: sent=%v err=%v", sent, err)
		}
	}
	if len(h.stopped) != 1 || h.api.requests() != 1 {
		t.Fatalf("stopped %d times with %d requests, want 1 and 1", len(h.stopped), h.api.requests())
	}
	// Another message of the same client is its own.
	if sent, _, err := h.write(key("other"), http.MethodPost); !sent || err != nil {
		t.Fatalf("another run's message: sent=%v err=%v", sent, err)
	}
}

// A guard that starts with nothing in memory, as after a restart, reads the
// stopped message from the record and leaves it alone.
func TestAStoppedMessageStaysStoppedForANewGuard(t *testing.T) {
	failures := egressguard.NewMemoryFailures()
	api := &provider{script: []int{403}}
	inner := deliverystate.NewMemory()
	for round := range 3 {
		guard := egressguard.New(egressguard.Config{Failures: failures})
		store := guard.Store(inner)
		client := &http.Client{Transport: guard.Transport(api, github.Classifier{})}
		ctx, _ := guard.Begin(t.Context())
		_ = store.Update(ctx, key("run"), func([]byte) ([]byte, bool, error) {
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.github.com/x", nil)
			if resp, err := client.Do(req); err == nil {
				_ = resp.Body.Close()
			}
			return []byte("pending"), true, nil
		})
		if api.requests() != 1 {
			t.Fatalf("round %d: %d requests, want the 1 that was refused", round, api.requests())
		}
	}
}

// Transient failures of one message wait twice as long each time, up to the
// cap, and stop the message when its attempts run out.
func TestATransientFailureBacksOffWithJitterAndACapThenGivesUp(t *testing.T) {
	policy := egressguard.Policy{BackoffBase: time.Second, BackoffMax: 8 * time.Second, MaxAttempts: 6, BreakerThreshold: 1000}
	h := newHarness(t, policy, 500, 502, 503, 500, 500, 500, 500)
	var waits []time.Duration
	last := h.clock.at
	for range 400 {
		sent, covered, err := h.write(key("run"), http.MethodPost)
		if err != nil && !covered {
			t.Fatalf("a failure the guard handled was not covered: %v", err)
		}
		if sent {
			waits = append(waits, h.clock.at.Sub(last))
			last = h.clock.at
		}
		h.clock.at = h.clock.at.Add(500 * time.Millisecond)
	}
	want := []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second}
	if fmt.Sprint(waits) != fmt.Sprint(want) {
		t.Fatalf("attempts were sent after %v, want %v", waits, want)
	}
	if len(h.stopped) != 1 || h.stopped[0].Class != egressguard.Exhausted || h.stopped[0].Attempts != 6 {
		t.Fatalf("stopped: %+v", h.stopped)
	}

	// Jitter spreads a wait over the upper half of its window.
	low := newHarness(t, egressguard.Policy{BackoffBase: 4 * time.Second, Jitter: func() float64 { return 0 }}, 500)
	_, _, _ = low.write(key("run"), http.MethodPost)
	low.clock.at = low.clock.at.Add(1999 * time.Millisecond)
	if sent, _, _ := low.write(key("run"), http.MethodPost); sent {
		t.Fatal("a retry was sent before half its backoff")
	}
	low.clock.at = low.clock.at.Add(time.Millisecond)
	if sent, _, _ := low.write(key("run"), http.MethodPost); !sent {
		t.Fatal("with no jitter a retry waits half its backoff, and was not sent then")
	}
}

// A network error is a transient failure too, and its text is not kept.
func TestANetworkErrorIsTransientAndItsTextIsNotKept(t *testing.T) {
	h := newHarness(t, egressguard.Policy{MaxAttempts: 1})
	h.api.fail = errors.New("dial tcp: private-network-detail Bearer ghs_secretsecretsecret")
	if sent, covered, _ := h.write(key("run"), http.MethodPost); !sent || !covered {
		t.Fatalf("sent=%v covered=%v", sent, covered)
	}
	if len(h.stopped) != 1 || strings.Contains(h.stopped[0].Error(), "private") || strings.Contains(h.stopped[0].Error(), "ghs_") {
		t.Fatalf("stopped: %+v", h.stopped)
	}
}

// A read the provider refuses does not stop a message at once, and counts
// for nothing against the client's writes.
func TestARefusedReadIsRetriedAndDoesNotOpenTheCircuit(t *testing.T) {
	h := newHarness(t, egressguard.Policy{BreakerThreshold: 2}, 404, 404, 404)
	for range 3 {
		if _, covered, err := h.write(key("run"), http.MethodGet); err == nil || !covered {
			t.Fatalf("covered=%v err=%v", covered, err)
		}
		h.clock.at = h.clock.at.Add(time.Hour)
	}
	if len(h.stopped) != 0 || !h.guard.Health().Healthy {
		t.Fatalf("stopped %+v, health %+v", h.stopped, h.guard.Health())
	}
}

// The circuit opens after the threshold, lets one probe through when its
// cooling ends, doubles the cooling when the probe is refused, up to its
// cap, and closes when a probe is accepted.
func TestTheCircuitOpensProbesAndCloses(t *testing.T) {
	policy := egressguard.Policy{BreakerThreshold: 3, BreakerCooling: time.Minute, BreakerMaxCooling: 4 * time.Minute}
	h := newHarness(t, policy, 403, 403, 403, 403, 403, 403, 403)
	run := 0
	next := func() (bool, error) {
		run++
		sent, _, err := h.write(key(fmt.Sprint("run-", run)), http.MethodPost)
		return sent, err
	}
	for range 3 {
		if sent, _ := next(); !sent {
			t.Fatal("a write before the threshold was held")
		}
	}
	for _, cooling := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 4 * time.Minute} {
		health := h.guard.Health()
		if health.Healthy || health.State != "circuit_open" || !health.Until.Equal(h.clock.at.Add(cooling)) {
			t.Fatalf("cooling %v: health %+v at %v", cooling, health, h.clock.at)
		}
		sent, err := next()
		var blocked *egressguard.Blocked
		if sent || !errors.As(err, &blocked) || !strings.Contains(blocked.Error(), "open circuit") {
			t.Fatalf("a write with the circuit open: sent=%v err=%v", sent, err)
		}
		if until, held := h.guard.Held(); !held || !until.Equal(h.clock.at.Add(cooling)) {
			t.Fatalf("held=%v until %v", held, until)
		}
		h.clock.at = h.clock.at.Add(cooling)
		if sent, _ := next(); !sent {
			t.Fatalf("no probe was sent after %v", cooling)
		}
	}
	// The script is spent: the next probe is accepted.
	h.clock.at = h.clock.at.Add(4 * time.Minute)
	if sent, err := next(); !sent || err != nil {
		t.Fatalf("the accepted probe: sent=%v err=%v", sent, err)
	}
	if !h.guard.Health().Healthy {
		t.Fatalf("health after an accepted probe: %+v", h.guard.Health())
	}
	if last := h.health[len(h.health)-1]; !last.Healthy {
		t.Fatalf("the host was not told writes resumed: %+v", h.health)
	}
	if requests := h.api.requests(); requests != 8 {
		t.Fatalf("%d requests, want 3 before the circuit opened, 4 refused probes and 1 accepted", requests)
	}
}

// While writes are held the store lists nothing pending, so a flush has
// nothing to lock and nothing to send; reads still go out.
func TestHeldWritesListNothingPendingAndLetReadsThrough(t *testing.T) {
	h := newHarness(t, egressguard.Policy{}, 429)
	if _, covered, _ := h.write(key("run"), http.MethodPost); !covered {
		t.Fatal("a rate-limited write was not covered")
	}
	if inner, _ := h.inner.Pending(t.Context(), "comments:client", 256); len(inner) != 1 {
		t.Fatalf("a rate-limited message must stay pending in the store: %v", inner)
	}
	if got := h.pending(); len(got) != 0 {
		t.Fatalf("pending while held: %v", got)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.github.com/repos/o/r", nil)
	resp, err := h.http.Do(req)
	if err != nil {
		t.Fatalf("a read while writes are held: %v", err)
	}
	_ = resp.Body.Close()
	h.clock.at = h.clock.at.Add(time.Minute)
	if got := h.pending(); len(got) != 1 {
		t.Fatalf("pending after the pause: %v", got)
	}
}

// A connector's bookkeeping in the same store is not a message and is
// passed through untouched.
func TestBookkeepingScopesAreNotGuarded(t *testing.T) {
	h := newHarness(t, egressguard.Policy{}, 403)
	k := key("run")
	k.Scope = "feedback:client"
	ctx, _ := h.guard.Begin(t.Context())
	for range 3 {
		calls := 0
		if err := h.store.Update(ctx, k, func([]byte) ([]byte, bool, error) { calls++; return nil, true, nil }); err != nil || calls != 1 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	}
}

// An error with a part the guard never saw is not covered: the caller must
// still hear of it.
func TestAnErrorTheGuardNeverSawIsNotCovered(t *testing.T) {
	h := newHarness(t, egressguard.Policy{}, 403)
	_, attempt := h.guard.Begin(t.Context())
	if attempt.Covers(errors.New("store is down")) || attempt.Covers(nil) {
		t.Fatal("an attempt with no refusal covered an error")
	}
	_, covered, err := h.write(key("run"), http.MethodPost)
	if !covered {
		t.Fatal("the refusal alone was not covered")
	}
	ctx, attempt := h.guard.Begin(t.Context())
	_ = h.store.Update(ctx, key("second"), func([]byte) ([]byte, bool, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.github.com/x", nil)
		_, _ = h.http.Do(req)
		return nil, true, nil
	})
	if attempt.Covers(errors.Join(err, errors.New("store is down"))) {
		t.Fatal("a refusal joined with another failure was covered")
	}
}

func reactionKey(run string) deliverystate.Key {
	k := key(run)
	k.Scope = "reactions:client"
	return k
}

// roles is a host's Role: a reaction acknowledges a run and a check run
// shows its status. Everything else is the reply.
func roles(k deliverystate.Key) egressguard.Role {
	switch egressguard.MessageKind(k) {
	case "reactions":
		return egressguard.Acknowledgement
	case "checks":
		return egressguard.Status
	}
	return egressguard.Reply
}

func checkKey(run string) deliverystate.Key {
	k := key(run)
	k.Scope = "checks:client"
	return k
}

// A refused write the reply does not need, such as a reaction, stops that
// message alone. Nobody is told a reply was refused, the client's circuit does
// not count it, the reply is still written, and the client's health says what
// was refused until such a write is accepted again.
func TestARefusedOptionalWriteStopsOnlyItself(t *testing.T) {
	refused := make([]int, egressguard.DefaultBreakerThreshold+1)
	for i := range refused {
		refused[i] = http.StatusForbidden
	}
	h := newHarnessConfig(t, egressguard.Config{Role: roles}, refused...)
	for i := range refused {
		if sent, covered, err := h.write(reactionKey(fmt.Sprint("run-", i)), http.MethodPost); !sent || !covered || err == nil {
			t.Fatalf("reaction %d: sent=%v covered=%v err=%v", i, sent, covered, err)
		}
	}
	if len(h.stopped) != 0 {
		t.Fatalf("refused reactions were reported as refused replies: %+v", h.stopped)
	}
	if _, held := h.guard.Held(); held {
		t.Fatalf("refused reactions paused the client's writes: %+v", h.guard.Health())
	}
	health := h.guard.Health()
	if health.Healthy || health.State != "partly_refused" || health.Last == nil || health.Last.Status != http.StatusForbidden || health.Consecutive != 0 {
		t.Fatalf("health after refused reactions: %+v", health)
	}
	if len(h.health) != 1 || h.health[0].State != "partly_refused" {
		t.Fatalf("the host was not told once: %+v", h.health)
	}
	if !strings.Contains(health.Message(), "Replies are still sent") {
		t.Fatalf("health message: %q", health.Message())
	}
	// The refused reaction is not written again. The run's reply is.
	if sent, _, err := h.write(reactionKey("run-0"), http.MethodPost); sent || err != nil {
		t.Fatalf("a stopped reaction was written again: sent=%v err=%v", sent, err)
	}
	if sent, _, err := h.write(key("run-0"), http.MethodPost); !sent || err != nil {
		t.Fatalf("the reply: sent=%v err=%v", sent, err)
	}
	if got := h.guard.Health(); got.State != "partly_refused" {
		t.Fatalf("an accepted reply hid the refused reactions: %+v", got)
	}
	// The permission is granted: the next reaction is accepted.
	if sent, _, err := h.write(reactionKey("later"), http.MethodPost); !sent || err != nil {
		t.Fatalf("a later reaction: sent=%v err=%v", sent, err)
	}
	if got := h.guard.Health(); !got.Healthy || len(h.health) != 2 || !h.health[1].Healthy {
		t.Fatalf("health after an accepted reaction: %+v, told %+v", got, h.health)
	}
}

// With roles named, a refused reply is still stopped and reported,
// and still counts toward the client's circuit.
func TestARefusedReplyStillStopsWhenRolesAreNamed(t *testing.T) {
	h := newHarnessConfig(t, egressguard.Config{Role: roles, Policy: egressguard.Policy{BreakerThreshold: 1}}, http.StatusForbidden)
	if sent, covered, err := h.write(key("run"), http.MethodPost); !sent || !covered || err == nil {
		t.Fatalf("sent=%v covered=%v err=%v", sent, covered, err)
	}
	if len(h.stopped) != 1 || h.stopped[0].Status != http.StatusForbidden {
		t.Fatalf("stopped: %+v", h.stopped)
	}
	if got := h.guard.Health(); got.State != "circuit_open" {
		t.Fatalf("health: %+v", got)
	}
}

// A refused write outside any message, such as an agent's tool adding a
// label, stops no message and is reported as no refused reply.
func TestARefusedWriteOutsideAMessageStopsNothing(t *testing.T) {
	h := newHarnessConfig(t, egressguard.Config{Role: roles}, http.StatusForbidden)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://api.github.com/repos/o/r/issues/1/labels", nil)
	resp, err := h.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(h.stopped) != 0 {
		t.Fatalf("status %d, stopped %+v", resp.StatusCode, h.stopped)
	}
	if sent, _, err := h.write(key("run"), http.MethodPost); !sent || err != nil {
		t.Fatalf("the reply after a refused label: sent=%v err=%v", sent, err)
	}
}

// A guard that starts fresh, after a restart or in another process, says so
// the first time a write of each kind is accepted, so its host can clear a
// refusal of that kind another guard kept.
func TestAFreshGuardSaysWhenAnAcknowledgementIsAccepted(t *testing.T) {
	h := newHarnessConfig(t, egressguard.Config{Role: roles})
	if sent, _, err := h.write(reactionKey("run"), http.MethodPost); !sent || err != nil {
		t.Fatalf("sent=%v err=%v", sent, err)
	}
	if sent, _, err := h.write(reactionKey("next"), http.MethodPost); !sent || err != nil {
		t.Fatalf("sent=%v err=%v", sent, err)
	}
	if len(h.health) != 1 || !h.health[0].Healthy || fmt.Sprint(h.health[0].Accepted) != "[reactions]" {
		t.Fatalf("health notes: %+v", h.health)
	}
	kept := egressguard.Refusal{Class: egressguard.Permanent, Provider: "github", Method: http.MethodPost, Path: "/repos/o/r/issues/1/reactions", Status: 403}
	if merged := h.health[0].Merge(map[string]egressguard.Refusal{"reactions": kept}); !merged.Healthy || len(merged.Partial) != 0 {
		t.Fatalf("an accepted reaction did not clear a kept refused reaction: %+v", merged)
	}
	kept.Path = "/repos/o/r/check-runs"
	if merged := h.health[0].Merge(map[string]egressguard.Refusal{"checks": kept}); merged.Healthy || merged.State != "partly_refused" || merged.Last == nil || merged.Last.Path != kept.Path {
		t.Fatalf("an accepted reaction cleared a kept refused check run: %+v", merged)
	}
}

// Each kind of write the reply does not need is tracked apart: an accepted
// check run does not clear a refused reaction.
func TestRefusedKindsAreTrackedApart(t *testing.T) {
	h := newHarnessConfig(t, egressguard.Config{Role: roles}, http.StatusForbidden, http.StatusCreated)
	_, _, _ = h.write(reactionKey("run"), http.MethodPost)
	_, _, _ = h.write(checkKey("run"), http.MethodPost)
	got := h.guard.Health()
	if got.State != "partly_refused" || len(got.Partial) != 1 || got.Partial["reactions"].Status != http.StatusForbidden {
		t.Fatalf("health after a refused reaction and an accepted check run: %+v", got)
	}
	for _, note := range h.health {
		if note.Healthy {
			t.Fatalf("the host was told the client is healthy while a reaction is refused: %+v", h.health)
		}
	}
}

// A refused check run is told to the host once, as a refused reply is, but it
// does not count toward the client's circuit, and Health names it.
func TestARefusedStatusIsToldButDoesNotOpenTheCircuit(t *testing.T) {
	h := newHarnessConfig(t, egressguard.Config{Role: roles, Policy: egressguard.Policy{BreakerThreshold: 1}}, http.StatusForbidden)
	if sent, covered, err := h.write(checkKey("run"), http.MethodPost); !sent || !covered || err == nil {
		t.Fatalf("sent=%v covered=%v err=%v", sent, covered, err)
	}
	if len(h.stopped) != 1 {
		t.Fatalf("a refused check run was not told: %+v", h.stopped)
	}
	if _, held := h.guard.Held(); held {
		t.Fatalf("a refused check run opened the circuit: %+v", h.guard.Health())
	}
	if got := h.guard.Health(); got.State != "partly_refused" || got.Partial["checks"].Status != http.StatusForbidden {
		t.Fatalf("health: %+v", got)
	}
}

// A read made for no message, as a feedback poll makes, is still reported to
// its attempt with the status the provider gave, so the caller can tell a
// comment that was deleted from a provider that failed.
func TestAnAttemptReportsTheRefusalOfAReadForNoMessage(t *testing.T) {
	h := newHarness(t, egressguard.Policy{}, http.StatusNotFound, http.StatusBadGateway)
	ctx, attempt := h.guard.Begin(t.Context())
	for range 2 {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/o/r/issues/comments/7/reactions?per_page=100&page=1", nil)
		resp, err := h.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	got := attempt.Refused()
	if len(got) != 2 || got[0].Status != http.StatusNotFound || got[0].Class != egressguard.Permanent || got[0].Method != http.MethodGet ||
		got[0].Path != "/repos/o/r/issues/comments/7/reactions" || got[1].Status != http.StatusBadGateway || got[1].Class != egressguard.Transient {
		t.Fatalf("refused: %+v", got)
	}
	if _, held := h.guard.Held(); held {
		t.Fatal("a refused read held the client's writes")
	}
	var none *egressguard.Attempt
	if none.Refused() != nil {
		t.Fatal("no attempt reported a refusal")
	}
}

// Inside a message's update, a provider call knows the message it is for.
func TestMessageOfNamesTheMessageBeingWritten(t *testing.T) {
	h := newHarness(t, egressguard.Policy{})
	ctx, _ := h.guard.Begin(t.Context())
	if _, ok := egressguard.MessageOf(ctx); ok {
		t.Fatal("a message was named outside any update")
	}
	k := deliverystate.Key{Tenant: "t", Scope: "reactions:client", Run: "run", Channel: "github://o/r/issues/1", Target: "github://o/r/issues/1"}
	var seen deliverystate.Key
	var named bool
	if err := h.store.Update(ctx, k, func([]byte) ([]byte, bool, error) {
		seen, named = egressguard.MessageOf(ctx)
		return nil, false, nil
	}); err != nil {
		t.Fatal(err)
	}
	if !named || seen != k || egressguard.MessageKind(seen) != "reactions" {
		t.Fatalf("named %v: %+v", named, seen)
	}
	if _, ok := egressguard.MessageOf(ctx); ok {
		t.Fatal("the message was still named after its update")
	}
	if _, ok := egressguard.MessageOf(t.Context()); ok {
		t.Fatal("a message was named with no attempt")
	}
}

// A message whose delivery state cannot be updated is held alone, for a
// backoff that doubles, and is listed again once an update succeeds.
func TestAMessageWhoseStateFailsIsHeldAlone(t *testing.T) {
	h := newHarness(t, egressguard.Policy{})
	bad, good := key("bad"), key("good")
	for _, k := range []deliverystate.Key{bad, good} {
		if err := h.inner.Update(t.Context(), k, func([]byte) ([]byte, bool, error) { return []byte("pending"), true, nil }); err != nil {
			t.Fatal(err)
		}
	}
	broken := errors.New("sink: unsupported state format 9")
	fail := func() error {
		ctx, _ := h.guard.Begin(t.Context())
		return h.store.Update(ctx, bad, func([]byte) ([]byte, bool, error) { return nil, false, broken })
	}
	if err := fail(); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	if got := h.pending(); len(got) != 1 || got[0] != good {
		t.Fatalf("pending while the failed message is held: %v", got)
	}
	h.clock.at = h.clock.at.Add(egressguard.DefaultBackoffBase)
	if got := h.pending(); len(got) != 2 {
		t.Fatalf("pending after the backoff: %v", got)
	}
	_ = fail()
	h.clock.at = h.clock.at.Add(egressguard.DefaultBackoffBase)
	if got := h.pending(); len(got) != 1 {
		t.Fatalf("the second backoff did not double: %v", got)
	}
	h.clock.at = h.clock.at.Add(egressguard.DefaultBackoffBase)
	ctx, _ := h.guard.Begin(t.Context())
	if err := h.store.Update(ctx, bad, func([]byte) ([]byte, bool, error) { return []byte("pending"), true, nil }); err != nil {
		t.Fatal(err)
	}
	if got := h.pending(); len(got) != 2 {
		t.Fatalf("pending after an update succeeded: %v", got)
	}
	if _, held := h.guard.Held(); held {
		t.Fatal("a failed state held the client's writes")
	}
}

// Two replicas guard one client's writes. The provider asks one of them to
// pause; the other holds its writes too once it reads the shared pause,
// within pauseRecheck, sends nothing until the pause ends, and then writes.
// Its own health says nothing: the replica that was asked tells it.
func TestARateLimitPausesEveryReplica(t *testing.T) {
	shared := &egressguard.MemoryPauses{}
	a := newHarnessConfig(t, egressguard.Config{Pauses: shared}, 429)
	// Each harness keeps its own clock, at the same instant.
	b := newHarnessConfig(t, egressguard.Config{Pauses: shared})
	if sent, covered, _ := a.write(key("run"), http.MethodPost); !sent || !covered {
		t.Fatalf("the rate-limited write: sent %v, covered %v", sent, covered)
	}
	until, held := a.guard.Held()
	if !held {
		t.Fatal("the replica the provider asked does not hold its writes")
	}
	if got, err := shared.Load(); err != nil || !got.Until.Equal(until) || got.Refusal.Class != egressguard.RateLimited {
		t.Fatalf("the shared pause = %+v %v, want until %s", got, err, until)
	}

	if at, held := b.guard.Held(); !held || !at.Equal(until) {
		t.Fatalf("the other replica holds %v until %s, want until %s", held, at, until)
	}
	if sent, covered, _ := b.write(key("other"), http.MethodPost); sent || !covered {
		t.Fatalf("the other replica wrote during the pause: sent %v, covered %v", sent, covered)
	}
	if len(b.health) != 0 {
		t.Fatalf("the other replica told its health %+v of a pause it was not asked for", b.health)
	}
	b.clock.at = until.Add(time.Second)
	if _, held := b.guard.Held(); held {
		t.Fatal("the other replica still holds its writes after the pause")
	}
	if sent, _, err := b.write(key("other"), http.MethodPost); !sent || err != nil {
		t.Fatalf("after the pause the other replica's write: sent %v, %v", sent, err)
	}
}

// A shared pause that cannot be read holds nothing, and the guard reads it
// again only after a while, not on every call.
func TestASharedPauseThatCannotBeReadHoldsNothing(t *testing.T) {
	broken := &brokenPauses{}
	h := newHarnessConfig(t, egressguard.Config{Pauses: broken})
	for range 3 {
		if _, held := h.guard.Held(); held {
			t.Fatal("an unreadable shared pause holds writes")
		}
	}
	if broken.loads != 1 {
		t.Fatalf("the shared pause was read %d times in one moment, want once", broken.loads)
	}
	h.clock.at = h.clock.at.Add(time.Minute)
	h.guard.Held()
	if broken.loads != 2 {
		t.Fatalf("the shared pause was read %d times after a minute, want twice", broken.loads)
	}
}

type brokenPauses struct{ loads int }

func (b *brokenPauses) Load() (egressguard.Pause, error) {
	b.loads++
	return egressguard.Pause{}, errors.New("the store is down")
}

func (b *brokenPauses) Save(egressguard.Pause) error { return errors.New("the store is down") }

// limits answers GitHub's way: a search is refused while searchLimited, with
// the headers GitHub sends when the search resource (30 a minute) is spent,
// a call named in coreLimited is refused for the core resource, and
// everything else is accepted.
type limits struct {
	mu            sync.Mutex
	reset         time.Time
	searchLimited bool
	coreLimited   string
	// secondary names a call refused with a secondary rate limit, whose
	// headers name secondaryResource, ask for a minute and leave quota.
	secondary         string
	secondaryResource string
	sent              []string
}

func (l *limits) RoundTrip(r *http.Request) (*http.Response, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, r.Method+" "+r.URL.Path)
	h := http.Header{}
	refuse := func(resource string) (*http.Response, error) {
		h.Set("X-RateLimit-Remaining", "0")
		h.Set("X-RateLimit-Reset", strconv.FormatInt(l.reset.Unix(), 10))
		h.Set("X-RateLimit-Resource", resource)
		return &http.Response{StatusCode: http.StatusForbidden, Header: h, Body: io.NopCloser(strings.NewReader(`{"message":"API rate limit exceeded for installation ID 1."}`))}, nil
	}
	switch {
	case r.Method+" "+r.URL.Path == l.secondary:
		h.Set("Retry-After", "60")
		h.Set("X-RateLimit-Remaining", "4987")
		h.Set("X-RateLimit-Resource", l.secondaryResource)
		return &http.Response{StatusCode: http.StatusForbidden, Header: h, Body: io.NopCloser(strings.NewReader(`{"message":"You have exceeded a secondary rate limit. Please wait a few minutes before you try again.","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`))}, nil
	case strings.HasPrefix(r.URL.Path, "/search/") && l.searchLimited:
		return refuse("search")
	case r.Method+" "+r.URL.Path == l.coreLimited:
		return refuse("core")
	}
	return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
}

func (l *limits) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.sent)
}

// GitHub keeps its search limit apart from the core limit that comments and
// reviews count against. A search that is rate limited holds the next
// searches until the reset GitHub gave, and no comment, no other read and
// no write; the client's health says nothing of it. A rate limit of the
// core resource still pauses every write, even when a read was refused.
func TestASearchRateLimitPausesOnlySearches(t *testing.T) {
	clk := &clock{at: time.Unix(1_800_000_000, 0)}
	gh := &limits{reset: clk.at.Add(40 * time.Second), searchLimited: true}
	var told []egressguard.Health
	g := egressguard.New(egressguard.Config{Clock: clk.now, OnHealth: func(h egressguard.Health) { told = append(told, h) }})
	client := &http.Client{Transport: g.Transport(gh, github.Classifier{})}
	call := func(method, path string) (int, error) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), method, "https://api.github.com"+path, nil)
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_ = resp.Body.Close()
		return resp.StatusCode, nil
	}

	if status, err := call(http.MethodGet, "/search/issues"); err != nil || status != http.StatusForbidden {
		t.Fatalf("the refused search: %d %v", status, err)
	}
	if until, held := g.Held(); held {
		t.Fatalf("a search rate limit holds every write until %s", until)
	}
	if status, err := call(http.MethodPost, "/repos/o/r/issues/1/comments"); err != nil || status != http.StatusOK {
		t.Fatalf("a comment after a search rate limit: %d %v", status, err)
	}
	if status, err := call(http.MethodGet, "/repos/o/r/pulls/1"); err != nil || status != http.StatusOK {
		t.Fatalf("a core read after a search rate limit: %d %v", status, err)
	}
	if h := g.Health(); !h.Healthy || len(told) != 0 {
		t.Fatalf("a search rate limit changed the health: %+v, told %+v", h, told)
	}

	before := gh.count()
	_, err := call(http.MethodGet, "/search/issues")
	var blocked *egressguard.Blocked
	if !errors.As(err, &blocked) || !blocked.Until.Equal(gh.reset) || !strings.Contains(blocked.Reason, "search") {
		t.Fatalf("the next search during the pause: %v, want held until %s", err, gh.reset)
	}
	if gh.count() != before {
		t.Fatal("a search during the pause reached GitHub")
	}

	clk.at = gh.reset.Add(time.Second)
	gh.searchLimited = false
	if status, err := call(http.MethodGet, "/search/issues"); err != nil || status != http.StatusOK {
		t.Fatalf("a search after the reset: %d %v", status, err)
	}

	gh.coreLimited = "GET /repos/o/r/pulls/1"
	if status, err := call(http.MethodGet, "/repos/o/r/pulls/1"); err != nil || status != http.StatusForbidden {
		t.Fatalf("the read refused for the core resource: %d %v", status, err)
	}
	if _, held := g.Held(); !held {
		t.Fatal("a core rate limit does not hold the client's writes")
	}
	if _, err := call(http.MethodPost, "/repos/o/r/issues/1/comments"); !errors.As(err, &blocked) {
		t.Fatalf("a comment during a core rate limit: %v, want held", err)
	}
}

// GitHub's secondary rate limits apply to the whole integration, even when
// the refused call's headers name the search or the GraphQL resource. So a
// secondary limit on a search, or on a GraphQL push, pauses every write of
// the client, as any other rate limit does.
func TestASecondaryRateLimitOnASeparateResourcePausesEveryWrite(t *testing.T) {
	for _, tc := range []struct{ call, resource string }{
		{"GET /search/issues", "search"},
		{"POST /graphql", "graphql"},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			clk := &clock{at: time.Unix(1_800_000_000, 0)}
			gh := &limits{secondary: tc.call, secondaryResource: tc.resource}
			g := egressguard.New(egressguard.Config{Clock: clk.now})
			client := &http.Client{Transport: g.Transport(gh, github.Classifier{})}
			call := func(call string) (int, error) {
				t.Helper()
				method, path, _ := strings.Cut(call, " ")
				req, _ := http.NewRequestWithContext(t.Context(), method, "https://api.github.com"+path, nil)
				resp, err := client.Do(req)
				if err != nil {
					return 0, err
				}
				_ = resp.Body.Close()
				return resp.StatusCode, nil
			}
			if status, err := call(tc.call); err != nil || status != http.StatusForbidden {
				t.Fatalf("the call refused by a secondary limit: %d %v", status, err)
			}
			until, held := g.Held()
			if !held || !until.Equal(clk.at.Add(time.Minute)) {
				t.Fatalf("a secondary limit on %s holds writes %v until %s, want until %s", tc.call, held, until, clk.at.Add(time.Minute))
			}
			before := gh.count()
			var blocked *egressguard.Blocked
			if _, err := call("POST /repos/o/r/issues/1/comments"); !errors.As(err, &blocked) || gh.count() != before {
				t.Fatalf("a comment during a secondary limit: %v, want held", err)
			}
			if h := g.Health(); h.State != "rate_limited" {
				t.Fatalf("health during a secondary limit: %+v", h)
			}
		})
	}
}
