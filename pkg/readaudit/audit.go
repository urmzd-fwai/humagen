// Package readaudit records reads that require project governance.
//
// It reads and writes the database per request (pkg/state, per request): it
// holds nothing in memory, so any number of processes on one database agree,
// and it does not need pkg/state's single-writer lock.
package readaudit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/urmzd/humagen/pkg/state"
)

// namespace is where reads are recorded. The tenant is the shard key; within
// it:
//
//	r:<at>:<unique>  a record, ordered by when the read happened
//	count            how many records the tenant held when an older release
//	                 kept the count in one record, less what retention took
//	                 from it since
//	count:<shard>    the rest of the count, in shards (state.Capacity)
//
// <at> is the instant as a key that sorts in time order, so a window is a
// range of keys, and <unique> is random, so two processes recording at the
// same instant never write one key, and each adds to a shard of the count
// picked at random, so they rarely write one count record either.
const namespace = "read-audit"

const (
	recordPrefix = "r:"
	countKey     = "count"
	// countShards is how many records the count is spread over.
	countShards = 32
	// converted marks, in the tenant "", that records kept before this
	// layout, one per global sequence number, have been moved into it.
	converted = "converted:v1"
	// retainBatch is the most records one retention write removes.
	retainBatch = 1000
)

// DefaultMaxRecords bounds retained records per tenant when Open is given
// no WithMaxRecords: the System document's audit.max_read_records left
// out. At capacity, exceptional reads fail closed.
const DefaultMaxRecords = 100000

// ErrCapacity reports reads the tenant's cap leaves no room to record, with
// none of its records old enough for retention to remove.
var ErrCapacity = errors.New("read audit: capacity reached")

// MaxRows is the most records one List returns.
const MaxRows = 500

// MaxWindow is the longest window one List reads.
const MaxWindow = 31 * 24 * time.Hour

// Record identifies a reader, the place read, the route and the instant.
type Record struct {
	Subject string    `json:"subject"`
	Project string    `json:"project"`
	Thread  string    `json:"thread,omitempty"`
	Route   string    `json:"route"`
	At      time.Time `json:"at"`
}

// Store records reads in a state.Store.
type Store struct {
	st        state.Store
	tenants   *state.Tenants
	max       int
	sharded   bool
	retention func(tenant string) time.Duration
}

// capacity is where a tenant's count is kept.
var capacity = state.Capacity{Base: countKey, Prefix: countKey + ":", Shards: countShards}

// Option configures a Store.
type Option func(*Store)

// WithSharding allows the first sharded write after all readers are upgraded.
func WithSharding(enabled bool) Option { return func(s *Store) { s.sharded = enabled } }

// WithMaxRecords sets how many records a tenant holds, the System
// document's audit.max_read_records. Zero or less leaves DefaultMaxRecords.
func WithMaxRecords(n int) Option {
	return func(s *Store) {
		if n > 0 {
			s.max = n
		}
	}
}

// WithRetention gives how long each tenant's records are kept: its
// workspace's inbox retention, which Retain is called with. Reads that find
// the tenant's log full first remove records older than that, so the cap
// refuses a read only when every record it holds is younger. Without it, a
// full log refuses until Retain makes room.
func WithRetention(fn func(tenant string) time.Duration) Option {
	return func(s *Store) { s.retention = fn }
}

// Open returns a store on st, which may be shared with other processes. A
// nil st keeps records in this process's memory.
//
// Records kept by a release before this layout are moved into it the first
// time any process opens the store; a process that opens it at the same
// time finds them moved.
func Open(st state.Store, opts ...Option) (*Store, error) {
	if st == nil {
		st = state.NewMemory()
	}
	s := &Store{st: st, max: DefaultMaxRecords}
	for _, opt := range opts {
		opt(s)
	}
	if err := s.convert(); err != nil {
		return nil, fmt.Errorf("read audit: convert: %w", err)
	}
	tenants, err := state.OpenTenants(st, namespace)
	if err != nil {
		return nil, fmt.Errorf("read audit: tenants: %w", err)
	}
	s.tenants = tenants
	return s, nil
}

func ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), state.Timeout)
}

// timeKey formats an instant as a key that sorts in time order, the sign
// bit flipped so instants before 1970 sort first.
func timeKey(t time.Time) string {
	return fmt.Sprintf("%020d", uint64(t.UnixNano())^(1<<63))
}

