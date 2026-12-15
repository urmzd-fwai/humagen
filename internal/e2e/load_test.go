package e2e

// TestLoad is the load test: R `humagenctl serve` replicas on one Postgres
// with the fake model, and P people, each driving the traffic of one open
// console at the console's own intervals. It writes a Markdown report and
// fails when a threshold is passed. `make load` runs it (scripts/load.sh);
// docs/guides/develop.md#load-test says how to read it.
//
// It lives here, as a test, to reuse what TestTwoReplicas already holds:
// the replica process, the fake model, a fresh database and the binary
// build. It runs only when HUMAGEN_LOAD_PEOPLE is set.
//
// People sign in the way the running-replica check does, with a
// Tailscale-User-Login header on a loopback listener (-auth=tailscale):
// each person is a distinct principal with a personal project of their own,
// which dev sign-in, one principal for every request, cannot give.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The variables TestLoad reads. make load sets the first three from PEOPLE,
// REPLICAS and DURATION.
const (
	envPeople       = "HUMAGEN_LOAD_PEOPLE"
	envReplicas     = "HUMAGEN_LOAD_REPLICAS"
	envDuration     = "HUMAGEN_LOAD_DURATION"
	envRamp         = "HUMAGEN_LOAD_RAMP"
	envMessageEvery = "HUMAGEN_LOAD_MESSAGE_EVERY"
	envSearchEvery  = "HUMAGEN_LOAD_SEARCH_EVERY"
	envShared       = "HUMAGEN_LOAD_SHARED"
	envModelDelay   = "HUMAGEN_LOAD_MODEL_DELAY"
	envSeed         = "HUMAGEN_LOAD_SEED"
	envReport       = "HUMAGEN_LOAD_REPORT"
	envPoolMax      = "HUMAGEN_LOAD_POOL_MAX_CONNS"
	envP95          = "HUMAGEN_LOAD_P95"
	envMaxRefused   = "HUMAGEN_LOAD_MAX_REFUSED"
	envMaxErrorRate = "HUMAGEN_LOAD_MAX_ERROR_RATE"
)

// The console's own timings (apps/console/src), which each simulated person
// keeps. Change them here when the console changes.
const (
	// App.tsx: a run event that is news reads the lists again this long
	// after the last one.
	reloadDelay = 150 * time.Millisecond
	// SessionCenter.tsx useSessionAttention: the reader's open alerts.
	attentionEvery = 30 * time.Second
	// notificationDelivery.ts NOTIFICATIONS_FALLBACK_MS.
	notificationsEvery = 60 * time.Second
	// QuickSwitcher.tsx: a query is sent this long after the last keystroke.
	searchDebounce = 160 * time.Millisecond
	// EventSource's own wait before it connects again.
	streamRetry = 3 * time.Second
	// api.ts projects(): pages of 100, at most 5.
	projectPages = 5
)

const (
	loadHost  = "load.humagen.test"
	loadAdmin = "load-admin@load.test"
	loadAgent = "loadbot"
	// A request the console would have given up on by now.
	requestTimeout = 30 * time.Second
	// How long a person waits for an answer before sending the next message.
	turnTimeout = 2 * time.Minute
	// The share of messages that start a new session; the rest follow up.
	newSessionShare = 0.3
	// Serial requests per route in the probe after the load.
	probeN = 10
)

// loadPolicy grants every person operator and the admin who sets the
// workspace up admin. The roles are the built-in policy's (pkg/auth/default.authz).
const loadPolicy = `role viewer { allow read on * }
role operator extends viewer {
  allow write on runs, schedules, alerts, evals, artifacts, projects, speech
}
role manager extends operator {
  allow write on agents, knowledge
  allow import on knowledge
}
role admin { allow * on * }
grant operator to anyone
grant admin to subject "tailscale:` + loadAdmin + `"
`

// runStateTypes is the console's workspace stream filter (api.ts runStateTypes).
var runStateTypes = []string{
	"run.accepted.v1", "run.started.v1", "run.parked.v1", "run.child.parked.v1",
	"run.resumed.v1", "run.completed.v1", "run.failed.v1", "run.stopped.v1",
}

// words make messages and searches. Searches use the same words, so they find something.
var words = strings.Fields(`deploy budget review latency invoice roadmap migration
	incident onboarding contract pricing forecast backlog sprint release outage
	customer churn renewal security audit compliance hiring interview design
	prototype benchmark capacity database index query cache queue worker
	report summary meeting agenda decision risk quarter target revenue margin`)

