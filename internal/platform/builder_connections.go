package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	types "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/prompts"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

const (
	ToolConnections     = "list_connections"
	ToolConnect         = "connect_connection"
	ToolWorkspacePrompt = "set_workspace_prompt"
)

func (p *Platform) builderPerson(req runtime.Request) (auth.Principal, error) {
	if !p.isHelper(req.Agent()) {
		return auth.Principal{}, ErrBuilder
	}
	_, person := p.operationPlace(req)
	if person == "" {
		return auth.Principal{}, auth.ErrForbidden
	}
	return p.byPolicy(req.Tenant, person), nil
}

// errConnectionsElsewhere is why the connection tools refuse a run: they
// work only in the person's own private conversation in the console.
var errConnectionsElsewhere = fmt.Errorf("%w: connections are listed and connected only in the person's own private conversation in the console", auth.ErrForbidden)

// connectionsNote is what the model is told when it is not offered the
// connection tools.
const connectionsNote = "These work only in the person's own private conversation in the console. " +
	"Use any personal plugin tools available in a private direct message. For account setup, send the person to Settings > Plugins."

// Personal status and consent links may reach only the initiating person in
// their current private console session, even if the builder serves others too.
func (p *Platform) builderConnectionPerson(req runtime.Request) (auth.Principal, error) {
	who, err := p.builderPerson(req)
	if err != nil || !who.Can(auth.RunsWrite) {
		return auth.Principal{}, errConnectionsElsewhere
	}
	run, person, err := p.ownPrivateConversation(req)
	if err != nil || person != who.Subject || !p.Seer(who).Run(run) {
		return auth.Principal{}, errConnectionsElsewhere
	}
	return who, nil
}

// connectionsOffered offers list_connections and connect_connection only to
// a turn where a call would work (builderConnectionPerson): elsewhere the
// model would be offered a tool that answers only "forbidden".
func (p *Platform) connectionsOffered(t *ToolTurn) error {
	if _, err := p.builderConnectionPerson(t.Request); err != nil {
		note := connectionsNote
		if link := p.consoleURL("/settings/plugins"); link != "" {
			note += " Account setup: " + link
		}
		return &notOffered{err: err, note: note}
	}
	return nil
}

func (p *Platform) builderConnectionsTool(req runtime.Request, connect bool) types.Tool {
	name, description := ToolConnections, "List connection presets, current consent and which personal plugins still need tool review. Pass a provider id to see its reviewed MCP tool names and classes. This saved list does not prove live availability or grant access."
	required := []string{}
	params := map[string]string{"provider": "Optional connection preset id for a detailed inventory"}
	if connect {
		name, description = ToolConnect, "Prepare a secure connection link for the current person. They must open the link and explicitly authorize access in the browser."
		required = []string{"provider"}
		params["provider"] = "Connection preset id"
	}
	return &types.ToolFunc{Def: types.ToolDef{Name: name, Description: description, Parameters: schema(required, params)}, Fn: func(ctx context.Context, args map[string]any) (string, error) {
		who, err := p.builderConnectionPerson(req)
		if err != nil {
			return "", err
		}
		var out any
		if connect {
			out, err = p.BeginConnection(ctx, who, arg(args, "provider"))
		} else {
			out, err = p.connectionToolStatus(who, strings.TrimSpace(arg(args, "provider")))
		}
		if err != nil {
			return "", err
		}
		// Discovery can take time. A new participant or revoked reader must not
		// receive status, endpoints or a consent link read before that change.
		if current, err := p.builderConnectionPerson(req); err != nil || current.Subject != who.Subject {
			return "", auth.ErrForbidden
		}
		raw, err := json.Marshal(out)
		return string(raw), err
	}}
}

type reviewedTool struct {
	Name  string             `json:"name"`
	Class toolprovider.Class `json:"class"`
}

