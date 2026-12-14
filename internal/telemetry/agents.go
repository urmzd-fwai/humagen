package telemetry

import (
	"context"
	"regexp"
	"slices"

	agentotel "github.com/urmzd/humagen-sdk/agent/otel"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/turn"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/pkg/spec"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// Agents attaches scoped tracing to the turn runtime. The same private agent
// provider records SDK model and tool spans inside the selected turns.
type Agents struct {
	provider trace.TracerProvider
	cfg      spec.AgentTraceExport
}

func newAgents(provider trace.TracerProvider, cfg spec.AgentTraceExport) *Agents {
	cfg.Tenants = slices.Clone(cfg.Tenants)
	cfg.Names = slices.Clone(cfg.Names)
	return &Agents{provider: provider, cfg: cfg}
}

// NativeOptions adds the existing SDK agent, model and tool instrumentation.
func (a *Agents) NativeOptions() []native.Option {
	if a == nil {
		return nil
	}
	return []native.Option{native.WithTracing(agentotel.Config{
		TracerProvider: agentScope{a.provider},
		MeterProvider:  metricnoop.NewMeterProvider(),
		ServiceName:    "humagen/agent",
		Redactor:       func(string) string { return "agent operation failed" },
	})}
}

var opaqueRunID = regexp.MustCompile(`^r[0-9a-f]{32}$`)

// Wrap creates one span for each selected turn attempt. Retries and resumes
// can have distinct spans, while the ledger owns the final run outcome.
func (a *Agents) Wrap(next turn.Runtime) turn.Runtime {
	if a == nil {
		return next
	}
	tracer := a.provider.Tracer("humagen/turn")
	return turn.Func(func(ctx context.Context, def turn.Pinned, in turn.Input, send func(context.Context, event.Body) error) (turn.Result, error) {
		ctx = context.WithValue(ctx, sampledTurnKey{}, false)
		if len(a.cfg.Tenants) > 0 && !slices.Contains(a.cfg.Tenants, in.Tenant) ||
			len(a.cfg.Names) > 0 && !slices.Contains(a.cfg.Names, def.Name) {
			return next.Turn(ctx, def, in, send)
		}
		ctx, span := tracer.Start(ctx, "agent.turn", trace.WithNewRoot())
		defer span.End()
		if !span.IsRecording() {
			return next.Turn(ctx, def, in, send)
		}
		ctx = context.WithValue(ctx, sampledTurnKey{}, true)
		if a.cfg.RunIDs && opaqueRunID.MatchString(in.Trigger.Run) {
			span.SetAttributes(attribute.String("humagen.run.id", in.Trigger.Run))
		}
		if a.cfg.RunEvents && send != nil {
			emit := send
			send = func(ctx context.Context, body event.Body) error {
				if err := emit(ctx, body); err != nil {
					return err
				}
				if body != nil && exportableEvent(body.Type()) {
					span.AddEvent(body.Type())
				}
				return nil
			}
		}
		result, err := next.Turn(ctx, def, in, send)
		outcome := "returned"
		switch {
		case err != nil:
			outcome = "error"
			span.SetStatus(codes.Error, "")
		case result.Parked != nil:
			outcome = "parked"
		case result.Stopped != nil:
			outcome = "stopped"
		case result.Forced:
			outcome = "step_limit"
		}
		span.SetAttributes(attribute.String("humagen.turn.outcome", outcome))
		return result, err
	})
}

func exportableEvent(eventType string) bool {
	switch eventType {
	case event.TypeAction, event.TypeChildParked, event.TypeCompacted, event.TypeContextLoaded,
		event.TypeToolDone, event.TypeUsageCall, event.TypeUsageChild,
		"humagen.route.attempt", "humagen.conversion":
		return true
	default:
		return false
	}
}

type sampledTurnKey struct{}

type agentScope struct{ trace.TracerProvider }

func (a agentScope) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return agentTracer{a.TracerProvider.Tracer(name, opts...)}
}

type agentTracer struct{ trace.Tracer }

func (t agentTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if sampled, _ := ctx.Value(sampledTurnKey{}).(bool); !sampled {
		return tracenoop.NewTracerProvider().Tracer("").Start(ctx, name, opts...)
	}
	return t.Tracer.Start(ctx, name, opts...)
}
