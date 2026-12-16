package dataguard

import (
	"errors"
	"fmt"
	"time"
)

// MaxBytes is the most the guard inspects in one request: a chat request's
// whole body, or an embedding batch's texts together. It is the guard's own
// MAX_BYTES (deploy/data-guard/detector.py), and the one place this side
// names it. A larger request is refused here, before the guard is asked,
// and Fit keeps a chat request under it.
const MaxBytes = 65536

// MaxFields is the most separate text fields the guard reads in one chat
// request: its MAX_CHAT_TEXTS (deploy/data-guard/chat.py), counted as
// chatFields counts them. A request with more is refused here, before the
// guard is asked, and Fit keeps a chat request under it.
const MaxFields = 1024

// Reason is why a request did not go out: the guard refused it, or no
// decision was made.
type Reason string

const (
	// ReasonSize is a request over the guard's limit.
	ReasonSize Reason = "size"
	// ReasonFields is a request with more text fields than the guard reads.
	ReasonFields Reason = "fields"
	// ReasonPolicy is a request the guard's policy refused: the project
	// does not allow its destination, or it holds a finding the policy
	// keeps from that destination.
	ReasonPolicy Reason = "policy"
	// ReasonUnreadable is a request the guard cannot read completely, so
	// cannot inspect: media, encoded data, too many fields, or a format it
	// does not know.
	ReasonUnreadable Reason = "unreadable"
	// ReasonScope is a request with no project to be checked under.
	ReasonScope Reason = "scope"
	// ReasonTimeout is a guard that did not answer in time.
	ReasonTimeout Reason = "timeout"
	// ReasonUnavailable is a guard that could not be reached, failed, or
	// answered in a way that could not be verified.
	ReasonUnavailable Reason = "unavailable"
)

// Refusal is a request the guard withheld, or could not decide, and why,
// in words a person can act on. It never holds the request's content: only
// its size and the host it was for. It matches errDenied or errUnavailable
// with errors.Is, so the guard's two outcomes stay what they were.
type Refusal struct {
	Reason Reason
	// Size is the request's size in bytes, for ReasonSize. Zero when the
	// guard measured it.
	Size int
	// Fields is how many text fields the request has, for ReasonFields,
	// and MessageFields how many of them its conversation's messages take.
	Fields, MessageFields int
	// Destination is the host the request was for, where known.
	Destination string
	// Wait is how long the guard was waited for, for ReasonTimeout.
	Wait time.Duration
	// detail says more where the reason alone does not.
	detail string
}

func refused(reason Reason) *Refusal { return &Refusal{Reason: reason} }

// Unwrap returns errUnavailable for a guard that made no decision and
// errDenied for every refusal.
func (r *Refusal) Unwrap() error {
	if r.decided() {
		return errDenied
	}
	return errUnavailable
}

func (r *Refusal) decided() bool {
	return r.Reason != ReasonTimeout && r.Reason != ReasonUnavailable
}

// Error starts with the outcome, "data guard: request withheld by policy"
// or "data guard: no verified decision", then says why. The words avoid the
// phrases the Humagen SDK reads as a context window or a provider's content
// filter (agent/types.ClassifyErrorMessage), so the error is not taken for
// either.
func (r *Refusal) Error() string {
	return r.Unwrap().Error() + ": " + r.why()
}

func (r *Refusal) why() string {
	to := ""
	if r.Destination != "" {
		to = " to " + r.Destination
	}
	switch r.Reason {
	case ReasonSize:
		if r.Size > 0 {
			return fmt.Sprintf("chat request exceeds %d bytes (it was %d bytes), more than the guard inspects at once", MaxBytes, r.Size)
		}
		return "the guard refused the request" + to + " as larger than it inspects at once"
	case ReasonFields:
		return fmt.Sprintf("chat request has %d separate text fields, more than the %d the guard reads at once", r.Fields, MaxFields)
	case ReasonPolicy:
		return "the guard's policy refused the request" + to + ": the project's policy does not list this model, or the request holds a secret, a tenant name, a restricted term or personal data the guard could not redact"
	case ReasonUnreadable:
		if r.detail != "" {
			return "the guard could not read the request" + to + ": " + r.detail
		}
		return "the guard could not read the request" + to + ": it refuses images, documents, audio and files, encoded data such as long base64 text, more than 1024 separate text fields, and formats it does not know"
	case ReasonScope:
		if r.detail != "" {
			return r.detail
		}
		return "the run has no project for the guard to check its request against"
	case ReasonTimeout:
		if r.Wait > 0 {
			return fmt.Sprintf("the guard did not answer within %s; a large request takes longer to inspect", r.Wait)
		}
		return "the guard did not answer in time; a large request takes longer to inspect"
	default:
		if r.detail != "" {
			return r.detail
		}
		return "the guard could not be reached"
	}
}

// IsSize reports whether err is a request refused for its size.
func IsSize(err error) bool {
	var r *Refusal
	return errors.As(err, &r) && r.Reason == ReasonSize
}

// tooLarge reports whether err is a request refused for its size or its
// count of text fields: what Fit can make smaller.
func tooLarge(err error) bool {
	var r *Refusal
	return errors.As(err, &r) && (r.Reason == ReasonSize || r.Reason == ReasonFields)
}

// withDestination is err naming host, when err is a refusal that names no
// host yet. The refusal is copied, never changed: one may be shared.
func withDestination(err error, host string) error {
	if r, ok := err.(*Refusal); ok && r.Destination == "" {
		named := *r
		named.Destination = host
		return &named
	}
	return err
}
