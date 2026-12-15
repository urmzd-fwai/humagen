package state

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
)

// Capacity counts what a tenant holds against a cap, in shards, so that
// writers adding at once rarely change one record.
//
// The count is the sum of a base record and Shards shard records. The base
// is the key a store kept its one count under before shards (Base). Enable
// shards only once every possible writer can read them. Shard i is
// Prefix followed by i in two digits.
//
// Each shard holds at most its share of the cap less the base. A writer adds
// to shards only within their shares, each at the version it read, so the
// shards together never pass the cap however many writers add at once, and
// two writers conflict only when they pick one shard. A shard may go below
// zero: taking records away gives room to the shards with the least, so room
// stays spread across them.
type Capacity struct {
	Base   string
	Prefix string
	Shards int
}

// Count is one read of a tenant's count.
type Count struct {
	c                   Capacity
	tenant              string
	base                counted
	shards              []counted
	baseOnly, hasShards bool
	// Total is how many the tenant holds.
	Total int
	// Kept is false when no count is kept yet: no base and no shard. A
	// store then counts what it holds and gives it to Counted.
	Kept bool
}

// counted is one record of a count: its key, its number and its version,
// 0 when it has no record.
type counted struct {
	key     string
	n       int
	version int64
}

func (c Capacity) shardKey(i int) string { return fmt.Sprintf("%s%02d", c.Prefix, i) }

// Read reads a tenant's count in one statement (LookupMany).
func (c Capacity) Read(ctx context.Context, st Store, namespace, tenant string) (Count, error) {
	if c.Shards < 1 || c.Shards > 100 || c.Base == "" || c.Prefix == "" {
		return Count{}, fmt.Errorf("%w: state: a capacity has a base, a prefix and 1 to 100 shards", ErrInvalid)
	}
	out := Count{c: c, tenant: tenant, base: counted{key: c.Base}, shards: make([]counted, c.Shards)}
	keys := make([]string, 0, c.Shards+1)
	at := make(map[string]*counted, c.Shards+1)
	keys = append(keys, c.Base)
	at[c.Base] = &out.base
	for i := range out.shards {
		out.shards[i].key = c.shardKey(i)
		keys = append(keys, out.shards[i].key)
		at[out.shards[i].key] = &out.shards[i]
	}
	recs, err := LookupMany(ctx, st, namespace, tenant, keys)
	if err != nil {
		return Count{}, err
	}
	for _, r := range recs {
		var n int
		if err := json.Unmarshal(r.Value, &n); err != nil {
			return Count{}, fmt.Errorf("state: count %q: %w", r.Key, err)
		}
		if to := at[r.Key]; to != nil {
			to.n, to.version = n, r.Version
			out.Total += n
			out.Kept = true
			out.hasShards = out.hasShards || r.Key != c.Base
		}
	}
	return out, nil
}

// Counted is a count that was not kept, starting at n: the next write
// creates the base with it, and fails with ErrConflict when another writer
// created it first.
func (c Count) Counted(n int) Count {
	if c.Kept {
		return c
	}
	c.shards = append([]counted(nil), c.shards...)
	c.base.n, c.Total = n, n
	return c
}

// Compatible keeps a single counter until the first shard exists. A
// compatible binary rolled back after activation still honors existing shards.
func (c Count) Compatible() Count {
	c.baseOnly = !c.hasShards
	return c
}

// share is shard i's share of what the cap leaves beside the base.
func (c Count) share(i, limit int) int {
	room := limit - c.base.n
	if room <= 0 {
		return 0
	}
	s := room / len(c.shards)
	if i < room%len(c.shards) {
		s++
	}
	return s
}

func (c Count) put(r counted) Op {
	raw, _ := json.Marshal(r.n)
	if r.version == 0 {
		return Create(c.tenant, r.key, raw)
	}
	return PutAt(c.tenant, r.key, raw, r.version)
}

// baseOps creates the base when it has no record, so two writers that
// both found none conflict. The first shard also fences a
// concurrent writer using Compatible by advancing the base version.
func (c Count) baseOps() []Op {
	if c.base.version == 0 || !c.hasShards {
		return []Op{c.put(c.base)}
	}
	return nil
}

// Add returns the ops that add n, at least 1, to the count within limit,
// from a shard picked at random and on through the shards with room, and
// false when the count holds more than limit less n, or the shards have no
// room for n.
func (c Count) Add(n, limit int) ([]Op, bool) {
	if n < 1 || c.Total+n > limit {
		return nil, false
	}
	if c.baseOnly {
		base := c.base
		base.n += n
		return []Op{c.put(base)}, true
	}
	room := 0
	for i, s := range c.shards {
		room += max(c.share(i, limit)-s.n, 0)
	}
	if room < n {
		return nil, false
	}
	ops := c.baseOps()
	start := rand.IntN(len(c.shards))
	for k := range c.shards {
		if n == 0 {
			break
		}
		i := (start + k) % len(c.shards)
		take := min(c.share(i, limit)-c.shards[i].n, n)
		if take <= 0 {
			continue
		}
		s := c.shards[i]
		s.n += take
		n -= take
		ops = append(ops, c.put(s))
	}
	return ops, true
}

// Remove returns the ops that take n from the count: from the base first,
// down to zero, then from the shards with the least room, one at a time,
// so the room retention makes is spread across the shards.
func (c Count) Remove(n, limit int) []Op {
	if n <= 0 {
		return nil
	}
	base := c.base
	take := min(max(base.n, 0), n)
	base.n -= take
	n -= take
	var ops []Op
	if take > 0 || base.version == 0 {
		ops = append(ops, c.put(base))
	}
	if n == 0 {
		return ops
	}
	shards := append([]counted(nil), c.shards...)
	changed := make([]bool, len(shards))
	for ; n > 0; n-- {
		least := 0
		for i := range shards {
			if c.share(i, limit)-shards[i].n < c.share(least, limit)-shards[least].n {
				least = i
			}
		}
		shards[least].n--
		changed[least] = true
	}
	for i, s := range shards {
		if changed[i] {
			ops = append(ops, c.put(s))
		}
	}
	return ops
}
