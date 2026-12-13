package inbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

// GetManyAs answers what GetAs answers for each id, with the reader's own
// marks, and leaves out what GetAs does not find: a message addressed to
// someone else, an id no message has, and one that is not an id. It reads
// them in two statements for each chunk of ids, and tells about what they
// are about before the reader is asked to place any of them.
func TestGetManyAsIsGetAsForEachInAFewStatements(t *testing.T) {
	statetest.Each(t, func(t *testing.T, open func(*testing.T) state.Store) {
		counted := &statements{Store: open(t)}
		s, err := OpenStore(counted)
		if err != nil {
			t.Fatal(err)
		}
		// More ids than one chunk reads, most naming no message.
		ids := []string{"not-an-id", ""}
		for i := range 540 {
			ids = append(ids, fmt.Sprintf("m-%d", 900000+i))
		}
		for i := range 60 {
			m := Message{Kind: KindMention, Subject: fmt.Sprintf("Mention %d", i), Source: Source{Project: "launch", Thread: fmt.Sprintf("t-%d", i%7)}}
			switch i % 4 {
			case 0:
				m.To = "ada"
			case 1:
				m.To = "bo"
			case 2:
				m.Audience = []string{ProjectAudience("launch")}
			}
			raised, _, err := s.Raise(acme, fmt.Sprintf("mention-%d", i), m, t0.Add(time.Duration(i)*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, raised.ID)
			switch i % 5 {
			case 0:
				_, err = s.Read(acme, raised.ID, "ada", true, t0)
			case 1:
				_, _, err = s.Hide(acme, raised.ID, "ada", t0)
			case 2:
				_, _, err = s.Snooze(acme, raised.ID, "ada", t0.Add(time.Hour), t0)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		var told []Source
		placed := 0
		reader := Reader{Subject: "ada", Projects: []string{"launch"}, ProjectOf: func(src Source) string {
			if told == nil {
				t.Fatal("the reader was asked to place a message before about was told")
			}
			placed++
			return src.Project
		}}
		lists, lookups := counted.lists.Load(), counted.lookups.Load()
		got, err := s.GetManyAs(acme, ids, reader, func(sources []Source) { told = append(told, sources...) })
		if err != nil {
			t.Fatal(err)
		}
		if l, k := counted.lists.Load()-lists, counted.lookups.Load()-lookups; l != 0 || k > 4 {
			t.Fatalf("GetManyAs of %d ids made %d lists and %d reads; want at most two batched reads a chunk of ids", len(ids), l, k)
		}
		if len(told) != 60 || placed == 0 {
			t.Fatalf("about was told of %d messages and the reader placed %d; want 60 and some", len(told), placed)
		}
		want := map[string]Message{}
		for _, id := range ids {
			m, err := s.GetAs(acme, id, reader)
			if err == nil {
				want[id] = m
			}
		}
		if len(want) != 45 {
			t.Fatalf("GetAs found %d of the messages; want the 45 addressed to the reader", len(want))
		}
		if !reflect.DeepEqual(got, want) {
			gotIDs, wantIDs := mapKeys(got), mapKeys(want)
			t.Fatalf("GetManyAs found %v, GetAs %v", gotIDs, wantIDs)
		}
		if none, err := s.GetManyAs(acme, nil, reader, nil); err != nil || len(none) != 0 {
			t.Fatalf("GetManyAs of no ids = %v, %v", none, err)
		}
	})
}

func mapKeys(m map[string]Message) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