type connectionToolStatus struct {
	Reviewed  []reviewedTool `json:"reviewed_tools,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
	ConnectionPreset
	ToolReview string `json:"tool_review,omitempty"`
}

func (p *Platform) connectionToolStatus(who auth.Principal, provider string) ([]connectionToolStatus, error) {
	presets, err := p.ConnectionPresets(who)
	if err != nil {
		return nil, err
	}
	own, err := p.PersonContext(who)
	if err != nil {
		return nil, err
	}
	out := make([]connectionToolStatus, 0, len(presets))
	for _, preset := range presets {
		if provider != "" && provider != preset.ID {
			continue
		}
		out = append(out, reviewedConnection(preset, own.ToolServers, provider != ""))
	}
	return out, nil
}

// Use the saved review only. Listing a connection must never contact its MCP
// or disclose credentials, schemas or instructions from tool descriptions.
func reviewedConnection(preset ConnectionPreset, servers []personctx.ToolServer, detail bool) connectionToolStatus {
	status := connectionToolStatus{ConnectionPreset: preset}
	if preset.Kind != "oauth" || !preset.Available || !preset.Connected || preset.ReconnectRequired {
		return status
	}
	status.ToolReview = "required"
	// A review can cover multiple servers. Bound the encoded inventory even
	// when a server advertises unusually long tool names.
	remaining := 8000
	seen := map[reviewedTool]bool{}
	for _, server := range servers {
		if server.OAuth != preset.ID || server.URL != preset.Endpoint || len(server.Tools) == 0 {
			continue
		}
		status.ToolReview = "reviewed"
		if !detail {
			return status
		}
		for _, tool := range server.Tools {
			entry := reviewedTool{Name: tool.Name, Class: tool.Class}
			if seen[entry] {
				continue
			}
			raw, _ := json.Marshal(entry)
			cost := requestBytes(string(raw)) + 1
			if cost > remaining {
				status.Truncated = true
				continue
			}
			remaining -= cost
			seen[entry] = true
			status.Reviewed = append(status.Reviewed, entry)
		}
	}
	return status
}

// sharedPromptApproval is the approval the tools that change shared
// instructions declare in the registry: an administrator other than the
// person asking approves every call.
func sharedPromptApproval(prompt func(ApprovalCall) string) ToolApproval {
	return ToolApproval{Mode: ApprovalAlways, Approvers: []string{"role:admin"}, SelfApproval: false, Prompt: prompt}
}

// workspacePromptPrompt words the approval of a set_workspace_prompt call.
func workspacePromptPrompt(ApprovalCall) string {
	return "Apply these shared instructions after every agent's sampled evals pass?"
}

// promptsConfigParams is what the shared prompt tools take: the whole
// prompts config, as the object it is.
func promptsConfigParams() types.ParameterSchema {
	return types.ParameterSchema{Type: types.SchemaObject, Required: []string{"config"}, Properties: map[string]types.PropertyDef{
		"config": {
			Type:        types.SchemaObject,
			Description: "The full prompts config. It replaces the one in use, so give every field that is to stay",
			Properties: map[string]types.PropertyDef{
				"platform":          {Type: types.SchemaString, Description: fmt.Sprintf("Platform instructions, at most %d characters. Leave out to use the shipped ones", prompts.MaxLayerChars)},
				"workspace":         {Type: types.SchemaString, Description: fmt.Sprintf("Workspace instructions, at most %d characters", prompts.MaxLayerChars)},
				"slack_word_budget": {Type: types.SchemaInteger, Description: "The most words an answer in Slack may hold, 1 to 2000. Leave out for the default"},
			},
		},
	}}
}

// promptsConfigArg is the shared instructions a prompt tool is given, with
// no field the config does not have.
func promptsConfigArg(args map[string]any) (prompts.Config, error) {
	var cfg prompts.Config
	raw, err := jsonArg(args, "config", types.SchemaObject)
	if err != nil {
		return cfg, err
	}
	if raw == "" {
		return cfg, fmt.Errorf("%w: config is required", ErrSandbox)
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	err = dec.Decode(&cfg)
	return cfg, err
}

func (p *Platform) builderWorkspacePromptTool(req runtime.Request) types.Tool {
	return &types.ToolFunc{Def: types.ToolDef{Name: ToolWorkspacePrompt, Description: "Change versioned shared instructions after administrator approval and sampled eval gates. Give the full prompts config as an object. Existing runs retain their pinned versions.", Parameters: promptsConfigParams()}, Fn: func(ctx context.Context, args map[string]any) (string, error) {
		who, err := p.builderPerson(req)
		if err != nil {
			return "", err
		}
		if !who.Can(auth.AgentsWrite) {
			return "", auth.ErrForbidden
		}
		cfg, err := promptsConfigArg(args)
		if err != nil {
			return "", err
		}
		settings := p.Settings(req.Tenant)
		settings.Prompts = cfg
		if err = p.SetSettingsBy(ctx, who, settings); err != nil {
			return "", err
		}
		return "Shared instructions saved; existing runs keep their pinned versions.", nil
	}}
}
