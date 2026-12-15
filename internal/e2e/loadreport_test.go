package e2e

// What TestLoad measures and how it reports it: latencies by route, the
// servers' own metrics (pkg/metrics, docs/reference/metrics.md), the
// thresholds, and the Markdown report.

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// latencies keeps every duration of one kind.
type latencies struct {
	mu  sync.Mutex
	all []time.Duration
}

func (l *latencies) add(d time.Duration) {
	l.mu.Lock()
	l.all = append(l.all, d)
	l.mu.Unlock()
}

// latencySummary is a count and its percentiles.
type latencySummary struct {
	N                  int
	P50, P95, P99, Max time.Duration
}

func (l *latencies) summary() latencySummary {
	l.mu.Lock()
	all := slices.Clone(l.all)
	l.mu.Unlock()
	return summarize(all)
}

func summarize(all []time.Duration) latencySummary {
	slices.Sort(all)
	s := latencySummary{N: len(all)}
	if len(all) == 0 {
		return s
	}
	s.P50, s.P95, s.P99 = percentile(all, 0.50), percentile(all, 0.95), percentile(all, 0.99)
	s.Max = all[len(all)-1]
	return s
}

// percentile is the nearest-rank percentile q of sorted durations.
func percentile(sorted []time.Duration, q float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

// recorder counts the requests of each route: how long each took, which failed, and why.
type recorder struct {
	mu     sync.Mutex
	routes map[string]*routeStats
	order  []route
}

type routeStats struct {
	mu      sync.Mutex
	rt      route
	took    []time.Duration
	errors  int
	refused int
	codes   map[string]int
}

func newRecorder(routes []route) *recorder {
	r := &recorder{routes: map[string]*routeStats{}}
	for _, rt := range routes {
		r.stats(rt)
	}
	return r
}

func (r *recorder) stats(rt route) *routeStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.routes[rt.Name]
	if !ok {
		s = &routeStats{rt: rt, codes: map[string]int{}}
		r.routes[rt.Name] = s
		r.order = append(r.order, rt)
	}
	return s
}

// add records one request: status 0 is no answer, and code is the
// problem's code or why no answer came.
func (r *recorder) add(rt route, took time.Duration, status int, code string) {
	s := r.stats(rt)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.took = append(s.took, took)
	if status != 0 && status < 400 {
		return
	}
	s.errors++
	key := strconv.Itoa(status)
	if status == 0 {
		key = "none"
	}
	if code != "" {
		key += " " + code
	}
	s.codes[key]++
	if refusal(rt, status, code) {
		s.refused++
	}
}

// refusal says whether a failed request was work refused: a write answered
// 429 or 5xx or not at all, or any request refused for a limit or for
// capacity (ErrLimit, ErrCapacity), such as a personal project refused at
// sign-in.
func refusal(rt route, status int, code string) bool {
	if strings.HasSuffix(code, "_limit") || strings.Contains(code, "capacity") {
		return true
	}
	return rt.Class == "write" && (status == 0 || status == http.StatusTooManyRequests || status >= 500)
}

func (r *recorder) count(rt route) int {
	s := r.stats(rt)
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.took)
}

func (r *recorder) failed(rt route) int {
	s := r.stats(rt)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.errors
}

// routeSummary is one route's line in the report.
type routeSummary struct {
	Route, Class            string
	Requests, Errors, Refus int
	latencySummary
}

func (r *recorder) summary(rt route) routeSummary {
	s := r.stats(rt)
	s.mu.Lock()
	took := slices.Clone(s.took)
	out := routeSummary{Route: rt.Name, Class: rt.Class, Requests: len(took), Errors: s.errors, Refus: s.refused}
	s.mu.Unlock()
	out.latencySummary = summarize(took)
	return out
}

// summaries are the routes that saw a request, in the order they were named.
func (r *recorder) summaries() []routeSummary {
	r.mu.Lock()
	order := slices.Clone(r.order)
	r.mu.Unlock()
	var out []routeSummary
	for _, rt := range order {
		if s := r.summary(rt); s.Requests > 0 {
			out = append(out, s)
		}
	}
	return out
}

// codeCount is how often a route failed one way.
type codeCount struct {
	Route, Code string
	N           int
}

