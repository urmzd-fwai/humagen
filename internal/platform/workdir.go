package platform

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// A local session's directory on the person's machine (docs/reference/
// sessions.md, "Local workdir").
//
// A person who runs a server on their own machine can start a session in a
// directory of it, as a coding agent in a terminal works in its current
// directory. The session keeps the directory with its identity
// (threads.SessionIdentity.Workdir), and its child sessions inherit it, so
// every run of the session, now or resumed later, works there.
//
// Only a host-local server takes one: it listens on a loopback address and
// -host-workdirs allows it (Config.HostWorkdirs). The directory is an
// absolute path to a directory, kept with its links resolved, and is not the
// file system's root or the home directory itself.
//
// In a run, the file tools read and write the directory, and the shell
// starts in it. That needs a sandbox that runs tools on this host: local or
// unisolated (Config.SandboxOnHost). The docker sandbox mounts nothing of
// the host's yet (follow-up in the Humagen SDK: a bind mount on
// isolate.Spec), so a server on it refuses a workdir rather than run the
// agents somewhere else.

// Why a workdir is refused, as the person is told.
const (
	workdirNotLocal  = "this server does not run agents in your directory; it is not a local server"
	workdirNoSandbox = "this server's sandbox (%s) cannot reach your directory; start the local server with -sandbox=local to run agents in it"
)

// maxWorkdirAncestors bounds the walk from a child session up to the
// session whose workdir it inherits.
const maxWorkdirAncestors = 32

// workdirEnv names the workdir in a shell command's environment.
const workdirEnv = "HUMAGEN_WORKDIR"

// HostWorkdirsEnabled reports whether the server accepts host workdirs and
// its sandbox can reach them.
func (p *Platform) HostWorkdirsEnabled() bool {
	return p.cfg.HostWorkdirs && p.cfg.SandboxOnHost
}

// checkWorkdir resolves a session's requested workdir, or refuses one this
// server may not run agents in.
func (p *Platform) checkWorkdir(raw string) (string, error) {
	if !p.cfg.HostWorkdirs {
		return "", fmt.Errorf("%w: %s", threads.ErrInvalid, workdirNotLocal)
	}
	if !p.cfg.SandboxOnHost {
		return "", fmt.Errorf("%w: "+workdirNoSandbox, threads.ErrInvalid, p.cfg.Sandbox)
	}
	return ResolveWorkdir(raw)
}

// ResolveWorkdir is raw, a requested workdir, with its links resolved. It
// refuses a relative path, one that is not a directory, the file system's
// root, and the home directory itself; a directory inside home is taken.
func ResolveWorkdir(raw string) (string, error) {
	switch {
	case raw == "" || strings.ContainsRune(raw, 0):
		return "", fmt.Errorf("%w: workdir is empty", threads.ErrInvalid)
	case !filepath.IsAbs(raw):
		return "", fmt.Errorf("%w: workdir %q is not an absolute path", threads.ErrInvalid, raw)
	case len(raw) > threads.MaxSessionWorkdir:
		return "", fmt.Errorf("%w: workdir is longer than %d bytes", threads.ErrInvalid, threads.MaxSessionWorkdir)
	}
	dir, err := filepath.EvalSymlinks(raw)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: workdir %q does not exist", threads.ErrInvalid, raw)
	}
	if err != nil {
		return "", fmt.Errorf("%w: workdir %q cannot be read", threads.ErrInvalid, raw)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: workdir %q is not a directory", threads.ErrInvalid, raw)
	}
	if filepath.Dir(dir) == dir {
		return "", fmt.Errorf("%w: workdir cannot be the root directory; choose a project directory", threads.ErrInvalid)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if resolved, err := filepath.EvalSymlinks(home); err == nil {
			home = resolved
		}
		if filepath.Clean(home) == dir {
			return "", fmt.Errorf("%w: workdir cannot be your home directory itself; choose a directory inside it", threads.ErrInvalid)
		}
	}
	if len(dir) > threads.MaxSessionWorkdir {
		return "", fmt.Errorf("%w: workdir is longer than %d bytes", threads.ErrInvalid, threads.MaxSessionWorkdir)
	}
	return dir, nil
}

