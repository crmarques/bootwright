package providers

import (
	"errors"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func rebindObjects() []api.Object {
	object := func(kind api.Kind, name string, spec any) api.Object {
		o := api.Object{Kind: kind, Spec: spec}
		o.Metadata.Name = name
		return o
	}
	return []api.Object{
		object(api.Secret, "bmc", &api.SecretSpec{Type: "usernamePassword"}),
		object(api.Secret, "org", &api.SecretSpec{Type: "token"}),
		object(api.BareMetalHost, "r1", &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc.example.test/redfish/v1/Systems/1", CredentialsRef: "bmc"}}),
		object(api.Machine, "r1-01", &api.MachineSpec{}),
		object(api.Entitlement, "rhel", &api.EntitlementSpec{RHSM: api.RHSMRegistration{OrganizationRef: "org"}}),
		object(api.Proxy, "egress", &api.ProxySpec{External: &api.ExternalProxy{HTTPProxy: "http://192.0.2.10:3128", CredentialsRef: "bmc"}}),
	}
}

// A declaration has no step: the Machine step that folds in the host or the
// entitlement needs the Secret itself, as plan.Build resolves it.
func rebindNeeds(declarations ...string) map[string][]string {
	needs := map[string][]string{
		"BareMetalHost/r1": {"Secret/bmc"},
		"Entitlement/rhel": {"Secret/org"},
		"Proxy/egress":     {"Secret/bmc"},
	}
	needs["Machine/r1-01"] = declarations
	return needs
}

func rebindPlan(machineNeeds ...string) *plan.Plan {
	return &plan.Plan{Steps: []plan.Step{
		{ID: "Secret/bmc", Object: "Secret/bmc"},
		{ID: "Secret/org", Object: "Secret/org"},
		{ID: "Machine/r1-01", Object: "Machine/r1-01", Action: "claim", Needs: machineNeeds},
	}}
}

// Proves: SECRETS-71
func TestOnlyAnAccessLoginOfEveryConsumerIsRebindable(t *testing.T) {
	objects := rebindObjects()
	host := rebindNeeds("BareMetalHost/r1", "Entitlement/rhel")
	steps := rebindPlan("Secret/bmc", "Secret/org")
	if !AccessLogin(objects, host, steps, "bmc") {
		t.Fatal("a BMC login that the Machine reads through its host is an access login")
	}
	if AccessLogin(objects, host, steps, "org") {
		t.Fatal("an entitlement token is effect material")
	}
	if AccessLogin(objects, rebindNeeds("BareMetalHost/r1", "Proxy/egress"), steps, "bmc") {
		t.Fatal("a login that a proxy route also carries is not access only")
	}
	if AccessLogin(objects, rebindNeeds(), steps, "bmc") {
		t.Fatal("a step that names no declaration of the Secret has no access use")
	}
	if AccessLogin(objects, host, rebindPlan(), "bmc") {
		t.Fatal("a Secret without a consumer has no access use")
	}
	bound := rebindPlan("Secret/bmc")
	bound.Steps[2].Binding = &api.BindingPlan{}
	if AccessLogin(objects, host, bound, "bmc") {
		t.Fatal("an add-on step is never an access consumer")
	}
	generated := rebindObjects()
	generated[0].Spec = &api.SecretSpec{Type: "usernamePassword", Generate: &api.SecretGeneration{}}
	if AccessLogin(generated, host, steps, "bmc") {
		t.Fatal("a generated value is not an endpoint login")
	}
}

// Proves: APPLY-26, SECRETS-71
func TestAContinuationRebindsOnlyARotatedAccessLogin(t *testing.T) {
	ring := workspace.Keyring{"bmc": {{ID: "v1"}, {ID: "v2"}}, "org": {{ID: "o1"}, {ID: "o2"}}}
	pins := map[string]string{"bmc": "v1", "org": "o1"}
	needs := rebindNeeds("BareMetalHost/r1", "Entitlement/rhel")
	old := &engine.Operation{ID: "op-1", Plan: rebindPlan("Secret/bmc", "Secret/org"), SecretVersions: pins}
	next := *old
	moved := PlanRebind(ring, rebindObjects(), needs, &next)
	if len(moved) != 1 || moved[0] != (engine.Rebind{Secret: "bmc", Previous: "v1", Next: "v2"}) {
		t.Fatal(moved)
	}
	if next.SecretVersions["bmc"] != "v2" || next.SecretVersions["org"] != "o1" || pins["bmc"] != "v1" || len(old.Rebound) != 0 || len(next.Rebound) != 1 {
		t.Fatal("rebind changed the wrong pins", next.SecretVersions, pins)
	}
	effects := RebindEffects(next.Plan, moved, "op-1")
	if len(effects) != 1 || effects[0]["class"] != "trust" || effects[0]["object"] != "Secret/bmc" || effects[0]["next"] != "v2" || effects[0]["continues"] != "op-1" {
		t.Fatal(effects)
	}
	if steps, _ := effects[0]["steps"].([]string); len(steps) != 1 || steps[0] != "Machine/r1-01" {
		t.Fatal(effects)
	}
	again := next
	if PlanRebind(ring, rebindObjects(), needs, &again) != nil {
		t.Fatal("a recorded rebind was offered again")
	}
	if !CheckRebind(ring, moved) {
		t.Fatal("unchanged keyring refused")
	}
	ring["bmc"] = append(ring["bmc"], workspace.Version{ID: "v3"})
	if CheckRebind(ring, moved) {
		t.Fatal("a version stored after review was accepted")
	}
}

// A continuation with no newer version keeps every pin.
// Proves: APPLY-26
func TestAnUnrotatedContinuationKeepsItsPins(t *testing.T) {
	ring := workspace.Keyring{"bmc": {{ID: "v1"}}, "org": {{ID: "o1"}}}
	op := &engine.Operation{Plan: rebindPlan("Secret/bmc", "Secret/org"), SecretVersions: map[string]string{"bmc": "v1", "org": "o1"}}
	before := op.SecretVersions
	if PlanRebind(ring, rebindObjects(), rebindNeeds("BareMetalHost/r1", "Entitlement/rhel"), op) != nil || op.Rebound != nil || op.SecretVersions["bmc"] != "v1" || len(before) != 2 {
		t.Fatal("rebind without a newer version")
	}
}

// The example's BMC logins reach Machine steps through their BareMetalHost
// and bare-metal MachineProvider declarations.
// Proves: SECRETS-71
func TestTheExampleBMCLoginsAreAccessLogins(t *testing.T) {
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), trackedExample(t, "cloud-platform"), packages)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"ocp-bmc-credentials": true, "ceph-bmc-credentials": true,
		"example-ocp-bmc-ca": false, "ceph-bmc-ca-bundle": false, "openshift-pull-secret": false,
	} {
		if AccessLogin(b.Objects, b.Needs, p, name) != want {
			t.Errorf("%s: access login %v", name, !want)
		}
	}
}

