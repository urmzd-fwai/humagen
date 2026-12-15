package platform

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/urmzd/humagen/internal/textindex"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// discoverContent uses the authoritative stores' derived indexes. Current read
// access is checked before a result or excerpt is emitted.
func (p *Platform) discoverContent(who auth.Principal, q DiscoveryQuery, seer *Seer) ([]DiscoveryItem, error) {
	out := []DiscoveryItem{}
	needle := strings.ToLower(q.Q)
	wants := func(kind string) bool { return len(q.Kinds) == 0 || slices.Contains(q.Kinds, kind) }
	matches := func(values ...string) bool {
		return needle == "" || slices.ContainsFunc(values, func(value string) bool { return strings.Contains(strings.ToLower(value), needle) })
	}
	// A one-year window, 1000 message/run candidates and 50 source buckets
	// bound content search independently of the returned navigation rows.
	since := p.now().AddDate(-1, 0, 0)
	if wants("message") && who.Can(auth.RunsRead) && needle != "" {
		// One snapshot for the whole answer: each thread's record is read
		// once, a page of them a statement, however many hits it holds.
		seer = seer.Snapshot()
		allowed := func(id, project string) bool {
			return id != q.excludeThread && (q.Project == nil || project == *q.Project) && seer.Conversation(id, project)
		}
		// record is a conversation's record, or for one with none, what its
		// runs say of it.
		record := func(id string) (threads.Thread, error) {
			if th, err := seer.record(id); err == nil || !errors.Is(err, threads.ErrNotFound) {
				return th, err
			}
			return p.ThreadRecord(who.Tenant, id)
		}
		// The thread store reads the messages whose words hold the query's,
		// newest first, and decides each thread from its record, read with
		// the page of hits it is in.
		msgs, err := p.Threads.Search(who.Tenant, q.Q, since, q.Limit*3, func(th threads.Thread) bool {
			seer.Hold(th)
			return allowed(th.ID, th.Project)
		})
		if err != nil {
			return nil, err
		}
		// The run index reads the turns whose words hold the query's, and
		// each page of them is decided from the records of its threads,
		// read together.
		runHits := p.Runs.SearchPages(who.Tenant, q.Q, since, q.Limit*8, func(page []runs.Run) []runs.Run {
			ids := make([]string, len(page))
			for i, r := range page {
				ids[i] = r.Thread
			}
			seer.Read(ids...)
			return slices.DeleteFunc(page, func(r runs.Run) bool {
				th, err := record(r.Thread)
				return err != nil || !allowed(th.ID, th.Project) || !seer.Run(r)
			})
		})
		// Unnamed conversations take their first message as their title,
		// read for all of them at once.
		var untitled []string
		for _, m := range msgs {
			if th, err := seer.record(m.Thread); err == nil && th.Title == "" {
				untitled = append(untitled, th.ID)
			}
		}
		for _, r := range runHits {
			if th, err := record(r.Thread); err == nil && th.Title == "" {
				untitled = append(untitled, th.ID)
			}
		}
		firsts, err := p.Threads.Firsts(who.Tenant, untitled)
		if err != nil {
			return nil, err
		}
		title := func(th threads.Thread, fallback string) string {
			if th.Title != "" {
				return boundedTitle(th.Title)
			}
			if first, ok := firsts[th.ID]; ok {
				return boundedTitle(first.Text)
			}
			return boundedTitle(fallback)
		}
		for _, m := range msgs {
			th, err := seer.record(m.Thread)
			if err != nil {
				continue
			}
			out = append(out, DiscoveryItem{Kind: "message", ID: m.Thread + ":" + m.ID, Title: title(th, m.Text), Thread: th.ID, Message: m.ID, Project: th.Project, Channel: th.Channel, Snippet: textindex.Snippet(m.Text, q.Q)})
			if len(out) >= q.Limit*3 {
				break
			}
		}
		for _, r := range runHits {
			if len(out) >= q.Limit*4 {
				break
			}
			th, err := record(r.Thread)
			if err != nil {
				continue
			}
			r = seer.shownRun(r)
			if !textindex.Matches(r.Text+"\n"+r.Answer, q.Q) {
				continue
			}
			text := r.Answer
			if text == "" {
				text = r.Text
			}
			out = append(out, DiscoveryItem{Kind: "message", ID: r.ID, Title: title(th, r.Text), Thread: th.ID, Message: r.ID, Project: th.Project, Channel: th.Channel, Snippet: textindex.Snippet(text, q.Q)})
		}
	}
	if wants("file") && who.Can(auth.ArtifactsRead) {
		files, _, err := p.Artifacts.Page(who.Tenant, artifacts.Query{Limit: q.Limit, Search: q.Q, Keep: func(a artifacts.Artifact) bool {
			shown := p.ShownArtifact(who.Tenant, a)
			return seer.Artifact(a) && (q.Project == nil || shown.Project == *q.Project) && (q.Q == "" || textindex.Matches(shown.Title+"\n"+shown.Description+"\n"+shown.Preview+"\n"+shown.SearchText, q.Q))
		}})
		if err != nil {
			return nil, err
		}
		for _, a := range files {
			a = p.ShownArtifact(who.Tenant, a)
			out = append(out, DiscoveryItem{Kind: "file", ID: a.ID, Title: boundedTitle(a.Title), Thread: a.Thread, Project: a.Project, Snippet: textindex.Snippet(cmp.Or(a.SearchText, a.Description, a.Preview), q.Q)})
		}
	}
	if wants("source") && who.Can(auth.KnowledgeRead) {
		indexed := []string{}
		expected := map[string]*knowledge.SourceConfig{}
		sources, err := p.SourcesAs(who)
		if err != nil {
			return nil, err
		}
		for _, source := range sources {
			if len(indexed) >= 50 {
				break
			}
			if source.RequiresUpstreamRead() {
				continue
			}
			if source.Lifecycle != nil && (source.Lifecycle.Mode == knowledge.Live || (q.Project != nil && source.Lifecycle.Project != *q.Project)) {
				continue
			}
			if source.Lifecycle == nil && q.Project != nil && *q.Project != "" {
				continue
			}
			indexed = append(indexed, source.Name)
			if source.Lifecycle == nil {
				expected[source.Name] = nil
			} else {
				cfg := source.Lifecycle.SourceConfig
				expected[source.Name] = &cfg
			}
			if matches(source.Name, source.Description) {
				out = append(out, DiscoveryItem{Kind: "source", ID: source.Name, Source: source.Name, Title: boundedTitle(source.Name), Snippet: boundedTitle(source.Description)})
			}
		}
		if len(indexed) > 0 && needle != "" {
			hits, err := p.Knowledge.SearchForScopes(who.Tenant, indexed, q.Q, q.Limit, "", expected)
			if err != nil && !errors.Is(err, knowledge.ErrInvalid) {
				return nil, err
			}
			seen := map[string]bool{}
			for _, hit := range hits {
				key := hit.Source + ":" + hit.DocumentID
				if seen[key] || !p.SourceVisible(who, hit.Source) {
					continue
				}
				seen[key] = true
				out = append(out, DiscoveryItem{Kind: "source", ID: key, Source: hit.Source, Title: boundedTitle(hit.Title), Snippet: textindex.Snippet(hit.Text, q.Q)})
			}
		}
	}
	return out, nil
}
