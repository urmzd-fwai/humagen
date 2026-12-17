package platform

import (
	"fmt"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	"github.com/urmzd/humagen-sdk/agent/selector"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/internal/guardtest"
)

// Capture real native-loop requests, then drive each through each real
// protected provider adapter and Fit. The fake endpoint speaks Anthropic SSE;
// for the other adapters success means the request reached the endpoint,
// not that the fake response was understood. No network model is called.
func TestGuardedDiscoveryStressAcrossFormats(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		fields, description, long int
	}{
		{"fields", 16, 0, 0},
		{"bytes", 3, 5000, 0},
		{"long-history", 16, 0, 55},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var catalog []sdktypes.Tool
			var script [][]sdktypes.Delta
			for i := range 66 {
				name := fmt.Sprintf("lookup_area_%02d", i)
				tool := mockTool(name, fmt.Sprintf("Find area %02d. ", i)+strings.Repeat("Read the workspace. ", tc.description/20))
				for j := range tc.fields {
					tool.Def.Parameters.Properties[fmt.Sprintf("attribute_%d", j)] = sdktypes.PropertyDef{Type: "string", Description: "A described attribute."}
				}
				catalog = append(catalog, tool)
				if i%3 == 0 {
					script = append(script, agenttest.ToolCallResponse(fmt.Sprintf("s%d", i), selector.ToolSearchName, map[string]any{"query": name, "k": 3}))
				}
			}
			script = append(script, agenttest.TextResponse("Done."))
			g := newGuardedTurn(grants(catalog), catalog, script...)
			g.rev.Spec.MaxSteps = 100
			g.run(t, g.runner(t), native.Turn{Text: "Find the workspace tools."})
			calls := g.model.Requests()
			if len(calls) != len(script) {
				t.Fatalf("got %d model requests, want %d", len(calls), len(script))
			}
			for _, f := range []struct{ name, kind, model string }{
				{"anthropic", "anthropic", "claude-sonnet-5-5"},
				{"openai-chat", "openai", "gpt-4o-mini"},
				{"openai-responses", "openai", "gpt-6.2-sol"},
				{"gemini", "google", "gemini-2.5-flash"},
			} {
				t.Run(f.name, func(t *testing.T) {
					m := guardtest.Start(t)
					m.CountFields()
					registry := NewProtectedChat(m.Guard, egressscope.For, nil, nil)
					block, keys := m.Anthropic()
					switch f.kind {
					case "openai":
						block.BaseURL += "/v1"
					case "google":
						t.Setenv("GOOGLE_GEMINI_BASE_URL", block.BaseURL)
						block.BaseURL = ""
					}
					registry.Declare(f.kind, f.name, block, keys)
					cfg := Config{}
					if err := registry.configure(&cfg); err != nil {
						t.Fatal(err)
					}
					provider, err := cfg.Ext.Providers[f.name](native.Spec{Name: "humagen", Model: f.model})
					if err != nil {
						t.Fatal(err)
					}
					ctx := egressscope.Stored(t.Context(), "acme", "site")
					maxFields, maxBytes := 0, 0
					for i, c := range calls {
						msgs := make([]sdktypes.Message, 0, len(c.Messages)+tc.long*2)
						for j := range tc.long {
							id := fmt.Sprintf("old%d", j)
							msgs = append(msgs, sdktypes.AssistantMsg(sdktypes.ToolCallPart{ID: id, Name: "previous_lookup", Arguments: map[string]any{"query": "previous area"}}), sdktypes.ToolResults(sdktypes.ToolResultPart{CallID: id, Parts: []sdktypes.ToolOutputPart{sdktypes.Text(strings.Repeat("prior result ", 30))}}))
						}
						msgs = append(msgs, c.Messages...)
						before := len(m.Sent())
						stream, err := provider.Stream(ctx, sdktypes.Request{Messages: sdktypes.ForModel(msgs), Tools: c.Tools})
						if err == nil {
							for delta := range stream {
								if failure, ok := delta.(sdktypes.ErrorDelta); ok {
									err = failure.Error
								}
							}
						}
						_, decisions, _ := m.Snapshot()
						for _, d := range decisions {
							maxFields = max(maxFields, guardtest.TextFields(d.Destination, d.Document))
							maxBytes = max(maxBytes, len(d.Document))
						}
						if len(m.Sent()) == before {
							t.Fatalf("step %d not delivered; %d tools; estimate %d fields; max delivered %d fields/%d bytes; refusals %d; err=%v", i+1, len(c.Tools), dataguard.ToolFields(c.Tools), maxFields, maxBytes, m.Refused(), err)
						}
					}
					t.Logf("%d steps delivered; peak %d fields / %d bytes; %d recoverable field refusals", len(calls), maxFields, maxBytes, m.Refused())
					if maxFields > dataguard.MaxFields || maxBytes > dataguard.MaxBytes {
						t.Fatal("guard limit exceeded")
					}
				})
			}
		})
	}
}
