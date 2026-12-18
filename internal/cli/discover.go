package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) operationCommand() string {
	if c.inventory != nil {
		return "discover"
	}
	return "apply"
}

func (c *command) build(b *blueprint.Admission, scope *api.TargetSet) (*plan.Plan, error) {
	if c.inventory != nil {
		return plan.Inventory(b, c.inventory)
	}
	return plan.Build(b, scope, c.bindings)
}

type inventoryResult interface {
	Result() (providers.Inventory, error)
}

// resolvable is a refusal whose next command resolves it.
type resolvable struct{ text, next string }

func (r resolvable) Error() string { return r.text }
func (r resolvable) Next() string  { return r.next }

// discover runs the inventory steps of the selected Machines, with their
// prerequisites, as one recorded operation of the apply pipeline; a Machine
// without an inventory step keeps the Redfish read (MACHINES-58).
func (c *command) discover(ctx context.Context) error {
	c.kind = string(api.Machine)
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	c.context = active.Name
	b, head, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	names := batchNames(b.Objects, scope)
	planned, err := plan.Inventory(b, names)
	if err != nil {
		return err
	}
	var booted, read []string
	for _, name := range names {
		if slices.ContainsFunc(planned.Steps, func(s plan.Step) bool { return s.ID == plan.InventoryID(name) }) {
			booted = append(booted, name)
		} else {
			read = append(read, name)
		}
	}
	results := map[string]providers.Inventory{}
	failures := map[string]error{}
	if len(read) > 0 {
		if err = c.readInventories(ctx, active, b, head, &api.TargetSet{Kind: api.Machine, Names: read}, read, results, failures); err != nil {
			return err
		}
	}
	var preview map[string]any
	var operation string
	var applied error
	if len(booted) > 0 {
		before, err := active.Records()
		if err != nil {
			return err
		}
		c.inventory, c.lifecycle, c.name, c.selector = booted, "apply", strings.Join(booted, ","), ""
		applied = c.apply(ctx)
		c.lifecycle = ""
		preview, _ = c.result.(map[string]any)
		state, err := active.Records()
		if err != nil {
			return errors.Join(applied, err)
		}
		ran := state.Last != nil && state.Last.Command == "discover" && (before.Last == nil || before.Last.ID != state.Last.ID)
		if applied != nil && !ran {
			if len(read) > 0 {
				_, issues := readMachines(c, ctx, read, make([]parallel.Task, len(read)), func(_ context.Context, i int) (providers.Inventory, error) {
					return results[read[i]], failures[read[i]]
				})
				var batch diagnosticBatch
				if errors.As(issues, &batch) {
					c.notes = append(c.notes, batch...)
				}
			}
			return applied
		}
		if ran {
			operation = state.Last.ID
		}
		for _, name := range booted {
			id := plan.InventoryID(name)
			reader, ok := c.drivers[id].(inventoryResult)
			if !ok {
				failures[name] = errors.New("machines.discovery-unavailable: the inventory step has no driver")
				continue
			}
			result, err := reader.Result()
			if err = c.bootedInventory(name, booted, operation, ran && state.Records[id].Outcome != "done", result, err); err != nil {
				failures[name] = err
			} else {
				results[name] = result
			}
		}
	}
	err = c.discoverMachines(ctx, active.ID, head, names, func(_ context.Context, name string) (providers.Inventory, error) {
		return results[name], failures[name]
	})
	err = c.withApplied(err, applied, booted)
	if m, ok := c.result.(map[string]any); ok {
		if preview != nil && preview["plan"] != nil {
			m["plan"] = preview["plan"]
		}
		if operation != "" {
			m["operation"] = operation
		}
	}
	return err
}

