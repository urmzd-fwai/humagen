// Package egressguard keeps a refused write to a surface from becoming a
// storm.
//
// A client's connector writes a run's message to its surface (a GitHub
// comment, a Slack message) and, when the write fails, leaves the message
// pending so a later flush writes it. The connector knows nothing of why a
// write failed, so a write the surface will never accept was repeated on every
// flush, for as long as the row was pending. This package decides what a
// failure means and what follows from it:
//
//   - a permanent refusal stops delivery of that one message, once, and is
//     recorded where a restart finds it;
//   - a rate limit pauses every write of the client until the time the
//     provider gives, unless it is the limit of a separate resource (see
//     Resources), which pauses only the calls that count against it;
//   - a transient failure backs off, per message and per client, with jitter
//     and a cap;
//   - enough consecutive refused writes open a circuit for the client.
//
// It owns no rendering and calls no provider. A provider says what a response
// means through a Classifier; the guard is the HTTP transport those calls go
// through, and the delivery-state store the connector keeps its pending
// messages in.
package egressguard

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Class is what a failed call means for the calls after it.
type Class string

const (
	// Permanent is a refusal no retry changes: a missing permission, a
	// resource that is gone, a body the provider will not take.
	Permanent Class = "permanent"
	// RateLimited is the provider asking for a pause.
	RateLimited Class = "rate_limited"
	// Transient is the provider or the network having a bad moment.
	Transient Class = "transient"
	// Exhausted is a transient failure repeated until the guard gave up.
	Exhausted Class = "exhausted"
)

// Refusal is one failed call, reduced to what is safe to log and to keep. It
// never holds a response body: a provider's classifier fills it from named
// fields and headers only.
type Refusal struct {
	Class    Class  `json:"class"`
	Provider string `json:"provider"`
	Method   string `json:"method"`
	// Path is the request path, without its query.
	Path   string `json:"path"`
	Status int    `json:"status,omitempty"`
	// Message and DocumentationURL are the provider's own words for the
	// refusal, length-capped.
	Message          string `json:"message,omitempty"`
	DocumentationURL string `json:"documentation_url,omitempty"`
	RequestID        string `json:"request_id,omitempty"`
	// The rate-limit headers, as sent.
	RetryAfter         string `json:"retry_after,omitempty"`
	RateLimitLimit     string `json:"ratelimit_limit,omitempty"`
	RateLimitRemaining string `json:"ratelimit_remaining,omitempty"`
	RateLimitReset     string `json:"ratelimit_reset,omitempty"`
	RateLimitResource  string `json:"ratelimit_resource,omitempty"`
	// Resource is the separate rate limit (see Resources) that this refusal
	// pauses alone, set by the classifier only when the limit is that
	// resource's and no other, as GitHub's primary search limit is. Empty
	// for a limit of the whole client, such as GitHub's secondary limits,
	// which name a resource but apply to the whole integration.
	Resource string `json:"resource,omitempty"`
	// Until is when the provider says a retry may succeed. Zero when it gave
	// no time.
	Until time.Time `json:"until,omitzero"`
	At    time.Time `json:"at,omitzero"`
	// Attempts is how many times the message was tried, on an Exhausted one.
	Attempts int `json:"attempts,omitempty"`
	// Hint tells a person how to fix the refusal, such as the permission to
	// add, when the provider's classifier knows.
	Hint string `json:"hint,omitempty"`
}

// Error describes the refusal in one line.
func (r *Refusal) Error() string { return r.String() }

// String is the one-line form used in logs and in what people are shown.
func (r Refusal) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s %s: ", r.Provider, r.Method, r.Path)
	if r.Status != 0 {
		fmt.Fprintf(&b, "%d %s", r.Status, http.StatusText(r.Status))
	} else {
		b.WriteString("no response")
	}
	if r.Message != "" {
		b.WriteString(": " + r.Message)
	}
	if r.Class == Exhausted {
		fmt.Fprintf(&b, " (gave up after %d attempts)", r.Attempts)
	}
	if r.RequestID != "" {
		b.WriteString(" (request " + r.RequestID + ")")
	}
	return b.String()
}

// Attrs is the refusal as log attributes.
func (r Refusal) Attrs() []any {
	out := []any{"class", string(r.Class), "method", r.Method, "path", r.Path, "status", r.Status}
	for _, kv := range [][2]string{
		{"message", r.Message}, {"documentation_url", r.DocumentationURL}, {"request_id", r.RequestID},
		{"hint", r.Hint}, {"retry_after", r.RetryAfter}, {"ratelimit_limit", r.RateLimitLimit}, {"ratelimit_remaining", r.RateLimitRemaining},
		{"ratelimit_reset", r.RateLimitReset}, {"ratelimit_resource", r.RateLimitResource},
	} {
		if kv[1] != "" {
			out = append(out, kv[0], kv[1])
		}
	}
	return out
}

// Blocked is a call the guard did not send.
type Blocked struct {
	Provider string
	// Reason says which rule held the call.
	Reason string
	// Until is when the rule lets a call through again. Zero for a message
	// whose delivery has stopped.
	Until time.Time
	// Last is the refusal that set the rule, when there was one.
	Last *Refusal
}

