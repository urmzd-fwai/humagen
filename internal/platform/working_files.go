package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	drun "github.com/urmzd/humagen-sdk/durable/run"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn"
	"github.com/urmzd/humagen/pkg/blob"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/runs"
)

func (p *Platform) sharedWorkingFiles() bool {
	_, localBlobs := p.cfg.Blobs.(*blob.Disk)
	return p.cfg.Backends.Shared != nil && !localBlobs && (!p.cfg.Sandbox.Isolated() || p.cfg.IsolatedWorkingFiles)
}

// importScratch moves a conversation's scratch directory on this host into
// its working files, once. It holds the conversation's lock while it reads
// and uploads, so the directory stays as it was read; no other
// conversation waits on it.
func (p *Platform) importScratch(ctx context.Context, tenant, thread string) error {
	defer p.workspaceLock(tenant, thread)()
	root, err := os.OpenRoot(p.sandboxDir(tenant, thread))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	_, err = p.Drive.ImportWorkingFiles(ctx, tenant, thread, drive.RootTarget(root))
	return err
}

type workingRunKey struct {
	tenant, run string
	attempt     int
}

type workingRunArea struct {
	root     *os.Root
	mu       sync.Mutex
	isolated *isolatedWorkingFiles
}

func (a *workingRunArea) files() (fileArea, error) {
	a.mu.Lock()
	root, err := a.root.OpenRoot("work")
	if err != nil {
		a.mu.Unlock()
		return nil, err
	}
	return lockedWorkspaceArea{fileArea: rootArea{root}, unlock: a.mu.Unlock}, nil
}

func (p *Platform) workingActivity(ctx context.Context, ref runtime.TurnActivity) (drive.WorkingActivity, error) {
	// The API replica can accept a run into the queue before its run record
	// is visible on this worker. Its process-local admission lock is remote.
	p.AwaitRunRecord(ctx, ref.Tenant, ref.RunID, 2*time.Second)
	r, err := p.runRecordOf(ref.Tenant, ref.RunID)
	if err != nil {
		return drive.WorkingActivity{}, err
	}
	thread := r.Thread
	if thread == "" {
		thread = r.ID
	}
	return drive.WorkingActivity{Tenant: ref.Tenant, Thread: thread, Run: ref.RunID, Key: ref.Key, Attempt: ref.Attempt}, nil
}

