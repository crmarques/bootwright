package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type teardown struct {
	b        *blueprint.Admission
	state    *engine.State
	selected map[string]bool
}

// A removal that keeps the host, such as a claim, does not take a step's
// effects with it.
func (t teardown) removes(id string) bool {
	r, ok := t.state.Records[id]
	return ok && t.selected[id] && r.Recipe == nil && r.Creator != "" && r.Action != "inventory" && r.Action != "claim"
}

// DESTROY-60: an undo writes to nothing of these kinds.
var effectFree = []string{"Secret", "MachineImage", "GitOpsBinding"}

// kept names what the plan keeps of the places an ansible step can reach
// outside its target: what its run needs, which only its first step records,
// through the steps of every run it needs.
func (t teardown) kept(id string) string {
	r := t.state.Records[id]
	runs := map[string]bool{}
	external := func(run string) string {
		if runs[run] || t.b == nil || t.b.Dependencies == nil {
			return ""
		}
		runs[run] = true
		if spec, ok := t.b.Runs[run]; ok && len(spec.Binding.ExternalServices) > 0 {
			return "external service " + slices.Sorted(maps.Keys(spec.Binding.ExternalServices))[0]
		}
		return ""
	}
	if service := external(r.Recipe.Binding.ID()); service != "" {
		return service
	}
	seen := map[string]bool{}
	queue := slices.Clone(r.Needs)
	for len(queue) > 0 {
		need := queue[0]
		queue = queue[1:]
		if seen[need] || need == r.Recipe.Target {
			continue
		}
		seen[need] = true
		if n, ok := t.state.Records[need]; ok && n.Recipe != nil && n.Recipe.Binding != nil {
			if n.Recipe.Binding.ID() != r.Recipe.Binding.ID() && !t.removes(n.Recipe.Target) {
				return need
			}
			if service := external(n.Recipe.Binding.ID()); service != "" {
				return service
			}
			queue = append(queue, n.Needs...)
			continue
		}
		kind, _, _ := strings.Cut(need, "/")
		if !slices.Contains(effectFree, kind) && !t.removes(need) {
			return need
		}
	}
	return ""
}

// DESTROY-60: --all retires a step whatever choice its record holds.
func (t teardown) overridden(p *plan.Plan) []string {
	var lines []string
	for _, s := range p.Steps {
		if s.Action == "release" && s.Binding != nil && t.state.Records[s.ID].Disposition == "retain" {
			lines = append(lines, s.ID+": recorded retain is released, and its effects stay on "+s.Target)
		}
		for _, id := range s.RetireWith {
			if r := t.state.Records[id]; r.Recipe != nil && r.Disposition == "retain" {
				lines = append(lines, id+": recorded retain is retired with "+s.ID)
			}
		}
	}
	return lines
}

// DESTROY-60: a run step retires with the target that the plan removes, or
// releases a record whose effects no undo removes. Any other step needs a
// disposition first, which --all never chooses.
func (c *command) teardownRuns(b *blueprint.Admission, state *engine.State, selected map[string]bool, members map[string][]string, grouped map[string]bool) (map[string]bool, error) {
	t := teardown{b, state, selected}
	released := map[string]bool{}
	var refused []string
	next := ""
	for _, id := range slices.Sorted(maps.Keys(selected)) {
		r := state.Records[id]
		if r.Recipe == nil || r.Recipe.Binding == nil {
			continue
		}
		target := r.Recipe.Target
		undo, known := declaresUndo(b, r.Recipe)
		outside := r.Action == "ansible" && r.Recipe.Reverts == ""
		keep := ""
		if outside {
			keep = t.kept(id)
		}
		if t.removes(target) && !grouped[target] && destroyLosesData(target) && !(outside && (undo || !known) && keep != "") {
			members[target] = append(members[target], id)
			grouped[id] = true
			continue
		}
		if !t.removes(target) && outside && known && !undo {
			released[id] = true
			continue
		}
		if keep == "" {
			keep = target
		}
		refused = append(refused, fmt.Sprintf("%s needs %s, whose contents this plan keeps", id, keep))
		if next == "" {
			next = c.dispositionPreview(r.Recipe.Binding)
		}
	}
	if len(refused) > 0 {
		return nil, engine.Remedy{Next: next, Err: fmt.Errorf("destroy.disposition-required: retire these add-on steps before --all: %s", strings.Join(refused, "; "))}
	}
	return released, nil
}

// DESTROY-38: an ansible step without undo leaves its effects on what the
// plan keeps.
func (t teardown) leftInPlace(p *plan.Plan) []string {
	var left []string
	note := func(id, where string) {
		left = append(left, id+": the effects of a step without undo on "+where)
	}
	for _, s := range p.Steps {
		if s.Action == "release" && s.Binding != nil {
			note(s.ID, s.Target)
		}
		for _, id := range s.RetireWith {
			r := t.state.Records[id]
			if r.Recipe == nil || r.Recipe.Binding == nil || r.Action != "ansible" || r.Recipe.Reverts != "" {
				continue
			}
			if undo, known := declaresUndo(t.b, r.Recipe); known && !undo {
				if where := t.kept(id); where != "" {
					note(id, where)
				}
			}
		}
	}
	return left
}

func declaresUndo(b *blueprint.Admission, s *plan.Step) (undo, known bool) {
	if b == nil || b.Dependencies == nil {
		return false, false
	}
	run, ok := b.Runs[s.Binding.ID()]
	if !ok || run.Package == nil || b.Packages[run.Binding.Addon].Digest != s.PackageDigest {
		return false, false
	}
	for _, step := range run.Package.Flow {
		if step.Name == s.FlowStep {
			return step.Ansible != nil && step.Ansible.Undo != "", true
		}
	}
	return false, false
}

// Only a run on an OpenShift cluster has a disposition (BindingRetirement).
func (c *command) dispositionPreview(binding *api.BindingPlan) string {
	if binding.TargetKind != api.OpenShiftCluster {
		return "bootwright forget --context " + c.context + " --kind AddonBinding --name " + binding.BindingRef + " --dry-run"
	}
	return "bootwright destroy --context " + c.context + " --kind AddonBinding --name " + binding.BindingRef + " --target " + binding.TargetName + " --disposition remove --dry-run"
}

// The target's verified absence retires a folded run step, which has no
// driver of its own.
func ownParts(s plan.Step, state *engine.State) plan.Step {
	s.RetireWith = slices.DeleteFunc(slices.Clone(s.RetireWith), func(id string) bool { return state.Records[id].Recipe != nil })
	return s
}
