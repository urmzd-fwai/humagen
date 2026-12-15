package platform_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// keepsNoTexts is a store that keeps no texts: a platform on it searches the
// word index and scans runs, as an earlier release did.
type keepsNoTexts struct{ state.Store }

// countingTexts counts the statements made on the threads and runs
// namespaces, and keeps texts.
type countingTexts struct {
	state.Store
	statements atomic.Int64
}

func (c *countingTexts) count(namespace string) {
	if namespace == "threads" || namespace == "runs.v2" {
		c.statements.Add(1)
	}
}

func (c *countingTexts) Lookup(ctx context.Context, namespace, tenant, key string) (state.Record, error) {
	c.count(namespace)
	return c.Store.Lookup(ctx, namespace, tenant, key)
}

func (c *countingTexts) List(ctx context.Context, namespace, tenant string, q state.Query) ([]state.Record, string, error) {
	c.count(namespace)
	return c.Store.List(ctx, namespace, tenant, q)
}

func (c *countingTexts) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]state.Record, error) {
	c.count(namespace)
	return state.LookupMany(ctx, c.Store, namespace, tenant, keys)
}

func (c *countingTexts) SearchText(ctx context.Context, namespace, tenant string, q state.TextQuery) ([]state.TextHit, error) {
	c.count(namespace)
	return state.SearchText(ctx, c.Store, namespace, tenant, q)
}

