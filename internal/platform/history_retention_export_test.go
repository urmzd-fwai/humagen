package platform

import "context"

// RetainHistory runs one pass of each workspace's retention, as the
// platform's loop does every hour.
func (p *Platform) RetainHistory() { p.retainHistory(context.Background()) }

// RetainLedger runs one pass of the run ledger's retention, as the
// platform's loop does every hour.
func (p *Platform) RetainLedger() { p.retainLedger(context.Background()) }
