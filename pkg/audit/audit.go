// Package audit keeps bounded, durable attempts and their observed outcomes.
//
// It reads and writes the database per request (pkg/state, per request): it
// holds nothing in memory, so any number of processes on one database agree,
// and it does not need pkg/state's single-writer lock.
package audit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/urmzd/humagen/pkg/state"
)

const (
	// DefaultMaxRecords is how many records a tenant holds when Open is
	// given no WithMaxRecords: the System document's audit.max_records
	// left out.
	DefaultMaxRecords = 100000
	MaxRows           = 500
	MaxWindow         = 31 * 24 * time.Hour
)

// namespace is where attempts are kept. The tenant is the shard key; within
// it:
//
//	<id>             a record, by its ID (a_<random>, or a<seq> from an
//	                 older release)
//	t:<at>:<id>      the same record, ordered by when it was attempted, which
//	                 a window and retention page
//	!n               how many records the tenant held when an older release
//	                 kept the count in one record, less what retention took
//	                 from it since
//	!n:<shard>       the rest of the count, in shards (state.Capacity)
//	!next            a counter an older release kept; no longer written
//
// <at> is the instant as a key that sorts in time order. A record and its
// copy under t: change in one write, so they always agree. IDs are random,
// so two processes beginning at the same instant never write one key, and
// each adds to a shard of the count picked at random, so they rarely write
// one count record either.
const (
	namespace   = "audit"
	indexPrefix = "t:"
	countKey    = "!n"
	// countShards is how many records the count is spread over.
	countShards = 32
	// converted marks, in the tenant "", that records kept before the
	// index existed have their copy under t:.
	converted = "converted:v1"
	// retainBatch is the most records one retention write removes.
	retainBatch = 500
)

var (
	ErrInvalid  = errors.New("audit: invalid")
	ErrNotFound = errors.New("audit: not found")
	ErrConflict = errors.New("audit: already completed")
	ErrCapacity = errors.New("audit: retention capacity reached")
)

type Outcome string

const (
	Pending   Outcome = "pending"
	Succeeded Outcome = "succeeded"
	Failed    Outcome = "failed"
)

// Change contains only an explicit safe snapshot, never a request body.
// Subject scopes a personal record; Actor is always supplied separately.
// Scope is workspace, project, personal or agent. An omitted scope is inferred
// from Subject, Agent and Project, in that order, else workspace.
type Change struct {
	Route    string            `json:"route,omitempty"`
	Rule     string            `json:"rule,omitempty"`
	Action   string            `json:"action"`
	Resource string            `json:"resource"`
	ID       string            `json:"resource_id"`
	Scope    string            `json:"scope"`
	Project  string            `json:"project,omitempty"`
	Thread   string            `json:"thread,omitempty"`
	Subject  string            `json:"subject,omitempty"`
	Agent    string            `json:"agent,omitempty"`
	Before   map[string]string `json:"before,omitempty"`
	After    map[string]string `json:"after,omitempty"`
}