func TestLoad(t *testing.T) {
	cfg, run, err := loadConfigFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if !run {
		t.Skipf("%s is not set; make load runs this", envPeople)
	}
	admin := os.Getenv(URLEnv)
	dbURL := ""
	if admin != "" {
		dbURL = freshDatabase(t, admin)
		if cfg.PoolMaxConns > 0 {
			dbURL = withQuery(t, dbURL, "pool_max_conns", strconv.Itoa(cfg.PoolMaxConns))
		}
	} else if cfg.Replicas > 1 {
		t.Fatalf("%d replicas share one database: set %s (scripts/load.sh starts Postgres)", cfg.Replicas, URLEnv)
	}
	bin := humagenBinary(t)
	model := newFakeModel(t)
	model.loadDelay = cfg.ModelDelay
	dir := t.TempDir()
	policy := filepath.Join(dir, "load.authz")
	if err := os.WriteFile(policy, []byte(loadPolicy), 0o600); err != nil {
		t.Fatal(err)
	}

	reps := make([]*loadReplica, cfg.Replicas)
	for i := range reps {
		name := fmt.Sprintf("r%d", i)
		r := newReplica(t, name, bin, dir, dbURL, model.listen(name))
		metricsPort := freePort(t)
		r.args = []string{
			"-auth", "tailscale", "-development-tailscale-sign-in", "-public-url", "https://" + loadHost,
			"-metrics-addr", fmt.Sprintf("127.0.0.1:%d", metricsPort),
		}
		r.env = []string{"HUMAGEN_AUTHZ_POLICY=" + policy}
		if dbURL == "" {
			r.env = append(r.env, "HUMAGEN_POSTGRES_URL=")
		}
		r.host = loadHost
		r.header.Set("Tailscale-User-Login", loadAdmin)
		r.header.Set("Tailscale-User-Name", "Load Admin")
		r.quiet = true
		r.start()
		reps[i] = &loadReplica{replica: r, metrics: fmt.Sprintf("http://127.0.0.1:%d/metrics", metricsPort)}
	}
	reps[0].do(http.MethodPost, "/api/v1/agents",
		`{"name":"`+loadAgent+`","provider":"anthropic","model":"claude-haiku-5-5","system_prompt":"Answer."}`, http.StatusCreated, nil)

	d := newDriver(cfg, reps)
	res := d.run(t, model)
	res.state = "memory, one process"
	if dbURL != "" {
		res.state = "Postgres " + postgresVersion(dbURL)
		res.data = dataAtEnd(dbURL)
	}

	reportPath := cfg.Report
	if err := os.MkdirAll(filepath.Dir(reportPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, r := range reps {
		logPath := filepath.Join(filepath.Dir(reportPath), "load-"+r.name+".log")
		if err := os.WriteFile(logPath, []byte(r.log.String()), 0o644); err == nil {
			res.logs = append(res.logs, logPath)
		}
	}
	var buf bytes.Buffer
	writeLoadReport(&buf, res)
	if err := os.WriteFile(reportPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("report written to %s\n\n%s", reportPath, buf.String())
	for _, v := range res.verdicts {
		if !v.Pass {
			t.Errorf("threshold passed: %s: %s, limit %s", v.Name, v.Measured, v.Limit)
		}
	}
}

// loadConfig is what a load run is asked to do.
type loadConfig struct {
	People, Replicas          int
	Duration, Ramp            time.Duration
	MessageEvery, SearchEvery time.Duration
	// Shared is the share of new conversations started as a shared thread
	// in the workspace's general channel, which every person may read.
	Shared       float64
	ModelDelay   time.Duration
	Seed         uint64
	Report       string
	PoolMaxConns int
	Limits       loadLimits
}

// loadLimits are the thresholds a run passes or fails.
type loadLimits struct {
	// P95 holds every list and poll route's 95th percentile under it.
	P95 time.Duration
	// MaxRefused is the most writes that may be refused.
	MaxRefused int
	// MaxErrorRate is the largest share of requests that may fail.
	MaxErrorRate float64
}

// loadConfigFrom reads the configuration. run is false when no number of
// people is set, which skips the test.
func loadConfigFrom(getenv func(string) string) (cfg loadConfig, run bool, err error) {
	cfg = loadConfig{
		Replicas: 2, Duration: 2 * time.Minute,
		MessageEvery: time.Minute, SearchEvery: 5 * time.Minute, Shared: 0.2, ModelDelay: time.Second,
		Seed:   1,
		Report: filepath.Join(os.TempDir(), "humagen-load-report.md"),
		Limits: loadLimits{P95: 500 * time.Millisecond, MaxRefused: 0, MaxErrorRate: 0.001},
	}
	people := strings.TrimSpace(getenv(envPeople))
	if people == "" {
		return cfg, false, nil
	}
	var errs []error
	integer := func(name string, dst *int, least int) {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < least {
				errs = append(errs, fmt.Errorf("%s=%q: want a whole number of at least %d", name, v, least))
				return
			}
			*dst = n
		}
	}
	duration := func(name string, dst *time.Duration) {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d < 0 {
				errs = append(errs, fmt.Errorf("%s=%q: want a duration such as 90s or 5m", name, v))
				return
			}
			*dst = d
		}
	}
	if n, err := strconv.Atoi(people); err != nil || n < 1 {
		errs = append(errs, fmt.Errorf("%s=%q: want a whole number of at least 1", envPeople, people))
	} else {
		cfg.People = n
	}
	integer(envReplicas, &cfg.Replicas, 1)
	duration(envDuration, &cfg.Duration)
	cfg.Ramp = min(30*time.Second, cfg.Duration/4)
	duration(envRamp, &cfg.Ramp)
	duration(envMessageEvery, &cfg.MessageEvery)
	duration(envSearchEvery, &cfg.SearchEvery)
	duration(envModelDelay, &cfg.ModelDelay)
	duration(envP95, &cfg.Limits.P95)
	integer(envPoolMax, &cfg.PoolMaxConns, 0)
	integer(envMaxRefused, &cfg.Limits.MaxRefused, 0)
	if v := strings.TrimSpace(getenv(envSeed)); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s=%q: want a whole number", envSeed, v))
		}
		cfg.Seed = n
	}
	if v := strings.TrimSpace(getenv(envShared)); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 {
			errs = append(errs, fmt.Errorf("%s=%q: want a share between 0 and 1, such as 0.2", envShared, v))
		}
		cfg.Shared = f
	}
	if v := strings.TrimSpace(getenv(envMaxErrorRate)); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 {
			errs = append(errs, fmt.Errorf("%s=%q: want a share between 0 and 1, such as 0.001", envMaxErrorRate, v))
		}
		cfg.Limits.MaxErrorRate = f
	}
	if v := strings.TrimSpace(getenv(envReport)); v != "" {
		cfg.Report = v
	}
	if cfg.Duration == 0 {
		errs = append(errs, fmt.Errorf("%s: a run needs a duration", envDuration))
	}
	if cfg.Ramp >= cfg.Duration {
		errs = append(errs, fmt.Errorf("%s=%v is not shorter than %s=%v", envRamp, cfg.Ramp, envDuration, cfg.Duration))
	}
	return cfg, true, errors.Join(errs...)
}

