package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

var reviewRequired = diagnostics.ErrReviewRequired

// The policy authority is independent of all Git trees, context archives,
// operations, secrets and package code. A proposal cannot authorize itself.
type publicationReview struct {
	Inventory             map[string]string       `json:"inventory,omitempty"`
	Renders               map[string]renderReview `json:"renders,omitempty"`
	StagingBranch         string                  `json:"stagingBranch,omitempty"`
	Force                 *branchGrant            `json:"force,omitempty"`
	EngineGrants          map[string]string       `json:"engineGrants,omitempty"`
	Context               string                  `json:"context"`
	Repository            string                  `json:"repository"`
	ProjectID             string                  `json:"projectID"`
	URL                   string                  `json:"url"`
	Branch                string                  `json:"branch"`
	Base                  *string                 `json:"base"`
	Commits               map[string]string       `json:"commits"`
	Credentials           map[string]string       `json:"credentials"`
	Packages              map[string]string       `json:"packages"`
	Checked               time.Time               `json:"checked"`
	Expires               time.Time               `json:"expires"`
	Protected             bool                    `json:"protected"`
	AdministratorReviewed bool                    `json:"administratorReviewed"`
	Compatible            bool                    `json:"compatible"`
	ScopedGrants          bool                    `json:"scopedGrants"`
}

func reviewFile(owner, repo string) (publicationReview, error) {
	var proof publicationReview
	file := filepath.Join("/etc/bootwright/reviews", owner, repo+".json")
	err := protectedDocument(file, &proof)
	return proof, err
}

func protectedDocument(file string, out any) error {
	guard := nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused}
	info, err := guard.Walk(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return reviewRequired
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return reviewRequired
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return reviewRequired
	}
	return nil
}

func (r publicationReview) validate(now time.Time, owner, repo string, access gitAccess, commits, packages map[string]string) error {
	if r.Context != owner || r.Repository != repo || r.ProjectID == "" || r.Base == nil || r.URL != access.reader.URL || r.Branch != access.reader.Branch || !r.Protected || !r.AdministratorReviewed || !r.Compatible || !r.ScopedGrants {
		return reviewRequired
	}
	if r.Checked.IsZero() || now.Before(r.Checked) || !now.Before(r.Expires) || !maps.Equal(commits, r.Commits) || !maps.Equal(access.pins, r.Credentials) || !maps.Equal(packages, r.Packages) || commits[repo] == "" {
		return reviewRequired
	}
	return nil
}

type publication struct {
	gitServer
	name string
	repo *api.GitRepositorySpec
}
type reviewedRepository struct {
	copy   workspace.Context
	access gitAccess
	proof  publicationReview
	target string
}

func (d publication) review(ctx context.Context, r engine.Record) (reviewedRepository, error) {
	var result reviewedRepository
	if _, err := checkProtection(d.store, d.active.ID, d.name); err != nil {
		return result, err
	}
	a, err := d.accessGit()
	if err != nil {
		return result, err
	}
	a, err = a.project(d.repo)
	if err != nil {
		return result, err
	}
	proof, err := reviewFile(d.active.ID, d.name)
	if err != nil {
		return result, err
	}
	packages := ReviewPackages(d.op.Plan)
	if proof.Force != nil {
		return result, reviewRequired
	}
	if err = proof.validate(time.Now(), d.active.ID, d.name, a, d.op.Commits, packages); err != nil {
		return result, err
	}
	target := d.op.Commits[d.name]
	copy := d.active
	if d.name != api.Blueprint {
		var exists bool
		copy, exists, err = d.active.Layer(ctx, d.name, d.repo.Branch)
		if err != nil || !exists {
			return result, reviewRequired
		}
	}
	if _, err = copy.PublicationBase(ctx, target); err != nil {
		return result, workspace.Diverged
	}
	if err = copy.FastForward(ctx, *proof.Base, target); err != nil {
		return result, err
	}
	for _, old := range r.Receipts {
		if old.Kind != "GitBranch" || old.UID != proof.ProjectID && !(d.spec.Managed != nil && proof.ProjectID == "new" && *proof.Base == "") || old.Name != workspace.PublicationReceiptName(a.reader.URL, d.repo.Branch) || old.Basis == "" {
			return result, workspace.Diverged
		}
		if old.Basis != target && (*proof.Base == "" || copy.FastForward(ctx, old.Basis, *proof.Base) != nil) {
			return result, workspace.Diverged
		}
	}
	return reviewedRepository{copy, a, proof, target}, nil
}

