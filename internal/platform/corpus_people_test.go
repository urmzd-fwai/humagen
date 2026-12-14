package platform

import (
	"errors"
	"slices"
	"testing"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/corpora"
)

// A corpus's people are picked from a search of the directory, which names
// them by @handle: a change may name a reader, a new owner or a document's
// owner that way, and keeps each by subject. One corpus answers with what
// its people are called, so a reader never reads a subject; the list of
// corpora, which shows nobody, looks nobody up.
func TestACorpusNamesItsPeopleAndTakesThemByHandle(t *testing.T) {
	f := graphFixture(t)
	owner := auth.Principal{Tenant: "tenant", Subject: "owner", Kind: auth.User, Scopes: []auth.Permission{auth.KnowledgeRead, auth.KnowledgeWrite}}
	bo, err := f.p.People.Get("tenant", "bo")
	if err != nil || bo.Handle == "" {
		t.Fatal("bo has no handle", bo, err)
	}

	// bo named twice, by handle and by subject, is one reader.
	readers := []corpora.Reader{{Kind: corpora.Person, Name: "@" + bo.Handle}, {Kind: corpora.Person, Name: "bo"}, {Kind: corpora.Person, Name: "ana"}}
	got, err := f.p.UpdateCorpus(owner, "hr", CorpusChange{Readers: &readers})
	if err != nil {
		t.Fatal(err)
	}
	if want := []corpora.Reader{{Kind: corpora.Person, Name: "bo"}, {Kind: corpora.Person, Name: "ana"}}; !slices.Equal(got.Corpus.Readers, want) {
		t.Fatalf("kept readers %+v, want %+v", got.Corpus.Readers, want)
	}
	if len(got.Readers) != 2 || got.Readers[0].Display != "bo" || got.Readers[0].Handle != bo.Handle || got.OwnerName != "owner" {
		t.Fatalf("named readers %+v, owner %q", got.Readers, got.OwnerName)
	}
	read, err := f.p.CorpusAs(owner, "hr")
	if err != nil || read.OwnerName != "owner" || read.Readers[1].Display != "ana" {
		t.Fatalf("one corpus read = %+v, %v", read.Readers, err)
	}
	list, err := f.p.CorporaAs(owner)
	if err != nil || len(list) == 0 {
		t.Fatal(list, err)
	}
	for _, c := range list {
		if c.OwnerName != "" || slices.ContainsFunc(c.Readers, func(r CorpusReaderView) bool { return r.Display != "" || r.Handle != "" }) {
			t.Fatalf("the list named people: %+v", c)
		}
	}

	nobody := []corpora.Reader{{Kind: corpora.Person, Name: "@nobody-here"}}
	if _, err := f.p.UpdateCorpus(owner, "hr", CorpusChange{Readers: &nobody}); !errors.Is(err, corpora.ErrInvalid) {
		t.Fatalf("a handle nobody holds = %v", err)
	}

	// A document's owner hands it on by handle.
	view, err := f.p.CorpusGraphAs(f.p.invitationReader("tenant", "ana"), "hr", "")
	if err != nil {
		t.Fatal(err)
	}
	leave := node(t, view, "Leave policy")
	handed, err := f.p.DecideOwner(f.p.invitationReader("tenant", "ana"), leave.ID, OwnerAction{Action: OwnerHandOff, To: "@" + bo.Handle})
	if err != nil || handed.Owner != "bo" {
		t.Fatalf("handed off by handle = %+v, %v", handed, err)
	}

	// The corpus goes to bo by handle, and is kept by bo's subject.
	to := "@" + bo.Handle
	moved, err := f.p.UpdateCorpus(owner, "hr", CorpusChange{Owner: &to})
	if err != nil || moved.Owner != "bo" || moved.OwnerName != "bo" {
		t.Fatalf("handed the corpus by handle = %+v, %v", moved.Corpus, err)
	}
}
