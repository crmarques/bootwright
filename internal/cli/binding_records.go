package cli

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func isBindingRecord(r engine.Record) bool {
	kind, _, _ := strings.Cut(r.Object, "/")
	return api.Kind(kind) == api.AddonBinding
}

// BINDINGS-4. Old records used the author's binding name. Only the
// recorded blueprint can establish which package and target that meant.
// This is a read-only projection until the normal locked operation save.
func (c *command) planRecords(ctx context.Context, active workspace.Context) (*engine.State, error) {
	state, err := active.Records()
	if err != nil || c.verb() == "forget" {
		return state, err
	}
	old := map[string]*blueprint.Admission{}
	resolve := func(commit string) (*blueprint.Admission, error) {
		if b := old[commit]; b != nil {
			return b, nil
		}
		files, err := active.Files(ctx, commit)
		if err != nil {
			return nil, err
		}
		pkgs, err := c.Store.PackagesContext(ctx)
		if err != nil {
			return nil, err
		}
		b, err := blueprint.Resolve(ctx, files, pkgs)
		if err != nil {
			return nil, err
		}
		old[commit] = b
		return b, nil
	}
	ambiguous := errors.New("apply.pending-object: cannot prove previous add-on run identity")
	// Preserve withdrawal barriers under the same keys as new plans.
	for _, key := range slices.Sorted(maps.Keys(state.Retired)) {
		history := state.Retired[key]
		if len(history) == 0 {
			continue
		}
		last := history[len(history)-1]
		if !isBindingRecord(last) || last.Disposition != "remove" && last.Disposition != "detach" && last.Outcome != "forgotten" {
			continue
		}
		step := last.Recipe
		if step == nil || step.Binding == nil {
			return nil, ambiguous
		}
		if step.Binding.RunName != "" {
			continue
		}
		b, err := resolve(last.Commit)
		if err != nil {
			return nil, err
		}
		id := b.RunID(step.Binding.BindingGoal)
		suffix, ok := strings.CutPrefix(key, step.Binding.ID()+"/")
		if !ok || id == "" {
			return nil, ambiguous
		}
		next := id + "/" + suffix
		if next != key {
			if len(state.Retired[next]) > 0 {
				return nil, ambiguous
			}
			// Mark the migrated barrier so a second read uses the same key.
			updated := *step
			binding := *step.Binding
			for _, bp := range b.Bindings {
				if bp.ID() == id {
					binding = bp
					break
				}
			}
			updated.ID, updated.Binding = next, &binding
			history[len(history)-1].Recipe = &updated
			state.Retired[next] = history
			delete(state.Retired, key)
		}
	}
	moved := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(state.Records)) {
		r := state.Records[key]
		if !isBindingRecord(r) {
			if c.verb() != "destroy" && r.Immutable == "" && r.Request != "" && r.Commit != "" && plan.NeedsHistoricalIdentity(r.Object) {
				b, err := resolve(r.Commit)
				if err != nil {
					return nil, err
				}
				r.Immutable, r.ImmutableMembers, err = plan.HistoricalIdentity(b, r.Object)
				if err != nil {
					return nil, err
				}
				state.Records[key] = r
			}
			continue
		}
		recipe := r.Recipe
		if recipe == nil || recipe.Binding == nil {
			return nil, ambiguous
		}
		if recipe.Binding.RunName != "" {
			continue
		}
		if r.Commit == "" || r.Sources[api.Blueprint] != r.Commit || recipe.ID != key || recipe.Request != r.Request || r.Outcome != "done" || r.Identity == "" {
			return nil, ambiguous
		}
		b, err := resolve(r.Commit)
		if err != nil {
			return nil, err
		}
		id := b.RunID(recipe.Binding.BindingGoal)
		if id == "" || !strings.HasPrefix(key, recipe.Binding.ID()+"/") {
			return nil, ambiguous
		}
		next := id + strings.TrimPrefix(key, recipe.Binding.ID())
		if _, exists := state.Records[next]; exists && next != key || len(state.Retired[next]) > 0 {
			return nil, ambiguous
		}
		p, err := plan.Build(b, &api.TargetSet{Kind: api.AddonBinding, Names: []string{recipe.Binding.BindingRef}}, false)
		if err != nil {
			return nil, err
		}
		index := slices.IndexFunc(p.Steps, func(s plan.Step) bool { return s.ID == next })
		if index < 0 {
			return nil, ambiguous
		}
		step := p.Steps[index]
		if step.Binding == nil || step.Object != r.Object || step.Target != recipe.Target || step.FlowStep != recipe.FlowStep || step.Action != r.Action || step.PackageDigest != recipe.PackageDigest {
			return nil, ambiguous
		}
		if step.Candidate != nil && step.Binding.RepositoryRef != "" {
			one := &plan.Plan{Steps: []plan.Step{step}}
			if err := pinLocalContent(ctx, active, b, one, r.Sources, state); err != nil {
				return nil, err
			}
			step = one.Steps[0]
		}
		r.PreviousProducer, r.PreviousRequest, r.PreviousAttempt = key, r.Request, r.Attempt
		r.Request, r.Immutable, r.Recipe = step.Request, step.Immutable, &step
		delete(state.Records, key)
		state.Records[next] = r
		moved[key] = next
	}
	if len(moved) > 0 {
		for id, r := range state.Records {
			for i, dep := range r.Needs {
				if next, ok := moved[dep]; ok {
					r.Needs[i] = next
				}
			}
			if r.Recipe != nil {
				r.Recipe.Needs = slices.Clone(r.Needs)
			}
			state.Records[id] = r
		}
	}
	return state, nil
}