func (d publication) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var o engine.Observation
	repo, err := d.reviewStep(ctx, s, r)
	if err != nil {
		return o, err
	}
	o.Pin = digest(repo.proof)
	projectID := repo.proof.ProjectID
	if d.spec.Managed != nil {
		remote, err := d.projectAPI(ctx, repo.access, s.ID)
		if err != nil {
			return o, err
		}
		current, err := remote.Inspect(ctx)
		if err != nil || current.NamespaceID == 0 {
			return o, grantRefused
		}
		if current.Project == 0 {
			if projectID != "new" || *repo.proof.Base != "" || len(r.Receipts) > 0 {
				return o, workspace.Diverged
			}
			o.State, o.Stopped, o.RetrySafe = "absent", true, true
			return o, nil
		}
		native := fmt.Sprint(current.Project)
		if (projectID != native && !(projectID == "new" && *repo.proof.Base == "")) || len(r.Receipts) > 0 && r.Receipts[0].UID != native {
			return o, workspace.Diverged
		}
		if !current.Protected || current.Pending > 0 {
			return o, grantRefused
		}
		projectID = native
	}
	head, err := repo.copy.RemoteHead(ctx, repo.access.reader)
	if err != nil {
		return o, err
	}
	writeHead, err := repo.copy.RemoteHead(ctx, repo.access.writer)
	if err != nil || writeHead != head {
		return o, workspace.RemoteUnavailable
	}
	name := workspace.PublicationReceiptName(repo.access.reader.URL, d.repo.Branch)
	identity := digest([]string{name, projectID})
	o.Pin = digest(repo.proof)
	if s.Action == "stage" {
		return d.observeStage(ctx, s, r, repo, head, projectID)
	}
	if head == repo.target {
		base, e := repo.copy.PublicationBase(ctx, repo.target)
		if e != nil {
			return o, e
		}
		if base != repo.target {
			o.State, o.Stopped, o.RetrySafe = "absent", true, true
			return o, nil
		}
		o.State, o.Verified, o.Refresh, o.Identity = "present", true, true, identity
		o.Receipts = []engine.Receipt{{Kind: "GitBranch", Name: name, UID: projectID, Basis: head}}
		return o, nil
	}
	if head != *repo.proof.Base {
		return o, workspace.Diverged
	}
	if len(r.Receipts) > 0 && r.Receipts[0].Basis == repo.target {
		return o, workspace.Diverged
	}
	o.State, o.Stopped, o.RetrySafe = "absent", true, true
	if r.Outcome == "done" {
		o.State, o.LiveDrift, o.Identity = "present", true, identity
	}
	return o, nil
}
func (d publication) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	repo, err := d.reviewStep(ctx, s, r)
	if err != nil {
		return err
	}
	if r.ApprovedPin != digest(repo.proof) {
		return reviewRequired
	}
	if d.spec.Managed != nil {
		remote, err := d.projectAPI(ctx, repo.access, s.ID)
		if err != nil {
			return err
		}
		state, err := remote.Inspect(ctx)
		if err != nil {
			return err
		}
		if state.Project == 0 {
			if repo.proof.ProjectID != "new" || *repo.proof.Base != "" || len(r.Receipts) > 0 {
				return workspace.Diverged
			}
			if err = remote.Create(ctx); err != nil {
				return err
			}
			state, err = remote.Inspect(ctx)
		}
		if err != nil || state.Pending > 0 || state.Project <= 0 || !state.Protected || repo.proof.ProjectID != "new" && repo.proof.ProjectID != fmt.Sprint(state.Project) || len(r.Receipts) > 0 && r.Receipts[0].UID != fmt.Sprint(state.Project) {
			return grantRefused
		}
	}
	if s.Action == "stage" {
		return d.pushStage(ctx, s, repo)
	}
	if _, ok := d.steps[s.ID+"/stage"]; ok {
		if err = d.beforePromotion(ctx, s, repo); err != nil {
			return err
		}
	}
	if err = d.checkTransitions(ctx); err != nil {
		return err
	}
	if !time.Now().Before(repo.proof.Expires) {
		return reviewRequired
	}
	return repo.copy.Publish(ctx, repo.access.writer, *repo.proof.Base, repo.target)
}
func (d publication) TrustSource() string {
	return "publish " + d.repo.Project + "#" + d.repo.Branch + " at " + d.op.Commits[d.name]
}
func (d publication) ExclusiveResource() string { return "repository/" + d.name }

func ReviewPackages(p *plan.Plan) map[string]string {
	packages := map[string]string{}
	for _, s := range p.Steps {
		if s.PackageDigest != "" {
			packages[s.Object] = s.PackageDigest
		}
	}
	return packages
}
