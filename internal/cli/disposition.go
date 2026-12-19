package cli

import (
	"context"
	"errors"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) checkDisposition() error {
	binding := c.kind == string(api.AddonBinding) || c.kind == "" && slices.ContainsFunc(strings.Split(c.name, ","), func(n string) bool { return strings.HasPrefix(n, string(api.AddonBinding)+"/") })
	if c.target != "" && (!binding || (c.name == "" && c.selector == "") || strings.Contains(c.name, ",") || strings.ContainsAny(c.target, ",/ \n\t")) {
		return invalid("--target requires one named AddonBinding and a single target")
	}
	if c.disposition != "" && (c.all || !binding && !c.undeclared || !slices.Contains([]string{"retain", "detach", "remove"}, c.disposition)) {
		return invalid("choose retain, detach or remove for a binding or undeclared runs")
	}
	return nil
}

// Prove the recorded recipe can still be read, including each selected
// package, dependency and handoff. No current selector expands retention.
func (c *command) checkRecipe(ctx context.Context, active workspace.Context, rec engine.Record, state *engine.State) error {
	incomplete := errors.New("destroy.in-use: missing or incomplete retention recipe")
	step := rec.Recipe
	if step == nil || step.Binding == nil || rec.Sources[api.Blueprint] != rec.Commit || rec.Commit == "" {
		return incomplete
	}
	files, err := active.Files(ctx, rec.Commit)
	if err != nil {
		return err
	}
	packages, err := c.Store.PackagesContext(ctx)
	if err != nil {
		return err
	}
	b, err := blueprint.Resolve(ctx, files, packages)
	if err != nil {
		return err
	}
	id := step.Binding.ID()
	run, ok := b.Runs[id]
	if !ok || b.Packages[run.Binding.Addon].Digest != step.PackageDigest {
		return incomplete
	}
	graph, err := plan.Build(b, &api.TargetSet{Kind: api.AddonBinding, Names: []string{step.Binding.BindingRef}}, false)
	if err != nil {
		return err
	}
	found := false
	for _, s := range graph.Steps {
		if s.Binding == nil || s.Binding.ID() != id {
			continue
		}
		have, activeStep := state.Records[s.ID]
		retiring := c.disposition == "remove" || c.disposition == "detach"
		if !activeStep && retiring {
			history := state.Retired[s.ID]
			if len(history) == 0 {
				return incomplete
			}
			have = history[len(history)-1]
			if have.Disposition != c.disposition || have.Outcome != "detached" && have.Outcome != "removed" {
				return incomplete
			}
		}
		if activeStep && have.Outcome != "done" && (!retiring || have.Outcome != "retiring" || have.Disposition != c.disposition) {
			return incomplete
		}
		if have.Recipe == nil || have.Recipe.ID != s.ID || have.Recipe.Request != have.Request || have.Recipe.PackageDigest != step.PackageDigest || have.Identity == "" || have.Commit != rec.Commit || have.Recipe.Target != step.Target {
			return incomplete
		}
		if !activeStep {
			continue
		}
		for _, need := range have.Needs {
			if state.Records[need].Outcome != "done" {
				return incomplete
			}
		}
		if step.ID == s.ID {
			found = true
		}
	}
	if !found {
		return incomplete
	}
	name := step.Binding.RepositoryRef
	if name != "" {
		for _, o := range b.Objects {
			if o.Kind != api.GitRepository || o.Metadata.Name != name {
				continue
			}
			layer, exists, err := active.Layer(ctx, name, o.Spec.(*api.GitRepositorySpec).Branch)
			if err != nil || !exists || rec.Sources[name] == "" {
				return incomplete
			}
			_, err = layer.Files(ctx, rec.Sources[name])
			return err
		}
		return incomplete
	}
	return nil
}
