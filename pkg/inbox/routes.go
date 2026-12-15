package inbox

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/urmzd/humagen/pkg/state"
)

// Routes are the open messages filed by whom they are addressed to, so a
// reader's page reads what may be theirs, not every open message of the
// workspace:
//
//	r:<route>:<at>:<id>   an open or snoozed message, under each of its routes
//
// A route is "@<subject>" for a message to one person (To, or a subject in
// its audience), "role:<name>" for one addressed to a role, and "*" for the
// rest: a message to everyone, and one addressed to a project's members or
// owners. Who a project entry reaches is decided when the message is read,
// from the reader's projects and where its thread is now, so those messages
// share one route that every reader reads. A route is hashed, since a
// subject may hold a ":" or an address.
//
// Routes are written in the same write as the "l:" copy: when a message is
// raised, and deleted when it is settled. Who a message is addressed to
// never changes, so neither do its routes.
//
// A release before routes, or one running beside this one during an
// upgrade, raises messages without them. The head record says whether
// every open message of a tenant has its routes ("routed"): a writer that
// knows routes keeps the mark, and an older writer drops it, since it
// writes the head without the field. Page reads routes only while the mark
// is set, and scans "l:" otherwise. Reroute files what is missing and sets
// the mark again.
const routeAll = "*"

// maxReroute is the most open messages one Reroute files. A tenant with more
// keeps the scan until a later pass, after retention, finds fewer.
const maxReroute = 100000

func routePrefix(route string) string { return "r:" + hash(route) + ":" }
func routeKey(route string, at int64, id string) string {
	return routePrefix(route) + state.Seq(at) + ":" + seqOf(id)
}

// routesOf is where a message is filed while it is open.
func routesOf(m *Message) []string {
	if m.To != "" {
		return []string{"@" + m.To}
	}
	if len(m.Audience) == 0 {
		return []string{routeAll}
	}
	out := make([]string, 0, len(m.Audience))
	for _, a := range m.Audience {
		r := "@" + a
		switch {
		case strings.HasPrefix(a, "role:"):
			r = a
		case strings.HasPrefix(a, audienceProject), strings.HasPrefix(a, audienceOwners):
			r = routeAll
		}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// readerRoutes is every route a message addressed to a reader is filed
// under: their own, their roles' and the one every reader reads.
func readerRoutes(r Reader) []string {
	out := []string{}
	if r.Subject != "" {
		out = append(out, "@"+r.Subject)
	}
	for _, role := range r.Roles {
		if role != "" && !slices.Contains(out, "role:"+role) {
			out = append(out, "role:"+role)
		}
	}
	return append(out, routeAll)
}

// routePlace is the time and the id a route key names, after its prefix.
func routePlace(suffix string) (int64, string, bool) {
	at, seq, ok := strings.Cut(suffix, ":")
	if !ok {
		return 0, "", false
	}
	n, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return 0, "", false
	}
	id := "m-" + strings.TrimLeft(seq, "0")
	if _, valid := num(id); !valid {
		return 0, "", false
	}
	return n, id, true
}

func cursorAt(at int64, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(at, 10) + ":" + id))
}

// messageAt reads a message by when it was raised and its id, as an index
// names it, without reading its pointer.
func (x *tx) messageAt(at int64, id string) (*Message, error) {
	if m, ok := x.msgs[id]; ok {
		return m, nil
	}
	var k keptMessage
	if ok, err := x.get(allKey(at, id), &k); err != nil || !ok {
		return nil, err
	}
	m := k.message(x.tenant)
	was := m.clone()
	x.msgs[id], x.was[id] = m, &was
	x.morder = append(x.morder, id)
	return m, nil
}

// route is one route a page reads: what it has read and not yet taken,
// newest first, and where its next read starts.
type route struct {
	prefix string
	after  string
	keys   []string
	done   bool
	filled bool
}

