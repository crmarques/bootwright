package providedupdate

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

func TestProvidedUpdatePlansTheOptedInMachineWithItsLifecyclePin(t *testing.T) {
	capability := New(nil)
	input := providedUpdateInput(PolicyWithinRelease)
	plan, err := capability.Plan(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Definitions) != 1 {
		t.Fatalf("update definitions = %d, want one", len(plan.Definitions))
	}
	definition := plan.Definitions[0]
	hardware := reconciliation.ObjectRef{Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily}
	if definition.ID != "os-update-witness" || definition.Stage != reconciliation.StageMachines ||
		definition.Family != machine.ProvidedUpdateFamily || !slices.Equal(definition.Requires, []reconciliation.ObjectRef{hardware}) {
		t.Fatalf("update definition = %+v", definition)
	}
	block := reconciliation.Block{BlockDefinition: definition}
	request, err := decodeBlock(block)
	if err != nil {
		t.Fatal(err)
	}
	wantPlacement := machine.Placement{Connection: machine.ConnectionSSH, Machine: "witness", Address: "192.0.2.234",
		Port: 2222, User: "maintenance", Privilege: "sudo", PrivateKeyRef: "update-key", KnownHostsRef: "update-pin"}
	if request.Policy != PolicyWithinRelease || request.Release != "9.8" || request.Identity.Context != input.Context.Name || request.Placement != wantPlacement {
		t.Fatalf("frozen update request = %+v", request)
	}
	if want := []string{"update-key", "update-pin"}; !slices.Equal(plan.Secrets, want) {
		t.Fatalf("update binding secrets = %v, want %v", plan.Secrets, want)
	}
	classes, err := capability.SecretClasses(block)
	if err != nil || classes.Of("update-key") != secrets.AccessCredential || classes.Of("update-pin") != secrets.TrustAnchor {
		t.Fatalf("update secret classes = %+v, %v", classes, err)
	}
	if claimed := capability.Claimed(input.State.Effective()); !slices.Equal(claimed, []string{"Machine/witness"}) {
		t.Fatalf("claimed Machines = %v", claimed)
	}
}

func TestProvidedUpdateToReleaseFreezesItsPolicyAndNamesTheMove(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), providedUpdateInput(PolicyToRelease))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v, %v, want one update", plan, err)
	}
	definition := plan.Definitions[0]
	request, err := decodeBlock(reconciliation.Block{BlockDefinition: definition})
	if err != nil || request.Policy != PolicyToRelease {
		t.Fatalf("frozen update request = %+v, %v", request, err)
	}
	if definition.Description != "update witness to RHEL 9.8" ||
		!slices.Equal(definition.Impacts, []string{"update packages to RHEL 9.8 and reboot if changed on witness"}) {
		t.Fatalf("update definition = %q %v", definition.Description, definition.Impacts)
	}
	refusals := refusals(request)
	if got := diagnostics.Of(refusals["update-release-mismatch"]); len(got) != 1 || got[0].Message != "Machine/witness: the installed system must run RHEL 9.8 or an earlier RHEL 9 minor release" {
		t.Fatalf("toRelease mismatch = %+v", got)
	}
	if _, ok := refusals["update-release-unavailable"]; !ok {
		t.Fatal("toRelease names no refusal for repositories without the release")
	}
}

func TestProvidedUpdateRefusesAFrozenRequestWithoutAPolicy(t *testing.T) {
	plan, err := New(nil).Plan(t.Context(), providedUpdateInput(PolicyWithinRelease))
	if err != nil {
		t.Fatal(err)
	}
	request, err := decodeRequest(plan.Definitions[0].Request)
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"", "anyRelease"} {
		request.Policy = policy
		data, err := reconciliation.Freeze(request, "provided OS update test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeRequest(data); err == nil {
			t.Fatalf("policy %q decoded", policy)
		}
	}
}

