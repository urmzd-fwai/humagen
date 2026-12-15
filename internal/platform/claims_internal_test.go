package platform

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// Two processes on one database flush the same GitHub client each second,
// and read the cursor of its feedback poll in the same moment, before
// either claims the poll. Its delivered answer's reactions are read once
// each feedbackPollEvery, not once per process: the one whose claim lands
// reads them.
func TestTwoProcessesPollAFeedbackRowOnce(t *testing.T) {
	eachBackend(t, func(t *testing.T, open func() Backends) {
		fake := newGitHubFake(t)
		clock := &testClock{at: time.Unix(1_800_000_000, 0)}
		logs := &logBuffer{}
		c := githubClient(true)
		a := githubFakePlatform(t, open(), fake, clock, logs)
		sa := seatOf(t, a, c, githubTarget, "run")
		deliverAll(t, sa, githubTarget, runEvents("run", githubTarget))
		b := githubFakePlatform(t, open(), fake, clock, logs)
		sb := seatOf(t, b, c, githubTarget)
		if pollRows(t, b, c) == 0 {
			t.Fatal("the run's reply is not polled")
		}

		var arrived sync.WaitGroup
		meet := func() { arrived.Done(); arrived.Wait() }
		a.beforeFeedbackClaim, b.beforeFeedbackClaim = meet, meet
		const rounds = 4
		for range rounds {
			clock.advance(feedbackPollEvery)
			arrived.Add(2)
			var both sync.WaitGroup
			for _, x := range []struct {
				p  *Platform
				st *seat
			}{{a, sa}, {b, sb}} {
				both.Go(func() {
					if err := x.p.pollSurfaceFeedback(t.Context(), x.st); err != nil {
						t.Error(err)
					}
				})
			}
			both.Wait()
		}
		if got := fake.count(replyReactions); got != rounds {
			t.Fatalf("two processes read the reply's reactions %d times in %d polls; want %d", got, rounds, rounds)
		}
	})
}

// GitHub asks one replica to pause a client's writes. The other replica,
// on the same stores, holds that client's writes too, sends none until the
// pause ends, and then delivers.
func TestARateLimitOnOneReplicaPausesTheOther(t *testing.T) {
	eachBackend(t, func(t *testing.T, open func() Backends) {
		fake := newFakeProvider(t)
		clock := &testClock{at: time.Unix(1_800_000_000, 0)}
		var mu sync.Mutex
		limited := true
		fake.answer(func(*http.Request) (int, map[string]string, string) {
			mu.Lock()
			defer mu.Unlock()
			if !limited {
				return 0, nil, ""
			}
			return http.StatusTooManyRequests, map[string]string{"Retry-After": "30"}, secondaryLimit
		})
		c := githubClient(false)
		a := guardedPlatform(t, open(), fake, clock)
		b := guardedPlatform(t, open(), fake, clock)
		sa := seatOf(t, a, c, githubTarget, "run")
		sb := seatOf(t, b, c, githubTarget, "other")
		deliverAll(t, sa, githubTarget, runEvents("run", githubTarget))
		if got := fake.writes(); got != 1 {
			t.Fatalf("writes: %d, want the one GitHub refused", got)
		}
		until, held := sa.held()
		if !held || !until.Equal(clock.now().Add(30*time.Second)) {
			t.Fatalf("the replica GitHub asked holds %v until %s", held, until)
		}
		mu.Lock()
		limited = false
		mu.Unlock()

		// The other replica reads the pause within egressguard's recheck.
		clock.advance(5 * time.Second)
		if at, held := sb.held(); !held || !at.Equal(until) {
			t.Fatalf("the other replica holds %v until %s, want until %s", held, at, until)
		}
		deliverAll(t, sb, githubTarget, runEvents("other", githubTarget))
		for clock.now().Before(until) {
			flushTimes(t, sb, 1)
			clock.advance(time.Second)
		}
		if got := fake.writes(); got != 1 {
			t.Fatalf("the other replica wrote %d times during the pause", got-1)
		}
		clock.advance(time.Second)
		flushTimes(t, sb, 1)
		if got := fake.count(createComment); got < 2 {
			t.Fatalf("after the pause the other replica's run was not delivered: %d creates", got)
		}
	})
}
