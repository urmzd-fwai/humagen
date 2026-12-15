package platform

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/operations"
)

func reminderSetting(value *int) string {
	if value == nil {
		return "inherit"
	}
	return strconv.Itoa(*value)
}

func (p *Platform) operationReminderDelay(tenant, agent string, blocked bool) time.Duration {
	value := 4 * 60 * 60
	if blocked {
		value = 2 * 60 * 60
	}
	for _, name := range []string{"", agent} {
		control, err := p.AgentControl(tenant, name)
		if err != nil {
			// The defaults stand in until the control can be read.
			p.log.Error("platform: agent control could not be read", "error", err)
		}
		configured := control.ReminderAfterSeconds
		if blocked {
			configured = control.BlockedReminderAfterSeconds
		}
		if configured != nil {
			value = *configured
		}
	}
	return time.Duration(value) * time.Second
}

// reconcileOperationReminders uses persisted inbox causes as its durable
// timers. It neither invents a question nor approves or restarts any work.
//
// A pass reads one page of each workspace's open messages and decides from
// the page alone which could be due: one Remind would change (MayRemind),
// whose time plus its agent's delay has passed. Only for those does it read
// more: whether the run still waits on the question, or whether the
// operation still needs a person. A message reminded once, or not due yet,
// costs nothing beyond its row in the page.
func (p *Platform) reconcileOperationReminders(ctx context.Context) {
	at := p.now()
	tenants, err := p.Inbox.Tenants()
	if err != nil {
		p.log.Warn("platform: operation reminders could not list workspaces; the next pass tries again", "error", err)
	}
	for _, tenant := range tenants {
		after := ""
		if cursor, ok := p.operationReminderCursor.Load(tenant); ok {
			after = cursor.(string)
		}
		messages, next, err := p.Inbox.OpenPage(tenant, after, operations.MaxResults)
		if err != nil {
			p.log.Warn("platform: operation reminders could not read the inbox; the next pass tries again", "tenant", tenant, "error", err)
			continue
		}
		p.operationReminderCursor.Store(tenant, next)
		// Each agent's delay is read once a pass, however many messages
		// name it.
		delays := map[reminderFor]time.Duration{}
		delay := func(agent string, blocked bool) time.Duration {
			k := reminderFor{agent, blocked}
			d, ok := delays[k]
			if !ok {
				d = p.operationReminderDelay(tenant, agent, blocked)
				delays[k] = d
			}
			return d
		}
		for _, message := range messages {
			if !message.MayRemind(at) {
				continue
			}
			for _, part := range message.Parts {
				if part.State != inbox.PartOpen {
					continue
				}
				var agent string
				base := message.At
				blocked := false
				switch {
				case part.Question != nil:
					q := part.Question
					agent = q.Agent
					if agent == "" {
						agent = message.Source.Agent
					}
					// The run's question was asked at AskedAt (the inbox
					// copies it from the question), and the message was
					// raised after. A reminder cannot be due before the
					// earlier of the two plus the delay, so the run's open
					// questions are read only once one may be.
					earliest := message.At
					if !q.AskedAt.IsZero() && q.AskedAt.Before(earliest) {
						earliest = q.AskedAt
					}
					if d := delay(agent, false); d <= 0 || at.Before(earliest.Add(d)) {
						continue
					}
					// A run parked on a batch waits on several questions at
					// once: the reminder is for this one while it is open.
					open, err := p.rt.PendingQuestions(ctx, tenant, q.Run)
					i := slices.IndexFunc(open, func(x event.Question) bool { return x.ID == q.ID })
					if err != nil || i < 0 || (!open[i].ExpiresAt.IsZero() && !at.Before(open[i].ExpiresAt)) {
						continue
					}
					pending := open[i]
					if !pending.At.IsZero() {
						base = pending.At
					} else if !q.AskedAt.IsZero() {
						base = q.AskedAt
					}
				case part.Operation != nil:
					blocked = true
					op := part.Operation
					version := 0
					if op.Kind == "assignment" {
						a, ok, err := p.Operations.Assignment(tenant, op.ID)
						if err != nil || !ok || (a.State != operations.Blocked && a.State != operations.NeedsPerson) {
							continue
						}
						version = a.Version
						agent = a.Agent
					} else if op.Kind == "handoff" {
						h, ok, err := p.Operations.Handoff(tenant, op.ID)
						if err != nil || !ok || (h.State != operations.Blocked && h.State != operations.NeedsPerson) {
							continue
						}
						version = h.Version
						agent = h.From
					} else {
						continue
					}
					if message.Key != "operation:"+op.Kind+":"+op.ID+":"+strconv.Itoa(version) {
						continue
					}
				default:
					continue
				}
				d := delay(agent, blocked)
				if d <= 0 || at.Before(base.Add(d)) {
					continue
				}
				if _, _, err := p.Inbox.Remind(tenant, message.ID, at); err != nil {
					p.log.Error("platform: operation reminder could not be kept", "error", err)
				}
				break
			}
		}
	}
}

// reminderFor is whose reminder delay a pass has read: an agent's, for a
// question or for blocked work.
type reminderFor struct {
	agent   string
	blocked bool
}