// loadReplica is a replica and where its metrics are read.
type loadReplica struct {
	*replica
	metrics string
}

// route is one kind of request the console makes, named as the report names it.
type route struct {
	Name  string
	Class string // list, poll, read, write, search, stream
}

// The requests the simulated console makes. The class decides which
// threshold holds a route: list and poll routes are held to the p95 limit.
var (
	rMe            = route{"GET /api/v1/me", "read"}
	rAgents        = route{"GET /api/v1/agents", "read"}
	rRuns          = route{"GET /api/v1/runs", "list"}
	rThreads       = route{"GET /api/v1/sessions?view=thread", "list"}
	rRecents       = route{"GET /api/v1/sessions?roots&mine (sidebar)", "list"}
	rHomeWaiting   = route{"GET /api/v1/sessions?roots&mine&status=waiting (Home)", "list"}
	rHomeAny       = route{"GET /api/v1/sessions?roots&mine&limit=1 (Home)", "list"}
	rProjects      = route{"GET /api/v1/projects", "list"}
	rWorkspace     = route{"GET /api/v1/projects/~", "list"}
	rApprovals     = route{"GET /api/v1/inbox?kind=approval&state=open", "list"}
	rAlerts        = route{"GET /api/v1/alerts?mine&state=open", "poll"}
	rAlertCount    = route{"GET /api/v1/alerts/count", "poll"}
	rNotifications = route{"GET /api/v1/me/notifications", "poll"}
	rStart         = route{"POST /api/v1/sessions", "write"}
	rPost          = route{"POST /api/v1/sessions/{id}/messages", "write"}
	rShareStart    = route{"POST /api/v1/sessions?view=thread (shared)", "write"}
	rSharePost     = route{"POST /api/v1/sessions/{id}/messages?view=thread (shared)", "write"}
	rSearch        = route{"GET /api/discovery", "search"}
	rStream        = route{"GET /api/v1/events (to headers)", "stream"}
)

var allRoutes = []route{rMe, rAgents, rRuns, rThreads, rRecents, rHomeWaiting, rHomeAny, rProjects, rWorkspace,
	rApprovals, rAlerts, rAlertCount, rNotifications, rStart, rPost, rShareStart, rSharePost, rSearch, rStream}

// driver runs the people against the replicas.
type driver struct {
	cfg    loadConfig
	reps   []*loadReplica
	client *http.Client
	next   atomic.Uint64
	stats  *recorder
	turns  *latencies
	// What happened to the messages sent, besides how long their turns took.
	turnsCompleted, turnsUnseen, turnsUnfinished atomic.Int64
	signedIn                                     atomic.Int64
	streamDrops                                  atomic.Int64
}

func newDriver(cfg loadConfig, reps []*loadReplica) *driver {
	tr := &http.Transport{MaxIdleConns: 0, MaxIdleConnsPerHost: 1 << 14, IdleConnTimeout: 90 * time.Second}
	return &driver{
		cfg: cfg, reps: reps,
		client: &http.Client{Transport: tr},
		stats:  newRecorder(allRoutes),
		turns:  &latencies{},
	}
}

