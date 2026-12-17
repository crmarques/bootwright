package providers

import (
	"maps"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// AccessLogin reports whether every step of p that needs the Secret
// presents it only to authenticate (SECRETS-71). A step reads the Secret
// through its own object or a declaration it folds in, so each object on
// that path that names the Secret must name it as an endpoint login.
func AccessLogin(objects []api.Object, needs map[string][]string, p *plan.Plan, name string) bool {
	index := map[string]api.Object{}
	for _, o := range objects {
		index[o.Identity()] = o
	}
	secret, ok := index["Secret/"+name].Spec.(*api.SecretSpec)
	if !ok || secret.Type != "usernamePassword" || secret.Generate != nil {
		return false
	}
	steps := map[string]bool{}
	for _, s := range p.Steps {
		steps[s.Object] = true
	}
	ref := "Secret/" + name
	consumers := 0
	for _, s := range p.Steps {
		if !slices.Contains(s.Needs, ref) {
			continue
		}
		if s.Binding != nil {
			return false
		}
		namers, seen := 0, map[string]bool{}
		pending := []string{s.Object}
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if seen[id] {
				continue
			}
			seen[id] = true
			if slices.Contains(needs[id], ref) {
				o, found := index[id]
				if !found || !api.AccessLogin(o, name) {
					return false
				}
				namers++
			}
			for _, dep := range needs[id] {
				if !steps[dep] {
					pending = append(pending, dep)
				}
			}
		}
		if namers == 0 {
			return false
		}
		consumers++
	}
	return consumers > 0
}

// PlanRebind moves the pin of each access login of a continuation whose
// keyring holds a newer version (APPLY-26). It returns only the rebinds of
// this invocation, which still need review and acceptance.
func PlanRebind(ring workspace.Keyring, objects []api.Object, needs map[string][]string, op *engine.Operation) []engine.Rebind {
	var moved []engine.Rebind
	for _, name := range slices.Sorted(maps.Keys(op.SecretVersions)) {
		pin, current := op.SecretVersions[name], ring.Current(name).ID
		if pin == "" || current == "" || current == pin || !AccessLogin(objects, needs, op.Plan, name) {
			continue
		}
		moved = append(moved, engine.Rebind{Secret: name, Previous: pin, Next: current})
	}
	if len(moved) == 0 {
		return nil
	}
	op.SecretVersions = maps.Clone(op.SecretVersions)
	op.Rebound = slices.Clone(op.Rebound)
	for _, r := range moved {
		op.SecretVersions[r.Secret] = r.Next
		op.Rebound = append(op.Rebound, r)
	}
	return moved
}

// RebindEffects shows each rebind as a trust effect with the steps that
// present the login.
func RebindEffects(p *plan.Plan, rebinds []engine.Rebind, continues string) []map[string]any {
	effects := make([]map[string]any, 0, len(rebinds))
	for _, r := range rebinds {
		effect := map[string]any{"class": "trust", "action": "rebind", "object": "Secret/" + r.Secret, "previous": r.Previous, "next": r.Next}
		if r.Step != "" {
			effect["step"] = r.Step
		} else {
			var steps []string
			for _, s := range p.Steps {
				if slices.Contains(s.Needs, "Secret/"+r.Secret) {
					steps = append(steps, s.ID)
				}
			}
			effect["steps"], effect["continues"] = steps, continues
		}
		effects = append(effects, effect)
	}
	return effects
}

// RemovalRebinds lets a removal present the current version of an access
// login that its step recorded at another version (SECRETS-71). Any other
// changed or missing pin refuses before an effect.
func RemovalRebinds(objects []api.Object, needs map[string][]string, p *plan.Plan, step string, recorded, current map[string]string) ([]engine.Rebind, error) {
	var moved []engine.Rebind
	for _, name := range slices.Sorted(maps.Keys(current)) {
		version, pin := current[name], recorded[name]
		if version != "" && version == pin {
			continue
		}
		if version == "" || pin == "" || !AccessLogin(objects, needs, p, name) {
			return nil, diagnostics.ErrRebindRefused.Detailf("%s recorded another version of %s", step, name)
		}
		moved = append(moved, engine.Rebind{Secret: name, Step: step, Previous: pin, Next: version})
	}
	return moved, nil
}

// CheckRebind refuses a continuation whose keyring moved after review.
func CheckRebind(ring workspace.Keyring, rebinds []engine.Rebind) bool {
	for _, r := range rebinds {
		if ring.Current(r.Secret).ID != r.Next {
			return false
		}
	}
	return true
}
