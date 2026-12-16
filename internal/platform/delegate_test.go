package platform_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/wire"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/runs"
)

// gated is a scripted model that does not answer until it is let through, so
// a test can hold a run in flight for as long as it needs to.
type gated struct {
	*agenttest.ScriptedProvider
	gate <-chan struct{}
}

func (g *gated) Stream(ctx context.Context, req sdktypes.Request) (<-chan sdktypes.Delta, error) {
	select {
	case <-g.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return g.ScriptedProvider.Stream(ctx, req)
}

// cast is the agents of one test: what each one's model says, turn by turn,
// who it may call, which tools it holds, and which are held until released.
type cast struct {
	models  sync.Map
	talking sync.Map
	says    map[string][][]sdktypes.Delta
	spawn   map[string][]string
	tools   map[string][]string
	gates   map[string]chan struct{}
	once    map[string]*sync.Once
	// shape sets anything else on an agent's spec: what waits for approval,
	// and who may answer.
	shape map[string]func(*wire.AgentSpec)
	// continues keeps one script per agent across the models built for it,
	// so a run that parks and resumes in a new attempt carries on where its
	// script left off rather than starting it again.
	continues bool
	scripts   map[string]*agenttest.ScriptedProvider
	// talks are agents whose first run says something and then never
	// finishes its model call, until the call is cancelled.
	talks map[string]talk
	// errs makes an agent's model fail: call i of each model built for the
	// agent fails with errs[i], and a nil entry answers as says has it.
	errs map[string][]error

	mu sync.Mutex
	// instances counts the models built for each agent: one per run.
	instances map[string]int
	// cut is closed when a talking agent's held model call is cancelled.
	cut map[string]chan struct{}
	// sent is every request each agent's model was sent, flattened to text.
	sent map[string][]string
	// raw is every request each agent's model was sent, as it was sent.
	raw map[string][]sdktypes.Request
	// shown is what every request showed each agent's model.
	shown map[string][]modelTurn
	// schemas is every response schema each agent's model was asked for.
	schemas map[string][]*sdktypes.ParameterSchema
	// freeText are agents whose model gives no structured output.
	freeText map[string]bool
	// described is the description of each tool each agent's model was
	// offered, by agent and tool, as last offered.
	described map[string]map[string]string
}

// description is the description an agent's model was last offered a tool
// with.
func (c *cast) description(agent, tool string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.described[agent][tool]
}

// talk is a model that answers its first scripted turns, then starts saying
// text and holds the call open until its context is cancelled. Only the
// agent's first run talks. Every later run is the scripted turns after them.
type talk struct {
	after int
	text  string
}

func (c *cast) release(agent string) { c.once[agent].Do(func() { close(c.gates[agent]) }) }

// interrupted reports whether a talking agent's held model call was cancelled.
func (c *cast) interrupted(agent string) bool {
	select {
	case <-c.cut[agent]:
		return true
	default:
		return false
	}
}

// requests returns what an agent's model has been sent, oldest first.
func (c *cast) requests(agent string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.sent[agent])
}

// rawRequests returns the requests an agent's model has been sent, as they
// were sent, oldest first.
func (c *cast) rawRequests(agent string) []sdktypes.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.raw[agent])
}

// modelTurn is what one request showed a model beside its text: the tools it
// was offered, and how many tool calls and tool results its messages held.
type modelTurn struct {
	tools                  []string
	toolCalls, toolResults int
}

// turns is every request each agent's model was sent, as what it showed.
func (c *cast) turns(agent string) []modelTurn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.shown[agent])
}

// offered is the tools an agent's model was offered on its latest request.
func (c *cast) offered(agent string) []string {
	turns := c.turns(agent)
	if len(turns) == 0 {
		return nil
	}
	return turns[len(turns)-1].tools
}

// recorded keeps what a model is sent, for a test to read.
type recorded struct {
	sdktypes.Provider
	c     *cast
	agent string
}

