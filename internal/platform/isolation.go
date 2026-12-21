package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/sandbox/workspace"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/egressscope"
	"github.com/urmzd/humagen/pkg/images"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// Where a run's tools execute (RFC 0004, "The sandbox").
//
// Each turn claims an instance from the configured sandbox
// (Config.Sandbox), leased on the first tool that needs one and destroyed
// when the turn ends. The file tools work in its work directory, the shell
// runs in its workload compartment, and stdio MCP servers run in its
// connectors compartment (humagen-sdk/orchestration/mcptools). The work directory starts
// from the conversation's scratch directory and is written back to it at
// the end (runFiles), so a follow-up turn sees what the last one wrote. The
// run's memory is installed into /project and /me and kept the same way
// (runMemory, memory_lease.go).
//
// With no sandbox configured the deployment is unisolated: the file tools
// work in the conversation's directory on this host, stdio servers are host
// processes, and the shell is refused. The server says so when it starts.

// ToolShell is the tool that runs a command in the run's sandbox. An agent
// has it only when its spec names it, and only an isolated deployment runs
// it.
const ToolShell = "shell"

// Bounds on one shell command.
const (
	// ShellTimeout is how long a command may run.
	ShellTimeout = 2 * time.Minute
	// MaxShellOutput is how much of a command's output the model is shown:
	// the end of it, where the result and the errors usually are.
	MaxShellOutput = 32 << 10
)

// ErrUnisolated reports a tool this deployment does not run because it has
// no isolated sandbox.
var ErrUnisolated = errors.New("platform: this deployment runs no sandbox")

// runInstances is the claim each turn makes on an instance. A turn
// delegated inside another's has no run and no conversation, so its
// instance starts empty; a called run has a run of its own, so it never
// shares its caller's instance.
func (p *Platform) runInstances(_ context.Context, req runtime.Request) *isolation.Run {
	ir := isolation.Request{Tenant: req.Tenant, Run: req.RunID, Connectors: grantsToolServers(req), Egress: egressHosts(req)}
	if !p.cfg.Sandbox.Isolated() {
		return isolation.Unisolated(ir)
	}
	return p.holdClaim(req, p.isolatedRun(req, ir))
}

// holdClaim keeps run as req's claim until it is released, where the
// operations catalog finds it (claimOf). The Humagen SDK puts the claim on the turn's
// context, but the catalog expands tool groups on the context the turn was
// bound with (bindOperationContext), which is taken before the claim exists.
// Without this, a stdio tool server expanded for the run is not started in
// the run's instance, and so is not given the run's egress.
func (p *Platform) holdClaim(req runtime.Request, run *isolation.Run) *isolation.Run {
	if req.RunID == "" {
		return run
	}
	key := operationExecutionKey{req.Tenant, req.RunID, req.Attempt}
	p.runClaims.Store(key, run)
	_ = run.OnRelease(context.Background(), func(context.Context) error {
		p.runClaims.CompareAndDelete(key, run)
		return nil
	})
	return run
}

// claimOf returns ctx with req's claim on it, if ctx carries none and req's
// turn holds one.
func (p *Platform) claimOf(ctx context.Context, req runtime.Request) context.Context {
	if _, ok := isolation.RunFrom(ctx); ok {
		return ctx
	}
	if run, ok := p.runClaims.Load(operationExecutionKey{req.Tenant, req.RunID, req.Attempt}); ok {
		return isolation.WithRun(ctx, run.(*isolation.Run))
	}
	return ctx
}

// isolatedRun is req's claim on an instance of the deployment's sandbox.
func (p *Platform) isolatedRun(req runtime.Request, ir isolation.Request) *isolation.Run {
	var files isolation.Files
	var img images.Image
	var imageErr error
	if req.RunID != "" {
		var workspaceFiles isolation.Files = &runFiles{p: p, tenant: req.Tenant, run: req.RunID}
		if durable := p.isolatedFiles(req); durable != nil {
			workspaceFiles = durable
		}
		files = isolation.AllFiles(
			workspaceFiles,
			&runMemory{p: p, tenant: req.Tenant, run: req.RunID},
			&runRepos{p: p, tenant: req.Tenant, run: req.RunID},
		)
		// The run's session chose the image its tools run in; a run that
		// is not a session's runs the deployment's own.
		if r, err := p.runRecordOf(req.Tenant, req.RunID); err == nil {
			img, imageErr = p.imageOf(req.Tenant, r.Thread)
		}
	}
	return isolation.NewRun(p.leaserFor(req.Tenant, img, imageErr), ir, files)
}

