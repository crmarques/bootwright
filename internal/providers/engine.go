package providers

import (
	"context"
	"errors"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Fleet membership is a declaration. Import, fencing and hub promotion
// are never side effects of recording the selected hub.
type fleetDeclaration struct{}

func (fleetDeclaration) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	return engine.Observation{State: "present", Verified: true, Identity: s.ID, Refresh: true, Note: "Membership declaration only. No member import or failover."}, ctx.Err()
}
func (fleetDeclaration) Act(context.Context, plan.Step, engine.Record) error {
	return errors.New("no fleet mutation permitted")
}

type engineCheck struct {
	*runtime
	binding string
}

func (d engineCheck) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	c, err := d.access(ctx, s.Target)
	if err != nil {
		return engine.Observation{}, err
	}
	target, _ := d.clusterObject(s.Target)
	goal := api.BindingGoal{BindingRef: d.binding, TargetName: s.Target, TargetKind: target.Kind}
	run := d.b.Runs[goal.ID()]
	for _, cap := range run.Package.Delivers {
		if cap.Capability != "gitOpsEngine" {
			continue
		}
		ready, err := c.ready(ctx, cap.Ready, nil)
		if err != nil {
			return engine.Observation{}, err
		}
		if !ready {
			return engine.Observation{}, engine.AwaitingInput
		}
		ns, err := delivery.EngineNamespace(run)
		if err != nil || ns == "" {
			return engine.Observation{}, engine.AwaitingInput
		}
		project, err := c.get(ctx, api.ResourceCheck{Kind: "AppProject", APIVersion: "argoproj.io/v1alpha1", Namespace: ns, Name: "default"})
		if err != nil || project == nil {
			return engine.Observation{}, engine.AwaitingInput
		}
		if !closedProject(project) {
			return engine.Observation{}, errors.New("engine.invalid: default project grants access")
		}
		for _, check := range cap.Ready {
			if check.Field == nil || check.Field.Kind != "ArgoCD" || check.Field.Namespace != ns || check.Field.Name == "" {
				continue
			}
			instance, err := c.get(ctx, check.Field.ResourceCheck)
			if err != nil || instance == nil || pathValue(instance, "spec.disableAdmin") != true {
				return engine.Observation{}, grantRefused
			}
			receipt := engine.Receipt{Kind: "ArgoCD", Name: check.Field.Name, UID: uid(instance), Basis: c.id}
			id := c.id + "/" + ns + "/" + uid(project) + "/" + uid(instance)
			return engine.Observation{State: "present", Identity: id, Pin: c.id, Verified: true, Refresh: true, Receipts: []engine.Receipt{receipt}}, nil
		}
		return engine.Observation{}, grantRefused
	}
	return engine.Observation{}, errors.New("bindings.not-delivered")
}
func (d engineCheck) Act(context.Context, plan.Step, engine.Record) error {
	return errors.New("engine is managed by its binding")
}