func (r *recorder) codes() []codeCount {
	r.mu.Lock()
	order := slices.Clone(r.order)
	r.mu.Unlock()
	var out []codeCount
	for _, rt := range order {
		s := r.stats(rt)
		s.mu.Lock()
		for _, code := range slices.Sorted(maps.Keys(s.codes)) {
			out = append(out, codeCount{Route: rt.Name, Code: code, N: s.codes[code]})
		}
		s.mu.Unlock()
	}
	return out
}

// metric is one sample of the Prometheus text format.
type metric struct {
	Name   string
	Labels map[string]string
	Value  float64
}

// parseMetrics reads the Prometheus text format: comments are skipped, and
// so is a line that does not read.
func parseMetrics(r io.Reader) []metric {
	var out []metric
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := metric{Labels: map[string]string{}}
		var rest string
		if i := strings.IndexByte(line, '{'); i >= 0 {
			j := strings.LastIndexByte(line, '}')
			if j < i {
				continue
			}
			m.Name = line[:i]
			for _, pair := range splitLabels(line[i+1 : j]) {
				k, v, ok := strings.Cut(pair, "=")
				if !ok {
					continue
				}
				if uq, err := strconv.Unquote(strings.TrimSpace(v)); err == nil {
					m.Labels[strings.TrimSpace(k)] = uq
				}
			}
			rest = strings.TrimSpace(line[j+1:])
		} else {
			name, value, ok := strings.Cut(line, " ")
			if !ok {
				continue
			}
			m.Name, rest = name, strings.TrimSpace(value)
		}
		// A timestamp may follow the value.
		value, _, _ := strings.Cut(rest, " ")
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			continue
		}
		m.Value = v
		out = append(out, m)
	}
	return out
}

// splitLabels splits a{k="v",k2="v,2"}'s inside at the commas outside quotes.
func splitLabels(s string) []string {
	var out []string
	quoted, escaped, start := false, false, 0
	for i, c := range s {
		switch {
		case escaped:
			escaped = false
		case c == '\\':
			escaped = true
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// sumOf adds the samples of name whose labels include match.
func sumOf(ms []metric, name string, match map[string]string) float64 {
	total := 0.0
	for _, m := range ms {
		if m.Name != name {
			continue
		}
		ok := true
		for k, v := range match {
			if m.Labels[k] != v {
				ok = false
				break
			}
		}
		if ok {
			total += m.Value
		}
	}
	return total
}

// has says whether any sample of name was reported.
func has(ms []metric, name string) bool {
	return slices.ContainsFunc(ms, func(m metric) bool { return m.Name == name })
}

var scrapeClient = &http.Client{Timeout: 10 * time.Second}

// scrape reads a metrics listener, or nothing when it does not answer.
func scrape(url string) []metric {
	res, err := scrapeClient.Get(url)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	return parseMetrics(res.Body)
}

// sampler reads every replica's gauges each second, for their peaks.
type sampler struct {
	reps  []*loadReplica
	mu    sync.Mutex
	peaks []map[string]float64
	sums  []map[string]float64
	n     []int
}

// The gauges whose peak and mean the report gives.
var sampled = []struct{ name, label, value string }{
	{"humagen_db_pool_connections", "state", "acquired"},
	{"humagen_http_requests_in_flight", "", ""},
	{"humagen_http_event_streams_open", "", ""},
	{"go_goroutines", "", ""},
	{"process_resident_memory_bytes", "", ""},
}

func gaugeKey(name, value string) string { return name + "/" + value }

func newSampler(reps []*loadReplica) *sampler {
	s := &sampler{reps: reps, peaks: make([]map[string]float64, len(reps)), sums: make([]map[string]float64, len(reps)), n: make([]int, len(reps))}
	for i := range reps {
		s.peaks[i], s.sums[i] = map[string]float64{}, map[string]float64{}
	}
	return s
}

func (s *sampler) scrapeAll() [][]metric {
	out := make([][]metric, len(s.reps))
	for i, r := range s.reps {
		out[i] = scrape(r.metrics)
	}
	return out
}

// start samples every interval until the returned stop is called.
func (s *sampler) start(every time.Duration) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
			}
			for i, ms := range s.scrapeAll() {
				if ms == nil {
					continue
				}
				s.mu.Lock()
				s.n[i]++
				for _, g := range sampled {
					var match map[string]string
					if g.label != "" {
						match = map[string]string{g.label: g.value}
					}
					v := sumOf(ms, g.name, match)
					k := gaugeKey(g.name, g.value)
					s.peaks[i][k] = max(s.peaks[i][k], v)
					s.sums[i][k] += v
				}
				s.mu.Unlock()
			}
		}
	}()
	return func() { close(done); <-finished }
}

