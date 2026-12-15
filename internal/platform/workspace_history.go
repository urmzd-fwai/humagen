package platform

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/threads"
)

type WorkspaceFileVersion struct {
	Version  int64                  `json:"version"`
	At       time.Time              `json:"at"`
	Revision *drive.WorkingRevision `json:"revision,omitempty"`
}

type WorkspaceFileHistory struct {
	Current  drive.WorkingRevision  `json:"current"`
	Versions []WorkspaceFileVersion `json:"versions"`
}

// workspaceHistoryAllowed keeps retired content within the audience it was
// written for. Publication consent currently covers only the current files,
// and private participant changes do not carry a version history preview.
func (p *Platform) workspaceHistoryAllowed(who auth.Principal, th threads.Thread) bool {
	return p.sharedWorkingFiles() && th.Visibility == threads.Private && th.CreatedBy != "" && th.CreatedBy == who.Subject
}

func (p *Platform) holdWorkingPublication(tenant string, th threads.Thread) (func(), error) {
	if !p.sharedWorkingFiles() {
		return func() {}, nil
	}
	finish, err := p.Drive.BeginWorkingPublication(tenant, th.ID, th.Version)
	if err != nil {
		return nil, err
	}
	return func() {
		if err := finish(); err != nil {
			p.log.Error("working file publication fence could not be released", "thread", th.ID, "error", err)
		}
	}, nil
}

func (p *Platform) WorkspaceHistory(ctx context.Context, who auth.Principal, id, name string, before int64, limit int) (WorkspaceFileHistory, error) {
	if !who.Can(auth.RunsRead) {
		return WorkspaceFileHistory{}, auth.ErrForbidden
	}
	ctx, unlockThread, err := p.lockThreadFor(ctx, who.Tenant, id, locks.Shared)
	if err != nil {
		return WorkspaceFileHistory{}, err
	}
	defer unlockThread()
	th, err := p.workspaceThread(who, id)
	if err != nil {
		return WorkspaceFileHistory{}, err
	}
	if !p.workspaceHistoryAllowed(who, th) {
		return WorkspaceFileHistory{}, threads.ErrNotFound
	}
	file, err := cleanPath(name)
	if err != nil {
		return WorkspaceFileHistory{}, err
	}
	area, err := p.workingTreeArea(ctx, who.Tenant, id)
	if err != nil {
		return WorkspaceFileHistory{}, err
	}
	versions, err := area.store.FileHistory(ctx, who.Tenant, drive.System, area.head.Tree, file, before, limit)
	if err != nil {
		return WorkspaceFileHistory{}, err
	}
	entry, _ := area.head.Lookup(file)
	out := WorkspaceFileHistory{Current: entry.WorkingRevision(), Versions: make([]WorkspaceFileVersion, 0, len(versions))}
	for _, v := range versions {
		version := WorkspaceFileVersion{Version: v.N, At: v.At}
		if e, ok := v.Lookup(file); ok {
			revision := e.WorkingRevision()
			version.Revision = &revision
		}
		out.Versions = append(out.Versions, version)
	}
	return out, nil
}

func (p *Platform) RestoreWorkspaceFile(ctx context.Context, who auth.Principal, id string, in drive.WorkingRestore) error {
	if !p.sharedWorkingFiles() || !threads.ValidID(id) {
		return threads.ErrNotFound
	}
	ctx, unlockThread, err := p.lockThreadFor(ctx, who.Tenant, id, locks.Exclusive)
	if err != nil {
		return err
	}
	defer unlockThread()
	p.admission.Lock()
	defer p.admission.Unlock()
	publication, err := p.Drive.WorkingPublicationVersion(ctx, who.Tenant, id)
	if err != nil {
		return err
	}
	in.Publication = publication
	th, err := p.workspaceThread(who, id)
	if err != nil {
		return err
	}
	if !p.workspaceHistoryAllowed(who, th) {
		return threads.ErrNotFound
	}
	if err := p.workspaceMayWrite(ctx, who, th); err != nil {
		return err
	}
	stale, err := p.Drive.StaleWorkingPublication(ctx, who.Tenant, id, th.Version)
	if err != nil {
		return err
	}
	if stale {
		if in.Publication, err = p.recoverWorkingPublication(ctx, who, th); err != nil {
			return err
		}
	}
	name, err := cleanPath(in.Path)
	if err != nil {
		return err
	}
	in.Path = name
	if _, err := p.workingTreeArea(ctx, who.Tenant, id); err != nil {
		return err
	}
	_, err = p.Drive.RestoreWorkingFile(ctx, who.Tenant, drive.System, id, in, who.Subject, p.now())
	switch {
	case errors.Is(err, drive.ErrConflict):
		return fmt.Errorf("%w: %v", ErrWorkspaceConflict, err)
	case errors.Is(err, drive.ErrInvalid), errors.Is(err, drive.ErrTooLarge):
		return fmt.Errorf("%w: %v", ErrSandbox, err)
	case errors.Is(err, drive.ErrNotFound):
		return fmt.Errorf("%w: this file version has expired", threads.ErrNotFound)
	default:
		return err
	}
}

// recoverWorkingPublication invalidates stale writers before releasing their
// fences, including a paused replica that later comes back to finish sharing.
func (p *Platform) recoverWorkingPublication(ctx context.Context, who auth.Principal, th threads.Thread) (int64, error) {
	advanced, err := p.Threads.FenceWorkingPublication(who.Tenant, th.ID, th.Version, p.now())
	if err != nil {
		return 0, err
	}
	if err := p.Drive.ClearFencedWorkingPublications(who.Tenant, th.ID, advanced.Version); err != nil {
		return 0, err
	}
	version, err := p.Drive.WorkingPublicationVersion(ctx, who.Tenant, th.ID)
	if err != nil {
		return 0, err
	}
	current, err := p.workspaceThread(who, th.ID)
	if err != nil {
		return 0, err
	}
	if !p.workspaceHistoryAllowed(who, current) {
		return 0, threads.ErrNotFound
	}
	if err := p.workspaceMayWrite(ctx, who, current); err != nil {
		return 0, err
	}
	return version, nil
}