func (b *Blocked) Error() string {
	s := b.Provider + ": not sent: " + b.Reason
	if !b.Until.IsZero() {
		s += " until " + b.Until.UTC().Format(time.RFC3339)
	}
	if b.Last != nil {
		s += " (last refusal: " + b.Last.String() + ")"
	}
	return s
}

// Classifier says what a provider's response means.
type Classifier interface {
	// Provider names the surface in logs: "github", "slack".
	Provider() string
	// Write reports whether a request changes something on the surface.
	Write(*http.Request) bool
	// Classify returns nil for a call that succeeded, and otherwise the
	// refusal. It may replace the response's body, and must leave one the
	// caller can still read.
	Classify(req *http.Request, resp *http.Response, now time.Time) *Refusal
}

// Resources is implemented by a Classifier whose provider keeps some rate
// limits apart from the client's shared one, as GitHub keeps its search
// limit apart from the core limit that comments and reviews count against.
// A rate-limit refusal whose Resource is the request's own resource pauses
// only the calls that count against it, reads too, and holds no other
// write. Any other rate limit pauses every write of the client.
type Resources interface {
	// Resource names the separate rate limit a request counts against, as
	// the classifier names it in a refusal's Resource, or "" when the
	// request counts against the client's shared limit.
	Resource(*http.Request) string
}

// Health is what a client's guard would tell an operator.
type Health struct {
	// Healthy is false while writes are held, by a rate limit or an open
	// circuit, and while writes that are not a reply are refused.
	Healthy bool `json:"healthy"`
	// State is "ok", "rate_limited", "circuit_open" or "partly_refused".
	State string `json:"state"`
	// Until is when writes resume.
	Until time.Time `json:"until,omitzero"`
	// Consecutive is the number of refused writes in a row.
	Consecutive int `json:"consecutive,omitempty"`
	// Last is the refusal that set the state.
	Last *Refusal `json:"last,omitempty"`
	// Partial is the last refused write of each kind of message that is not
	// a reply, by kind ("reactions", "checks"), until one is accepted.
	Partial map[string]Refusal `json:"partial,omitempty"`
	// Accepted is the kinds whose last write this guard saw accepted.
	Accepted []string `json:"accepted,omitempty"`
}

// Merge adds the refusals kept from an earlier health, another process's
// or one from before a restart, of every kind h has no news of.
func (h Health) Merge(kept map[string]Refusal) Health {
	partial := make(map[string]Refusal, len(h.Partial)+len(kept))
	maps.Copy(partial, h.Partial)
	for kind, r := range kept {
		if _, known := partial[kind]; !known && !slices.Contains(h.Accepted, kind) {
			partial[kind] = r
		}
	}
	h.Partial = nil
	if len(partial) > 0 {
		h.Partial = partial
	}
	return h.partly()
}

// partly is h with its state "partly_refused" when writes are not held and
// some write that is not a reply is refused. Last is the latest of those.
func (h Health) partly() Health {
	if h.State != "ok" && h.State != "partly_refused" {
		return h
	}
	h.State, h.Healthy, h.Last = "ok", true, nil
	for _, r := range h.Partial {
		if h.Last == nil || r.At.After(h.Last.At) {
			h.Last = &r
		}
	}
	if h.Last != nil {
		h.State, h.Healthy = "partly_refused", false
	}
	return h
}

// Message is the health as one sentence for a person.
func (h Health) Message() string {
	until := h.Until.UTC().Format(time.RFC3339)
	last := ""
	if h.Last != nil {
		last = fmt.Sprintf(" The last refusal was %d", h.Last.Status)
		if h.Last.Message != "" {
			last += ": " + h.Last.Message
		}
		last += "."
	}
	hint := ""
	if h.Last != nil && h.Last.Hint != "" {
		hint = " " + h.Last.Hint
	}
	switch h.State {
	case "rate_limited":
		return "The provider rate limited this connection. Writes are paused until " + until + "." + last
	case "circuit_open":
		return fmt.Sprintf("The provider refused %d writes in a row. Writes are paused until %s.%s Check the connection's permissions.%s", h.Consecutive, until, last, hint)
	case "partly_refused":
		refused := make([]Refusal, 0, len(h.Partial))
		for _, kind := range slices.Sorted(maps.Keys(h.Partial)) {
			refused = append(refused, h.Partial[kind])
		}
		if len(refused) == 0 && h.Last != nil {
			refused = append(refused, *h.Last)
		}
		var b strings.Builder
		b.WriteString("The provider refused a write that is not part of a reply, such as a reaction or a check run. Replies are still sent.")
		for _, r := range refused {
			fmt.Fprintf(&b, " It refused %s %s with %d", r.Method, r.Path, r.Status)
			if r.Message != "" {
				b.WriteString(": " + r.Message)
			}
			b.WriteString(".")
			if r.Hint != "" {
				b.WriteString(" " + r.Hint)
			}
		}
		return b.String()
	}
	return "Writes are being accepted."
}
