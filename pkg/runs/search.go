package runs

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/internal/textindex"
	"github.com/urmzd/humagen/pkg/state"
)

// Search finds original requests and recorded answers, never prepared private
// context, reasoning or tool payloads. It returns, newest first, at most
// limit turns (runs no run called) started since whose words hold every word
// of the query and that keep holds.
//
// On a store that keeps texts whose tenant has them built, it reads the turns
// whose texts hold every word, at most searchRuns of them, each matched in
// full (searchTexts). Otherwise it reads the tenant's runs from the newest
// back to since, at most MaxScan of them, and starts building the texts.
func (x *Index) Search(tenant, query string, since time.Time, limit int, keep func(Run) bool) []Run {
	var pages func([]Run) []Run
	if keep != nil {
		pages = func(page []Run) []Run { return slices.DeleteFunc(page, func(r Run) bool { return !keep(r) }) }
	}
	return x.SearchPages(tenant, query, since, limit, pages)
}

// SearchPages is Search with keep given a page of matching turns at a time,
// newest first, so it may read what it needs for the whole page at once. It
// returns the turns of the page to keep. A nil keep keeps every turn.
func (x *Index) SearchPages(tenant, query string, since time.Time, limit int, keep func([]Run) []Run) []Run {
	limit = min(max(limit, 1), 1000)
	if x.texts {
		ready, err := x.textsReady(tenant)
		if err != nil {
			x.log.Error("runs: could not search runs", "tenant", tenant, "error", err)
			return nil
		}
		if ready {
			terms := textindex.Terms(query)
			if terms == nil {
				return nil
			}
			out, err := x.searchTexts(tenant, query, terms, since, limit, keep)
			if err != nil {
				x.log.Error("runs: could not search runs", "tenant", tenant, "error", err)
			}
			return out
		}
		x.buildSoon(tenant)
	}
	return x.scanSearch(tenant, query, since, limit, keep)
}

// scanSearch is SearchPages from a scan of the tenant's runs from the newest,
// at most MaxScan of them: keep is given the turns that match on each page of
// runs read.
func (x *Index) scanSearch(tenant, query string, since time.Time, limit int, keep func([]Run) []Run) []Run {
	var out, page []Run
	flush := func() {
		if keep != nil {
			page = keep(page)
		}
		out = append(out, page...)
		page = nil
	}
	read := 0
	err := x.scan(tenant, func(r *Run) bool {
		if r.CreatedAt.Before(since.Add(-scanSlack)) {
			return false
		}
		if r.Parent == "" && !r.CreatedAt.Before(since) && textindex.Matches(r.Text+"\n"+r.Answer, query) {
			page = append(page, citationSnapshot(r))
		}
		if read++; read%state.MaxList == 0 {
			flush()
		}
		return len(out) < 1000
	})
	flush()
	if err != nil {
		x.log.Error("runs: could not search runs", "tenant", tenant, "error", err)
	}
	slices.SortFunc(out, func(a, b Run) int { return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ID, b.ID)) })
	return out[:min(len(out), limit)]
}
