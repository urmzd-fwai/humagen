package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/address"
	"github.com/urmzd/humagen-sdk/orchestration/connectors"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/egressguard"
	"github.com/urmzd/humagen/pkg/feedback"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/state"
)

// surfaceRecords stores only verified native delivery handles. Keys include the
// installation; a comment in another installation never resolves by coincidence.
type surfaceRecords struct{ table *state.Table[surfaceRecord] }
type surfaceRecord struct {
	Run      string          `json:"run,omitempty"`
	Session  string          `json:"session,omitempty"`
	Message  string          `json:"message,omitempty"`
	Finding  string          `json:"finding,omitempty"`
	Channel  string          `json:"channel,omitempty"`
	Updated  time.Time       `json:"updated,omitempty"`
	Created  time.Time       `json:"created,omitempty"`
	Cursor   string          `json:"cursor,omitempty"`
	Page     int             `json:"page,omitempty"`
	Evidence *event.Feedback `json:"evidence,omitempty"`
	// Failures, Gone and Retry are kept on a poll row: how many reads of the
	// answer failed in a row, how many of those said it was deleted, and when
	// the next read may be made.
	Failures int       `json:"failures,omitempty"`
	Gone     int       `json:"gone,omitempty"`
	Retry    time.Time `json:"retry,omitzero"`
	// Row is, on a client's poll cursor, the poll row Page belongs to.
	Row string `json:"row,omitempty"`
}

func newSurfaceRecords(st state.Store) *surfaceRecords {
	if st == nil {
		st = state.NewMemory()
	}
	return &surfaceRecords{table: state.NewTable[surfaceRecord](st, "surface-deliveries")}
}
func surfaceHash(parts ...string) string {
	h := sha256.New()
	for _, s := range parts {
		fmt.Fprintf(h, "%d:%s", len(s), s)
	}
	return hex.EncodeToString(h.Sum(nil))
}
func surfaceAddress(a address.Address) string {
	b := address.Address{Connector: a.Connector, Workspace: a.Workspace, Path: append([]string(nil), a.Path...)}
	if a.Connector == "github" {
		b.Workspace = strings.ToLower(b.Workspace)
		if len(b.Path) > 0 {
			b.Path[0] = strings.ToLower(b.Path[0])
		}
		if len(b.Path) > 1 && b.Path[1] == "pull" {
			b.Path[1] = "pulls"
		}
	}
	for _, key := range []string{"thread", "comment", "review_comment"} {
		if v, _ := a.Param(key); v != "" {
			b = b.WithParam(key, v)
		}
	}
	return b.String()
}
func surfaceKey(c clients.Client, a address.Address) string {
	return "handle:" + surfaceHash(c.ID, surfaceAddress(a))
}
func (p *Platform) deliveredFor(c clients.Client) connectors.DeliveryObserver {
	return func(_ context.Context, d connectors.Delivery) error {
		current, ok := p.currentInstallation(c)
		if !ok || d.Tenant != c.Tenant || d.Message.Connector != string(c.Surface) {
			return errors.New("connector delivery: installation unavailable")
		}
		run, err := p.Runs.Get(c.Tenant, d.Run)
		if err != nil {
			return err
		}
		// Cross-surface delivery legitimately uses a different client than ingress.
		if d.Message.IsZero() || !p.surfaceOwns(current, d.Message) {
			return errors.New("connector delivery: destination outside installation")
		}
		r := surfaceRecord{Run: run.ID, Session: run.Thread, Message: d.Message.String(), Finding: d.Finding, Channel: d.Channel, Updated: p.now(), Created: run.CreatedAt}
		batch := p.surfaceRecords.table.Batch()
		batch.Put(c.Tenant, surfaceKey(c, d.Message), r)
		// A stable per-answer index bounds each poll and permits cursor pagination.
		batch.Put(c.Tenant, "poll:"+surfaceHash(c.ID)+":"+surfaceHash(d.Message.String()), r)
		if err := batch.Commit(); err != nil {
			return err
		}
		if surfaceKey(c, d.Target) == surfaceKey(c, d.Message) {
			return nil
		}
		_, err = p.surfaceRecords.table.Update(c.Tenant, surfaceKey(c, d.Target), func(old surfaceRecord, exists bool) (surfaceRecord, error) {
			if exists && (old.Created.After(r.Created) || old.Created.Equal(r.Created) && old.Run > r.Run) {
				return old, nil
			}
			return r, nil
		})
		return err
	}
}
func (p *Platform) surfaceOwns(c clients.Client, a address.Address) bool {
	if a.Connector != string(c.Surface) {
		return false
	}
	if c.Surface == clients.Slack {
		return c.Identity.Team != "" && c.Identity.Team == a.Workspace
	}
	if c.Surface == clients.GitHub {
		for _, owner := range c.Identity.Owners {
			if strings.EqualFold(owner, a.Workspace) {
				return true
			}
		}
	}
	return false
}
func (p *Platform) resolveSurface(c clients.Client, a address.Address) (surfaceRecord, bool, error) {
	current, enabled := p.currentInstallation(c)
	if !enabled || !p.surfaceOwns(current, a) {
		return surfaceRecord{}, false, nil
	}
	it, err := p.surfaceRecords.table.Lookup(c.Tenant, surfaceKey(c, a))
	if errors.Is(err, state.ErrNotFound) {
		return surfaceRecord{}, false, nil
	}
	if err != nil {
		return surfaceRecord{}, false, err
	}
	if _, err = p.Runs.Get(c.Tenant, it.Value.Run); err != nil {
		return surfaceRecord{}, false, err
	}
	return it.Value, true, nil
}
func (p *Platform) continueSurface(c clients.Client, a address.Address) bool {
	_, ok, err := p.resolveSurface(c, a)
	return err == nil && ok
}
func (p *Platform) feedbackFor(c clients.Client) connectors.FeedbackHandler {
	return connectors.FeedbackHandler{
		Resolve: func(_ context.Context, tenant string, a address.Address) (connectors.FeedbackTarget, error) {
			if tenant != c.Tenant {
				return connectors.FeedbackTarget{}, nil
			}
			r, ok, err := p.resolveSurface(c, a)
			return connectors.FeedbackTarget{Found: ok, Run: r.Run, Session: r.Session, Message: r.Message, Finding: r.Finding, Channel: r.Channel}, err
		},
		Record: func(ctx context.Context, tenant, id string, b event.Feedback) error {
			return p.recordSurfaceFeedback(ctx, c, tenant, id, "", b)
		},
		Withdraw: func(ctx context.Context, tenant, id, source string, b event.Feedback) error {
			if source == "" {
				return errors.New("feedback: withdrawal needs an original observation")
			}
			b.Removed = true
			return p.recordSurfaceFeedback(ctx, c, tenant, id, source, b)
		},
		Evidence: func(ctx context.Context, tenant, id string, b event.Feedback) error {
			return p.recordSurfaceEvidence(ctx, c, tenant, id, b)
		},
		Stop: func(ctx context.Context, tenant, run string, actor event.Actor) error {
			if _, enabled := p.currentInstallation(c); !enabled || tenant != c.Tenant || actor.ID == "" || actor.Bot {
				return errors.New("stop: installation or actor refused")
			}
			err := p.stopFromSurface(ctx, tenant, c.ID, string(c.Surface), run, actor.ID)
			if errors.Is(err, ErrForbidden) {
				// Refused is final: answering an error would have the
				// surface deliver the reaction again.
				p.log.Info("platform: a stop from a surface was refused", "surface", string(c.Surface), "tenant", tenant, "client", c.ID, "run", run, "user", actor.ID, "why", err.Error())
				return nil
			}
			if errors.Is(err, errNothingToStop) {
				return nil
			}
			return err
		},
	}
}