// searchReference writes what discovery is checked against: a shared, a
// private and a restricted project's conversation saying a word, turns asked
// in them and in a conversation with no record, and returns the ids by name.
func searchReference(t *testing.T, p *platform.Platform) map[string]string {
	t.Helper()
	for _, pr := range []platform.ProjectInput{
		{Name: "SearchOpen", Members: []projects.Entry{{Who: projects.Everyone, Role: projects.Member}, {Who: admin.Subject, Role: projects.Owner}}},
		{Name: "SearchClosed", Members: []projects.Entry{{Who: admin.Subject, Role: projects.Owner}}},
	} {
		if _, err := p.CreateProject(t.Context(), tenant, govern, pr); err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]string{}
	ids["shared"] = startThread(t, p, admin, platform.ThreadInput{Project: "SearchOpen", Text: "Ordinary agenda", Visibility: threads.Shared, PostOnly: true}).Thread.ID
	ids["private"] = startThread(t, p, admin, platform.ThreadInput{Project: "SearchOpen", Text: "Private agenda", Visibility: threads.Private, PostOnly: true}).Thread.ID
	ids["closed"] = startThread(t, p, admin, platform.ThreadInput{Project: "SearchClosed", Text: "Closed agenda", Visibility: threads.Shared, PostOnly: true}).Thread.ID
	ids["titled"] = startThread(t, p, admin, platform.ThreadInput{Project: "SearchOpen", Title: "Named plan", Text: "Zephyr in a named conversation", Visibility: threads.Shared, PostOnly: true}).Thread.ID
	now := time.Now()
	for i, name := range []string{"shared", "private", "closed"} {
		if _, _, err := p.Threads.Post(tenant, ids[name], threads.Message{By: admin.Subject, Name: "Ada", Text: fmt.Sprintf("Zephyr evidence %d from the %s conversation", i, name)}, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(name, thread, project, text, answer string, at time.Duration) {
		t.Helper()
		meta := map[string]string{runs.MetaAsk: text, runs.MetaProject: project}
		if thread != "" {
			meta[runs.MetaThread] = thread
		}
		tag := wire.NewEvent(wire.Raise{ID: "search-" + name, Tenant: tenant, Agent: "lead", Origin: runs.OriginAPI, Text: text, Context: meta, At: now.Add(at)})
		id := runtime.RunID(tenant, tag.ID)
		if err := p.Runs.Record(id, tag, 1); err != nil {
			t.Fatal(err)
		}
		p.Runs.End(tenant, id, runs.Completed, answer, "", now.Add(at+time.Second))
		ids[name] = id
	}
	ask("run-shared", ids["shared"], "SearchOpen", "Ask about zephyr", "Zephyr answer in the open", 10*time.Second)
	ask("run-private", ids["private"], "SearchOpen", "Ask privately about zephyr", "Private zephyr answer", 11*time.Second)
	ask("run-closed", ids["closed"], "SearchClosed", "Ask the closed project about zephyr", "Closed zephyr answer", 12*time.Second)
	ask("run-loose", "", "SearchOpen", "A zephyr ask with no conversation record", "Loose answer", 13*time.Second)
	return ids
}

// discovered is what a reader is shown for a query, ids named.
func discovered(t *testing.T, p *platform.Platform, who auth.Principal, ids map[string]string, q string) []string {
	t.Helper()
	got, err := p.Discover(t.Context(), who, platform.DiscoveryQuery{Q: q, Content: true, Kinds: []string{"message"}, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for name, id := range ids {
		names[id] = name
	}
	var out []string
	for _, hit := range got {
		thread, id := names[hit.Thread], hit.Message
		if n, ok := names[id]; ok {
			id = n
		}
		out = append(out, fmt.Sprintf("%s/%s/%s/%s", thread, id, hit.Project, hit.Title))
	}
	slices.Sort(out)
	return out
}

func TestDiscoveryFindsWhatTheWordIndexAndScanFound(t *testing.T) {
	earlier := startWith(t, platform.Config{Backends: platform.Backends{State: keepsNoTexts{state.NewMemory()}}})
	now := startWith(t, platform.Config{Backends: platform.Backends{State: state.NewMemory()}})
	before, after := searchReference(t, earlier), searchReference(t, now)
	nobody := auth.Principal{Subject: "nobody", Tenant: tenant, Kind: auth.User}
	for _, who := range []auth.Principal{admin, operator, nobody} {
		for _, q := range []string{"zephyr", "zephyr evidence", "ZEPHYR answer", "named conversation", "loose answer", "agenda", "nothing says this"} {
			want, got := discovered(t, earlier, who, before, q), discovered(t, now, who, after, q)
			if !slices.Equal(got, want) {
				t.Fatalf("%s, %q:\n got %v\nwant %v", who.Subject, q, got, want)
			}
		}
	}
	// The reference holds what each reader may and may not see.
	got := discovered(t, now, operator, after, "zephyr")
	for _, hit := range got {
		if strings.HasPrefix(hit, "private/") || strings.HasPrefix(hit, "closed/") {
			t.Fatalf("%s shown %s", operator.Subject, hit)
		}
	}
	if len(got) == 0 {
		t.Fatal("the operator was shown nothing")
	}
	if all := discovered(t, now, admin, after, "zephyr"); len(all) <= len(got) {
		t.Fatalf("the admin was shown %v, the operator %v", all, got)
	}
}

// Discovery reads what it finds: as many statements on the threads and runs
// with ten times the conversations.
func TestDiscoveryReadsStayFlatAsConversationsGrow(t *testing.T) {
	measure := func(n int) int64 {
		c := &countingTexts{Store: state.NewMemory()}
		p := startWith(t, platform.Config{Backends: platform.Backends{State: c}})
		ids := searchReference(t, p)
		for i := range n {
			th, _, err := p.Threads.Start(tenant, threads.Thread{Project: "SearchOpen", Channel: projects.General, Visibility: threads.Shared, CreatedBy: admin.Subject},
				threads.Message{By: admin.Subject, Name: "Ada", Text: fmt.Sprintf("Filler conversation %d", i)}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if i%2 == 0 {
				if _, _, err := p.Threads.Post(tenant, th.ID, threads.Message{By: admin.Subject, Name: "Ada", Text: "more filler words"}, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
		}
		c.statements.Store(0)
		if got := discovered(t, p, operator, ids, "zephyr"); len(got) == 0 {
			t.Fatal("nothing found")
		}
		return c.statements.Load()
	}
	small, large := measure(10), measure(100)
	if small != large {
		t.Fatalf("discovery made %d statements with 10 more conversations and %d with 100", small, large)
	}
}
