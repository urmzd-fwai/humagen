package runs

import "time"

// AgentWindow returns at most limit visible runs of one agent in a bounded
// time window, newest first. Visibility is applied before the row cap.
//
// It reads the agent's own runs, at most MaxScan of them, once the tenant's
// runs from before they were listed by agent are listed (KeepRollups), and
// at most MaxScan of the tenant's runs until then.
func (x *Index) AgentWindow(tenant, agent string, from, to time.Time, limit int, visible func(Run) bool) []Run {
	if to.Before(from) || to.Sub(from) > 31*24*time.Hour || visible == nil {
		return []Run{}
	}
	if limit < 1 || limit > 200 {
		limit = 200
	}
	each := x.scan
	if x.rolledUp(tenant) {
		each = func(tenant string, fn func(r *Run) bool) error {
			return x.scanIndex(tenant, agentPrefix(agent), limit, fn)
		}
	}
	out := []Run{}
	err := each(tenant, func(r *Run) bool {
		if r.CreatedAt.Before(from.Add(-scanSlack)) {
			return false
		}
		if r.Agent != agent || r.CreatedAt.Before(from) || r.CreatedAt.After(to) || !visible(*r) {
			return true
		}
		out = append(out, citationSnapshot(r))
		return len(out) < limit
	})
	if err != nil {
		x.log.Error("runs: could not read an agent's runs", "tenant", tenant, "agent", agent, "error", err)
	}
	return out
}
