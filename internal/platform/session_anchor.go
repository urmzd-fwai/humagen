package platform

import (
	"fmt"

	"github.com/urmzd/humagen/pkg/threads"
)

// sessionTurns keeps anchor reads on the same retained transcript and cursor
// positions as ordinary paging. It returns one bounded page, oldest first,
// and the session's newest handoff, found in the whole transcript, so a page
// that does not reach back to it still says who the session came from.
func (p *Platform) sessionTurns(tenant string, th threads.Thread, since, before, around string) ([]ThreadTurn, string, *threads.Handoff, error) {
	if since != "" {
		if before != "" || around != "" {
			return nil, "", nil, fmt.Errorf("%w: since cannot be combined with before or around", threads.ErrInvalid)
		}
		// Updates to older runs and feedback belong in catch-up reads even
		// when their original turns are outside the newest history page.
		all := p.turnsOf(tenant, th)
		return all, "", lastHandoff(all), nil
	}
	if around == "" {
		all := p.turnsOf(tenant, th)
		turns, next, err := turnPage(all, before, MaxTurnPage)
		return turns, next, lastHandoff(all), err
	}
	if since != "" || before != "" || len(around) > 200 {
		return nil, "", nil, fmt.Errorf("%w: around is a message or run ID and cannot be combined with since or before", threads.ErrInvalid)
	}
	all := p.turnsOf(tenant, th)
	for i, turn := range all {
		if (turn.Message == nil || turn.Message.ID != around) && (turn.Run == nil || turn.Run.ID != around) {
			continue
		}
		end := min(len(all), max(MaxTurnPage, i+1+MaxTurnPage/2))
		start := max(0, end-MaxTurnPage)
		next := ""
		if start > 0 {
			next = turnCursor(start)
		}
		return all[start:end], next, lastHandoff(all), nil
	}
	return nil, "", nil, threads.ErrNotFound
}

// lastHandoff is the newest handoff in turns, nil when there is none.
func lastHandoff(turns []ThreadTurn) *threads.Handoff {
	for i := len(turns) - 1; i >= 0; i-- {
		if m := turns[i].Message; m != nil && m.Handoff != nil {
			h := *m.Handoff
			return &h
		}
	}
	return nil
}
