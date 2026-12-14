package cli

import (
	"context"
	"errors"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
)

func (c *command) power(ctx context.Context) error {
	verb := strings.TrimPrefix(strings.TrimPrefix(c.path, "machine "), "power ")
	if verb == "media eject" {
		verb = "eject-media"
	}
	if verb == "bmc restart" {
		verb = "restart-bmc"
	}
	if c.name == "" || verb == "check" && strings.Contains(c.name, ",") {
		return invalid("supply the machine name with --name")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	c.context = active.Name
	if verb != "check" {
		release, err := active.Maintenance()
		if err != nil {
			return errors.New("safety.object-busy")
		}
		defer release()
		if p, err := active.Recovery(); err != nil {
			return err
		} else if p != nil {
			return errors.New("state.recovery-required")
		}
	}
	c.kind = string(api.Machine)
	b, head, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.Replacement != nil {
		return pendingReplacement
	}
	machines := map[string]*api.MachineSpec{}
	for _, o := range b.Objects {
		if !scope.Matches(o) {
			continue
		}
		spec := o.Spec.(*api.MachineSpec)
		if spec.Access != nil && spec.Access.Local != nil {
			return errors.New("safety.controller-target")
		}
		if spec.OS.Provided != nil {
			return errors.New("machines.power-refused")
		}
		machines[o.Metadata.Name] = spec
	}
	graph, err := plan.Build(b, scope, false)
	if err != nil {
		return err
	}
	op := &engine.Operation{Commit: head, Plan: graph}
	drivers, err := providers.Bind(ctx, c.Store, active, b, op, c.Local, false)
	if err != nil {
		return err
	}
	run := engine.Execution{State: state, Operation: op, Drivers: drivers}
	var controls []*providers.Control
	for _, name := range scope.Names {
		target, err := providers.MachineControl(active.ID, name, machines[name], c.Local, run)
		if err != nil {
			return err
		}
		if verb == "eject-media" {
			target.BindMedia(active, state)
		}
		controls = append(controls, target)
	}
	readings := make([]providers.MachineState, len(controls))
	for i, target := range controls {
		step, cancel := context.WithTimeout(ctx, 5*time.Minute)
		readings[i], err = target.Check(step, verb)
		cancel()
		if err != nil {
			c.result = map[string]any{"machines": readings[:i+1]}
			return err
		}
	}
	c.result = map[string]any{"action": verb, "hard": c.hard, "machines": readings}
	if verb == "check" {
		return nil
	}
	if err = c.authorize(c.result); err != nil || c.dry {
		return err
	}
	for i, target := range controls {
		step, cancel := context.WithTimeout(ctx, 15*time.Minute)
		readings[i], err = target.Change(step, verb, c.hard, readings[i])
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}
