package providers

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/workspace"
)

// External policy must keep the protected branch in force throughout.
// The reviewed exception is restricted server-side to exactly one update.
type branchGrant struct {
	Expires      time.Time `json:"expires"`
	Secret       string    `json:"secret"`
	Version      string    `json:"version"`
	SingleUpdate bool      `json:"singleUpdate"`
}

type closure struct {
	Context   string    `json:"context"`
	Review    string    `json:"review"`
	Protected bool      `json:"protected"`
	Revoked   bool      `json:"revoked"`
	Checked   time.Time `json:"checked"`
}

var protectionRequired = errors.New("git.protection-required: verify closure of the temporary branch grant before further publication")

func checkProtection(store workspace.Store, owner, name string) (string, error) {
	id, armed, err := store.ProtectionBarrier(owner, name)
	if err != nil || id == "" {
		return id, err
	}
	var proof closure
	if _, err = protected.Closures.Admit(protected.Closures.Path(owner, name), owner, time.Now(), &proof, func() bool {
		return proof.Review == id && proof.Protected && proof.Revoked && !proof.Checked.Before(armed)
	}); err != nil {
		return id, protectionRequired
	}
	return id, nil
}

func CheckProtection(store workspace.Store, owner, name string) error {
	_, err := checkProtection(store, owner, name)
	return err
}

type Replacement struct {
	checks                   CopyReport
	access                   gitAccess
	d                        publication
	record                   engine.Record
	base, target, prior, pin string
}

func PlanReplacement(ctx context.Context, store workspace.Store, active workspace.Context, r engine.Record, candidate *plan.Plan, commits map[string]string, base string, checks CopyReport) (*Replacement, error) {
	d, err := recordedPublication(ctx, store, active, r)
	if err != nil {
		return nil, err
	}
	d.op.Plan, d.op.Commits, d.op.Commit = candidate, commits, commits["blueprint"]
	for _, check := range checks.Releases {
		d.op.ReleaseTargets = append(d.op.ReleaseTargets, check.Target)
	}
	if err = d.checkTransitions(ctx); err != nil {
		return nil, err
	}
	prior, err := checkProtection(store, active.ID, d.name)
	if err != nil {
		return nil, err
	}
	replacement := &Replacement{checks: checks, d: d, record: r, base: base, target: commits[d.name], prior: prior}
	_, _, err = replacement.verify(ctx)
	if err != nil {
		return nil, err
	}
	return replacement, nil
}

func (p *Replacement) Pin() string { return p.pin }

func (p *Replacement) verify(ctx context.Context) (workspace.Context, workspace.HTTPSRemote, error) {
	d := p.d
	var repo workspace.Context
	var writer workspace.HTTPSRemote
	proof, err := reviewFile(d.active.ID, d.name)
	if err != nil || proof.Force == nil || !proof.Force.SingleUpdate || proof.Force.Secret == "" || proof.Force.Version == "" {
		return repo, writer, reviewRequired
	}
	a, err := d.accessGit()
	if err != nil {
		return repo, writer, err
	}
	a, err = a.project(d.repo)
	if err != nil {
		return repo, writer, err
	}
	if err = d.checkTransitions(ctx); err != nil {
		return repo, writer, err
	}
	receipt := p.record.Receipts[0]
	hash := proof.pin()
	if !proof.matchesCopies(d.name, d.op.Plan, p.checks) || proof.validate(time.Now(), d.active.ID, d.name, a, d.op.Commits, ReviewPackages(d.op.Plan)) != nil || *proof.Base != p.base || p.base == "" || p.base == p.target || proof.ProjectID != receipt.UID || receipt.Name != workspace.PublicationReceiptName(a.reader.URL, a.reader.Branch) || p.pin != "" && hash != p.pin || p.prior == hash {
		return repo, writer, reviewRequired
	}
	repo = d.active
	if d.name != "blueprint" {
		var found bool
		repo, found, err = d.active.Layer(ctx, d.name, d.repo.Branch)
		if err != nil || !found {
			return repo, writer, workspace.Diverged
		}
	}
	if receipt.Basis == "" || repo.FastForward(ctx, receipt.Basis, p.target) != nil {
		return repo, writer, workspace.Diverged
	}
	grant := proof.Force
	v, err := d.active.Current(grant.Secret)
	if err != nil {
		return repo, writer, err
	}
	if v.ID != grant.Version || !v.Expires.IsZero() && !time.Now().Before(v.Expires) || grant.Expires.After(proof.Expires) || !time.Now().Before(grant.Expires) || grantOutlives(grant.Expires, proof.Checked) {
		return repo, writer, reviewRequired
	}
	writer, err = gitLogin(v.Parts, a.reader.CA)
	if err != nil || bytes.Equal(writer.Password, a.writer.Password) || bytes.Equal(writer.Password, a.reader.Password) {
		return repo, writer, reviewRequired
	}
	writer.URL, writer.Branch = a.reader.URL, a.reader.Branch
	if err := p.verifyProtection(ctx, a); err != nil {
		return repo, writer, err
	}
	head, err := repo.RemoteHead(ctx, a.reader)
	if err != nil || head != p.base {
		return repo, writer, workspace.Diverged
	}
	if !time.Now().Before(grant.Expires) || !v.Expires.IsZero() && !time.Now().Before(v.Expires) {
		return repo, writer, reviewRequired
	}
	p.access = a
	p.pin = hash
	return repo, writer, nil
}

// The independent service enforces the single-transition exception on both
// kinds of server. A managed service additionally exposes its native project
// identity and protected branch settings through the recorded toolbox.
func (p *Replacement) verifyProtection(ctx context.Context, a gitAccess) error {
	if p.d.spec.Managed == nil {
		return nil
	}
	remote, err := p.d.projectAPI(ctx, a, p.record.Object)
	if err != nil {
		return err
	}
	return remote.verifyProtected(ctx, p.record.Receipts[0].UID)
}

func (p *Replacement) Publish(ctx context.Context) error {
	repo, grant, err := p.verify(ctx)
	if err != nil {
		return err
	}
	d := p.d
	if err = d.checkTransitions(ctx); err != nil {
		return err
	}
	if err = d.store.ArmProtection(d.active.ID, d.name, p.prior, p.pin); err != nil {
		return err
	}
	err = repo.ReplaceBranch(ctx, grant, p.access.reader, p.base, p.target)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	native := p.verifyProtection(cleanup, p.access)
	_, closed := checkProtection(d.store, d.active.ID, d.name)
	return errors.Join(native, closed, err)
}

func grantOutlives(expires, checked time.Time) bool {
	return expires.After(checked.Add(reviewWindow))
}
