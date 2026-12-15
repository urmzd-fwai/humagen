package alerts

import (
	"fmt"
	"slices"
	"strings"

	"github.com/urmzd/humagen/pkg/state"
)

// Restate changes what an alert that is still open says and who it is for:
// its title, its body and its recipients, and nothing else. The platform
// restates a suggestion when its evidence, or the person it is for, changes.
// An alert no longer open, or one that already says this to these people, is
// returned as it is.
func (e *Engine) Restate(tenant, id, title, body string, who []string) (Alert, error) {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 500 || len(body) > 10000 {
		return Alert{}, fmt.Errorf("%w: a title of at most 500 characters and a body of at most 10000 are required", ErrInvalid)
	}
	if err := validNotify(who); err != nil {
		return Alert{}, err
	}
	// A change of whom it is for refiles it in the same write
	// (recipients.go).
	return e.updateAlert(tenant, id, func(a *storedAlert) error {
		if !a.Open() || a.Title == title && a.Body == body && slices.Equal(a.Who, who) {
			return state.ErrUnchanged
		}
		a.Title, a.Body, a.Who = title, body, slices.Clone(who)
		return nil
	})
}
