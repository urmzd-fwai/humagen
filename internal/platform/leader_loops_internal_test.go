package platform

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/durable/ledger"
	dqueue "github.com/urmzd/humagen-sdk/durable/queue"
	drun "github.com/urmzd/humagen-sdk/durable/run"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
)

// statements is a state store that counts what it is asked, by kind and
// namespace, as Postgres would see the statements.
type statements struct {
	state.Store
	mu sync.Mutex
	by map[string]int
}

func (s *statements) note(kind, namespace string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.by == nil {
		s.by = map[string]int{}
	}
	s.by[kind+" "+namespace]++
}

func (s *statements) Get(ctx context.Context, namespace, tenant, key string) ([]byte, error) {
	s.note("lookup", namespace)
	return s.Store.Get(ctx, namespace, tenant, key)
}

func (s *statements) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	s.note("lookup", namespace)
	return s.Store.Lookup(ctx, namespace, tenant, key)
}

func (s *statements) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	s.note("many", namespace)
	return s.Store.(state.Many).LookupMany(ctx, namespace, tenant, keys)
}

func (s *statements) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	s.note("list", namespace)
	return s.Store.List(ctx, namespace, tenant, q)
}

func (s *statements) Write(ctx context.Context, namespace string, ops ...state.Op) error {
	s.note("write", namespace)
	return s.Store.Write(ctx, namespace, ops...)
}

// during is what the store was asked while fn ran, by kind and namespace.
func (s *statements) during(fn func()) map[string]int {
	s.mu.Lock()
	s.by = nil
	s.mu.Unlock()
	fn()
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.by)
}

// countedLedger is a memory ledger that counts its reads: point reads of a
// run, full loads, and, when batched is set, reads of many runs' status at
// once (runStatuses).
type countedLedger struct {
	*ledger.Memory
	mu                    sync.Mutex
	gets, loads, statuses int
}

func (l *countedLedger) GetRun(ctx context.Context, id string) (drun.Run, error) {
	l.mu.Lock()
	l.gets++
	l.mu.Unlock()
	return l.Memory.GetRun(ctx, id)
}

func (l *countedLedger) Load(ctx context.Context, id string) (drun.Run, []drun.Record, error) {
	l.mu.Lock()
	l.loads++
	l.mu.Unlock()
	return l.Memory.Load(ctx, id)
}

func (l *countedLedger) reads() (gets, loads, statuses int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gets, l.loads, l.statuses
}

// batchedLedger is a countedLedger that also reads many runs' status at
// once, as runschema.Ledger does on Postgres.
type batchedLedger struct{ *countedLedger }

func (l batchedLedger) RunStatuses(ctx context.Context, ids []string) (map[string]drun.RunStatus, error) {
	l.mu.Lock()
	l.statuses++
	l.mu.Unlock()
	out := map[string]drun.RunStatus{}
	for _, id := range ids {
		if r, err := l.Memory.GetRun(ctx, id); err == nil {
			out[id] = r.Status
		}
	}
	return out, nil
}