// replicaSummary is one replica's line in the report, over the measured window.
type replicaSummary struct {
	Name                     string
	Requests, Statements     float64
	StatementErrors          float64
	StatementSeconds         float64
	PoolMax                  float64
	PoolPeak, PoolMean       float64
	PoolWaits, AcquireSecs   float64
	CPUSeconds               float64
	SlowRequests             float64
	InFlightPeak, StreamPeak float64
	GoroutinePeak, RSSPeak   float64
	HasDB, HasCPU, HasRSS    bool
	Window                   time.Duration
}

func (s *sampler) summarize(before, after [][]metric, window time.Duration) []replicaSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]replicaSummary, len(s.reps))
	for i, r := range s.reps {
		a, b := before[i], after[i]
		delta := func(name string, match map[string]string) float64 {
			return sumOf(b, name, match) - sumOf(a, name, match)
		}
		peak := func(name, value string) float64 { return s.peaks[i][gaugeKey(name, value)] }
		rs := replicaSummary{
			Name:             r.name,
			Requests:         delta("humagen_http_requests_total", nil),
			Statements:       delta("humagen_db_statements_total", nil),
			StatementErrors:  delta("humagen_db_statement_errors_total", nil),
			StatementSeconds: delta("humagen_db_statement_duration_seconds_sum", nil),
			PoolMax:          sumOf(b, "humagen_db_pool_connections", map[string]string{"state": "max"}),
			PoolPeak:         peak("humagen_db_pool_connections", "acquired"),
			PoolWaits:        delta("humagen_db_pool_waits_total", nil),
			AcquireSecs:      delta("humagen_db_pool_acquire_seconds_total", nil),
			CPUSeconds:       delta("process_cpu_seconds_total", nil),
			SlowRequests:     delta("humagen_http_slow_requests_total", nil),
			InFlightPeak:     peak("humagen_http_requests_in_flight", ""),
			StreamPeak:       peak("humagen_http_event_streams_open", ""),
			GoroutinePeak:    peak("go_goroutines", ""),
			RSSPeak:          peak("process_resident_memory_bytes", ""),
			HasDB:            has(b, "humagen_db_pool_connections"),
			HasCPU:           has(b, "process_cpu_seconds_total"),
			HasRSS:           has(b, "process_resident_memory_bytes"),
			Window:           window,
		}
		if s.n[i] > 0 {
			rs.PoolMean = s.sums[i][gaugeKey("humagen_db_pool_connections", "acquired")] / float64(s.n[i])
		}
		out[i] = rs
	}
	return out
}

// tableCount is a count by name: statements by table, or rows left.
type tableCount struct {
	Name string
	N    float64
}