// pageRoutes is Page for what is open, read from the reader's routes in
// place of every open message. The routes are read newest first together,
// as one list: each step takes the newest message any of them holds. A
// message under two of the reader's routes is taken once. Each read of a
// route reads its messages and the reader's marks on them in one more
// statement, and tells q.About what they are about before any is asked of.
func (s *Store) pageRoutes(tenantName string, q Query, f filter, x *tx, limit int, from string) ([]Message, string, error) {
	routes := readerRoutes(f.reader)
	rs := make([]*route, len(routes))
	for i, name := range routes {
		r := &route{prefix: routePrefix(name)}
		if from != "" {
			r.after = r.prefix + from
		}
		rs[i] = r
	}
	read := 0
	fill := func(r *route) error {
		size := 200
		if !r.filled {
			size = min(limit+1, 200)
		}
		r.filled = true
		c, cancel := ctx()
		recs, next, err := s.st.List(c, namespace, tenantName, state.Query{Prefix: r.prefix, After: r.after, Limit: max(1, min(size, maxScan-read)), Desc: true})
		cancel()
		if err != nil {
			return err
		}
		if next == "" {
			r.done = true
		}
		r.after = next
		keys := make([]string, 0, 2*len(recs))
		for _, rec := range recs {
			at, id, ok := routePlace(rec.Key[len(r.prefix):])
			if !ok {
				continue
			}
			r.keys = append(r.keys, rec.Key)
			keys = append(keys, allKey(at, id), markKey(id, q.Reader))
		}
		if err := x.prime(keys); err != nil {
			return err
		}
		if q.About == nil {
			return nil
		}
		about := make([]Source, 0, len(recs))
		for _, key := range r.keys {
			at, id, _ := routePlace(key[len(r.prefix):])
			if m, err := x.messageAt(at, id); err == nil && m != nil {
				about = append(about, m.Source)
			}
		}
		if len(about) > 0 {
			q.About(about)
		}
		return nil
	}
	out := []Message{}
	next, taken := "", ""
	for read < maxScan {
		var best *route
		for _, r := range rs {
			if len(r.keys) == 0 && !r.done {
				if err := fill(r); err != nil {
					return nil, "", fmt.Errorf("inbox: read: %w", err)
				}
			}
			if len(r.keys) > 0 && (best == nil || r.keys[0][len(r.prefix):] > best.keys[0][len(best.prefix):]) {
				best = r
			}
		}
		if best == nil {
			return out, "", nil
		}
		suffix := best.keys[0][len(best.prefix):]
		best.keys = best.keys[1:]
		if suffix == taken {
			continue
		}
		taken = suffix
		read++
		at, id, _ := routePlace(suffix)
		m, err := x.messageAt(at, id)
		if err != nil {
			return nil, "", fmt.Errorf("inbox: read: %w", err)
		}
		// A route an older writer left behind names a message settled or
		// dropped since.
		if m == nil || !live(m) || !matchShared(m, f) {
			continue
		}
		k, err := x.markOf(m.ID, q.Reader)
		if err != nil {
			return nil, "", fmt.Errorf("inbox: read: %w", err)
		}
		if !match(m, k, f) {
			continue
		}
		if len(out) == limit {
			next = encodeCursor(&Message{At: out[len(out)-1].At, ID: out[len(out)-1].ID})
			return out, next, nil
		}
		out = append(out, view(m, k, q.Now))
	}
	for _, r := range rs {
		if len(r.keys) > 0 || !r.done {
			at, id, _ := routePlace(taken)
			return out, cursorAt(at, id), nil
		}
	}
	return out, "", nil
}

// routed reports whether every open message of a tenant is filed under its
// routes: the head says so, or nothing was ever raised there.
func (x *tx) routed() (bool, error) {
	var h head
	ok, err := x.get(headKey, &h)
	return !ok || h.Routed, err
}

// Reroute files every open message of a tenant under its routes when the
// tenant's head does not say they are, and then says so. It reports whether
// they are. A message raised while it works is filed too, before the mark
// is set at the version of the head it read last; one raised by an older
// release after that clears the mark again, and the next Reroute files it.
func (s *Store) Reroute(tenantName string) (bool, error) {
	h, version, err := s.head(tenantName)
	if err != nil || version == 0 || h.Routed {
		return err == nil, err
	}
	if err := s.routeLive(tenantName); err != nil {
		return false, err
	}
	for range 5 {
		h.Routed = true
		raw, err := json.Marshal(h)
		if err != nil {
			return false, err
		}
		c, cancel := ctx()
		err = s.st.Write(c, namespace, state.PutAt(tenantName, headKey, raw, version))
		cancel()
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, state.ErrConflict) {
			return false, fmt.Errorf("inbox: reroute: %w", err)
		}
		from := h.Next
		h, version, err = s.head(tenantName)
		if err != nil || h.Routed {
			return err == nil, err
		}
		if err := s.routeRaised(tenantName, from, h.Next); err != nil {
			return false, err
		}
	}
	return false, nil
}

