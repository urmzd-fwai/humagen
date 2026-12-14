package spec

import "time"

// DefaultLedgerRetention is how long the run ledger keeps a run after it
// ended when execution.ledger_retention is left out.
const DefaultLedgerRetention = 90 * 24 * time.Hour

// LedgerRetentionOff is the execution.ledger_retention that keeps every run.
const LedgerRetentionOff = "off"

// ParseLedgerRetention reads execution.ledger_retention: how long the run
// ledger keeps a run after it ended, and false for "off", which keeps every
// run. Empty is DefaultLedgerRetention. A value is read as ParseRetention
// reads one, so it is at least 7 days.
//
// What the ledger drops is a run that ended, with its records and its queue
// row. A run still pending, a run a pending run is the parent or a child
// of, and a run the queue still holds are kept whatever their age.
func ParseLedgerRetention(s string) (time.Duration, bool, error) {
	switch s {
	case "":
		return DefaultLedgerRetention, true, nil
	case LedgerRetentionOff:
		return 0, false, nil
	}
	d, err := ParseRetention(s)
	if err != nil {
		return 0, false, err
	}
	return d, true, nil
}

// LedgerKeep is how long the run ledger keeps a run after it ended, and
// false when it keeps every run. A document that passed its check never
// sets one it cannot read.
func (e Execution) LedgerKeep() (time.Duration, bool) {
	d, on, err := ParseLedgerRetention(e.LedgerRetention)
	if err != nil {
		return DefaultLedgerRetention, true
	}
	return d, on
}