// topTables are the tables and store namespaces that took the most
// statements over the window, on every replica together.
func topTables(before, after [][]metric, n int) []tableCount {
	by := map[string]float64{}
	key := func(m metric) string {
		k := m.Labels["op"] + " " + m.Labels["table"]
		if ns := m.Labels["namespace"]; ns != "" {
			k += " (" + ns + ")"
		}
		return k
	}
	for i := range after {
		for _, m := range after[i] {
			if m.Name == "humagen_db_statements_total" {
				by[key(m)] += m.Value
			}
		}
		for _, m := range before[i] {
			if m.Name == "humagen_db_statements_total" {
				by[key(m)] -= m.Value
			}
		}
	}
	var out []tableCount
	for k, v := range by {
		if v > 0 {
			out = append(out, tableCount{Name: k, N: v})
		}
	}
	slices.SortFunc(out, func(a, b tableCount) int {
		if a.N != b.N {
			if a.N > b.N {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out[:min(n, len(out))]
}

// probeSummary is one route's statements per request, measured alone.
type probeSummary struct {
	Route         string
	N, Errors     int
	StatementsPer float64
	P50, Max      time.Duration
}

// turnSummary is what became of the messages people sent.
type turnSummary struct {
	Sent               int
	Latency            latencySummary
	Unseen, Unfinished int
}

// verdict is one threshold's result.
type verdict struct {
	Name, Limit, Measured string
	Pass                  bool
}

// verdicts holds the run to the limits: every person signed in, every list
// and poll route's p95, the refused writes, and the share of requests that
// failed.
func verdicts(l loadLimits, routes []routeSummary, people, signedIn int) []verdict {
	out := []verdict{{
		Name: "People signed in", Limit: fmt.Sprintf("all %d", people),
		Measured: strconv.Itoa(signedIn), Pass: signedIn == people,
	}}
	worst, worstRoute := time.Duration(-1), ""
	over := 0
	requests, errors, refused := 0, 0, 0
	for _, r := range routes {
		requests += r.Requests
		errors += r.Errors
		refused += r.Refus
		if r.Class != "list" && r.Class != "poll" {
			continue
		}
		if r.P95 > worst {
			worst, worstRoute = r.P95, r.Route
		}
		if r.P95 >= l.P95 {
			over++
		}
	}
	if worstRoute != "" {
		out = append(out, verdict{
			Name:     "p95 of every list and poll route",
			Limit:    "under " + ms(l.P95),
			Measured: fmt.Sprintf("%d of the routes over; slowest %s at %s", over, worstRoute, ms(worst)),
			Pass:     over == 0,
		})
	}
	out = append(out, verdict{
		Name: "Refused writes", Limit: fmt.Sprintf("at most %d", l.MaxRefused),
		Measured: strconv.Itoa(refused), Pass: refused <= l.MaxRefused,
	})
	rate := 0.0
	if requests > 0 {
		rate = float64(errors) / float64(requests)
	}
	out = append(out, verdict{
		Name: "Error rate", Limit: "under " + pct(l.MaxErrorRate),
		Measured: fmt.Sprintf("%s (%d of %d requests)", pct(rate), errors, requests),
		Pass:     rate < l.MaxErrorRate || (rate == 0 && l.MaxErrorRate == 0),
	})
	return out
}

// loadResult is everything the report says.
type loadResult struct {
	cfg              loadConfig
	started, ended   time.Time
	state            string
	machine, commit  string
	people, signedIn int
	streamDrops      int
	modelCalls       int
	routes           []routeSummary
	codes            []codeCount
	turns            turnSummary
	replicas         []replicaSummary
	tables           []tableCount
	probes           []probeSummary
	probeNote        string
	data             []tableCount
	verdicts         []verdict
	notes            []string
	logs             []string
}

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 0, 64) + " ms"
}

func pct(f float64) string {
	return strconv.FormatFloat(f*100, 'f', 2, 64) + "%"
}

func num(f float64) string {
	if f == math.Trunc(f) {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	return strconv.FormatFloat(f, 'f', 1, 64)
}

// writeLoadReport writes the result as Markdown.
func writeLoadReport(w io.Writer, r loadResult) {
	pass := true
	failed := 0
	for _, v := range r.verdicts {
		if !v.Pass {
			pass = false
			failed++
		}
	}
	window := r.ended.Sub(r.started)
	fmt.Fprintf(w, "# Load report\n\n")
	result := "PASS"
	if !pass {
		result = fmt.Sprintf("FAIL (%d of %d thresholds)", failed, len(r.verdicts))
	}
	replicas := fmt.Sprintf("%d replicas", r.cfg.Replicas)
	if r.cfg.Replicas == 1 {
		replicas = "1 replica"
	}
	fmt.Fprintf(w, "**Result: %s.** %d people, %s, %v measured, on %s.\n\n", result, r.people, replicas, window.Round(time.Second), r.state)

	fmt.Fprintf(w, "## Run\n\n| Setting | Value |\n|---|---|\n")
	rows := [][2]string{
		{"Started", r.started.UTC().Format(time.RFC3339)},
		{"Commit", r.commit},
		{"Machine", r.machine},
		{"Database", r.state},
		{"People (signed in)", fmt.Sprintf("%d (%d)", r.people, r.signedIn)},
		{"Replicas", strconv.Itoa(r.cfg.Replicas)},
		{"Duration (arrivals over)", fmt.Sprintf("%v (%v)", r.cfg.Duration, r.cfg.Ramp)},
		{"A person's messages, mean gap", fmt.Sprintf("%v", r.cfg.MessageEvery)},
		{"A person's searches, mean gap", fmt.Sprintf("%v", r.cfg.SearchEvery)},
		{"New conversations shared in the workspace", pct(r.cfg.Shared)},
		{"Model answer time (fake model)", fmt.Sprintf("%v", r.cfg.ModelDelay)},
		{"Pool size asked for", map[bool]string{true: strconv.Itoa(r.cfg.PoolMaxConns), false: "the pgx default"}[r.cfg.PoolMaxConns > 0]},
		{"Seed", strconv.FormatUint(r.cfg.Seed, 10)},
	}
	for _, row := range rows {
		fmt.Fprintf(w, "| %s | %s |\n", row[0], row[1])
	}

	fmt.Fprintf(w, "\n## Thresholds\n\n| Threshold | Limit | Measured | Result |\n|---|---|---|---|\n")
	for _, v := range r.verdicts {
		fmt.Fprintf(w, "| %s | %s | %s | %s |\n", v.Name, v.Limit, v.Measured, map[bool]string{true: "pass", false: "**fail**"}[v.Pass])
	}

	fmt.Fprintf(w, "\n## Routes, as the driver saw them\n\nTimes run from sending the request to reading the whole answer. An event stream's time is to its headers.\n\n")
	fmt.Fprintf(w, "| Route | Class | Requests | Errors | Refused | p50 | p95 | p99 | Max |\n|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range r.routes {
		p95 := ms(s.P95)
		if (s.Class == "list" || s.Class == "poll") && s.P95 >= r.cfg.Limits.P95 {
			p95 = "**" + p95 + "**"
		}
		fmt.Fprintf(w, "| `%s` | %s | %d | %d | %d | %s | %s | %s | %s |\n", s.Route, s.Class, s.Requests, s.Errors, s.Refus, ms(s.P50), p95, ms(s.P99), ms(s.Max))
	}
	total, refusedSignIns := 0, 0
	for _, s := range r.routes {
		total += s.Requests
		if s.Route == rMe.Name {
			refusedSignIns = s.Errors
		}
	}
	if minutes := window.Minutes(); r.signedIn > 0 && minutes > 0 {
		fmt.Fprintf(w, "\nEach person signed in sent %.1f requests a minute on average (%d requests in all, less %d failed sign-ins). Compare it between runs: a rise with more people is traffic that other people's work causes.\n",
			float64(total-refusedSignIns)/float64(r.signedIn)/minutes, total, refusedSignIns)
	}
	if len(r.codes) > 0 {
		fmt.Fprintf(w, "\n### Failures by route and code\n\n| Route | Status and code | Requests |\n|---|---|---:|\n")
		for _, c := range r.codes {
			fmt.Fprintf(w, "| `%s` | %s | %d |\n", c.Route, c.Code, c.N)
		}
	}

	fmt.Fprintf(w, "\n## Turns\n\nA turn runs from the message's answer to the run's end on the person's workspace stream.\n\n")
	t := r.turns
	fmt.Fprintf(w, "| Messages accepted | Turns seen to end | p50 | p95 | p99 | Max | Ended unseen | Unfinished after %v | Model answers |\n|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n", turnTimeout)
	fmt.Fprintf(w, "| %d | %d | %s | %s | %s | %s | %d | %d | %d |\n", t.Sent, t.Latency.N, ms(t.Latency.P50), ms(t.Latency.P95), ms(t.Latency.P99), ms(t.Latency.Max), t.Unseen, t.Unfinished, r.modelCalls)
	fmt.Fprintf(w, "\nWorkspace streams that dropped and connected again: %d.\n", r.streamDrops)

	fmt.Fprintf(w, "\n## Servers, from their metrics\n\nEach replica's `/metrics`, read before and after the measured window. Statements per request divides every statement the process sent, its background loops included, by the requests it answered.\n\n")
	fmt.Fprintf(w, "| Replica | Requests | Requests/s | SQL statements | Statements/request | Mean statement | Statement errors | Pool max | Pool in use, peak (mean) | Pool waits | Waiting for a connection | CPU | Slow requests (1 s+) | In flight, peak | Streams, peak | Goroutines, peak | Memory, peak |\n")
	fmt.Fprintf(w, "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range r.replicas {
		secs := s.Window.Seconds()
		per, mean := "n/a", "n/a"
		if s.Requests > 0 && s.HasDB {
			per = strconv.FormatFloat(s.Statements/s.Requests, 'f', 1, 64)
		}
		if s.Statements > 0 {
			mean = strconv.FormatFloat(s.StatementSeconds/s.Statements*1000, 'f', 2, 64) + " ms"
		}
		dbCols := []string{num(s.Statements), per, mean, num(s.StatementErrors), num(s.PoolMax), fmt.Sprintf("%s (%.1f)", num(s.PoolPeak), s.PoolMean), num(s.PoolWaits), fmt.Sprintf("%.1f s", s.AcquireSecs)}
		if !s.HasDB {
			for i := range dbCols {
				dbCols[i] = "n/a"
			}
		}
		cpu, rss := "n/a", "n/a"
		if s.HasCPU && secs > 0 {
			cpu = fmt.Sprintf("%.2f cores", s.CPUSeconds/secs)
		}
		if s.HasRSS {
			rss = fmt.Sprintf("%.0f MiB", s.RSSPeak/(1<<20))
		}
		rate := 0.0
		if secs > 0 {
			rate = s.Requests / secs
		}
		fmt.Fprintf(w, "| %s | %s | %.1f | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			s.Name, num(s.Requests), rate, strings.Join(dbCols[:2], " | "), dbCols[2], dbCols[3], dbCols[4], dbCols[5], dbCols[6], dbCols[7],
			cpu, num(s.SlowRequests), num(s.InFlightPeak), num(s.StreamPeak), num(s.GoroutinePeak), rss)
	}
	if len(r.tables) > 0 {
		fmt.Fprintf(w, "\n### Statements by verb and table, every replica\n\n| Verb, table (store namespace) | Statements |\n|---|---:|\n")
		for _, c := range r.tables {
			fmt.Fprintf(w, "| %s | %s |\n", c.Name, num(c.N))
		}
	}

	if len(r.probes) > 0 {
		fmt.Fprintf(w, "\n## Statements per request, by route\n\nAfter the load, %d requests of each route, one at a time, as one person on one replica, on the data the load left. %s\n\n", probeN, r.probeNote)
		fmt.Fprintf(w, "| Route | Requests | Errors | Statements/request | p50 | Max |\n|---|---:|---:|---:|---:|---:|\n")
		for _, p := range r.probes {
			per := "n/a"
			if !math.IsNaN(p.StatementsPer) {
				per = strconv.FormatFloat(p.StatementsPer, 'f', 1, 64)
			}
			fmt.Fprintf(w, "| `%s` | %d | %d | %s | %s | %s |\n", p.Route, p.N, p.Errors, per, ms(p.P50), ms(p.Max))
		}
	}
	if len(r.data) > 0 {
		fmt.Fprintf(w, "\n## Data at the end\n\n| Records | Rows |\n|---|---:|\n")
		for _, c := range r.data {
			fmt.Fprintf(w, "| %s | %s |\n", c.Name, num(c.N))
		}
	}
	if len(r.notes) > 0 || len(r.logs) > 0 {
		fmt.Fprintf(w, "\n## Notes\n\n")
		for _, n := range r.notes {
			fmt.Fprintf(w, "- %s\n", n)
		}
		for _, l := range r.logs {
			fmt.Fprintf(w, "- Replica log: `%s`\n", l)
		}
	}
}

func completionVerdict(n int64) verdict {
	return verdict{Name: "Completed turns observed on the stream", Limit: "at least 1", Measured: strconv.FormatInt(n, 10), Pass: n > 0}
}
