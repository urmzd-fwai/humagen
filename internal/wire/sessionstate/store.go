// Package sessionstate persists SDK session identities in Humagen's shared state backend.
package sessionstate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

const namespace = "agent-sessions"

type Store struct {
	state state.Store
	log   *slog.Logger
	// warned holds the keys, by tenant and key ID, whose two sessions this
	// process has logged (Holder): each is logged once.
	warned sync.Map
}

var _ session.Store = (*Store)(nil)

// Option configures a Store.
type Option func(*Store)

// WithLogger sets where the store logs a key that holds two sessions
// (Holder). Nil keeps slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(s *Store) {
		if l != nil {
			s.log = l
		}
	}
}

func New(st state.Store, opts ...Option) *Store {
	if st == nil {
		st = state.NewMemory()
	}
	s := &Store{state: st, log: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
func hash(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:16]) }
func put(tenant, key string, v any, version int64) state.Op {
	raw, _ := json.Marshal(v)
	o := state.Put(tenant, key, raw)
	o.If = version
	return o
}
func (s *Store) Get(ctx context.Context, tenant, id string) (session.Record, error) {
	row, err := s.state.Lookup(ctx, namespace, tenant, "s:"+id)
	if errors.Is(err, state.ErrNotFound) {
		return session.Record{}, session.ErrNotFound
	}
	if err != nil {
		return session.Record{}, err
	}
	var r session.Record
	err = json.Unmarshal(row.Value, &r)
	return r, err
}

// aliasKey is the row that sends a key's id to the session adopted under
// another id (Adopt).
func aliasKey(keyID string) string { return "k:" + keyID }

// ErrAdopted reports a key, or an id, another session holds already, so it
// cannot be adopted.
var ErrAdopted = fmt.Errorf("%w: the session or its key is taken", session.ErrInvalid)

func (s *Store) Open(ctx context.Context, tenant string, o session.Open) (session.Record, error) {
	k := session.Key{Tenant: tenant, Parent: o.Parent, Agent: o.Agent, Label: o.Label}.Normalize()
	if o.Fresh {
		var b [12]byte
		if _, err := rand.Read(b[:]); err != nil {
			return session.Record{}, err
		}
		k.Label = hex.EncodeToString(b[:])
	}
	if err := k.Validate(); err != nil {
		return session.Record{}, err
	}
	// One key is one session, whatever its id: an adopted conversation
	// (Adopt), or a session opened under the key's LegacyID, is opened as
	// it is, never copied under the key's ID.
	if r, found, err := s.Holder(ctx, tenant, k); err != nil {
		return session.Record{}, err
	} else if found {
		return r, nil
	}
	r := session.Record{ID: k.ID(), Key: k, Channel: o.Channel, CreatedAt: time.Now().UTC()}
	if threads.SessionParent(k.Parent) {
		p, err := s.Get(ctx, tenant, k.Parent)
		if err != nil {
			return r, err
		}
		r.Depth = p.Depth + 1
		if r.Depth > 64 {
			return session.Record{}, fmt.Errorf("%w: maximum session depth is 64", session.ErrInvalid)
		}
	}
	if r.Channel == "" {
		r.Channel = "session://" + tenant + "/" + r.ID
	}
	err := s.state.Write(ctx, namespace, put(tenant, "s:"+r.ID, r, state.Missing), put(tenant, "p:"+hash(k.Parent)+":"+r.ID, r, state.Missing), put(tenant, "a:"+hash(k.Agent)+":"+r.ID, r, state.Missing))
	if errors.Is(err, state.ErrConflict) {
		return s.Get(ctx, tenant, r.ID)
	}
	return r, err
}

// Holder is the session that holds key k, and found is false when none
// does. It is the one rule for which session a key names, so Open, Adopt
// and every lookup by key agree:
//
//   - The session under k's ID comes first: the conversation adopted under
//     that ID (Adopt), else the session opened under it.
//   - Only when there is none is k's LegacyID read, the ID a release before
//     2026-12-04 gave the key: the conversation adopted under it, else the
//     session opened under it when that session's key is k. A legacy alias
//     whose conversation's record is gone is ignored.
//
// A key that holds a session under each ID keeps the one under its ID, and
// the legacy one is not read through the key. An Open between 2026-12-04
// and this rule made such pairs. Each is logged once per process, as a
// warning naming both sessions and the key, and Pairs lists them.
//
// Nothing writes under a LegacyID any more, so a legacy row cannot appear
// after this read: Open reads it first and creates under the key's ID only,
// and never makes a second session of a legacy key. Two processes that open
// a key with no session both create under its ID, conditionally, and the
// one that loses reads the winner's. The SDK's Postgres store gets the same
// from its unique key on tenant, parent, agent and label.
func (s *Store) Holder(ctx context.Context, tenant string, k session.Key) (session.Record, bool, error) {
	k = k.Normalize()
	cur, old, err := s.sides(ctx, tenant, k)
	if err != nil {
		return session.Record{}, false, err
	}
	switch {
	case cur != nil:
		if old != nil && old.ID != cur.ID {
			s.warnPair(tenant, k, cur.ID, old.ID)
		}
		return *cur, true, nil
	case old != nil:
		return *old, true, nil
	}
	return session.Record{}, false, nil
}

