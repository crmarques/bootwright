package baremetal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

func m(kv ...any) api.Value {
	fields := []api.FieldValue{}
	for index := 0; index < len(kv); index += 2 {
		var value api.Value
		switch typed := kv[index+1].(type) {
		case api.Value:
			value = typed
		case string:
			value = api.StringValue(typed)
		case bool:
			value = api.BoolValue(typed)
		}
		fields = append(fields, api.FieldValue{Name: kv[index].(string), Value: value})
	}
	return api.MapValue(fields...)
}

func obj(kind api.Kind, name string, spec api.Value) api.Object {
	return api.NewObject(kind, name, api.MapValue(), spec)
}

func list(values ...api.Value) api.Value { return api.ListValue(values...) }

// catalogOf is one bare-metal provider with one server on it, reached from the
// Environment's controller Machine.
func catalogOf() api.Catalog {
	return api.NewCatalog([]api.Object{
		obj(api.Environment, "env", m("controller", m("machineRef", "controller"))),
		obj(api.Machine, "controller", m("os", m("provided", m()), "access", m("local", m()))),
		obj(api.InfraProvider, "floor", m("baremetal", m())),
		obj(api.Machine, "server", m(
			"hardware", m("providerRef", "floor",
				"bmc", m("address", "https://bmc.example.test/redfish/v1/Systems/1", "credentialsRef", "server-bmc"),
				"nics", list(m("name", "eno2", "macAddress", "AA:BB:CC:DD:EE:02"),
					m("name", "eno1", "macAddress", "aa:bb:cc:dd:ee:01")),
				"rootDisk", m("hints", m("deviceName", "/dev/sda"))),
			"os", m("install", m("profileRef", "rhel", "hostKeyRef", "server-host-key")))),
	})
}

// catalogWithControllerTLS is catalogOf with the server's controller-to-BMC
// trust declared as given.
func catalogWithControllerTLS(tls api.Value) api.Catalog {
	objects := catalogOf().Objects()
	for index, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "server" {
			objects[index] = object.WithSpec(object.Spec().WithPath(tls, "hardware", "bmc", "tls"))
		}
	}
	return api.NewCatalog(objects)
}

func planOf(t *testing.T, verb reconciliation.Verb) lifecycle.CapabilityPlan {
	t.Helper()
	return planIn(t, verb, catalogOf())
}

func planIn(t *testing.T, verb reconciliation.Verb, catalog api.Catalog) lifecycle.CapabilityPlan {
	t.Helper()
	state := compilation.NewState(catalog, catalog, nil)
	plan, err := NewMachine(nil).Plan(context.Background(), lifecycle.PlanInput{
		Verb: verb, Context: lifecycle.ContextIdentity{Name: "lab"}, State: state, Controller: "controller",
	})
	if err != nil {
		t.Fatalf("planning: %v", diagnostics.Of(err))
	}
	return plan
}

// One block per physical Machine, in the machines stage, claiming exactly the
// machine it names and nothing else on the host.
func TestOneBlockClaimsExactlyTheMachineItNames(t *testing.T) {
	plan := planOf(t, reconciliation.Apply)
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %d", len(plan.Definitions))
	}
	block := plan.Definitions[0]
	if block.ID != "machine-server" || block.Stage != reconciliation.StageMachines {
		t.Fatalf("block = %+v", block)
	}
	if block.Kind != Kind || block.Implementation != Implementation {
		t.Fatalf("block resolves as %s/%s", block.Kind, block.Implementation)
	}
	if len(plan.Reservations) != 1 {
		t.Fatalf("reservations = %+v", plan.Reservations)
	}
	if keys := plan.Reservations[0].Keys; !slices.Equal(keys, []string{"bmc:bmc.example.test:443/1"}) {
		t.Fatalf("keys = %v", keys)
	}
	if !slices.Equal(plan.Secrets, []string{"server-bmc"}) {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
}

// An apply claims the machine and says so; a removal takes back only that
// claim, so it consumes no authorization and lists no impact at all.
func TestARemovalRetainsTheMachineAndChangesNothing(t *testing.T) {
	apply := planOf(t, reconciliation.Apply).Definitions[0]
	if len(apply.Impacts) != 1 || apply.Consumes != nil {
		t.Fatalf("apply = %+v", apply)
	}
	destroy := planOf(t, reconciliation.Destroy).Definitions[0]
	if len(destroy.Impacts) != 0 {
		t.Fatalf("a removal that retains the machine lists impacts: %v", destroy.Impacts)
	}
	if len(destroy.Consumes) != 0 {
		t.Fatalf("a removal that destroys nothing consumes %v", destroy.Consumes)
	}
	if destroy.Description != "release the claim on server and retain the machine" {
		t.Fatalf("description = %q", destroy.Description)
	}
	var capability any = MachineCapability{}
	release, releases := capability.(lifecycle.MachineRelease)
	other := reconciliation.Block{BlockDefinition: apply}
	other.Implementation = "machine-other-v1"
	if !releases || !release.ReleasesMachine(reconciliation.Block{BlockDefinition: apply}) || release.ReleasesMachine(other) {
		t.Fatal("a staged destroy does not read the claim's removal as the release of its physical Machine")
	}
}

