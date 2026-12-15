package platform

import (
	"context"
	"errors"
	"fmt"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/threads"
)

// WorkspaceConflictBytes reads an uncommitted copy that the durable
// activity retained. Like file history, it stays in the original audience.
func (p *Platform) WorkspaceConflictBytes(ctx context.Context, who auth.Principal, thread, runID, id, path string) (WorkspaceFileBytes, error) {
	if !who.Can(auth.RunsRead) {
		return WorkspaceFileBytes{}, auth.ErrForbidden
	}
	ctx, unlockThread, err := p.lockThreadFor(ctx, who.Tenant, thread, locks.Shared)
	if err != nil {
		return WorkspaceFileBytes{}, err
	}
	defer unlockThread()
	th, err := p.workspaceThread(who, thread)
	if err != nil {
		return WorkspaceFileBytes{}, err
	}
	if !p.workspaceHistoryAllowed(who, th) {
		return WorkspaceFileBytes{}, threads.ErrNotFound
	}
	if runID == "" || id == "" {
		return WorkspaceFileBytes{}, fmt.Errorf("%w: a conflict copy requires both run and conflict", threads.ErrInvalid)
	}
	run, err := p.Runs.Get(who.Tenant, runID)
	if err != nil || p.RunPlace(who.Tenant, run).Thread != thread || !p.Seer(who).Run(run) {
		return WorkspaceFileBytes{}, threads.ErrNotFound
	}
	file, err := cleanPath(path)
	if err != nil {
		return WorkspaceFileBytes{}, err
	}
	data, hash, err := p.Drive.ReadWorkingConflict(ctx, who.Tenant, thread, runID, id, file)
	if errors.Is(err, drive.ErrNotFound) {
		return WorkspaceFileBytes{}, threads.ErrNotFound
	}
	if err != nil {
		return WorkspaceFileBytes{}, err
	}
	return WorkspaceFileBytes{Path: file, Mime: sniff(file, data), Revision: hash, Data: data}, nil
}
