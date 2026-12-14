package platform

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/projects"
)

// builtinSkillOwner writes the skills the platform ships, as "platform"
// writes its agents. A revision by anyone else is a person's own.
const builtinSkillOwner = "platform"

// builtinSkillTest stands where a test run's id does on a shipped revision.
// A skill is published only once it is tested; the platform's own are tested
// before they ship, so there is no run of this workspace's to name.
const builtinSkillTest = "builtin"

//go:embed builtin_skills/skill-creator.md
var skillCreatorInstructions string

//go:embed builtin_skills/agent-creator.md
var agentCreatorInstructions string

//go:embed builtin_skills/recover-context.md
var recoverContextInstructions string

//go:embed builtin_skills/verify-work.md
var verifyWorkInstructions string

//go:embed builtin_skills/write-handoff.md
var writeHandoffInstructions string

//go:embed builtin_skills/compare-sources.md
var compareSourcesInstructions string

//go:embed builtin_skills/draft-plan.md
var draftPlanInstructions string

//go:embed builtin_skills/triage-prs.md
var triagePrsInstructions string

//go:embed builtin_skills/diagnose-failure.md
var diagnoseFailureInstructions string

//go:embed builtin_skills/check-release.md
var checkReleaseInstructions string

//go:embed builtin_skills/assess-agent.md
var assessAgentInstructions string

//go:embed builtin_skills/check-access.md
var checkAccessInstructions string

//go:embed builtin_skills/reconcile-receipts.md
var reconcileReceiptsInstructions string

//go:embed builtin_skills/plan-meeting.md
var planMeetingInstructions string

// builtinSkills are the skills every workspace starts with, in its workspace
// scope. People can invoke them from the chat bar's / menu without installing
// an agent package. A skill uses the running agent's existing tool grants.
func builtinSkills() []library.Definition {
	return []library.Definition{{
		Skill: projects.Skill{
			Name:         "skill-creator",
			Description:  "Turns a task you do the same way every time into a skill. Use it when someone wants to create, draft or write a new skill, or asks how to teach the assistant a way of working.",
			ArgumentHint: "the task to turn into a skill",
			Instructions: strings.TrimSpace(skillCreatorInstructions),
		},
	}, {
		Skill: projects.Skill{
			Name:         "agent-creator",
			Description:  "Designs a new agent with you: its job, instructions, tools and tests, then saves it once you approve. Use it when someone wants to create, build or set up an agent, or asks how to get an assistant for a job.",
			ArgumentHint: "what the agent should do",
			Instructions: strings.TrimSpace(agentCreatorInstructions),
		},
	}, {
		Skill: projects.Skill{
			Name:         "recover-context",
			Description:  "Finds earlier decisions and checks current state. Use it when picking up prior work or asking what was decided and why.",
			ArgumentHint: "topic or project to recover",
			Instructions: strings.TrimSpace(recoverContextInstructions),
		},
	}, {
		Skill: projects.Skill{
			Name:         "verify-work",
			Description:  "Checks a result against the request and reports the evidence. Use it to verify a change, an artifact or a claim.",
			ArgumentHint: "result and expected behavior",
			Instructions: strings.TrimSpace(verifyWorkInstructions),
		},
	}, {
		Skill: projects.Skill{
			Name:         "write-handoff",
			Description:  "Writes a handoff that someone can resume. Use it to pass a task to another person, agent or session.",
			ArgumentHint: "work and intended recipient",
			Instructions: strings.TrimSpace(writeHandoffInstructions),
		},
		Tools: []string{ToolProjectChanges, ToolGetContext},
	}, {
		Skill: projects.Skill{
			Name:         "compare-sources",
			Description:  "Compares proposals, files or research against the same criteria and cites the evidence.",
			ArgumentHint: "sources and decision to make",
			Instructions: strings.TrimSpace(compareSourcesInstructions),
		},
		Tools: []string{ToolFileRead, ToolSavedFileContext, ToolWebSearch, ToolWebFetch},
	}, {
		Skill: projects.Skill{
			Name:         "draft-plan",
			Description:  "Turns decisions and notes into a plan with owners, dependencies and acceptance checks.",
			ArgumentHint: "goal and notes",
			Instructions: strings.TrimSpace(draftPlanInstructions),
		},
		Tools: []string{ToolProjectChanges, ToolGetContext, ToolSavedFileContext, ToolFileRead},
	}, {
		Skill: projects.Skill{
			Name:         "triage-prs",
			Description:  "Finds pull requests and explains what blocks review or merge.",
			ArgumentHint: "author, repository or review queue",
			Instructions: strings.TrimSpace(triagePrsInstructions),
		},
		Tools: []string{ToolGitHubPersonalPulls, ToolGitHubRecentMerges, "github_workflow_status", ToolGetContext},
	}, {
		Skill: projects.Skill{
			Name:         "diagnose-failure",
			Description:  "Investigates a failed session, build or job and identifies the first supported cause.",
			ArgumentHint: "failing session, check or error",
			Instructions: strings.TrimSpace(diagnoseFailureInstructions),
		},
		Tools: []string{ToolRunsSummary, ToolListAlerts, ToolGetContext, ToolFileRead, "github_workflow_status"},
	}, {
		Skill: projects.Skill{
			Name:         "check-release",
			Description:  "Checks whether a specific release reached the intended environment and works there.",
			ArgumentHint: "release and environment",
			Instructions: strings.TrimSpace(checkReleaseInstructions),
		},
		Tools: []string{ToolWebFetch, "github_workflow_status", ToolGetContext},
	}, {
		Skill: projects.Skill{
			Name:         "assess-agent",
			Description:  "Compares an agent revision with its predecessor using permissions and evaluation results.",
			ArgumentHint: "agent and intended behavior",
			Instructions: strings.TrimSpace(assessAgentInstructions),
		},
		Tools: []string{ToolListAgents, ToolReadAgent, ToolReadEvals},
	}, {
		Skill: projects.Skill{
			Name:         "check-access",
			Description:  "Explains a denied action and identifies the smallest access change needed.",
			ArgumentHint: "resource and denied action",
			Instructions: strings.TrimSpace(checkAccessInstructions),
		},
		Tools: []string{ToolConnections, ToolReadAgent},
	}, {
		Skill: projects.Skill{
			Name:         "reconcile-receipts",
			Description:  "Matches receipts to a ledger and flags duplicates and missing records.",
			ArgumentHint: "receipt sources, ledger and date range",
			Instructions: strings.TrimSpace(reconcileReceiptsInstructions),
		},
		Tools: []string{ToolFileRead, ToolSavedFileContext},
	}, {
		Skill: projects.Skill{
			Name:         "plan-meeting",
			Description:  "Finds candidate meeting times and drafts an agenda without inviting anyone.",
			ArgumentHint: "participants, duration and time window",
			Instructions: strings.TrimSpace(planMeetingInstructions),
		},
		Tools: []string{ToolFileRead, ToolSavedFileContext},
	}}
}

