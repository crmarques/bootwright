package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

type teardownFixture struct {
	b     *blueprint.Admission
	state *engine.State
}

func newTeardown() *teardownFixture {
	f := &teardownFixture{
		b:     &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}, Packages: map[api.AddonRef]addons.Package{}},
		state: &engine.State{Records: map[string]engine.Record{}},
	}
	owned := func(id, action string, needs ...string) {
		f.state.Records[id] = engine.Record{Object: id, Action: action, Request: action, Creator: "apply", Identity: id, Outcome: "done", Needs: needs}
	}
	owned("Machine/node-1", "provision")
	owned("OpenShiftCluster/ocp-a", "install", "Machine/node-1")
	f.state.Records["Machine/bastion"] = engine.Record{Object: "Machine/bastion", Action: "verify", Request: "verify", Identity: "bastion", Outcome: "done"}
	return f
}

// run records the steps of a binding on one target. A step whose action is
// ansible declares an undo when undo is set.
func (f *teardownFixture) run(name, addon string, kind api.Kind, target string, steps [][3]string) *api.BindingPlan {
	binding := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: name, TargetKind: kind, TargetName: target}, Delivery: "direct"}
	ref := api.AddonRef{Name: addon, Version: "1.0.0"}
	pkg := &api.AddonSpec{}
	for _, s := range steps {
		step := plan.Step{ID: binding.ID() + "/" + s[0], Object: "AddonBinding/" + name, Binding: binding, Target: string(kind) + "/" + target, PackageDigest: addon + "-digest", Request: s[0], Action: s[1], FlowStep: s[0], Timeout: "1h"}
		needs := []string{step.Target}
		if s[2] != "" && s[2] != "undo" {
			needs = append(needs, s[2])
		}
		f.state.Records[step.ID] = engine.Record{Object: step.Object, Action: step.Action, Request: step.Request, Creator: "apply", Identity: step.ID, Outcome: "done", Needs: needs, Recipe: &step, Commit: "base", Sources: map[string]string{"blueprint": "base"}}
		flow := api.Step{Name: s[0]}
		if s[1] == "ansible" {
			flow.Ansible = &api.AnsibleStep{Playbook: "ansible/apply.yaml"}
			if s[2] != "" {
				flow.Ansible.Undo = "ansible/undo.yaml"
			}
		}
		pkg.Flow = append(pkg.Flow, flow)
	}
	f.b.Runs[binding.ID()] = api.Run{Binding: api.AddonBindingSpec{Addon: ref}, Package: pkg}
	f.b.Packages[ref] = addons.Package{Ref: ref, Digest: addon + "-digest"}
	return binding
}

func (f *teardownFixture) all(t *testing.T) (*plan.Plan, error) {
	t.Helper()
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, path: "destroy", options: options{all: true}}
	c.context = "lab"
	if err := errors.Join(c.checkRetirement(), c.checkDisposition()); err != nil {
		t.Fatal(err)
	}
	return c.retirementSelection(f.b, f.state)
}

// Proves: DESTROY-60, DESTROY-19, DESTROY-15, DESTROY-33, DESTROY-S16
func TestAllRetiresRunsWithTheirTargets(t *testing.T) {
	f := newTeardown()
	lb := f.run("load-balancer", "metallb", api.OpenShiftCluster, "ocp-a", [][3]string{{"operator", "reconcile", ""}, {"pool", "k8s", ""}})
	update := f.run("host-update", "rhel-update", api.Machine, "bastion", [][3]string{{"update", "ansible", ""}})
	p, err := f.all(t)
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]plan.Step{}
	var order []string
	for _, s := range p.Steps {
		steps[s.ID] = s
		order = append(order, s.ID)
	}
	cluster := steps["OpenShiftCluster/ocp-a"]
	if cluster.Action != "destroy" || !slices.Equal(cluster.RetireWith, []string{lb.ID() + "/operator", lb.ID() + "/pool"}) {
		t.Fatal("the run did not retire with its cluster", cluster)
	}
	for id, s := range steps {
		if s.Binding != nil && s.Action != "release" || s.Action == "remove" || s.Action == "detach" || s.Action == "retain" {
			t.Fatal("--all chose a disposition or planned a withdrawal", id, s.Action)
		}
	}
	released := steps[update.ID()+"/update"]
	if released.Action != "release" || released.Binding == nil || released.Target != "Machine/bastion" || steps["Machine/bastion"].Action != "release" {
		t.Fatal("the step without undo on a kept host was not released", released, steps["Machine/bastion"])
	}
	if slices.Index(order, update.ID()+"/update") > slices.Index(order, "Machine/bastion") || slices.Index(order, "OpenShiftCluster/ocp-a") > slices.Index(order, "Machine/node-1") {
		t.Fatal("a run or a cluster retires after what it needs", order)
	}
}

// Proves: DESTROY-60, DESTROY-S16
func TestAllRefusesRunsItCannotRetire(t *testing.T) {
	var remedy engine.Remedy
	f := newTeardown()
	data := f.run("data", "fdf-external-ceph", api.OpenShiftCluster, "ocp-a", [][3]string{{"ceph-details", "ansible", "CephCluster/shared"}, {"ceph-connection", "k8s", ""}})
	_, err := f.all(t)
	if !errors.As(err, &remedy) || !strings.HasPrefix(err.Error(), "destroy.disposition-required: ") || !strings.Contains(err.Error(), data.ID()+"/ceph-details needs CephCluster/shared") ||
		remedy.Next != "bootwright destroy --context lab --kind AddonBinding --name data --target ocp-a --disposition remove --dry-run" {
		t.Fatal("an undo for a kept Ceph cluster was skipped", err, remedy.Next)
	}
	f.state.Records["CephCluster/shared"] = engine.Record{Object: "CephCluster/shared", Action: "install", Request: "install", Creator: "apply", Identity: "fsid", Outcome: "done"}
	p, err := f.all(t)
	if err != nil {
		t.Fatal("the Ceph users go with the cluster this plan removes", err)
	}
	for _, s := range p.Steps {
		if s.ID == "OpenShiftCluster/ocp-a" && len(s.RetireWith) != 2 {
			t.Fatal("the export did not retire with its cluster", s.RetireWith)
		}
	}

	f = newTeardown()
	f.state.Records["OpenShiftCluster/provided"] = engine.Record{Object: "OpenShiftCluster/provided", Action: "verify", Request: "verify", Identity: "provided", Outcome: "done"}
	f.run("tools", "cert-manager", api.OpenShiftCluster, "provided", [][3]string{{"operator", "reconcile", ""}})
	if _, err = f.all(t); !errors.As(err, &remedy) || !strings.Contains(err.Error(), "needs OpenShiftCluster/provided") || remedy.Next != "bootwright destroy --context lab --kind AddonBinding --name tools --target provided --disposition remove --dry-run" {
		t.Fatal("--all chose a disposition for a kept cluster", err, remedy.Next)
	}

	f = newTeardown()
	update := f.run("host-update", "rhel-update", api.Machine, "bastion", [][3]string{{"update", "ansible", ""}})
	delete(f.b.Runs, update.ID())
	if _, err = f.all(t); !errors.As(err, &remedy) || remedy.Next != "bootwright forget --context lab --kind AddonBinding --name host-update --dry-run" {
		t.Fatal("a step whose undo is unknown was released, or the refusal names an unreachable disposition", err, remedy.Next)
	}
}
