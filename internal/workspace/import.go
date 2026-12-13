package workspace

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// BranchImport keeps unreviewed server objects out of the active copy.
// Lost lists every local commit no longer reachable from the new branch.
type BranchImport struct {
	Original, Target string
	Lost, Displaced  []string
	view             Context
}

func (p *BranchImport) Close() { os.RemoveAll(p.view.repository) }

func (c Context) InspectImport(ctx context.Context, reader HTTPSRemote, published string) (*BranchImport, error) {
	h, err := c.Head(ctx)
	if err != nil {
		return nil, err
	}
	target, err := c.RemoteHead(ctx, reader)
	if err != nil {
		return nil, err
	}
	if target == "" || published == "" {
		return nil, RemoteUnavailable
	}
	temp, err := os.MkdirTemp("", "bootwright-import-")
	if err != nil {
		return nil, err
	}
	view := c
	view.repository = temp
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(temp)
		}
	}()
	if _, err = view.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch="+reader.Branch); err != nil {
		return nil, err
	}
	if _, err = view.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", c.repository, h); err != nil {
		return nil, err
	}
	if _, err = view.transfer(ctx, reader, "fetch", "--quiet", "--no-auto-maintenance", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--", reader.URL, "refs/heads/"+reader.Branch+":refs/heads/"+reader.Branch); err != nil {
		return nil, err
	}
	fetched, err := view.Head(ctx)
	if err != nil || target != fetched || view.FastForward(ctx, published, target) != nil {
		return nil, Diverged
	}
	if _, err = view.Files(ctx, target); err != nil {
		return nil, err
	}
	lost, err := view.oid(ctx, nil, "rev-list", "--topo-order", h, "^"+target)
	if err != nil {
		return nil, err
	}
	displaced, err := view.oid(ctx, nil, "rev-list", "--topo-order", target, "^"+h)
	if err != nil {
		return nil, err
	}
	ok = true
	return &BranchImport{Original: h, Target: target, Lost: strings.Fields(lost), Displaced: strings.Fields(displaced), view: view}, nil
}

func historyRef(hash string) string { return "refs/bootwright/history/" + hash }

func (c Context) Import(ctx context.Context, p *BranchImport, reader HTTPSRemote) (BranchStatus, error) {
	var s BranchStatus
	h, err := c.Head(ctx)
	if err != nil || h != p.Original {
		return s, Diverged
	}
	if head, err := p.view.Head(ctx); err != nil || head != p.Target {
		return s, Diverged
	}
	confirmed, err := c.RemoteHead(ctx, reader)
	if err != nil {
		return s, err
	}
	if confirmed != p.Target {
		return s, Diverged
	}
	if _, err = c.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", p.view.repository, p.Target); err != nil {
		return s, err
	}
	// Keep old receipts and operation pins resolvable across GC and recovery.
	tx := fmt.Sprintf("update HEAD %s %s\n", p.Target, h)
	if len(p.Lost) > 0 {
		tx += fmt.Sprintf("update %s %s\n", historyRef(h), h)
	}
	if _, err = c.git(ctx, []byte(tx), "update-ref", "--stdin"); err != nil {
		return s, Diverged
	}
	s = BranchStatus{Head: p.Target, Confirmed: p.Target, Server: p.Target, State: "in-sync", LastSync: time.Now().UTC()}
	return s, c.SaveSyncStatus(s)
}
