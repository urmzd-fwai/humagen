package notifications

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// The email worker is driven by who has email to send, not by every
// person it may send to. Beside each person's rows, the email namespace
// keeps:
//
//	~due/<subject>     when a person next has email work: a pending delivery
//	                   to send or retry, a digest or quiet hours ending, or
//	                   an inbox change that may be theirs
//	~claim/<subject>   which process is working on a person, until when
//
// A subject is in base64, as in a person's own keys, and "~" is outside
// that alphabet, so these keys never fall under a person's prefix. Retain
// leaves them alone.
const (
	duePrefix   = "~due/"
	claimPrefix = "~claim/"
	// MaxDue is the most people one Due read returns.
	MaxDue = 5000
	// RetryEvery is how long after a relay refused a person's email it is
	// tried again.
	RetryEvery = time.Minute
)

func dueKey(subject string) string {
	return duePrefix + base64.RawURLEncoding.EncodeToString([]byte(subject))
}

func claimKey(subject string) string {
	return claimPrefix + base64.RawURLEncoding.EncodeToString([]byte(subject))
}

// dueRec is a "~due/" record.
type dueRec struct {
	Subject string    `json:"subject"`
	At      time.Time `json:"at"`
}

// claimRec is a "~claim/" record.
type claimRec struct {
	Subject string    `json:"subject"`
	Owner   string    `json:"owner"`
	Until   time.Time `json:"until"`
}

// internal reports whether a key is one of the worker's own records, not a
// person's.
func internal(key string) bool { return strings.HasPrefix(key, "~") }