func (r *recorded) Stream(ctx context.Context, req sdktypes.Request) (<-chan sdktypes.Delta, error) {
	r.c.mu.Lock()
	r.c.sent[r.agent] = append(r.c.sent[r.agent], fmt.Sprintf("%+v", req.Messages.All()))
	r.c.raw[r.agent] = append(r.c.raw[r.agent], req)
	shown := modelTurn{}
	for _, d := range req.Tools {
		shown.tools = append(shown.tools, d.Name)
		if r.c.described[r.agent] == nil {
			r.c.described[r.agent] = map[string]string{}
		}
		r.c.described[r.agent][d.Name] = d.Description
	}
	for _, m := range req.Messages.All() {
		switch m := m.(type) {
		case sdktypes.AssistantMessage:
			for _, part := range m.Parts {
				if _, ok := part.(sdktypes.ToolCallPart); ok {
					shown.toolCalls++
				}
			}
		case sdktypes.UserMessage:
			for _, part := range m.Parts {
				if _, ok := part.(sdktypes.ToolResultPart); ok {
					shown.toolResults++
				}
			}
		case sdktypes.SystemMessage:
			for _, part := range m.Parts {
				if _, ok := part.(sdktypes.ToolResultPart); ok {
					shown.toolResults++
				}
			}
		}
	}
	r.c.shown[r.agent] = append(r.c.shown[r.agent], shown)
	if req.Schema != nil {
		r.c.schemas[r.agent] = append(r.c.schemas[r.agent], req.Schema)
	}
	r.c.mu.Unlock()
	return r.Provider.Stream(ctx, req)
}

// SupportsSchema is structured output, which every scripted model gives
// unless its agent is one of the cast's freeText.
func (r *recorded) SupportsSchema() bool {
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	return !r.c.freeText[r.agent]
}

// talker is a talk's model for one run.
type talker struct {
	*agenttest.ScriptedProvider
	at      int
	text    string
	calls   atomic.Int32
	cut     chan struct{}
	once    *sync.Once
	started func()
}

func (t *talker) Stream(ctx context.Context, req sdktypes.Request) (<-chan sdktypes.Delta, error) {
	if int(t.calls.Add(1)) <= t.at {
		return t.ScriptedProvider.Stream(ctx, req)
	}
	out := make(chan sdktypes.Delta)
	go func() {
		defer close(out)
		for _, d := range []sdktypes.Delta{
			sdktypes.PartStart{Index: 0, Kind: sdktypes.KindText},
			sdktypes.PartDelta{Index: 0, Text: t.text},
		} {
			select {
			case out <- d:
			case <-ctx.Done():
				t.once.Do(func() { close(t.cut) })
				return
			}
		}
		if t.started != nil {
			t.started()
		}
		<-ctx.Done()
		t.once.Do(func() { close(t.cut) })
	}()
	return out, nil
}

func tagging(agent, text string) []sdktypes.Delta {
	return agenttest.ToolCallResponse("call-"+agent, platform.ToolAgent, map[string]any{"agent": agent, "title": "Ask " + agent, "brief": text})
}

// handing is a background agent call: the work is handed to agent and the
// caller carries on.
func handing(id, agent, text string) []sdktypes.Delta {
	return agenttest.ToolCallResponse(id, platform.ToolAgent, map[string]any{"agent": agent, "title": "Hand to " + agent, "brief": text, "background": true})
}

func say(text string) []sdktypes.Delta { return agenttest.TextResponse(text) }