// egressHosts are the hosts a turn's sandbox may reach: its pinned egress
// ceiling. A context that cannot be read reaches none.
func egressHosts(req runtime.Request) []string {
	c, err := requestContext(req)
	if err != nil {
		return []string{}
	}
	return c.Settings.Ceilings.EgressHosts()
}

// grantsToolServers reports whether a turn may start a tool server, so its
// instance needs the connectors compartment.
func grantsToolServers(req runtime.Request) bool {
	return slices.ContainsFunc(req.Definition.Spec.Tools, func(t string) bool { return strings.HasPrefix(t, "mcp:") })
}

// runFiles is a run's work directory's source: its conversation's scratch
// directory. Load copies the conversation's files into the instance; Save
// writes back what the run changed, and removes what it removed, under the
// same bounds an agent's own writes are held to. A file another run of the
// conversation changed meanwhile is overwritten only if this run changed it
// too.
type runFiles struct {
	p           *Platform
	tenant, run string
	// of is the conversation of a command a person ran by hand, which has
	// no run to find it by (person_command.go). Empty for a run.
	of string

	mu     sync.Mutex
	thread string
	loaded map[string][sha256.Size]byte
	// wrote and refused are what the last Save kept and what it would not.
	wrote   []runs.SandboxFile
	refused []string
}

func (f *runFiles) conversation() (string, error) {
	if f.of != "" {
		return f.of, nil
	}
	r, err := f.p.runRecordOf(f.tenant, f.run)
	if err != nil {
		return "", fmt.Errorf("%w: this run has no conversation", ErrSandbox)
	}
	if r.Thread != "" {
		return r.Thread, nil
	}
	return r.ID, nil
}

// Load implements isolation.Files. The conversation's files are read
// under its lock, then copied into the instance without it.
func (f *runFiles) Load(ctx context.Context, inst isolation.Instance) error {
	dst := inst.Files()
	thread, err := f.conversation()
	if err != nil {
		return err
	}
	files, err := f.p.scratchFiles(ctx, f.tenant, thread)
	if err != nil {
		return err
	}
	loaded := make(map[string][sha256.Size]byte, len(files))
	for _, file := range files {
		if err := dst.Write(ctx, file.path, bytes.NewReader(file.data)); err != nil {
			return err
		}
		loaded[file.path] = sha256.Sum256(file.data)
	}
	f.mu.Lock()
	f.thread, f.loaded = thread, loaded
	f.mu.Unlock()
	return nil
}

// scratchFile is one file of a conversation's scratch directory, read.
type scratchFile struct {
	path string
	data []byte
}

// scratchFiles reads every file of a conversation's scratch directory on
// this host, under the conversation's lock. A conversation holds at most
// MaxSandboxBytes, so they are held in memory.
func (p *Platform) scratchFiles(ctx context.Context, tenant, thread string) ([]scratchFile, error) {
	defer p.workspaceLock(tenant, thread)()
	root, err := p.openSandbox(tenant, thread)
	if err != nil {
		return nil, err
	}
	src := rootArea{root}
	defer func() { _ = src.close() }()
	files, err := src.list(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]scratchFile, 0, len(files))
	for _, file := range files {
		b, err := src.read(ctx, file.Path)
		if err != nil {
			continue // too large, or gone since it was listed
		}
		out = append(out, scratchFile{path: file.Path, data: b})
	}
	return out, nil
}

