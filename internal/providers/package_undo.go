package providers

import (
	"context"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// packageUndo runs the undo of a step that reverts the Kubernetes step
// before it (PACKAGES-56), with the step's recorded outputs and target access.
type packageUndo struct {
	directRetirement
	play *playStep
}

func (d packageUndo) Undo() string { return d.play.step.Ansible.Undo }

func (d packageUndo) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	c, err := d.access(ctx)
	if err != nil {
		return none, err
	}
	p, err := d.review()
	if err != nil || !p.validFor(time.Now(), d.owner, c.id, s, r) || r.Recipe == nil || r.Identity != d.play.runID()+"/"+r.Recipe.FlowStep {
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
		// The undo rechecks the uid and owner mark of every remaining resource.
		o.State, o.Identity, o.Verified = "present", r.Identity, true
	}
	o.Pin = digest([]any{p, r.ApprovedPin, attempt(r)})
	return o, nil
}

func (d packageUndo) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Outcome != "retiring" || s.Action != "remove" || r.Recipe == nil || r.Recipe.Reverts == "" {
		return retirementBlocked
	}
	state, err := d.play.active.Records()
	if err != nil {
		return err
	}
	history := state.Retired[r.Recipe.Reverts]
	if state.Records[r.Recipe.Reverts].Outcome != "" || len(history) == 0 {
		return retirementBlocked
	}
	if prior := history[len(history)-1]; prior.Commit != r.Commit || prior.Disposition != "remove" || prior.Outcome != "removed" || prior.Recipe == nil || prior.Recipe.PackageDigest != s.PackageDigest {
		return retirementBlocked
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
	j.Book, j.Outputs, j.VendorScript = d.play.step.Ansible.Undo, nil, nil
	_, err = d.play.runner.Package(ctx, j)
	return err
}
