package providers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

type historyReview struct {
	Owner       string            `json:"ownerId"`
	Point       string            `json:"pointId"`
	Checked     time.Time         `json:"checked"`
	Expires     time.Time         `json:"expires"`
	Lost        bool              `json:"lossConfirmed"`
	Fenced      bool              `json:"writersFenced"`
	Held        bool              `json:"reconciliationHeld"`
	Independent bool              `json:"independentCopyVerified"`
	Restored    bool              `json:"vendorRestoreVerified"`
	Selected    map[string]string `json:"selected"`
	Backups     map[string]string `json:"backups"`
}

func (h historyReview) valid(p *workspace.Point, now time.Time) bool {
	return h.Point == p.ID && h.Owner == p.Owner && h.Lost && h.Fenced && h.Held && h.Independent && h.Restored && !now.Before(h.Checked) && now.Before(h.Expires) && h.Expires.Sub(h.Checked) <= 15*time.Minute && len(p.Gaps) == 0 && len(p.Selected) > 0 && maps.Equal(h.Selected, p.Selected)
}
func (h historyReview) covers(p *workspace.Point, name string) bool {
	key := "GitServer/" + name
	return slices.ContainsFunc(p.Backups, func(b workspace.ExternalBackup) bool {
		return b.Service == key && b.Reference != "" && b.Reference == h.Backups[key]
	})
}
func allowedHistory(read, write, base, target string, managed bool) bool {
	return target != "" && read == write && (read == target || managed && read == "" && base == "")
}

// HistoryRestore can only create missing branches on the recorded project.
// No provider driver or branch replacement capability escapes this phase.
type HistoryRestore struct {
	Effects []map[string]any
	check   func(context.Context) ([]historyBranch, error)
}
type historyBranch struct {
	repo    reviewedRepository
	missing bool
}

func PrepareHistory(ctx context.Context, p *workspace.Point, drivers map[string]engine.Driver, state *engine.State) (*HistoryRestore, error) {
	if p.Owner == "" || p.ID == "" || filepath.Base(p.Owner) != p.Owner || filepath.Base(p.ID) != p.ID || p.Owner == ".." {
		return nil, lostEvidence
	}
	path := filepath.Join("/etc/bootwright/recoveries", p.Owner, p.ID+".json")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var approval historyReview
	if protectedDocument(path, &approval) != nil || !approval.valid(p, time.Now()) {
		return nil, lostEvidence
	}
	var names []string
	for id, d := range drivers {
		if _, ok := d.(publication); ok && state.Records[id].Action == "publish" {
			names = append(names, id)
		}
	}
	if len(names) == 0 {
		return nil, lostEvidence
	}
	slices.Sort(names)
	h := &HistoryRestore{}
	h.check = func(ctx context.Context) ([]historyBranch, error) {
		var branches []historyBranch
		for _, id := range names {
			d := drivers[id].(publication)
			r := state.Records[id]
			if d.active.ID != p.Owner || r.Outcome != "done" || len(r.Receipts) != 1 || r.Receipts[0].UID == "" || r.Receipts[0].Basis != p.Selected[d.name] {
				return nil, lostEvidence
			}
			repo, err := d.review(ctx, r)
			if err != nil {
				return nil, err
			}
			if repo.proof.ProjectID != r.Receipts[0].UID || repo.proof.ProjectID == "new" || repo.target != p.Selected[d.name] || r.Identity != digest([]string{r.Receipts[0].Name, repo.proof.ProjectID}) {
				return nil, lostEvidence
			}
			managed := d.spec.Managed != nil
			if managed {
				if !approval.covers(p, d.repo.ServerRef) {
					return nil, lostEvidence
				}
				remote, err := d.projectAPI(ctx, repo.access, id)
				if err != nil {
					return nil, err
				}
				project, err := remote.Inspect(ctx)
				if err != nil || project.NamespaceID == 0 || project.Project <= 0 || fmt.Sprint(project.Project) != repo.proof.ProjectID || !project.Protected || project.Pending != 0 {
					return nil, lostEvidence
				}
			}
			read, err := repo.copy.RemoteHead(ctx, repo.access.reader)
			if err != nil {
				return nil, err
			}
			write, err := repo.copy.RemoteHead(ctx, repo.access.writer)
			if err != nil {
				return nil, err
			}
			if !allowedHistory(read, write, *repo.proof.Base, repo.target, managed) {
				return nil, workspace.Diverged
			}
			branches = append(branches, historyBranch{repo, read == ""})
		}
		var current historyReview
		if protectedDocument(path, &current) != nil || digest(current) != digest(approval) || !current.valid(p, time.Now()) {
			return nil, lostEvidence
		}
		return branches, nil
	}
	branches, err := h.check(ctx)
	if err != nil {
		return nil, err
	}
	for i, b := range branches {
		action := "verify"
		if b.missing {
			action = "restore-missing-branch"
		}
		h.Effects = append(h.Effects, map[string]any{"class": "trust", "object": names[i], "identity": b.repo.proof.ProjectID, "action": action, "commit": b.repo.target, "approval": digest(approval), "review": digest(b.repo.proof)})
	}
	return h, nil
}

func (h *HistoryRestore) Restore(ctx context.Context, checkController func() error) error {
	return h.restore(ctx, func(r reviewedRepository) error {
		if err := checkController(); err != nil {
			return err
		}
		return r.copy.Publish(ctx, r.access.writer, "", r.target)
	})
}

func (h *HistoryRestore) restore(ctx context.Context, publish func(reviewedRepository) error) error {
	for i := 0; i <= len(h.Effects); i++ {
		branches, err := h.check(ctx)
		if err != nil {
			return err
		}
		if len(branches) != len(h.Effects) {
			return lostEvidence
		}
		for j, b := range branches {
			if b.repo.target != h.Effects[j]["commit"] || digest(b.repo.proof) != h.Effects[j]["review"] || !time.Now().Before(b.repo.proof.Expires) || b.missing && (j < i || h.Effects[j]["action"] != "restore-missing-branch") {
				return lostEvidence
			}
		}
		if i < len(branches) && branches[i].missing {
			r := branches[i].repo
			if err = publish(r); err != nil {
				return err
			}
		}
	}
	return nil
}
