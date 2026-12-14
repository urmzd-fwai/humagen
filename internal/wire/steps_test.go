package wire

import (
	"errors"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/event"
)

// An agent's step limit is kept with its revision and read from an
// .agent.md file's metadata, changes the hash only when set, and takes 0
// (the platform's default) to MaxStepsLimit.
func TestAnAgentsStepLimitIsKeptWithItsRevision(t *testing.T) {
	spec := AgentSpec{Name: "reader", Provider: "anthropic", Model: "claude-sonnet-5-5", SystemPrompt: "Read.", MaxSteps: 32}
	plain := spec
	plain.MaxSteps = 0
	if spec.Normalize().Hash() == plain.Normalize().Hash() {
		t.Fatal("a step limit kept the hash")
	}
	rec, err := RecordOf(spec.Normalize(), 1)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := RevisionOf(rec, 1)
	if err != nil || rev.Spec.MaxSteps != 32 {
		t.Fatalf("read back %d, %v", rev.Spec.MaxSteps, err)
	}
	if rec, err = RecordOf(plain.Normalize(), 2); err != nil {
		t.Fatal(err)
	}
	if rev, err = RevisionOf(rec, 2); err != nil || rev.Spec.MaxSteps != 0 {
		t.Fatalf("no step limit = %d, %v", rev.Spec.MaxSteps, err)
	}
	file := "---\napiVersion: humagen/v1\nname: reader\nversion: 1.0.0\nmodel:\n  use: anthropic/claude-sonnet-5-5\nmetadata:\n  humagen_max_steps: \"24\"\n---\nRead.\n"
	if s, err := SpecOfAgentFile(file, DefinitionPolicy{}); err != nil || s.MaxSteps != 24 {
		t.Fatalf("an .agent.md file's step limit = %d, %v", s.MaxSteps, err)
	}
	bad := "---\napiVersion: humagen/v1\nname: reader\nversion: 1.0.0\nmodel:\n  use: anthropic/claude-sonnet-5-5\nmetadata:\n  humagen_max_steps: many\n---\nRead.\n"
	if _, err := SpecOfAgentFile(bad, DefinitionPolicy{}); !errors.Is(err, ErrInvalidAgent) {
		t.Fatalf("a step limit that is not a number = %v", err)
	}
	for _, n := range []int{-1, MaxStepsLimit + 1} {
		s := plain
		s.MaxSteps = n
		if err := s.Validate(); !errors.Is(err, ErrInvalidAgent) {
			t.Errorf("max_steps %d = %v", n, err)
		}
	}
	for _, n := range []int{0, 1, MaxStepsLimit} {
		s := plain
		s.MaxSteps = n
		if err := s.Validate(); err != nil {
			t.Errorf("max_steps %d = %v", n, err)
		}
	}
}

// A completed run's forced answer keeps its flag and reason through the
// lifecycle the journal stores.
func TestACompletedLifecycleKeepsAForcedAnswer(t *testing.T) {
	body := event.Completed{Attempt: 1, Text: "Partial.", Forced: true, ForcedReason: "agent: max iterations reached"}
	l, err := LifecycleOf(event.Envelope{Type: event.TypeCompleted, Data: body})
	if err != nil {
		t.Fatal(err)
	}
	back, err := LifecycleBody(event.TypeCompleted, l)
	if err != nil || back != body {
		t.Fatalf("round trip = %+v, %v, want %+v", back, err, body)
	}
}
