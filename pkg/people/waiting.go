package people

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// People waiting are those who signed in and hold no role in the workspace:
// the identity provider let them in, and nobody has granted them anything
// yet. They are kept apart from the directory, so someone who may do nothing
// takes no handle, cannot be tagged and is offered nowhere a person is. An
// administrator reads them to know whom to grant a role, and they leave the
// list once they sign in holding one.

// waitingNamespace keeps each tenant's people waiting, by subject.
const waitingNamespace = "people.waiting"

// Bounds on the people a workspace keeps waiting.
const (
	// MaxWaiting is the most people a workspace keeps waiting by default
	// (Limits.Waiting, workspace.limits.waiting). Up to the limit everyone
	// stays. At it, a new one takes the place of someone not seen within
	// WaitingFor, who is no longer listed anyway, and only when there is
	// none, of whoever signed in longest ago (Wait).
	MaxWaiting = 50
	// WaitingFor is how long someone stays listed after they last signed in
	// with no role.
	WaitingFor = 30 * 24 * time.Hour
)

// Waiting is someone who signed in holding no role.
type Waiting struct {
	Subject string `json:"subject"`
	// Name is the name they signed in with. Empty when it was none, or an
	// email address.
	Name      string    `json:"name,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
	SeenAt    time.Time `json:"seen_at"`
}

// ShownSubject is the subject as it may be shown: "" when it holds an email
// address, as for a person in the directory.
func (w Waiting) ShownSubject() string { return Person{Subject: w.Subject}.ShownSubject() }

// Wait records that subject signed in, named name, holding no role. A
// sighting within Quiet of the last one that changes nothing writes nothing,
// so it is cheap on every request.
//
// A new person waiting is always listed. With the tenant's waiting limit
// already kept, someone makes room: first whoever has not signed in within
// WaitingFor, who is no longer listed anyway, and only when everyone kept
// is recent, whoever signed in longest ago, which is logged. The newest
// person is the one an admin is most likely about to grant, so refusing
// them would hide exactly the person being let in; whoever made room is
// listed again the next time they sign in.
//
// A new person waiting reads everyone kept: the waiting limit bounds that
// read, so raising it makes each new person waiting read more.
func (s *Store) Wait(tenantName, subject, name string, when time.Time) error {
	if !validSubject(subject) {
		return fmt.Errorf("%w: a subject is one line of at most %d characters", ErrInvalid, MaxSubject)
	}
	name = nameOf(name)
	return state.Retry(func() error {
		c, cancel := ctx()
		defer cancel()
		var cur Waiting
		version, err := s.lookupIn(c, waitingNamespace, tenantName, subject, &cur)
		if err != nil {
			return err
		}
		if version != 0 {
			if name == cur.Name && when.Sub(cur.SeenAt) < Quiet {
				return nil
			}
			cur.Name, cur.SeenAt = cmp.Or(name, cur.Name), when
			if err := s.st.Write(c, waitingNamespace, put(tenantName, subject, cur, version)); err != nil {
				return writeErr(err)
			}
			return nil
		}
		most := s.limitsOf(tenantName).Waiting
		held, err := s.waitingRecords(c, tenantName, most)
		if err != nil {
			return err
		}
		ops := []state.Op{put(tenantName, subject, Waiting{Subject: subject, Name: name, FirstSeen: when, SeenAt: when}, 0)}
		recent := false
		if len(held) >= most {
			oldest := slices.MinFunc(held, func(a, b waitingRecord) int { return a.w.SeenAt.Compare(b.w.SeenAt) })
			recent = when.Sub(oldest.w.SeenAt) <= WaitingFor
			ops = append(ops, state.DeleteAt(tenantName, oldest.w.Subject, oldest.version))
		}
		if err := s.st.Write(c, waitingNamespace, ops...); err != nil {
			return writeErr(err)
		}
		if recent {
			slog.Warn("people: the waiting list is full, so whoever signed in longest ago left it; raise workspace.limits.waiting or grant the people waiting a role",
				"tenant", tenantName, "limit", most)
		}
		return nil
	})
}

// Waiting lists a workspace's people waiting at now, whoever signed in most
// recently first: at most the tenant's waiting limit, each seen within
// WaitingFor, leaving out anyone the directory has seen holding a role
// since. It reads everyone kept, as the order is by when each last signed
// in.
func (s *Store) Waiting(tenantName string, now time.Time) ([]Waiting, error) {
	c, cancel := ctx()
	defer cancel()
	held, err := s.waitingRecords(c, tenantName, s.limitsOf(tenantName).Waiting)
	if err != nil {
		return nil, err
	}
	out := make([]Waiting, 0, len(held))
	subjects := make([]string, 0, len(held))
	for _, r := range held {
		if now.Sub(r.w.SeenAt) <= WaitingFor {
			out = append(out, r.w)
			subjects = append(subjects, r.w.Subject)
		}
	}
	// Someone granted a role since is in the directory, seen holding it
	// after they last signed in with none.
	recs, err := state.LookupMany(c, s.st, namespace, tenantName, subjects)
	if err != nil {
		return nil, fmt.Errorf("people: read: %w", err)
	}
	admitted := map[string]time.Time{}
	for _, r := range recs {
		p, err := checked(r.Key, r.Value)
		if err != nil {
			return nil, err
		}
		if len(p.Roles) > 0 && !p.SeenAt.IsZero() {
			admitted[p.Subject] = p.SeenAt
		}
	}
	out = slices.DeleteFunc(out, func(w Waiting) bool {
		at, ok := admitted[w.Subject]
		return ok && !at.Before(w.SeenAt)
	})
	slices.SortFunc(out, func(a, b Waiting) int {
		return cmp.Or(b.SeenAt.Compare(a.SeenAt), cmp.Compare(waitingKey(a.Subject), waitingKey(b.Subject)))
	})
	return out, nil
}

// WaitingPage is one page of Waiting: at most limit people (at most
// MaxPage, which is also the page when it is zero), starting after the
// cursor before, "" for the first page. next is the cursor of the page
// after it, "" when there is none, and total is how many are waiting in
// all. A cursor holds when the person it ends on last signed in and a hash
// of their subject, never the subject, which may be an address. A cursor
// that is not one is ErrInvalid.
func (s *Store) WaitingPage(tenantName string, now time.Time, limit int, before string) (page []Waiting, next string, total int, err error) {
	if limit <= 0 || limit > MaxPage {
		limit = MaxPage
	}
	var at time.Time
	var key string
	if before != "" {
		if at, key, err = readWaitingCursor(before); err != nil {
			return nil, "", 0, err
		}
	}
	all, err := s.Waiting(tenantName, now)
	if err != nil {
		return nil, "", 0, err
	}
	start := 0
	if before != "" {
		// The first person after the cursor in the list's order: signed in
		// earlier, or at the same time with a later key.
		start, _ = slices.BinarySearchFunc(all, struct{}{}, func(w Waiting, _ struct{}) int {
			if c := at.Compare(w.SeenAt); c != 0 {
				return c
			}
			if waitingKey(w.Subject) <= key {
				return -1
			}
			return 1
		})
	}
	end := min(start+limit, len(all))
	page = all[start:end]
	if end < len(all) {
		last := page[len(page)-1]
		next = waitingCursor(last.SeenAt, waitingKey(last.Subject))
	}
	return page, next, len(all), nil
}

// waitingKey orders people waiting who last signed in at one time, and
// stands for one in a cursor: a hash of the subject.
func waitingKey(subject string) string {
	sum := sha256.Sum256([]byte(subject))
	return hex.EncodeToString(sum[:8])
}

func waitingCursor(at time.Time, key string) string {
	return strconv.FormatInt(at.UnixNano(), 10) + "." + key
}

func readWaitingCursor(cursor string) (time.Time, string, error) {
	nanos, key, ok := strings.Cut(cursor, ".")
	n, err := strconv.ParseInt(nanos, 10, 64)
	if _, hexErr := hex.DecodeString(key); !ok || err != nil || len(key) != 16 || hexErr != nil {
		return time.Time{}, "", fmt.Errorf("%w: that is not a cursor this list gave", ErrInvalid)
	}
	return time.Unix(0, n).UTC(), key, nil
}

// waitingRecord is a person waiting as kept, with the version they were
// read at.
type waitingRecord struct {
	w       Waiting
	version int64
}

// waitingRecords reads every person a tenant keeps waiting, a page at a
// time: at most most, and as many again as writes in flight may add, since
// two new people waiting at once may both find room.
func (s *Store) waitingRecords(c context.Context, tenantName string, most int) ([]waitingRecord, error) {
	var out []waitingRecord
	after := ""
	for len(out) < 2*most {
		recs, next, err := s.st.List(c, waitingNamespace, tenantName, state.Query{After: after, Limit: min(2*most-len(out), state.MaxList)})
		if err != nil {
			return nil, fmt.Errorf("people: read: %w", err)
		}
		for _, r := range recs {
			var w Waiting
			if err := json.Unmarshal(r.Value, &w); err != nil || w.Subject != r.Key {
				return nil, errors.Join(ErrInvalid, fmt.Errorf("people: %q is not someone waiting", r.Key))
			}
			out = append(out, waitingRecord{w: w, version: r.Version})
		}
		if next == "" {
			break
		}
		after = next
	}
	return out, nil
}

// lookupIn is lookup in another namespace.
func (s *Store) lookupIn(c context.Context, ns, tenantName, key string, v any) (int64, error) {
	r, err := s.st.Lookup(c, ns, tenantName, key)
	if errors.Is(err, state.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := json.Unmarshal(r.Value, v); err != nil {
		return 0, fmt.Errorf("people: %q: %w", key, err)
	}
	return r.Version, nil
}

// askedNamespace keeps, per tenant, when each person last asked the
// workspace's admins for help, by subject.
const askedNamespace = "people.asked"

// LastAdminAsk returns the last successful request, or zero when none was recorded.
func (s *Store) LastAdminAsk(tenant, subject string) (time.Time, error) {
	if !validSubject(subject) {
		return time.Time{}, fmt.Errorf("%w: a subject is one line of at most %d characters", ErrInvalid, MaxSubject)
	}
	c, cancel := ctx()
	defer cancel()
	var at time.Time
	_, err := s.lookupIn(c, askedNamespace, tenant, subject, &at)
	return at, err
}

// AskAdmins records that subject asks the workspace's admins for help at
// when, unless they asked within every. It returns when the ask that stands
// was made, when or their earlier one, and whether this one is new.
func (s *Store) AskAdmins(tenantName, subject string, when time.Time, every time.Duration) (time.Time, bool, error) {
	if !validSubject(subject) {
		return time.Time{}, false, fmt.Errorf("%w: a subject is one line of at most %d characters", ErrInvalid, MaxSubject)
	}
	var at time.Time
	var fresh bool
	err := state.Retry(func() error {
		c, cancel := ctx()
		defer cancel()
		var last time.Time
		version, err := s.lookupIn(c, askedNamespace, tenantName, subject, &last)
		if err != nil {
			return err
		}
		if version != 0 && !when.Before(last) && when.Sub(last) < every {
			at, fresh = last, false
			return nil
		}
		if err := s.st.Write(c, askedNamespace, put(tenantName, subject, when, version)); err != nil {
			return writeErr(err)
		}
		at, fresh = when, true
		return nil
	})
	return at, fresh, err
}
