package workspace

import (
	"context"
	"os"
	"time"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// BlueprintProposal isolates a fetch and its proposed child from the copy.
// Repeating a review on the same parent, tree, author and message yields
// the same commit, even if the reviewer needed a second invocation.
type BlueprintProposal struct {
	View                   Context
	Original, Base, Target string
}

func (p *BlueprintProposal) Close() { os.RemoveAll(p.View.repository) }

func (c Context) ProposeBlueprint(ctx context.Context, remote HTTPSRemote, published string, files []desiredstate.SourceFile, message string) (*BlueprintProposal, error) {
	original, err := c.Head(ctx)
	if err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp("", "bootwright-blueprint-")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(temp)
		}
	}()
	view := c
	view.repository = temp
	if _, err = view.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch=main"); err != nil {
		return nil, err
	}
	if _, err = view.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", c.repository, original); err != nil {
		return nil, err
	}
	if _, err = view.git(ctx, nil, "update-ref", "HEAD", original); err != nil {
		return nil, err
	}
	// A sync receipt can be newer than the last provisioning operation.
	prior, err := c.SyncStatus()
	if err != nil {
		return nil, err
	}
	if err = view.SaveSyncStatus(prior); err != nil {
		return nil, err
	}
	status, err := view.SyncBranch(ctx, remote, published, false)
	if err != nil {
		return nil, err
	}
	if status.State != "in-sync" {
		return nil, diagnostics.ErrGitDiverged.Detail("publish outstanding local changes first")
	}
	date, err := view.oid(ctx, nil, "show", "-s", "--format=%ct", status.Head)
	if err != nil {
		return nil, err
	}
	view.stage = &LayerStage{date: "@" + date + " +0000"}
	target, err := view.Update(ctx, status.Head, files, message)
	if err != nil {
		return nil, err
	}
	ok = true
	return &BlueprintProposal{view, original, status.Head, target}, nil
}

// AcceptBlueprint imports the reviewed history only after authenticated
// read-back. A concurrent local change is never overwritten.
func (c Context) AcceptBlueprint(ctx context.Context, p *BlueprintProposal, reader HTTPSRemote) error {
	target, err := p.View.Head(ctx)
	if err != nil || target != p.Target || p.View.FastForward(ctx, p.Original, p.Base) != nil || p.View.FastForward(ctx, p.Base, target) != nil {
		return Diverged
	}
	remote, err := c.RemoteHead(ctx, reader)
	if err != nil {
		return err
	}
	if remote != target {
		return Diverged
	}
	if _, err = c.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", p.View.repository, target); err != nil {
		return err
	}
	if _, err = c.git(ctx, nil, "update-ref", "HEAD", target, p.Original); err != nil {
		return Diverged
	}
	return c.SaveSyncStatus(BranchStatus{Confirmed: target, Head: target, Server: target, LastSync: time.Now().UTC(), State: "in-sync"})
}

// OnlineEdit excludes concurrent local branch changes without holding
// any operation or provisioning target.
func (c Context) OnlineEdit() (func(), error) { return c.lock("snapshot", false) }

// PublishLock excludes copy edits, archives and concurrent operations while
// checking the reviewed revisions and recording server acceptance.
func (c Context) PublishLock() (func(), error) {
	release, err := c.Hold()
	if err != nil {
		return nil, err
	}
	unlock, err := c.OnlineEdit()
	if err != nil {
		release()
		return nil, err
	}
	return func() { unlock(); release() }, nil
}