// openWork is a platform holding n runs that have not ended, each accepted
// in its ledger and still pending there, and one more the ledger failed
// without its final event ever being published: the one due to be settled.
func openWork(t *testing.T, n int) (*Platform, *statements, *countedLedger, string) {
	t.Helper()
	st := &statements{Store: state.NewMemory()}
	l := &countedLedger{Memory: ledger.NewMemory()}
	p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: st, Ledger: batchedLedger{l}, Queue: dqueue.NewMemory()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := t.Context()
	at := time.Now().UTC()
	accept := func(id string) {
		if err := p.Runs.Record(id, wire.NewEvent(wire.Raise{ID: "evt-" + id, Tenant: "acme", Agent: "lead", Origin: runs.OriginAPI, Text: "go", At: at}), 1); err != nil {
			t.Fatal(err)
		}
		if err := l.Accept(ctx, drun.Run{ID: id, Name: "turn", Input: []byte(`{}`), Status: drun.StatusPending, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		accept(fmt.Sprintf("open-%04d", i))
	}
	accept("gave-up")
	if err := l.Complete(ctx, "gave-up", 3, drun.Result{Status: drun.StatusFailed, Error: "retries used up"}); err != nil {
		t.Fatal(err)
	}
	return p, st, l, "gave-up"
}

// The reconciler asks the ledger about every open run in one read for each
// batch, and reads in full only the run the ledger says is over: the
// statements a pass costs do not grow with the runs that wait, and the run
// due to be settled is settled as before.
func TestTheReconcilerReadsTheLedgerOnceForEachBatchOfOpenRuns(t *testing.T) {
	quiet := map[int]map[string]int{}
	settled := map[int]int{}
	for _, n := range []int{5, 300} {
		p, st, l, due := openWork(t, n)
		p.reconcile(t.Context())

		gets, loads, statuses := l.reads()
		if statuses != 1 {
			t.Fatalf("%d open runs: the ledger was asked %d times which are over, want one batch", n, statuses)
		}
		// The run that is over is read alone, and loaded for what it used.
		if gets != 1 || loads == 0 {
			t.Fatalf("%d open runs: %d point reads and %d loads, want one point read and its loads, for the run that is over", n, gets, loads)
		}
		settled[n] = loads
		r, err := p.Runs.Get("acme", due)
		if err != nil || r.Status != runs.Failed || r.Error != "retries used up" {
			t.Fatalf("the run the ledger failed is %q (%q), %v", r.Status, r.Error, err)
		}
		open, err := p.Runs.OpenRuns()
		if err != nil || len(open) != n {
			t.Fatalf("%d runs are open after the pass (%v), want %d", len(open), err, n)
		}

		// A pass with nothing due reads the ledger once more, and nothing
		// of any run alone.
		quiet[n] = st.during(func() { p.reconcile(t.Context()) })
		if g, ld, s := l.reads(); g != gets || ld != loads || s != statuses+1 {
			t.Fatalf("%d open runs: a quiet pass read %d runs alone and loaded %d, asked %d batches", n, g-gets, ld-loads, s-statuses)
		}
	}
	if settled[5] != settled[300] {
		t.Fatalf("settling one run loaded %d runs beside 5 open ones and %d beside 300", settled[5], settled[300])
	}
	if !maps.Equal(quiet[5], quiet[300]) {
		t.Fatalf("a quiet pass costs more with more open runs:\n5:   %v\n300: %v", quiet[5], quiet[300])
	}
}

// A ledger without the batched read is asked about each run alone, as
// before.
func TestTheReconcilerAsksALedgerWithoutBatchesAboutEachRun(t *testing.T) {
	p, _, l, due := openWork(t, 4)
	p.ledger = l
	p.reconcile(t.Context())
	gets, _, statuses := l.reads()
	if statuses != 0 || gets != 5 {
		t.Fatalf("%d batches and %d point reads, want 5 point reads", statuses, gets)
	}
	if r, _ := p.Runs.Get("acme", due); r.Status != runs.Failed {
		t.Fatalf("the run the ledger failed is %q", r.Status)
	}
}

// The background sweep reads a workspace's runs in flight together: the
// statements on the runs index do not grow with the tasks running, and a
// task whose run the index does not hold is still given up.
func TestTheBackgroundSweepReadsRunningWorkTogether(t *testing.T) {
	reads := map[int]int{}
	for _, n := range []int{3, 60} {
		st := &statements{Store: state.NewMemory()}
		p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: st}})
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		start := func(i int) background.Item {
			it, err := p.Background.Create("acme", background.Spec{Kind: background.Watch, Owner: fmt.Sprintf("person-%d", i/10), Agent: "lead", Session: "s", Text: "the deploy is green", Every: time.Hour, For: 24 * time.Hour}, at)
			if err != nil {
				t.Fatal(err)
			}
			run := fmt.Sprintf("watch-%04d", i)
			if it, err = p.Background.Begin("acme", it.ID, run, at); err != nil {
				t.Fatal(err)
			}
			return it
		}
		for i := range n {
			start(i)
			if err := p.Runs.Record(fmt.Sprintf("watch-%04d", i), wire.NewEvent(wire.Raise{ID: fmt.Sprintf("evt-%d", i), Tenant: "acme", Agent: "lead", Origin: runs.OriginAPI, Text: "check", At: at}), 1); err != nil {
				t.Fatal(err)
			}
		}
		lost := start(n)

		by := st.during(func() { p.checkBackground(t.Context()) })
		reads[n] = by["lookup runs.v2"] + by["many runs.v2"] + by["list runs.v2"]
		if it, err := p.Background.Get("acme", lost.ID); err != nil || it.Running != "" || it.Failures != 1 {
			t.Fatalf("the task whose run is gone: %+v, %v", it, err)
		}
		_ = p.Close()
	}
	if reads[3] != reads[60] || reads[3] > 3 {
		t.Fatalf("the runs index was read %d times for 3 running tasks and %d for 60", reads[3], reads[60])
	}
}

