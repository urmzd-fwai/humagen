package threads

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// SetWhoAnswers sets who answers a conversation's messages that tag no
// agent: one of WhoAnswersModes, or "" for the default WhoAnswersOf derives.
// When that changes who answers, the change is recorded in the conversation
// as m, a message by the person who made it, in the same write; its text and
// WhoAnswers are the store's. It returns that message, or nil when who
// answers did not change. The record's version stays, as for the approval
// mode. A read-only conversation takes no messages to answer.
func (s *Store) SetWhoAnswers(tenantName, id, mode string, m Message, at time.Time) (Thread, *Message, error) {
	if mode != "" && !slices.Contains(WhoAnswersModes, mode) {
		return Thread{}, nil, fmt.Errorf("%w: who answers is %s", ErrInvalid, strings.Join(WhoAnswersModes, ", "))
	}
	var said *Message
	changed := false
	h, err := s.edit(tenantName, id, func(h *head, w *write) error {
		changed, said = false, nil
		if h.ReadOnly {
			return fmt.Errorf("%w: a read-only conversation takes no messages", ErrInvalid)
		}
		if h.WhoAnswers == mode {
			return state.ErrUnchanged
		}
		from, _ := WhoAnswersOf(h.Thread)
		h.WhoAnswers, changed = mode, true
		to, _ := WhoAnswersOf(h.Thread)
		if from == to {
			return nil
		}
		if h.Head >= MaxMessages {
			return fmt.Errorf("%w: it holds %d messages", ErrFull, MaxMessages)
		}
		msg := m.clone()
		msg.Text, msg.WhoAnswers = WhoAnswersText(from, to), &WhoAnswersChange{From: from, To: to}
		msg, err := posting(msg, at)
		if err != nil {
			return err
		}
		h.appendMessage(w, tenantName, id, &msg, at)
		said = &msg
		return nil
	})
	if err != nil {
		return Thread{}, nil, err
	}
	if changed {
		n := Notice{ID: id, At: at}
		if said != nil {
			n.Message = said.ID
		}
		s.tell(tenantName, n)
	}
	if said != nil {
		out := settled(*said)
		said = &out
	}
	return h.Thread, said, nil
}

// appendMessage numbers msg as the thread's next message, after its latest,
// and writes it with the record. Its poster does not join: only posting
// joins.
func (h *head) appendMessage(w *write, tenantName, id string, msg *Message, at time.Time) {
	n := h.Head + 1
	msg.ID, msg.Thread, msg.Prev = MessageID(n), id, ""
	if h.Head > 0 {
		msg.Prev = MessageID(h.Head)
	}
	if n == 1 {
		h.First = clipText(msg.Text, MaxTitle)
	}
	h.Head, h.UpdatedAt = n, at
	w.at(tenantName, messageKey(id, n), *msg, 0)
	w.said(tenantName, id, n, *msg)
}

// HandOff hands a session to another agent from now on, and records it in
// the conversation as m: a message whose Handoff names the agent that
// answered the session (Thread.Answering) and the one that answers it now,
// posted by the person who handed it. Both are written at once, at the
// version read (ErrVersion), and the version moves, as for a change of a
// default. The turns already taken keep the agent that took them. Neither
// the person who handed it off nor the agent joins by it: a person joins by
// posting, an agent by answering.
func (s *Store) HandOff(tenantName, id string, version int, m Message, at time.Time) (Thread, Message, error) {
	if m.Handoff == nil {
		return Thread{}, Message{}, fmt.Errorf("%w: a handoff names the agents it is between", ErrInvalid)
	}
	m, err := posting(m, at)
	if err != nil {
		return Thread{}, Message{}, err
	}
	var out Message
	h, err := s.edit(tenantName, id, func(next *head, w *write) error {
		switch {
		case next.Session == nil:
			return fmt.Errorf("%w: only a session is handed off", ErrInvalid)
		case next.ReadOnly:
			return fmt.Errorf("%w: an archive accepts no messages", ErrInvalid)
		case next.Version != version:
			return fmt.Errorf("%w: %q is at version %d, not %d", ErrVersion, id, next.Version, version)
		case next.Answering() != m.Handoff.From:
			return fmt.Errorf("%w: @%s answers this session, not @%s", ErrInvalid, next.Answering(), m.Handoff.From)
		case next.Head >= MaxMessages:
			return fmt.Errorf("%w: it holds %d messages", ErrFull, MaxMessages)
		}
		next.Default, next.Agents, next.Mode = m.Handoff.To, []string{m.Handoff.To}, ""
		next.Handoffs++
		next.Version++
		if err := next.validate(); err != nil {
			return err
		}
		msg := m.clone()
		next.appendMessage(w, tenantName, id, &msg, at)
		out = msg
		return nil
	})
	if err != nil {
		return Thread{}, Message{}, err
	}
	s.tell(tenantName, Notice{ID: id, Message: out.ID, At: at})
	return h.Thread, settled(out), nil
}
