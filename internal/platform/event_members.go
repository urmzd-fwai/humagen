package platform

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"hash/fnv"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// Which process reads which part of a tenant's events.
//
// The bus's lease lets one member at a time read a part, but it is not
// fair: a process that asks first holds every part it asks for, and the
// others wait. So the parts are placed. Every process that folds writes a
// record of its own in the shared store every memberBeat; one not written
// for memberTTL is a process gone. Each process reads the live members and
// joins only the parts it owns: the member whose hash with the part is the
// highest (rendezvous hashing). When a process starts or stops, about
// 1/members of the parts move and the rest stay. A process that no longer
// owns a part closes its stream, which commits and releases the lease, and
// the new owner's claim succeeds at once.
//
// Two processes may see different members for up to a beat. A part is then
// joined by two (the lease admits one) or by none, for at most a beat and a
// lease. A process that cannot read the members for memberTTL owns every
// part, so the lease decides, as without placement.

// Timing of the members' records. Tests shorten them.
var (
	// memberBeat is how often a process writes its record and reads the
	// others'.
	memberBeat = 5 * time.Second
	// memberTTL is how long a record lasts unwritten.
	memberTTL = 3 * memberBeat
)

// membersNamespace is where the records are kept, under no tenant: they
// are the deployment's, not a workspace's.
const membersNamespace = "event_members"

// memberRecord is one process's record.
type memberRecord struct {
	Until time.Time `json:"until"`
}

// members is the processes that fold events, as this one last read them.
type members struct {
	// st is the shared store. Nil is this process alone.
	st  state.Store
	id  string
	now func() time.Time

	mu   sync.Mutex
	live []string
	read time.Time
}

// newMembers returns this process's view of the members, named id, or a
// random name when id is empty.
func newMembers(st state.Store, id string, now func() time.Time) *members {
	if id == "" {
		id = rand.Text()
	}
	return &members{st: st, id: id, now: now}
}

// beat writes this process's record and reads the live members. It forgets
// records long dead.
func (m *members) beat(ctx context.Context) error {
	now := m.now()
	if m.st == nil {
		m.set([]string{m.id}, now)
		return nil
	}
	raw, err := json.Marshal(memberRecord{Until: now.Add(memberTTL)})
	if err != nil {
		return err
	}
	if err := m.st.Write(ctx, membersNamespace, state.Put("", m.id, raw)); err != nil {
		return err
	}
	live := []string{m.id}
	var gone []state.Op
	for after := ""; ; {
		recs, next, err := m.st.List(ctx, membersNamespace, "", state.Query{After: after, Limit: state.MaxList})
		if err != nil {
			return err
		}
		for _, r := range recs {
			var v memberRecord
			if err := json.Unmarshal(r.Value, &v); err != nil || now.Sub(v.Until) > memberTTL {
				gone = append(gone, state.DeleteAt("", r.Key, r.Version))
				continue
			}
			if r.Key != m.id && v.Until.After(now) {
				live = append(live, r.Key)
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	m.set(live, now)
	// Each is removed apart: another process may be removing it too.
	for _, op := range gone {
		if err := m.st.Write(ctx, membersNamespace, op); err != nil && !errors.Is(err, state.ErrConflict) && !errors.Is(err, state.ErrNotFound) {
			return err
		}
	}
	return nil
}

func (m *members) set(live []string, at time.Time) {
	slices.Sort(live)
	m.mu.Lock()
	m.live, m.read = live, at
	m.mu.Unlock()
}

// leave removes this process's record, so the others place its parts at
// their next beat rather than after memberTTL.
func (m *members) leave(ctx context.Context) {
	if m.st != nil {
		_ = m.st.Write(ctx, membersNamespace, state.Delete("", m.id))
	}
}

// owns reports whether this process should read part of group on tenant.
// Without a recent read of the members it owns every part.
func (m *members) owns(tenant, group string, part int) bool {
	m.mu.Lock()
	live, read := m.live, m.read
	m.mu.Unlock()
	if len(live) == 0 || m.now().Sub(read) > memberTTL {
		return true
	}
	return partitionOwner(live, tenant, group, part) == m.id
}

// partitionOwner is the member that owns part of group on tenant: the one whose
// hash with the part is the highest.
func partitionOwner(live []string, tenant, group string, part int) string {
	var best string
	var top uint64
	for _, id := range live {
		h := fnv.New64a()
		for _, s := range []string{id, tenant, group, strconv.Itoa(part)} {
			_, _ = h.Write([]byte(s))
			_, _ = h.Write([]byte{0})
		}
		if x := mix(h.Sum64()); best == "" || x > top {
			best, top = id, x
		}
	}
	return best
}

// mix spreads a hash's bits (the splitmix64 finalizer), so members whose
// ids differ in a few bytes do not order the same way for every part.
func mix(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}