// The frozen request carries every declared address in one settled order, so
// two compilations of one revision freeze the same request.
func TestTheFrozenRequestCarriesEveryDeclaredAddress(t *testing.T) {
	var request Request
	if err := json.Unmarshal(planOf(t, reconciliation.Apply).Definitions[0].Request, &request); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(request.Addresses(), []string{"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"}) {
		t.Fatalf("addresses = %v", request.Addresses())
	}
	if !request.Placement.Local() {
		t.Fatal("a physical machine is reached from the controller")
	}
	if request.Controller.Endpoint != "https://bmc.example.test/redfish/v1/Systems/1" {
		t.Fatalf("endpoint = %q", request.Controller.Endpoint)
	}
}

// A controller that declares a trust bundle is proved through it: the claim
// freezes the bundle, binds it before the operation registers, and hands it to
// the adapter as its own file. One that declares none carries nothing for it,
// and its controller is reached through the system trust store.
func TestTheClaimReadsTheControllerThroughItsBundle(t *testing.T) {
	for name, test := range map[string]struct {
		catalog api.Catalog
		bundle  string
	}{
		"declared": {catalogWithControllerTLS(m("trustBundleRef", "server-bmc-ca")), "server-bmc-ca"},
		"absent":   {catalogOf(), ""},
	} {
		t.Run(name, func(t *testing.T) {
			plan := planIn(t, reconciliation.Apply, test.catalog)
			request, err := DecodeRequest(plan.Definitions[0].Request)
			if err != nil {
				t.Fatal(err)
			}
			if request.Controller.TrustBundleRef != test.bundle {
				t.Fatalf("frozen bundle = %q, want %q", request.Controller.TrustBundleRef, test.bundle)
			}
			frozen, err := reconciliation.NewPlan(reconciliation.Apply, plan.Definitions)
			if err != nil {
				t.Fatal(err)
			}
			runner := &scriptedRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, Evidence{
				Addresses: request.Addresses(), Postcondition: true, Power: "On", Request: frozen.Blocks[0].RequestDigest, UUID: "uuid-1",
			})}}
			if _, err := NewMachine(runner).Apply(context.Background(), lifecycle.Execution{Operation: "op-1", Attempt: 1, Block: frozen.Blocks[0]}); err != nil {
				t.Fatalf("apply: %v", diagnostics.Of(err))
			}
			var files []lifecycle.MaterialFile
			for _, file := range runner.requests[0].Materials {
				if file.Name == "bmc-ca" || file.Variable == "controllerCA" {
					files = append(files, file)
				}
			}
			if test.bundle == "" {
				if len(files) != 0 || !slices.Equal(plan.Secrets, []string{"server-bmc"}) {
					t.Fatalf("a controller with no bundle carried %+v, bound %v", files, plan.Secrets)
				}
				return
			}
			want := lifecycle.MaterialFile{Name: "bmc-ca", Part: secrets.CertificatePart, Secret: test.bundle, Variable: "controllerCA"}
			if len(files) != 1 || files[0] != want {
				t.Fatalf("bundle files = %+v", files)
			}
			if !slices.Equal(plan.Secrets, []string{"server-bmc", "server-bmc-ca"}) {
				t.Fatalf("bound Secrets = %v", plan.Secrets)
			}
		})
	}
}

// A claim reads exactly the version it writes, with no conversion, so a claim
// of another version refuses both its continuation and its removal here.
func TestAFrozenClaimOfAnotherVersionRefuses(t *testing.T) {
	current := planOf(t, reconciliation.Apply).Definitions[0].Request
	for _, version := range []string{"machine-baremetal-v0", "machine-baremetal-v2"} {
		frozen := []byte(strings.Replace(string(current), `"version":"`+RequestVersion+`"`, `"version":"`+version+`"`, 1))
		if string(frozen) == string(current) {
			t.Fatalf("the fixture claim does not carry %s", RequestVersion)
		}
		if _, err := DecodeRequest(frozen); err == nil {
			t.Fatalf("a %s claim decoded", version)
		}
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "machine-server", Request: frozen}}
		if _, err := NewMachine(nil).Removal(context.Background(), block); err == nil {
			t.Fatalf("a %s claim was removable", version)
		}
	}
}

