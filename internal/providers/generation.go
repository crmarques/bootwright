package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Always re-admit retained inputs. A retired or unavailable package must
// never cause the proposed observer to stand in for the installed one.
func (p *runtime) historical(ctx context.Context, commit string, pins map[string]string) (*runtime, error) {
	if commit == "" {
		return nil, errors.New("missing recorded blueprint revision")
	}
	files, err := p.active.Files(ctx, commit)
	if err != nil {
		return nil, err
	}
	packages, err := p.store.Packages()
	if err != nil {
		return nil, err
	}
	b, err := blueprint.Resolve(ctx, files, packages)
	if err != nil {
		return nil, err
	}
	graph, err := plan.Build(b, nil, false)
	if err != nil {
		return nil, err
	}
	rt := newRuntime(p.active, b, &engine.Operation{Plan: graph, Commit: commit, SecretVersions: pins})
	rt.store = p.store
	return rt, nil
}

func (d *osInstall) installed(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Outcome != "done" || r.Initial == s.Initial {
		return nil
	}
	old, err := d.historical(ctx, r.CreationCommit, d.op.SecretVersions)
	if err != nil {
		return err
	}
	m, ok := old.index[s.Object].Spec.(*api.MachineSpec)
	if !ok || m.OS.Install == nil || old.steps[s.ID].Initial != r.Initial || s.Immutable != r.Immutable {
		return installUnverified
	}
	profile, ok := old.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	if !ok {
		return installUnverified
	}
	current := *d.m
	current.OS.Install = m.OS.Install
	d.m, d.profile = &current, profile
	d.runtime = old
	return nil
}

func (d *playStep) changed(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	if r.Outcome != "done" || r.Recipe == nil || r.Recipe.ID != s.ID || r.Recipe.Request != r.Request || r.Recipe.Target != s.Target || api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition || d.step.Ansible.Retry != "safe" {
		return none, errors.New("unsupported playbook transition")
	}
	old, err := d.historical(ctx, r.Commit, r.Pins)
	if err != nil {
		return none, err
	}
	old.op.Commits = r.Sources
	prior, err := old.packageStep(*r.Recipe)
	if err != nil || prior.step.Ansible == nil || prior.run.Binding.Addon.Name != d.run.Binding.Addon.Name || old.steps[s.ID].PackageDigest != r.Recipe.PackageDigest || !slices.EqualFunc(prior.step.Ansible.Outputs, d.step.Ansible.Outputs, sameOutput) {
		return none, errors.New("recorded playbook unavailable")
	}
	observer := playStep{packageStep: prior, runner: d.runner, jobs: d.jobs}
	before, err := observer.Observe(ctx, *r.Recipe, r)
	if err != nil || !before.Verified || before.State != "present" || before.Identity != r.Identity {
		return none, errors.New("previous playbook state unverified")
	}
	if len(d.step.Ansible.Outputs) > 0 {
		recorded, err := d.active.Outputs(s.ID, attempt(r))
		if err != nil {
			return none, err
		}
		next, err := d.look(ctx, s, engine.Record{}, recorded, false)
		if err != nil || !next.Verified || next.State != "present" || next.Identity != before.Identity {
			return none, errors.New("proposed playbook state unverified")
		}
		next.LiveDrift, next.Note = true, refreshNote(s, d.binding.BindingRef)
		return next, nil
	}
	next, err := d.Observe(ctx, s, engine.Record{})
	if err != nil {
		return next, err
	}
	if next.State == "present" && next.Identity == before.Identity {
		next.Refresh = true
	}
	if next.State == "absent" && next.Stopped && next.RetrySafe {
		next.State, next.LiveDrift, next.Identity = "present", true, before.Identity
	}
	if next.State != "present" {
		return none, errors.New("proposed playbook state unverified")
	}
	return next, nil
}

func sameOutput(a, b api.StepOutput) bool {
	return a.Name == b.Name && a.Type == b.Type && a.ExpiryOf == b.ExpiryOf && slices.Equal(a.Parts, b.Parts)
}

func refreshNote(s plan.Step, binding string) string {
	return "The step " + s.FlowStep + " of " + binding + " runs again with the changed request to refresh its outputs. The outputs of its last run stay recorded until the new ones are verified."
}

