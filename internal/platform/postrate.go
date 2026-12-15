package platform

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/urmzd/humagen/pkg/rooms"
)

// ErrPostRate reports a person, or a project, posting messages faster than a
// thread takes them. A person's message starts no run, so no limit on runs
// holds it: this one does.
var ErrPostRate = errors.New("platform: too many messages")

// How fast people post in threads: each person at most
// rooms.max_messages_per_person messages a PostWindow in a workspace
// (PostsPerPerson when left out), and each project, its root included, at
// most rooms.max_messages_per_project (PostsPerProject). Kept in this
// process, at most PostBuckets windows are kept at once; past that, with
// none ended, a post is refused rather than a window forgotten.
const (
	PostWindow      = time.Minute
	PostsPerPerson  = rooms.DefaultPersonPostsPerMinute
	PostsPerProject = rooms.DefaultProjectPostsPerMinute
	PostBuckets     = 10_000
)

// postCounts keeps the post rate's counts where every process on one
// database shares them (rooms.PostgresCounters).
type postCounts interface {
	TakeAll(rates []rooms.Rate, now time.Time, window time.Duration) (refused int, retry time.Duration, err error)
}

// postRate counts the messages posted in each window, by person and by
// project. Its zero value is ready, with the default limits and its counts
// in this process.
type postRate struct {
	// perPerson and perProject are the limits. Zero is the default.
	perPerson, perProject int
	// shared, when set, keeps the counts on the stores' database, so a
	// limit holds across every replica rather than in each.
	shared postCounts

	mu      sync.Mutex
	windows map[postKey]postWindow
}

// limits are the person's and the project's limits, defaults filled.
func (r *postRate) limits() [2]int {
	limits := [2]int{r.perPerson, r.perProject}
	if limits[0] <= 0 {
		limits[0] = PostsPerPerson
	}
	if limits[1] <= 0 {
		limits[1] = PostsPerProject
	}
	return limits
}

// postRefusal is the error for a post past limits[i], which leaves room again
// after wait.
func postRefusal(i, limit int, wait time.Duration) error {
	wait = max(time.Second, wait.Round(time.Second))
	if i == 0 {
		return fmt.Errorf("%w: you have posted %d messages in the last minute; try again in %s", ErrPostRate, limit, wait)
	}
	return fmt.Errorf("%w: this project has taken %d messages in the last minute; try again in %s", ErrPostRate, limit, wait)
}

type postKey struct {
	tenant, kind, name string
}

type postWindow struct {
	start time.Time
	n     int
}

// take counts one message by a person in a project, or refuses it, saying
// which limit it would pass. Nothing is counted for a message refused.
func (r *postRate) take(tenant, person, project string, now time.Time) error {
	limits := r.limits()
	if r.shared != nil {
		// One window per key, sliding, on the stores' database: what was
		// counted on any replica counts here. A count that cannot be read
		// refuses the post.
		refused, retry, err := r.shared.TakeAll([]rooms.Rate{
			{Key: "post\x00person\x00" + tenant + "\x00" + person, Max: limits[0]},
			{Key: "post\x00project\x00" + tenant + "\x00" + project, Max: limits[1]},
		}, now, PostWindow)
		if err != nil {
			return fmt.Errorf("platform: post rate: %w", err)
		}
		if refused >= 0 {
			return postRefusal(refused, limits[refused], retry)
		}
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windows == nil {
		r.windows = map[postKey]postWindow{}
	}
	keys := [2]postKey{{tenant, "person", person}, {tenant, "project", project}}
	var next [2]postWindow
	for i, k := range keys {
		w, ok := r.windows[k]
		if !ok || now.Sub(w.start) >= PostWindow {
			w = postWindow{start: now}
		}
		if w.n >= limits[i] {
			return postRefusal(i, limits[i], w.start.Add(PostWindow).Sub(now))
		}
		w.n++
		next[i] = w
	}
	missing := func() int {
		n := 0
		for _, k := range keys {
			if _, ok := r.windows[k]; !ok {
				n++
			}
		}
		return n
	}
	if len(r.windows)+missing() > PostBuckets {
		for k, w := range r.windows {
			if now.Sub(w.start) >= PostWindow {
				delete(r.windows, k)
			}
		}
		if len(r.windows)+missing() > PostBuckets {
			return fmt.Errorf("%w: too many people are posting at once; try again in a minute", ErrPostRate)
		}
	}
	for i, k := range keys {
		r.windows[k] = next[i]
	}
	return nil
}