// A reminder pass reads a run's open questions only for a message whose
// reminder may be due: none while every question is younger than its delay,
// and none for a message reminded once already.
func TestReminderPassesReadTheLedgerOnlyForDueQuestions(t *testing.T) {
	l := &countedLedger{Memory: ledger.NewMemory()}
	base := time.Now().UTC()
	at := base
	p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{Ledger: l, Queue: dqueue.NewMemory()}, Now: func() time.Time { return at }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	const n = 40
	for i := range n {
		q := fmt.Sprintf("q%d", i)
		if _, _, err := p.Inbox.Raise("acme", "question:"+q, inbox.Message{Kind: inbox.KindApproval, Subject: "Approve", Audience: []string{"ada"}, Parts: []inbox.Part{{Type: inbox.PartApproval, Question: &inbox.QuestionPart{ID: q, Run: "run-" + q, Agent: "lead", AskedAt: base}}}}, base); err != nil {
			t.Fatal(err)
		}
	}
	reads := func() int {
		g, ld, _ := l.reads()
		return g + ld
	}
	before := reads()
	at = base.Add(time.Hour)
	p.reconcileOperationReminders(t.Context())
	if got := reads() - before; got != 0 {
		t.Fatalf("a pass with no reminder due read the ledger %d times", got)
	}
	// Past the default four hours every message may be due, and each run is
	// read to see whether it still waits.
	at = base.Add(5 * time.Hour)
	p.reconcileOperationReminders(t.Context())
	if got := reads() - before; got == 0 {
		t.Fatal("a pass with reminders due read nothing")
	}
}

// The leader's operations passes read what is due from the operations
// indexes: once the first pass has checked them, a pass costs the same
// statements on the operations store however many assignments a workspace
// holds, and an assignment whose deadline passed is still escalated.
func TestOperationsPassesReadDueWorkFromTheIndexes(t *testing.T) {
	quiet := map[int]map[string]int{}
	for _, n := range []int{10, 1200} {
		st := &statements{Store: state.NewMemory()}
		base := time.Now().UTC()
		at := base
		p, err := New(Config{Workspace: t.TempDir(), Backends: Backends{State: st}, Now: func() time.Time { return at }})
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			a := operations.Assignment{ID: fmt.Sprintf("later-%04d", i), Agent: "worker", Owner: "owner", Goal: "Review", DoneWhen: "Report", State: operations.Requested, DueAt: base.Add(time.Duration(i+1) * time.Hour)}
			if _, err := p.Operations.SetAssignment("acme", a, 0, "owner", base); err != nil {
				t.Fatal(err)
			}
		}
		late := operations.Assignment{ID: "late", Agent: "worker", Owner: "owner", Goal: "Review", DoneWhen: "Report", State: operations.Requested, DueAt: base.Add(time.Minute)}
		if _, err := p.Operations.SetAssignment("acme", late, 0, "owner", base); err != nil {
			t.Fatal(err)
		}
		at = base.Add(2 * time.Minute)
		pass := func() {
			p.settleOperations(t.Context())
			p.syncAssignmentSchedules()
		}
		pass()
		if a, _, _ := p.Operations.Assignment("acme", "late"); a.State != operations.NeedsPerson || !a.DeadlineMissed {
			t.Fatalf("%d assignments: the late one is %q (missed %v)", n, a.State, a.DeadlineMissed)
		}
		by := st.during(pass)
		quiet[n] = map[string]int{}
		for k, v := range by {
			if strings.HasSuffix(k, " operations") {
				quiet[n][k] = v
			}
		}
		_ = p.Close()
	}
	if !maps.Equal(quiet[10], quiet[1200]) {
		t.Fatalf("an operations pass costs more with more assignments:\n10:  %v\n1200: %v", quiet[10], quiet[1200])
	}
}

// A pass of workspace maintenance maintains workspaces at once, never more
// than maintenance.workers of them, and still visits every one.
func TestMaintenanceRunsWorkspacesAtOnceUpToItsWorkers(t *testing.T) {
	for _, workers := range []int{1, 3} {
		p, err := New(Config{Workspace: t.TempDir(), MaintenanceWorkers: workers})
		if err != nil {
			t.Fatal(err)
		}
		const n = 7
		at := time.Now().UTC()
		for i := range n {
			if err := p.Projects.EnsureRoot(fmt.Sprintf("ws-%d", i), "test", at); err != nil {
				t.Fatal(err)
			}
		}
		var (
			mu       sync.Mutex
			in, most int
			visited  = map[string]bool{}
			release  = make(chan struct{})
		)
		p.maintenance.passing = func(tenant string) func() {
			mu.Lock()
			in++
			most = max(most, in)
			visited[tenant] = true
			mu.Unlock()
			<-release
			return func() {
				mu.Lock()
				in--
				mu.Unlock()
			}
		}
		done := make(chan error, 1)
		go func() { done <- p.MaintainWorkspace(t.Context()) }()
		// The first workspaces wait until as many as the workers are in.
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			now := in
			mu.Unlock()
			if now == workers {
				break
			}
			if time.Now().After(deadline) {
				close(release)
				t.Fatalf("%d workers: %d workspaces were maintained at once, want %d", workers, now, workers)
			}
			time.Sleep(time.Millisecond)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		if most != workers {
			t.Fatalf("%d workers: at most %d workspaces at once", workers, most)
		}
		for i := range n {
			if !visited[fmt.Sprintf("ws-%d", i)] {
				t.Fatalf("%d workers: ws-%d was not maintained", workers, i)
			}
		}
		mu.Unlock()
		_ = p.Close()
	}
}