// pick is the replica the next request goes to, in turn, as a load balancer sends them.
func (d *driver) pick() *loadReplica {
	return d.reps[int(d.next.Add(1)-1)%len(d.reps)]
}

// call makes one request as p on r (the next replica when nil), records it
// under rt in rec, and decodes a successful answer into out. It returns the
// status, 0 when no answer came.
func (d *driver) call(ctx context.Context, rec *recorder, r *loadReplica, p *person, rt route, method, path string, body any, out any) int {
	if r == nil {
		r = d.pick()
	}
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	// A request cut off because the run ended is not the server's doing,
	// so it is not counted.
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, r.url+path, reader)
	if err != nil {
		return 0
	}
	p.sign(req)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	res, err := d.client.Do(req)
	if err != nil {
		if parent.Err() != nil {
			return 0
		}
		rec.add(rt, time.Since(start), 0, "no answer")
		return 0
	}
	raw, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	took := time.Since(start)
	if err != nil {
		if parent.Err() != nil {
			return 0
		}
		rec.add(rt, took, 0, "answer cut off")
		return 0
	}
	code := ""
	if res.StatusCode >= 400 {
		var problem struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(raw, &problem)
		code = problem.Code
	}
	rec.add(rt, took, res.StatusCode, code)
	if out != nil && res.StatusCode < 300 {
		_ = json.Unmarshal(raw, out)
	}
	return res.StatusCode
}

// run drives the people for the configured duration and gathers the result.
func (d *driver) run(t *testing.T, model *fakeModel) loadResult {
	res := loadResult{cfg: d.cfg, machine: machine(), commit: commit()}
	sampler := newSampler(d.reps)
	before := sampler.scrapeAll()
	stopSampling := sampler.start(time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), d.cfg.Duration)
	defer cancel()
	res.started = time.Now()
	people := make([]*person, d.cfg.People)
	var wg sync.WaitGroup
	for i := range people {
		people[i] = newPerson(d, i)
		wg.Go(func() { people[i].live(ctx) })
	}
	t.Logf("%d people, %d replica(s), for %v (arrivals over %v)", d.cfg.People, d.cfg.Replicas, d.cfg.Duration, d.cfg.Ramp)
	<-ctx.Done()
	res.ended = time.Now()
	waited := make(chan struct{})
	go func() { wg.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(30 * time.Second):
		res.notes = append(res.notes, "Some simulated people had not stopped 30 s after the run ended.")
	}
	after := sampler.scrapeAll()
	stopSampling()
	res.replicas = sampler.summarize(before, after, res.ended.Sub(res.started))
	res.tables = topTables(before, after, 8)

	res.routes = d.stats.summaries()
	res.codes = d.stats.codes()
	res.turns = turnSummary{
		Sent:       d.accepted(rStart, rPost, rShareStart, rSharePost),
		Latency:    d.turns.summary(),
		Unseen:     int(d.turnsUnseen.Load()),
		Unfinished: int(d.turnsUnfinished.Load()),
	}
	res.people, res.signedIn = d.cfg.People, int(d.signedIn.Load())
	res.streamDrops = int(d.streamDrops.Load())
	res.modelCalls = int(model.loadCalls.Load())

	// The work the run left settles before the probe reads the background.
	settle(model, 60*time.Second)
	prober := people[0]
	for _, p := range people {
		if p.in.Load() {
			prober = p
			break
		}
	}
	res.probes, res.probeNote = d.probe(prober)
	res.verdicts = verdicts(d.cfg.Limits, res.routes, res.people, res.signedIn)
	if d.cfg.MessageEvery > 0 {
		res.verdicts = append(res.verdicts, completionVerdict(d.turnsCompleted.Load()))
	}
	return res
}

// accepted counts the requests of these routes that were answered without failing.
func (d *driver) accepted(routes ...route) int {
	n := 0
	for _, rt := range routes {
		n += d.stats.count(rt) - d.stats.failed(rt)
	}
	return n
}

// settle waits until the fake model has had no load call for three seconds,
// or for at most max.
func settle(model *fakeModel, max time.Duration) {
	last, quiet := model.loadCalls.Load(), time.Now()
	for deadline := time.Now().Add(max); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		if n := model.loadCalls.Load(); n != last {
			last, quiet = n, time.Now()
		} else if time.Since(quiet) >= 3*time.Second {
			return
		}
	}
}

