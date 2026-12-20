package platform

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/durable/ledger"
	dqueue "github.com/urmzd/humagen-sdk/durable/queue"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
	"github.com/urmzd/humagen/pkg/threads"
)

// Fail only the receipt table, leaving message admission, the ledger and
// provider transport real. Returning an error after a committed reservation
// models losing the reservation acknowledgement before launching the worker.
type interruptedRelayStore struct {
	state.Store
	status string
	commit bool
	faults int
}

func (s *interruptedRelayStore) Write(ctx context.Context, namespace string, ops ...state.Op) error {
	if namespace == "console-relays" {
		for _, op := range ops {
			var receipt relayReceipt
			if json.Unmarshal(op.Value, &receipt) == nil && receipt.Status == s.status {
				s.faults++
				if s.commit {
					if err := s.Store.Write(ctx, namespace, ops...); err != nil {
						return err
					}
				}
				return errors.New("interrupted receipt write")
			}
		}
	}
	return s.Store.Write(ctx, namespace, ops...)
}

// The fake provider keeps its accepted posts independently of the platform.
// It can accept the message but lose the response to the sender.
type restartRelayProvider struct {
	relayRecorder
	mu           sync.Mutex
	loseResponse bool
	accepted     int
}

func (r *restartRelayProvider) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := r.calls
	resp, err := r.relayRecorder.RoundTrip(req)
	if err == nil && r.calls > before {
		r.accepted++
		if r.loseResponse {
			_ = resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
	}
	return resp, err
}

func seedRestartRelay(t *testing.T, p *Platform, dest string) (string, ConsoleRelay, string) {
	t.Helper()
	who := person("acme", "ana")
	at := p.now()
	if _, err := p.Agents.Create(t.Context(), who.Tenant, wire.AgentSpec{Name: "lead", Provider: "offline", Model: "offline", SystemPrompt: "Check the shift"}, "test"); err != nil {
		t.Fatal(err)
	}
	c := clients.Client{ID: "app", Name: "App", Surface: clients.GitHub, Identity: clients.Identity{Owners: []string{"acme"}, Installation: "101", AppID: "123"}, Enabled: true, Agents: []string{"lead"}, GitHub: &clients.GitHubOptions{ActionRepositories: []string{"acme/widgets"}}}
	sf := threads.Surface{Client: c.ID, Channel: "acme/widgets", TS: dest}
	parent := "github://acme/widgets/" + dest
	a := accounts.Account{Surface: accounts.GitHub, Subject: who.Subject, Login: "ana", ID: "42", At: at}
	provider := GitHubAccount
	if dest == rootTS {
		c.Surface = clients.Slack
		c.Identity = clients.Identity{AppID: "A01", Team: "T0TEAM"}
		c.GitHub = nil
		c.Slack = &clients.SlackOptions{ActionChannels: []string{"C0123"}}
		sf.Channel = "C0123"
		parent = surfacePlace(c.Identity.Team, sf.Channel, dest)
		a.Surface, a.ID, a.Team = accounts.Slack, "U123", c.Identity.Team
		provider = SlackAccount
	}
	if _, err := p.Clients.Create(who.Tenant, c, clients.DefaultCaps(), at); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Accounts.Link(who.Tenant, a); err != nil {
		t.Fatal(err)
	}
	rec, err := p.Sessions.Open(t.Context(), who.Tenant, session.Open{Parent: parent, Agent: "lead", Channel: wire.Channel(who.Tenant)})
	if err != nil {
		t.Fatal(err)
	}
	th := threads.Thread{ID: rec.ID, Project: projects.Root, Channel: projects.General, Title: "Shift planning", Default: "lead", Agents: []string{"lead"}, Visibility: threads.Private, Participants: []threads.Participant{{Kind: threads.Person, Name: "ana", Owner: true, At: at}, {Kind: threads.Person, Name: "ben", At: at}}, CreatedBy: "ana", Surface: &sf, Session: &threads.SessionIdentity{Agent: "lead", Parent: parent}}
	if _, err := p.Threads.Create(who.Tenant, th, at); err != nil {
		t.Fatal(err)
	}
	return rec.ID, ConsoleRelay{Destination: sf, Text: "Please check the morning shift.", Key: "restart-send"}, provider
}