func encode(t *testing.T, evidence Evidence) []byte {
	t.Helper()
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func fixtureRequest(t *testing.T) Request {
	t.Helper()
	var request Request
	if err := json.Unmarshal(planOf(t, reconciliation.Apply).Definitions[0].Request, &request); err != nil {
		t.Fatal(err)
	}
	return request
}

// Completion requires the exact machine: its identity recorded, a power state
// read, and a complete inventory reporting exactly the declared addresses.
// Anything less proves nothing, because a partial inventory cannot tell one
// server from another, and an extra address is another server or a re-cabling.
func TestCompletionRequiresTheExactMachine(t *testing.T) {
	request := fixtureRequest(t)
	complete := Evidence{
		Addresses:     []string{"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"},
		Postcondition: true, Power: "Off", Request: "digest", Serial: "SN1", UUID: "uuid-1",
	}
	if err := ValidatePresence(encode(t, complete), request, "digest"); err != nil {
		t.Fatalf("a proved machine was refused: %v", err)
	}
	for name, evidence := range map[string]Evidence{
		"one address missing": {Addresses: []string{"aa:bb:cc:dd:ee:01"}, Postcondition: true, Power: "Off", Request: "digest", UUID: "uuid-1"},
		"an extra reported address": {Addresses: []string{"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02", "aa:bb:cc:dd:ee:09"},
			Postcondition: true, Power: "Off", Request: "digest", UUID: "uuid-1"},
		"no inventory":   {Postcondition: true, Power: "Off", Request: "digest", UUID: "uuid-1"},
		"no identity":    {Addresses: request.Addresses(), Postcondition: true, Power: "Off", Request: "digest"},
		"no power state": {Addresses: request.Addresses(), Postcondition: true, Request: "digest", UUID: "uuid-1"},
		"unproved":       {Addresses: request.Addresses(), Power: "Off", Request: "digest", UUID: "uuid-1"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidatePresence(encode(t, evidence), request, "digest"); err == nil {
				t.Fatal("evidence that proves no machine was accepted")
			}
		})
	}
}

func TestABareMetalInventoryMismatchNamesTheAddresses(t *testing.T) {
	request := fixtureRequest(t)
	const generic = "the machine does not report exactly the hardware addresses this Machine declares"
	for _, reading := range []struct {
		name      string
		addresses []string
		want      string
	}{
		{name: "replacement", addresses: []string{"aa:bb:cc:dd:ee:03", "aa:bb:cc:dd:ee:01"},
			want: "missing aa:bb:cc:dd:ee:02, extra aa:bb:cc:dd:ee:03"},
		{name: "bounded", addresses: []string{"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02", "aa:bb:cc:dd:ee:03",
			"aa:bb:cc:dd:ee:04", "aa:bb:cc:dd:ee:05", "aa:bb:cc:dd:ee:06", "aa:bb:cc:dd:ee:07"},
			want: "extra aa:bb:cc:dd:ee:03, aa:bb:cc:dd:ee:04, aa:bb:cc:dd:ee:05, aa:bb:cc:dd:ee:06, and 1 more"},
		{name: "invalid value", addresses: []string{"invalid-adapter-value"}, want: ""},
	} {
		t.Run(reading.name, func(t *testing.T) {
			evidence := Evidence{Addresses: reading.addresses, Postcondition: true, Power: "Off", Request: "digest", UUID: "uuid-1"}
			data := encode(t, evidence)
			detail, err := validatePresence(data, request, "digest", true)
			got := diagnostics.Of(err)
			if len(got) != 1 || got[0].Code != baremetalInventoryMismatch.Code || got[0].Message != generic || detail != reading.want {
				t.Fatalf("inventory mismatch = %+v with detail %q, want %q", got, detail, reading.want)
			}
			if recorded := diagnostics.Of(ValidatePresence(data, request, "digest")); len(recorded) != 1 || recorded[0].Message != generic {
				t.Fatal("presence validation intended for records disclosed the live inventory detail")
			}
		})
	}
}

// A removal proves it took back only its claim, so it reports nothing about
// the machine. Evidence that still describes one has not proved a retention.
func TestRemovalEvidenceReportsNothingAboutTheMachine(t *testing.T) {
	if err := ValidateAbsence(encode(t, Evidence{Absent: true, Postcondition: true, Request: "digest"}), "digest"); err != nil {
		t.Fatalf("a retaining removal was refused: %v", err)
	}
	for name, evidence := range map[string]Evidence{
		"still reports addresses": {Absent: true, Addresses: []string{"aa:bb:cc:dd:ee:01"}, Postcondition: true, Request: "digest"},
		"still reports identity":  {Absent: true, Postcondition: true, Request: "digest", UUID: "uuid-1"},
		"not absent":              {Postcondition: true, Request: "digest"},
		"unproved":                {Absent: true, Request: "digest"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateAbsence(encode(t, evidence), "digest"); err == nil {
				t.Fatal("evidence that proves no retention was accepted")
			}
		})
	}
}

// Evidence that names another request proves nothing about this one.
func TestEvidenceMustNameItsOwnRequest(t *testing.T) {
	request := fixtureRequest(t)
	evidence := Evidence{Addresses: request.Addresses(), Postcondition: true, Power: "Off", Request: "another", UUID: "u"}
	if err := ValidatePresence(encode(t, evidence), request, "digest"); err == nil {
		t.Fatal("evidence naming another request was accepted")
	}
}

