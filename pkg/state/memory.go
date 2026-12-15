package state

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
)

// Memory is a Store in the process's memory. It is lost with the process, and
// exists so that a store built on it behaves exactly as it does on Postgres,
// and so that a test can rebuild a store from what an earlier one wrote.
type Memory struct {
	mu sync.RWMutex
	by map[string]map[[2]string]entry // namespace -> (tenant, key) -> record
	// texts are each namespace's texts and their posting lists.
	texts map[string]*memoryTexts
}

type entry struct {
	value   []byte
	version int64
}

// memoryTexts are one namespace's texts: each record's, and for each word
// of a tenant the keys whose text holds it.
type memoryTexts struct {
	of    map[[2]string]Text            // (tenant, key) -> text
	posts map[[2]string]map[string]bool // (tenant, word) -> keys
}

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{by: map[string]map[[2]string]entry{}, texts: map[string]*memoryTexts{}}
}

var (
	_ Store = (*Memory)(nil)
	_ Many  = (*Memory)(nil)
	_ Texts = (*Memory)(nil)
)

// Get implements Store.
func (m *Memory) Get(ctx context.Context, namespace, tenant, key string) ([]byte, error) {
	r, err := m.Lookup(ctx, namespace, tenant, key)
	return r.Value, err
}

// Lookup implements Store.
func (m *Memory) Lookup(ctx context.Context, namespace, tenant, key string) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.by[namespace][[2]string{tenant, key}]
	if !ok {
		return Record{}, ErrNotFound
	}
	return Record{Tenant: tenant, Key: key, Value: bytes.Clone(e.value), Version: e.version}, nil
}

// LookupMany implements Many.
func (m *Memory) LookupMany(ctx context.Context, namespace, tenant string, keys []string) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Record, 0, len(keys))
	for _, key := range keys {
		if e, ok := m.by[namespace][[2]string{tenant, key}]; ok {
			out = append(out, Record{Tenant: tenant, Key: key, Value: bytes.Clone(e.value), Version: e.version})
		}
	}
	return out, nil
}

// List implements Store.
func (m *Memory) List(ctx context.Context, namespace, tenant string, q Query) ([]Record, string, error) {
	limit, err := checkQuery(namespace, q)
	if err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Record
	for k, e := range m.by[namespace] {
		if k[0] != tenant || !strings.HasPrefix(k[1], q.Prefix) {
			continue
		}
		if q.After != "" && (!q.Desc && k[1] <= q.After || q.Desc && k[1] >= q.After) {
			continue
		}
		out = append(out, Record{Tenant: tenant, Key: k[1], Value: e.value, Version: e.version})
	}
	slices.SortFunc(out, func(a, b Record) int {
		if q.Desc {
			return strings.Compare(b.Key, a.Key)
		}
		return strings.Compare(a.Key, b.Key)
	})
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].Key
	}
	for i := range out {
		out[i].Value = bytes.Clone(out[i].Value)
	}
	return out, next, nil
}

// Load implements Store.
func (m *Memory) Load(ctx context.Context, namespace string) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Record, 0, len(m.by[namespace]))
	for k, e := range m.by[namespace] {
		out = append(out, Record{Tenant: k[0], Key: k[1], Value: bytes.Clone(e.value), Version: e.version})
	}
	slices.SortFunc(out, func(a, b Record) int {
		if c := strings.Compare(a.Tenant, b.Tenant); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out, nil
}

// Write implements Store.
func (m *Memory) Write(ctx context.Context, namespace string, ops ...Op) error {
	if err := checkNames(namespace, ops); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ns := m.by[namespace]
	// The ops apply in order to a copy of the keys they touch, so a later op
	// sees an earlier one and a failed condition leaves nothing behind.
	staged := map[[2]string]*entry{}
	read := func(k [2]string) *entry {
		if e, ok := staged[k]; ok {
			return e
		}
		if e, ok := ns[k]; ok {
			return &entry{value: e.value, version: e.version}
		}
		return nil
	}
	// A text staged nil is removed; one staged with no words too.
	texts := map[[2]string]*Text{}
	for _, op := range ops {
		k := [2]string{op.Tenant, op.Key}
		cur := read(k)
		if op.textOnly {
			if cur != nil {
				t := *op.Text
				texts[k] = &t
			}
			continue
		}
		switch {
		case op.If == Missing && cur != nil,
			op.If > 0 && (cur == nil || cur.version != op.If):
			return ErrConflict
		}
		if op.Value == nil {
			staged[k] = nil
			texts[k] = nil
			continue
		}
		next := &entry{value: bytes.Clone(op.Value), version: 1}
		if cur != nil {
			next.version = cur.version + 1
		}
		staged[k] = next
		if op.Text != nil {
			t := *op.Text
			texts[k] = &t
		}
	}
	if ns == nil {
		ns = map[[2]string]entry{}
		m.by[namespace] = ns
	}
	for k, e := range staged {
		if e == nil {
			delete(ns, k)
			continue
		}
		ns[k] = *e
	}
	for k, t := range texts {
		m.keepText(namespace, k, t)
	}
	return nil
}

// keepText sets or removes one record's text. The caller holds the lock.
func (m *Memory) keepText(namespace string, k [2]string, t *Text) {
	x := m.texts[namespace]
	if x == nil {
		if t == nil || len(t.Words) == 0 {
			return
		}
		x = &memoryTexts{of: map[[2]string]Text{}, posts: map[[2]string]map[string]bool{}}
		if m.texts == nil {
			m.texts = map[string]*memoryTexts{}
		}
		m.texts[namespace] = x
	}
	if was, ok := x.of[k]; ok {
		for _, w := range was.Words {
			pk := [2]string{k[0], w}
			delete(x.posts[pk], k[1])
			if len(x.posts[pk]) == 0 {
				delete(x.posts, pk)
			}
		}
		delete(x.of, k)
	}
	if t == nil || len(t.Words) == 0 {
		return
	}
	kept := Text{At: textAt(t.At), Words: distinctWords(t.Words)}
	x.of[k] = kept
	for _, w := range kept.Words {
		pk := [2]string{k[0], w}
		if x.posts[pk] == nil {
			x.posts[pk] = map[string]bool{}
		}
		x.posts[pk][k[1]] = true
	}
}

// SearchText implements Texts. It reads the posting list of the query's
// word that the fewest texts hold, and checks each of its keys against the
// other words' lists.
func (m *Memory) SearchText(ctx context.Context, namespace, tenant string, q TextQuery) ([]TextHit, error) {
	words, err := checkTextQuery(namespace, q)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	x := m.texts[namespace]
	if x == nil {
		return []TextHit{}, nil
	}
	lists := make([]map[string]bool, len(words))
	for i, w := range words {
		lists[i] = x.posts[[2]string{tenant, w}]
	}
	slices.SortFunc(lists, func(a, b map[string]bool) int { return len(a) - len(b) })
	since := textAt(q.Since)
	out := []TextHit{}
	for key := range lists[0] {
		held := true
		for _, list := range lists[1:] {
			if !list[key] {
				held = false
				break
			}
		}
		if !held {
			continue
		}
		hit := TextHit{Key: key, At: x.of[[2]string{tenant, key}].At}
		if !q.Since.IsZero() && hit.At.Before(since) {
			continue
		}
		if q.After != nil && hitBefore(hit, TextHit{Key: q.After.Key, At: textAt(q.After.At)}) <= 0 {
			continue
		}
		out = append(out, hit)
	}
	slices.SortFunc(out, hitBefore)
	return out[:min(len(out), q.Limit)], nil
}