// Save implements isolation.Files. What the run left is read from its
// instance first, without the conversation's lock; the lock is held only
// while the conversation's directory is compared and written.
func (f *runFiles) Save(ctx context.Context, inst isolation.Instance) error {
	src := workArea{ws: inst.Files()}
	f.mu.Lock()
	thread, loaded := f.thread, f.loaded
	f.mu.Unlock()
	if thread == "" {
		return nil // never loaded, so nothing to write back to
	}
	var errs []error
	kept := map[string]bool{}
	var changed []scratchFile
	files, listErr := src.list(ctx)
	if listErr == nil {
		for _, file := range files {
			kept[file.Path] = true
			clean, err := cleanPath(file.Path)
			if err != nil || clean != file.Path {
				errs = append(errs, fmt.Errorf("%w: %q was not kept: not a usable path", ErrSandbox, file.Path))
				continue
			}
			b, err := src.read(ctx, clean)
			if err != nil {
				errs = append(errs, fmt.Errorf("%q was not kept: %w", clean, err))
				continue
			}
			if sum, ok := loaded[clean]; ok && sum == sha256.Sum256(b) {
				continue
			}
			changed = append(changed, scratchFile{path: clean, data: b})
		}
	}
	defer f.p.workspaceLock(f.tenant, thread)()
	root, err := f.p.openSandbox(f.tenant, thread)
	if err != nil {
		return err
	}
	dst := rootArea{root}
	defer func() { _ = dst.close() }()
	var wrote []runs.SandboxFile
	var refused []string
	defer func() {
		f.mu.Lock()
		f.wrote, f.refused = wrote, refused
		f.mu.Unlock()
		if f.run == "" {
			return // a person's command: its answer says what changed
		}
		if err := f.p.Runs.RecordSandbox(f.tenant, f.run, true, wrote, refused); err != nil {
			f.p.log.Info("platform: the run's sandbox record was not kept", "run", f.run, "error", err)
		}
	}()
	if listErr != nil {
		return listErr
	}
	for _, file := range changed {
		clean, b := file.path, file.data
		// A person or another run may have saved after this lease loaded.
		// Preserve that edit instead of silently replacing it at copyback.
		current, readErr := dst.read(ctx, clean)
		before, existed := loaded[clean]
		if (existed && (readErr != nil || sha256.Sum256(current) != before)) || (!existed && readErr == nil) {
			err := fmt.Errorf("%w: %q changed after this run loaded it; its output was not copied back", ErrWorkspaceConflict, clean)
			errs, refused = append(errs, err), append(refused, err.Error())
			continue
		}
		if _, err := writeSandbox(ctx, dst, clean, string(b)); err != nil {
			errs = append(errs, fmt.Errorf("%q was not kept: %w", clean, err))
			continue
		}
		wrote = append(wrote, runs.SandboxFile{Path: clean, Size: int64(len(b)), Revision: fileRevision(b)})
	}
	for name := range loaded {
		if !kept[name] {
			current, err := dst.read(ctx, name)
			if err != nil || sha256.Sum256(current) != loaded[name] {
				err := fmt.Errorf("%w: %q changed after this run loaded it; it was not removed", ErrWorkspaceConflict, name)
				errs, refused = append(errs, err), append(refused, err.Error())
				continue
			}
			if dst.remove(ctx, name) == nil {
				wrote = append(wrote, runs.SandboxFile{Path: name, Removed: true})
			}
		}
	}
	return errors.Join(errs...)
}

// workArea is the work directory of a run's instance.
type workArea struct{ ws workspace.Workspace }

func (workArea) close() error { return nil }

func (a workArea) list(ctx context.Context) ([]sandboxFile, error) {
	keys, err := a.ws.List(ctx, "")
	if err != nil {
		return nil, err
	}
	// Code in the instance can make any number of files. Past the most a
	// conversation may hold, the count is all a caller needs.
	if len(keys) > MaxSandboxFiles+1 {
		keys = keys[:MaxSandboxFiles+1]
	}
	files := make([]sandboxFile, 0, len(keys))
	for _, k := range keys {
		r, err := a.ws.Read(ctx, k)
		if err != nil {
			continue // gone, or no longer a regular file
		}
		n, _ := io.Copy(io.Discard, io.LimitReader(r, MaxSandboxBytes+1))
		_ = r.Close()
		files = append(files, sandboxFile{Path: k, Size: n})
	}
	return files, nil
}

func (a workArea) read(ctx context.Context, clean string) ([]byte, error) {
	r, err := a.ws.Read(ctx, clean)
	if err != nil {
		return nil, fmt.Errorf("%w: there is no file at %q", ErrSandbox, clean)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: there is no file at %q", ErrSandbox, clean)
	}
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("%w: %q is larger than %d bytes", ErrSandbox, clean, MaxFileBytes)
	}
	return b, nil
}

func (a workArea) write(ctx context.Context, clean, content string) error {
	// The workspace writes a new file and renames it into place, so a link
	// where the file goes is replaced, never written through.
	if err := a.ws.Write(ctx, clean, strings.NewReader(content)); err != nil {
		return fmt.Errorf("%w: %q cannot be written", ErrSandbox, clean)
	}
	return nil
}

//go:embed preview.py
var previewRunner string

// Keep model input in separate arguments. The shell wrapper also supports
// the same workdir prefix as a plain command.
func previewArgs(args map[string]any, command string) ([]string, error) {
	start := strings.TrimSpace(arg(args, "preview_command"))
	if start == "" {
		return nil, fmt.Errorf("%w: a nonempty preview_command is required for a preview", ErrSandbox)
	}
	path := arg(args, "preview_path")
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsFunc(path, func(r rune) bool {
		return r <= ' ' || r > '~' || r == '#'
	}) {
		return nil, fmt.Errorf("%w: preview_path must be a local HTTP request path", ErrSandbox)
	}
	return []string{"sh", "-c", `exec python3 -I -c "$@"`, "preview",
		previewRunner, start, command, path, strconv.Itoa(int(ShellTimeout.Seconds()))}, nil
}

