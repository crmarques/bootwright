package cli

import (
	"context"
	"errors"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
)

func (c *command) discover(ctx context.Context) error {
	if c.name == "" {
		return invalid("supply machine names with --name")
	}
	c.kind = string(api.Machine)
	b, head, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	hardware := map[string]*api.MachineHardware{}
	for _, o := range b.Objects {
		if scope.Matches(o) {
			hw := o.Spec.(*api.MachineSpec).Hardware
			if hw == nil || hw.HostRef == "" || hw.RootDisk == nil {
				return errors.New("machines.discovery-unavailable")
			}
			hardware[o.Metadata.Name] = hw
		}
	}
	p, err := plan.Build(b, scope, false)
	if err != nil {
		return err
	}
	op := &engine.Operation{Commit: head, Plan: p}
	drivers, err := providers.Bind(ctx, c.Store, active, b, op, c.Local, false)
	if err != nil {
		return err
	}
	run := engine.Execution{Operation: op, State: state, Drivers: drivers}
	result := make([]providers.Inventory, len(scope.Names))
	err = parallel.Each(ctx, len(result), func(ctx context.Context, i int) error {
		name := scope.Names[i]
		step, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		inventory, err := providers.Discover(step, run, name, hardware[name])
		result[i] = inventory
		return err
	})
	if err != nil {
		return err
	}
	requiresBlank := false
	source := "Redfish"
	for i, m := range result {
		requiresBlank = requiresBlank || m.RequiresBlankInspection
		if i == 0 {
			source = m.Source
		} else if source != m.Source {
			source = "mixed"
		}
	}
	c.result = map[string]any{"context": active.ID, "commit": head, "machines": result, "source": source, "requiresBlankInspection": requiresBlank}
	return nil
}