func (p *Platform) withWorkingFiles(inner turn.Runtime) turn.Runtime {
	return turn.Func(func(ctx context.Context, def turn.Pinned, in turn.Input, emit func(context.Context, event.Body) error) (turn.Result, error) {
		ref, ok := runtime.ActivityFrom(ctx)
		if !ok {
			return inner.Turn(ctx, def, in, emit)
		}
		activity, err := p.workingActivity(ctx, ref)
		if err != nil {
			return turn.Result{}, fmt.Errorf("workspace files: find the run's conversation: %w", err)
		}
		if err := p.importScratch(ctx, ref.Tenant, activity.Thread); err != nil {
			return turn.Result{}, fmt.Errorf("workspace files: import scratch: %w", err)
		}
		if _, err := p.Drive.OpenWorkingFiles(ctx, ref.Tenant, activity.Thread, p.now().Add(-SandboxRetention)); err != nil {
			return turn.Result{}, fmt.Errorf("workspace files: open the conversation's files: %w", err)
		}
		key := workingRunKey{ref.Tenant, ref.RunID, ref.Attempt}
		if p.cfg.Sandbox.Isolated() {
			if err := p.Drive.PinWorkingActivity(ctx, activity); err != nil {
				return turn.Result{}, fmt.Errorf("workspace files: pin isolated working files: %w", err)
			}
			files := newIsolatedWorkingFiles(p.Drive, activity)
			if _, loaded := p.workingRuns.LoadOrStore(key, &workingRunArea{isolated: files}); loaded {
				return turn.Result{}, fmt.Errorf("workspace files: attempt %d is already open", ref.Attempt)
			}
			defer p.workingRuns.Delete(key)
			result, err := inner.Turn(ctx, def, in, emit)
			if err != nil || result.Stopped != nil {
				return result, err
			}
			if err := files.stageResult(ctx); err != nil {
				return result, fmt.Errorf("workspace files: stage the completed isolated attempt: %w", err)
			}
			return result, nil
		}
		attempts := filepath.Join(p.dir, "working-attempts")
		if err := os.MkdirAll(attempts, 0o700); err != nil {
			return turn.Result{}, err
		}
		dir, err := os.MkdirTemp(attempts, "turn-")
		if err != nil {
			return turn.Result{}, err
		}
		defer os.RemoveAll(dir)
		root, err := os.OpenRoot(dir)
		if err != nil {
			return turn.Result{}, err
		}
		area := &workingRunArea{root: root}
		defer func() {
			area.mu.Lock()
			defer area.mu.Unlock()
			_ = root.Close()
		}()
		if err := root.WriteFile("run", []byte(ref.RunID), 0o600); err != nil {
			return turn.Result{}, err
		}
		if err := root.Mkdir("work", 0o700); err != nil {
			return turn.Result{}, err
		}
		target := drive.RootTarget(root)
		if err := p.Drive.InstallWorkingActivity(ctx, activity, target); err != nil {
			return turn.Result{}, fmt.Errorf("workspace files: install the pinned base: %w", err)
		}
		if _, loaded := p.workingRuns.LoadOrStore(key, area); loaded {
			return turn.Result{}, fmt.Errorf("workspace files: attempt %d is already open", ref.Attempt)
		}
		defer p.workingRuns.Delete(key)
		result, err := inner.Turn(ctx, def, in, emit)
		if err != nil || result.Stopped != nil {
			return result, err
		}
		area.mu.Lock()
		defer area.mu.Unlock()
		if err := p.Drive.StageWorkingActivity(ctx, activity, target); err != nil {
			return result, fmt.Errorf("workspace files: stage the completed attempt: %w", err)
		}
		return result, nil
	})
}

func (p *Platform) publishWorkingActivity(ctx context.Context, ref runtime.TurnActivity) error {
	activity, err := p.workingActivity(ctx, ref)
	if err != nil {
		return err
	}
	out, err := p.Drive.PublishWorkingActivity(ctx, activity)
	if err != nil {
		return err
	}
	files, conflicts := workingOutcomeReport(out)
	return p.Runs.RecordSandboxActivity(ref.Tenant, ref.RunID, ref.Key, p.cfg.Sandbox.Isolated(), files, conflicts)
}

func workingOutcomeReport(out drive.WorkingOutcome) ([]runs.SandboxFile, []string) {
	files := make([]runs.SandboxFile, 0, len(out.Applied))
	for _, c := range out.Applied {
		files = append(files, runs.SandboxFile{Path: c.Path, Revision: c.Hash, Size: c.Size, Removed: c.Delete})
	}
	conflicts := make([]string, 0, len(out.Refused))
	for _, r := range out.Refused {
		conflicts = append(conflicts, fmt.Sprintf("%s: %s", r.Change.Path, r.Reason))
	}
	if out.Checkpoint {
		conflicts = append(conflicts, "The instance stopped. Working files recovered from the latest saved state.")
	}
	return files, conflicts
}

func (p *Platform) releaseWorkingFiles(ctx context.Context, run runs.Run) error {
	rec, err := p.ledger.GetRun(ctx, run.ID)
	if err != nil {
		return err
	}
	if !rec.Status.Terminal() {
		return errWorkingRunPending
	}
	thread := run.Thread
	if thread == "" {
		thread = run.ID
	}
	return p.Drive.DiscardWorkingRun(ctx, run.Tenant, thread, run.ID)
}

var errWorkingRunPending = errors.New("workspace files: waiting for the durable run to finish")

