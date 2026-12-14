package platform

import (
	"context"
	"encoding/json"
	"slices"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

const (
	ToolReactToMessage    = "react_to_message"
	ToolListMessageReacts = "list_message_reactions"
)

var messageEmojis = []string{"👍", "👀", "🎉", "❤️", "✅", "🚩"}

type MessageReaction struct {
	Emoji string `json:"emoji"`
	By    string `json:"by"`
	Kind  string `json:"kind"`
	Mine  bool   `json:"mine,omitempty"`
}

func (p *Platform) SetMessageReaction(who auth.Principal, id, target, emoji, agent string, present bool) error {
	if !slices.Contains(messageEmojis, emoji) || target == "" || len(target) > 128 {
		return threads.ErrInvalid
	}
	if !who.Can(auth.RunsWrite) || !who.Can(auth.RunsRead) || !p.SeesThread(who, id) {
		return threads.ErrNotFound
	}
	_, unlockThread, err := p.lockThreadFor(context.Background(), who.Tenant, id, locks.Shared)
	if err != nil {
		return err
	}
	defer unlockThread()
	th, err := p.Threads.Get(who.Tenant, id)
	if err != nil {
		return err
	}
	if err := p.MayPost(who, Place{Project: th.Project, Thread: th.ID}); err != nil {
		return err
	}
	if !p.reactionTarget(who, id, target) {
		return threads.ErrNotFound
	}
	by := who.Subject
	if agent != "" {
		if !p.Seer(who).Agent(agent) || p.mentionRefusal(who.Tenant, p.Projects.Tree(who.Tenant), th.Project, agent) != "" {
			return auth.ErrForbidden
		}
		by = agent
	}
	return p.Threads.SetReaction(who.Tenant, id, target, threads.Reaction{Emoji: emoji, By: by, Agent: agent != ""}, present, p.now())
}

func (p *Platform) reactionTarget(who auth.Principal, id, target string) bool {
	if message, err := p.Threads.Message(who.Tenant, id, target); err == nil {
		return message.Command == nil && message.Handoff == nil && message.WhoAnswers == nil
	}
	run, err := p.Runs.Get(who.Tenant, target)
	return err == nil && run.Thread == id && run.Status == runs.Completed && p.Seer(who).Run(run)
}

// MessageReactions returns only reactions on visible turns in this thread.
func (p *Platform) MessageReactions(who auth.Principal, id string, ids []string) (map[string][]MessageReaction, error) {
	if len(ids) > 100 {
		return nil, threads.ErrInvalid
	}
	for _, target := range ids {
		if target == "" || len(target) > 128 {
			return nil, threads.ErrInvalid
		}
	}
	if !who.Can(auth.RunsRead) || !p.SeesThread(who, id) {
		return nil, threads.ErrNotFound
	}
	reactions, err := p.Threads.Reactions(who.Tenant, id, ids)
	if err != nil {
		return nil, err
	}
	out := map[string][]MessageReaction{}
	seer := p.Seer(who).Snapshot()
	names := p.shower(who.Tenant)
	for target, entries := range reactions {
		if len(entries) == 0 || !p.reactionTarget(who, id, target) {
			continue
		}
		for _, reaction := range entries {
			if reaction.Agent {
				if seer.Agent(reaction.By) {
					out[target] = append(out[target], MessageReaction{Emoji: reaction.Emoji, By: reaction.By, Kind: "agent"})
				}
			} else {
				out[target] = append(out[target], MessageReaction{Emoji: reaction.Emoji, By: names.name(reaction.By), Kind: "person", Mine: reaction.By == who.Subject})
			}
		}
	}
	return out, nil
}

func (p *Platform) reactToMessageTool(req runtime.Request) sdktypes.Tool {
	return &sdktypes.ToolFunc{Def: sdktypes.ToolDef{
		Name: ToolReactToMessage, Description: "Add or remove your emoji reaction on a message or completed answer in this conversation. A flag is a visible signal only and does not change the status or interrupt work.",
		Parameters: schema([]string{"turn", "emoji", "action"}, map[string]string{"turn": "Turn ID from list_message_reactions", "emoji": "One of 👍 👀 🎉 ❤️ ✅ 🚩", "action": "add or remove"}),
	}, Fn: func(_ context.Context, in map[string]any) (string, error) {
		who, _, th, err := p.backgroundCaller(req)
		if err != nil {
			return "", err
		}
		action := arg(in, "action")
		if action != "add" && action != "remove" {
			return "", threads.ErrInvalid
		}
		if err := p.SetMessageReaction(who, th.ID, arg(in, "turn"), arg(in, "emoji"), req.Agent(), action == "add"); err != nil {
			return "", err
		}
		return "Reaction updated.", nil
	}}
}

func (p *Platform) listMessageReactionsTool(req runtime.Request) sdktypes.Tool {
	return &sdktypes.ToolFunc{Def: sdktypes.ToolDef{
		Name: ToolListMessageReacts, Description: "List recent message and completed answer IDs with their reactions in this conversation.",
		Parameters: schema(nil, nil),
	}, Fn: func(_ context.Context, _ map[string]any) (string, error) {
		who, _, th, err := p.backgroundCaller(req)
		if err != nil {
			return "", err
		}
		if !who.Can(auth.RunsRead) || !p.SeesThread(who, th.ID) {
			return "", threads.ErrNotFound
		}
		_, turns, _, err := p.ThreadTurns(req.Tenant, th.ID, "", 30)
		if err != nil {
			return "", err
		}
		turns = p.Seer(who).Turns(th, turns)
		type recent struct {
			ID        string            `json:"id"`
			Agent     string            `json:"agent,omitempty"`
			Reactions []MessageReaction `json:"reactions,omitempty"`
		}
		out := []recent{}
		ids := []string{}
		for _, t := range turns {
			if t.Message != nil && t.Message.Handoff == nil && t.Message.Command == nil && t.Message.WhoAnswers == nil {
				out = append(out, recent{ID: t.Message.ID})
				ids = append(ids, t.Message.ID)
			} else if t.Run != nil && t.Run.Status == runs.Completed {
				out = append(out, recent{ID: t.Run.ID, Agent: t.Run.Agent})
				ids = append(ids, t.Run.ID)
			}
		}
		reactions, err := p.MessageReactions(who, th.ID, ids)
		if err != nil {
			return "", err
		}
		for i := range out {
			out[i].Reactions = reactions[out[i].ID]
		}
		b, err := json.Marshal(out)
		return string(b), err
	}}
}