// head reads a tenant's head record and its version, zero when it has none.
func (s *Store) head(tenantName string) (head, int64, error) {
	c, cancel := ctx()
	defer cancel()
	rec, err := s.st.Lookup(c, namespace, tenantName, headKey)
	if errors.Is(err, state.ErrNotFound) {
		return head{}, 0, nil
	}
	if err != nil {
		return head{}, 0, fmt.Errorf("inbox: reroute: %w", err)
	}
	var h head
	if err := json.Unmarshal(rec.Value, &h); err != nil {
		return head{}, 0, fmt.Errorf("inbox: reroute: %w", err)
	}
	return h, rec.Version, nil
}

// routeLive files every open message under the routes it lacks, a page at a
// time.
func (s *Store) routeLive(tenantName string) error {
	capped, err := scanPages(s.st, tenantName, "l:", "", false, maxReroute, func(records []state.Record) error {
		msgs := make([]*Message, 0, len(records))
		for _, r := range records {
			var km keptMessage
			if err := json.Unmarshal(r.Value, &km); err != nil {
				return fmt.Errorf("inbox: %q: %w", r.Key, err)
			}
			msgs = append(msgs, km.message(tenantName))
		}
		return s.fileRoutes(tenantName, msgs)
	}, func(state.Record) (bool, error) { return true, nil })
	if err != nil {
		return fmt.Errorf("inbox: reroute: %w", err)
	}
	if capped {
		return fmt.Errorf("inbox: reroute: %w: more than %d open messages", state.ErrTooMany, maxReroute)
	}
	return nil
}

// routeRaised files the open messages among the ids issued after from, up
// to through, under the routes they lack.
func (s *Store) routeRaised(tenantName string, from, through int64) error {
	if through-from > maxReroute {
		return s.routeLive(tenantName)
	}
	ids := []string{}
	for n := from + 1; n <= through; n++ {
		ids = append(ids, "m-"+strconv.FormatInt(n, 10))
	}
	for chunk := range slices.Chunk(ids, state.MaxList) {
		x := newTx(s.st, tenantName)
		pointers := make([]string, 0, len(chunk))
		for _, id := range chunk {
			pointers = append(pointers, ptrKey(id))
		}
		if err := x.prime(pointers); err != nil {
			return fmt.Errorf("inbox: reroute: %w", err)
		}
		alls := []string{}
		for _, id := range chunk {
			var p pointer
			if ok, err := x.get(ptrKey(id), &p); err != nil {
				return fmt.Errorf("inbox: reroute: %w", err)
			} else if ok {
				alls = append(alls, allKey(p.At, id))
			}
		}
		if err := x.prime(alls); err != nil {
			return fmt.Errorf("inbox: reroute: %w", err)
		}
		msgs := []*Message{}
		for _, id := range chunk {
			m, err := x.message(id)
			if err != nil {
				return fmt.Errorf("inbox: reroute: %w", err)
			}
			if m != nil && live(m) {
				msgs = append(msgs, m)
			}
		}
		if err := s.fileRoutes(tenantName, msgs); err != nil {
			return err
		}
	}
	return nil
}

// fileRoutes writes the routes of open messages that do not have them.
func (s *Store) fileRoutes(tenantName string, msgs []*Message) error {
	want := []string{}
	for _, m := range msgs {
		for _, r := range routesOf(m) {
			want = append(want, routeKey(r, stamp(m.At), m.ID))
		}
	}
	for chunk := range slices.Chunk(want, state.MaxList) {
		c, cancel := ctx()
		have, err := state.LookupMany(c, s.st, namespace, tenantName, chunk)
		cancel()
		if err != nil {
			return fmt.Errorf("inbox: reroute: %w", err)
		}
		kept := make(map[string]bool, len(have))
		for _, r := range have {
			kept[r.Key] = true
		}
		ops := []state.Op{}
		for _, key := range chunk {
			if !kept[key] {
				ops = append(ops, state.Put(tenantName, key, []byte("{}")))
			}
		}
		if len(ops) == 0 {
			continue
		}
		c, cancel = ctx()
		err = s.st.Write(c, namespace, ops...)
		cancel()
		if err != nil {
			return fmt.Errorf("inbox: reroute: %w", err)
		}
	}
	return nil
}
