package runs

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/internal/textindex"
	"github.com/urmzd/humagen/pkg/state"
)

// Texts. On a store that keeps texts (state.Texts) a turn no run called
// keeps what it asked and what it answered as its text, beside its record,
// written with it. A search reads the runs whose words hold every word of a
// query, newest first, in place of a scan of the tenant's runs from the
// newest. The runs an earlier release recorded have no text: a tenant's are
// built once (BuildTexts), and until then a search scans as it did.

// Keys of the text build.
const (
	keyTexts     = "w!built"
	keyTextsFrom = "w!cursor"
)

// Text bounds.
const (
	// searchRuns is the most runs one search reads.
	searchRuns = 4000
	// textsCatchUp is how far back from when a build started the runs
	// recorded since are given their texts again before the tenant is
	// marked built, for those a process of the earlier release recorded
	// while it ran beside this one.
	textsCatchUp = 30 * time.Minute
)

// builtMark marks a tenant's texts built: when they were.
type builtMark struct {
	At time.Time `json:"at"`
}

// textsCursor is how far a tenant's text build has come: the key of the
// last run given its text, and when the build started.
type textsCursor struct {
	After   string    `json:"after,omitempty"`
	Started time.Time `json:"started"`
	Done    bool      `json:"done,omitempty"`
}

// runText is what a search finds a turn by: what it asked and answered.
func runText(r Run) state.Text {
	return state.Text{At: r.CreatedAt, Words: textindex.Words(r.Text + "\n" + r.Answer)}
}

// said gives the run's record, the op just added, the run's text when it is
// a turn no run called and it is new or what it asked or answered changed.
func (t *txn) said(r *Run, before *Run) {
	if !t.x.texts || t.err != nil || r.Parent != "" || len(t.ops) == 0 {
		return
	}
	if before != nil && before.Text == r.Text && before.Answer == r.Answer && before.CreatedAt.Equal(r.CreatedAt) {
		return
	}
	text := runText(*r)
	if before == nil && len(text.Words) == 0 {
		return
	}
	op := &t.ops[len(t.ops)-1]
	if op.Key != recKey(r.seq) {
		return
	}
	*op = op.WithText(text)
}

// textsReady reports whether every run of a tenant has its text.
func (x *Index) textsReady(tenant string) (bool, error) {
	if _, ok := x.textsBuilt.Load(tenant); ok {
		return true, nil
	}
	var m builtMark
	v, err := x.lookup(tenant, keyTexts, &m)
	if err != nil || v == 0 {
		return false, err
	}
	x.textsBuilt.Store(tenant, true)
	return true, nil
}

// buildSoon builds a tenant's texts in the background, once in this process
// at a time. A build any process stops part way is carried on by the next.
func (x *Index) buildSoon(tenant string) {
	if _, busy := x.textsBuilding.LoadOrStore(tenant, true); busy {
		return
	}
	go func() {
		defer x.textsBuilding.Delete(tenant)
		if err := x.BuildTexts(tenant); err != nil {
			x.log.Warn("runs: the texts of a workspace's runs could not be built; the next search tries again", "tenant", tenant, "error", err)
		}
	}()
}

// BuildTexts gives every turn of a tenant its text, if the store keeps
// texts and they are not built yet: the runs in the order they were
// recorded, a page of them a write with the cursor that says how far it
// came, so processes building at once share the work and one that stops is
// carried on from where it left off. It then gives the runs recorded since
// shortly before the build started their texts again and marks the tenant
// built.
func (x *Index) BuildTexts(tenant string) error {
	if !x.texts {
		return nil
	}
	ready, err := x.textsReady(tenant)
	if err != nil || ready {
		return err
	}
	var cur textsCursor
	for {
		version, err := x.lookup(tenant, keyTextsFrom, &cur)
		if err != nil {
			return err
		}
		if version == 0 {
			// The cursor is gone once another process marked the tenant
			// built: there is nothing left to build.
			var m builtMark
			if v, err := x.lookup(tenant, keyTexts, &m); err != nil || v != 0 {
				if v != 0 {
					x.textsBuilt.Store(tenant, true)
				}
				return err
			}
			cur = textsCursor{}
		}
		if cur.Done {
			break
		}
		if cur.Started.IsZero() {
			cur.Started = time.Now().UTC()
		}
		recs, next, err := x.page(tenant, state.Query{Prefix: "o:", After: cur.After, Limit: state.MaxList})
		if err != nil {
			return err
		}
		ops, err := runTexts(tenant, recs, time.Time{})
		if err != nil {
			return err
		}
		step := cur
		if len(recs) > 0 {
			step.After = recs[len(recs)-1].Key
		}
		step.Done = next == ""
		raw, err := json.Marshal(step)
		if err != nil {
			return err
		}
		mark := state.Put(tenant, keyTextsFrom, raw)
		mark.If = cmp.Or(version, state.Missing)
		c, cancel := ctx()
		err = x.st.Write(c, namespace, append(ops, mark)...)
		cancel()
		if err != nil && !errors.Is(err, state.ErrConflict) {
			return fmt.Errorf("runs: build texts: %w", err)
		}
		// On a conflict another process took the step: carry on from its.
	}
	if err := x.catchUpTexts(tenant, cur.Started.Add(-textsCatchUp)); err != nil {
		return err
	}
	raw, err := json.Marshal(builtMark{At: time.Now().UTC()})
	if err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	if err := x.st.Write(c, namespace, state.Put(tenant, keyTexts, raw), state.Delete(tenant, keyTextsFrom)); err != nil {
		return fmt.Errorf("runs: mark texts built: %w", err)
	}
	x.textsBuilt.Store(tenant, true)
	return nil
}

