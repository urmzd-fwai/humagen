package platform

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/journal"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/runs"
)

// Use real broker cursors and stop the test when a fixed backlog is handled.
type finiteUsageStream struct {
	bus.GroupStream
	remaining int
}

func (s *finiteUsageStream) Recv(ctx context.Context) (bus.Delivery, error) {
	if s.remaining == 0 {
		return bus.Delivery{}, bus.ErrClosed
	}
	s.remaining--
	return s.GroupStream.Recv(ctx)
}

func TestJournalUsageKeepsAccountingOnTheOrderedObserver(t *testing.T) {
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	const tenant, runID = "ordered", "r1"
	at := time.Now()
	tag := wire.NewEvent(wire.Raise{ID: runID, Tenant: tenant, Origin: runs.OriginAPI, Agent: "lead", At: at})
	if err := p.Runs.Record(runID, tag, 1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	publish := func(seq uint64, report event.Body) {
		t.Helper()
		e := event.Envelope{Tenant: tenant, Run: runID, Seq: seq, Time: at, Type: report.Type(), Data: report,
			Channel: tag.Channel, Source: tag.Source, Agent: tag.Agent, ID: fmt.Sprintf("%s-%d", runID, seq)}
		if err := p.broker.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	old := event.UsageCall{AccountingID: "old", PromptTokens: 10, Model: "older", ContextWindow: 100, Cost: &event.Cost{Micros: 50, Currency: "USD"}}
	newer := event.UsageCall{AccountingID: "new", PromptTokens: 50, Model: "newer", ContextWindow: 500, Cost: &event.Cost{Micros: 120, Currency: "USD"}}
	publish(10, old)
	typed, _, err := journal.Record(newer)
	if err != nil {
		t.Fatal(err)
	}
	body, err := journal.EncodeMessage(typed, nil)
	if err != nil {
		t.Fatal(err)
	}
	publish(12, body)
	runObserver := func(group string, count int) {
		t.Helper()
		sub := p.observerSubscription(group, tenant)
		member, err := p.broker.Consume(ctx, group, sub)
		if err != nil {
			t.Fatal(err)
		}
		join := func(ctx context.Context) (bus.GroupStream, error) { return p.broker.Consume(ctx, group, sub) }
		if err := p.observeTenant(ctx, group, tenant, &finiteUsageStream{GroupStream: member, remaining: count}, join); err != nil {
			t.Fatal(err)
		}
		if err := ctx.Err(); err != nil {
			t.Fatal(err)
		}
	}
	runObserver(journalMessageObserverGroup, 1)
	events, err := p.Journal.Events(tenant, []string{runID})
	if err != nil || len(events) != 1 || events[0].Type != event.TypeMessage {
		t.Fatalf("compatibility observer did not retain the typed event: %+v, %v", events, err)
	}
	before, err := p.Runs.Get(tenant, runID)
	if err != nil || before.Usage != nil || before.Spent != 0 {
		t.Fatalf("compatibility observer performed accounting: %+v, %v", before, err)
	}
	runObserver(ObserverGroup, 2)
	after, err := p.Runs.Get(tenant, runID)
	if err != nil || after.Usage == nil || after.Usage.Context == nil ||
		after.Usage.Context.Model != newer.Model || after.Usage.Context.Window != newer.ContextWindow ||
		after.Usage.Own.ModelCalls != 2 || after.Spent != 170 {
		t.Fatalf("ordered observer reported stale context or the wrong spend: %+v, %v", after, err)
	}
}
