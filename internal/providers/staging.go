package providers

import (
	"context"
	"fmt"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (d publication) reviewStep(ctx context.Context, s plan.Step, r engine.Record) (reviewedRepository, error) {
	if s.Action != "stage" {
		return d.review(ctx, r)
	}
	state, err := d.active.Records()
	if err != nil {
		return reviewedRepository{}, err
	}
	repo, err := d.review(ctx, state.Records[s.Object])
	if err != nil {
		return repo, err
	}
	if err = repo.checkStage(); err != nil {
		return repo, err
	}
	if len(r.Receipts) > 0 && (len(r.Receipts) != 1 || r.Receipts[0].Kind != "GitStage" || r.Receipts[0].UID == "" || r.Receipts[0].UID != repo.proof.ProjectID && repo.proof.ProjectID != "new") {
		return repo, workspace.Diverged
	}
	return repo, nil
}

func (repo reviewedRepository) checkStage() error {
	if repo.proof.Base == nil || !repairHead.MatchString(repo.target) || repo.proof.Branch == workspace.StagingBranch(repo.target) {
		return reviewRequired
	}
	if *repo.proof.Base != repo.target && repo.proof.StagingBranch != workspace.StagingBranch(repo.target) {
		return reviewRequired
	}
	return nil
}

// The staging grant is for exactly one immutable commit. A conflicting
// branch policy is never broadened in place.
func (d publication) protectedStage(ctx context.Context, s plan.Step, repo reviewedRepository, project string, write bool) (bool, error) {
	if d.spec.Managed == nil {
		return repo.proof.StagingBranch == workspace.StagingBranch(repo.target), nil
	}
	access := repo.access
	access.reader.Branch = workspace.StagingBranch(repo.target)
	remote, err := d.projectAPI(ctx, access, s.ID)
	if err != nil {
		return false, err
	}
	live, err := remote.Inspect(ctx)
	if err != nil || live.Project <= 0 || fmt.Sprint(live.Project) != project || live.Pending != 0 || live.Policy && !live.Protected {
		return false, grantRefused
	}
	if live.Protected || !write {
		return live.Protected, nil
	}
	if err = remote.Protect(ctx, live.NamespaceID, live.Project); err != nil {
		return false, err
	}
	return true, remote.verifyProtected(ctx, project)
}

func (d publication) observeStage(ctx context.Context, s plan.Step, r engine.Record, repo reviewedRepository, head, project string) (engine.Observation, error) {
	o := engine.Observation{Pin: digest(repo.proof), Identity: digest([]string{repo.access.reader.URL, repo.proof.Branch, project})}
	if len(r.Receipts) > 0 && r.Receipts[0].UID != project {
		return o, workspace.Diverged
	}
	branch := repo.proof.Branch
	if head != repo.target {
		if head != *repo.proof.Base {
			return o, workspace.Diverged
		}
		branch = workspace.StagingBranch(repo.target)
		reader := repo.access.reader
		reader.Branch = branch
		staged, err := repo.copy.RemoteHead(ctx, reader)
		if err != nil {
			return o, err
		}
		protected, err := d.protectedStage(ctx, s, repo, project, false)
		if err != nil {
			return o, err
		}
		if staged == "" {
			if len(r.Receipts) > 0 && r.Receipts[0].Basis == repo.target {
				return o, workspace.Diverged
			}
			o.State, o.RetrySafe, o.Stopped = "absent", true, true
			return o, nil
		}
		if staged != repo.target || !protected {
			return o, workspace.Diverged
		}
	}
	o.Receipts = []engine.Receipt{{Kind: "GitStage", Name: workspace.PublicationReceiptName(repo.access.reader.URL, branch), UID: project, Basis: repo.target}}
	o.State, o.Verified, o.Refresh = "present", true, true
	o.Advanced = len(r.Receipts) > 0 && !slices.Equal(r.Receipts, o.Receipts)
	return o, nil
}

func (d publication) pushStage(ctx context.Context, s plan.Step, repo reviewedRepository) error {
	if !time.Now().Before(repo.proof.Expires) {
		return reviewRequired
	}
	head, err := repo.copy.RemoteHead(ctx, repo.access.reader)
	if err != nil || head != *repo.proof.Base || head == repo.target {
		return workspace.Diverged
	}
	project := repo.proof.ProjectID
	if project == "new" && d.spec.Managed != nil {
		remote, err := d.projectAPI(ctx, repo.access, s.ID)
		if err != nil {
			return err
		}
		state, err := remote.Inspect(ctx)
		if err != nil || state.Project <= 0 || !state.Protected || state.Pending != 0 {
			return grantRefused
		}
		project = fmt.Sprint(state.Project)
	}
	if ok, err := d.protectedStage(ctx, s, repo, project, true); err != nil || !ok {
		return grantRefused
	}
	if !time.Now().Before(repo.proof.Expires) {
		return reviewRequired
	}
	return repo.copy.Stage(ctx, repo.access.writer, repo.access.reader, repo.target)
}

// The lease is consumed only after rechecking every selected pair at its
// live identity. A partial pair cannot publish another pair's new files.
func (d publication) beforePromotion(ctx context.Context, s plan.Step, repo reviewedRepository) error {
	state, err := d.active.Records()
	if err != nil {
		return err
	}
	stageID := s.ID + "/stage"
	stage := state.Records[stageID]
	if stage.Outcome != "done" || stage.Request != d.steps[stageID].Request || len(stage.Receipts) != 1 || stage.Receipts[0].Kind != "GitStage" || stage.Receipts[0].Basis != repo.target {
		return transferConflict
	}
	head, err := repo.copy.RemoteHead(ctx, repo.access.reader)
	if err != nil {
		return err
	}
	if head == repo.target {
		return nil
	}
	if head != *repo.proof.Base || stage.Receipts[0].Name != workspace.PublicationReceiptName(repo.access.reader.URL, workspace.StagingBranch(repo.target)) {
		return workspace.Diverged
	}
	if err = repo.checkStage(); err != nil {
		return err
	}
	if ok, e := d.protectedStage(ctx, d.steps[stageID], repo, stage.Receipts[0].UID, false); e != nil || !ok {
		return grantRefused
	}
	checked := map[string]bool{}
	for _, step := range d.op.Plan.Steps {
		if step.Action != "activate" || !slices.Contains(step.Needs, s.ID) {
			continue
		}
		route, err := d.route(step, d.index[step.Object].Spec.(*api.GitOpsBindingSpec))
		if err != nil {
			return err
		}
		a, err := route.authorized(ctx)
		if err != nil {
			return err
		}
		if a.projectID != stage.Receipts[0].UID || a.watched != head || a.target != repo.target {
			return workspace.Diverged
		}
		if _, err = (activation{route}).children(ctx, step, a, false); err != nil {
			return err
		}
		for _, id := range step.Needs {
			checked[id] = true
		}
	}
	for _, id := range s.Needs {
		if id != stageID && !checked[id] {
			return transferConflict
		}
	}
	return nil
}
