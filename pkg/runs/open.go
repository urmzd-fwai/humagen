package runs

import (
	"encoding/json"
	"fmt"

	"github.com/urmzd/humagen/pkg/state"
)

// OpenRun names a run that has not ended: its tenant and its id, and
// nothing else about it.
type OpenRun struct{ Tenant, ID string }

// OpenRuns returns the runs that have not ended, as Unfinished does (tenant
// by tenant, oldest first in each, at most MaxTree in one tenant), but only
// their names. A run's in-flight key holds its id, so the names are read in
// one statement for every state.MaxList runs of a tenant and no run's record
// is read: a pass that only asks the ledger about each open run costs the
// same few statements however much each run holds. A key an earlier release
// wrote without the id is named from its run's record, read with the others
// in one statement.
//
// It returns what it read before an error, with the error.
func (x *Index) OpenRuns() ([]OpenRun, error) {
	var out []OpenRun
	err := x.tenants.Each(func(tenant string) error {
		var older []int64
		after := ""
		for read := 0; read < MaxTree; {
			c, cancel := ctx()
			recs, next, err := x.st.List(c, namespace, tenant, state.Query{Prefix: "a:", After: after, Limit: min(MaxTree-read, state.MaxList)})
			cancel()
			if err != nil {
				return err
			}
			read += len(recs)
			for _, r := range recs {
				var id string
				if err := json.Unmarshal(r.Value, &id); err != nil {
					return fmt.Errorf("runs: %q: %w", r.Key, err)
				}
				if id == "" {
					older = append(older, seqOf(r.Key))
					continue
				}
				out = append(out, OpenRun{Tenant: tenant, ID: id})
			}
			if next == "" {
				break
			}
			after = next
		}
		if len(older) == 0 {
			return nil
		}
		rs, err := x.all(tenant, older)
		for _, r := range rs {
			out = append(out, OpenRun{Tenant: tenant, ID: r.ID})
		}
		return err
	})
	return out, err
}