// ensureBuiltinSkills gives the workspace each skill the platform ships and
// keeps it current. It follows the rule the built-in agents do: a skill is
// created when the workspace has none of its name, and moved to the shipped
// text only while the platform wrote its latest revision and there is room
// to add a revision. One a person has revised is theirs.
func (p *Platform) ensureBuiltinSkills(tenant string) error {
	// A platform that ships no agents (a test's, an embedder's) ships no skills either.
	if p.SkillLibrary == nil || !p.cfg.ShipBuiltins {
		return nil
	}
	scope := library.Scope{Kind: "workspace"}
	for _, want := range builtinSkills() {
		history, err := p.SkillLibrary.History(tenant, scope, want.Name)
		if err != nil {
			return fmt.Errorf("platform: built-in skill %s: %w", want.Name, err)
		}
		expected := 0
		if n := len(history); n > 0 {
			latest := history[n-1]
			if latest.By != builtinSkillOwner {
				continue
			}
			// A nil tool limit inherits grants. An empty limit denies all.
			same := latest.Description == want.Description && latest.Instructions == want.Instructions && latest.ArgumentHint == want.ArgumentHint &&
				(latest.Tools == nil) == (want.Tools == nil) && slices.Equal(latest.Tools, want.Tools)
			if same && !latest.PublishedAt.IsZero() {
				continue
			}
			expected = latest.Version
			// A revision written but not published (a start that stopped
			// between the two) is published as it stands when it is current.
			if same {
				if err := p.publishBuiltinSkill(tenant, scope, want.Name, latest.Version); err != nil {
					return err
				}
				continue
			}
			if expected == library.MaxVersions {
				// Keep the existing revision usable without discarding history.
				continue
			}
		}
		drafted, err := p.SkillLibrary.Draft(tenant, builtinSkillOwner, scope, want, expected, nil, p.now())
		if errors.Is(err, library.ErrConflict) || errors.Is(err, library.ErrCapacity) {
			// A concurrent write won, or the workspace has no room.
			continue
		}
		if err != nil {
			return fmt.Errorf("platform: built-in skill %s: %w", want.Name, err)
		}
		if err := p.publishBuiltinSkill(tenant, scope, want.Name, drafted.Version); err != nil {
			return err
		}
	}
	return nil
}

func (p *Platform) publishBuiltinSkill(tenant string, scope library.Scope, name string, version int) error {
	if err := p.SkillLibrary.Tested(tenant, scope, name, version, builtinSkillTest); err != nil {
		return fmt.Errorf("platform: built-in skill %s: %w", name, err)
	}
	if _, err := p.SkillLibrary.Publish(tenant, builtinSkillOwner, scope, name, version, p.now()); err != nil && !errors.Is(err, library.ErrConflict) {
		return fmt.Errorf("platform: built-in skill %s: %w", name, err)
	}
	return nil
}
