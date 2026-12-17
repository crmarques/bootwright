package providers

import (
	"context"
	"errors"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestHistoryRecoveryRequiresIndependentFence(t *testing.T) {
	now := time.Now()
	p := &workspace.Point{ID: "point", Owner: "owner", Selected: map[string]string{"layer": "commit"}, Backups: []workspace.ExternalBackup{{Service: "GitServer/site", Reference: "copy"}}}
	proof := historyReview{Point: p.ID, Owner: p.Owner, Checked: now, Expires: now.Add(time.Minute), Selected: p.Selected, Backups: map[string]string{"GitServer/site": "copy"}, Lost: true, Fenced: true, Held: true, Independent: true, Restored: true}
	if !proof.valid(p) || !proof.covers(p, "site") {
		t.Fatal("valid recovery refused")
	}
	for _, v := range []*bool{&proof.Lost, &proof.Fenced, &proof.Held, &proof.Independent, &proof.Restored} {
		*v = false
		if proof.valid(p) {
			t.Fatal("incomplete loss proof accepted")
		}
		*v = true
	}
	if proof.covers(p, "other") {
		t.Fatal("unrelated proof accepted")
	}
	proof.Selected = map[string]string{"layer": "draft"}
	if proof.valid(p) {
		t.Fatal("draft selected")
	}
	for _, tc := range []struct {
		read, write, base string
		managed, ok       bool
	}{
		{"", "", "", true, true}, {"", "", "", false, false}, {"new", "new", "", true, false}, {"", "old", "", true, false}, {"", "", "old", true, false}, {"commit", "commit", "", true, true},
	} {
		if allowedHistory(tc.read, tc.write, tc.base, "commit", tc.managed) != tc.ok {
			t.Fatal(tc)
		}
	}
}

func TestRecoveredStageAfterFirstPromotion(t *testing.T) {
	const url = "https://git.example.test/group/layer"
	d := survivor{publication{repo: &api.GitRepositorySpec{Branch: "main"}}}
	s := plan.Step{Action: "stage"}
	old := []engine.Receipt{{Kind: "GitStage", Name: url + "#" + workspace.StagingBranch("abc"), UID: "17", Basis: "abc"}}
	current := []engine.Receipt{{Kind: "GitStage", Name: url + "#main", UID: "17", Basis: "abc"}}
	if !d.sameInventory(s, old, current) {
		t.Fatal("first promotion")
	}
	for _, field := range []*string{&current[0].Name, &current[0].UID, &current[0].Basis, &current[0].Kind} {
		save := *field
		*field += "x"
		if d.sameInventory(s, old, current) {
			t.Fatal("foreign stage")
		}
		*field = save
	}
}

func TestLostReplyRestoresEachBranchOnce(t *testing.T) {
	ctx := t.Context()
	var branches []historyBranch
	h := HistoryRestore{}
	for _, target := range []string{"first", "second"} {
		p := publicationReview{ProjectID: target, Expires: time.Now().Add(time.Minute), admission: protected.Admission{SHA256: digest(target)}}
		branches = append(branches, historyBranch{reviewedRepository{proof: p, target: target}, true})
		h.Effects = append(h.Effects, map[string]any{"action": "restore-missing-branch", "commit": target, "review": p.pin()})
	}
	h.check = func(context.Context) ([]historyBranch, error) { return branches, nil }
	writes := 0
	lost := errors.New("reply lost")
	publish := func(r reviewedRepository) error {
		if writes >= 2 || r.target != branches[writes].repo.target || !branches[writes].missing {
			t.Fatal("duplicate write")
		}
		branches[writes].missing = false
		writes++
		if writes == 1 {
			return lost
		}
		return nil
	}
	if !errors.Is(h.restore(ctx, publish), lost) {
		t.Fatal("missing interruption")
	}
	branches[0].repo.target = "other"
	if h.restore(ctx, publish) == nil || writes != 1 {
		t.Fatal("accepted divergence")
	}
	branches[0].repo.target = "first"
	if err := h.restore(ctx, publish); err != nil || writes != 2 {
		t.Fatal(err)
	}
	if err := h.restore(ctx, publish); err != nil || writes != 2 {
		t.Fatal("repeated restoration")
	}
}