// sides reads the session under key k's ID and the one under its LegacyID,
// as Holder describes, nil where there is none. The four rows are read in
// one statement; an adopted conversation's record is read after.
func (s *Store) sides(ctx context.Context, tenant string, k session.Key) (cur, old *session.Record, err error) {
	id, legacy := k.ID(), k.LegacyID()
	rows, err := state.LookupMany(ctx, s.state, namespace, tenant, []string{aliasKey(id), aliasKey(legacy), "s:" + id, "s:" + legacy})
	if err != nil {
		return nil, nil, err
	}
	held := make(map[string][]byte, len(rows))
	for _, row := range rows {
		held[row.Key] = row.Value
	}
	adopted := func(raw []byte) (*session.Record, error) {
		var conversation string
		if err := json.Unmarshal(raw, &conversation); err != nil {
			return nil, err
		}
		r, err := s.Get(ctx, tenant, conversation)
		if err != nil {
			return nil, err
		}
		return &r, nil
	}
	record := func(raw []byte) (*session.Record, error) {
		var r session.Record
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return &r, nil
	}
	if raw, ok := held[aliasKey(id)]; ok {
		// An alias under the key's ID whose record is gone fails, as it
		// always has: Unadopt removes both in one write.
		if cur, err = adopted(raw); err != nil {
			return nil, nil, err
		}
	} else if raw, ok := held["s:"+id]; ok {
		if cur, err = record(raw); err != nil {
			return nil, nil, err
		}
	}
	if raw, ok := held[aliasKey(legacy)]; ok {
		r, err := adopted(raw)
		switch {
		case errors.Is(err, session.ErrNotFound):
			// An Unadopt between 2026-12-04 and this rule removed the
			// record and left this alias: it is ignored.
		case err != nil:
			// An alias that does not decode, or a record that cannot be
			// read, fails the lookup.
			return nil, nil, err
		default:
			old = r
		}
	}
	if raw, ok := held["s:"+legacy]; ok && old == nil {
		r, err := record(raw)
		if err != nil {
			return nil, nil, err
		}
		if r.Key == k {
			old = r
		}
	}
	return cur, old, nil
}

// warnPair logs, once per process, a key that holds a session under its ID
// and another under its LegacyID.
func (s *Store) warnPair(tenant string, k session.Key, cur, old string) {
	if _, seen := s.warned.LoadOrStore(tenant+"\x00"+k.ID(), true); seen {
		return
	}
	s.log.Warn("sessionstate: a key holds a session under its ID and another under its legacy ID; the one under its ID is used and the legacy one is left as it is",
		"tenant", tenant, "parent", k.Parent, "agent", k.Agent, "label", k.Label,
		"session", cur, "legacy_session", old)
}

// Pair is a key that holds a session under its ID and another under its
// LegacyID (Holder). Session is the one the key names, Legacy the other.
type Pair struct {
	Key     session.Key `json:"key"`
	Session string      `json:"session"`
	Legacy  string      `json:"legacy"`
}

// maxPairScan bounds the session records Pairs reads in one tenant.
const maxPairScan = 10000

