package platform

import (
	"context"

	"github.com/urmzd/humagen/pkg/threads"
)

// Who coordinates a session (RFC 0019): the agent that answers its messages
// that tag no agent, and where that is set, as a session's Details shows it.
// It is the same default a message there inherits (defaultOf): the session's
// own, else the default of the app it came through, else its project's or
// the workspace's. With none set, the entry agent answers.

// FromEntry is where a coordinator is set when no default names one: the
// entry agent answers a message that tags nobody.
const FromEntry = "entry"

// Coordinator is who answers a session's messages that tag no agent.
type Coordinator struct {
	Agent string `json:"agent"`
	// From is where it is set: "thread" (the session's own agent, or the
	// one it was handed to), "client" (the default of the app it came
	// through), "project:<name>" (a project's default, "project:~" the
	// workspace's), or "entry" (none is set, and the entry agent answers).
	From string `json:"from"`
	// Previous is the agent the session was handed from, when its newest
	// handoff handed it to Agent: what Hand Back returns it to. It is read
	// from the whole transcript, so a page of it that does not reach back to
	// the handoff still says it, and it is left out when the reader may not
	// read that agent, as Agent is.
	Previous string `json:"previous,omitempty"`
}

// coordinatorOf is who coordinates th as seer's reader is shown it: a
// default naming an agent they may not read is passed over, as it is when
// they post (placeSeen). Nil is nobody: no default set, and no entry agent
// they may read.
func (p *Platform) coordinatorOf(ctx context.Context, seer *Seer, tenant string, th threads.Thread) *Coordinator {
	if d, _ := p.defaultOf(tenant, th, seer.threadAgents(th)); d.Agent != "" && d.Agent != Open {
		return &Coordinator{Agent: d.Agent, From: d.From}
	}
	r, err := p.Catalog().Get(ctx, tenant, p.cfg.EntryAgent, 0)
	if err != nil || !p.isEntry(r) || !seer.Agent(r.Spec.Name) {
		return nil
	}
	return &Coordinator{Agent: r.Spec.Name, From: FromEntry}
}

// handedFrom sets c's Previous from the session's newest handoff, last: the
// agent it came from, when it went to the agent that coordinates now and the
// reader may read the agent it came from.
func handedFrom(c *Coordinator, last *threads.Handoff, seer *Seer) {
	if c != nil && last != nil && last.To == c.Agent && seer.Agent(last.From) {
		c.Previous = last.From
	}
}