// runTexts is the ops that give the turns of a page of run records, those
// started at or after since, their texts.
func runTexts(tenant string, recs []state.Record, since time.Time) ([]state.Op, error) {
	var ops []state.Op
	for _, rec := range recs {
		var s storedRun
		if err := json.Unmarshal(rec.Value, &s); err != nil {
			return nil, fmt.Errorf("runs: %q: %w", rec.Key, err)
		}
		if s.Parent != "" || s.CreatedAt.Before(since) {
			continue
		}
		if t := runText(s.Run); len(t.Words) > 0 {
			ops = append(ops, state.PutText(tenant, rec.Key, t))
		}
	}
	return ops, nil
}

// catchUpTexts gives the turns recorded since a moment their texts, from the
// newest back, a page a write.
func (x *Index) catchUpTexts(tenant string, since time.Time) error {
	after := ""
	for seen := 0; seen < MaxScan; {
		recs, next, err := x.page(tenant, state.Query{Prefix: "o:", After: after, Limit: state.MaxList, Desc: true})
		if err != nil {
			return err
		}
		seen += len(recs)
		ops, err := runTexts(tenant, recs, since)
		if err != nil {
			return err
		}
		if len(ops) > 0 {
			c, cancel := ctx()
			err := x.st.Write(c, namespace, ops...)
			cancel()
			if err != nil {
				return fmt.Errorf("runs: build texts: %w", err)
			}
		}
		if next == "" || len(recs) == 0 {
			return nil
		}
		var last storedRun
		if err := json.Unmarshal(recs[len(recs)-1].Value, &last); err != nil {
			return fmt.Errorf("runs: %q: %w", recs[len(recs)-1].Key, err)
		}
		// A run is numbered when it is recorded, and its start may be a
		// little before.
		if last.CreatedAt.Before(since.Add(-scanSlack)) {
			return nil
		}
		after = next
	}
	return nil
}

// searchTexts is Search through the runs' texts: the turns whose words hold
// every word of the query, newest first, a page at a time, at most
// searchRuns of them read, each read with its record and matched in full.
func (x *Index) searchTexts(tenant, query string, terms []string, since time.Time, limit int, keep func([]Run) []Run) ([]Run, error) {
	out := []Run{}
	var after *state.TextHit
	for read := 0; read < searchRuns && len(out) < limit; {
		page := min(searchRuns-read, max(limit, 200), state.MaxList)
		c, cancel := ctx()
		hits, err := state.SearchText(c, x.st, namespace, tenant, state.TextQuery{Words: terms, Since: since, After: after, Limit: page})
		cancel()
		if err != nil {
			return nil, err
		}
		read += len(hits)
		seqs := make([]int64, 0, len(hits))
		for _, h := range hits {
			if strings.HasPrefix(h.Key, "o:") {
				seqs = append(seqs, seqOf(h.Key))
			}
		}
		found, err := x.all(tenant, seqs)
		if err != nil {
			return nil, err
		}
		var matched []Run
		for _, r := range found {
			if r.Parent == "" && !r.CreatedAt.Before(since) && textindex.Matches(r.Text+"\n"+r.Answer, query) {
				matched = append(matched, citationSnapshot(r))
			}
		}
		if keep != nil && len(matched) > 0 {
			matched = keep(matched)
		}
		out = append(out, matched[:min(len(matched), limit-len(out))]...)
		if len(hits) < page {
			break
		}
		after = &hits[len(hits)-1]
	}
	slices.SortFunc(out, func(a, b Run) int { return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ID, b.ID)) })
	return out, nil
}
