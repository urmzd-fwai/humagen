// Package appstate keeps what a program that calls the API as itself needs
// to recover when it starts again on another server: the Slack app's streams
// left open in Slack, the runs it follows and each code channel's plan
// canvas. The Slack app runs on whichever server holds its lease, so what it
// kept on that server's disk was lost when the lease moved.
//
// A record is the caller's own: it is kept under the tenant and the subject
// of the principal that wrote it, never under anything a request names, so
// one program cannot read or change another's. Records are grouped by a
// scope (the Slack team) and a kind (streams, runs, plans), and each group
// is bounded.
//
// It reads and writes the database per request (pkg/state, per request),
// with the tenant as the shard key, and holds nothing in memory, so any
// number of processes on one database agree.
package appstate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// Bounds on what one program keeps.
const (
	// MaxPerKind is the most records one program keeps of one kind in one
	// scope. It is one page of the store, so a listing is one read.
	MaxPerKind = state.MaxList
	// MaxValue is the most bytes one record's value holds.
	MaxValue = 16 << 10
)

var (
	// ErrInvalid reports a scope, kind, key or value outside the bounds.
	ErrInvalid = errors.New("appstate: invalid")
	// ErrFull reports a new record past MaxPerKind.
	ErrFull = errors.New("appstate: full")
)

// namespace is where records are kept. Within a tenant a record is at
// "<owner>/<scope>/<kind>/<key>", and the count of a group at
// "<owner>/<scope>/<kind>/~count", which no key can be and which sorts
// after every key, so a page of MaxPerKind holds every record.
const namespace = "app-state"

const countKey = "~count"

var (
	scopeRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	kindRE  = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	keyRE   = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

// Record is one kept value.
type Record struct {
	Key string `json:"key"`
	// Value is what the program kept, as it sent it: any JSON value.
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// Group names one program's records of one kind in one scope.
type Group struct {
	// Tenant and Owner come from the caller's principal: its tenant and its
	// subject.
	Tenant, Owner string
	// Scope is what the program serves, such as a Slack team id: letters,
	// digits, "_" and "-", at most 64.
	Scope string
	// Kind is what the records are: lowercase letters, digits and "-", at
	// most 32.
	Kind string
}

func (g Group) check() error {
	switch {
	case g.Tenant == "" || g.Owner == "":
		return fmt.Errorf("%w: a record belongs to a signed-in program", ErrInvalid)
	case !scopeRE.MatchString(g.Scope):
		return fmt.Errorf("%w: a scope is 1 to 64 letters, digits, _ or -", ErrInvalid)
	case !kindRE.MatchString(g.Kind):
		return fmt.Errorf("%w: a kind is 1 to 32 lowercase letters, digits or -", ErrInvalid)
	}
	return nil
}

// prefix is where the group's records are. The owner is a digest of the
// subject, which may hold any character a provider allows.
func (g Group) prefix() string {
	sum := sha256.Sum256([]byte(g.Owner))
	return hex.EncodeToString(sum[:16]) + "/" + g.Scope + "/" + g.Kind + "/"
}

func checkKey(key string) error {
	if !keyRE.MatchString(key) {
		return fmt.Errorf("%w: a key is 1 to 128 letters, digits, ., _, : or -", ErrInvalid)
	}
	return nil
}

// Store keeps records.
type Store struct{ st state.Store }

// Open returns a store on st, which may be shared with other processes. A
// nil st keeps records in this process's memory.
func Open(st state.Store) *Store {
	if st == nil {
		st = state.NewMemory()
	}
	return &Store{st: st}
}

type stored struct {
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// List returns the group's records, by key: at most MaxPerKind.
func (s *Store) List(ctx context.Context, g Group) ([]Record, error) {
	if err := g.check(); err != nil {
		return nil, err
	}
	prefix := g.prefix()
	page, _, err := s.st.List(ctx, namespace, g.Tenant, state.Query{Prefix: prefix, Limit: MaxPerKind})
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(page))
	for _, r := range page {
		key := strings.TrimPrefix(r.Key, prefix)
		if key == countKey {
			continue
		}
		var v stored
		if err := json.Unmarshal(r.Value, &v); err != nil {
			return nil, fmt.Errorf("appstate: read %q: %w", key, err)
		}
		out = append(out, Record{Key: key, Value: v.Value, UpdatedAt: v.UpdatedAt})
	}
	return out, nil
}

// Put keeps a value under a key of the group, in place of the one there.
// A new key past MaxPerKind is ErrFull.
func (s *Store) Put(ctx context.Context, g Group, key string, value json.RawMessage, at time.Time) (Record, error) {
	if err := g.check(); err != nil {
		return Record{}, err
	}
	if err := checkKey(key); err != nil {
		return Record{}, err
	}
	if len(value) == 0 || len(value) > MaxValue || !json.Valid(value) {
		return Record{}, fmt.Errorf("%w: a value is JSON of at most %d bytes", ErrInvalid, MaxValue)
	}
	rec := stored{Value: value, UpdatedAt: at.UTC()}
	raw, err := json.Marshal(rec)
	if err != nil {
		return Record{}, err
	}
	prefix := g.prefix()
	err = state.Retry(func() error {
		old, err := s.st.Lookup(ctx, namespace, g.Tenant, prefix+key)
		switch {
		case err == nil:
			return s.st.Write(ctx, namespace, state.PutAt(g.Tenant, prefix+key, raw, old.Version))
		case !errors.Is(err, state.ErrNotFound):
			return err
		}
		n, version, err := s.count(ctx, g)
		if err != nil {
			return err
		}
		if n >= MaxPerKind {
			return fmt.Errorf("%w: a program keeps at most %d records of a kind", ErrFull, MaxPerKind)
		}
		next, err := countOp(g, n+1, version)
		if err != nil {
			return err
		}
		return s.st.Write(ctx, namespace, state.Create(g.Tenant, prefix+key, raw), next)
	})
	if err != nil {
		return Record{}, err
	}
	return Record{Key: key, Value: value, UpdatedAt: rec.UpdatedAt}, nil
}

// Delete removes a key of the group. Removing a key with no record is not
// an error.
func (s *Store) Delete(ctx context.Context, g Group, key string) error {
	if err := g.check(); err != nil {
		return err
	}
	if err := checkKey(key); err != nil {
		return err
	}
	prefix := g.prefix()
	return state.Retry(func() error {
		old, err := s.st.Lookup(ctx, namespace, g.Tenant, prefix+key)
		if errors.Is(err, state.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		n, version, err := s.count(ctx, g)
		if err != nil {
			return err
		}
		next, err := countOp(g, max(n-1, 0), version)
		if err != nil {
			return err
		}
		return s.st.Write(ctx, namespace, state.DeleteAt(g.Tenant, prefix+key, old.Version), next)
	})
}

// count reads how many records the group holds, and the version of its
// count record: state.Missing when none is kept yet.
func (s *Store) count(ctx context.Context, g Group) (int, int64, error) {
	r, err := s.st.Lookup(ctx, namespace, g.Tenant, g.prefix()+countKey)
	if errors.Is(err, state.ErrNotFound) {
		return 0, state.Missing, nil
	}
	if err != nil {
		return 0, 0, err
	}
	var n int
	if err := json.Unmarshal(r.Value, &n); err != nil {
		return 0, 0, fmt.Errorf("appstate: read the count: %w", err)
	}
	return n, r.Version, nil
}

func countOp(g Group, n int, version int64) (state.Op, error) {
	raw, err := json.Marshal(n)
	if err != nil {
		return state.Op{}, err
	}
	return state.PutAt(g.Tenant, g.prefix()+countKey, raw, version), nil
}