// shellTool runs a command in the workload compartment of the run's
// instance. Unisolated, it refuses: a model's command never runs on the
// host.
func (p *Platform) shellTool(req runtime.Request, action func(event.Action) error) sdktypes.Tool {
	network := "The sandbox has no network and is destroyed when the run ends; "
	if hosts := egressHosts(req); p.cfg.Sandbox.Egress && len(hosts) > 0 {
		network = "The sandbox reaches only these hosts, on ports 80 and 443, through the proxy its environment names (HTTPS_PROXY), and refuses any other: " +
			strings.Join(hosts, ", ") + ". It is destroyed when the run ends; "
	}
	return &sdktypes.ToolFunc{
		Def: sdktypes.ToolDef{
			Name: ToolShell,
			Description: "Run a shell command (sh -c) in this run's sandbox, starting in the working directory the file tools use. " +
				network + "files in the working directory are kept for the conversation. " +
				fmt.Sprintf("A command may run for %s; the last %d bytes of its output are returned with its exit code.", ShellTimeout, MaxShellOutput) +
				" For HTTP apps, set preview_command to start a temporary server for validation in this same sandbox (requires python3). " +
				p.repoCheckoutNote(req.Tenant, req.RunID, req.Definition.Spec.Tools) +
				p.workdirNote(req.Tenant, req.RunID),
			Parameters: schema([]string{"command"}, map[string]string{
				"computer":        "Optional private computer ID provided by its owner in this side thread. Use with command alone. Each command needs owner approval and runs on the live computer, independent of conversation files. On the desktop image use browser tabs, browser snapshot or browser open URL to work with its browser.",
				"command":         "The command, run with sh -c. In preview mode, validate the app at $PREVIEW_URL. The server stops when this command finishes.",
				"preview_command": "Optional foreground server command run with sh -c. Bind to $HOST and $PORT, e.g. python3 -m http.server \"$PORT\" --bind \"$HOST\".",
				"preview_path":    "Optional HTTP GET path for readiness, default /. Must return 2xx within 20 seconds.",
			}),
		},
		Fn: func(ctx context.Context, args map[string]any) (string, error) {
			command := strings.TrimSpace(arg(args, "command"))
			if command == "" {
				return "", fmt.Errorf("%w: a command is required", ErrSandbox)
			}
			claim, ok := isolation.RunFrom(ctx)
			if !ok || !claim.Isolated() {
				return "", fmt.Errorf("%w: the shell runs only in an isolated sandbox, and this deployment runs tools on its own host", ErrUnisolated)
			}
			if _, requested := args["computer"]; requested {
				return p.runComputerCommand(ctx, req, args, action)
			}
			// A session with a workdir runs its commands there: the sandbox
			// runs tools on this host (workdir.go), so the directory is
			// the person's own.
			dir, err := p.runWorkdir(req.Tenant, req.RunID)
			if err != nil {
				return "", err
			}
			cmd := isolation.Command{Argv: []string{"sh", "-c", command}, Timeout: ShellTimeout, In: isolation.Workload}
			_, hasStart := args["preview_command"]
			_, hasPath := args["preview_path"]
			if hasStart || hasPath {
				cmd.Argv, err = previewArgs(args, command)
				if err != nil {
					return "", err
				}
			}
			if dir != "" {
				cmd.Argv[2] = workdirCommand(cmd.Argv[2])
				cmd.Env = map[string]string{workdirEnv: dir}
			}
			inst, files, unlock, err := p.workingInstance(ctx, req, claim)
			if err != nil {
				return "", fmt.Errorf("%w: the run's sandbox could not start: %w", ErrSandbox, err)
			}
			defer unlock()
			out := &tail{max: MaxShellOutput}
			st, err := inst.Exec(ctx, cmd, isolation.Stdio{Stdout: out, Stderr: out})
			if err != nil {
				return "", fmt.Errorf("%w: the command did not finish: %w", ErrSandbox, err)
			}
			if action != nil {
				summary := "Ran a command in the sandbox"
				if hasStart {
					summary = "Ran an app preview in the sandbox"
				}
				_ = action(event.Action{Name: ToolShell, Summary: fmt.Sprintf("%s (exit %d)", summary, st.Code)})
			}
			if files != nil {
				if err := files.checkpoint(ctx, inst, false, p.now()); err != nil {
					return "", fmt.Errorf("%w: the command exited %d but checkpointing failed: %w", ErrSandbox, st.Code, err)
				}
			}
			return fmt.Sprintf("exit %d\n%s", st.Code, out.String()), nil
		},
	}
}