type scriptedRunner struct {
	requests []lifecycle.RunRequest
	result   lifecycle.RunResult
	err      error
}

func (r *scriptedRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.requests = append(r.requests, request)
	return r.result, r.err
}

// A removal releases only the claim and never contacts the machine, so it
// declares no action of its own: the engine settles it, and its Destroy and
// ObserveRemoval, which the engine never calls, refuse as a defect without
// running anything.
func TestTheReleaseDeclaresNoActionAndRunsNothing(t *testing.T) {
	frozen, err := reconciliation.NewPlan(reconciliation.Apply, planOf(t, reconciliation.Apply).Definitions)
	if err != nil {
		t.Fatal(err)
	}
	call := lifecycle.Execution{Operation: "op-1", Attempt: 1, Block: frozen.Blocks[0]}
	runner := &scriptedRunner{}
	removal, err := NewMachine(runner).Removal(context.Background(), call.Block)
	if err != nil || !removal.TakesNoAction || len(removal.Impacts) != 0 || len(removal.Effects) != 1 ||
		removal.Effects[0].Location != "machine/"+call.Block.Object+"/root" || removal.Effects[0].Disposition.Reason != reconciliation.RetainedReleasedMachine {
		t.Fatalf("removal = %+v, %v", removal, err)
	}
	if _, err := NewMachine(runner).Destroy(context.Background(), call); !declaredDefect(err) {
		t.Fatalf("destroy = %v", err)
	}
	if observation, err := NewMachine(runner).ObserveRemoval(context.Background(), call); observation.Effect != reconciliation.EffectUnknown || !declaredDefect(err) {
		t.Fatalf("removal observation = %+v, %v", observation, err)
	}
	if len(runner.requests) != 0 {
		t.Fatalf("the declared release ran %+v", runner.requests)
	}
}

// An observation repeats the apply's proof, so a resolution that proves the
// machine reads back the outcome the proof published, no change, with the
// evidence that pins the machine. One that proves nothing states no outcome.
func TestAnObservationCarriesTheOutcomeAndEvidenceItsProofPublished(t *testing.T) {
	frozen, err := reconciliation.NewPlan(reconciliation.Apply, planOf(t, reconciliation.Apply).Definitions)
	if err != nil {
		t.Fatal(err)
	}
	call := lifecycle.Execution{Operation: "op-1", Attempt: 1, Block: frozen.Blocks[0]}
	digest := call.Block.RequestDigest
	addresses := fixtureRequest(t).Addresses()
	proved := encode(t, Evidence{Addresses: addresses, Postcondition: true, Power: "On", Request: digest, Serial: "SN1", UUID: "uuid-1"})
	runner := &scriptedRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: proved}}
	observation, err := NewMachine(runner).Observe(context.Background(), call)
	if err != nil || observation.Effect != reconciliation.EffectCompleted || observation.Outcome != reconciliation.OutcomeUnchanged {
		t.Fatalf("observation = %+v (%v), want completed with no change", observation, err)
	}
	if len(runner.requests) != 1 || runner.requests[0].Operation != "observe" {
		t.Fatalf("the observation ran %+v", runner.requests)
	}
	pinned, found, err := PinnedIdentity("server", []lifecycle.BlockEvidence{{
		Kind: Kind, Object: "server", Implementation: Implementation, Verb: reconciliation.Apply,
		State: reconciliation.BlockDone, Evidence: observation.Evidence,
	}})
	if err != nil || !found || pinned.UUID != "uuid-1" || pinned.Serial != "SN1" {
		t.Fatalf("the observation's evidence pins %+v, %t (%v)", pinned, found, err)
	}
	for name, runner := range map[string]*scriptedRunner{
		"the machine unproved": {result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, Evidence{
			Addresses: addresses, Power: "On", Request: digest, UUID: "uuid-1",
		})}},
		"the adapter failing": {err: errors.New("unreachable")},
	} {
		t.Run(name, func(t *testing.T) {
			observation, err := NewMachine(runner).Observe(context.Background(), call)
			if !errors.Is(err, runner.err) || observation.Effect != reconciliation.EffectUnknown || observation.Outcome != "" {
				t.Fatalf("observation = %+v (%v), want unknown with no outcome", observation, err)
			}
		})
	}
}