func recordKey(at time.Time, unique string) string {
	return recordPrefix + timeKey(at) + ":" + unique
}

func unique() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func valid(tenant string, r Record) bool {
	return tenant != "" && len(tenant) <= 512 && !strings.ContainsRune(tenant, 0) &&
		r.Subject != "" && r.Route != "" && !r.At.IsZero() &&
		len(r.Subject) <= 512 && len(r.Project) <= 256 && len(r.Thread) <= 256 && len(r.Route) <= 512 &&
		utf8.ValidString(tenant) && utf8.ValidString(r.Subject) && utf8.ValidString(r.Project) &&
		utf8.ValidString(r.Thread) && utf8.ValidString(r.Route)
}

// convert moves records kept under a global sequence number into the layout
// by time. Each record moves in one write conditional on its old key, so a
// record two processes move at once is moved once.
func (s *Store) convert() error {
	c, cancel := ctx()
	_, err := s.st.Lookup(c, namespace, "", converted)
	cancel()
	if err == nil {
		return nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return err
	}
	c, cancel = ctx()
	recs, err := s.st.Load(c, namespace)
	cancel()
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if rec.Tenant == "" || strings.HasPrefix(rec.Key, recordPrefix) || strings.HasPrefix(rec.Key, countKey) {
			continue
		}
		var r Record
		if err := json.Unmarshal(rec.Value, &r); err != nil {
			return fmt.Errorf("%q/%q: %w", rec.Tenant, rec.Key, err)
		}
		if !valid(rec.Tenant, r) {
			return fmt.Errorf("%q/%q: invalid retained record", rec.Tenant, rec.Key)
		}
		c, cancel := ctx()
		err := s.st.Write(c, namespace,
			state.DeleteAt(rec.Tenant, rec.Key, rec.Version),
			state.Create(rec.Tenant, recordKey(r.At, "s"+rec.Key), rec.Value))
		cancel()
		if err != nil && !errors.Is(err, state.ErrConflict) {
			return err
		}
	}
	c, cancel = ctx()
	defer cancel()
	err = s.st.Write(c, namespace, state.Create("", converted, []byte("1")))
	if err != nil && !errors.Is(err, state.ErrConflict) {
		return err
	}
	return nil
}

// count reads how many records a tenant holds. When no count is kept yet
// it counts the records, reading at most the cap and one more, and the next
// write keeps what it found.
func (s *Store) count(tenant string) (state.Count, error) {
	c, cancel := ctx()
	n, err := capacity.Read(c, s.st, namespace, tenant)
	if !s.sharded {
		n = n.Compatible()
	}
	cancel()
	if err != nil || n.Kept {
		return n, err
	}
	held := 0
	after := ""
	for {
		c, cancel := ctx()
		recs, next, err := s.st.List(c, namespace, tenant, state.Query{Prefix: recordPrefix, After: after, Limit: state.MaxList})
		cancel()
		if err != nil {
			return state.Count{}, err
		}
		held += len(recs)
		if next == "" || held > s.max {
			return n.Counted(held), nil
		}
		after = next
	}
}

// Add writes before permitting the read. Invalid or unrecordable reads fail closed.
func (s *Store) Add(tenant string, r Record) error { return s.AddAll(tenant, []Record{r}) }

// AddAll writes the records of the reads one response shows, together: all
// of them and the tenant's count in one write, which the store applies
// whole or not at all, on memory and on Postgres (one transaction). When any
// is invalid, when they would take the tenant past its cap, or when the
// write fails, none is written. No records is no write.
//
// Records that would pass the cap first remove records older than the
// tenant's retention (WithRetention), as Retain would, and fail with
// ErrCapacity only when there are none that old to make room.
func (s *Store) AddAll(tenant string, records []Record) error {
	if len(records) == 0 {
		return nil
	}
	values := make([][]byte, len(records))
	var latest time.Time
	for i, r := range records {
		if !valid(tenant, r) {
			return errors.New("read audit: invalid record")
		}
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		values[i] = b
		if r.At.After(latest) {
			latest = r.At
		}
	}
	if err := s.tenants.Mark(tenant); err != nil {
		return err
	}
	return state.Retry(func() error {
		n, err := s.count(tenant)
		if err != nil {
			return err
		}
		ops, ok := n.Add(len(records), s.max)
		if !ok {
			return s.makeRoom(tenant, latest)
		}
		for i, r := range records {
			id, err := unique()
			if err != nil {
				return err
			}
			ops = append(ops, state.Create(tenant, recordKey(r.At, id), values[i]))
		}
		c, cancel := ctx()
		defer cancel()
		return s.st.Write(c, namespace, ops...)
	})
}