func consentRestartRelay(t *testing.T, p *Platform, provider string) {
	t.Helper()
	who := person("acme", "ana")
	start, err := p.AuthorizeAccount(t.Context(), who, provider, ConnectionAuthorizationInput{Posting: true}, "browser")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(start.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.CompleteAccount(t.Context(), who, provider, u.Query().Get("state"), "code", "browser"); err != nil {
		t.Fatal(err)
	}
}

type relayRestartCut struct {
	name, failStatus, stored, after string
	commit, loseResponse, noConsent bool
	accepted                        int
}

// Both platform instances open the same backends. The memory variant models
// an external durable store; the Postgres variant reopens the actual stores.
func TestConsoleRelayAcrossRestart(t *testing.T) {
	cuts := []relayRestartCut{
		{name: "before-reservation", failStatus: "pending", after: "unconfirmed"},
		{name: "after-reservation", failStatus: "pending", commit: true, stored: "pending", after: "unconfirmed"},
		{name: "accepted-response-lost", loseResponse: true, stored: "unconfirmed", after: "unconfirmed", accepted: 1},
		{name: "accepted-receipt-lost", failStatus: "sent", stored: "pending", after: "unconfirmed", accepted: 1},
		{name: "confirmed", stored: "sent", after: "sent", accepted: 1},
		{name: "known-unsent-no-consent", noConsent: true, stored: "connect", after: "connect"},
		{name: "known-unsent-no-slot", stored: "blocked", after: "blocked"},
	}
	for _, backend := range []string{"memory", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			for _, dest := range []string{rootTS, "issues/42", "pull/42"} {
				t.Run(dest, func(t *testing.T) {
					for _, cut := range cuts {
						t.Run(cut.name, func(t *testing.T) { testConsoleRelayRestart(t, backend, dest, cut) })
					}
				})
			}
		})
	}
}