// A removal proves the machine stopped through the start power reader, over
// the BMC material the quiescence probe lends: on reads live with the machine
// stop command, off reads quiescent, and an unconfigured adapter refuses.
func TestABareMetalQuiescenceReadsItsPowerThroughLentBMCMaterial(t *testing.T) {
	plan, err := reconciliation.NewPlan(reconciliation.Apply, planOf(t, reconciliation.Apply).Definitions)
	if err != nil {
		t.Fatal(err)
	}
	request := fixtureRequest(t)
	lent := map[string]secrets.Material{request.Controller.CredentialsRef: secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("u"), secrets.PasswordPart: []byte("p")})}
	probe := lifecycle.Probe{Context: "lab", Block: plan.Blocks[0], Material: lent}
	evidence := Evidence{Postcondition: true, Addresses: request.Addresses(), UUID: "uuid-1", Serial: "s1", Power: "On", Request: probe.Block.RequestDigest}
	runner := &scriptedRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, evidence)}}
	state, err := NewMachine(runner).Quiescent(context.Background(), probe)
	if err != nil || state.State != lifecycle.Live || state.Stop != "bootwright machine stop --context lab --name "+request.Identity.Object {
		t.Fatalf("a powered-on machine = %+v, %v", state, err)
	}
	run := runner.requests[0]
	if !run.ReadOnly || !run.Unrecorded || run.Operation != "observe" || len(run.Material) != 1 || run.Material[request.Controller.CredentialsRef].Parts() == nil ||
		!slices.ContainsFunc(run.Materials, func(file lifecycle.MaterialFile) bool { return file.Secret == request.Controller.CredentialsRef }) {
		t.Fatalf("the probe ran %+v", run)
	}
	evidence.Power = "Off"
	runner.result.Evidence = encode(t, evidence)
	if state, err = NewMachine(runner).Quiescent(context.Background(), probe); err != nil || state.State != lifecycle.Quiescent {
		t.Fatalf("a powered-off machine = %+v, %v", state, err)
	}
	if _, err := NewMachine(nil).Quiescent(context.Background(), probe); err == nil {
		t.Fatal("an unconfigured adapter answered without reading power")
	}
}

// A machine presents its controller credentials only to authenticate, so a
// rotated one may be rebound; its trust bundle and placement are not
// credentials it presents.
func TestAMachineReadsOnlyItsControllerCredentialsAsAccessCredentials(t *testing.T) {
	definition := planOf(t, reconciliation.Apply).Definitions[0]
	request, err := DecodeRequest(definition.Request)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := NewMachine(nil).ProveBinding(ctx, "lab", reconciliation.Block{BlockDefinition: definition}, nil); err != nil {
		t.Fatalf("controller-local placement needs no SSH pin: %v", err)
	}
	if err := NewMachine(nil).ProveBinding(ctx, "lab", reconciliation.Block{}, nil); err == nil {
		t.Fatal("invalid machine request admitted")
	}
	classes, err := NewMachine(nil).SecretClasses(reconciliation.Block{BlockDefinition: definition})
	access := slices.DeleteFunc(classes.Named(secrets.AccessCredential), func(name string) bool { return name == request.Placement.PrivateKeyRef })
	if err != nil || !slices.Equal(access, []string{request.Controller.CredentialsRef}) || request.Controller.CredentialsRef == "" {
		t.Fatalf("access credentials = %v (%v), want only %q", access, err, request.Controller.CredentialsRef)
	}
}

// A proved machine's claim gains bmc-system:<UUID>, the UUID in lower case,
// and bmc-mac:<mac> for each declared MAC in lower case beside its bmc: key;
// one whose proof recorded no UUID, a serial alone included, claims the MACs
// alone, and a UUID that cannot name a key refuses rather than claim nothing.
func TestAProvedMachineClaimsItsSystemUUID(t *testing.T) {
	definition := planOf(t, reconciliation.Apply).Definitions[0]
	block := reconciliation.Block{BlockDefinition: definition}
	request := fixtureRequest(t)
	proof := func(uuid string) []byte {
		return encode(t, Evidence{Addresses: request.Addresses(), Postcondition: true, Power: "Off", Request: "digest", Serial: "SN1", UUID: uuid})
	}
	claim, found, err := NewMachine(nil).ProvedClaim("lab", block, proof(" 4C4C4544-0042-3510-8052-B4C04F4D4E31 "))
	if err != nil || !found {
		t.Fatalf("claim = %v, %v", found, err)
	}
	want := append(request.ReservationKeys(), "bmc-system:4c4c4544-0042-3510-8052-b4c04f4d4e31", "bmc-mac:aa:bb:cc:dd:ee:01", "bmc-mac:aa:bb:cc:dd:ee:02")
	if claim.Context != "lab" || claim.Kind != "substrate-physical" || claim.Service != request.Identity.Object || claim.Shared || !slices.Equal(claim.Keys, want) {
		t.Fatalf("claim = %+v, want keys %v", claim, want)
	}
	claim, found, err = NewMachine(nil).ProvedClaim("lab", block, proof(""))
	want = append(request.ReservationKeys(), "bmc-mac:aa:bb:cc:dd:ee:01", "bmc-mac:aa:bb:cc:dd:ee:02")
	if err != nil || !found || claim.Shared || !slices.Equal(claim.Keys, want) {
		t.Fatalf("a machine with no UUID claimed %+v (%v), want keys %v", claim, err, want)
	}
	if _, _, err := NewMachine(nil).ProvedClaim("lab", block, proof("uuid with space")); err == nil {
		t.Fatal("a UUID that names no key was claimed")
	}
}

