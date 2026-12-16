package cli

import (
	"context"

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
	machines := map[string]*api.MachineSpec{}
	hosts := map[string]*api.BareMetalHostSpec{}
	for _, o := range b.Objects {
		if host, ok := o.Spec.(*api.BareMetalHostSpec); ok {
			hosts[o.Metadata.Name] = host
		}
		if scope.Matches(o) {
			machines[o.Metadata.Name] = o.Spec.(*api.MachineSpec)
		}
	}
	p, err := plan.Build(b, scope, false)
	if err != nil {
		return err
	}
	op := &engine.Operation{Commit: head, Plan: p}
	if err := active.PinCredentials(op, false); err != nil {
		return err
	}
	run := engine.Execution{Operation: op, State: state}
	return c.discoverMachines(ctx, active.ID, head, scope.Names, func(ctx context.Context, name string) (providers.Inventory, error) {
		spec := machines[name]
		var host *api.BareMetalHostSpec
		if spec != nil && spec.Hardware != nil {
			host = hosts[spec.Hardware.HostRef]
		}
		return providers.Discover(ctx, c.Store, active, name, spec, host, c.Local, run)
	})
}

func (c *command) discoverMachines(ctx context.Context, owner, head string, names []string, read func(context.Context, string) (providers.Inventory, error)) error {
	result, err := readMachines(c, ctx, names, make([]parallel.Task, len(names)), func(ctx context.Context, i int) (providers.Inventory, error) { return read(ctx, names[i]) })
	if len(result) == 0 {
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
	c.result = map[string]any{"context": owner, "commit": head, "machines": result, "source": source, "requiresBlankInspection": requiresBlank}
	return err
}
