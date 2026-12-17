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
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) discover(ctx context.Context) error {
	if c.name == "" {
		return invalid("supply machine names with --name")
	}
	c.kind = string(api.Machine)
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	c.context = active.Name
	if !c.dry {
		lock, err := active.OperationLock()
		if err != nil {
			return err
		}
		defer lock.Close()
		ctx = runner.WithOperationLock(ctx, lock)
		unlock, err := active.OnlineEdit()
		if err != nil {
			return err
		}
		defer unlock()
		point, err := active.Recovery()
		if err != nil {
			return err
		}
		if point != nil {
			return errors.New("state.recovery-required")
		}
	}
	b, head, scope, err := c.selected(ctx)
	if err != nil {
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
	names := scope.Names
	jobs := make([]*providers.InventoryBoot, len(names))
	results := make([]providers.Inventory, len(names))
	failures := make([]error, len(names))
	tasks := make([]parallel.Task, len(names))
	if err = parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
		step, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		name := names[i]
		spec := machines[name]
		var host *api.BareMetalHostSpec
		if spec != nil && spec.Hardware != nil {
			host = hosts[spec.Hardware.HostRef]
		}
		results[i], jobs[i], failures[i] = providers.PrepareDiscovery(step, c.Store, active, b, name, spec, host, c.Local, run)
		return nil
	}); err != nil {
		return err
	}
	var boots []string
	var claims []workspace.MachineClaim
	indices := map[string]int{}
	for i, j := range jobs {
		indices[names[i]] = i
		if j != nil {
			boots = append(boots, names[i])
			claims = append(claims, j.Claim())
		}
	}
	if len(boots) > 0 && !c.dry {
		if err = c.authorize(map[string]any{"action": "Boot RAM-only Linux inventory, power off and eject inventory media", "machines": boots, "commit": head}); err != nil {
			return err
		}
		if err = c.Store.ReserveHardware(claims); err != nil {
			return err
		}
		progress := c.progress(len(boots))
		if err = parallel.Run(ctx, make([]parallel.Task, len(boots)), parallel.Independent, func(ctx context.Context, k int) error {
			i := indices[boots[k]]
			step, cancel := context.WithTimeout(ctx, time.Hour)
			defer cancel()
			step, finish := progress.begin(step, k, "Inventory", "Machine/"+names[i], false)
			results[i], failures[i] = jobs[i].Run(step)
			finish(failures[i] == nil)
			return nil
		}); err != nil {
			return err
		}
	}
	return c.discoverMachines(ctx, active.ID, head, names, func(_ context.Context, name string) (providers.Inventory, error) {
		i := indices[name]
		return results[i], failures[i]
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
