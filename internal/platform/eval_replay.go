package platform

import (
	"context"
	"fmt"

	evaltrace "github.com/urmzd/humagen-sdk/eval/trace"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/runs"
)

// RecordedEvalCase snapshots inputs and outcomes only after checking the source
// run's visibility in the builder's conversation. Truncated arguments cannot replay.
func (p *Platform) recordedEvalCase(tenant, own, runID, id string, checks []evals.Check) (evals.Case, error) {
	run, err := p.Runs.Get(tenant, runID)
	if err != nil || p.privateRun(run) || !p.openWork(tenant, own)(run) {
		return evals.Case{}, ErrForbidden
	}
	events, err := p.Journal.Events(tenant, []string{runID})
	if err != nil {
		return evals.Case{}, err
	}
	retrieval, err := p.recordedRetrievalFor(tenant, own, runID, run.Text)
	if err != nil {
		return evals.Case{}, err
	}
	if retrieval == nil {
		rev, err := p.Catalog().Get(context.Background(), tenant, run.Agent, run.Rev)
		if err != nil || len(rev.Spec.Sources) > 0 || len(runs.SourcesOf(wire.Meta(run.Tag()))) > 0 || len(run.Citations) > 0 {
			return evals.Case{}, fmt.Errorf("exact recorded retrieval context is unavailable for this run")
		}
	}
	c, err := evaltrace.Capture(runID, id, run.Text, checks, retrieval, events)
	if err != nil {
		return c, err
	}
	if p.cfg.ProtectedChat != nil {
		// This is the catalog at case capture, for the source run's pinned
		// revision. Do not borrow its person, credentials, or live tool group.
		rev, err := p.Catalog().Get(context.Background(), tenant, run.Agent, run.Rev)
		if err != nil {
			return evals.Case{}, fmt.Errorf("capture replay tool catalog: %w", err)
		}
		def, err := wire.EvaluationDefinition(rev.Spec)
		if err != nil {
			return evals.Case{}, err
		}
		defs, err := p.replayToolDefinitions(runtime.Request{Tenant: tenant, Definition: def})
		if err != nil {
			return evals.Case{}, err
		}
		c.Trace.ToolCatalog, err = evaltrace.NewToolCatalogSnapshot(guardedReplayPolicyVersion, def.Digest, defs)
		if err != nil {
			return evals.Case{}, err
		}
		if err := c.Trace.Validate(); err != nil {
			return evals.Case{}, err
		}
	}
	return c, nil
}