// makeRoom is what a write that found the tenant's log full does: it
// removes one batch of records older than the tenant's retention, as of now,
// and returns state.ErrConflict, so the write reads the count again. When
// there are none to remove, or no retention is known, the log is full:
// ErrCapacity.
func (s *Store) makeRoom(tenant string, now time.Time) error {
	if s.retention == nil {
		return ErrCapacity
	}
	removed, err := s.retainStep(tenant, now.Add(-s.retention(tenant)))
	if err != nil {
		return err
	}
	if removed == 0 {
		return ErrCapacity
	}
	return state.ErrConflict
}

// List returns newest first within a window of at most 31 days and at most 500 rows.
func (s *Store) List(tenant string, from, to time.Time, limit int) ([]Record, error) {
	return s.ListVisible(tenant, from, to, limit, nil)
}

// ListVisible applies confinement before selecting the bounded newest rows.
// It pages the window from its newest record down, so it reads no more than
// the tenant holds, which MaxRecords bounds.
func (s *Store) ListVisible(tenant string, from, to time.Time, limit int, visible func(Record) bool) ([]Record, error) {
	out := []Record{}
	if !from.Before(to) || to.Sub(from) > MaxWindow {
		return out, nil
	}
	limit = min(max(limit, 1), MaxRows)
	floor := recordPrefix + timeKey(from)
	after := recordPrefix + timeKey(to)
	for {
		c, cancel := ctx()
		recs, next, err := s.st.List(c, namespace, tenant, state.Query{Prefix: recordPrefix, After: after, Limit: state.MaxList, Desc: true})
		cancel()
		if err != nil {
			return nil, err
		}
		for _, rec := range recs {
			if rec.Key < floor {
				return out, nil
			}
			var r Record
			if err := json.Unmarshal(rec.Value, &r); err != nil {
				return nil, fmt.Errorf("read audit: %q: %w", rec.Key, err)
			}
			if visible != nil && !visible(r) {
				continue
			}
			out = append(out, r)
			if len(out) == limit {
				return out, nil
			}
		}
		if next == "" {
			return out, nil
		}
		after = next
	}
}

// Retain removes records from before cut, oldest first, in bounded writes.
// Each write removes its records at the versions read and lowers the count
// with them, so two processes retaining at once remove each record once.
func (s *Store) Retain(tenant string, cut time.Time) error {
	for {
		var removed int
		err := state.Retry(func() error {
			var err error
			removed, err = s.retainStep(tenant, cut)
			return err
		})
		if err != nil || removed == 0 {
			return err
		}
	}
}

// retainStep removes, in one write, up to retainBatch of the tenant's oldest
// records from before cut, and returns how many. A record another process
// removed meanwhile fails the write with state.ErrConflict.
func (s *Store) retainStep(tenant string, cut time.Time) (int, error) {
	end := recordPrefix + timeKey(cut)
	c, cancel := ctx()
	recs, _, err := s.st.List(c, namespace, tenant, state.Query{Prefix: recordPrefix, Limit: retainBatch})
	cancel()
	if err != nil {
		return 0, err
	}
	var ops []state.Op
	for _, rec := range recs {
		if rec.Key >= end {
			break
		}
		ops = append(ops, state.DeleteAt(tenant, rec.Key, rec.Version))
	}
	if len(ops) == 0 {
		return 0, nil
	}
	n, err := s.count(tenant)
	if err != nil {
		return 0, err
	}
	removed := len(ops)
	ops = append(ops, n.Remove(removed, s.max)...)
	c, cancel = ctx()
	defer cancel()
	if err := s.st.Write(c, namespace, ops...); err != nil {
		return 0, err
	}
	return removed, nil
}

// Held reports how many records a tenant holds and its cap, for an
// operator told the log is nearly full.
func (s *Store) Held(tenant string) (held, limit int, err error) {
	n, err := s.count(tenant)
	return n.Total, s.max, err
}

// EachTenant calls fn for every workspace that has recorded a read, a page
// at a time.
func (s *Store) EachTenant(fn func(tenant string) error) error { return s.tenants.Each(fn) }