// sessionWorkdir is the workdir of the session thread: its own, else the
// nearest ancestor session's. Empty for a conversation with none.
func (p *Platform) sessionWorkdir(tenant, thread string) (string, error) {
	if p.Threads == nil {
		return "", nil
	}
	for range maxWorkdirAncestors {
		if thread == "" {
			return "", nil
		}
		th, err := p.Threads.Get(tenant, thread)
		if err != nil && !errors.Is(err, threads.ErrNotFound) {
			return "", err
		}
		if th.Session == nil {
			return "", nil
		}
		if th.Session.Workdir != "" {
			return th.Session.Workdir, nil
		}
		if !threads.SessionParent(th.Session.Parent) {
			return "", nil
		}
		thread = th.Session.Parent
	}
	return "", nil
}

// runWorkdir is the directory a run's tools work in, when its session has
// one. A session with one that this server cannot run in now, because it
// is no longer a local server, its sandbox runs no tools on this host, or
// the directory is gone, is an error: its tools refuse rather than work
// somewhere else.
func (p *Platform) runWorkdir(tenant, runID string) (string, error) {
	if runID == "" {
		return "", nil
	}
	r, err := p.runRecordOf(tenant, runID)
	if errors.Is(err, runs.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	dir, err := p.sessionWorkdir(tenant, r.Thread)
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", nil
	}
	if !p.cfg.HostWorkdirs {
		return "", fmt.Errorf("%w: this session works in %s, and %s", ErrSandbox, dir, workdirNotLocal)
	}
	if !p.cfg.SandboxOnHost {
		return "", fmt.Errorf("%w: this session works in %s, and "+workdirNoSandbox, ErrSandbox, dir, p.cfg.Sandbox)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: this session works in %s, which is no longer a directory", ErrSandbox, dir)
	}
	return dir, nil
}

// openWorkdir is the file tools' area for a session's workdir. It holds
// the directory's lock until it is closed, as the conversation's own
// directory does.
func (p *Platform) openWorkdir(dir string) (fileArea, error) {
	unlock := p.dirLock(dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		unlock()
		return nil, fmt.Errorf("%w: this session's directory %s cannot be opened", ErrSandbox, dir)
	}
	return workdirArea{rootArea: rootArea{root}, unlock: unlock}, nil
}

// workdirArea is a session's workdir. It is the person's own directory, so
// the bounds on what a conversation holds do not apply to it, only those on
// one file the tools read or write. Its listing stops after
// MaxSandboxFiles files and leaves out the directories that version
// control and package managers fill.
type workdirArea struct {
	rootArea
	unlock func()
}

// workdirSkipped are directories a listing of a workdir does not enter.
var workdirSkipped = map[string]bool{".git": true, ".hg": true, ".svn": true, "node_modules": true, ".venv": true, "__pycache__": true}

func (a workdirArea) close() error {
	defer a.unlock()
	return a.rootArea.close()
}

func (a workdirArea) list(ctx context.Context) ([]sandboxFile, error) {
	var files []sandboxFile
	err := fs.WalkDir(a.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." && workdirSkipped[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, sandboxFile{Path: p, Size: info.Size()})
		if len(files) >= MaxSandboxFiles {
			return fs.SkipAll
		}
		return nil
	})
	return files, err
}

// workdirNote tells a run's model where its session's directory is, for
// the shell's description. It is empty for a run whose session has none.
func (p *Platform) workdirNote(tenant, runID string) string {
	dir, err := p.runWorkdir(tenant, runID)
	if err != nil || dir == "" {
		return ""
	}
	return " This session works in the person's own directory " + dir + ": the shell starts there and the file tools read and write it, so what you change there changes the person's files."
}

// workdirCommand is a shell command that starts in dir: it changes to the
// directory named by workdirEnv, and stops if it cannot.
func workdirCommand(command string) string {
	return `cd -- "$` + workdirEnv + `" || exit 1` + "\n" + command
}