func testConsoleRelayRestart(t *testing.T, backend, dest string, cut relayRestartCut) {
	var open func() (Backends, func() error)
	if backend == "memory" {
		b := Backends{State: state.NewMemory(), Agents: wire.NewMemoryAgents(), Ledger: ledger.NewMemory(), Queue: dqueue.NewMemory()}
		open = func() (Backends, func() error) { return b, func() error { return nil } }
	} else {
		pool := statetest.Pool(t)
		open = func() (Backends, func() error) {
			b, release, err := OpenPostgres(t.Context(), pool)
			if err != nil {
				t.Fatal(err)
			}
			return b, release
		}
	}
	fake := &restartRelayProvider{loseResponse: cut.loseResponse}
	client := &http.Client{Transport: fake}
	provider := accountProvider(GitHubAccount)
	if dest == rootTS {
		provider = accountProvider(SlackAccount)
	}
	provider.ClientID, provider.ClientSecret = "client", "fixture"
	at := time.Now().UTC()
	var elapsed atomic.Int64
	cfg := Config{ClientHTTP: client, Now: func() time.Time { return at.Add(time.Duration(elapsed.Load())) }, ConnectionAuth: &connectionauth.Config{HTTP: client, Key: []byte(strings.Repeat("k", 32)), RedirectURL: "https://humagen.test/connections/callback", Providers: []connectionauth.Provider{provider}}}
	newPlatform := func() (*Platform, func()) {
		t.Helper()
		b, release := open()
		cfg.Backends, cfg.Workspace = b, t.TempDir()
		p, err := New(cfg)
		if err != nil {
			_ = release()
			t.Fatal(err)
		}
		closed := false
		closePlatform := func() {
			if !closed {
				closed = true
				if err := errors.Join(p.Close(), release()); err != nil {
					t.Error(err)
				}
			}
		}
		t.Cleanup(closePlatform)
		return p, closePlatform
	}
	p, stop := newPlatform()
	id, relay, providerID := seedRestartRelay(t, p, dest)
	if !cut.noConsent {
		consentRestartRelay(t, p, providerID)
	}
	store := cfg.Backends.Shared
	if store == nil {
		store = cfg.Backends.State
	}
	fault := &interruptedRelayStore{Store: store, status: cut.failStatus, commit: cut.commit}
	if cut.failStatus != "" {
		p.relayReceipts = state.NewTable[relayReceipt](fault, "console-relays")
	}
	if cut.stored == "blocked" {
		// Known unsent: the attempt reserved a receipt, but no worker slot
		// was available. The restarted instance has its own empty slots.
		for range cap(p.relaySlots) {
			p.relaySlots <- struct{}{}
		}
	}
	who := person("acme", "ana")
	in := MessageInput{Text: relay.Text + "\n\n[Done by hand since my last message: 1]\nprivate terminal activity"}
	send := func(p *Platform, whoPrincipal string, r ConsoleRelay) (SessionView, error) {
		return p.PostSession(t.Context(), person("acme", whoPrincipal), id, in, SessionMessageOptions{Relay: &r})
	}
	first, err := send(p, who.Subject, relay)
	if err != nil || first.Posted == nil || len(first.Posted.Runs) != 1 {
		t.Fatalf("first turn did not admit exactly one run: %+v, %v", first.Posted, err)
	}
	mid, rid := first.Posted.Message.ID, first.Posted.Runs[0].ID
	p.relayWork.Wait()
	if cut.failStatus != "" && fault.faults != 1 {
		t.Fatalf("expected one interrupted write, got %d", fault.faults)
	}
	if fake.accepted != cut.accepted || fake.calls != cut.accepted {
		t.Fatalf("before restart: %d calls, %d accepted; want %d", fake.calls, fake.accepted, cut.accepted)
	}
	if fake.accepted == 1 && fake.text != relay.Text {
		t.Fatalf("provider received more than typed text: %q", fake.text)
	}
	checkReceipt := func(p *Platform, status string) {
		t.Helper()
		it, err := p.relayReceipts.Lookup(who.Tenant, relayKey(who, id, mid))
		if status == "" {
			if !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("receipt should be absent: %+v, %v", it, err)
			}
		} else if err != nil || it.Value.Status != status || it.Value.Digest != relayDigest(relay) {
			t.Fatalf("receipt: %+v, %v; want %s", it, err, status)
		}
	}
	checkReceipt(p, cut.stored)
	stop()

	// A new platform has no worker or queue slot from the old process.
	q, _ := newPlatform()
	checkReceipt(q, cut.stored)
	surface, _ := accountSurface(providerID)
	account, err := q.Accounts.Of(who.Tenant, surface, who.Subject)
	wantGrant := !cut.noConsent
	if err != nil || q.ConnectionAuth.PostingEnabled(who.Tenant, who.Subject, providerID, postingID(account)) != wantGrant {
		t.Fatalf("account or posting grant changed across restart: %v", err)
	}
	if _, err := q.ReadSession(t.Context(), person("acme", "ben"), id, "", "", true); err != nil {
		t.Fatalf("same-session participant must be able to read, but not retry: %v", err)
	}
	if cut.stored == "pending" {
		if got := q.RelayStatus(who, id, mid); got != "pending" {
			t.Fatalf("fresh pending status = %s", got)
		}
		early := relay
		early.Retry = mid
		if got, err := send(q, who.Subject, early); err != nil || got.Delivery != "pending" || got.Posted != nil {
			t.Fatalf("fresh pending retry: %q, %v", got.Delivery, err)
		}
		q.relayWork.Wait()
		if fake.calls != cut.accepted {
			t.Fatal("fresh pending receipt was replayed")
		}
	}
	elapsed.Store(int64(2 * time.Minute))
	if got := q.RelayStatus(who, id, mid); got != cut.after {
		t.Fatalf("restarted status = %s, want %s", got, cut.after)
	}
	retry := relay
	retry.Retry = mid
	for _, other := range []struct{ tenant, subject string }{{"acme", "ben"}, {"other", "ana"}} {
		outsider := person(other.tenant, other.subject)
		if got := q.RelayStatus(outsider, id, mid); got != "unconfirmed" {
			t.Fatalf("receipt leaked to %v: %s", other, got)
		}
		if _, err := q.PostSession(t.Context(), outsider, id, in, SessionMessageOptions{Relay: &retry}); err == nil {
			t.Fatalf("retry accepted for %v", other)
		}
	}
	for _, change := range []func(*ConsoleRelay){
		func(r *ConsoleRelay) { r.Key = "new-key" },
		func(r *ConsoleRelay) {
			r.Destination.Channel = "acme/other"
			if dest == rootTS {
				r.Destination.Channel = "C9999"
			}
		},
		func(r *ConsoleRelay) { r.Text = "different" },
	} {
		tampered := retry
		change(&tampered)
		// Supply matching input so the text case passes prepare and hits
		// the receipt digest check, not just input syntax validation.
		if _, err := q.PostSession(t.Context(), who, id, MessageInput{Text: tampered.Text}, SessionMessageOptions{Relay: &tampered}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("tampered retry was not forbidden: %v", err)
		}
	}
	repeated, err := send(q, who.Subject, relay)
	if err != nil || repeated.Posted == nil || !repeated.Posted.Repeated || repeated.Posted.Message.ID != mid || repeated.Posted.OriginDelivery != cut.after {
		t.Fatalf("repeated send: %+v, %v", repeated.Posted, err)
	}
	if cut.noConsent {
		if got, err := send(q, who.Subject, retry); err != nil || got.Delivery != "pending" || got.Posted != nil {
			t.Fatalf("retry without consent: %q, %v", got.Delivery, err)
		}
		q.relayWork.Wait()
		if got := q.RelayStatus(who, id, mid); got != "connect" || fake.calls != 0 {
			t.Fatalf("retry without consent used a fallback identity: %q, %d calls", got, fake.calls)
		}
		consentRestartRelay(t, q, providerID)
	}
	wantAccepted, wantStatus := cut.accepted, cut.after
	if cut.after == "blocked" || cut.after == "connect" {
		// Two callers can race to retry a known unsent copy. Only one may
		// claim its receipt. Neither may start a new turn.
		type result struct {
			view SessionView
			err  error
		}
		results := make(chan result, 2)
		for range 2 {
			go func() {
				view, err := send(q, who.Subject, retry)
				results <- result{view, err}
			}()
		}
		for range 2 {
			got := <-results
			if got.err != nil || got.view.Posted != nil || (got.view.Delivery != "pending" && got.view.Delivery != "sent") {
				t.Errorf("concurrent delivery-only retry: status %q, posted %+v, err %v", got.view.Delivery, got.view.Posted, got.err)
			}
		}
		q.relayWork.Wait()
		wantAccepted, wantStatus = 1, "sent"
		if again, err := send(q, who.Subject, retry); err != nil || again.Delivery != "sent" {
			t.Fatalf("confirmed retry: %q %v", again.Delivery, err)
		}
	} else {
		retried, err := send(q, who.Subject, retry)
		if cut.stored == "" {
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("missing receipt retry: %v", err)
			}
		} else if err != nil || retried.Posted != nil || retried.Delivery != cut.after {
			t.Fatalf("delivery-only retry: status %q, posted %+v, err %v", retried.Delivery, retried.Posted, err)
		}
		q.relayWork.Wait()
	}
	if got := q.RelayStatus(who, id, mid); got != wantStatus || fake.calls != wantAccepted || fake.accepted != wantAccepted {
		t.Fatalf("after retries: status %s, %d calls, %d accepted, want %s/%d", got, fake.calls, fake.accepted, wantStatus, wantAccepted)
	}
	msgs, _, err := q.Threads.Messages(who.Tenant, id, "", 10)
	if err != nil || len(msgs) != 1 || msgs[0].ID != mid || msgs[0].By != who.Subject || msgs[0].Via != threads.ViaConsole || msgs[0].Text != in.Text {
		t.Fatalf("message identity or count changed: %+v, %v", msgs, err)
	}
	if wantAccepted != 0 {
		wantTarget := "acme/widgets/42"
		if dest == rootTS {
			wantTarget = "T0TEAM/C0123/" + rootTS
		}
		if fake.target != wantTarget || fake.text != relay.Text {
			t.Fatalf("unexpected personal post: %q %q", fake.target, fake.text)
		}
	}
	rr, err := q.Runs.Conversation(who.Tenant, id)
	if err != nil || len(rr) != 1 || rr[0].ID != rid || rr[0].Message != mid || rr[0].Actor.User != who.Subject || rr[0].Client != "" {
		t.Fatalf("expected original run %s only: %+v, %v", rid, rr, err)
	}
}