// A claim holds its bmc: key, its bmc-system: key and one bmc-mac: key per
// declared MAC within one reservation's key bound, and a MAC set that would
// exceed it refuses rather than claim the machine by a part of its addresses.
func TestAProvedClaimRefusesMoreMACsThanOneReservationHolds(t *testing.T) {
	claim := func(count int) (infrastructureservices.HostReservation, error) {
		t.Helper()
		request := fixtureRequest(t)
		request.Hardware = nil
		for index := range count {
			request.Hardware = append(request.Hardware, Interface{Name: fmt.Sprintf("eno%d", index), MACAddress: fmt.Sprintf("52:54:00:00:00:%02x", index)})
		}
		frozen, err := request.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		evidence := encode(t, Evidence{Addresses: request.Addresses(), Postcondition: true, Power: "Off", Request: "digest", Serial: "SN1", UUID: "uuid-1"})
		held, _, err := NewMachine(nil).ProvedClaim("lab", reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: frozen}}, evidence)
		return held, err
	}
	held, err := claim(infrastructureservices.MaxReservationKeys - 2)
	if err != nil || len(held.Keys) != infrastructureservices.MaxReservationKeys {
		t.Fatalf("the largest MAC set claimed %d keys (%v), want %d", len(held.Keys), err, infrastructureservices.MaxReservationKeys)
	}
	_, err = claim(infrastructureservices.MaxReservationKeys - 1)
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "baremetal.claim-unnameable" || !strings.Contains(reported[0].Message, "more than 62 MAC addresses") {
		t.Fatalf("a MAC set beyond the bound = %+v", reported)
	}
}

// Two contexts that spell one UUID-less server's BMC address differently hold
// two bmc: keys, and their proved claims still conflict through the bmc-mac:
// keys of the MAC set both proved (D252 (2)).
func TestTwoSpellingsOfOneUUIDLessServerConflict(t *testing.T) {
	spelled := catalogOf().Objects()
	for index, object := range spelled {
		if object.Kind() == api.Machine && object.Name() == "server" {
			spelled[index] = object.WithSpec(object.Spec().WithPath(api.StringValue("https://192.0.2.10/redfish/v1/Systems/1"), "hardware", "bmc", "address"))
		}
	}
	claimed := func(contextName string, catalog api.Catalog) infrastructureservices.HostReservation {
		t.Helper()
		definition := planIn(t, reconciliation.Apply, catalog).Definitions[0]
		var request Request
		if err := json.Unmarshal(definition.Request, &request); err != nil {
			t.Fatal(err)
		}
		evidence := encode(t, Evidence{Addresses: request.Addresses(), Postcondition: true, Power: "Off", Request: "digest", Serial: "SN1"})
		claim, found, err := NewMachine(nil).ProvedClaim(contextName, reconciliation.Block{BlockDefinition: definition}, evidence)
		if err != nil || !found {
			t.Fatalf("claim = %+v, %v (%v)", claim, found, err)
		}
		return claim
	}
	held, wanted := claimed("first", catalogOf()), claimed("lab", api.NewCatalog(spelled))
	if held.Keys[0] == wanted.Keys[0] {
		t.Fatalf("the two spellings share the key %s", held.Keys[0])
	}
	conflicts := infrastructureservices.Conflicts([]infrastructureservices.HostReservation{held}, []infrastructureservices.HostReservation{wanted})
	if len(conflicts) != 1 || conflicts[0].Held.Context != "first" || !strings.HasPrefix(conflicts[0].HeldKey, "bmc-mac:") {
		t.Fatalf("conflicts = %+v, want one bmc-mac conflict with context first", conflicts)
	}
	if diagnostic := infrastructureservices.ConflictDiagnostic(conflicts[0]); diagnostic.Code != "controller.conflict" || strings.Contains(diagnostic.Message, "aa:bb") {
		t.Fatalf("diagnostic = %+v", diagnostic)
	}
}

func TestStartPowerProvesPhysicalIdentityEvenBeforeProvisioning(t *testing.T) {
	plan, err := reconciliation.NewPlan(reconciliation.Apply, planOf(t, reconciliation.Apply).Definitions)
	if err != nil {
		t.Fatal(err)
	}
	probe := lifecycle.Probe{Context: "lab", Block: plan.Blocks[0]}
	evidence := Evidence{Postcondition: true, Addresses: fixtureRequest(t).Addresses(), UUID: "uuid-1", Serial: "s1", Power: "Off", Request: probe.Block.RequestDigest}
	runner := &scriptedRunner{}
	test := func(want string) {
		t.Helper()
		runner.result = lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, evidence)}
		state, err := NewMachine(runner).StartPower(context.Background(), probe)
		run := runner.requests[len(runner.requests)-1]
		if err != nil || state.State != want || !run.ReadOnly || !run.Unrecorded || run.Operation != "observe" {
			t.Fatalf("start power = %+v, %v, read-only = %v", state, err, run.ReadOnly)
		}
	}
	test(lifecycle.Quiescent)
	probe.PreviousEvidence = encode(t, evidence)
	evidence.Power = "On"
	test(lifecycle.Live)
	evidence.Power, evidence.Serial = "Off", "replaced"
	test(lifecycle.Unproved)
	probe.PreviousEvidence, evidence.Addresses = nil, nil
	test(lifecycle.Unproved)
}