// Wake says each of the people has email work from at on: their due time
// becomes at unless it is earlier already. The email worker calls it for
// the people an inbox change may concern.
func (s *Store) Wake(tenant string, subjects []string, at time.Time) error {
	if s.namespace != emailNamespace || tenant == "" || at.IsZero() {
		return ErrInvalid
	}
	slices.Sort(subjects)
	subjects = slices.Compact(subjects)
	for chunk := range slices.Chunk(subjects, state.MaxList) {
		err := state.Retry(func() error {
			keys := make([]string, 0, len(chunk))
			for _, subject := range chunk {
				if subject == "" || len(subject) > 512 {
					return ErrInvalid
				}
				keys = append(keys, dueKey(subject))
			}
			c, cancel := ctx()
			recs, err := state.LookupMany(c, s.st, s.namespace, tenant, keys)
			cancel()
			if err != nil {
				return err
			}
			have := map[string]state.Record{}
			for _, r := range recs {
				have[r.Key] = r
			}
			ops := []state.Op{}
			for _, subject := range chunk {
				key := dueKey(subject)
				raw, _ := json.Marshal(dueRec{Subject: subject, At: at.UTC()})
				r, ok := have[key]
				if !ok {
					ops = append(ops, state.Create(tenant, key, raw))
					continue
				}
				var d dueRec
				if json.Unmarshal(r.Value, &d) == nil && !d.At.After(at) {
					continue
				}
				ops = append(ops, state.PutAt(tenant, key, raw, r.Version))
			}
			return s.write(tenant, ops)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Due returns the people whose email work is due at now, at most MaxDue,
// earliest first. It reads the due records alone, never a person's rows.
func (s *Store) Due(tenant string, now time.Time) ([]string, error) {
	if s.namespace != emailNamespace || tenant == "" {
		return nil, ErrInvalid
	}
	type due struct {
		subject string
		at      time.Time
	}
	var out []due
	after := ""
	for len(out) < MaxDue {
		c, cancel := ctx()
		recs, next, err := s.st.List(c, s.namespace, tenant, state.Query{Prefix: duePrefix, After: after, Limit: state.MaxList})
		cancel()
		if err != nil {
			return nil, err
		}
		for _, r := range recs {
			var d dueRec
			if err := json.Unmarshal(r.Value, &d); err != nil || r.Key != dueKey(d.Subject) {
				return nil, ErrInvalid
			}
			if !d.At.After(now) {
				out = append(out, due{d.Subject, d.At})
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	slices.SortFunc(out, func(a, b due) int {
		if n := a.at.Compare(b.at); n != 0 {
			return n
		}
		return strings.Compare(a.subject, b.subject)
	})
	subjects := make([]string, 0, min(len(out), MaxDue))
	for i, d := range out {
		if i == MaxDue {
			break
		}
		subjects = append(subjects, d.subject)
	}
	return subjects, nil
}

// Claim takes a person for one process until now plus ttl, so two
// processes never work on one person at once: a leader that has just
// handed over and the one that took over. It reports false when another
// owner holds an unexpired claim.
func (s *Store) Claim(tenant, subject, owner string, now time.Time, ttl time.Duration) (bool, error) {
	if s.namespace != emailNamespace || tenant == "" || subject == "" || owner == "" || ttl <= 0 {
		return false, ErrInvalid
	}
	claimed := false
	err := state.Retry(func() error {
		claimed = false
		c, cancel := ctx()
		r, err := s.st.Lookup(c, s.namespace, tenant, claimKey(subject))
		cancel()
		raw, _ := json.Marshal(claimRec{Subject: subject, Owner: owner, Until: now.Add(ttl).UTC()})
		var op state.Op
		switch {
		case errors.Is(err, state.ErrNotFound):
			op = state.Create(tenant, claimKey(subject), raw)
		case err != nil:
			return err
		default:
			var held claimRec
			if json.Unmarshal(r.Value, &held) == nil && held.Owner != owner && now.Before(held.Until) {
				return nil
			}
			op = state.PutAt(tenant, claimKey(subject), raw, r.Version)
		}
		if err := s.write(tenant, []state.Op{op}); err != nil {
			return err
		}
		claimed = true
		return nil
	})
	return claimed, err
}

// Release ends an owner's claim on a person and sets their due time from
// their rows as they now stand, in one write: the earliest a pending row
// needs the worker again, or none. A delivery formed but not acknowledged,
// as a relay that failed leaves it, is due RetryEvery later. With forget, the due
// time goes whatever the rows hold: the person may not be sent email now.
func (s *Store) Release(tenant, subject, owner string, now time.Time, forget bool) error {
	if s.namespace != emailNamespace || tenant == "" || subject == "" || owner == "" {
		return ErrInvalid
	}
	return state.Retry(func() error {
		read, err := s.read(tenant, subject)
		if err != nil {
			return err
		}
		c, cancel := ctx()
		recs, err := state.LookupMany(c, s.st, s.namespace, tenant, []string{dueKey(subject), claimKey(subject)})
		cancel()
		if err != nil {
			return err
		}
		ops := []state.Op{}
		var dueAt time.Time
		if !forget {
			dueAt = nextDue(read, now)
		}
		dueVersion := int64(0)
		for _, r := range recs {
			switch r.Key {
			case dueKey(subject):
				dueVersion = r.Version
			case claimKey(subject):
				var held claimRec
				if json.Unmarshal(r.Value, &held) == nil && held.Owner == owner {
					ops = append(ops, state.DeleteAt(tenant, r.Key, r.Version))
				}
			}
		}
		switch {
		case dueAt.IsZero() && dueVersion != 0:
			ops = append(ops, state.DeleteAt(tenant, dueKey(subject), dueVersion))
		case !dueAt.IsZero():
			raw, _ := json.Marshal(dueRec{Subject: subject, At: dueAt.UTC()})
			if dueVersion == 0 {
				ops = append(ops, state.Create(tenant, dueKey(subject), raw))
			} else {
				ops = append(ops, state.PutAt(tenant, dueKey(subject), raw, dueVersion))
			}
		}
		if len(ops) == 0 {
			return nil
		}
		c, cancel = ctx()
		defer cancel()
		return s.st.Write(c, s.namespace, ops...)
	})
}

// nextDue is when a person's rows next need the worker: the earliest due
// time of a pending row, a minute on for a delivery formed and not
// acknowledged, or zero when nothing is pending.
func nextDue(read person, now time.Time) time.Time {
	var at time.Time
	for _, r := range read.rows {
		if r.Suppressed || r.Acknowledged {
			continue
		}
		next := r.Due
		switch {
		case !r.DeliveredAt.IsZero():
			next = now.Add(RetryEvery)
		case next.IsZero() || next.Before(now):
			next = now
		}
		if at.IsZero() || next.Before(at) {
			at = next
		}
	}
	return at
}