func TestProvidedUpdateFreezesDistinctRepositoryIDsInCanonicalOrder(t *testing.T) {
	input := providedUpdateInput(PolicyToRelease, "snapshot-baseos", "snapshot-appstream")
	plan, err := New(nil).Plan(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	request, err := decodeRequest(plan.Definitions[0].Request)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(request.Repositories, []string{"snapshot-appstream", "snapshot-baseos"}) {
		t.Fatalf("frozen repositories = %v", request.Repositories)
	}
	for _, ids := range [][]string{{"bad*"}, {"same", "same"}, {"second", "first"}} {
		request.Repositories = ids
		data, err := reconciliation.Freeze(request, "provided OS update test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeRequest(data); err == nil {
			t.Fatalf("noncanonical repository selection %q decoded", ids)
		}
	}
}

func TestProvidedUpdateFreezesAndNamesThePersistentPin(t *testing.T) {
	input := providedUpdateInput(PolicyToRelease)
	objects := input.State.Effective().Objects()
	pin := api.MapValue(api.FieldValue{Name: "subscriptionManager", Value: api.MapValue()})
	for i, object := range objects {
		if object.Name() == "witness" {
			spec := object.Spec().WithPath(pin, "os", "provided", "updates", "pin")
			objects[i] = api.NewObject(api.Machine, object.Name(), api.Value{}, spec)
		}
	}
	catalog := api.NewCatalog(objects)
	input.State = compilation.NewState(catalog, catalog, nil)
	capability := New(nil)
	plan, err := capability.Plan(t.Context(), input)
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	block := reconciliation.Block{BlockDefinition: plan.Definitions[0]}
	request, err := decodeBlock(block)
	if err != nil || request.Pin == nil || request.Pin.SubscriptionManager == nil ||
		!strings.Contains(block.Description, "pin RHEL 9.8") {
		t.Fatalf("request = %+v, %v, description = %q", request, err, block.Description)
	}
	removal, err := capability.Removal(t.Context(), block)
	if err != nil || !slices.ContainsFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool {
		return effect.Object == "the persistent RHEL release lock in /etc/dnf/vars" && effect.Disposition.Kind == reconciliation.DispositionRetained
	}) {
		t.Fatalf("removal = %+v, %v", removal, err)
	}
	request.Pin = &ReleasePin{}
	data, err := reconciliation.Freeze(request, "provided OS update test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeRequest(data); err == nil {
		t.Fatal("the frozen request admitted a pin without a mechanism")
	}
}

func TestProvidedUpdateRequiresLivePinEvidenceAtCompletion(t *testing.T) {
	request := Request{Release: "9.8", Pin: &ReleasePin{SubscriptionManager: &struct{}{}}}
	for _, tc := range []struct {
		state, release string
		want           bool
	}{
		{"complete", "", false}, {"complete", "9.9", false}, {"complete", "9.8", true},
		{"upgraded", "", false}, {"pending", "", true}, {"pending", "9.8", true},
		{"absent", "9.8", false}, {"absent", "", true},
	} {
		if got := validPinEvidence(request, Evidence{State: tc.state, PinnedRelease: tc.release}); got != tc.want {
			t.Fatalf("pin evidence for %s at %q = %t, want %t", tc.state, tc.release, got, tc.want)
		}
	}
	if validPinEvidence(Request{Release: "9.8"}, Evidence{State: "complete", PinnedRelease: "9.8"}) {
		t.Fatal("an unrequested pin was accepted as update evidence")
	}
}

func TestProvidedUpdateDoesNotPlanWithoutAnOptInOrDuringPreparation(t *testing.T) {
	preparation := providedUpdateInput(PolicyWithinRelease)
	preparation.Preparation = &reconciliation.PreparationScope{Kind: machine.EnrollmentFamily, Targets: []string{"witness"}}
	for name, input := range map[string]lifecycle.PlanInput{
		"plain provided Machine": providedUpdateInput(""),
		"enrollment preparation": preparation,
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := New(nil).Plan(t.Context(), input)
			if err != nil || len(plan.Definitions) != 0 || len(plan.Secrets) != 0 {
				t.Fatalf("plan = %+v, %v, want no update or credentials", plan, err)
			}
		})
	}
}

func providedUpdateInput(policy string, repositories ...string) lifecycle.PlanInput {
	field := func(name string, value api.Value) api.FieldValue {
		return api.FieldValue{Name: name, Value: value}
	}
	text := func(name, value string) api.FieldValue {
		return field(name, api.StringValue(value))
	}
	provided := field("os", api.MapValue(field("provided", api.MapValue())))
	spec := api.MapValue(
		provided,
		field("network", api.MapValue(field("addresses", api.ListValue(api.MapValue(text("name", "ssh"), text("address", "192.0.2.234")))))),
		field("access", api.MapValue(
			field("ssh", api.MapValue(text("addressRef", "ssh"), field("port", api.IntegerValue("2222")),
				field("auth", api.MapValue(field("operatorIdentity", api.MapValue()))))),
			field("lifecycle", api.MapValue(text("user", "maintenance"), text("privilege", "sudo"),
				text("privateKeyRef", "update-key"), text("knownHostsRef", "update-pin"))),
		)),
	)
	plain := api.NewObject(api.Machine, "operator-managed", api.Value{}, api.MapValue(provided))
	if policy != "" {
		release := "9.8"
		if policy == PolicyToLatest {
			release = "9"
		}
		spec = spec.WithPath(api.MapValue(text("policy", policy), text("release", release)), "os", "provided", "updates")
	}
	if len(repositories) != 0 {
		spec = spec.WithPath(api.StringList(repositories...), "os", "provided", "updates", "repositories")
	}
	catalog := api.NewCatalog([]api.Object{plain, api.NewObject(api.Machine, "witness", api.Value{}, spec)})
	return lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: "example", OwnershipID: "ctx-cccccccccccccccccccccccccccccccc"}}
}