// Proves: SECRETS-71, SECRETS-S15
func TestARemovalRebindsOnlyARotatedAccessLogin(t *testing.T) {
	objects, needs := rebindObjects(), rebindNeeds("BareMetalHost/r1", "Entitlement/rhel")
	p := rebindPlan("Secret/bmc", "Secret/org")
	recorded := map[string]string{"bmc": "v1", "org": "o1"}
	same, err := RemovalRebinds(objects, needs, p, "Machine/r1-01", recorded, map[string]string{"bmc": "v1", "org": "o1"})
	if err != nil || same != nil {
		t.Fatal("an unchanged removal needs no rebind", err)
	}
	moved, err := RemovalRebinds(objects, needs, p, "Machine/r1-01", recorded, map[string]string{"bmc": "v2", "org": "o1"})
	if err != nil || len(moved) != 1 || moved[0] != (engine.Rebind{Secret: "bmc", Step: "Machine/r1-01", Previous: "v1", Next: "v2"}) {
		t.Fatal(moved, err)
	}
	if effects := RebindEffects(p, moved, ""); len(effects) != 1 || effects[0]["step"] != "Machine/r1-01" || effects[0]["class"] != "trust" {
		t.Fatal(effects)
	}
	for _, current := range []map[string]string{{"bmc": "v1", "org": "o2"}, {"bmc": "", "org": "o1"}, {"bmc": "v1", "org": "o1", "new": "n1"}} {
		if _, err = RemovalRebinds(objects, needs, p, "Machine/r1-01", recorded, current); !errors.Is(err, diagnostics.ErrRebindRefused) {
			t.Fatal("removal presented a changed Secret that is not an access login", current, err)
		}
	}
}

// A vSphere guest's removal retires Machine/guest/allocate with the install
// step; both recorded the vCenter login and both get the reviewed rebind.
// Proves: SECRETS-71, MACHINES-68
func TestAVSphereGuestRemovalRebindsTheRotatedVCenterLoginForItsAllocation(t *testing.T) {
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), trackedTree(t, "internal/plan/testdata/fixtures/arm-vsphere/"), packages)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, &api.TargetSet{Kind: api.Machine, Names: []string{"guest"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range p.Steps {
		ids[s.ID] = true
	}
	if !ids["Machine/guest"] || !ids["Machine/guest/allocate"] {
		t.Fatal("the guest plan lost its allocation step", ids)
	}
	if !AccessLogin(b.Objects, b.Needs, p, "vcenter-credentials") || AccessLogin(b.Objects, b.Needs, p, "machine-key") {
		t.Fatal("misclassified the vCenter login or the lifecycle key")
	}
	recorded := map[string]string{"vcenter-credentials": "v1", "machine-key": "k1"}
	current := map[string]string{"vcenter-credentials": "v2", "machine-key": "k1"}
	var moved []engine.Rebind
	for _, step := range []string{"Machine/guest", "Machine/guest/allocate"} {
		rebinds, err := RemovalRebinds(b.Objects, b.Needs, p, step, recorded, current)
		if err != nil || len(rebinds) != 1 || rebinds[0] != (engine.Rebind{Secret: "vcenter-credentials", Step: step, Previous: "v1", Next: "v2"}) {
			t.Fatal(step, rebinds, err)
		}
		moved = append(moved, rebinds...)
	}
	if effects := RebindEffects(p, moved, ""); len(effects) != 2 || effects[1]["step"] != "Machine/guest/allocate" {
		t.Fatal(effects)
	}
	current["machine-key"] = "k2"
	if _, err = RemovalRebinds(b.Objects, b.Needs, p, "Machine/guest/allocate", recorded, current); !errors.Is(err, diagnostics.ErrRebindRefused) {
		t.Fatal("a rotated lifecycle key was presented to the removal", err)
	}
}