// stage runs a platform whose agents are a cast.
func stage(t *testing.T, c *cast, cfg platform.Config) *platform.Platform {
	t.Helper()
	c.once = map[string]*sync.Once{}
	for name := range c.gates {
		c.once[name] = &sync.Once{}
	}
	c.instances, c.cut, c.sent = map[string]int{}, map[string]chan struct{}{}, map[string][]string{}
	c.raw = map[string][]sdktypes.Request{}
	c.schemas = map[string][]*sdktypes.ParameterSchema{}
	c.shown = map[string][]modelTurn{}
	c.described = map[string]map[string]string{}
	c.scripts = map[string]*agenttest.ScriptedProvider{}
	cutOnce := map[string]*sync.Once{}
	for name := range c.talks {
		c.cut[name], cutOnce[name] = make(chan struct{}), &sync.Once{}
	}
	cfg.Workspace = t.TempDir()
	if cfg.StopGrace == 0 {
		cfg.StopGrace = 2 * time.Second
	}
	cfg.AgentOptions = []native.Option{native.WithProvider(native.ProviderOffline, func(spec native.Spec) (sdktypes.Provider, error) {
		c.mu.Lock()
		c.instances[spec.Name]++
		first := c.instances[spec.Name] == 1
		c.mu.Unlock()
		says := c.says[spec.Name]
		if tk, talks := c.talks[spec.Name]; talks {
			if first {
				return &recorded{c: c, agent: spec.Name, Provider: &talker{
					ScriptedProvider: &agenttest.ScriptedProvider{Responses: says[:tk.after]},
					at:               tk.after, text: tk.text, cut: c.cut[spec.Name], once: cutOnce[spec.Name],
					started: func() { c.talking.Store(spec.Name, true) },
				}}, nil
			}
			says = says[tk.after:]
		}
		scripted := &agenttest.ScriptedProvider{Responses: says, Errors: c.errs[spec.Name]}
		if c.continues {
			c.mu.Lock()
			if c.scripts[spec.Name] == nil {
				c.scripts[spec.Name] = scripted
			}
			scripted = c.scripts[spec.Name]
			c.mu.Unlock()
		}
		c.models.Store(spec.Name, scripted)
		if gate, held := c.gates[spec.Name]; held {
			return &recorded{c: c, agent: spec.Name, Provider: &gated{ScriptedProvider: scripted, gate: gate}}, nil
		}
		return &recorded{c: c, agent: spec.Name, Provider: scripted}, nil
	})}
	p, err := platform.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	t.Cleanup(func() {
		// Nothing may still be held when the platform is asked to stop.
		for name := range c.gates {
			c.release(name)
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("platform shutdown: %v", err)
		}
	})
	for name := range c.says {
		if platform.IsBuiltin(name) {
			continue
		}
		spec := wire.AgentSpec{
			Name: name, Model: "offline", Provider: "offline", SystemPrompt: "x",
			Tools: c.tools[name], Access: wire.Access{Spawn: c.spawn[name]},
		}
		if shape := c.shape[name]; shape != nil {
			shape(&spec)
		}
		if _, err := p.Agents.Create(ctx, tenant, spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// called waits for a run of an agent under a root to reach a status. It
// returns as soon as one does; the wait is long because a loaded runner
// takes seconds over a tree of calls.
func called(t *testing.T, p *platform.Platform, root, agent string, want runs.Status) runs.Run {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		tree, _ := p.Runs.Tree(tenant, root)
		for _, r := range tree {
			if r.Agent == agent && r.ID != root && r.Status == want {
				return r
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no run of %s reached %q under %s: %+v", agent, want, root, tree)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// An agent that tags another gets a run for it: its own id, events and record,
// attached to the caller, in the caller's conversation.
func TestATaggedAgentIsARunOfItsOwn(t *testing.T) {
	p := stage(t, &cast{
		says: map[string][][]sdktypes.Delta{
			"lead":   {tagging("helper", "Count the failing tests"), say("The helper counted three.")},
			"helper": {say("Three tests fail.")},
		},
		spawn: map[string][]string{"lead": {"helper"}},
	}, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}})

	first, err := p.Converse(t.Context(), tenant, platform.Turn{ID: "api-1", Agent: "lead", Text: "How are the tests?"})
	if err != nil {
		t.Fatal(err)
	}
	lead := await(t, p, first.ID, runs.Completed)
	if lead.Answer != "The helper counted three." || lead.Calls != 1 {
		t.Fatalf("lead = %q after %d calls", lead.Answer, lead.Calls)
	}
	helper := called(t, p, lead.ID, "helper", runs.Completed)
	if helper.Parent != lead.ID || helper.Root != lead.ID || helper.Depth != 1 || helper.Lifecycle != runs.Attached ||
		helper.Thread != lead.Thread || helper.Text != "Count the failing tests" || helper.Answer != "Three tests fail." {
		t.Fatalf("helper = %+v", helper)
	}
	// It has a record of its own, and the caller's stream says which run it was.
	if own := kept(p.Journal.Events(tenant, []string{helper.ID})); len(own) < 2 {
		t.Fatalf("the helper's run has %d events", len(own))
	}
	named := false
	for _, e := range kept(p.Journal.Events(tenant, []string{lead.ID})) {
		named = named || (e.Type == event.TypeAction && strings.Contains(wire.JSONOf(e), helper.ID))
	}
	if !named {
		t.Fatal("the caller's stream never said which run it started")
	}
}

// A delegated run is nobody's to take down: it outlives the run that started
// it, and its answer goes to the inbox. What it attaches dies with it alone.
func TestADelegatedRunIsIndependent(t *testing.T) {
	c := &cast{
		says: map[string][][]sdktypes.Delta{
			"lead": {
				handing("c1", "worker", "Write the long report"),
				tagging("mid", "Wait here"),
				say("unreachable"),
			},
			"worker": {say("The report is written.")},
			"mid":    {say("unreachable")},
		},
		spawn: map[string][]string{"lead": {"worker", "mid"}},
		gates: map[string]chan struct{}{"worker": make(chan struct{}), "mid": make(chan struct{})},
	}
	p := stage(t, c, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}})
	ctx := t.Context()
	first, err := p.Converse(ctx, tenant, platform.Turn{ID: "api-1", Agent: "lead", Text: "Start"})
	if err != nil {
		t.Fatal(err)
	}
	worker := called(t, p, first.ID, "worker", runs.Running)
	mid := called(t, p, first.ID, "mid", runs.Running)
	if worker.Lifecycle != runs.Delegated || mid.Lifecycle != runs.Attached || worker.Root != first.ID || worker.Parent != first.ID {
		t.Fatalf("worker = %+v, mid = %+v", worker, mid)
	}
	// The call answered at once that the work was launched, and the run it
	// started carries the call's id.
	if worker.CallID != "htu_"+first.ID+"_1" {
		t.Fatalf("the delegated run's call id = %q", worker.CallID)
	}
	within(t, "the background call answered that the work was launched", func() bool {
		held, _ := p.Journal.Events(tenant, []string{first.ID})
		for _, e := range held {
			if done, ok := e.Data.(event.ToolDone); ok && done.Name == platform.ToolAgent {
				var out struct{ Status, Agent, Run string }
				return json.Unmarshal([]byte(done.Result), &out) == nil && out.Status == "launched" && out.Agent == "worker" && out.Run == worker.ID
			}
		}
		return false
	})

	if _, err := p.StopRun(ctx, admin, first.ID); err != nil {
		t.Fatal(err)
	}
	await(t, p, mid.ID, runs.Stopped)
	if r, _ := p.Runs.Get(tenant, worker.ID); r.Status != runs.Running {
		t.Fatalf("the delegated run is %s after its caller was stopped, want still running", r.Status)
	}

	c.release("worker")
	done := await(t, p, worker.ID, runs.Completed)
	if done.Answer != "The report is written." {
		t.Fatalf("worker = %q", done.Answer)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		page, _, _ := p.InboxPage(admin, inbox.Query{Kind: inbox.KindResult})
		if len(page) == 1 {
			m := page[0]
			if m.Source.Run != worker.ID || m.Source.Thread != first.ID || m.Parts[0].Text != "The report is written." || m.From.Name != "worker" {
				t.Fatalf("result message = %+v", m)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the delegated run's answer never reached the inbox: %+v", page)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// What a delegated run attaches belongs to it, not to whoever delegated.
func TestAttachedToADelegateDiesWithTheDelegate(t *testing.T) {
	c := &cast{
		says: map[string][][]sdktypes.Delta{
			"lead":   {handing("c1", "worker", "Take this on"), say("Handed over.")},
			"worker": {tagging("leaf", "Help me"), say("unreachable")},
			"leaf":   {say("unreachable")},
		},
		spawn: map[string][]string{"lead": {"worker"}, "worker": {"leaf"}},
		gates: map[string]chan struct{}{"leaf": make(chan struct{})},
	}
	p := stage(t, c, platform.Config{Limits: call.Limits{MaxDepth: 3, MaxFanOut: 4}})
	ctx := t.Context()
	first, err := p.Converse(ctx, tenant, platform.Turn{ID: "api-1", Agent: "lead", Text: "Start"})
	if err != nil {
		t.Fatal(err)
	}
	// The caller does not wait for what it delegated.
	lead := await(t, p, first.ID, runs.Completed)
	if lead.Answer != "Handed over." || lead.Finishing {
		t.Fatalf("lead = %+v", lead)
	}
	worker := called(t, p, first.ID, "worker", runs.Running)
	leaf := called(t, p, first.ID, "leaf", runs.Running)
	if leaf.Parent != worker.ID || leaf.Root != first.ID {
		t.Fatalf("leaf = %+v", leaf)
	}
	if _, err := p.StopRun(ctx, admin, worker.ID); err != nil {
		t.Fatal(err)
	}
	await(t, p, leaf.ID, runs.Stopped)
	if r, _ := p.Runs.Get(tenant, first.ID); r.Status != runs.Completed {
		t.Fatalf("stopping the delegate changed its caller to %s", r.Status)
	}
}

// A run that has answered is not done while a run attached to it is still
// working, and is done the moment the last of them is.
func TestACallerWaitsForWhatIsAttached(t *testing.T) {
	c := &cast{
		says: map[string][][]sdktypes.Delta{
			"lead":   {say("My part is done.")},
			"helper": {say("Mine too.")},
		},
		spawn: map[string][]string{"lead": {"helper"}},
		gates: map[string]chan struct{}{"lead": make(chan struct{}), "helper": make(chan struct{})},
	}
	p := stage(t, c, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}})
	ctx := t.Context()
	first, err := p.Converse(ctx, tenant, platform.Turn{ID: "api-1", Agent: "lead", Text: "Start"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, first.ID, runs.Running)
	// Attached from outside the turn, the way the calls route does it.
	child, err := p.Call(ctx, tenant, first.ID, call.Request{Key: "k1", Agent: "helper", Text: "Your part", Mode: call.Subagent})
	if err != nil {
		t.Fatal(err)
	}
	c.release("lead")
	deadline := time.Now().Add(5 * time.Second)
	for {
		lead, _ := p.Runs.Get(tenant, first.ID)
		if lead.Finishing {
			if lead.Status != runs.Running || lead.Answer != "My part is done." || !strings.Contains(lead.Reason, "attached") {
				t.Fatalf("held lead = %+v", lead)
			}
			break
		}
		if lead.Status.Terminal() || time.Now().After(deadline) {
			t.Fatalf("the caller is %s (finishing %v) with a run still attached", lead.Status, lead.Finishing)
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.release("helper")
	await(t, p, child.ID, runs.Completed)
	lead := await(t, p, first.ID, runs.Completed)
	if lead.Finishing || lead.Reason != "" || lead.Answer != "My part is done." {
		t.Fatalf("lead after its attached run ended = %+v", lead)
	}
}

// A run starts before its record is written, and on a loaded machine the
// gap is long enough for its first call to come first. That call waits for
// the record rather than being refused as one from a run that does not
// exist.
func TestACallMadeBeforeItsCallerIsRecordedWaitsForTheRecord(t *testing.T) {
	p := stage(t, &cast{
		says: map[string][][]sdktypes.Delta{
			"lead":   {tagging("helper", "Your part"), say("Done.")},
			"helper": {say("Mine.")},
		},
		spawn: map[string][]string{"lead": {"helper"}},
	}, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}})
	p.DelayRecord(30 * time.Millisecond)
	first, err := p.Converse(t.Context(), tenant, platform.Turn{ID: "api-1", Agent: "lead", Text: "Start"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, first.ID, runs.Completed)
	if helper := called(t, p, first.ID, "helper", runs.Completed); helper.Answer != "Mine." || helper.Parent != first.ID {
		t.Fatalf("helper = %+v", helper)
	}
}

// Every run that waits holds a place. The last place is never given to a
// waiter, so there is always one for work that answers somebody.
func TestWaitingNeverTakesTheLastPlace(t *testing.T) {
	p := stage(t, &cast{
		says: map[string][][]sdktypes.Delta{
			"lead": {tagging("mid", "Go deeper"), say("Done at the top.")},
			"mid":  {tagging("leaf", "Deeper still"), say("I could not ask the leaf.")},
			"leaf": {say("unreachable")},
		},
		spawn: map[string][]string{"lead": {"mid"}, "mid": {"leaf"}},
	}, platform.Config{Limits: call.Limits{MaxDepth: 3, MaxFanOut: 4}, Concurrency: 2})

	first, err := p.Converse(t.Context(), tenant, platform.Turn{ID: "api-1", Agent: "lead", Text: "Start"})
	if err != nil {
		t.Fatal(err)
	}
	// With two places, one run may wait. The second is told no and carries
	// on, where giving it the last place would have hung all three forever.
	lead := await(t, p, first.ID, runs.Completed)
	mid := called(t, p, first.ID, "mid", runs.Completed)
	if lead.Answer != "Done at the top." || mid.Answer != "I could not ask the leaf." {
		t.Fatalf("lead = %q, mid = %q", lead.Answer, mid.Answer)
	}
	tree, _ := p.Runs.Tree(tenant, first.ID)
	if len(tree) != 2 {
		t.Fatalf("%d runs, want the lead and the mid only", len(tree))
	}
}

// A run that asks several agents at once waits in one place: it holds one
// slot however many calls it waits on, so its calls share the place. With
// two slots, one run may wait, and a fan-out of three is answered in full
// where a place for each call refused the second and the third.
func TestAFanOutWaitsInOnePlace(t *testing.T) {
	c := &cast{
		says: map[string][][]sdktypes.Delta{
			"lead": {
				slices.Concat(calling("c1", "first", "Part one"), calling("c2", "second", "Part two"), calling("c3", "third", "Part three")),
				say("All three answered."),
			},
			"first": {say("One.")}, "second": {say("Two.")}, "third": {say("Three.")},
		},
		spawn: map[string][]string{"lead": {"first", "second", "third"}},
	}
	p := stage(t, c, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}, Concurrency: 2})
	first, err := p.Converse(t.Context(), tenant, platform.Turn{ID: "api-1", Agent: "lead", Text: "Ask all three"})
	if err != nil {
		t.Fatal(err)
	}
	if lead := await(t, p, first.ID, runs.Completed); lead.Answer != "All three answered." {
		t.Fatalf("lead = %q", lead.Answer)
	}
	for agent, want := range map[string]string{"first": "One.", "second": "Two.", "third": "Three."} {
		if got := called(t, p, first.ID, agent, runs.Completed); got.Answer != want {
			t.Fatalf("%s = %q, want %q", agent, got.Answer, want)
		}
	}
	for _, sent := range c.requests("lead") {
		if strings.Contains(sent, "too many runs") {
			t.Fatalf("a call was refused: %s", sent)
		}
	}
}

// The platform's writer writes a file and publishes it, on its own and when
// another agent tags it, and in both cases the file is the conversation's.
func TestTheWriterPublishesAFile(t *testing.T) {
	writing := [][]sdktypes.Delta{
		agenttest.ToolCallResponse("w1", platform.ToolFileWrite, map[string]any{"path": "plan.md", "content": "# Plan\n\nShip on Tuesday."}),
		agenttest.ToolCallResponse("w2", platform.ToolPublish, map[string]any{"path": "plan.md", "description": "The launch plan"}),
		say("I published plan.md."),
	}
	p := stage(t, &cast{
		says: map[string][][]sdktypes.Delta{
			platform.BuiltinWriter: writing,
			"lead":                 {tagging(platform.BuiltinWriter, "Write the launch plan"), say("The plan is published.")},
		},
		spawn: map[string][]string{"lead": {platform.BuiltinWriter}},
	}, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}, TestBuiltinProvider: "offline", TestBuiltinModel: "offline"})
	ctx := t.Context()
	if err := p.EnsureBuiltins(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	install(t, p, tenant, "humagen/core")

	alone, err := p.Converse(ctx, tenant, platform.Turn{ID: "api-1", Agent: platform.BuiltinWriter, Text: "Write the launch plan"})
	if err != nil {
		t.Fatal(err)
	}
	if got := await(t, p, alone.ID, runs.Completed); got.Answer != "I published plan.md." {
		t.Fatalf("writer = %q", got.Answer)
	}
	page, _, _ := p.Artifacts.Page(tenant, artifacts.Query{Thread: alone.Thread})
	if len(page) != 1 || page[0].Title != "plan.md" || page[0].Run != alone.ID || page[0].Agent != platform.BuiltinWriter || page[0].Version != 1 {
		t.Fatalf("published alone: %+v", page)
	}
	if _, body, err := p.OpenArtifact(ctx, admin, page[0].ID); err != nil || string(body) != "# Plan\n\nShip on Tuesday." {
		t.Fatalf("the file reads %q, %v", body, err)
	}

	// Tagged by another agent, the writer is attached to it and works in the
	// same conversation, so the file is filed there under the writer's run.
	asked, err := p.Converse(ctx, tenant, platform.Turn{ID: "api-2", Agent: "lead", Text: "Get the plan written"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, asked.ID, runs.Completed)
	writer := called(t, p, asked.ID, platform.BuiltinWriter, runs.Completed)
	page, _, _ = p.Artifacts.Page(tenant, artifacts.Query{Thread: asked.Thread})
	if len(page) != 1 || page[0].Run != writer.ID || page[0].Thread != asked.Thread || page[0].Agent != platform.BuiltinWriter {
		t.Fatalf("published when tagged: %+v (writer run %s, thread %s)", page, writer.ID, asked.Thread)
	}
}