func (p *Platform) recordSurfaceFeedback(ctx context.Context, c clients.Client, tenant, id, source string, b event.Feedback) error {
	current, enabled := p.currentInstallation(c)
	if !enabled || tenant != c.Tenant || b.Actor.ID == "" || b.Actor.Bot {
		return errors.New("feedback: installation or actor refused")
	}
	run, err := p.Runs.Get(tenant, b.RunID)
	if err != nil {
		return err
	}
	nativeID := surfaceHash(c.ID, id)
	tag := event.Envelope{Data: event.MessagePosted{Request: event.Request{Actor: b.Actor}}}
	subject := p.surfacePerson(current, tag)
	if subject == "" {
		subject = "native:" + string(c.Surface) + ":" + surfaceHash(c.ID, b.Actor.ID)
	}
	r := feedback.Record{Run: run.ID, Subject: subject, FindingID: b.FindingID, Rating: b.Rating, Comment: b.Comment, Reason: strings.Join(b.Reasons, ",")}
	if b.Removed {
		if source != "" {
			var applied bool
			r, applied, err = p.Feedback.RemoveNativeSource(tenant, nativeID, surfaceHash(c.ID, source), r)
			if err == nil && !applied {
				return nil
			}
		} else {
			r, err = p.Feedback.RemoveNative(tenant, nativeID, r)
		}
	} else {
		r, err = p.Feedback.SaveNative(tenant, nativeID, r)
	}
	if err != nil {
		return err
	}
	b.SessionID = run.Thread
	b.Actor = event.Actor{ID: subject}
	b.Rating, b.Comment = r.Rating, r.Comment
	if r.Reason != "" {
		b.Reasons = []string{r.Reason}
	}
	if err = p.PublishFeedback(ctx, tenant, "native:"+nativeID, r.UpdatedAt, b); err != nil {
		return err
	}
	if !b.Removed {
		return p.RecordFeedbackCandidate(tenant, r)
	}
	p.RefreshGoodAsk(tenant, run.ID)
	return nil
}

