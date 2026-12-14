package knowledge

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	dense "github.com/urmzd/humagen/pkg/dense"
	"github.com/urmzd/humagen/pkg/state"

	"github.com/urmzd/humagen/internal/egressscope"
)

// Embedder turns text into vectors. It is orchestration's, so every embedder orchestration
// has (hashing, OpenAI-compatible HTTP, Vertex AI) works here.
type Embedder = dense.Embedder

// Timeouts for calls to the embedder. A query is embedded on the request path,
// so it gives up quickly and the search is lexical; a batch of passages is
// embedded in the background and may take longer.
const (
	queryTimeout = 3 * time.Second
	batchTimeout = 2 * time.Minute
	// retryEvery is how often the indexer looks again after a failure, or for
	// work a missed nudge left behind.
	retryEvery = 5 * time.Minute
	// rrfK is reciprocal rank fusion's constant, as orchestration's hybrid store uses:
	// it keeps the top of one list from drowning the other.
	rrfK = 60
	// denseCandidates bounds how many vector matches join the fusion.
	denseCandidates = 50
)

// denseIndex is the store's embedder and the indexer that fills passages'
// vectors. A nil *denseIndex is lexical only: every method is safe on nil.
type denseIndex struct {
	embedder Embedder
	model    string
	wake     chan struct{}
	log      *slog.Logger
	// shared is the store's ShareSweeps: the indexer sweeps only the
	// tenants nudged, which dirty holds, or every tenant once more than
	// maxNudged were.
	shared bool
	mu     sync.Mutex
	dirty  map[string]struct{}
	all    bool
}

// maxNudged bounds the tenants an indexer keeps between sweeps.
const maxNudged = 1024

