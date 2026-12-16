package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/session"
)

// A handler told the run index has not reached its event looks again
// within its try and is handled once the index catches up, without the
// try failing.
func TestUntilFoldedWaitsForTheIndex(t *testing.T) {
	p := &Platform{cfg: Config{FoldWait: 10 * time.Second}}
	calls := 0
	handle := p.untilFolded(func(context.Context, bus.Delivery) error {
		if calls++; calls < 3 {
			return errNotFolded
		}
		return nil
	})
	if err := handle(t.Context(), bus.Delivery{}); err != nil || calls != 3 {
		t.Fatalf("handled with %v after %d calls, want nil after 3", err, calls)
	}
}

// Anything but the index is the try's at once: an empty session or a
// question's inbox item still to come holds the group no longer than a try,
// and the fold wait bounds the index's wait.
func TestUntilFoldedWaitsForNothingElse(t *testing.T) {
	for name, tc := range map[string]struct {
		wait time.Duration
		err  error
	}{
		"an empty session":          {10 * time.Second, errSessionEmpty},
		"a question not raised yet": {10 * time.Second, errQuestionNotRaised},
		"another error":             {10 * time.Second, errors.New("boom")},
		"past the wait":             {-1, errNotFolded},
	} {
		t.Run(name, func(t *testing.T) {
			p := &Platform{cfg: Config{FoldWait: tc.wait}}
			calls := 0
			handle := p.untilFolded(func(context.Context, bus.Delivery) error {
				calls++
				return tc.err
			})
			start := time.Now()
			if err := handle(t.Context(), bus.Delivery{}); !errors.Is(err, tc.err) || calls != 1 || time.Since(start) > time.Second {
				t.Fatalf("returned %v after %d calls in %s, want %v after one at once", err, calls, time.Since(start), tc.err)
			}
		})
	}
}

// A missing session names the ID. Inside session_read or session_link it
// says how to name one without guessing, as each verb allows; the runtime's
// own lookups are told the ID only.
func TestAMissingSessionIsNamedForTheVerbThatAsked(t *testing.T) {
	const id = "s_0123456789abcdef0123456789abcdef"
	for tool, want := range map[string]struct{ has, hasNot []string }{
		"session_read": {has: []string{"leave the ID out to read your own session", "Do not guess an ID"}},
		"session_link": {has: []string{"Use only an ID that a link or a tool's answer gave you", "Do not guess an ID"}, hasNot: []string{"leave the ID out"}},
		"":             {hasNot: []string{"Use only", "guess", "leave the ID out"}},
	} {
		err := sessionNotFound(tool, id)
		if !errors.Is(err, session.ErrNotFound) || !strings.Contains(err.Error(), `no session has the ID "`+id+`"`) {
			t.Fatalf("%q: %v does not name the ID as not found", tool, err)
		}
		for _, s := range want.has {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%q: %q does not say %q", tool, err, s)
			}
		}
		for _, s := range want.hasNot {
			if strings.Contains(err.Error(), s) {
				t.Errorf("%q: %q says %q", tool, err, s)
			}
		}
	}
}