// The terminal receipt must belong to a contiguous prefix of the admitted
// chain. A missing, reordered or edited completed hop is never an upgrade.
type completedHop struct {
	step    plan.Step
	release api.CephRelease
	receipt engine.Receipt
}

func (p *runtime) completed(ctx context.Context, id string, state *engine.State) ([]completedHop, error) {
	recorded := map[string]engine.Receipt{}
	for key, r := range state.Records {
		if r.Recipe == nil || r.Recipe.Target != id {
			continue
		}
		for _, proof := range r.Receipts {
			if proof.Kind != "CephUpgrade" {
				continue
			}
			if r.Outcome != "done" || proof.Basis == "" || proof.Basis != state.Records[id].Identity || recorded[key].Kind != "" {
				return nil, unverifiedCeph
			}
			recorded[key] = proof
		}
	}
	if len(recorded) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	graph, err := plan.Build(p.b, nil, false)
	if err != nil {
		return nil, err
	}
	var done []completedHop
	gap := false
	for _, s := range graph.Steps {
		if s.Target != id || s.Binding == nil || s.Action != "ansible" {
			continue
		}
		run := p.b.Runs[s.Binding.ID()]
		if api.RoleOf(run.Binding.Addon.Name) != api.RoleCephReleaseTransition {
			continue
		}
		proof, ok := recorded[s.ID]
		if !ok {
			gap = true
			continue
		}
		r := state.Records[s.ID]
		if gap || r.Request != s.Request || r.Recipe.PackageDigest != s.PackageDigest || run.Binding.Inputs == nil {
			return nil, unverifiedCeph
		}
		var pair struct{ From, To api.CephRelease }
		data, err := json.Marshal(run.Binding.Inputs.Values)
		if err != nil || json.Unmarshal(data, &pair) != nil || pair.To.HostPackageVersion != proof.Name || pair.To.DaemonImage == "" || !strings.Contains(proof.UID, "@sha256:") || len(done) > 0 && done[len(done)-1].release != pair.From {
			return nil, unverifiedCeph
		}
		done = append(done, completedHop{s, pair.To, proof})
	}
	if len(done) != len(recorded) {
		return nil, unverifiedCeph
	}
	return done, nil
}

func (d *playStep) superseded(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, bool, error) {
	var none engine.Observation
	state, err := d.active.Records()
	if err != nil {
		return none, false, err
	}
	chain, err := d.completed(ctx, s.Target, state)
	if err != nil {
		return none, false, err
	}
	for i, h := range chain {
		if h.step.ID != s.ID || i == len(chain)-1 {
			continue
		}
		last := chain[len(chain)-1]
		terminal, err := d.runtime.packageStep(last.step)
		if err != nil {
			return none, false, err
		}
		verify := playStep{packageStep: terminal, runner: d.runner}
		live, err := verify.Observe(ctx, last.step, state.Records[last.step.ID])
		if err != nil || !live.Verified || live.State != "present" || len(live.Receipts) != 1 || live.Receipts[0] != last.receipt {
			return none, false, unverifiedCeph
		}
		return engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: r.ApprovedPin, Receipts: r.Receipts}, true, nil
	}
	if len(chain) == 0 || chain[len(chain)-1].step.ID != s.ID {
		return none, false, unverifiedCeph
	}
	return none, false, nil
}

// A verified terminal pair survives retirement of the completed bindings.
// The mutable installation baseline is never evidence of a running version.
func observedCephRelease(initial api.CephRelease, r engine.Record, chain []completedHop) (api.CephRelease, string) {
	if len(chain) > 0 {
		last := chain[len(chain)-1]
		return last.release, last.receipt.UID
	}
	var image string
	for _, proof := range r.Receipts {
		if proof.Basis == "" || proof.Basis != r.Identity {
			continue
		}
		switch proof.Kind {
		case "CephRelease":
			initial = api.CephRelease{DaemonImage: proof.Name, HostPackageVersion: proof.UID}
		case "CephImage":
			image = proof.UID
		}
	}
	return initial, image
}
