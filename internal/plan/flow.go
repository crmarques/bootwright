package plan

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
)

func (g *graph) flow(binding api.BindingPlan) error {
	id := binding.ID()
	run := g.b.Runs[id]
	pkg := g.b.Packages[run.Binding.Addon]
	if pkg.Digest == "" {
		return fmt.Errorf("missing package content for %s", id)
	}
	fixed, err := g.immutable(api.Object{Spec: &run.Binding})
	if err != nil {
		return err
	}
	authority := g.authority(run, binding.RepositoryRef)
	if binding.RepositoryRef != "" && authority == "" {
		return fmt.Errorf("engine.not-bound: %s", id)
	}
	needs := slices.Clone(g.b.Needs[id])
	var transfers []Step
	for _, f := range run.Package.Flow {
		s := Step{Immutable: fixed, ID: id + "/" + f.Name, Object: "AddonBinding/" + binding.BindingRef, Target: run.Target.Identity(), Needs: needs, Binding: &binding, PackageDigest: pkg.Digest, FlowStep: f.Name, Timeout: cmp.Or(f.Timeout, "30m")}
		switch {
		case f.Ansible != nil:
			s.Action = "ansible"
			if f.Ansible.Reverts != "" {
				s.Reverts = id + "/" + f.Ansible.Reverts
			}
		case f.PlaceSecrets != nil:
			s.Action = "placeSecrets"
		case f.K8s != nil:
			prepared, err := delivery.Prepare(g.b, binding, f)
			if err != nil && !errors.Is(err, delivery.PendingInput) {
				return fmt.Errorf("%s: %w", s.ID, err)
			}
			s.Candidate = &Content{Path: prepared.Path, Renderer: prepared.Renderer, Pending: err != nil}
			if err == nil {
				s.Candidate.Digest, err = prepared.Digest()
				if err != nil {
					return err
				}
			}
			switch {
			case f.K8s.ApplyBy == "bootwright":
				s.Action = "k8s"
			case binding.Delivery == "direct":
				s.Action = "direct"
			case binding.Delivery == "bootstrap":
				s.Action = "bootstrap"
				transfer := s
				transfer.ID += "/adopt"
				transfer.Action = "adopt"
				transfer.Needs = []string{authority}
				transfers = append(transfers, transfer)
			case binding.Delivery == "gitOps":
				s.Action = "reconcile"
				s.Needs = append(s.Needs, authority)
			default:
				return fmt.Errorf("missing writer for %s", s.ID)
			}
		default:
			return fmt.Errorf("missing action for %s", s.ID)
		}
		request := []any{s.Candidate, run.Binding.Addon, run.Binding.Direct, run.Binding.GitOps, g.stepInputs(f, run)}
		// The seed supplies only the first folder. Pin the effective rendering
		// in PinContent, keeping package, routing and access in the contract.
		if s.Candidate != nil && binding.RepositoryRef != "" && s.Action != "k8s" {
			request = []any{s.FlowStep, s.Candidate.Path, s.Candidate.Renderer, run.Binding.Addon, run.Binding.Direct, run.Binding.GitOps, authority}
		}
		if err := g.add(s, request); err != nil {
			return err
		}
		needs = []string{s.ID}
		g.last[id] = s.ID
	}
	g.roots[id] = []string{g.last[id]}
	for _, s := range transfers {
		s.Needs = append(s.Needs, g.last[id])
		if err := g.add(s, []any{g.steps[id+"/"+s.FlowStep].Request, authority}); err != nil {
			return err
		}
		g.roots[id] = append(g.roots[id], s.ID)
	}
	return nil
}

// Read only inputs named by this step. A private reference is an identity,
// never the value of a Secret or the contents of a producer's output.
func (g *graph) stepInputs(f api.Step, run api.Run) map[string]any {
	in := run.Binding.Inputs
	var names []string
	if a := f.Ansible; a != nil {
		names = append(names, a.Values...)
		names = append(names, a.Objects...)
		names = append(names, a.Secrets...)
		for _, group := range a.Hosts {
			names = append(names, group.InputRef)
		}
	}
	if k := f.K8s; k != nil {
		names = append(names, k.Values...)
		names = append(names, k.Secrets...)
	}
	for _, p := range f.PlaceSecrets {
		names = append(names, p.InputRef)
	}
	result := map[string]any{}
	if in == nil {
		return result
	}
	for _, name := range names {
		if v, ok := in.Values[name]; ok {
			result[name] = v
		}
		if v, ok := in.Secrets[name]; ok {
			result[name] = v
		}
		if v, ok := in.Objects[name]; ok {
			result[name] = v
			for _, input := range run.Package.Inputs.Objects {
				if input.Name == name {
					o := g.index[string(input.Kind)+"/"+v]
					if facts := delivery.IdentityFacts(o); facts != nil {
						result[name] = facts
					}
					break
				}
			}
		}
		if v, ok := in.From[name]; ok {
			result[name] = v
		}
	}
	return result
}

// A missing value is permissible only when every selected dependency edge
// to the Secret explicitly allows it. A standalone Secret check stays strict.
func (g *graph) markOptionalSecrets(p *Plan) {
	optional := map[string]bool{}
	for _, step := range p.Steps {
		for _, dep := range step.Needs {
			secret := g.index[dep]
			if secret.Kind != api.Secret {
				continue
			}
			if allowed, seen := optional[dep]; seen && !allowed {
				continue
			}
			optional[dep] = false
			if step.Binding == nil {
				continue
			}
			run := g.b.Runs[step.Binding.ID()]
			if run.Binding.Inputs == nil {
				continue
			}
			for input, ref := range run.Binding.Inputs.Secrets {
				if ref == secret.Metadata.Name {
					policy := run.Package.SecretPolicy(input)
					optional[dep] = policy == "prompt" || policy == "skip"
					if !optional[dep] {
						break
					}
				}
			}
		}
	}
	for i, step := range p.Steps {
		if step.Action == "verify" && optional[step.ID] {
			p.Steps[i].OptionalSecret = true
		}
	}
}