// sweepWorkingAttempts removes host copies abandoned by a worker. A current
// run may still be using its copy even after a lifecycle message said it ended.
func (p *Platform) sweepWorkingAttempts(ctx context.Context) {
	if !p.sharedWorkingFiles() {
		return
	}
	root, err := os.OpenRoot(filepath.Join(p.dir, "working-attempts"))
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	for ctx.Err() == nil {
		entries, _ := dir.ReadDir(drive.MaxPage)
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "turn-") {
				continue
			}
			if !p.finishedWorkingAttempt(ctx, root, entry) {
				continue
			}
			if err := root.RemoveAll(entry.Name()); err != nil {
				p.log.Warn("platform: a finished run's working copy could not be removed", "error", err)
			}
		}
		if len(entries) < drive.MaxPage {
			return
		}
	}
}

func (p *Platform) finishedWorkingAttempt(ctx context.Context, root *os.Root, entry fs.DirEntry) bool {
	info, err := entry.Info()
	old := err == nil && info.ModTime().Before(p.now().Add(-SandboxRetention))
	marker := filepath.Join(entry.Name(), "run")
	st, err := root.Lstat(marker)
	if errors.Is(err, fs.ErrNotExist) {
		return old
	}
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	file, err := root.Open(marker)
	if err != nil {
		return false
	}
	runID, err := io.ReadAll(io.LimitReader(file, 256))
	_ = file.Close()
	if err != nil || len(runID) == 0 || len(runID) == 256 {
		return false
	}
	rec, err := p.ledger.GetRun(ctx, string(runID))
	return (err == nil && rec.Status.Terminal()) || (old && errors.Is(err, drun.ErrNotFound))
}

type workingTreeArea struct {
	store  *drive.Store
	tenant string
	head   drive.Version
}

func (p *Platform) workingTreeArea(ctx context.Context, tenant, thread string) (workingTreeArea, error) {
	if err := p.importScratch(ctx, tenant, thread); err != nil {
		return workingTreeArea{}, err
	}
	head, err := p.Drive.OpenWorkingFiles(ctx, tenant, thread, p.now().Add(-SandboxRetention))
	return workingTreeArea{store: p.Drive, tenant: tenant, head: head}, err
}

func (a workingTreeArea) close() error { return nil }

func (a workingTreeArea) list(context.Context) ([]sandboxFile, error) {
	out := make([]sandboxFile, 0, len(a.head.Entries))
	for _, e := range a.head.Entries {
		out = append(out, sandboxFile{Path: e.Path, Size: e.Size})
	}
	return out, nil
}

func (a workingTreeArea) read(ctx context.Context, name string) ([]byte, error) {
	e, ok := a.head.Lookup(name)
	if !ok {
		return nil, fmt.Errorf("%w: there is no file at %q", ErrSandbox, name)
	}
	return a.store.Content(ctx, a.tenant, e.Hash)
}

func (a workingTreeArea) write(ctx context.Context, name, content string) error {
	e, _ := a.head.Lookup(name)
	return a.commit(ctx, drive.Change{Path: name, Data: []byte(content), Executable: e.Executable})
}

func (a workingTreeArea) remove(ctx context.Context, name string) error {
	return a.commit(ctx, drive.Change{Path: name, Delete: true})
}

func (a workingTreeArea) commit(ctx context.Context, change drive.Change) error {
	_, err := a.store.Commit(ctx, a.tenant, drive.System, a.head.Tree, drive.CommitInput{Base: a.head.N, Changes: []drive.Change{change}, Origin: "working files"})
	switch {
	case errors.Is(err, drive.ErrConflict):
		return fmt.Errorf("%w: %v", ErrWorkspaceConflict, err)
	case errors.Is(err, drive.ErrInvalid), errors.Is(err, drive.ErrTooLarge):
		return fmt.Errorf("%w: %v", ErrSandbox, err)
	default:
		return err
	}
}