// UseEmbedder turns on hybrid search. Passages without a vector from e, or
// with one from another model, are embedded in the background until ctx is
// done; search fuses vector and lexical rankings over passages that have one.
// It is called once, at start. A nil e leaves the store lexical.
//
// The indexer sweeps every tenant at start, every retryEvery and after each
// write, unless ShareSweeps was called first: then it sweeps only the
// tenants this process wrote, and Sweeps does the rest.
func (s *Store) UseEmbedder(ctx context.Context, e Embedder, log *slog.Logger) {
	if e == nil {
		return
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	d := &denseIndex{embedder: e, model: e.Model(), wake: make(chan struct{}, 1), log: log, dirty: map[string]struct{}{}}
	s.mu.Lock()
	d.shared = s.shared
	s.dense = d
	s.mu.Unlock()
	go s.index(ctx, d)
	if !d.shared {
		d.nudge("")
	}
}

// ShareSweeps is for a store that more than one process shares: each
// process's indexer embeds only what that process wrote, and the sweep of
// every tenant, which finds what a missed nudge or a failed batch left and
// what a new model must embed again, runs where Sweeps runs, once per
// deployment. Call it before UseEmbedder.
func (s *Store) ShareSweeps() {
	s.mu.Lock()
	s.shared = true
	s.mu.Unlock()
}

// Sweeps sweeps every tenant now and every retryEvery until ctx is done. It
// does nothing without an embedder. A sweep that fails is logged and left
// for the next.
func (s *Store) Sweeps(ctx context.Context) {
	d := s.embedder()
	if d == nil {
		return
	}
	tick := time.NewTicker(retryEvery)
	defer tick.Stop()
	for {
		if err := s.sweep(ctx, d); err != nil && ctx.Err() == nil {
			d.log.Warn("knowledge: passages not embedded; will retry", "model", d.model)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Store) embedder() *denseIndex {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dense
}

// nudge asks this process's indexer, if any, to look for new passages of a
// tenant.
func (s *Store) nudge(tenant string) { s.embedder().nudge(tenant) }

// nudge asks the indexer to look for a tenant's passages without vectors,
// or every tenant's for "". It never blocks: one pending nudge covers any
// number of writes.
func (d *denseIndex) nudge(tenant string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.dirty == nil {
		d.dirty = map[string]struct{}{}
	}
	if _, kept := d.dirty[tenant]; tenant == "" || !kept && len(d.dirty) >= maxNudged {
		d.all = true
	} else {
		d.dirty[tenant] = struct{}{}
	}
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// nudged is what the indexer was nudged for since it last looked: every
// tenant, or these.
func (d *denseIndex) nudged() (all bool, tenants []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	all, d.all = d.all, false
	for t := range d.dirty {
		tenants = append(tenants, t)
	}
	clear(d.dirty)
	return all, tenants
}

// query embeds a search query. It returns nil when there is no embedder or
// the call fails, and search is then lexical.
func (d *denseIndex) query(parent context.Context, text string) ([]float32, string) {
	if d == nil {
		return nil, ""
	}
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	v, err := d.embedder.Embed(ctx, []string{text})
	if err != nil || len(v) != 1 || len(v[0]) != d.embedder.Dimensions() {
		d.log.Warn("knowledge: query not embedded; searching lexically", "model", d.model)
		return nil, ""
	}
	return v[0], d.model
}

func (s *Store) index(ctx context.Context, d *denseIndex) {
	var retry <-chan time.Time
	if !d.shared {
		tick := time.NewTicker(retryEvery)
		defer tick.Stop()
		retry = tick.C
	}
	for {
		all := true
		var tenants []string
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
			all, tenants = d.nudged()
		case <-retry:
		}
		var err error
		if all || !d.shared {
			err = s.sweep(ctx, d)
		} else {
			for _, tenant := range tenants {
				err = errors.Join(err, s.sweepTenant(ctx, d, tenant))
			}
		}
		if err != nil && ctx.Err() == nil {
			// Left for the next sweep; search stays lexical for these passages.
			d.log.Warn("knowledge: passages not embedded; will retry", "model", d.model)
		}
	}
}

// errStop ends a sweep early without an error to report.
var errStop = errors.New("knowledge: sweep stopped")

// sweep embeds every document with a passage that lacks a vector from d's
// model, tenant by tenant through the directory and source by source. The
// texts are embedded with nothing held, and kept only if the document still
// has the same text when they come back. Two processes sweeping at once may
// both embed a document; the vectors either keeps are the same.
func (s *Store) sweep(ctx context.Context, d *denseIndex) error {
	err := s.dir.Each(func(tenant string) error {
		if ctx.Err() != nil {
			return errStop
		}
		return s.sweepTenant(ctx, d, tenant)
	})
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}

// sweepTenant embeds one tenant's documents with a passage that lacks a
// vector from d's model, source by source, as sweep does.
func (s *Store) sweepTenant(ctx context.Context, d *denseIndex, tenant string) error {
	err := func() error {
		srcs, _, err := s.sources(tenant)
		if err != nil {
			return err
		}
		for _, meta := range srcs {
			src, err := s.current(tenant, meta.Name)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			// This background worker has no reader's upstream authorization.
			if src.RequiresUpstreamRead() {
				continue
			}
			for _, doc := range src.docs {
				var texts []string
				pending := false
				for _, p := range src.passages {
					if p.doc == doc {
						texts = append(texts, p.text)
						pending = pending || p.vec == nil || p.model != d.model
					}
				}
				if !pending || len(texts) == 0 {
					continue
				}
				if ctx.Err() != nil {
					return errStop
				}
				latest, _, err := s.meta(tenant, meta.Name)
				if errors.Is(err, ErrNotFound) || err == nil && latest.RequiresUpstreamRead() {
					break
				}
				if err != nil {
					return err
				}
				project, owner := "", src.CreatedBy
				if src.Lifecycle != nil {
					project, owner = src.Lifecycle.Project, src.Lifecycle.Owner
				}
				owners := []string{owner, doc.AddedBy}
				if doc.UpdatedAt != nil {
					owners = append(owners, doc.UpdatedBy)
				}
				bctx, cancel := context.WithTimeout(ctx, batchTimeout)
				bctx, ok := egressscope.IndexBatch(bctx, tenant, project, func() bool {
					latest, _, err := s.meta(tenant, meta.Name)
					return err == nil && sameIndexSource(src.Source, latest)
				}, owners...)
				if !ok {
					cancel()
					continue
				}
				vectors, err := d.embedder.Embed(bctx, texts)
				current := egressscope.For(bctx).Tenant != ""
				cancel()
				if !current {
					continue
				}
				if errors.Is(err, dense.ErrWithheld) {
					continue
				}
				if err == nil && len(vectors) != len(texts) {
					err = dense.ErrEmbedding
				}
				if err != nil {
					return fmt.Errorf("source %s: %w", meta.Name, err)
				}
				if err := s.keepVectors(tenant, src.Source, src.seqs[doc.ID], texts, d.model, vectors); err != nil {
					return err
				}
			}
		}
		return nil
	}()
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}

func sameIndexSource(a, b Source) bool {
	if a.ID != b.ID || a.ContentVersion != b.ContentVersion || a.CreatedBy != b.CreatedBy || b.RequiresUpstreamRead() {
		return false
	}
	if a.Lifecycle == nil || b.Lifecycle == nil {
		return a.Lifecycle == b.Lifecycle
	}
	return a.Lifecycle.Equal(b.Lifecycle.SourceConfig)
}

// keepVectors writes a document's vectors at the version of its source,
// unless its text changed or it left while they were computed.
func (s *Store) keepVectors(tenant string, original Source, seq int64, texts []string, model string, vectors [][]float32) error {
	name := original.Name
	rec := &vectorRecord{Model: model, Data: make([]string, len(vectors))}
	for i, v := range vectors {
		rec.Data[i] = encodeVector(v)
	}
	return state.Retry(func() error {
		src, srcAt, err := s.meta(tenant, name)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sameIndexSource(original, src) {
			return nil
		}
		have, err := s.kept.Lookup(tenant, textKey(name, seq))
		if errors.Is(err, state.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !slices.Equal(have.Value.Passages, texts) {
			return nil
		}
		b := s.kept.Batch()
		b.Put(tenant, vecKey(name, seq), stored{Vectors: rec})
		b.PutAt(tenant, sourceKey(name), stored{Source: &src}, srcAt)
		return b.Commit()
	})
}

func vecPrefix(name string) string { return "vec/" + name + "/" }

func vecKey(name string, seq int64) string { return vecPrefix(name) + state.Seq(seq) }

// vectorRecord is one document's passage vectors, in passage order, each a
// little-endian float32 array in base64. Model says which space they are in.
type vectorRecord struct {
	Model string   `json:"model"`
	Data  []string `json:"data"`
}

// attach gives each passage its vector. A record that does not match the
// passages (a different count, a bad encoding) attaches nothing, and the
// indexer computes them again.
func (r *vectorRecord) attach(ps []*passage) {
	if r == nil || len(r.Data) != len(ps) {
		return
	}
	vs := make([][]float32, len(ps))
	for i, enc := range r.Data {
		v, ok := decodeVector(enc)
		if !ok {
			return
		}
		vs[i] = v
	}
	for i, p := range ps {
		p.vec, p.model = vs[i], r.Model
	}
}

func encodeVector(v []float32) string {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return base64.StdEncoding.EncodeToString(b)
}

func decodeVector(s string) ([]float32, bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b)%4 != 0 || len(b) == 0 {
		return nil, false
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v, true
}

// dot is the cosine of two unit vectors. Vectors of different widths score 0.
func dot(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var sum float64
	for i := range a {
		sum += float64(a[i]) * float64(b[i])
	}
	return sum
}

// scored is a passage with its score in one ranking.
type scored struct {
	src   *source
	p     *passage
	score float64
}

// byScore orders highest first, keeping the store's order among equals.
func byScore(xs []scored) {
	slices.SortStableFunc(xs, func(a, b scored) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
}

// fuse merges the lexical and dense rankings by reciprocal rank fusion: each
// passage scores the sum of 1/(rrfK+rank) over the lists it appears in. Only
// positions count, so a BM25 score and a cosine need no calibration. The
// dense list is cut to its head first: every passage has some cosine, and
// only the closest should be able to outrank a lexical match.
func fuse(lexical, denseRanked []scored) []scored {
	if len(denseRanked) > denseCandidates {
		denseRanked = denseRanked[:denseCandidates]
	}
	at := map[*passage]int{}
	var out []scored
	add := func(list []scored) {
		for rank, c := range list {
			score := 1 / float64(rrfK+rank+1)
			if i, ok := at[c.p]; ok {
				out[i].score += score
				continue
			}
			at[c.p] = len(out)
			out = append(out, scored{src: c.src, p: c.p, score: score})
		}
	}
	add(lexical)
	add(denseRanked)
	byScore(out)
	return out
}
