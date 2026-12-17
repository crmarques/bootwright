package providers

import (
	"context"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type exportRetirement struct {
	directRetirement
	play *playStep
}

func (d exportRetirement) Undo() string { return d.play.step.Ansible.Undo }

func (p retirementReview) validFor(now time.Time, owner, cluster string, s plan.Step, r engine.Record) bool {
	if p.Context != owner || cluster == "" || p.ClusterID != cluster || p.Step != s.ID || p.Request != s.Request || r.Request != s.Request || p.Disposition != s.Action ||
		r.Outcome != "done" && (r.Outcome != "retiring" || r.Disposition != s.Action) {
		return false
	}
	switch s.Action {
	case "detach":
		return p.AccessVerified && strings.TrimSpace(p.Receiver) != "" && !p.RevokeAccess && !p.CascadeApproved
	case "remove":
		return p.Exclusive && p.ConsumersStopped && r.Creator != ""
	}
	return false
}

func (d exportRetirement) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	c, err := d.access(ctx)
	if err != nil {
		return none, err
	}
	p, err := d.review()
	if err != nil || !p.validFor(time.Now(), d.owner, c.id, s, r) || s.Action == "remove" && !p.RevokeAccess || r.ApprovedPin == "" || r.Recipe == nil || r.Identity != d.play.runID()+"/"+r.Recipe.FlowStep {
		return none, retirementBlocked
	}
	prior, err := d.play.active.Outputs(s.ID, attempt(r))
	if err != nil || len(prior["cephUsers"]) == 0 || len(prior["details"]) == 0 {
		return none, retirementBlocked
	}
	o, err := d.play.Observe(ctx, *r.Recipe, r)
	if err != nil || o.Pin != r.ApprovedPin {
		return none, retirementBlocked
	}
	if o.State != "present" && (s.Action != "remove" || r.Outcome != "retiring" || !o.Stopped) {
		return none, retirementBlocked
	}
	if o.State == "partial" && o.RetrySafe {
		// The package verifies every remaining user and its ownership mark.
		o.State, o.Identity, o.Verified = "present", r.Identity, true
	}
	o.Pin = digest([]any{p, r.ApprovedPin, attempt(r)})
	return o, nil
}

func (d exportRetirement) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Outcome != "retiring" || s.Action != "remove" {
		return retirementBlocked
	}
	state, err := d.play.active.Records()
	if err != nil {
		return err
	}
	for _, name := range []string{"details-secret", "ceph-connection"} {
		step := s.Binding.ID() + "/" + name
		history := state.Retired[step]
		if state.Records[step].Outcome != "" || len(history) == 0 {
			return retirementBlocked
		}
		prior := history[len(history)-1]
		if prior.Commit != r.Commit || prior.Disposition != "remove" || prior.Outcome != "removed" || prior.Recipe == nil || prior.Recipe.PackageDigest != s.PackageDigest {
			return retirementBlocked
		}
		for _, effect := range prior.Receipts {
			if effect.Kind != "Kubernetes" {
				continue
			}
			c, err := d.access(ctx)
			if err != nil || c.id != effect.Basis {
				return retirementBlocked
			}
			ref, err := recordedResource(effect.Name)
			if err != nil {
				return err
			}
			if obj, err := c.get(ctx, ref); err != nil || obj != nil {
				return retirementBlocked
			}
		}
	}
	recorded, _, err := d.play.recorded(*r.Recipe, r, false)
	if err != nil {
		return err
	}
	j, err := d.play.job(ctx, *r.Recipe, r, false, recorded)
	if err != nil {
		return err
	}
	o, err := d.Observe(ctx, s, r)
	if err != nil || !o.Verified || o.Identity != r.Identity {
		return retirementBlocked
	}
	// The pinned inverse uses the original Ceph output and the admin
	// host. Do not lend the operator kubeconfig or export script to it.
	j.Book, j.Outputs = d.play.step.Ansible.Undo, nil
	j.Kubeconfig, j.VendorScript, j.OC = nil, nil, ""
	_, err = d.play.runner.Package(ctx, j)
	return err
}
