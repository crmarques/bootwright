package providers

import (
	"context"
	"maps"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// PublishedReader resolves transport authority only from a successful
// publication. A fetched blueprint cannot select a new endpoint or key.
func PublishedReader(ctx context.Context, store workspace.Store, active workspace.Context, record engine.Record) (workspace.HTTPSRemote, error) {
	d, err := recordedPublication(ctx, store, active, record)
	if err != nil {
		return workspace.HTTPSRemote{}, err
	}
	a, err := d.fetchAccess(record)
	if err != nil {
		return workspace.HTTPSRemote{}, err
	}
	a, err = a.project(d.repo)
	if err != nil || record.Receipts[0].Name != workspace.PublicationReceiptName(a.reader.URL, a.reader.Branch) {
		return workspace.HTTPSRemote{}, workspace.Diverged
	}
	return a.reader, nil
}

func recordedPublication(ctx context.Context, store workspace.Store, active workspace.Context, record engine.Record) (publication, error) {
	var empty publication
	if record.Action != "publish" || record.Outcome != "done" || len(record.Receipts) != 1 || record.Receipts[0].Kind != "GitBranch" || record.Receipts[0].UID == "" || !strings.HasPrefix(record.Object, "GitRepository/") {
		return empty, workspace.Diverged
	}
	files, err := active.Files(ctx, record.Commit)
	if err != nil {
		return empty, err
	}
	packages, err := store.Packages()
	if err != nil {
		return empty, err
	}
	b, err := blueprint.Resolve(ctx, files, packages)
	if err != nil {
		return empty, err
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		return empty, err
	}
	rt := newRuntime(active, b, &engine.Operation{Plan: p, SecretVersions: record.Pins})
	repo, ok := rt.index[record.Object].Spec.(*api.GitRepositorySpec)
	if !ok {
		return empty, workspace.Diverged
	}
	server, ok := rt.index["GitServer/"+repo.ServerRef].Spec.(*api.GitServerSpec)
	if !ok {
		return empty, workspace.Diverged
	}
	rt.store = store
	return publication{gitServer{rt, server}, strings.TrimPrefix(record.Object, "GitRepository/"), repo}, nil
}

// ReviewedPush uses the last installed route and its credential pins.
// Candidate content can only supply the revisions and package digests
// checked by the independent review.
type ReviewedPush struct {
	driver publication
	record engine.Record
	step   plan.Step
	pin    string
}

func PlanPush(ctx context.Context, store workspace.Store, active workspace.Context, r engine.Record, candidate *plan.Plan, commits map[string]string, base string, checks CopyReport) (*ReviewedPush, error) {
	d, err := recordedPublication(ctx, store, active, r)
	if err != nil {
		return nil, err
	}
	if base == "" || r.Receipts[0].Basis == "" {
		return nil, workspace.Diverged
	}
	s, ok := d.steps[r.Object]
	if !ok || s.Action != "publish" {
		return nil, workspace.Diverged
	}
	d.op.Plan, d.op.Commits, d.op.Commit = candidate, commits, commits["blueprint"]
	for _, check := range checks.Releases {
		d.op.ReleaseTargets = append(d.op.ReleaseTargets, check.Target)
	}
	if err = d.checkTransitions(ctx); err != nil {
		return nil, err
	}
	repo, err := d.review(ctx, r)
	if err != nil {
		return nil, err
	}
	if !repo.proof.matchesCopies(d.name, candidate, checks) || *repo.proof.Base != base || repo.proof.ProjectID != r.Receipts[0].UID {
		return nil, reviewRequired
	}
	obs, err := d.Observe(ctx, s, r)
	if err != nil {
		return nil, err
	}
	if obs.Pin != digest(repo.proof) || !obs.LiveDrift && !obs.Verified {
		return nil, reviewRequired
	}
	return &ReviewedPush{d, r, s, obs.Pin}, nil
}

func (p *ReviewedPush) Publish(ctx context.Context) error {
	r := p.record
	r.ApprovedPin = p.pin
	if err := p.driver.Act(ctx, p.step, r); err != nil {
		return err
	}
	obs, err := p.driver.Observe(ctx, p.step, r)
	if err != nil {
		return err
	}
	if !obs.Verified || obs.Pin != p.pin {
		return workspace.Diverged
	}
	return nil
}

// VerifyImport confirms project identity and branch policy independently
// of content supplied by that branch. Import never opens the writer login.
func VerifyImport(ctx context.Context, store workspace.Store, active workspace.Context, r engine.Record, target string) error {
	d, err := recordedPublication(ctx, store, active, r)
	if err != nil {
		return err
	}
	a, err := d.fetchAccess(r)
	if err != nil {
		return err
	}
	a, err = a.project(d.repo)
	if err != nil {
		return err
	}
	proof, err := reviewFile(active.ID, d.name)
	if err != nil {
		return err
	}
	now := time.Now()
	if proof.Context != active.ID || proof.Repository != d.name || proof.ProjectID != r.Receipts[0].UID || proof.URL != a.reader.URL || proof.Branch != a.reader.Branch || proof.Commits[d.name] != target || !proof.Protected || !proof.AdministratorReviewed || !proof.ScopedGrants || proof.Checked.IsZero() || now.Before(proof.Checked) || !now.Before(proof.Expires) {
		return reviewRequired
	}
	for ref, pin := range a.pins {
		if pin == "" || proof.Credentials[ref] != pin {
			return reviewRequired
		}
	}
	if d.spec.Managed != nil {
		remote, err := d.projectAPI(ctx, a, r.Object)
		if err != nil {
			return err
		}
		return remote.verifyProtected(ctx, proof.ProjectID)
	}
	return nil
}

func (d publication) fetchAccess(record engine.Record) (gitAccess, error) {
	if d.spec.Managed != nil {
		key := repairReaderKey(record)
		version, err := d.active.ReaderVersion(d.repo.ServerRef, record.Object, record.Identity, key.Secret, key.Previous)
		if err != nil {
			return gitAccess{}, err
		}
		if version != key.Previous {
			key.Version = version
			access, err := d.resolveGit(repairManagedReader)
			if err != nil {
				return gitAccess{}, err
			}
			return repairedLogin(d.active, access, key, record.Receipts[0].UID)
		}
	}
	if e := d.spec.External; e != nil {
		name := e.ReadCredentialsRef
		version, err := d.active.ReaderVersion(d.repo.ServerRef, record.Object, record.Identity, name, record.Pins[name])
		if err != nil {
			return gitAccess{}, err
		}
		if version != record.Pins[name] {
			pins := maps.Clone(record.Pins)
			pins[name] = version
			d.op.SecretVersions = pins
			d.read = credentials(d.active, pins)
		}
	}
	return d.readerAccess()
}