// probe sends probeN requests to each read route, one at a time, as one
// person on the first replica, and counts the SQL statements each took on
// that replica beyond what it sends while idle. It runs after the load, on
// the data the load left.
func (d *driver) probe(p *person) ([]probeSummary, string) {
	r := d.reps[0]
	ctx := context.Background()
	rec := newRecorder(allRoutes)
	idle := 5 * time.Second
	a := scrape(r.metrics)
	time.Sleep(idle)
	b := scrape(r.metrics)
	counted := has(b, "humagen_db_statements_total")
	background := (sumOf(b, "humagen_db_statements_total", nil) - sumOf(a, "humagen_db_statements_total", nil)) / idle.Seconds()
	note := fmt.Sprintf("Replica %s sent %.1f SQL statements a second while idle; that rate is taken off each route's count.", r.name, background)
	if !counted {
		note = "The stores are in memory, so no statements are counted."
	}
	word := words[0]
	probes := []struct {
		rt   route
		path string
	}{
		{rMe, "/api/v1/me"},
		{rRuns, "/api/v1/runs"},
		{rThreads, "/api/v1/sessions?view=thread"},
		{rRecents, "/api/v1/sessions?roots=true&mine=true&limit=30"},
		{rProjects, "/api/v1/projects?limit=100"},
		{rWorkspace, "/api/v1/projects/~"},
		{rApprovals, "/api/v1/inbox?kind=approval&state=open&limit=99"},
		{rAlerts, "/api/v1/alerts?mine=true&state=open"},
		{rAlertCount, "/api/v1/alerts/count"},
		{rNotifications, "/api/v1/me/notifications"},
		{rSearch, "/api/discovery?" + url.Values{"q": {word}, "limit": {"20"}, "content": {"true"}}.Encode()},
	}
	var out []probeSummary
	for _, pr := range probes {
		before := scrape(r.metrics)
		start := time.Now()
		for range probeN {
			d.call(ctx, rec, r, p, pr.rt, http.MethodGet, pr.path, nil, nil)
		}
		took := time.Since(start)
		after := scrape(r.metrics)
		stmts := sumOf(after, "humagen_db_statements_total", nil) - sumOf(before, "humagen_db_statements_total", nil) - background*took.Seconds()
		s := rec.summary(pr.rt)
		per := math.Max(stmts, 0) / probeN
		if !counted {
			per = math.NaN()
		}
		out = append(out, probeSummary{Route: pr.rt.Name, N: s.Requests, Errors: s.Errors, StatementsPer: per, P50: s.P50, Max: s.Max})
	}
	return out, note
}

// person is one simulated person with one console tab open.
type person struct {
	d        *driver
	i        int
	login    string
	name     string
	personal string
	// in is set once the person has signed in.
	in atomic.Bool

	mu sync.Mutex
	// The console's list state (App.tsx runsRead).
	held    []runRef
	flying  int
	waiting []streamEvent
	pending *time.Timer
	arrived bool
	// onHome is true until the person's first message opens a conversation.
	onHome bool
	// The session messages go to, whether it is a shared thread, and the
	// turn awaited.
	session  string
	shared   bool
	awaited  string
	sentAt   time.Time
	answered chan struct{}

	notifyNow chan struct{}
	// The person's own random streams, one per loop, so each is the same
	// for a seed whatever the others do.
	arrival, messages, searches *rand.Rand
}

func newPerson(d *driver, i int) *person {
	seed := func(k uint64) *rand.Rand { return rand.New(rand.NewPCG(d.cfg.Seed, uint64(i)*8+k)) }
	return &person{
		d: d, i: i,
		login: fmt.Sprintf("person-%05d@load.test", i), name: fmt.Sprintf("Load Person %d", i),
		onHome: true, notifyNow: make(chan struct{}, 1),
		arrival: seed(1), messages: seed(2), searches: seed(3),
	}
}

// sign makes a request this person's, as Tailscale Serve would.
func (p *person) sign(req *http.Request) {
	req.Host = loadHost
	req.Header.Set("Tailscale-User-Login", p.login)
	req.Header.Set("Tailscale-User-Name", p.name)
}

func (p *person) get(ctx context.Context, rt route, path string, out any) int {
	return p.d.call(ctx, p.d.stats, nil, p, rt, http.MethodGet, path, nil, out)
}

// live is the person's whole visit: arrive within the ramp, open the
// console, then keep it open until ctx ends.
func (p *person) live(ctx context.Context) {
	if !sleep(ctx, time.Duration(p.arrival.Float64()*float64(p.d.cfg.Ramp))) {
		return
	}
	// The console reads who is signed in before anything else, and shows
	// nothing else until it can.
	for {
		var me struct {
			Personal string `json:"personal_project"`
		}
		if p.get(ctx, rMe, "/api/v1/me", &me) == http.StatusOK {
			p.personal = me.Personal
			break
		}
		if !sleep(ctx, 10*time.Second) {
			return
		}
	}
	p.d.signedIn.Add(1)
	p.in.Store(true)
	var wg sync.WaitGroup
	// What the console reads as it opens on Home.
	wg.Go(func() { p.get(ctx, rAgents, "/api/v1/agents", nil) })
	p.loadRuns(ctx)
	wg.Go(func() { p.recents(ctx) })
	wg.Go(func() { p.home(ctx) })
	wg.Go(func() { p.get(ctx, rAlertCount, "/api/v1/alerts/count", nil) })
	wg.Go(func() { p.attention(ctx) })
	wg.Go(func() { p.approvals(ctx) })
	wg.Go(func() { p.stream(ctx) })
	wg.Go(func() { p.notifications(ctx) })
	wg.Go(func() { p.everyAttention(ctx) })
	wg.Go(func() { p.talk(ctx) })
	wg.Go(func() { p.search(ctx) })
	wg.Wait()
}

