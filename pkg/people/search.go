package people

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/transform"

	"github.com/urmzd/humagen/pkg/state"
)

// A search reads the directory by key, never person by person. Beside each
// person and their handle, the directory keeps one key for each place a word
// starts in their name and in their handle, lower case with accents folded:
//
//	\x1fs:<text>\x1f<handle>   empty: the person who goes by handle is found
//	                           by any search that <text> starts with
//
// Dana Scully, @dana-scully, has "dana scully", "scully", "dana-scully" and
// "scully" again (once). A search for "scu" reads the keys from
// \x1fs:scu up, one page, and then the people they name, by handle, in one
// read. The keys are written with the person, in the same write, and those a
// name or handle no longer has are deleted then; a release before them wrote
// none, so Open writes them once for everyone (searchIndex), and every write
// of a person writes theirs again.
//
// A key is a lead, not the truth: a person is answered only when their record
// still has that text, and only at the first of their keys a search starts,
// so a person is answered once, in key order, across pages.
const (
	bySearch = index + "s:"
	// searchable marks, in the tenant "", that every tenant's people have
	// their search keys.
	searchable = "searchable:v1"
	// maxWords bounds the keys one name, and one handle, gives a person.
	maxWords = 8
	// maxSearchScan bounds the keys one page of a search reads. A page that
	// reaches it ends early, with a cursor to go on from.
	maxSearchScan = 4 * MaxPage
)

// cursorMark starts a search's cursor, which no handle starts with.
const cursorMark = "~"

