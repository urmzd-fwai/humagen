package threads

// Limits is how many threads one tenant holds records of, and one of its
// projects, its root included. A zero is the default: MaxThreads and
// MaxProjectThreads.
type Limits struct {
	Threads        int
	ProjectThreads int
}

// resolved is l with each limit left at zero at its default.
func (l Limits) resolved() Limits {
	if l.Threads <= 0 {
		l.Threads = MaxThreads
	}
	if l.ProjectThreads <= 0 {
		l.ProjectThreads = MaxProjectThreads
	}
	return l
}

// Limit names the function that says each tenant's limits, which the store
// calls on every write that opens or moves a thread and on every read the
// limit bounds. Without one, or for a limit it leaves at zero, a tenant
// holds MaxThreads and MaxProjectThreads.
func (s *Store) Limit(fn func(tenant string) Limits) {
	s.limit.Store(&fn)
}

// limits is a tenant's limits, each at its default when none was named.
func (s *Store) limits(tenantName string) Limits {
	if fn := s.limit.Load(); fn != nil && *fn != nil {
		return (*fn)(tenantName).resolved()
	}
	return Limits{}.resolved()
}

// bound is the most thread records a read of a whole tenant may meet: its
// limit, or how many it holds when that is more, as after a limit was
// lowered to one still at or above its default. A read past it fails
// (state.ErrTooMany) rather than hold more than a tenant may.
func (s *Store) bound(tenantName string) (int, error) {
	l := s.limits(tenantName)
	c, _, err := s.readCounts(tenantName)
	if err != nil {
		return 0, err
	}
	return max(l.Threads, c.Total), nil
}