// PublishFeedback publishes a persisted assessment without using the execution
// sequence. ID and timestamp must be stable on retries of the same write.
func (p *Platform) PublishFeedback(ctx context.Context, tenant, id string, at time.Time, b event.Feedback) error {
	run, err := p.Runs.Get(tenant, b.RunID)
	if err != nil {
		return err
	}
	if id == "" || at.IsZero() {
		return errors.New("feedback: missing persisted identity")
	}
	b.SessionID = run.Thread
	return p.broker.Publish(ctx, event.Envelope{ID: id, Source: "humagen://feedback", Type: event.TypeFeedback, Channel: run.Tag().Channel, Time: at, Tenant: tenant, Run: run.ID, Agent: run.Agent, Session: run.Thread, Data: b})
}

// pollSurfaceFeedback visits one bounded page per installation and tick. The
// cursor is persistent; process restarts cannot starve older delivered answers.
//
// Every process seats every client and flushes it each second, so the poll
// is claimed: a process that finds the cursor due moves its time on at the
// version it read, and only the one whose write lands reads GitHub. The
// others find the cursor fresh until the next poll is due. A poll is bound
// by the flush's own deadline, well inside feedbackPollEvery, so the claim
// holds for as long as the poll runs.
func (p *Platform) pollSurfaceFeedback(ctx context.Context, st *seat) error {
	poller, ok := st.peer.(interface {
		PollFeedback(context.Context, address.Address, int) (int, error)
	})
	if !ok || st.client.Surface != clients.GitHub {
		return nil
	}
	c := st.client
	if current, enabled := p.currentInstallation(c); !enabled || !current.AllowsEvent("reaction") {
		return nil
	}
	key := "cursor:" + surfaceHash(c.ID)
	cursor, err := p.surfaceRecords.table.Lookup(c.Tenant, key)
	found := err == nil
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return err
	}
	now := p.now()
	if now.Before(cursor.Value.Updated.Add(feedbackPollEvery)) {
		return nil
	}
	if p.beforeFeedbackClaim != nil {
		p.beforeFeedbackClaim()
	}
	claimed := cursor.Value
	claimed.Updated = now
	claim := p.surfaceRecords.table.Batch()
	if found {
		claim.PutAt(c.Tenant, key, claimed, cursor.Version)
	} else {
		claim.Create(c.Tenant, key, claimed)
	}
	if err := claim.Commit(); errors.Is(err, state.ErrConflict) {
		// Another process claimed this poll.
		return nil
	} else if err != nil {
		return err
	}
	prefix := "poll:" + surfaceHash(c.ID) + ":"
	rows, next, err := p.surfaceRecords.table.List(c.Tenant, state.Query{Prefix: prefix, After: cursor.Value.Cursor, Limit: feedbackPollPage})
	if err == nil && len(rows) == 0 && cursor.Value.Cursor != "" {
		// Past the last answer: start the next pass on this tick.
		rows, next, err = p.surfaceRecords.table.List(c.Tenant, state.Query{Prefix: prefix, Limit: feedbackPollPage})
	}
	if err != nil {
		return err
	}
	v := surfaceRecord{Updated: now, Cursor: next}
	for _, row := range rows {
		r := row.Value
		// An answer older than 30 days is no longer read, and one whose last
		// read failed waits out its backoff: the cursor passes over both.
		if now.Sub(r.Updated) >= 30*24*time.Hour || now.Before(r.Retry) {
			continue
		}
		v.Cursor = row.Key
		target, err := address.Parse(r.Message)
		if err != nil {
			return p.feedbackPollFailed(c, key, row.Key, r, v, false, err)
		}
		page := 1
		if cursor.Value.Row == row.Key && cursor.Value.Page > 1 {
			page = cursor.Value.Page
		}
		// The attempt learns what GitHub answered: the connector reports a
		// failed read only as an error.
		pollCtx, attempt := ctx, (*egressguard.Attempt)(nil)
		if st.guard != nil {
			pollCtx, attempt = st.guard.Begin(ctx)
		}
		more, err := poller.PollFeedback(pollCtx, target, page)
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				// The platform is stopping: not a failure of the answer.
				return err
			}
			return p.feedbackPollFailed(c, key, row.Key, r, v, answerGone(attempt.Refused(), target), err)
		}
		if more > 0 {
			// The same answer's next page, on the next tick.
			v.Cursor, v.Page, v.Row = cursor.Value.Cursor, more, row.Key
		}
		if r.Failures > 0 || r.Gone > 0 {
			if _, err := p.surfaceRecords.table.Update(c.Tenant, row.Key, func(cur surfaceRecord, exists bool) (surfaceRecord, error) {
				if !exists || cur.Failures == 0 && cur.Gone == 0 {
					return cur, state.ErrUnchanged
				}
				cur.Failures, cur.Gone, cur.Retry = 0, 0, time.Time{}
				return cur, nil
			}); err != nil {
				return err
			}
		}
		break
	}
	if v.Cursor == claimed.Cursor && v.Page == claimed.Page && v.Row == claimed.Row {
		// The claim already says where the poll is.
		return nil
	}
	return p.surfaceRecords.table.Put(c.Tenant, key, v)
}