// Planning refuses a cancelled context, no compiled state and an invalid
// context name, and plans nothing for a Machine outside a preparation's
// targets.
func TestPlanningRefusesWhatItCannotDeriveAndHonoursPreparationTargets(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	state := compilation.NewState(catalogOf(), catalogOf(), nil)
	if _, err := NewMachine(nil).Plan(cancelled, lifecycle.PlanInput{State: state}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled plan = %v", err)
	}
	for name, input := range map[string]lifecycle.PlanInput{
		"no state":                {Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "lab"}},
		"an invalid context name": {Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "Not Valid"}, State: state, Controller: "controller"},
	} {
		if _, err := NewMachine(nil).Plan(context.Background(), input); err == nil || diagnostics.Of(err)[0].Code != baremetalRequestInvalid.Code {
			t.Errorf("%s planned (%v)", name, err)
		}
	}
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "lab"}, State: state, Controller: "controller",
		Preparation: &reconciliation.PreparationScope{Targets: []string{"another"}}}
	plan, err := NewMachine(nil).Plan(context.Background(), input)
	if err != nil || len(plan.Definitions) != 0 || len(plan.Secrets) != 0 || len(plan.Reservations) != 0 {
		t.Fatalf("a Machine outside the targets planned %+v (%v)", plan, err)
	}
	input.Preparation.Targets = []string{"server"}
	if plan, err := NewMachine(nil).Plan(context.Background(), input); err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("a targeted Machine planned %+v (%v)", plan, err)
	}
}

// The capability claims its provider and every Machine hosted on it, so no
// other implementation plans them.
func TestTheCapabilityClaimsItsProviderAndTheMachinesHostedOnIt(t *testing.T) {
	claimed := NewMachine(nil).Claimed(catalogOf())
	slices.Sort(claimed)
	if len(claimed) != 2 || !slices.Contains(claimed, "InfraProvider/floor") || !slices.Contains(claimed, "Machine/server") {
		t.Fatalf("claimed = %v", claimed)
	}
	if other := NewMachine(nil).Claimed(api.NewCatalog(nil)); len(other) != 0 {
		t.Fatalf("an empty catalog claimed %v", other)
	}
}

// A removal, a removal observation and the secret readers refuse a block with
// no frozen request, and a trust bundle is classed as a trust anchor.
func TestABlockWithNoFrozenRequestIsRefusedAndABundleIsATrustAnchor(t *testing.T) {
	empty := reconciliation.Block{}
	if _, err := NewMachine(nil).Removal(context.Background(), empty); err == nil {
		t.Fatal("a removal with no request was planned")
	}
	if _, err := NewMachine(nil).SecretReferences(empty); err == nil {
		t.Fatal("references of a block with no request")
	}
	if _, err := NewMachine(nil).SecretClasses(empty); err == nil {
		t.Fatal("classes of a block with no request")
	}
	if _, err := NewMachine(nil).StartPowerSecrets(empty); err == nil {
		t.Fatal("start-power secrets of a block with no request")
	}
	definition := planIn(t, reconciliation.Apply, catalogWithControllerTLS(m("trustBundleRef", "server-bmc-ca"))).Definitions[0]
	block := reconciliation.Block{BlockDefinition: definition}
	classes, err := NewMachine(nil).SecretClasses(block)
	if err != nil || !slices.Contains(classes.Named(secrets.TrustAnchor), "server-bmc-ca") {
		t.Fatalf("trust anchors = %v (%v)", classes.Named(secrets.TrustAnchor), err)
	}
	removal, err := NewMachine(nil).Removal(context.Background(), block)
	if err != nil || removal.Description != "release the claim on server and retain the machine" || len(removal.Impacts) != 0 || len(removal.Groups) != 1 || removal.Groups[0].ID != "release-claim" {
		t.Fatalf("removal = %+v (%v)", removal, err)
	}
	if secretsFor, err := NewMachine(nil).StartPowerSecrets(block); err != nil || !slices.Equal(secretsFor, []string{"server-bmc", "server-bmc-ca"}) {
		t.Fatalf("start-power secrets = %v (%v)", secretsFor, err)
	}
}