// loadRuns is App.tsx loadRuns: the runs, the conversations and the
// projects, and once the console has arrived, what a tick reads.
func (p *person) loadRuns(ctx context.Context) {
	p.mu.Lock()
	p.flying++
	arrived := p.arrived
	p.arrived = true
	home := p.onHome
	p.mu.Unlock()
	go func() {
		var out struct {
			Runs []runRef `json:"runs"`
		}
		ok := p.get(ctx, rRuns, "/api/v1/runs", &out) == http.StatusOK
		p.mu.Lock()
		defer p.mu.Unlock()
		if ok {
			p.held = out.Runs
		} else {
			p.held = nil
		}
		p.flying--
		if p.flying > 0 {
			return
		}
		news := slices.ContainsFunc(p.waiting, func(e streamEvent) bool { return !reflects(p.held, e) })
		p.waiting = nil
		if news {
			p.soonLocked(ctx)
		}
	}()
	go p.get(ctx, rThreads, "/api/v1/sessions?view=thread", nil)
	go p.projects(ctx)
	if !arrived {
		return
	}
	// The tick: the sidebar's first page, Home's sessions, and the inbox.
	go p.recents(ctx)
	if home {
		go p.home(ctx)
	}
	go p.attention(ctx)
	go p.approvals(ctx)
}

// soonLocked reads the lists again reloadDelay after the last call. p.mu is held.
func (p *person) soonLocked(ctx context.Context) {
	if p.pending != nil {
		p.pending.Stop()
	}
	p.pending = time.AfterFunc(reloadDelay, func() {
		if ctx.Err() == nil {
			p.loadRuns(ctx)
		}
	})
}

func (p *person) soon(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.soonLocked(ctx)
}

// projects is api.ts projects(): pages of 100, then the workspace itself.
func (p *person) projects(ctx context.Context) {
	go p.get(ctx, rWorkspace, "/api/v1/projects/~", nil)
	before := ""
	for range projectPages {
		q := url.Values{"limit": {"100"}}
		if before != "" {
			q.Set("before", before)
		}
		var page struct {
			Next *string `json:"next"`
		}
		if p.get(ctx, rProjects, "/api/v1/projects?"+q.Encode(), &page) != http.StatusOK || page.Next == nil || *page.Next == "" {
			return
		}
		before = *page.Next
	}
}

// recents is the sidebar's first page (recents.ts, session mode).
func (p *person) recents(ctx context.Context) {
	p.get(ctx, rRecents, "/api/v1/sessions?roots=true&mine=true&limit=30", nil)
}

// home is HomeStarted (SessionCenter.tsx): what waits on the person, and whether they have any session.
func (p *person) home(ctx context.Context) {
	go p.get(ctx, rHomeWaiting, "/api/v1/sessions?roots=true&mine=true&status=waiting&limit=30", nil)
	p.get(ctx, rHomeAny, "/api/v1/sessions?roots=true&mine=true&limit=1", nil)
}

// attention is useSessionAttention's read: the person's open alerts.
func (p *person) attention(ctx context.Context) {
	p.get(ctx, rAlerts, "/api/v1/alerts?mine=true&state=open", nil)
}

func (p *person) everyAttention(ctx context.Context) {
	for sleep(ctx, attentionEvery) {
		p.attention(ctx)
	}
}

// approvals is useWaitingApprovals, read on each inbox tick.
func (p *person) approvals(ctx context.Context) {
	p.get(ctx, rApprovals, "/api/v1/inbox?kind=approval&state=open&limit=99", nil)
}

// notifications is notificationDelivery.ts: a read now and then, and one
// whenever the stream says the inbox changed or it connected again.
func (p *person) notifications(ctx context.Context) {
	for {
		p.get(ctx, rNotifications, "/api/v1/me/notifications", nil)
		select {
		case <-ctx.Done():
			return
		case <-p.notifyNow:
		case <-time.After(notificationsEvery):
		}
	}
}

func (p *person) tellNotifications() {
	select {
	case p.notifyNow <- struct{}{}:
	default:
	}
}

// inbox is the stream's inbox event (App.tsx onInbox).
func (p *person) inbox(ctx context.Context) {
	go p.attention(ctx)
	go p.approvals(ctx)
	go p.projects(ctx)
	p.tellNotifications()
}