// Record is an attempt and what the writer could durably observe afterward.
// Pending includes a process lost between a domain commit and Finish. It never
// asserts that the change succeeded or failed.
type Record struct {
	Change
	ID         string    `json:"id"`
	Actor      string    `json:"actor"`
	At         time.Time `json:"at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	Outcome    Outcome   `json:"outcome"`
}

// Attempt identifies a pending record without retaining credential material.
type Attempt struct {
	ID string `json:"id"`
}
type Query struct {
	Actor    string
	Resource string
	From, To time.Time
	Limit    int
}

// Store keeps audit records in a state.Store.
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
// document's audit.max_records. Zero or less leaves DefaultMaxRecords.
func WithMaxRecords(n int) Option {
	return func(s *Store) {
		if n > 0 {
			s.max = n
		}
	}
}

// WithRetention gives how long each tenant's records are kept: its
// workspace's inbox retention, which Retain is called with. A Begin that
// finds the tenant's log full first removes records older than that, so the
// cap refuses a change only when every record it holds is younger. Without
// it, a full log refuses until Retain makes room.
func WithRetention(fn func(tenant string) time.Duration) Option {
	return func(s *Store) { s.retention = fn }
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
var opaqueIDPattern = regexp.MustCompile(`^a_[0-9a-f]{32}$`)
var secrets = regexp.MustCompile(`(?i)(bearer\s+[^\s]+|(?:sk-ant-|sk-|ghp_|gho_|github_pat_|xox[baprs]-)[a-z0-9_-]{8,}|(?:[?&](?:token|api_key|key|secret|password)=)[^&\s]+|://[^\s/@:]+:[^\s/@]+@)`)

func safeFields(fields map[string]string) (map[string]string, error) {
	if len(fields) > 32 {
		return nil, ErrInvalid
	}
	if fields == nil {
		return nil, nil
	}
	out := make(map[string]string, len(fields))
	for key, value := range fields {
		if key == "" || len(key) > 64 || !utf8.ValidString(key) || !utf8.ValidString(value) || strings.ContainsRune(key+value, 0) {
			return nil, ErrInvalid
		}
		sensitive := false
		for _, word := range []string{"password", "secret", "token", "credential", "api_key", "private_key", "authorization"} {
			sensitive = sensitive || strings.Contains(strings.ToLower(key), word)
		}
		if sensitive {
			out[key] = "[redacted]"
			continue
		}
		value = secrets.ReplaceAllString(value, "[redacted]")
		if text := []rune(value); len(text) > 500 {
			value = string(text[:500]) + "..."
		}
		out[key] = value
	}
	raw, _ := json.Marshal(out)
	if len(raw) > 8192 {
		return nil, ErrInvalid
	}
	return out, nil
}
func clean(change Change) (Change, error) {
	if !namePattern.MatchString(change.Action) || !namePattern.MatchString(change.Resource) || change.ID == "" {
		return Change{}, ErrInvalid
	}
	for _, value := range []string{change.ID, change.Project, change.Thread, change.Subject, change.Agent, change.Route, change.Rule} {
		if len(value) > 512 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return Change{}, ErrInvalid
		}
	}
	if change.Scope == "" {
		switch {
		case change.Subject != "":
			change.Scope = "personal"
		case change.Agent != "":
			change.Scope = "agent"
		case change.Project != "":
			change.Scope = "project"
		default:
			change.Scope = "workspace"
		}
	}
	switch change.Scope {
	case "workspace", "project":
	case "personal":
		if change.Subject == "" {
			return Change{}, ErrInvalid
		}
	case "agent":
		if change.Agent == "" {
			return Change{}, ErrInvalid
		}
	default:
		return Change{}, ErrInvalid
	}
	var err error
	if change.Before, err = safeFields(change.Before); err != nil {
		return Change{}, err
	}
	if change.After, err = safeFields(change.After); err != nil {
		return Change{}, err
	}
	return change, nil
}
func validIdentity(value string) bool {
	return value != "" && len(value) <= 512 && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func clone(r Record) Record { r.Before = maps.Clone(r.Before); r.After = maps.Clone(r.After); return r }

// Open returns a store on st, which may be shared with other processes. A
// nil st keeps records in this process's memory.
//
// Records kept by a release before the index are given their copy under t:
// the first time any process opens the store; a process that opens it at
// the same time finds them done.
func Open(st state.Store, opts ...Option) (*Store, error) {
	if st == nil {
		st = state.NewMemory()
	}
	s := &Store{st: st, max: DefaultMaxRecords}
	for _, opt := range opts {
		opt(s)
	}
	if err := s.convert(); err != nil {
		return nil, err
	}
	tenants, err := state.OpenTenants(st, namespace)
	if err != nil {
		return nil, err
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

func indexKey(r Record) string { return indexPrefix + timeKey(r.At) + ":" + r.ID }

// check holds a stored record to what Begin and Finish write.
func check(tenant, key string, r Record) (Record, error) {
	checked, err := clean(r.Change)
	if err != nil || r.ID != key || !validIdentity(tenant) || !validIdentity(r.Actor) || r.At.IsZero() || (r.Outcome != Pending && r.Outcome != Succeeded && r.Outcome != Failed) || (r.Outcome == Pending && !r.FinishedAt.IsZero()) || (r.Outcome != Pending && (r.FinishedAt.IsZero() || r.FinishedAt.Before(r.At))) {
		return Record{}, ErrInvalid
	}
	if !opaqueIDPattern.MatchString(r.ID) {
		if _, err := strconv.ParseUint(strings.TrimPrefix(r.ID, "a"), 10, 64); err != nil {
			return Record{}, ErrInvalid
		}
	}
	r.Change = checked
	return r, nil
}

// convert gives every record kept before the index its copy under t:. Each
// record is done in one write conditional on the record, so a record two
// processes do at once is done once, and one removed meanwhile gets none.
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
	rows, err := s.st.Load(c, namespace)
	cancel()
	if err != nil {
		return err
	}
	indexed := map[string]bool{}
	for _, row := range rows {
		if row.Tenant != "" && strings.HasPrefix(row.Key, indexPrefix) {
			indexed[row.Tenant+"\x00"+row.Key] = true
		}
	}
	for _, row := range rows {
		if row.Tenant == "" || strings.HasPrefix(row.Key, "!") || strings.HasPrefix(row.Key, indexPrefix) {
			continue
		}
		var r Record
		if err := json.Unmarshal(row.Value, &r); err != nil {
			return err
		}
		if _, err := check(row.Tenant, row.Key, r); err != nil {
			return err
		}
		if indexed[row.Tenant+"\x00"+indexKey(r)] {
			continue
		}
		c, cancel := ctx()
		err := s.st.Write(c, namespace,
			state.PutAt(row.Tenant, row.Key, row.Value, row.Version),
			state.Create(row.Tenant, indexKey(r), row.Value))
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
// it counts the index, reading at most the cap and one more, and the next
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
		recs, next, err := s.st.List(c, namespace, tenant, state.Query{Prefix: indexPrefix, After: after, Limit: state.MaxList})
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

func (s *Store) write(ops ...state.Op) error {
	c, cancel := ctx()
	defer cancel()
	return s.st.Write(c, namespace, ops...)
}

// Begin must succeed before a caller performs its already-authorized mutation.
// When the tenant holds its cap of records, it first removes records older
// than the tenant's retention (WithRetention), as Retain would, and refuses
// with ErrCapacity only when none is that old.
func (s *Store) Begin(tenant, actor string, change Change, at time.Time) (Attempt, error) {
	checked, err := clean(change)
	if err != nil {
		return Attempt{}, err
	}
	if at.IsZero() {
		return Attempt{}, ErrInvalid
	}
	id, err := s.add(tenant, actor, Record{Change: checked, At: at.UTC(), Outcome: Pending})
	if err != nil {
		return Attempt{}, err
	}
	return Attempt{ID: id}, nil
}

// add writes r, given its ID here, with one more in the tenant's count, in
// one write.
func (s *Store) add(tenant, actor string, r Record) (string, error) {
	if !validIdentity(tenant) || !validIdentity(actor) {
		return "", ErrInvalid
	}
	if err := s.tenants.Mark(tenant); err != nil {
		return "", err
	}
	r.Actor = actor
	err := state.Retry(func() error {
		n, err := s.count(tenant)
		if err != nil {
			return err
		}
		ops, ok := n.Add(1, s.max)
		if !ok {
			return s.makeRoom(tenant, r.At)
		}
		// Public IDs must not reveal the number of hidden personal records.
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		r.ID = "a_" + hex.EncodeToString(nonce[:])
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return s.write(append(ops, state.Create(tenant, r.ID, raw), state.Create(tenant, indexKey(r), raw))...)
	})
	if err != nil {
		return "", err
	}
	return r.ID, nil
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

// Finish records an observed result once. A failed write leaves Pending intact.
// Error strings are deliberately not stored: upstream responses can hold secrets.
func (s *Store) Finish(tenant, id string, result error, at time.Time) error {
	if id == "" || strings.HasPrefix(id, "!") || strings.HasPrefix(id, indexPrefix) {
		return ErrNotFound
	}
	next := Succeeded
	if result != nil {
		next = Failed
	}
	return state.Retry(func() error {
		c, cancel := ctx()
		row, err := s.st.Lookup(c, namespace, tenant, id)
		cancel()
		if errors.Is(err, state.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var r Record
		if err := json.Unmarshal(row.Value, &r); err != nil {
			return err
		}
		if r.Outcome != Pending {
			if r.Outcome == next {
				return nil
			}
			return ErrConflict
		}
		if at.IsZero() || at.Before(r.At) {
			return ErrInvalid
		}
		r.Outcome = next
		r.FinishedAt = at.UTC()
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return s.write(state.PutAt(tenant, id, raw, row.Version), state.Put(tenant, indexKey(r), raw))
	})
}

// Record appends an event whose outcome is already known. Use Begin/Finish
// around a mutation when a failure to record the attempt must prevent it.
func (s *Store) Record(tenant, actor string, change Change, at time.Time) error {
	return s.Observed(tenant, actor, change, at, at, nil)
}

// Observed appends something already over, in one write: begun at at, its
// outcome observed at finished, succeeded when result is nil and failed
// otherwise. A summary of many attempts, such as a run's egress to one
// host, is one record that spans from the first to the last. The cap and
// its room are as for Begin.
func (s *Store) Observed(tenant, actor string, change Change, at, finished time.Time, result error) error {
	checked, err := clean(change)
	if err != nil {
		return err
	}
	if at.IsZero() || finished.Before(at) {
		return ErrInvalid
	}
	outcome := Succeeded
	if result != nil {
		outcome = Failed
	}
	_, err = s.add(tenant, actor, Record{Change: checked, At: at.UTC(), FinishedAt: finished.UTC(), Outcome: outcome})
	return err
}

// List filters before choosing the newest rows, so hidden records affect neither
// returned counts nor which visible rows fit in the bounded result. It pages
// the window from its newest record down, so it reads no more than the
// tenant holds, which MaxRecords bounds.
func (s *Store) List(tenant string, q Query, visible func(Record) bool) ([]Record, error) {
	if len(q.Actor) > 512 || !utf8.ValidString(q.Actor) || strings.ContainsRune(q.Actor, 0) || q.Resource != "" && !namePattern.MatchString(q.Resource) {
		return nil, ErrInvalid
	}
	if q.From.IsZero() || !q.From.Before(q.To) || q.To.Sub(q.From) > MaxWindow {
		return nil, ErrInvalid
	}
	limit := min(max(q.Limit, 1), MaxRows)
	if q.Limit == 0 {
		limit = 100
	}
	out := []Record{}
	floor := indexPrefix + timeKey(q.From)
	after := indexPrefix + timeKey(q.To)
	for {
		c, cancel := ctx()
		rows, next, err := s.st.List(c, namespace, tenant, state.Query{Prefix: indexPrefix, After: after, Limit: state.MaxList, Desc: true})
		cancel()
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.Key < floor {
				return out, nil
			}
			var r Record
			if err := json.Unmarshal(row.Value, &r); err != nil {
				return nil, err
			}
			if q.Actor != "" && r.Actor != q.Actor || q.Resource != "" && r.Resource != q.Resource || visible != nil && !visible(clone(r)) {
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

// EachTenant calls fn for every workspace that has recorded an attempt, a
// page at a time.
func (s *Store) EachTenant(fn func(tenant string) error) error { return s.tenants.Each(fn) }

// Retain uses the inbox retention cutoff. Pending attempts expire by their
// start time too; their unknown outcome is never converted into success.
// Each write removes records oldest first, at the versions of their copies
// read, and lowers the count with them, so two processes retaining at once
// remove each record once.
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
// removed or finished meanwhile fails the write with state.ErrConflict.
func (s *Store) retainStep(tenant string, cut time.Time) (int, error) {
	end := indexPrefix + timeKey(cut)
	c, cancel := ctx()
	rows, _, err := s.st.List(c, namespace, tenant, state.Query{Prefix: indexPrefix, Limit: retainBatch})
	cancel()
	if err != nil {
		return 0, err
	}
	var ops []state.Op
	for _, row := range rows {
		if row.Key >= end {
			break
		}
		id := row.Key[strings.LastIndexByte(row.Key, ':')+1:]
		ops = append(ops, state.DeleteAt(tenant, row.Key, row.Version), state.Delete(tenant, id))
	}
	if len(ops) == 0 {
		return 0, nil
	}
	n, err := s.count(tenant)
	if err != nil {
		return 0, err
	}
	removed := len(ops) / 2
	if err := s.write(append(ops, n.Remove(removed, s.max)...)...); err != nil {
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

// RedactedSnapshot adapts a legacy explicit snapshot through the same bounds
// and credential redaction as newly recorded changes.
func RedactedSnapshot(fields map[string]string) (map[string]string, error) { return safeFields(fields) }