// A power read refuses a cancelled context and an unbound adapter, and an
// adapter that fails or answers with no proof leaves the machine unproved
// rather than reported on or off; a failure carried by a cancelled context
// returns that cancellation.
func TestStartPowerLeavesAnUnansweredMachineUnproved(t *testing.T) {
	plan, err := reconciliation.NewPlan(reconciliation.Apply, planOf(t, reconciliation.Apply).Definitions)
	if err != nil {
		t.Fatal(err)
	}
	probe := lifecycle.Probe{Context: "lab", Block: plan.Blocks[0]}
	if _, err := NewMachine(nil).StartPower(context.Background(), probe); err == nil || diagnostics.Of(err)[0].Code != baremetalUnconfigured.Code {
		t.Fatalf("an unbound adapter = %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewMachine(&scriptedRunner{}).StartPower(cancelled, probe); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled power read = %v", err)
	}
	complete := Evidence{Postcondition: true, Addresses: fixtureRequest(t).Addresses(), UUID: "uuid-1", Serial: "s1", Request: probe.Block.RequestDigest}
	for name, runner := range map[string]*scriptedRunner{
		"an adapter that failed":       {err: errors.New("unreachable")},
		"no proof":                     {result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, Evidence{Request: probe.Block.RequestDigest})}},
		"a power state it cannot name": {result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, withPower(complete, "Paused"))}},
	} {
		state, err := NewMachine(runner).StartPower(context.Background(), probe)
		if err != nil || state.State != lifecycle.Unproved || state.Reason == "" || state.Stop != "" {
			t.Errorf("%s = %+v (%v)", name, state, err)
		}
	}
	probe.PreviousEvidence = []byte(`{}`)
	runner := &scriptedRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, withPower(complete, "Off"))}}
	if state, err := NewMachine(runner).StartPower(context.Background(), probe); err != nil || state.State != lifecycle.Unproved {
		t.Fatalf("a previous pin that proves nothing = %+v (%v)", state, err)
	}
	probe.PreviousEvidence = encode(t, withPower(complete, "Off"))
	live := withPower(complete, "On")
	runner.result = lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, live)}
	state, err := NewMachine(runner).StartPower(context.Background(), probe)
	if err != nil || state.State != lifecycle.Live || state.Stop != "bootwright machine stop --context lab --name server" {
		t.Fatalf("a machine reported on = %+v (%v)", state, err)
	}
	live.UUID = "uuid-2"
	runner.result = lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, live)}
	if state, err := NewMachine(runner).StartPower(context.Background(), probe); err != nil || state.State != lifecycle.Unproved || !strings.Contains(state.Reason, "differs") {
		t.Fatalf("a machine of another UUID = %+v (%v)", state, err)
	}
}

func withPower(evidence Evidence, power string) Evidence {
	evidence.Power = power
	return evidence
}

func declaredDefect(err error) bool {
	found := diagnostics.Of(err)
	return len(found) == 1 && found[0].Code == "engine.request-defect"
}

func TestTheMachineValidatesItsOwnEvidence(t *testing.T) {
	frozen, err := reconciliation.NewPlan(reconciliation.Apply, planOf(t, reconciliation.Apply).Definitions)
	if err != nil {
		t.Fatal(err)
	}
	call := lifecycle.Execution{Operation: "op-1", ApplyOperation: "op-1", Attempt: 1, Block: frozen.Blocks[0]}
	digest := call.Block.RequestDigest
	addresses := fixtureRequest(t).Addresses()
	proved := encode(t, Evidence{Addresses: addresses, Postcondition: true, Power: "On", Request: digest, Serial: "SN1", UUID: "uuid-1"})
	runner := &scriptedRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: proved}}
	applied, err := NewMachine(runner).Apply(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := NewMachine(runner).Observe(context.Background(), call)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v (%v)", observed, err)
	}
	capability := NewMachine(nil)
	for name, data := range map[string]json.RawMessage{"apply": applied.Evidence, "observe": observed.Evidence} {
		if err := capability.ValidateEvidence(call.Block, reconciliation.Apply, data); err != nil {
			t.Fatalf("own %s evidence refused: %v", name, err)
		}
	}
	if err := capability.ValidateEvidence(call.Block, reconciliation.Destroy, nil); err != nil {
		t.Fatalf("the declared release's empty evidence refused: %v", err)
	}
	for name, c := range map[string]struct {
		verb reconciliation.Verb
		data json.RawMessage
	}{
		"undecodable":     {reconciliation.Apply, json.RawMessage("[")},
		"unknown member":  {reconciliation.Apply, append(proved[:len(proved)-1:len(proved)-1], `,"extra":1}`...)},
		"another request": {reconciliation.Apply, encode(t, Evidence{Addresses: addresses, Postcondition: true, Power: "On", Request: "another", Serial: "SN1", UUID: "uuid-1"})},
		"another machine": {reconciliation.Apply, encode(t, Evidence{Addresses: addresses[:1], Postcondition: true, Power: "On", Request: digest, Serial: "SN1", UUID: "uuid-1"})},
		"a release":       {reconciliation.Apply, encode(t, Evidence{Absent: true, Postcondition: true, Request: digest})},
		"nil apply":       {reconciliation.Apply, nil},
		"release proof":   {reconciliation.Destroy, encode(t, Evidence{Absent: true, Postcondition: true, Request: digest})},
	} {
		if capability.ValidateEvidence(call.Block, c.verb, c.data) == nil {
			t.Fatalf("%s evidence accepted", name)
		}
	}
}
