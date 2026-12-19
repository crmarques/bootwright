package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

type teardownFixture struct {
	b     *blueprint.Admission
	state *engine.State
}

type flowStep struct {
	name, action string
	undo         bool
}

func newTeardown() *teardownFixture {
	f := &teardownFixture{
		b:     &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}, Packages: map[api.AddonRef]addons.Package{}},
		state: &engine.State{Records: map[string]engine.Record{}},
	}
	f.owned("Machine/node-1", "provision")
	f.owned("OpenShiftCluster/ocp-a", "install", "Machine/node-1")
	f.state.Records["Machine/bastion"] = engine.Record{Object: "Machine/bastion", Action: "verify", Request: "verify", Identity: "bastion", Outcome: "done"}
	return f
}

func (f *teardownFixture) owned(id, action string, needs ...string) {
	f.state.Records[id] = engine.Record{Object: id, Action: action, Request: action, Creator: "apply", Identity: id, Outcome: "done", Needs: needs}
}

// run records a binding's steps as the planner chains them: only the first
// step needs the run's dependencies, every later one the step before it.
func (f *teardownFixture) run(name, addon string, kind api.Kind, target string, deps []string, steps ...flowStep) *api.BindingPlan {
	binding := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: name, TargetKind: kind, TargetName: target}, Delivery: "direct"}
	ref := api.AddonRef{Name: addon, Version: "1.0.0"}
	pkg := &api.AddonSpec{}
	needs := append([]string{string(kind) + "/" + target}, deps...)
	for _, s := range steps {
		step := plan.Step{ID: binding.ID() + "/" + s.name, Object: "AddonBinding/" + name, Binding: binding, Target: string(kind) + "/" + target, PackageDigest: addon + "-digest", Request: s.name, Action: s.action, FlowStep: s.name, Timeout: "1h", Needs: needs}
		if s.action == "reconcile" {
			step.Needs = append(slices.Clone(needs), "GitOpsBinding/infra on "+step.Target)
		}
		f.state.Records[step.ID] = engine.Record{Object: step.Object, Action: step.Action, Request: step.Request, Creator: "apply", Identity: step.ID, Outcome: "done", Needs: step.Needs, Recipe: &step, Commit: "base", Sources: map[string]string{"blueprint": "base"}}
		flow := api.Step{Name: s.name}
		if s.action == "ansible" {
			flow.Ansible = &api.AnsibleStep{Playbook: "ansible/apply.yaml"}
			if s.undo {
				flow.Ansible.Undo = "ansible/undo.yaml"
			}
		}
		pkg.Flow = append(pkg.Flow, flow)
		needs = []string{step.ID}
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

func (f *teardownFixture) left(p *plan.Plan) []string {
	goals := map[string]bool{}
	for _, id := range p.Goals {
		goals[id] = true
	}
	return teardown{f.b, f.state, goals}.leftInPlace(p)
}

// Proves: DESTROY-60, DESTROY-19, DESTROY-15, DESTROY-33, DESTROY-38, DESTROY-S16
func TestAllRetiresRunsWithTheirTargets(t *testing.T) {
	f := newTeardown()
	f.state.Records["GitOpsBinding/infra on OpenShiftCluster/ocp-a"] = engine.Record{Object: "GitOpsBinding/infra", Action: "activate", Request: "activate", Identity: "root", Outcome: "done"}
	lb := f.run("load-balancer", "metallb", api.OpenShiftCluster, "ocp-a", nil, flowStep{"operator", "reconcile", false}, flowStep{"pool", "k8s", false})
	update := f.run("host-update", "rhel-update", api.Machine, "bastion", nil, flowStep{"update", "ansible", false})
	tuning := f.run("tuning", "tuned-profile", api.Machine, "node-1", []string{"Machine/bastion"}, flowStep{"prepare", "ansible", false}, flowStep{"apply", "ansible", false})
	for _, id := range []string{lb.ID() + "/pool", update.ID() + "/update"} {
		r := f.state.Records[id]
		r.Disposition = "retain"
		f.state.Records[id] = r
	}
	p, err := f.all(t)
	if err != nil {
		t.Fatal(err)
	}
	if lines := (teardown{f.b, f.state, nil}).overridden(p); !slices.Equal(slices.Sorted(slices.Values(lines)), []string{
		update.ID() + "/update: recorded retain is released, and its effects stay on Machine/bastion",
		lb.ID() + "/pool: recorded retain is retired with OpenShiftCluster/ocp-a",
	}) {
		t.Fatal("a recorded retain that --all overrides is not shown", lines)
	}
	steps := map[string]plan.Step{}
	var order []string
	for _, s := range p.Steps {
		steps[s.ID] = s
		order = append(order, s.ID)
	}
	if cluster := steps["OpenShiftCluster/ocp-a"]; cluster.Action != "destroy" || !slices.Equal(cluster.RetireWith, []string{lb.ID() + "/operator", lb.ID() + "/pool"}) {
		t.Fatal("the run did not retire with its cluster", cluster)
	}
	if node := steps["Machine/node-1"]; node.Action != "destroy" || !slices.Equal(node.RetireWith, []string{tuning.ID() + "/apply", tuning.ID() + "/prepare"}) {
		t.Fatal("the run did not retire with its Machine", node)
	}
	for id, s := range steps {
		if s.Binding != nil && s.Action != "release" || s.Action == "remove" || s.Action == "detach" || s.Action == "retain" {
			t.Fatal("--all chose a disposition or planned a withdrawal", id, s.Action)
		}
	}
	released := steps[update.ID()+"/update"]
	if released.Action != "release" || released.Target != "Machine/bastion" || steps["Machine/bastion"].Action != "release" {
		t.Fatal("the step without undo on a kept host was not released", released, steps["Machine/bastion"])
	}
	if slices.Index(order, update.ID()+"/update") > slices.Index(order, "Machine/bastion") || slices.Index(order, "OpenShiftCluster/ocp-a") > slices.Index(order, "Machine/node-1") {
		t.Fatal("a run or a cluster retires after what it needs", order)
	}
	want := []string{
		update.ID() + "/update: the effects of a step without undo on Machine/bastion",
		tuning.ID() + "/apply: the effects of a step without undo on Machine/bastion",
		tuning.ID() + "/prepare: the effects of a step without undo on Machine/bastion",
	}
	if left := f.left(p); !slices.Equal(slices.Sorted(slices.Values(left)), slices.Sorted(slices.Values(want))) {
		t.Fatal("what stays on a kept host is not listed", left)
	}

	f = newTeardown()
	f.state.Records["Machine/claimed"] = engine.Record{Object: "Machine/claimed", Action: "claim", Request: "claim", Creator: "apply", Identity: "claimed", Outcome: "done"}
	claimed := f.run("host-update", "rhel-update", api.Machine, "claimed", nil, flowStep{"update", "ansible", false})
	if p, err = f.all(t); err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Steps {
		if s.ID == claimed.ID()+"/update" && s.Action != "release" || s.ID == "Machine/claimed" && len(s.RetireWith) != 0 {
			t.Fatal("a removal that keeps the host took the step's effects with it", s)
		}
	}
}

// Proves: DESTROY-60, DESTROY-17, DESTROY-S16
func TestAllRefusesRunsItCannotRetire(t *testing.T) {
	var remedy engine.Remedy
	f := newTeardown()
	data := f.run("data", "fdf-external-ceph", api.OpenShiftCluster, "ocp-a", []string{"CephCluster/shared", "Secret/trust"},
		flowStep{"operator", "direct", false}, flowStep{"ceph-details", "ansible", true}, flowStep{"details-secret", "placeSecrets", false}, flowStep{"ceph-connection", "k8s", false})
	if len(f.state.Records[data.ID()+"/ceph-details"].Needs) != 1 {
		t.Fatal("the fixture does not chain the flow")
	}
	_, err := f.all(t)
	if !errors.As(err, &remedy) || !strings.HasPrefix(err.Error(), "destroy.disposition-required: ") || !strings.Contains(err.Error(), data.ID()+"/ceph-details needs CephCluster/shared") ||
		remedy.Next != "bootwright destroy --context lab --kind AddonBinding --name data --target ocp-a --disposition remove --dry-run" {
		t.Fatal("an undo for a kept Ceph cluster was skipped", err, remedy.Next)
	}
	f.owned("CephCluster/shared", "install")
	p, err := f.all(t)
	if err != nil {
		t.Fatal("the Ceph users go with the cluster this plan removes", err)
	}
	for _, s := range p.Steps {
		if s.ID == "OpenShiftCluster/ocp-a" && len(s.RetireWith) != 4 {
			t.Fatal("the export did not retire with its cluster", s.RetireWith)
		}
	}
	run := f.b.Runs[data.ID()]
	run.Binding.ExternalServices = map[string]api.ExternalService{"ceph": {}}
	f.b.Runs[data.ID()] = run
	if _, err = f.all(t); !errors.As(err, &remedy) || !strings.Contains(err.Error(), "ceph-details needs external service ceph") {
		t.Fatal("an undo for an external service was skipped", err)
	}

	f = newTeardown()
	f.state.Records["GitOpsBinding/infra on OpenShiftCluster/ocp-a"] = engine.Record{Object: "GitOpsBinding/infra", Action: "activate", Request: "activate", Identity: "root", Outcome: "done"}
	f.state.Records["OIDCProvider/sso"] = engine.Record{Object: "OIDCProvider/sso", Action: "consumer", Request: "consumer", Identity: "sso", Outcome: "done"}
	f.state.Records["DNSServer/dns"] = engine.Record{Object: "DNSServer/dns", Action: "configure", Request: "configure", Identity: "dns", Outcome: "done"}
	client := f.run("sso-client", "oidc-client", api.OpenShiftCluster, "ocp-a", []string{"Secret/trust"}, flowStep{"operator", "reconcile", false}, flowStep{"register", "ansible", true})
	if p, err := f.all(t); err != nil || !slices.ContainsFunc(p.Steps, func(s plan.Step) bool {
		return s.ID == "OpenShiftCluster/ocp-a" && slices.Contains(s.RetireWith, client.ID()+"/register")
	}) {
		t.Fatal("an undo whose run needs only its cluster, a Secret and its GitOps wiring did not retire with the cluster", err)
	}
	f.run("login", "oidc-login", api.OpenShiftCluster, "ocp-a", []string{"OIDCProvider/sso"}, flowStep{"operator", "direct", false}, flowStep{"register", "ansible", true})
	if _, err = f.all(t); !errors.As(err, &remedy) || !strings.Contains(err.Error(), "AddonBinding/login on OpenShiftCluster/ocp-a/register needs OIDCProvider/sso") ||
		remedy.Next != "bootwright destroy --context lab --kind AddonBinding --name login --target ocp-a --disposition remove --dry-run" {
		t.Fatal("an undo that writes to a kept identity provider was skipped", err, remedy.Next)
	}
	delete(f.state.Records, "AddonBinding/login on OpenShiftCluster/ocp-a/operator")
	delete(f.state.Records, "AddonBinding/login on OpenShiftCluster/ocp-a/register")
	f.run("names", "dns-records", api.OpenShiftCluster, "ocp-a", []string{"DNSServer/dns"}, flowStep{"records", "k8s", false})
	f.run("ingress", "ingress-names", api.OpenShiftCluster, "ocp-a", []string{"AddonBinding/names on OpenShiftCluster/ocp-a/records"}, flowStep{"publish", "ansible", true})
	if _, err = f.all(t); !errors.As(err, &remedy) || !strings.Contains(err.Error(), "ingress on OpenShiftCluster/ocp-a/publish needs DNSServer/dns") {
		t.Fatal("an undo that reaches a kept DNS server through another run was skipped", err)
	}

	f = newTeardown()
	f.state.Records["OpenShiftCluster/provided"] = engine.Record{Object: "OpenShiftCluster/provided", Action: "verify", Request: "verify", Identity: "provided", Outcome: "done"}
	f.run("tools", "cert-manager", api.OpenShiftCluster, "provided", nil, flowStep{"operator", "direct", false})
	if _, err = f.all(t); !errors.As(err, &remedy) || !strings.Contains(err.Error(), "needs OpenShiftCluster/provided") || remedy.Next != "bootwright destroy --context lab --kind AddonBinding --name tools --target provided --disposition remove --dry-run" {
		t.Fatal("--all chose a disposition for a kept cluster", err, remedy.Next)
	}

	f = newTeardown()
	update := f.run("host-update", "rhel-update", api.Machine, "bastion", nil, flowStep{"update", "ansible", false})
	delete(f.b.Runs, update.ID())
	if _, err = f.all(t); !errors.As(err, &remedy) || remedy.Next != "bootwright forget --context lab --kind AddonBinding --name host-update --dry-run" {
		t.Fatal("a step whose undo is unknown was released, or the refusal names an unreachable disposition", err, remedy.Next)
	}
}

type removedCluster struct{ gone bool }

func (d *removedCluster) Observe(_ context.Context, s plan.Step, _ engine.Record) (engine.Observation, error) {
	if d.gone {
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	return engine.Observation{State: "present", Identity: s.ID, Verified: true, Stopped: true}, nil
}
func (d *removedCluster) Act(context.Context, plan.Step, engine.Record) error { return nil }
func (d *removedCluster) Remove(context.Context, plan.Step, engine.Record) error {
	d.gone = true
	return nil
}

func writeWorkerStop(t *testing.T, owner, step string, r engine.Record) {
	t.Helper()
	id, _ := json.Marshal(step)
	now := time.Now().UTC()
	data, err := json.Marshal(map[string]any{"context": owner, "step": step, "operation": r.Operation, "attempt": r.Attempt, "request": r.Request, "pin": r.ApprovedPin, "stopped": true, "checked": now.Add(-time.Minute), "expires": now.Add(10 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	path := protected.Stopped.Path(owner, fmt.Sprintf("%x", sha256.Sum256(id)))
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Proves: DESTROY-60, SAFETY-56
func TestAllRunStepsNeedTheStopOfTheirWorker(t *testing.T) {
	protected.Sandbox(t)
	f := newTeardown()
	lb := f.run("load-balancer", "metallb", api.OpenShiftCluster, "ocp-a", nil, flowStep{"operator", "direct", false})
	update := f.run("host-update", "rhel-update", api.Machine, "bastion", nil, flowStep{"update", "ansible", false})
	interrupted := func(id string) engine.Record {
		r := f.state.Records[id]
		r.Outcome, r.StopRequired, r.Operation, r.Attempt, r.ApprovedPin = "unknown", true, "op-1", 1, "pin"
		if id == update.ID()+"/update" {
			r.Identity = ""
		}
		f.state.Records[id] = r
		return r
	}
	member, released := interrupted(lb.ID()+"/operator"), interrupted(update.ID()+"/update")
	p, err := f.all(t)
	if err != nil {
		t.Fatal(err)
	}
	cluster := &removedCluster{}
	drivers := map[string]engine.Driver{"OpenShiftCluster/ocp-a": cluster, "Machine/node-1": &removedCluster{}}
	r := engine.Retirement{Operation: &engine.Operation{ID: "all", Command: "destroy", Plan: p}, State: f.state, Drivers: drivers, Save: func(*engine.State) error { return nil },
		CheckStopped: providers.CheckStopped("ctx-1", drivers, nativeexec.Processes{Root: t.TempDir()})}
	if _, err = r.Preview(t.Context()); err == nil || !strings.Contains(err.Error(), "recorded no worker identity") {
		t.Fatal("a run step's worker was not checked before its target or its release", err)
	}
	writeWorkerStop(t, "ctx-1", member.Recipe.ID, member)
	if _, err = r.Preview(t.Context()); err == nil || !strings.Contains(err.Error(), update.ID()+"/update") {
		t.Fatal("the released step was not checked", err)
	}
	writeWorkerStop(t, "ctx-1", released.Recipe.ID, released)
	approved, err := r.Preview(t.Context())
	if err != nil {
		t.Fatal("a stop proof did not admit the run steps", err)
	}
	if err = r.Execute(t.Context(), approved); err != nil || !cluster.gone {
		t.Fatal(err)
	}
	if rec := f.state.Retired[member.Recipe.ID][0]; rec.Outcome != "removed" || rec.Disposition != "" {
		t.Fatal("the run step did not retire with its cluster", rec)
	}
	if rec := f.state.Retired[released.Recipe.ID][0]; rec.Outcome != "released" {
		t.Fatal("the unfinished step without undo was not released", rec)
	}
}
