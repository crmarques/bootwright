package plan

import (
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate"
)

// PLAN-S10. Failure after one valid pin cannot change a later retry.
func TestRoutePinAtomic(t *testing.T) {
	b := example(t, "cloud-platform")
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var steps []Step
	for _, s := range p.Steps {
		if s.Action == "authorize" {
			steps = append(steps, s)
		}
	}
	if len(steps) == 0 {
		t.Fatal("need an authorization step")
	}
	p.Steps = []Step{{ID: "GitRepository/example", Object: "GitRepository/example", Request: "seed", Action: "publish"}, steps[0]}
	before := slices.Clone(p.Steps)
	read := func(string, string) ([]desiredstate.SourceFile, error) { return nil, errors.New("unexpected read") }
	if err = p.PinContent(b, map[string]string{"example": ""}, read, nil); err == nil {
		t.Error("missing route pin accepted")
	}
	if p.Steps[0].Request != before[0].Request {
		t.Error("failed pinning changed the plan")
	}
	fresh := &Plan{Steps: before}
	pins := map[string]string{"example": ""}
	for _, o := range b.Objects {
		if o.Identity() == steps[0].Object {
			pins[o.Spec.(*api.GitOpsBindingSpec).RepositoryRef] = ""
		}
	}
	for _, plan := range []*Plan{p, fresh} {
		if err = plan.PinContent(b, pins, read, nil); err != nil {
			t.Fatal(err)
		}
	}
	for i, s := range fresh.Steps {
		if s.Request != p.Steps[i].Request {
			t.Error("retry differs from fresh plan")
		}
	}
	p.Steps[1].Target = "unadmitted"
	if err = p.PinContent(b, pins, read, nil); err == nil {
		t.Error("accepted route to unknown cluster")
	}
}

// ENGINE-S10. A Fleet route covers its active hub, including a package
// targeted directly at that hub.
func TestFleetRoute(t *testing.T) {
	b := example(t, "cloud-platform")
	var packages []api.Object
	var direct api.Object
	for _, p := range b.Packages {
		packages = append(packages, p.Descriptor)
	}
	for _, o := range b.Objects {
		if o.Identity() == "GitOpsBinding/governance" {
			spec := o.Spec.(*api.GitOpsBindingSpec)
			workloads := *spec
			workloads.Destination = api.TargetSet{Kind: api.OpenShiftCluster, Names: []string{"ocp-east", "ocp-west"}}
			direct = o
			direct.Metadata.Name = "direct-hub"
			conflict := *spec
			conflict.Destination = api.TargetSet{Kind: api.OpenShiftCluster, Names: []string{"hub-east"}}
			direct.Spec = &conflict
			extra := o
			extra.Metadata.Name = "workload-governance"
			extra.Spec = &workloads
			b.Objects = append(b.Objects, extra)
			spec.Destination = api.TargetSet{Kind: api.Fleet, Names: []string{"cloud-platform"}}
			break
		}
	}
	var err error
	b.Dependencies, err = api.ResolveDependencies(b.Objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = delivery.Applications(b); err != nil {
		t.Fatal(err)
	}
	id := "GitOpsBinding/governance on OpenShiftCluster/hub-east"
	if !slices.ContainsFunc(p.Steps, func(s Step) bool { return s.ID == id && slices.Contains(s.Needs, "Fleet/cloud-platform") }) {
		t.Fatal("lost Fleet prerequisite")
	}
	if b.GitOpsBindingID("hub-east", "governance") != "GitOpsBinding/governance" || b.GitOpsBindingID("hub-west", "governance") != "" {
		t.Fatal("Fleet grant did not select only its active hub")
	}
	if _, err = api.ResolveDependencies(append(b.Objects, direct), packages); err == nil || !strings.Contains(err.Error(), "duplicate repository route") {
		t.Fatalf("expected duplicate route rejection: %v", err)
	}
}