// folded is text as a search compares it: lower case, accents folded, each
// run of space one space, and no space at either end. A leading "@" is left
// out, as a tag is typed.
func folded(s string) string {
	if f, _, err := transform.String(fold(), s); err == nil {
		s = f
	}
	s = strings.TrimLeft(strings.TrimSpace(s), "@")
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// starts is s from each place a word starts in it, at most maxWords: a
// letter or a digit after anything else.
func starts(s string) []string {
	var out []string
	prev := false
	for i, r := range s {
		word := unicode.IsLetter(r) || unicode.IsNumber(r)
		if word && !prev {
			out = append(out, s[i:])
			if len(out) == maxWords {
				break
			}
		}
		prev = word
	}
	return out
}

// texts are what a person is found by: their name and their handle from each
// place a word starts, once each, sorted.
func texts(p Person) []string {
	out := append(starts(folded(p.Name)), starts(p.Handle)...)
	slices.Sort(out)
	return slices.Compact(out)
}

func searchKey(text, handle string) string { return bySearch + text + index + handle }

// first is the first of a person's texts that a search starts, "" when none
// does: the key they are answered at.
func first(p Person, needle string) string {
	for _, t := range texts(p) {
		if strings.HasPrefix(t, needle) {
			return t
		}
	}
	return ""
}

// searchOps writes a person's search keys, and deletes those of was that
// they no longer have. A nil was is a new person.
func searchOps(tenant string, was *Person, now Person) []state.Op {
	keep := map[string]bool{}
	var ops []state.Op
	for _, t := range texts(now) {
		k := searchKey(t, now.Handle)
		keep[k] = true
		ops = append(ops, state.Put(tenant, k, nil))
	}
	if was != nil {
		for _, t := range texts(*was) {
			if k := searchKey(t, was.Handle); !keep[k] {
				ops = append(ops, state.Delete(tenant, k))
			}
		}
	}
	return ops
}

// searchIndex writes every tenant's search keys from its people, once. Two
// processes that do it at the same time write the same keys. A person
// changed meanwhile by a process that writes keys keeps theirs; a key left
// for text they no longer have is never answered (first).
func (s *Store) searchIndex() error {
	c, cancel := ctx()
	defer cancel()
	if _, err := s.st.Lookup(c, namespace, "", searchable); err == nil {
		return nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return err
	}
	recs, err := s.st.Load(c, namespace)
	if err != nil {
		return err
	}
	var ops []state.Op
	flush := func() error {
		if len(ops) == 0 {
			return nil
		}
		err := s.st.Write(c, namespace, ops...)
		ops = ops[:0]
		return err
	}
	tenant := ""
	for _, r := range recs {
		if r.Tenant == "" || strings.HasPrefix(r.Key, index) {
			continue
		}
		p, err := checked(r.Key, r.Value)
		if err != nil {
			// Not a person: it is found by nothing, as before.
			continue
		}
		more := searchOps(r.Tenant, nil, p)
		// A write names one tenant and holds at most a page of ops.
		if r.Tenant != tenant || len(ops)+len(more) > state.MaxList {
			if err := flush(); err != nil {
				return err
			}
			tenant = r.Tenant
		}
		ops = append(ops, more...)
	}
	if err := flush(); err != nil {
		return err
	}
	return s.st.Write(c, namespace, state.Put("", searchable, []byte("true")))
}

// searchCursor is the cursor of a search page that ended at key.
func searchCursor(key string) string {
	return cursorMark + base64.RawURLEncoding.EncodeToString([]byte(strings.TrimPrefix(key, bySearch)))
}

// searchAfter is the key a search's cursor goes on after, refused unless it
// is one this search gave.
func searchAfter(cursor, needle string) (string, error) {
	invalid := fmt.Errorf("%w: that is not a cursor this search gave", ErrInvalid)
	raw, ok := strings.CutPrefix(cursor, cursorMark)
	if !ok {
		return "", invalid
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || !utf8.Valid(b) {
		return "", invalid
	}
	text, handle, ok := strings.Cut(string(b), index)
	if !ok || !strings.HasPrefix(text, needle) || !ValidHandle(handle) {
		return "", invalid
	}
	return bySearch + string(b), nil
}

// search returns a page of the people a folded needle finds, by the text
// they are found at and then by handle, and the cursor of the page after it.
// It reads one page of keys and, in one read, the people they name, again
// only when people are found by many of their keys or a key is left from an
// earlier name.
func (s *Store) search(c context.Context, tenantName, needle, before string, limit int) ([]Person, string, error) {
	q := state.Query{Prefix: bySearch + needle}
	if before != "" {
		after, err := searchAfter(before, needle)
		if err != nil {
			return nil, "", err
		}
		q.After = after
	}
	page := []Person{}
	for scanned := 0; scanned < maxSearchScan; {
		// A person is found by about two keys: their name's and their
		// handle's. One more than the page is read, to know whether
		// another follows, and never only a few keys.
		q.Limit = min(max(2*(limit+1-len(page)), 16), maxSearchScan-scanned)
		recs, next, err := s.st.List(c, namespace, tenantName, q)
		if err != nil {
			return nil, "", fmt.Errorf("people: read: %w", err)
		}
		scanned += len(recs)
		keys := make([]string, 0, len(recs))
		for _, r := range recs {
			if _, handle, ok := strings.Cut(strings.TrimPrefix(r.Key, bySearch), index); ok && ValidHandle(handle) {
				keys = append(keys, handleKey(handle))
			}
		}
		found, err := state.LookupMany(c, s.st, namespace, tenantName, keys)
		if err != nil {
			return nil, "", fmt.Errorf("people: read: %w", err)
		}
		byHandle := make(map[string]Person, len(found))
		for _, r := range found {
			var p Person
			if err := json.Unmarshal(r.Value, &p); err != nil {
				return nil, "", fmt.Errorf("people: %q: %w", r.Key, err)
			}
			if handleKey(p.Handle) != r.Key {
				continue
			}
			if p.Roles == nil {
				p.Roles = []string{}
			}
			byHandle[p.Handle] = p
		}
		for _, r := range recs {
			text, handle, _ := strings.Cut(strings.TrimPrefix(r.Key, bySearch), index)
			p, ok := byHandle[handle]
			if !ok || first(p, needle) != text {
				continue
			}
			if len(page) == limit {
				return page, searchCursor(q.After), nil
			}
			page = append(page, p)
			q.After = r.Key
		}
		if next == "" {
			return page, "", nil
		}
		if len(recs) > 0 {
			q.After = recs[len(recs)-1].Key
		}
	}
	return page, searchCursor(q.After), nil
}
