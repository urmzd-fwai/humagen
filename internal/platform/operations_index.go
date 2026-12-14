package platform

import "time"

// operationsReindexEvery is how often the leader checks a tenant's
// operations indexes against its records (operations.Store.Reindex). The
// leader's passes read the indexes, which every write keeps; the check lists
// a record an older release wrote without them, at the leader's first pass
// and then this often.
const operationsReindexEvery = 10 * time.Minute

// indexOperations checks a tenant's operations indexes when they are due a
// check. A check that fails is tried again at the next check, not at the
// next pass: it reads every record, which the passes between must not.
func (p *Platform) indexOperations(tenant string) {
	now := p.now()
	if last, ok := p.operationsIndexed.Load(tenant); ok && now.Sub(last.(time.Time)) < operationsReindexEvery {
		return
	}
	p.operationsIndexed.Store(tenant, now)
	n, err := p.Operations.Reindex(tenant)
	if err != nil {
		p.log.Warn("platform: operations indexes could not be checked; the next check tries again", "tenant", tenant, "error", err)
		return
	}
	if n > 0 {
		p.log.Info("platform: operations listed in their indexes again", "tenant", tenant, "records", n)
	}
}