// bootedInventory refuses an inventory step's result unless its observation
// read the disks: a step that waits for its prerequisites, a dry run and a
// step that did not run prove nothing.
func (c *command) bootedInventory(name string, booted []string, operation string, unfinished bool, result providers.Inventory, err error) error {
	switch {
	case err != nil:
		return err
	case unfinished:
		return resolvable{"machines.discovery-unavailable: the inventory step of Machine/" + name + " did not finish; inspect the operation log",
			"bootwright logs --context " + c.context + " --operation " + operation}
	case result.Machine != "" && result.Source != providers.LinuxBootRequired:
		return nil
	case c.dry:
		return resolvable{"machines.discovery-unavailable: Machine/" + name + " needs the RAM-only inventory boot that this plan prepares; the dry run reads no disks",
			"bootwright machine discover --context " + c.context + " --name " + strings.Join(booted, ",")}
	}
	return resolvable{"machines.discovery-unavailable: the inventory step of Machine/" + name + " did not run in this operation", c.continueHint(c.context, operation)}
}

// continueHint names the command that continues a recorded operation.
func (c *command) continueHint(context, operation string) string {
	if operation == "" {
		return "bootwright machine discover --context " + context + " --name " + c.name
	}
	return "bootwright operation resume --context " + context + " --id " + operation
}

// withApplied keeps the failure of a prerequisite step of the discover plan
// beside the Machines it left without an inventory, cause first; a failed
// inventory step is already reported for its Machine.
func (c *command) withApplied(err, applied error, booted []string) error {
	if applied == nil {
		return err
	}
	var stalled *engine.CheckProgress
	if errors.As(applied, &stalled) && slices.ContainsFunc(booted, func(name string) bool { return stalled.Step == plan.InventoryID(name) }) {
		return err
	}
	var batch diagnosticBatch
	if !errors.As(err, &batch) {
		return errors.Join(applied, err)
	}
	code, ok := errorCode(applied)
	if !ok {
		code = "safety.unknown-state"
	}
	first := diagnostic{Code: code, Class: c.classify(code, "failed"), Message: applied.Error()}
	if stalled != nil {
		first = c.stalledCheck(*stalled, "failed")
	}
	var hinted interface{ Next() string }
	if first.Next == "" && errors.As(applied, &hinted) {
		first.Next = hinted.Next()
	}
	return append(diagnosticBatch{first}, batch...)
}

// readInventories reads the Redfish inventory of Machines that plan no
// inventory step; it never boots them.
func (c *command) readInventories(ctx context.Context, active workspace.Context, b *blueprint.Admission, head string, scope *api.TargetSet, names []string, results map[string]providers.Inventory, failures map[string]error) error {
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
	state, err := active.Records()
	if err != nil {
		return err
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
	targets := bmcTargets(b.Objects, names)
	found := make([]providers.Inventory, len(names))
	failed := make([]error, len(names))
	if err = parallel.Run(ctx, targets.tasks(names), parallel.Independent, func(ctx context.Context, i int) error {
		step, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		name := names[i]
		var job *providers.InventoryBoot
		found[i], job, failed[i] = providers.PrepareDiscovery(step, c.Store, active, b, name, targets[name].machine, targets[name].host, c.Local, run)
		if job != nil && failed[i] == nil {
			failed[i] = errors.New("machines.discovery-unavailable: declare the MachineImage and ArtifactServer that serve the RAM-only inventory (MACHINES-48)")
		}
		return nil
	}); err != nil {
		return err
	}
	for i, name := range names {
		results[name], failures[name] = found[i], failed[i]
	}
	return nil
}

func (c *command) discoverMachines(ctx context.Context, owner, head string, names []string, read func(context.Context, string) (providers.Inventory, error)) error {
	result, err := readMachines(c, ctx, names, make([]parallel.Task, len(names)), func(ctx context.Context, i int) (providers.Inventory, error) { return read(ctx, names[i]) })
	if len(result) == 0 {
		return err
	}
	requiresBlank := false
	source := result[0].Source
	for _, m := range result {
		requiresBlank = requiresBlank || m.RequiresBlankInspection
		if source != m.Source {
			source = "mixed"
		}
	}
	c.result = map[string]any{"context": owner, "commit": head, "machines": result, "source": source, "requiresBlankInspection": requiresBlank}
	return err
}