// A client's feedback poll reads one delivered answer every
// feedbackPollEvery, across every process, the first that is due on a page
// of feedbackPollPage. An answer whose read failed
// waits feedbackPollBackoff, doubling to feedbackPollMaxBackoff, while the
// cursor moves on to the client's other answers. An answer is taken for
// deleted after feedbackGoneAfter reads in a row that GitHub answered 404 or
// 410 for its own reactions.
const (
	feedbackPollEvery      = 15 * time.Second
	feedbackPollPage       = 16
	feedbackPollBackoff    = 30 * time.Second
	feedbackPollMaxBackoff = 15 * time.Minute
	feedbackGoneAfter      = 3
)

// answerGone reports whether a failed poll was GitHub saying the polled
// answer, or the issue it is on, no longer exists: a read of the answer's own
// reactions answered 404 Not Found or 410 Gone. A 404 for anything else the
// poll reads, such as a file a later commit renamed, says nothing of the
// answer.
func answerGone(refused []egressguard.Refusal, target address.Address) bool {
	path, err := github.ReactionsPath(target)
	if err != nil {
		return false
	}
	for _, r := range refused {
		if r.Method != http.MethodGet || r.Status != http.StatusNotFound && r.Status != http.StatusGone {
			continue
		}
		if strings.EqualFold(r.Path, path) || strings.EqualFold(r.Path, strings.TrimSuffix(path, "/reactions")) {
			return true
		}
	}
	return false
}

// feedbackPollFailed keeps a failed read on the answer's poll row: it waits
// out a backoff there, and the cursor moves on, so one answer never holds
// the client's other answers. The feedbackGoneAfter-th answer in a row that
// says the answer is deleted removes the row, with one log line, and nothing
// reads the answer again. Until then a deleted answer is not logged.
func (p *Platform) feedbackPollFailed(c clients.Client, cursorKey, rowKey string, r, cursor surfaceRecord, gone bool, cause error) error {
	gones := 0
	if gone {
		gones = r.Gone + 1
	}
	if gones >= feedbackGoneAfter {
		if err := p.surfaceRecords.table.Delete(c.Tenant, rowKey); err != nil {
			return err
		}
		p.log.Info("platform: a delivered answer is gone from GitHub, its feedback is no longer read",
			"connector", string(c.Surface), "client", c.ID, "run", r.Run, "message", r.Message, "reads", gones)
		return p.surfaceRecords.table.Put(c.Tenant, cursorKey, cursor)
	}
	failures := r.Failures + 1
	wait := feedbackPollBackoff
	for i := 1; i < failures && wait < feedbackPollMaxBackoff; i++ {
		wait *= 2
	}
	wait = min(wait, feedbackPollMaxBackoff)
	retry := p.now().Add(wait)
	if _, err := p.surfaceRecords.table.Update(c.Tenant, rowKey, func(cur surfaceRecord, exists bool) (surfaceRecord, error) {
		if !exists {
			return cur, state.ErrUnchanged
		}
		cur.Failures, cur.Gone, cur.Retry = failures, gones, retry
		return cur, nil
	}); err != nil {
		return errors.Join(cause, err)
	}
	if err := p.surfaceRecords.table.Put(c.Tenant, cursorKey, cursor); err != nil {
		return errors.Join(cause, err)
	}
	if gone {
		return nil
	}
	return fmt.Errorf("feedback poll of run %s's answer failed (attempt %d, next in %s): %w", r.Run, failures, wait, cause)
}