// tail keeps the last max bytes written to it. Stdout and stderr share one,
// so it is safe for concurrent use.
type tail struct {
	mu      sync.Mutex
	max     int
	buf     []byte
	dropped bool
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.dropped = true
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dropped {
		return "[earlier output cut]\n" + string(t.buf)
	}
	return string(t.buf)
}

// ModelEgressScope looks up committed placement for each model attempt.
// A request without a recorded run has no project authorization, except a
// call the platform makes for a session itself (withSessionModelScope).
func (p *Platform) ModelEgressScope(ctx context.Context) egressscope.Scope {
	if p == nil {
		return egressscope.Scope{}
	}
	if ctx.Value(publicSlackKey{}) == true {
		return egressscope.For(ctx)
	}
	if s, ok := ctx.Value(sessionModelKey{}).(sessionModel); ok {
		return p.sessionModelScope(ctx, s.tenant, s.thread)
	}
	claim, ok := isolation.RunFrom(ctx)
	if !ok {
		return egressscope.Scope{}
	}
	req := claim.Request()
	tenant := req.Tenant
	r, err := p.Runs.Get(tenant, req.Run)
	if err != nil || r.Tenant != tenant || r.Project == "" {
		return egressscope.Scope{}
	}
	if p.cfg.RequirePrimaryPerson {
		owner := r
		if r.Parent != "" {
			owner, err = p.Runs.Get(tenant, r.Root)
			if err != nil || owner.Tenant != tenant || owner.Parent != "" || owner.Project != r.Project {
				return egressscope.Scope{}
			}
		}
		// A delegated run can process its root's data without acquiring its credentials.
		if !p.modelOwnerActive(ctx, owner) {
			return egressscope.Scope{}
		}
	}
	if r.Thread != "" {
		thread, err := p.Threads.Get(tenant, r.Thread)
		// A standalone root run is its own thread and has no thread row.
		standalone := r.Thread == r.ID && errors.Is(err, threads.ErrNotFound)
		if !standalone && (err != nil || thread.Project != r.Project) {
			return egressscope.Scope{}
		}
	}
	return egressscope.Scope{Tenant: tenant, Project: r.Project}
}

// modelOwnerActive reports whether the root of a run tree may still send
// model input under primary sign-in. A run that acts for a person needs that
// person to be active now. A GitHub login acts for nobody there
// (githubPerson), so a run a GitHub client raised for nobody is that
// client's work, while the reason the client took it still holds
// (githubClientOwns). Any other run that acts for nobody, a bot claiming a
// person included, has no owner to check and sends nothing.
func (p *Platform) modelOwnerActive(ctx context.Context, owner runs.Run) bool {
	if owner.Actor.User == "" && owner.Origin == runs.OriginGitHub {
		return p.githubClientOwns(owner)
	}
	return p.People.RequireActive(ctx, owner.Tenant, personOf(owner.Actor)) == nil
}

// sessionModel is a session a model call outside any run is made for.
type sessionModel struct{ tenant, thread string }

type sessionModelKey struct{}

// withSessionModelScope marks ctx as a call the platform makes for a
// session itself, such as naming it. Its input is the session's own, so
// the guard is asked under the session's placement (sessionModelScope).
func withSessionModelScope(ctx context.Context, tenant, thread string) context.Context {
	return context.WithValue(ctx, sessionModelKey{}, sessionModel{tenant: tenant, thread: thread})
}

// sessionModelScope is a session's placement, read on each attempt: its
// tenant and project, while it has a project and, under primary sign-in,
// while the person who started it is active. Anything else is no scope.
func (p *Platform) sessionModelScope(ctx context.Context, tenant, thread string) egressscope.Scope {
	if tenant == "" || thread == "" {
		return egressscope.Scope{}
	}
	th, err := p.Threads.Get(tenant, thread)
	if err != nil || th.Project == "" {
		return egressscope.Scope{}
	}
	if p.cfg.RequirePrimaryPerson && (th.CreatedBy == "" || p.People == nil || p.People.RequireActive(ctx, tenant, th.CreatedBy) != nil) {
		return egressscope.Scope{}
	}
	return egressscope.Scope{Tenant: tenant, Project: th.Project}
}

func (p *Platform) modelQueryContext(ctx context.Context) context.Context {
	return egressscope.TrackRun(ctx, p.ModelEgressScope)
}
