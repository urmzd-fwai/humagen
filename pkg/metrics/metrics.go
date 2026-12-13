// Package metrics counts what a server does and how long it takes: HTTP
// requests by route, SQL statements by table, the database connection pool,
// and what browsers report of the console (Vitals). A Set holds the counts
// and serves them in the Prometheus text format (docs/reference/metrics.md
// names each one).
//
// A nil *Set counts nothing: every method on it is safe and does no work, so
// a server built without one behaves as it did.
package metrics

import (
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// buckets are the upper bounds, in seconds, of the duration histograms. They
// run from a statement on a local database (1ms) to a request a person has
// stopped waiting for (10s).
var buckets = []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10}

// maxLabelValues bounds how many values a label taken from data may take.
// What comes after is counted under "other", so a mistake in a caller cannot
// grow the series without limit.
const maxLabelValues = 256

// other is the label value for what is not named.
const other = "other"

// Set is one process's metrics.
type Set struct {
	reg *prometheus.Registry

	requests  *prometheus.CounterVec
	duration  *prometheus.HistogramVec
	sent      *prometheus.CounterVec
	inFlight  prometheus.Gauge
	streams   prometheus.Gauge
	slow      *prometheus.CounterVec
	legacy    *prometheus.CounterVec
	stmts     *prometheus.CounterVec
	stmtTime  *prometheus.HistogramVec
	stmtFails *prometheus.CounterVec
	modelFail *prometheus.CounterVec

	namespaces bounded
	providers  bounded
	kinds      bounded
	web        *web
}

// New returns a Set that also reports the Go runtime and the process.
func New() *Set {
	s := &Set{
		reg: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "humagen_http_requests_total",
			Help: "HTTP requests answered, by route pattern and status code.",
		}, []string{"route", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "humagen_http_request_duration_seconds",
			Help:    "Time from a request's arrival to the end of its handler, by route pattern. For an event stream, the time to its response headers.",
			Buckets: buckets,
		}, []string{"route"}),
		sent: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "humagen_http_response_bytes_total",
			Help: "Response body bytes written, before any compression by a proxy, by route pattern.",
		}, []string{"route"}),
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "humagen_http_requests_in_flight",
			Help: "Requests being handled now, open event streams among them.",
		}),
		streams: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "humagen_http_event_streams_open",
			Help: "Event streams (text/event-stream) open now.",
		}),
		slow: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "humagen_http_slow_requests_total",
			Help: "Requests that took one second or longer, event streams excepted, by route pattern. Each is also logged.",
		}, []string{"route"}),
		legacy: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "humagen_http_legacy_requests_total",
			Help: "Requests to a deprecated legacy /api route (RFC 0022), by its route pattern and the /api/v1 route that succeeds it.",
		}, []string{"route", "successor"}),
		stmts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "humagen_db_statements_total",
			Help: "SQL statements sent, by verb and table. For the state table, also by the store's namespace.",
		}, []string{"op", "table", "namespace"}),
		stmtTime: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "humagen_db_statement_duration_seconds",
			Help:    "Time from sending a SQL statement to reading the last of its rows, by verb and table. A batch is one observation with op \"batch\".",
			Buckets: buckets,
		}, []string{"op", "table"}),
		stmtFails: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "humagen_db_statement_errors_total",
			Help: "SQL statements that ended in an error, by verb and table.",
		}, []string{"op", "table"}),
		modelFail: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "humagen_model_call_failures_total",
			Help: "Model calls that failed after their retries, by the provider's declared name and the Humagen SDK's error kind. A turn with a fallback model moves on to it after each.",
		}, []string{"provider", "kind"}),
	}
	s.reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		s.requests, s.duration, s.sent, s.inFlight, s.streams, s.slow, s.legacy,
		s.stmts, s.stmtTime, s.stmtFails, s.modelFail,
	)
	s.web = newWeb(s.reg)
	return s
}

// LegacyRequest counts one request to a deprecated legacy route, by its
// pattern and its successor's. Both come from the server's fixed route
// table, so neither is unbounded.
func (s *Set) LegacyRequest(route, successor string) {
	if s == nil {
		return
	}
	s.legacy.WithLabelValues(route, successor).Inc()
}

// ModelFailure counts one failed model call of provider, the name a spec or
// a workspace gave it, with kind, the Humagen SDK's error kind. Both are bounded: a
// name past the bound is counted as "other", and an empty kind as
// "unknown".
func (s *Set) ModelFailure(provider, kind string) {
	if s == nil {
		return
	}
	if kind == "" {
		kind = "unknown"
	}
	s.modelFail.WithLabelValues(s.providers.label(provider), s.kinds.label(kind)).Inc()
}

// Handler serves the Set in the Prometheus text format. It carries no
// authentication: serve it on a listener only a scraper reaches.
func (s *Set) Handler() http.Handler {
	if s == nil {
		return http.NotFoundHandler()
	}
	return promhttp.HandlerFor(s.reg, promhttp.HandlerOpts{})
}

// Gatherer is the Set's registry, for a test or a program that reads the
// metrics in process.
func (s *Set) Gatherer() prometheus.Gatherer {
	if s == nil {
		return prometheus.NewRegistry()
	}
	return s.reg
}

// bounded admits the first max distinct values it is shown and names every
// later one "other".
type bounded struct {
	seen sync.Map
	n    atomic.Int64
}

// label is v when v is admitted, and "other" when the bound is met.
func (b *bounded) label(v string) string {
	if _, ok := b.seen.Load(v); ok {
		return v
	}
	if b.n.Add(1) > maxLabelValues {
		b.n.Add(-1)
		return other
	}
	if _, loaded := b.seen.LoadOrStore(v, struct{}{}); loaded {
		b.n.Add(-1)
	}
	return v
}
