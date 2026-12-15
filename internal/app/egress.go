package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/urmzd/humagen-sdk/sandbox/isolate/egress"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	poolleaser "github.com/urmzd/humagen-sdk/orchestration/isolation/isolate"
	"github.com/urmzd/humagen/pkg/spec"
)

// The egress gate (docs/reference/spec.md, Egress): sandbox's forward
// proxy, served by this process, and a sandbox instance's only way out.
// The leaser grants each lease the hosts its run's egress ceiling allows;
// this file starts the gate and carries its decisions to the audit log.

// egressGateOf is the spec's gate block, and whether the egress slot asks
// for a gate at all. The block was checked when the file was read.
func egressGateOf(l loaded) (spec.EgressGate, bool) {
	slot := l.cfg.System.Spec.Egress
	if slot.Kind != "gate" {
		return spec.EgressGate{}, false
	}
	b, _ := spec.Block[spec.EgressGate](slot)
	if b.Listen == "" {
		b.Listen = spec.DefaultEgressListen
	}
	return b, true
}

// dockerEgress refuses a gate docker instances could not use: one with no
// internal network to join, or one they would look for on their own
// loopback.
func dockerEgress(g spec.EgressGate) error {
	if g.Network == "" {
		return errors.New("egress: gate: the docker sandbox needs network, an --internal Docker network the gate is reachable on")
	}
	addr := cmp.Or(g.Address, g.Listen)
	host, _, _ := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); host == "localhost" || ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return fmt.Errorf("egress: gate: address %q is not one a docker instance can reach the gate at; give this server's address on network %s", addr, g.Network)
	}
	return nil
}

// runningGate is a started gate and how to stop it.
type runningGate struct {
	egress *poolleaser.Egress
	stop   func()
}

// startEgress listens on g.Listen now, so a port in use fails the start,
// and serves the gate there until stop. Instances reach it at g.Address,
// or where it listens when that is empty.
func startEgress(ctx context.Context, g spec.EgressGate, decisions *egressLog, log *slog.Logger) (runningGate, error) {
	ln, err := net.Listen("tcp", g.Listen)
	if err != nil {
		return runningGate{}, fmt.Errorf("egress: gate: %w", err)
	}
	gateCtx, cancelGate := context.WithCancel(ctx)
	gate := egress.New(egress.Config{
		AllowNonPublic: g.AllowNonPublic,
		OnDecision:     func(d egress.Decision) { decisions.add(gateCtx, d) },
	})
	var leased poolleaser.Gate = gate
	if decisions != nil {
		leased = endingGate{Gate: gate, decisions: decisions}
	}
	srv := &http.Server{Handler: gate, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		defer cancelGate()
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			log.Error("egress: the gate stopped: instances have no way out", "error", err)
		}
	}()
	addr := cmp.Or(g.Address, ln.Addr().String())
	log.Info("egress: gate listening", "listen", ln.Addr().String(), "address", addr, "network", g.Network)
	stop := func() {
		cancelGate()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	return runningGate{egress: &poolleaser.Egress{Gate: leased, Address: addr}, stop: stop}, nil
}

// endingGate is the gate as the leaser grants and revokes through it. A
// revoked grant is a destroyed instance, so its run makes no more requests
// and the audit log is told to record what the run did.
type endingGate struct {
	*egress.Gate
	decisions *egressLog
}

func (g endingGate) Revoke(id string) {
	req, known := g.decisions.granted(id)
	g.Gate.Revoke(id)
	if known {
		g.decisions.end(req)
	}
}

// egressLog carries the gate's decisions to the audit log, which counts
// them per run and destination, and tells it when a run's grant ends. Its
// bounded queue applies backpressure to the gate when the audit log falls
// behind, so a full queue cannot discard a decision and its attribution.
type egressLog struct {
	log    *slog.Logger
	queue  chan egressDecision
	leaser atomic.Pointer[granter]
}

// granter finds the request an egress grant was made for.
type granter interface {
	Granted(id string) (isolation.Request, bool)
}

type egressDecision struct {
	req   isolation.Request
	known bool
	d     egress.Decision
	// ended marks the end of req's grant in place of a decision.
	ended bool
}

// egressSink is where decisions go: the platform's audit log.
type egressSink interface {
	// AuditEgress counts one decision for the run req was leased for.
	AuditEgress(req isolation.Request, d egress.Decision) error
	// EndEgress records what req's run did: its grant has ended.
	EndEgress(req isolation.Request) error
}

// maxEgressQueue bounds the decisions waiting for the audit log.
const maxEgressQueue = 1024

func newEgressLog(log *slog.Logger) *egressLog {
	return &egressLog{log: log, queue: make(chan egressDecision, maxEgressQueue)}
}

// from names the leaser whose grants decisions belong to.
func (e *egressLog) from(l granter) {
	if e != nil {
		e.leaser.Store(&l)
	}
}

// granted is the request grant id was made for, while its lease is out.
func (e *egressLog) granted(id string) (isolation.Request, bool) {
	if l := e.leaser.Load(); l != nil && id != "" {
		return (*l).Granted(id)
	}
	return isolation.Request{}, false
}

// end queues the end of req's grant behind the decisions already queued.
// It never waits: with the queue full, the run's records are written when
// their window passes instead.
func (e *egressLog) end(req isolation.Request) {
	select {
	case e.queue <- egressDecision{req: req, known: true, ended: true}:
	default:
	}
}

// add is the gate's OnDecision. It finds the run the decision's grant was
// made for while the lease is still out. Stopping the gate releases calls
// waiting for a consumer that may already have stopped.
func (e *egressLog) add(ctx context.Context, d egress.Decision) {
	if e == nil {
		return
	}
	x := egressDecision{d: d}
	x.req, x.known = e.granted(d.Grant)
	select {
	case e.queue <- x:
	case <-ctx.Done():
		e.log.Warn("egress: a decision was not audited during shutdown", "run", x.req.Run, "host", d.Host)
	}
}

// run hands decisions and ended grants to sink until ctx ends.
func (e *egressLog) run(ctx context.Context, sink egressSink) {
	for {
		select {
		case <-ctx.Done():
			return
		case x := <-e.queue:
			switch {
			case x.ended:
				if err := sink.EndEgress(x.req); err != nil {
					e.log.Warn("egress: a run's requests were not audited", "run", x.req.Run, "error", err)
				}
			case !x.known:
				// No grant: a token that was never valid or was revoked.
				e.log.Warn("egress: a request with no valid grant was refused", "method", x.d.Method, "host", x.d.Host, "port", x.d.Port, "reason", x.d.Reason)
			default:
				if err := sink.AuditEgress(x.req, x.d); err != nil {
					e.log.Warn("egress: requests were not audited", "run", x.req.Run, "error", err)
				}
			}
		}
	}
}