// stream holds the workspace's run stream open, as App.tsx does, and
// connects again when it drops.
func (p *person) stream(ctx context.Context) {
	q := url.Values{}
	for _, t := range runStateTypes {
		q.Add("type", t)
	}
	path := "/api/v1/events?" + q.Encode()
	resumed := false
	for ctx.Err() == nil {
		r := p.d.pick()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url+path, nil)
		if err != nil {
			return
		}
		p.sign(req)
		req.Header.Set("Accept", "text/event-stream")
		start := time.Now()
		res, err := p.d.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.d.stats.add(rStream, time.Since(start), 0, "no answer")
			sleep(ctx, streamRetry)
			resumed = true
			continue
		}
		p.d.stats.add(rStream, time.Since(start), res.StatusCode, "")
		if res.StatusCode != http.StatusOK {
			_ = res.Body.Close()
			sleep(ctx, streamRetry)
			resumed = true
			continue
		}
		p.opened(ctx, resumed)
		p.read(ctx, res.Body)
		_ = res.Body.Close()
		if ctx.Err() != nil {
			return
		}
		p.d.streamDrops.Add(1)
		sleep(ctx, streamRetry)
		resumed = true
	}
}

// opened is the stream's onOpen in App.tsx.
func (p *person) opened(ctx context.Context, resumed bool) {
	p.mu.Lock()
	first := p.held == nil && p.flying == 0
	p.mu.Unlock()
	if resumed || first {
		p.loadRuns(ctx)
	}
	if resumed {
		go p.get(ctx, rAgents, "/api/v1/agents", nil)
		p.tellNotifications()
	}
}

// read handles the stream's frames until it ends.
func (p *person) read(ctx context.Context, body io.Reader) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	name := ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			switch name {
			case "":
				var e streamEvent
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e) == nil {
					p.event(ctx, e)
				}
			case "inbox":
				p.inbox(ctx)
			case "thread":
				p.soon(ctx)
			}
		case line == "":
			name = ""
		}
	}
}

// event is the stream's onEvent in App.tsx, and the end of a turn the person awaits.
func (p *person) event(ctx context.Context, e streamEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.Run != "" && e.Run == p.awaited && terminal(e.Type) {
		if e.Type == "run.completed.v1" {
			p.d.turnsCompleted.Add(1)
		}
		p.d.turns.add(time.Since(p.sentAt))
		p.awaited = ""
		close(p.answered)
	}
	if p.flying > 0 {
		p.waiting = append(p.waiting, e)
	} else if !reflects(p.held, e) {
		p.soonLocked(ctx)
	}
}

// talk sends messages: the first starts a session in the person's own
// project, as Home does, and later ones follow up in it or start another.
// A person waits for an answer before the next message.
func (p *person) talk(ctx context.Context) {
	if p.d.cfg.MessageEvery == 0 {
		return
	}
	for sleep(ctx, exponential(p.messages, p.d.cfg.MessageEvery)) {
		p.mu.Lock()
		answered, session := p.answered, p.session
		p.mu.Unlock()
		if answered != nil {
			select {
			case <-answered:
			case <-ctx.Done():
				return
			}
		}
		text := markLoad + " " + phrase(p.messages, 6)
		run, id, shared, ok := p.send(ctx, session, text)
		if !ok {
			continue
		}
		done := make(chan struct{})
		p.mu.Lock()
		p.session, p.shared, p.onHome = id, shared, false
		if run != "" {
			p.awaited, p.sentAt, p.answered = run, time.Now(), done
		}
		p.mu.Unlock()
		if run != "" {
			go p.await(ctx, run, done)
		}
	}
}

// send posts one message: a new conversation, in the person's own project
// as Home starts one or now and then as a shared thread in the workspace's
// general channel, or a follow-up in the conversation open. It returns the
// run the message started, the conversation, whether it is shared, and
// whether the message was taken.
func (p *person) send(ctx context.Context, session, text string) (run, id string, shared, ok bool) {
	p.mu.Lock()
	shared = p.shared
	p.mu.Unlock()
	if session == "" || p.messages.Float64() < newSessionShare {
		session, shared = "", p.messages.Float64() < p.d.cfg.Shared
	}
	type started struct {
		ID string `json:"id"`
	}
	var personal struct {
		ID       string `json:"id"`
		Messages []struct {
			Run *started `json:"run"`
		} `json:"messages"`
	}
	var posted struct {
		Thread started   `json:"thread"`
		Runs   []started `json:"runs"`
	}
	var status int
	switch {
	case session == "" && !shared:
		status = p.d.call(ctx, p.d.stats, nil, p, rStart, http.MethodPost, "/api/v1/sessions",
			map[string]string{"text": text, "project": or(p.personal, "~"), "agent": loadAgent}, &personal)
	case session == "":
		status = p.d.call(ctx, p.d.stats, nil, p, rShareStart, http.MethodPost, "/api/v1/sessions?view=thread",
			map[string]any{"project": "~", "channel": "general", "text": text, "visibility": "shared", "agents": []string{loadAgent}, "mode": "all"}, &posted)
	case !shared:
		status = p.d.call(ctx, p.d.stats, nil, p, rPost, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(session)+"/messages",
			map[string]string{"text": text}, &personal)
	default:
		status = p.d.call(ctx, p.d.stats, nil, p, rSharePost, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(session)+"/messages?view=thread",
			map[string]string{"text": text}, &posted)
	}
	if status != http.StatusCreated {
		return "", "", false, false
	}
	if shared {
		if len(posted.Runs) > 0 {
			run = posted.Runs[len(posted.Runs)-1].ID
		}
		return run, or(posted.Thread.ID, session), true, true
	}
	for _, m := range slices.Backward(personal.Messages) {
		if m.Run != nil {
			run = m.Run.ID
			break
		}
	}
	return run, or(personal.ID, session), false, true
}

