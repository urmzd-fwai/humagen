package platform_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/session"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/state"
)

// putSessionRecord writes a session record as the session store keeps it,
// under id: the record and its parent and agent indexes.
func putSessionRecord(t *testing.T, st state.Store, k session.Key, id string) {
	t.Helper()
	k = k.Normalize()
	raw, err := json.Marshal(session.Record{ID: id, Key: k, Channel: "session://" + k.Tenant + "/" + id, CreatedAt: time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	h := func(v string) string { sum := sha256.Sum256([]byte(v)); return hex.EncodeToString(sum[:16]) }
	if err := st.Write(context.Background(), "agent-sessions",
		state.Create(k.Tenant, "s:"+id, raw),
		state.Create(k.Tenant, "p:"+h(k.Parent)+":"+id, raw),
		state.Create(k.Tenant, "a:"+h(k.Agent)+":"+id, raw)); err != nil {
		t.Fatal(err)
	}
}

// A place whose session a release before 2026-12-04 opened under its key's
// LegacyID, with no conversation yet, is opened under that ID: the dry run
// names it, and the apply files the past run there and makes no session
// under the key's new ID.
func TestBackfillOpensAPlacesLegacySessionUnderItsLegacyID(t *testing.T) {
	ctx := t.Context()
	st := state.NewMemory()
	p, _, _ := githubRoom(t, platform.Backends{State: st}, func(in *platform.ClientInput) {
		in.GitHub.People = map[string]string{"octocat": "ana"}
	})
	pull12 := "github://acme/handbook/pull/12"
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	a := pastGitHubRun(t, p, "gh-legacy-a", "docs", pull12+"?head_sha="+strings.Repeat("a", 40), "octocat", 12, t0, false)
	k := session.Key{Tenant: tenant, Parent: pull12, Agent: "docs"}.Normalize()
	putSessionRecord(t, st, k, k.LegacyID())

	opened := func(rep platform.BackfillReport) string {
		for _, l := range rep.Lines {
			if l.Kind == platform.BackfillSessionOpened && l.Subject == pull12 {
				return l.Session
			}
		}
		return ""
	}
	dry, err := p.BackfillSessions(ctx, tenant, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := opened(dry); got != k.LegacyID() {
		t.Fatalf("the dry run opens %q for %s, want the legacy session %s", got, pull12, k.LegacyID())
	}
	applied, err := p.BackfillSessions(ctx, tenant, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := opened(applied); got != k.LegacyID() {
		t.Fatalf("the apply opens %q for %s, want %s", got, pull12, k.LegacyID())
	}
	if th, err := p.Threads.Get(tenant, k.LegacyID()); err != nil || th.Session == nil || th.Session.Parent != pull12 {
		t.Fatalf("the session's conversation is %+v, %v", th, err)
	}
	if r, err := p.Runs.Get(tenant, a.ID); err != nil || r.Thread != k.LegacyID() {
		t.Fatalf("the past run is in %q, %v; want %s", r.Thread, err, k.LegacyID())
	}
	if _, err := p.Sessions.Get(ctx, tenant, k.ID()); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("a session was made under the key's new ID: %v", err)
	}
}

// A key that holds a session under its ID and another under its LegacyID
// is reported, with both sessions and the key, and nothing is written.
func TestBackfillReportsAKeyWithTwoSessions(t *testing.T) {
	ctx := t.Context()
	st := state.NewMemory()
	p, _, _ := githubRoom(t, platform.Backends{State: st}, nil)
	k := session.Key{Tenant: tenant, Parent: "github://acme/handbook/pull/14", Agent: "docs", Label: "home:/"}.Normalize()
	putSessionRecord(t, st, k, k.ID())
	putSessionRecord(t, st, k, k.LegacyID())

	before := stored(t, st)
	rep, err := p.BackfillSessions(ctx, tenant, true)
	if err != nil {
		t.Fatal(err)
	}
	if after := stored(t, st); !reflect.DeepEqual(before, after) {
		t.Fatal("reporting a key with two sessions wrote to the store")
	}
	if rep.Counts[platform.BackfillSessionPair] != 1 {
		t.Fatalf("counts = %v, want one %q", rep.Counts, platform.BackfillSessionPair)
	}
	for _, l := range rep.Lines {
		if l.Kind != platform.BackfillSessionPair {
			continue
		}
		if l.Subject != k.LegacyID() || l.Session != k.ID() || !strings.Contains(l.Detail, k.Parent) || !strings.Contains(l.Detail, k.Label) {
			t.Fatalf("the line is %+v, want %s beside %s for %s", l, k.LegacyID(), k.ID(), k.Parent)
		}
	}
}
