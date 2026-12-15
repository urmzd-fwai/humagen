package alerts

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// Dismissals.
//
// A person who dismisses a suggestion says its key need not be raised for
// them again. The engine keeps that decision for the key, apart from the
// alert that was dismissed, so dropping old alerts at capacity (MaxAlerts)
// never loses it. Each tenant keeps at most MaxDismissals, and one is dropped
// once it is older than DismissalLife: keeping one more drops the expired
// first, then the oldest. What returns a dismissed key, and when, is the
// platform's to decide; the engine only keeps, reads and forgets them.

const (
	// MaxDismissals is how many dismissals a tenant keeps.
	MaxDismissals = 500
	// DismissalLife is how long a dismissal is kept: 90 days.
	DismissalLife = 90 * 24 * time.Hour
	// maxDismissalKey bounds a dismissed key, in bytes.
	maxDismissalKey = 500

	dismissedPrefix = "dismissed/"
	// dismissalsKey is the record every write of a dismissal changes in
	// turn, so two writes at once cannot both keep the 500th.
	dismissalsKey = "dismissals"
)

// Dismissal is one key a person dismissed: the key, who dismissed it and
// when. It holds no text of the alert.
type Dismissal struct {
	Key string    `json:"key"`
	By  string    `json:"by"`
	At  time.Time `json:"at"`
}

func dismissedKey(key string) string { return dismissedPrefix + hash(key) }

// lives reports whether a dismissal is still kept at now.
func (d Dismissal) lives(now time.Time) bool { return now.Sub(d.At) < DismissalLife }

// KeepDismissal keeps a dismissal for its key, in place of one kept before.
// In the same write it drops the tenant's dismissals that are older than
// DismissalLife at d.At, and the oldest past MaxDismissals.
func (e *Engine) KeepDismissal(tenant string, d Dismissal) error {
	d.Key = strings.TrimSpace(d.Key)
	switch {
	case tenant == "" || d.Key == "" || d.By == "" || d.At.IsZero():
		return fmt.Errorf("%w: a dismissal needs a tenant, a key, who dismissed it and when", ErrInvalid)
	case len(d.Key) > maxDismissalKey:
		return fmt.Errorf("%w: a dismissed key is at most %d bytes", ErrInvalid, maxDismissalKey)
	}
	own := dismissedKey(d.Key)
	return wrap(state.Retry(func() error {
		guard, err := e.kept.Lookup(tenant, dismissalsKey)
		if err != nil && !errors.Is(err, state.ErrNotFound) {
			return err
		}
		items, _, err := e.kept.List(tenant, state.Query{Prefix: dismissedPrefix, Limit: state.MaxList})
		if err != nil {
			return err
		}
		b := e.kept.Batch()
		var ownVersion int64
		var kept []state.Item[stored]
		for _, it := range items {
			switch {
			case it.Key == own:
				ownVersion = it.Version
			case it.Value.Dismissed == nil || !it.Value.Dismissed.lives(d.At):
				b.DeleteAt(tenant, it.Key, it.Version)
			default:
				kept = append(kept, it)
			}
		}
		if over := len(kept) - (MaxDismissals - 1); over > 0 {
			slices.SortFunc(kept, func(x, y state.Item[stored]) int {
				if n := x.Value.Dismissed.At.Compare(y.Value.Dismissed.At); n != 0 {
					return n
				}
				return strings.Compare(x.Key, y.Key)
			})
			for _, it := range kept[:over] {
				b.DeleteAt(tenant, it.Key, it.Version)
			}
		}
		if ownVersion == 0 {
			b.Create(tenant, own, stored{Dismissed: &d})
		} else {
			b.PutAt(tenant, own, stored{Dismissed: &d}, ownVersion)
		}
		if guard.Version == 0 {
			b.Create(tenant, dismissalsKey, stored{Next: 1})
		} else {
			b.PutAt(tenant, dismissalsKey, stored{Next: guard.Value.Next + 1}, guard.Version)
		}
		return b.Commit()
	}))
}

// Dismissal is the dismissal kept for a key, and false when none is: never
// kept, forgotten, or older than DismissalLife at now.
func (e *Engine) Dismissal(tenant, key string, now time.Time) (Dismissal, bool, error) {
	cur, err := e.kept.Lookup(tenant, dismissedKey(strings.TrimSpace(key)))
	switch {
	case errors.Is(err, state.ErrNotFound):
		return Dismissal{}, false, nil
	case err != nil:
		return Dismissal{}, false, fmt.Errorf("alerts: read: %w", err)
	case cur.Value.Dismissed == nil || !cur.Value.Dismissed.lives(now):
		return Dismissal{}, false, nil
	}
	return *cur.Value.Dismissed, true, nil
}

// ForgetDismissal drops the dismissal kept for a key, as Undo does. A key
// with none is no error.
func (e *Engine) ForgetDismissal(tenant, key string) error {
	if tenant == "" {
		return fmt.Errorf("%w: a tenant is required", ErrInvalid)
	}
	return wrap(e.kept.Delete(tenant, dismissedKey(strings.TrimSpace(key))))
}

// DismissalsBy are the dismissals one person kept since a time, of keys
// that start with prefix, newest first: at most MaxDismissals, the most a
// tenant keeps. Those older than DismissalLife at now are left out.
func (e *Engine) DismissalsBy(tenant, by, prefix string, since, now time.Time) ([]Dismissal, error) {
	if tenant == "" || by == "" {
		return nil, fmt.Errorf("%w: a tenant and a person are required", ErrInvalid)
	}
	items, _, err := e.kept.List(tenant, state.Query{Prefix: dismissedPrefix, Limit: state.MaxList})
	if err != nil {
		return nil, fmt.Errorf("alerts: read: %w", err)
	}
	var out []Dismissal
	for _, it := range items {
		d := it.Value.Dismissed
		if d == nil || d.By != by || !strings.HasPrefix(d.Key, prefix) || d.At.Before(since) || !d.lives(now) {
			continue
		}
		out = append(out, *d)
	}
	slices.SortFunc(out, func(x, y Dismissal) int { return y.At.Compare(x.At) })
	return out, nil
}
