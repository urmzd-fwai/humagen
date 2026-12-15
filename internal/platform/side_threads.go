package platform

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/threads"
)

// A side thread is one person's private conversation with one agent, opened
// from a session they read and post in. It starts with what the session held
// then, as a fork does (threads.Fork), and is a child session of it, so it is
// read only while its starter still reads the session it came from
// (Seer.sessionAncestorsVisible). It is its starter's alone: the record is
// private, no other person ever takes part (threads.Thread.sideHeld), and the
// session it came from shows nothing of it. Its usage is not counted under
// the session either: its SDK session opens at a place of its own. What
// the person wants the others to know they post back (BringBackResult).

// SideInput opens a side thread: the agent to talk to, the session's own
// when it is empty, and the first message to it.
type SideInput struct {
	Agent   string   `json:"agent,omitempty"`
	Text    string   `json:"text"`
	Uploads []Upload `json:"uploads,omitempty"`
}

// sideWords is why a side thread refuses to take anyone else in.
const sideWords = "a side thread is yours alone; ask others in the conversation it came from"

// OpenSideThread opens a side thread from the session id names, for the
// person who asks, and posts their first message in it. The session must be
// one they read (else threads.ErrNotFound) and may post in. Nothing is
// posted in the session.
func (p *Platform) OpenSideThread(ctx context.Context, who auth.Principal, id string, in SideInput) (SessionView, error) {
	ctx = context.WithValue(ctx, sessionReaderKey{}, who)
	if who.Kind != auth.User || who.Subject == "" {
		return SessionView{}, fmt.Errorf("%w: a side thread is a person's own", ErrForbidden)
	}
	if err := checkUploads(in.Uploads); err != nil {
		return SessionView{}, err
	}
	if err := threads.CheckText(uploadText(in.Text, in.Uploads)); err != nil {
		return SessionView{}, err
	}
	ctx, unlockThread, err := p.lockThreadFor(ctx, who.Tenant, id, locks.Shared)
	if err != nil {
		return SessionView{}, err
	}
	defer unlockThread()
	parent, err := p.SessionRecord(ctx, who, id)
	if err != nil {
		return SessionView{}, err
	}
	if _, _, _, _, err := p.author(who, nil); err != nil {
		return SessionView{}, err
	}
	if err := p.MayPost(who, Place{Project: parent.Project, Thread: parent.ID}); err != nil {
		return SessionView{}, err
	}
	switch {
	case threads.Side(parent):
		return SessionView{}, fmt.Errorf("%w: a side thread opens no side thread of its own", threads.ErrInvalid)
	case parent.ReadOnly || parent.Archive != nil:
		return SessionView{}, fmt.Errorf("%w: an archived conversation opens no side thread", threads.ErrInvalid)
	case importHistoryCut(parent, p.Settings(who.Tenant)):
		return SessionView{}, ErrImportNoHistory
	}
	agent := cmp.Or(in.Agent, parent.Session.Agent)
	if err := p.checkDefault(ctx, who.Tenant, parent.Project, agent, p.Seer(who).Agent); err != nil {
		return SessionView{}, err
	}
	through, ok := p.sideThrough(who, parent)
	if !ok {
		return SessionView{}, fmt.Errorf("%w: the conversation holds nothing to start a side thread from yet", threads.ErrInvalid)
	}
	// A long session seeds its side thread with its newest turns that fit.
	history, cut, err := p.forkHistoryOf(ctx, who, parent, through, parent.Project, true)
	if err != nil {
		return SessionView{}, err
	}
	if len(history) == 0 {
		return SessionView{}, fmt.Errorf("%w: the conversation holds nothing to start a side thread from yet", threads.ErrInvalid)
	}
	// The SDK session opens at a place of its own, not under the session
	// it came from, so the session's usage never counts the side thread's.
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return SessionView{}, err
	}
	rec, err := p.Sessions.Open(ctx, who.Tenant, session.Open{Parent: "console://" + hex.EncodeToString(b[:]), Agent: agent, Fresh: true, Channel: wire.Channel(who.Tenant)})
	if err != nil {
		return SessionView{}, err
	}
	now := p.now()
	th := threads.Thread{
		ID: rec.ID, Project: parent.Project, Channel: parent.Channel,
		Title: startTitle(SessionInput{Text: in.Text}), TitleSource: threads.TitlePlaceholder,
		Visibility: threads.Private, Default: agent, Agents: []string{agent}, CreatedBy: who.Subject,
		Session: &threads.SessionIdentity{Agent: agent, Parent: parent.ID, Side: true},
		// The seed already carries what the session continued from, so
		// Import is not set again.
		Fork: &threads.Fork{SourceThread: parent.ID, Through: through, By: who.Subject, At: now, Context: history, Cut: cut},
	}
	if _, err := p.Threads.Create(who.Tenant, th, now); err != nil {
		return SessionView{}, err
	}
	if _, err := p.PostMessage(ctx, who, rec.ID, MessageInput{Text: in.Text, Uploads: in.Uploads}); err != nil {
		return SessionView{}, err
	}
	return p.ReadSession(ctx, who, rec.ID, "", "", false)
}

// sideThrough is the newest turn of a session a side thread opened now
// starts after: its newest message, or the newest run that has ended and
// the reader may read, whichever came last.
func (p *Platform) sideThrough(who auth.Principal, th threads.Thread) (string, bool) {
	seer := p.Seer(who)
	turns := p.turnsOf(who.Tenant, th)
	for i := len(turns) - 1; i >= 0; i-- {
		switch t := turns[i]; {
		case t.Message != nil && t.Message.Thread == th.ID:
			return t.Message.ID, true
		case t.Run != nil && t.Run.Thread == th.ID && t.Run.Status.Terminal() && seer.Run(*t.Run):
			return t.Run.ID, true
		}
	}
	return "", false
}

// sideTags refuses, in a side thread, every tag but its own agent's: no
// person, expert or role is told of what is said there, and no other agent
// answers there.
func sideTags(th threads.Thread, ms []threads.Mention) []threads.Mention {
	if !threads.Side(th) {
		return ms
	}
	for i := range ms {
		m := &ms[i]
		if m.Refused != "" || m.Kind == threads.Skill || m.Kind == threads.Agent && m.Name == th.Session.Agent {
			continue
		}
		m.Refused = sideWords
	}
	return ms
}

// errSide refuses a change that would let someone else into a side thread.
var errSide = fmt.Errorf("%w: %s", threads.ErrInvalid, sideWords)