// Pairs lists the tenant's keys that hold two sessions, by Holder's rule,
// in the order their legacy sessions are stored. It reads at most
// maxPairScan session records.
func (s *Store) Pairs(ctx context.Context, tenant string) ([]Pair, error) {
	out := []Pair{}
	seen := map[session.Key]bool{}
	after := ""
	for read := 0; read < maxPairScan; {
		rows, next, err := s.state.List(ctx, namespace, tenant, state.Query{Prefix: "s:", After: after, Limit: state.MaxList})
		if err != nil {
			return nil, err
		}
		read += len(rows)
		for _, row := range rows {
			var r session.Record
			if err := json.Unmarshal(row.Value, &r); err != nil {
				return nil, err
			}
			k := r.Key.Normalize()
			// Only a session not under its key's ID can be the legacy side.
			if r.ID == k.ID() || seen[k] {
				continue
			}
			seen[k] = true
			cur, old, err := s.sides(ctx, tenant, k)
			if err != nil {
				return nil, err
			}
			if cur != nil && old != nil && cur.ID != old.ID {
				out = append(out, Pair{Key: k, Session: cur.ID, Legacy: old.ID})
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	return out, nil
}

// Adopt records a conversation from before sessions as a session under the
// id it already has, so everything kept under that id (its messages, runs,
// surface ids and links) is the session's. The record's key is o's, with
// an alias from the key's own id to id, so opening that key (Open) finds
// this session and never starts a second one. It is refused when id is a
// key's id ("s_..."), a root session's (o.Parent names a place, not a
// session), or held by a session of another key, and when another session
// holds the key (ErrAdopted). Adopting id again under the same key returns
// its record and writes nothing.
func (s *Store) Adopt(ctx context.Context, tenant, id string, o session.Open) (session.Record, error) {
	k := session.Key{Tenant: tenant, Parent: o.Parent, Agent: o.Agent}.Normalize()
	if err := k.Validate(); err != nil {
		return session.Record{}, err
	}
	switch {
	case id == "" || strings.ContainsAny(id, ":/") || strings.HasPrefix(id, "s_"):
		return session.Record{}, fmt.Errorf("%w: %q is not a conversation's id", session.ErrInvalid, id)
	case o.Label != "" || o.Fresh || threads.SessionParent(k.Parent):
		return session.Record{}, fmt.Errorf("%w: an adopted session is a root, at a place, with no label", session.ErrInvalid)
	}
	if held, err := s.Get(ctx, tenant, id); err == nil {
		if held.Key != k {
			return session.Record{}, fmt.Errorf("%w: %s is the session of another key", ErrAdopted, id)
		}
		return held, nil
	} else if !errors.Is(err, session.ErrNotFound) {
		return session.Record{}, err
	}
	if holder, found, err := s.Holder(ctx, tenant, k); found {
		return session.Record{}, fmt.Errorf("%w: session %s holds the key", ErrAdopted, holder.ID)
	} else if err != nil {
		return session.Record{}, err
	}
	r := session.Record{ID: id, Key: k, Channel: o.Channel, CreatedAt: time.Now().UTC()}
	if r.Channel == "" {
		r.Channel = "session://" + tenant + "/" + r.ID
	}
	err := s.state.Write(ctx, namespace,
		put(tenant, "s:"+r.ID, r, state.Missing),
		put(tenant, aliasKey(k.ID()), r.ID, state.Missing),
		put(tenant, "p:"+hash(k.Parent)+":"+r.ID, r, state.Missing),
		put(tenant, "a:"+hash(k.Agent)+":"+r.ID, r, state.Missing))
	if errors.Is(err, state.ErrConflict) {
		// Adopted by another process since it was read: the same key is
		// that adoption, any other a refusal.
		held, gerr := s.Get(ctx, tenant, id)
		if gerr == nil && held.Key == k {
			return held, nil
		}
		return session.Record{}, fmt.Errorf("%w: %s or its key was taken while it was adopted", ErrAdopted, id)
	}
	return r, err
}

// Adoption is the id of the conversation adopted under a key (Adopt), by
// the key's id, or session.ErrNotFound when no adoption holds the key.
func (s *Store) Adoption(ctx context.Context, tenant, keyID string) (string, error) {
	row, err := s.state.Lookup(ctx, namespace, tenant, aliasKey(keyID))
	if errors.Is(err, state.ErrNotFound) {
		return "", session.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	var id string
	err = json.Unmarshal(row.Value, &id)
	return id, err
}

// Unadopt removes the record Adopt wrote under a conversation's id, and
// the alias from its key, for an adoption whose conversation did not
// become the session: the next adoption then decides it afresh. A record
// that binds a run is a session in use and is refused (ErrAdopted), as is
// a key's own id; an id with no record is left as it is.
func (s *Store) Unadopt(ctx context.Context, tenant, id string) error {
	if id == "" || strings.HasPrefix(id, "s_") {
		return fmt.Errorf("%w: %q is not a conversation's id", session.ErrInvalid, id)
	}
	row, err := s.state.Lookup(ctx, namespace, tenant, "s:"+id)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var r session.Record
	if err := json.Unmarshal(row.Value, &r); err != nil {
		return err
	}
	if bound, err := s.Runs(ctx, tenant, id, 1); err != nil {
		return err
	} else if len(bound) > 0 {
		return fmt.Errorf("%w: %s binds runs", ErrAdopted, id)
	}
	gone := state.Delete(tenant, "s:"+id)
	gone.If = row.Version
	ops := []state.Op{gone,
		state.Delete(tenant, aliasKey(r.Key.ID())),
		state.Delete(tenant, "p:"+hash(r.Key.Parent)+":"+id),
		state.Delete(tenant, "a:"+hash(r.Key.Agent)+":"+id)}
	// An adoption from before 2026-12-04 wrote its alias under the key's
	// LegacyID. It is removed when it names this conversation, at the
	// version it was read.
	if alias, err := s.state.Lookup(ctx, namespace, tenant, aliasKey(r.Key.LegacyID())); err == nil {
		var adopted string
		if err := json.Unmarshal(alias.Value, &adopted); err != nil {
			return err
		}
		if adopted == id {
			ops = append(ops, state.DeleteAt(tenant, aliasKey(r.Key.LegacyID()), alias.Version))
		}
	} else if !errors.Is(err, state.ErrNotFound) {
		return err
	}
	return s.state.Write(ctx, namespace, ops...)
}

func (s *Store) List(ctx context.Context, tenant string, f session.Filter) ([]session.Record, error) {
	prefix := "s:"
	if f.Parent != "" {
		prefix = "p:" + hash(f.Parent) + ":"
	} else if f.Agent != "" {
		prefix = "a:" + hash(f.Agent) + ":"
	}
	n := f.Limit
	if n <= 0 || n > session.MaxPage {
		n = session.MaxPage
	}
	out := []session.Record{}
	after := ""
	// At most 50 pages are scanned, matching the workspace's 10,000 session cap.
	for page := 0; page < 50 && len(out) < n; page++ {
		rows, next, err := s.state.List(ctx, namespace, tenant, state.Query{Prefix: prefix, After: after, Limit: session.MaxPage})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			var r session.Record
			if err := json.Unmarshal(row.Value, &r); err != nil {
				return nil, err
			}
			if (f.Agent == "" || r.Key.Agent == f.Agent) && (f.Parent == "" || r.Key.Parent == f.Parent) {
				out = append(out, r)
				if len(out) == n {
					break
				}
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	return out, nil
}
func (s *Store) Link(ctx context.Context, tenant, id string, l session.Link) error {
	if l.Kind != "context" && l.Kind != "evidence" {
		return fmt.Errorf("%w: link kind is context or evidence", session.ErrInvalid)
	}
	if _, err := s.Get(ctx, tenant, id); err != nil {
		return err
	}
	if _, err := s.Get(ctx, tenant, l.Target); err != nil {
		return err
	}
	if id == l.Target {
		return fmt.Errorf("%w: a session cannot link itself", session.ErrInvalid)
	}
	l.CreatedAt = time.Now().UTC()
	return s.appendOnce(ctx, tenant, "lh:"+id, "l:"+id+":"+l.Target+":"+l.Kind, "ls:"+id+":", l)
}
func (s *Store) Links(ctx context.Context, tenant, id string, limit int) ([]session.Link, error) {
	if _, err := s.Get(ctx, tenant, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > session.MaxPage {
		limit = session.MaxPage
	}
	rows, _, err := s.state.List(ctx, namespace, tenant, state.Query{Prefix: "ls:" + id + ":", Limit: limit})
	if err != nil {
		return nil, err
	}
	out := []session.Link{}
	for _, row := range rows {
		var l session.Link
		if err := json.Unmarshal(row.Value, &l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}
func (s *Store) BindRun(ctx context.Context, tenant, id, run string) error {
	if run == "" {
		return session.ErrInvalid
	}
	if _, err := s.Get(ctx, tenant, id); err != nil {
		return err
	}
	return s.appendOnce(ctx, tenant, "rh:"+id, "r:"+id+":"+run, "rs:"+id+":", run)
}

// appendOnce keeps identity and insertion order in the same atomic write.
func (s *Store) appendOnce(ctx context.Context, tenant, head, marker, prefix string, value any) error {
	// The duplicate marker, sequence and ordered index commit together.
	// A retry neither consumes a position nor moves an earlier binding.
	return state.Retry(func() error {
		if _, err := s.state.Lookup(ctx, namespace, tenant, marker); err == nil {
			return nil
		} else if !errors.Is(err, state.ErrNotFound) {
			return err
		}
		row, err := s.state.Lookup(ctx, namespace, tenant, head)
		var position int64
		version := state.Missing
		if err == nil {
			if err := json.Unmarshal(row.Value, &position); err != nil {
				return err
			}
			version = row.Version
		} else if !errors.Is(err, state.ErrNotFound) {
			return err
		}
		if position < 0 || position == math.MaxInt64 {
			return fmt.Errorf("%w: session relationship position is exhausted", session.ErrInvalid)
		}
		position++
		return s.state.Write(ctx, namespace,
			put(tenant, head, position, version),
			put(tenant, marker, value, state.Missing),
			put(tenant, prefix+state.Seq(position), value, state.Missing),
		)
	})
}

// Runs returns the newest binding window, oldest first, regardless of run IDs.
func (s *Store) Runs(ctx context.Context, tenant, id string, limit int) ([]string, error) {
	if _, err := s.Get(ctx, tenant, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > session.MaxPage {
		limit = session.MaxPage
	}
	rows, _, err := s.state.List(ctx, namespace, tenant, state.Query{Prefix: "rs:" + id + ":", Limit: limit, Desc: true})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, row := range rows {
		var id string
		if err := json.Unmarshal(row.Value, &id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	// Select the newest bindings, then replay that window oldest first.
	slices.Reverse(out)
	return out, nil
}

// maxOrdered bounds the bindings BindRunsInOrder reads and rewrites.
const maxOrdered = 10000

// BindRunsInOrder binds runs to a session, each placed before the first run
// already bound that later says comes after it, so runs bound late, such
// as past runs filed once, keep the order they were asked in and the
// newest binding stays the newest run. A run already bound is left where it
// is. The whole ordered index is written at the version its head was read
// at, with the new markers, in one write.
func (s *Store) BindRunsInOrder(ctx context.Context, tenant, id string, runs []string, later func(a, b string) bool) error {
	for _, run := range runs {
		if run == "" {
			return session.ErrInvalid
		}
	}
	if _, err := s.Get(ctx, tenant, id); err != nil {
		return err
	}
	return state.Retry(func() error {
		head := state.Missing
		var position int64
		if row, err := s.state.Lookup(ctx, namespace, tenant, "rh:"+id); err == nil {
			if err := json.Unmarshal(row.Value, &position); err != nil {
				return err
			}
			head = row.Version
		} else if !errors.Is(err, state.ErrNotFound) {
			return err
		}
		var bound []string
		after := ""
		for len(bound) < maxOrdered {
			rows, next, err := s.state.List(ctx, namespace, tenant, state.Query{Prefix: "rs:" + id + ":", After: after, Limit: state.MaxList})
			if err != nil {
				return err
			}
			for _, row := range rows {
				var r string
				if err := json.Unmarshal(row.Value, &r); err != nil {
					return err
				}
				bound = append(bound, r)
			}
			if next == "" {
				break
			}
			after = next
		}
		if position > maxOrdered {
			return fmt.Errorf("%w: session %s holds %d bindings, more than the %d that can be reordered", session.ErrInvalid, id, position, maxOrdered)
		}
		if int64(len(bound)) != position {
			// A binding was made between reading the head and the index:
			// read both again.
			return state.ErrConflict
		}
		order := slices.Clone(bound)
		var added []string
		for _, run := range runs {
			if slices.Contains(order, run) {
				continue
			}
			if _, err := s.state.Lookup(ctx, namespace, tenant, "r:"+id+":"+run); err == nil {
				continue
			} else if !errors.Is(err, state.ErrNotFound) {
				return err
			}
			at := slices.IndexFunc(order, func(b string) bool { return slices.Contains(bound, b) && later(b, run) })
			if at < 0 {
				at = len(order)
			}
			order = slices.Insert(order, at, run)
			added = append(added, run)
		}
		if len(added) == 0 {
			return nil
		}
		ops := []state.Op{put(tenant, "rh:"+id, int64(len(order)), head)}
		for _, run := range added {
			ops = append(ops, put(tenant, "r:"+id+":"+run, run, state.Missing))
		}
		for i, run := range order {
			raw, _ := json.Marshal(run)
			ops = append(ops, state.Put(tenant, "rs:"+id+":"+state.Seq(int64(i+1)), raw))
		}
		return s.state.Write(ctx, namespace, ops...)
	})
}