// await gives up on a turn whose end the stream has not shown in
// turnTimeout, and asks the run whether it ended.
func (p *person) await(ctx context.Context, run string, done chan struct{}) {
	select {
	case <-done:
		return
	case <-ctx.Done():
		return
	case <-time.After(turnTimeout):
	}
	var v struct {
		Status string `json:"status"`
	}
	p.d.call(ctx, newRecorder(nil), nil, p, route{"GET /api/v1/runs/{id}", "read"}, http.MethodGet, "/api/v1/runs/"+url.PathEscape(run), nil, &v)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.awaited != run {
		return
	}
	if v.Status == "completed" || v.Status == "failed" || v.Status == "stopped" {
		p.d.turnsUnseen.Add(1)
	} else {
		p.d.turnsUnfinished.Add(1)
	}
	p.awaited = ""
	close(done)
}

// search opens search now and then: the empty query as it opens, then one word typed.
func (p *person) search(ctx context.Context) {
	if p.d.cfg.SearchEvery == 0 {
		return
	}
	for sleep(ctx, exponential(p.searches, p.d.cfg.SearchEvery)) {
		q := url.Values{"q": {""}, "limit": {"20"}, "content": {"true"}}
		if !sleep(ctx, searchDebounce) {
			return
		}
		p.get(ctx, rSearch, "/api/discovery?"+q.Encode(), nil)
		q.Set("q", words[p.searches.IntN(len(words))])
		if !sleep(ctx, time.Second+searchDebounce) {
			return
		}
		p.get(ctx, rSearch, "/api/discovery?"+q.Encode(), nil)
	}
}

// runRef is what the console keeps of a listed run to judge an event.
type runRef struct {
	ID        string `json:"id"`
	UpdatedAt string `json:"updated_at"`
}

// streamEvent is what the console reads of a run event.
type streamEvent struct {
	Run  string `json:"run"`
	Time string `json:"time"`
	Type string `json:"type"`
}

// reflects is apps/console/src/runsRead.ts reflects: whether the runs held
// already show what an event reports, so reading them again would fetch the
// same answer.
func reflects(held []runRef, e streamEvent) bool {
	if held == nil || e.Run == "" {
		return false
	}
	for _, r := range held {
		if r.ID != e.Run {
			continue
		}
		seen, err := time.Parse(time.RFC3339Nano, r.UpdatedAt)
		if err != nil {
			return false
		}
		at, err := time.Parse(time.RFC3339Nano, e.Time)
		if err != nil {
			return false
		}
		return !at.After(seen)
	}
	return false
}

// exponential is a wait with the given mean, so arrivals are a Poisson process.
func exponential(r *rand.Rand, mean time.Duration) time.Duration {
	return time.Duration(r.ExpFloat64() * float64(mean))
}

func phrase(r *rand.Rand, n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = words[r.IntN(len(words))]
	}
	return strings.Join(out, " ")
}

// sleep waits d, or less when ctx ends first, and says whether ctx is still live.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func withQuery(t *testing.T, raw, key, value string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

func machine() string {
	return fmt.Sprintf("%s/%s, %d CPUs seen by Go; the driver, the replicas and the database share it", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
}

func commit() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func postgresVersion(dbURL string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		return "(version unknown)"
	}
	defer func() { _ = conn.Close(ctx) }()
	var v string
	if conn.QueryRow(ctx, "SHOW server_version").Scan(&v) != nil {
		return "(version unknown)"
	}
	return v
}

// dataAtEnd counts what the run left in the database: records by store
// namespace, and runs in the ledger.
func dataAtEnd(dbURL string) []tableCount {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		return nil
	}
	defer func() { _ = conn.Close(ctx) }()
	var out []tableCount
	rows, err := conn.Query(ctx, `SELECT namespace, count(*) FROM humagen_state GROUP BY namespace ORDER BY count(*) DESC LIMIT 12`)
	if err == nil {
		for rows.Next() {
			var c tableCount
			if rows.Scan(&c.Name, &c.N) == nil {
				c.Name = "humagen_state: " + c.Name
				out = append(out, c)
			}
		}
		rows.Close()
	}
	for _, table := range []string{"orchestration_runs", "orchestration_run_records", "orchestration_run_queue"} {
		var n float64
		if conn.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n) == nil {
			out = append(out, tableCount{Name: table, N: n})
		}
	}
	return out
}
