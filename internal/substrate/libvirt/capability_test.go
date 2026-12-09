package libvirt

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

type fakeRunner struct {
	requests []lifecycle.RunRequest
	result   lifecycle.RunResult
	err      error
}

func (r *fakeRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.requests = append(r.requests, request)
	return r.result, r.err
}

func planInput(verb reconciliation.Verb) lifecycle.PlanInput {
	catalog := labCatalog()
	return lifecycle.PlanInput{
		Verb: verb, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
	}
}

func TestHostPlanContributesOneSubstrateBlockPerProvider(t *testing.T) {
	plan, err := NewHost(nil).Plan(context.Background(), planInput(reconciliation.Apply))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	definition := plan.Definitions[0]
	if definition.ID != "substrate-host-lab-libvirt" || definition.Stage != reconciliation.StageSubstrates {
		t.Fatalf("definition = %+v", definition)
	}
	if definition.Kind != HostKind || definition.Implementation != HostImplementation {
		t.Fatalf("identity = %s/%s", definition.Kind, definition.Implementation)
	}
	if len(definition.Requires) != 0 || len(definition.Consumes) != 0 {
		t.Fatal("the provider host waits for or consumes something it should not", definition)
	}
	if len(plan.Reservations) != 1 || plan.Reservations[0].Context != testContext {
		t.Fatalf("reservations = %+v", plan.Reservations)
	}
	if _, err := reconciliation.NewPlan(reconciliation.Apply, plan.Definitions); err != nil {
		t.Fatal("the provider host produced a block the plan model refuses:", err)
	}
}

// A machine block names the API object it waits for, never that object's block
// identity, so the engine alone knows which block realizes a provider.
func TestMachinePlanRequiresItsProviderByObject(t *testing.T) {
	plan, err := NewMachine(nil).Plan(context.Background(), planInput(reconciliation.Apply))
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	definition := plan.Definitions[0]
	if definition.ID != "machine-rhel-01" || definition.Stage != reconciliation.StageMachines {
		t.Fatalf("definition = %+v", definition)
	}
	want := []reconciliation.ObjectRef{{Kind: "InfraProvider", Object: "lab-libvirt", Family: "substrate-host"}}
	if !slices.Equal(definition.Requires, want) {
		t.Fatalf("requires = %v", definition.Requires)
	}
	if !slices.Equal(plan.Secrets, []string{"lab-bmc-credentials", "lab-bmc-tls"}) {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
}

// A Machine on a provider reached over SSH claims its BMC endpoint shared
// across contexts, and its emulated BMC's socket on that provider's
// host Machine and the SSH address and port it is reached at, so its own
// context compares it with that host's other sockets.
func TestAMachineOnAnSSHHostClaimsItsBMCSocketThere(t *testing.T) {
	arm := provider().Spec().Get("libvirt")
	remote := provider(field("libvirt", arm.With("machineRef", api.StringValue("hypervisor")).
		With("bmcEmulation", arm.Get("bmcEmulation").With("bindAddress", api.StringValue("192.0.2.5")))))
	catalog := catalogOf(controller(), remoteHost(), remote, networkConfig(), guest("rhel-01"))
	plan, err := NewMachine(nil).Plan(context.Background(), lifecycle.PlanInput{
		Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
	})
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	if len(plan.Reservations) != 1 || !plan.Reservations[0].Shared || !slices.Contains(plan.Reservations[0].Keys, "bmc:192.0.2.5:8000/4b4caa6e-c06f-8234-b938-c27ba93ac9a2") {
		t.Fatalf("a Machine on an SSH host must claim its shared BMC endpoint: %+v", plan.Reservations)
	}
	if len(plan.SSHReservations) != 1 || plan.SSHReservations[0].Machine != "hypervisor" ||
		plan.SSHReservations[0].Address != "192.0.2.5" || plan.SSHReservations[0].Port != 22 ||
		plan.SSHReservations[0].Reservation.Service != "rhel-01" ||
		!slices.Contains(plan.SSHReservations[0].Reservation.Keys, "socket:192.0.2.5:8000") {
		t.Fatalf("SSH claims = %+v, want rhel-01's BMC socket qualified by the Machine hypervisor at 192.0.2.5:22", plan.SSHReservations)
	}
}

// The bmc: key of an emulated BMC on a provider host reached over SSH is
// published unqualified, so it meets a physical Machine's exclusive claim of
// the same endpoint in another context: the emulated BMC's registration
// refuses under that holder, and a physical Machine's registration and power
// command refuse under the emulated BMC's shared claim (REC-09).
func TestAnSSHHostedEmulatedBMCConflictsWithAPhysicalMachineAtItsEndpoint(t *testing.T) {
	arm := provider().Spec().Get("libvirt")
	remote := provider(field("libvirt", arm.With("machineRef", api.StringValue("hypervisor")).
		With("bmcEmulation", arm.Get("bmcEmulation").With("bindAddress", api.StringValue("192.0.2.5")))))
	catalog := catalogOf(controller(), remoteHost(), remote, networkConfig(), guest("rhel-01"))
	plan, err := NewMachine(nil).Plan(context.Background(), lifecycle.PlanInput{
		Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
	})
	if err != nil || len(plan.Reservations) != 1 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	emulated := plan.Reservations[0]
	if !emulated.Shared || len(emulated.Keys) != 1 || !strings.HasPrefix(emulated.Keys[0], "bmc:") {
		t.Fatalf("the emulated BMC claims %+v, want one unqualified shared bmc: key", emulated)
	}
	physical := infrastructureservices.HostReservation{Context: "metal", Kind: "substrate-physical", Service: "metal-01", Keys: emulated.Keys}
	if found := infrastructureservices.Conflicts([]infrastructureservices.HostReservation{physical}, []infrastructureservices.HostReservation{emulated}); len(found) != 1 || found[0].Held.Context != "metal" {
		t.Fatalf("the emulated BMC under a physical holder = %+v", found)
	}
	if found := infrastructureservices.Conflicts([]infrastructureservices.HostReservation{emulated}, []infrastructureservices.HostReservation{physical}); len(found) != 1 || found[0].Held.Context != testContext {
		t.Fatalf("a physical Machine registering under the emulated BMC = %+v", found)
	}
	driving := infrastructureservices.HostReservation{Context: "metal", Kind: "substrate-physical", Service: "metal-01", Keys: emulated.Keys}
	if found := infrastructureservices.UseConflicts([]infrastructureservices.HostReservation{emulated}, driving); len(found) != 1 || found[0].Held.Context != testContext {
		t.Fatalf("a physical Machine driving the emulated endpoint = %+v", found)
	}
}

// A provider reached over SSH publishes no controller reservation, but claims
// its pool, networks, bridges and prefixes on its host Machine at the SSH
// address and port it is reached at, which planning publishes qualified by
// that host (Q96).
func TestAProviderOnAnSSHHostClaimsItsKeysThere(t *testing.T) {
	arm := provider().Spec().Get("libvirt")
	remote := provider(field("libvirt", arm.With("machineRef", api.StringValue("hypervisor"))))
	catalog := catalogOf(controller(), remoteHost(), remote, networkConfig(), guest("rhel-01"))
	plan, err := NewHost(nil).Plan(context.Background(), lifecycle.PlanInput{
		Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
	})
	if err != nil || len(plan.Definitions) != 1 || len(plan.Reservations) != 0 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	if len(plan.SSHReservations) == 0 || plan.SSHReservations[0].Machine != "hypervisor" || plan.SSHReservations[0].Port != 22 ||
		plan.SSHReservations[0].Reservation.Kind != "substrate-host" ||
		!slices.ContainsFunc(plan.SSHReservations[0].Reservation.Keys, func(key string) bool { return strings.HasPrefix(key, "libvirt-pool:") }) {
		t.Fatalf("SSH claims = %+v, want the provider's keys on the Machine hypervisor", plan.SSHReservations)
	}
}

// The emulated BMC runs in a container on the provider host, and nothing else
// installs the container runtime on a host reached over SSH, so that host's own
// closure carries podman and the block installs it beside the hypervisor. A
// controller-hosted provider installs nothing, since its stage does.
func TestAProviderHostOnAnSSHMachineInstallsTheContainerRuntime(t *testing.T) {
	arm := provider().Spec().Get("libvirt")
	remote := provider(field("libvirt", arm.With("machineRef", api.StringValue("hypervisor"))))
	for name, test := range map[string]struct {
		objects []api.Object
		want    bool
	}{
		"an SSH host":    {objects: []api.Object{controller(), remoteHost(), remote, networkConfig(), guest("rhel-01")}, want: true},
		"the controller": {objects: []api.Object{controller(), provider(), networkConfig(), guest("rhel-01")}, want: false},
	} {
		catalog := catalogOf(test.objects...)
		plan, err := NewHost(nil).Plan(context.Background(), lifecycle.PlanInput{
			Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
			Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
		})
		if err != nil || len(plan.Definitions) != 1 {
			t.Fatalf("%s: plan = %+v (%v)", name, plan, err)
		}
		if got := slices.Contains(plan.Definitions[0].Impacts, "install-package podman"); got != test.want {
			t.Fatalf("%s: install-package podman = %t in %v, want %t", name, got, plan.Definitions[0].Impacts, test.want)
		}
	}
	requests, err := HostRequests(catalogOf(controller(), remoteHost(), remote, networkConfig(), guest("rhel-01")), "controller", testContext)
	if err != nil || len(requests) != 1 || !requests[0].Provisioned || requests[0].Packages[0] != "podman" {
		t.Fatalf("requests = %+v (%v), want a provisioned host whose closure starts with podman", requests, err)
	}
}

// An emulated BMC bound to the host address of another provider's managed
// bridge on its host cannot listen before that provider's host block creates
// the bridge, so its machine block waits for that block too, and its removal
// runs before the bridge's.
func TestAnEmulatedBMCBoundToABridgeRequiresTheProviderThatCreatesIt(t *testing.T) {
	bound := func(address string) api.Object {
		arm := provider().Spec().Get("libvirt")
		return provider(field("libvirt", arm.With("bmcEmulation", arm.Get("bmcEmulation").With("bindAddress", api.StringValue(address)))))
	}
	other := func(host, management, address string) []api.Object {
		storage := provider(field("libvirt", provider().Spec().Get("libvirt").With("machineRef", api.StringValue(host))))
		if management == "external" {
			storage = provider(field("libvirt", storage.Spec().Get("libvirt")),
				field("segments", api.ListValue(api.MapValue(text("name", "storage"), field("libvirt", api.MapValue(text("bridge", "virbr-storage")))))))
		}
		objects := []api.Object{api.NewObject(api.InfraProvider, "lab-storage", api.Value{}, storage.Spec()), labNetwork()}
		if address != "" {
			network := managedNetwork("storage", "virbr-storage", address)
			objects = append(objects, network.WithSpec(network.Spec().WithPath(api.StringValue("lab-storage"), "libvirt", "providerRef")))
		}
		return objects
	}
	own := reconciliation.ObjectRef{Kind: "InfraProvider", Object: "lab-libvirt", Family: "substrate-host"}
	storage := reconciliation.ObjectRef{Kind: "InfraProvider", Object: "lab-storage", Family: "substrate-host"}
	for name, test := range map[string]struct {
		bind  string
		other []api.Object
		want  []reconciliation.ObjectRef
	}{
		"an address no bridge carries":              {"192.0.2.1", other("controller", "managed", "203.0.113.1/24"), []reconciliation.ObjectRef{own}},
		"its own provider's bridge":                 {"198.51.100.1", other("controller", "managed", "203.0.113.1/24"), []reconciliation.ObjectRef{own}},
		"another provider's bridge on its host":     {"203.0.113.1", other("controller", "managed", "203.0.113.1/24"), []reconciliation.ObjectRef{own, storage}},
		"another provider's IPv6 bridge":            {"fd00:7::1", other("controller", "managed", "fd00:7::1/64"), []reconciliation.ObjectRef{own, storage}},
		"another provider's bridge on another host": {"203.0.113.1", other("hypervisor", "managed", "203.0.113.1/24"), []reconciliation.ObjectRef{own}},
		"another provider's external bridge":        {"203.0.113.1", other("controller", "external", ""), []reconciliation.ObjectRef{own}},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := catalogOf(append([]api.Object{controller(), remoteHost(), bound(test.bind), networkConfig(), guest("rhel-01")}, test.other...)...)
			input := lifecycle.PlanInput{
				Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
				Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
			}
			machines, err := NewMachine(nil).Plan(context.Background(), input)
			if err != nil || len(machines.Definitions) != 1 {
				t.Fatalf("plan = %+v (%v)", machines, err)
			}
			if !slices.Equal(machines.Definitions[0].Requires, test.want) {
				t.Fatalf("requires = %v, want %v", machines.Definitions[0].Requires, test.want)
			}
			hosts, err := NewHost(nil).Plan(context.Background(), input)
			if err != nil {
				t.Fatal(err)
			}
			claimed, err := hardware.New(nil).Plan(context.Background(), input)
			if err != nil {
				t.Fatal(err)
			}
			for index := range hosts.Definitions {
				hosts.Definitions[index].Family = substrate.HostFamily
			}
			apply, err := reconciliation.NewPlan(reconciliation.Apply, append(append(hosts.Definitions, machines.Definitions...), claimed.Definitions...))
			if err != nil {
				t.Fatal(err)
			}
			block, _ := apply.Block("machine-rhel-01")
			want := []string{"substrate-host-lab-libvirt"}
			if len(test.want) == 2 {
				want = append(want, "substrate-host-lab-storage")
			}
			if !slices.Equal(block.Dependencies, want) {
				t.Fatalf("machine dependencies = %v, want %v", block.Dependencies, want)
			}
			removal, err := apply.Inverse()
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range want {
				if host, _ := removal.Block(id); !slices.Equal(host.Dependencies, []string{"machine-rhel-01"}) {
					t.Fatalf("removal of %s waits for %v", id, host.Dependencies)
				}
			}
		})
	}
}

// The disks a destroy deletes may hold an installed operating system, so the
// removal is acknowledged before the plan registers. An apply creates them and
// consumes nothing.
func TestOnlyTheMachineDestroyConsumesDataLoss(t *testing.T) {
	apply, _ := NewMachine(nil).Plan(context.Background(), planInput(reconciliation.Apply))
	destroy, _ := NewMachine(nil).Plan(context.Background(), planInput(reconciliation.Destroy))
	if len(apply.Definitions[0].Consumes) != 0 {
		t.Fatalf("apply consumes %v", apply.Definitions[0].Consumes)
	}
	removal, err := NewMachine(nil).Removal(context.Background(), reconciliation.Block{BlockDefinition: apply.Definitions[0]})
	if err != nil || len(destroy.Definitions[0].Consumes) != 0 || !slices.Equal(reconciliation.ConsumedBy(removal.Effects), []string{reconciliation.AuthorizationDataLoss}) {
		t.Fatalf("destroy consumes %v, its removal's effects %+v (%v)", destroy.Definitions[0].Consumes, removal.Effects, err)
	}
}

// Both plans must reach the runner with the frozen request, its digest and no
// secret value: bound material is named, never carried.
func TestEveryInvocationCarriesTheFrozenRequestAndNoMaterial(t *testing.T) {
	requests, _ := MachineRequests(labCatalog(), "controller", testContext)
	canonical, err := requests[0].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: machineEvidence(requests[0], "digest")}}
	execution := lifecycle.Execution{
		Block:    reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "machine-rhel-01", Request: canonical}, RequestDigest: "digest"},
		Material: map[string]secrets.Material{"lab-bmc-credentials": secrets.NewMaterial(nil)},
	}
	if _, err := NewMachine(runner).Apply(context.Background(), execution); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(runner.requests) != 1 {
		t.Fatalf("invocations = %d", len(runner.requests))
	}
	invocation := runner.requests[0]
	if invocation.Implementation != MachineImplementation || invocation.Operation != "apply" || invocation.Digest != "digest" {
		t.Fatalf("invocation = %+v", invocation)
	}
	names := []string{}
	for _, file := range invocation.Materials {
		names = append(names, file.Name)
		if file.Secret != "lab-bmc-credentials" && file.Secret != "lab-bmc-tls" {
			t.Fatalf("material file %q names %q", file.Name, file.Secret)
		}
	}
	if !slices.Equal(names, []string{"bmc-user", "bmc-password", "bmc-certificate", "bmc-private-key"}) {
		t.Fatalf("material files = %v", names)
	}
}

func TestControllerReadsAndRemovalReceiveNoServingPrivateKey(t *testing.T) {
	request := machineRequest(t)
	for _, operation := range []string{"observe", "destroy"} {
		runner := &fakeRunner{}
		_, err := NewMachine(runner).runMachine(context.Background(), lifecycle.Execution{}, operation, request, false)
		if err != nil {
			t.Fatal(err)
		}
		certificate := lifecycle.MaterialFile{Name: "bmc-certificate", Part: secrets.CertificatePart,
			Secret: "lab-bmc-tls", Variable: "controllerCertificate"}
		if !slices.Contains(runner.requests[0].Materials, certificate) {
			t.Fatalf("%s omitted the controller's TLS anchor", operation)
		}
		for _, file := range runner.requests[0].Materials {
			if file.Secret == "lab-bmc-tls" && file.Part != secrets.CertificatePart {
				t.Fatalf("%s received the serving key: %+v", operation, file)
			}
		}
	}
}

func definitionForTest(request MachineRequest) *MachineDefinition {
	tpm := DefinitionName("")
	if request.TPM {
		tpm = "tpm-crb"
	}
	interfaces := make([]DefinitionInterface, 0, len(request.Interfaces))
	for _, nic := range request.Interfaces {
		entry := DefinitionInterface{MAC: DefinitionMAC(nic.MACAddress), Type: "network", Network: DefinitionName(nic.Network)}
		if nic.Network == "" {
			entry.Type = "bridge"
			entry.Bridge = DefinitionName(nic.Bridge)
		}
		interfaces = append(interfaces, entry)
	}
	return &MachineDefinition{
		VCPU: uint32(request.VCPU), CurrentVCPU: uint32(request.VCPU), MemoryBytes: uint64(request.MemoryMiB) * 1048576, CurrentMemoryBytes: uint64(request.MemoryMiB) * 1048576,
		TPM: &tpm, BootOrder: []BootDevice{"hd", "cdrom"}, DeviceBootOrder: []DeviceBoot{}, Interfaces: interfaces,
	}
}

// machineEvidence is what a correct adapter returns for the frozen request.
func machineEvidence(request MachineRequest, digest string) json.RawMessage {
	disks := make([]DiskEvidence, 0, len(request.Disks))
	for _, disk := range request.Disks {
		disks = append(disks, DiskEvidence{Name: disk.Name, Present: true, SizeGiB: disk.SizeGiB})
	}
	data, _ := json.Marshal(MachineEvidence{
		Answered: true, Controller: request.Controller.Image, Definition: definitionForTest(request), Disks: disks, Domain: request.Domain, Listener: observed(true),
		Owned: true, Postcondition: true, Power: "Off", Request: digest, System: request.UUID, Unit: "active",
	})
	return data
}

func hostEvidence(request HostRequest, digest string) json.RawMessage {
	networks := make([]NetworkEvidence, 0, len(request.Networks))
	for _, network := range request.Networks {
		entry := NetworkEvidence{Bridge: true, Managed: network.Managed, Name: network.Name}
		if network.Managed {
			entry.Answered, entry.Autostart, entry.Definition, entry.Owned, entry.State = true, true, true, true, "active"
		}
		networks = append(networks, entry)
	}
	services := make([]ServiceEvidence, 0, len(request.Services))
	for _, service := range request.Services {
		services = append(services, ServiceEvidence{Enabled: true, Name: service, State: "active"})
	}
	ready := FirewallReadyEvidence{Name: request.FirewallReadyUnit, Answered: true}
	if request.firewallReadyWanted() {
		ready.Present, ready.Owned, ready.Enabled, ready.Ready, ready.State = true, true, true, true, "active"
	}
	connections := []ConnectionEvidence{}
	for _, connection := range request.connections() {
		connections = append(connections, ConnectionEvidence{Active: true, Answered: true, Definition: true, Device: connection.device, Drift: []string{},
			Name: connection.name, ObservedDevice: connection.device, ObservedParent: connection.parent, ObservedVLAN: connection.vlan,
			Owned: true, Present: true, Role: connection.role, Zone: legZone})
	}
	refusal := VLANRefusalEvidence{Name: request.VLANRefusalUnit, Answered: true}
	if len(request.RefusedPrefixes) != 0 {
		refusal.Present, refusal.Owned, refusal.Enabled, refusal.State, refusal.Routes = true, true, true, "active", request.RefusedPrefixes
	}
	routing := RoutingEvidence{Answered: true, Name: request.RoutingUnit}
	if request.Routing != nil {
		routing = RoutingEvidence{Answered: true, Enabled: true, Forwarding: request.Routing.Forwarding, Loaded: true, Name: request.RoutingUnit, Owned: true,
			Present: true, State: "active", Table: RoutingTable(request.RoutingUnit)}
	}
	data, _ := json.Marshal(HostEvidence{
		CarrierPolicy: CarrierPolicyEvidence{Answered: true, Definition: true, Name: carrierPolicyName(request), Present: len(request.Legs) > 0, Owned: len(request.Legs) > 0},
		Routing:       routing,
		Connections:   connections, ConnectionsAnswered: true, UnfrozenConnections: []string{}, FirewallReady: ready, VLANRefusal: refusal, Directory: observed(true), Hypervisor: true, NetworkManager: len(connections) != 0,
		Networks: networks, Pool: "active", PoolAnswered: true, PoolAutostart: true, PoolOwned: true, Postcondition: true, Request: digest, Services: services, URI: true,
	})
	return data
}

func TestApplyAcceptsOnlyEvidenceThatProvesTheFrozenRequest(t *testing.T) {
	requests, _ := HostRequests(labCatalog(), "controller", testContext)
	canonical, _ := requests[0].Canonical()
	execution := lifecycle.Execution{Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "substrate-host-lab-libvirt", Request: canonical},
		RequestDigest:   "digest",
	}}
	complete := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: hostEvidence(requests[0], "digest")}}
	result, err := NewHost(complete).Apply(context.Background(), execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("apply = %+v (%v)", result, err)
	}
	for name, runner := range map[string]*fakeRunner{
		"another request": {result: lifecycle.RunResult{Outcome: "changed", Evidence: hostEvidence(requests[0], "other")}},
		"no outcome":      {result: lifecycle.RunResult{Outcome: "", Evidence: hostEvidence(requests[0], "digest")}},
		"no evidence":     {result: lifecycle.RunResult{Outcome: "changed"}},
		"adapter failed":  {err: errors.New("unreachable")},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := NewHost(runner).Apply(context.Background(), execution)
			if err == nil || result.Outcome != reconciliation.OutcomeUnknown {
				t.Fatalf("result = %+v (%v)", result, err)
			}
		})
	}
}

// An observation proves what it reads and nothing more: a failed observation is
// unknown without an error, because it is read-only either way.
func TestObservationMapsEvidenceToTheEffectItProves(t *testing.T) {
	requests, _ := MachineRequests(labCatalog(), "controller", testContext)
	canonical, _ := requests[0].Canonical()
	execution := lifecycle.Execution{Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "machine-rhel-01", Request: canonical},
		RequestDigest:   "digest",
	}}
	absent, _ := json.Marshal(MachineEvidence{Absent: true, Answered: true, Listener: observed(false), Postcondition: true, Request: "digest"})
	partial, _ := json.Marshal(MachineEvidence{Domain: requests[0].Domain, Owned: true, Postcondition: true, Request: "digest"})
	for name, test := range map[string]struct {
		runner *fakeRunner
		want   reconciliation.EffectState
	}{
		"complete": {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: machineEvidence(requests[0], "digest")}}, reconciliation.EffectCompleted},
		"absent":   {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: absent}}, reconciliation.EffectNoEffect},
		"partial":  {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: partial}}, reconciliation.EffectUnknown},
		"failed":   {&fakeRunner{err: errors.New("unreachable")}, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			observation, err := NewMachine(test.runner).Observe(context.Background(), execution)
			if len(test.runner.requests) != 1 || test.runner.requests[0].MaterialValues["inspectDefinition"] != "true" {
				t.Fatal("apply observation did not request persistent definition evidence")
			}
			if !errors.Is(err, test.runner.err) || observation.Effect != test.want {
				t.Fatalf("observation = %+v (%v)", observation, err)
			}
		})
	}
	hosts, _ := HostRequests(labCatalog(), "controller", testContext)
	hostCanonical, _ := hosts[0].Canonical()
	host := lifecycle.Execution{Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "substrate-host-lab-libvirt", Request: hostCanonical},
		RequestDigest:   "digest",
	}}
	for name, test := range map[string]struct {
		evidence HostEvidence
		want     reconciliation.EffectState
	}{
		"host absent":         {HostEvidence{CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "digest", URI: true}, reconciliation.EffectNoEffect},
		"host directory only": {HostEvidence{Directory: observed(true), Hypervisor: true, PoolAnswered: true, Request: "digest", URI: true}, reconciliation.EffectPartial},
		"host silent":         {HostEvidence{Directory: observed(false), Hypervisor: true, Request: "digest"}, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, test.evidence)}}
			observation, err := NewHost(runner).Observe(context.Background(), host)
			if err != nil || observation.Effect != test.want {
				t.Fatalf("observation = %+v (%v), want %s", observation, err, test.want)
			}
		})
	}
}

// A removal's resolution reads the same observation for what the removal
// proves, so a host or machine still realized is a removal that had no effect
// rather than one that completed, and its absence, proved through a
// hypervisor that answered, is the removal's completion. A hypervisor that did
// not answer proves neither, so it stays unknown.
func TestARemovalObservationReadsWhatTheRemovalProves(t *testing.T) {
	hosts, _ := HostRequests(labCatalog(), "controller", testContext)
	machines, _ := MachineRequests(labCatalog(), "controller", testContext)
	hostCanonical, _ := hosts[0].Canonical()
	machineCanonical, _ := machines[0].Canonical()
	block := func(id string, canonical []byte) lifecycle.Execution {
		return lifecycle.Execution{Block: reconciliation.Block{
			BlockDefinition: reconciliation.BlockDefinition{ID: id, Request: canonical}, RequestDigest: "digest",
		}}
	}
	encode := func(evidence any) json.RawMessage {
		data, err := json.Marshal(evidence)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, target := range []struct {
		name      string
		execution lifecycle.Execution
		observe   func(Runner) func(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
		absent    json.RawMessage
		present   json.RawMessage
		partial   json.RawMessage
		silent    json.RawMessage
		foreign   json.RawMessage
	}{
		{
			name: "host", execution: block("substrate-host-lab-libvirt", hostCanonical),
			observe: func(runner Runner) func(context.Context, lifecycle.Execution) (lifecycle.Observation, error) {
				return NewHost(runner).ObserveRemoval
			},
			absent:  encode(HostEvidence{CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "digest", URI: true}),
			present: hostEvidence(hosts[0], "digest"),
			partial: encode(HostEvidence{Pool: "active", PoolAnswered: true, PoolOwned: true, Request: "digest", URI: true}),
			silent:  encode(HostEvidence{Directory: observed(false), Hypervisor: true, Request: "digest"}),
			foreign: encode(HostEvidence{CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "other", URI: true}),
		},
		{
			name: "machine", execution: block("machine-rhel-01", machineCanonical),
			observe: func(runner Runner) func(context.Context, lifecycle.Execution) (lifecycle.Observation, error) {
				return NewMachine(runner).ObserveRemoval
			},
			absent:  encode(MachineEvidence{Absent: true, Answered: true, Listener: observed(false), Postcondition: true, Request: "digest"}),
			present: machineEvidence(machines[0], "digest"),
			partial: encode(MachineEvidence{Domain: machines[0].Domain, Owned: true, Request: "digest"}),
			silent:  encode(MachineEvidence{Listener: observed(false), Power: "Off", Request: "digest"}),
			foreign: encode(MachineEvidence{Absent: true, Answered: true, Listener: observed(false), Postcondition: true, Request: "other"}),
		},
	} {
		for name, test := range map[string]struct {
			runner *fakeRunner
			want   reconciliation.EffectState
		}{
			"absent":          {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: target.absent}}, reconciliation.EffectCompleted},
			"present":         {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: target.present}}, reconciliation.EffectNoEffect},
			"partial":         {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: target.partial}}, reconciliation.EffectPartial},
			"silent":          {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: target.silent}}, reconciliation.EffectUnknown},
			"another request": {&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: target.foreign}}, reconciliation.EffectUnknown},
			"failed":          {&fakeRunner{err: errors.New("unreachable")}, reconciliation.EffectUnknown},
		} {
			t.Run(target.name+"/"+name, func(t *testing.T) {
				observation, err := target.observe(test.runner)(context.Background(), target.execution)
				if !errors.Is(err, test.runner.err) || observation.Effect != test.want {
					t.Fatalf("removal observation = %+v (%v), want %s", observation, err, test.want)
				}
				if len(test.runner.requests) != 1 || test.runner.requests[0].Operation != "observe" {
					t.Fatalf("adapter invocation = %+v", test.runner.requests)
				}
			})
		}
	}
}

// A host removal takes back the owned networks, the pool and its directory and
// nothing else, so a host that still holds all of them, active, is a removal
// that had no effect however far it has drifted from what its apply proves: a
// network running another definition, a driver daemon disabled or stopped, the
// closure or a bridge gone. The apply's resolution still reads the same
// evidence as partial, because the apply converges it. A network or the pool
// stopped may be the removal's own first effect, so it reads partial, and a
// same-named network without this context's ownership stays unknown. The pool
// directory gone is part of what the removal takes back, so it reads partial
// too, although the adapter's postcondition, the apply's, leaves it out and
// the apply reads the same evidence as complete. Each row carries the
// postcondition the adapter publishes for its damage.
func TestAHostRemovalReadsWhatItTakesBackNotWhatTheApplyProves(t *testing.T) {
	hosts, _ := HostRequests(labCatalog(), "controller", testContext)
	canonical, _ := hosts[0].Canonical()
	execution := lifecycle.Execution{Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "substrate-host-lab-libvirt", Request: canonical},
		RequestDigest:   "digest",
	}}
	for name, test := range map[string]struct {
		damage  func(*HostEvidence)
		removal reconciliation.EffectState
		apply   reconciliation.EffectState
	}{
		"network drifted":   {func(e *HostEvidence) { e.Networks[0].Definition = false }, reconciliation.EffectNoEffect, reconciliation.EffectPartial},
		"daemon disabled":   {func(e *HostEvidence) { e.Services[0].Enabled = false }, reconciliation.EffectNoEffect, reconciliation.EffectPartial},
		"daemon stopped":    {func(e *HostEvidence) { e.Services[0].State = "inactive" }, reconciliation.EffectNoEffect, reconciliation.EffectPartial},
		"closure missing":   {func(e *HostEvidence) { e.Hypervisor = false }, reconciliation.EffectNoEffect, reconciliation.EffectPartial},
		"bridge missing":    {func(e *HostEvidence) { e.Networks[0].Bridge = false }, reconciliation.EffectNoEffect, reconciliation.EffectPartial},
		"network stopped":   {func(e *HostEvidence) { e.Networks[0].State, e.Networks[0].Bridge = "inactive", false }, reconciliation.EffectPartial, reconciliation.EffectPartial},
		"network undefined": {func(e *HostEvidence) { e.Networks[0].State, e.Networks[0].Owned = "", false }, reconciliation.EffectPartial, reconciliation.EffectPartial},
		"pool stopped":      {func(e *HostEvidence) { e.Pool = "inactive" }, reconciliation.EffectPartial, reconciliation.EffectPartial},
		"directory gone":    {func(e *HostEvidence) { e.Directory = observed(false) }, reconciliation.EffectPartial, reconciliation.EffectCompleted},
		"network foreign":   {func(e *HostEvidence) { e.Networks[0].Owned = false }, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			var evidence HostEvidence
			if err := json.Unmarshal(hostEvidence(hosts[0], "digest"), &evidence); err != nil {
				t.Fatal(err)
			}
			test.damage(&evidence)
			evidence.Postcondition = publishedPostcondition(evidence)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, evidence)}}
			for verb, resolution := range map[string]struct {
				observe func(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
				want    reconciliation.EffectState
			}{
				"destroy": {NewHost(runner).ObserveRemoval, test.removal},
				"apply":   {NewHost(runner).Observe, test.apply},
			} {
				observation, err := resolution.observe(context.Background(), execution)
				if err != nil || observation.Effect != resolution.want {
					t.Fatalf("the %s resolution read %s (%v), want %s", verb, observation.Effect, err, resolution.want)
				}
				if verb == "apply" && name == "network stopped" {
					want := "managed libvirt network " + evidence.Networks[0].Name + " is not active"
					if observation.Shortfall != want {
						t.Fatalf("the inactive network's shortfall = %q, want %q", observation.Shortfall, want)
					}
				}
				values := runner.requests[len(runner.requests)-1].MaterialValues
				if (values["removalObservation"] == "true") != (verb == "destroy") {
					t.Fatalf("the %s observation received values %+v", verb, values)
				}
			}
		})
	}
}

// publishedPostcondition is the postcondition the adapter's presence form
// carries, as presence() in
// ansible/collections/ansible_collections/bootwright/core/plugins/action/substrate_host_protocol.py
// computes it from an observation: the closure, the URI, the pool answered for
// active, set to autostart and targeting its frozen directory, every driver
// daemon active and enabled, and every declared bridge present with each
// managed network answered for, owned, active, set to autostart and carrying
// its frozen definition. The pool directory plays no part in it.
func publishedPostcondition(evidence HostEvidence) bool {
	complete := evidence.Hypervisor && evidence.URI && evidence.PoolAnswered && evidence.Pool == "active" &&
		evidence.PoolAutostart && evidence.PoolOwned
	for _, service := range evidence.Services {
		complete = complete && service.State == "active" && service.Enabled
	}
	for _, network := range evidence.Networks {
		realized := network.Answered && network.Owned && network.State == "active" && network.Autostart && network.Definition
		complete = complete && network.Bridge && (!network.Managed || realized)
	}
	return complete
}

// A machine removal takes back the controller unit and its container, the
// domain and its disks, so a machine that still holds all of them, its unit
// active, is a removal that had no effect however far it has drifted from what
// its apply proves: a controller on another image, an emulated BMC whose
// ComputerSystem reports no power state, a domain with another UUID, a disk at
// another size or nothing listening on the socket. The removal stops the unit
// first, so a unit that is not active may be its first effect and reads
// partial, as any part gone does; a hypervisor that did not answer never reads
// no effect, and a same-named domain without this context's ownership stays
// unknown. Each row carries the postcondition the adapter publishes for its
// damage.
func TestAMachineRemovalReadsWhatItTakesBackNotWhatTheApplyProves(t *testing.T) {
	machines, _ := MachineRequests(labCatalog(), "controller", testContext)
	canonical, _ := machines[0].Canonical()
	execution := lifecycle.Execution{Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "machine-rhel-01", Request: canonical},
		RequestDigest:   "digest",
	}}
	for name, test := range map[string]struct {
		damage func(*MachineEvidence)
		want   reconciliation.EffectState
	}{
		"image drifted":     {func(e *MachineEvidence) { e.Controller = "docker.io/other@sha256:0" }, reconciliation.EffectNoEffect},
		"bmc silent":        {func(e *MachineEvidence) { e.Power = "" }, reconciliation.EffectNoEffect},
		"another system":    {func(e *MachineEvidence) { e.System = "00000000-0000-0000-0000-000000000000" }, reconciliation.EffectNoEffect},
		"disk resized":      {func(e *MachineEvidence) { e.Disks[0].SizeGiB += 10 }, reconciliation.EffectNoEffect},
		"socket free":       {func(e *MachineEvidence) { e.Listener = observed(false) }, reconciliation.EffectNoEffect},
		"unit stopped":      {func(e *MachineEvidence) { e.Unit = "inactive" }, reconciliation.EffectPartial},
		"container gone":    {func(e *MachineEvidence) { e.Controller = "" }, reconciliation.EffectPartial},
		"unit gone":         {func(e *MachineEvidence) { e.Unit, e.Controller, e.Power = "", "", "" }, reconciliation.EffectPartial},
		"domain undefined":  {func(e *MachineEvidence) { e.Domain, e.Owned, e.System = "", false, "" }, reconciliation.EffectPartial},
		"disk deleted":      {func(e *MachineEvidence) { e.Disks[0].Present, e.Disks[0].SizeGiB = false, 0 }, reconciliation.EffectPartial},
		"hypervisor silent": {func(e *MachineEvidence) { e.Answered, e.Domain, e.Owned, e.System = false, "", false, "" }, reconciliation.EffectPartial},
		"domain foreign":    {func(e *MachineEvidence) { e.Owned = false }, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			var evidence MachineEvidence
			if err := json.Unmarshal(machineEvidence(machines[0], "digest"), &evidence); err != nil {
				t.Fatal(err)
			}
			test.damage(&evidence)
			evidence.Postcondition = publishedMachinePostcondition(evidence)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, evidence)}}
			observation, err := NewMachine(runner).ObserveRemoval(context.Background(), execution)
			if err != nil || observation.Effect != test.want {
				t.Fatalf("the removal's resolution read %s (%v), want %s", observation.Effect, err, test.want)
			}
		})
	}
}

// publishedMachinePostcondition is the postcondition the adapter's presence
// form carries, as presence() in
// ansible/collections/ansible_collections/bootwright/core/plugins/action/substrate_libvirt_machine_protocol.py
// computes it from an observation: the domain owned, its controller unit
// active, a controller image, a system and a power state reported, and at
// least one disk with every disk present. The image, the system and each
// disk's size are never compared with the frozen request there.
func publishedMachinePostcondition(evidence MachineEvidence) bool {
	complete := evidence.Domain != "" && evidence.Owned && evidence.Unit == "active" && evidence.Controller != "" &&
		evidence.System != "" && evidence.Power != "" && len(evidence.Disks) > 0
	for _, disk := range evidence.Disks {
		complete = complete && disk.Present
	}
	return complete
}

// silentDrivers is the absence form an adapter publishes over a host whose
// hypervisor answered while the driver that owns a managed network or the pool
// did not: each reports no state and no ownership, exactly as one that driver
// removed would, and only its answer tells the two apart.
func silentDrivers(request HostRequest, network, pool bool) HostEvidence {
	networks := make([]NetworkEvidence, 0, len(request.Networks))
	for _, entry := range request.Networks {
		networks = append(networks, NetworkEvidence{Answered: entry.Managed && !network, Bridge: true, Managed: entry.Managed, Name: entry.Name})
	}
	services := make([]ServiceEvidence, 0, len(request.Services))
	for _, service := range request.Services {
		services = append(services, ServiceEvidence{Enabled: true, Name: service, State: "inactive"})
	}
	return HostEvidence{
		CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Name: request.FirewallReadyUnit, Answered: true}, VLANRefusal: VLANRefusalEvidence{Name: request.VLANRefusalUnit, Answered: true}, Directory: observed(false), Hypervisor: true, Networks: networks, PoolAnswered: !pool,
		Postcondition: true, Request: "digest", Services: services, URI: true,
	}
}

// The URI answering proves only that the hypervisor driver did. A managed
// network and the pool each live in a driver of their own, and one that is
// silent reports them as one that removed them does, so neither a removal nor
// either resolution reads that silence as the network or pool gone.
func TestAHostItsDriversDidNotAnswerForProvesNoRemoval(t *testing.T) {
	hosts, _ := HostRequests(labCatalog(), "controller", testContext)
	canonical, _ := hosts[0].Canonical()
	execution := lifecycle.Execution{Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "substrate-host-lab-libvirt", Request: canonical},
		RequestDigest:   "digest",
	}}
	if err := ValidateHostAbsence(encode(t, silentDrivers(hosts[0], false, false)), "digest"); err != nil {
		t.Fatalf("the absence both drivers answered for was refused: %v", err)
	}
	for name, evidence := range map[string]HostEvidence{
		"network driver silent": silentDrivers(hosts[0], true, false),
		"storage driver silent": silentDrivers(hosts[0], false, true),
	} {
		t.Run(name, func(t *testing.T) {
			data := encode(t, evidence)
			if err := ValidateHostAbsence(data, "digest"); err == nil {
				t.Fatal("removal evidence a driver never answered for was accepted")
			}
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: data}}
			if result, err := NewHost(runner).Destroy(context.Background(), execution); err == nil {
				t.Fatalf("a removal a driver never answered for resolved %s", result.Outcome)
			}
			for verb, observe := range map[string]func(context.Context, lifecycle.Execution) (lifecycle.Observation, error){
				"apply": NewHost(runner).Observe, "destroy": NewHost(runner).ObserveRemoval,
			} {
				observation, err := observe(context.Background(), execution)
				if err != nil || observation.Effect != reconciliation.EffectUnknown {
					t.Fatalf("the %s resolution read %s (%v), want unknown", verb, observation.Effect, err)
				}
			}
		})
	}
}

func TestAnUnconfiguredCapabilityRefusesBeforeAnyEffect(t *testing.T) {
	execution := lifecycle.Execution{Block: reconciliation.Block{RequestDigest: "digest"}}
	if _, err := NewHost(nil).Apply(context.Background(), execution); err == nil {
		t.Fatal("an unconfigured provider host capability ran")
	}
	if _, err := NewMachine(nil).Apply(context.Background(), execution); err == nil {
		t.Fatal("an unconfigured machine capability ran")
	}
}

func TestUnsupportedReadsTheCompiledStateOrNothing(t *testing.T) {
	if unsupported := NewHost(nil).Unsupported(nil); unsupported != nil {
		t.Fatalf("unsupported without state = %v", unsupported)
	}
	catalog := labCatalog()
	if unsupported := NewHost(nil).Unsupported(compilation.NewState(catalog, catalog, nil)); len(unsupported) != 0 {
		t.Fatalf("the lab graph reported %v", unsupported)
	}
}

// Removing a machine takes its memory and disks out from under whatever is
// using them, so only a domain the hypervisor reports shut off admits removal.
// A paused or suspended domain still holds both. A hypervisor that did not
// answer reports no domain either, so then only the controller's power state
// decides, whatever the domain fields say.
func TestMachineQuiescenceAdmitsOnlyAShutOffDomain(t *testing.T) {
	requests, _ := MachineRequests(labCatalog(), "controller", testContext)
	request := requests[0]
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	probe := lifecycle.Probe{Context: "lab-b", Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "machine-rhel-01", Request: canonical},
		RequestDigest:   "digest",
	}}
	for name, tc := range map[string]struct {
		evidence MachineEvidence
		want     string
	}{
		"shut off":                    {MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain, State: "shut off"}, lifecycle.Quiescent},
		"never defined":               {MachineEvidence{Request: "digest", Answered: true}, lifecycle.Quiescent},
		"controller off":              {MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain, Power: "Off"}, lifecycle.Quiescent},
		"running":                     {MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain, State: "running"}, lifecycle.Live},
		"paused":                      {MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain, State: "paused"}, lifecycle.Live},
		"suspended":                   {MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain, State: "pmsuspended"}, lifecycle.Live},
		"controller on":               {MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain, Power: "On"}, lifecycle.Live},
		"nothing readable":            {MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain}, lifecycle.Unproved},
		"silent, off":                 {MachineEvidence{Request: "digest", Power: "Off"}, lifecycle.Quiescent},
		"silent, on":                  {MachineEvidence{Request: "digest", Power: "On"}, lifecycle.Live},
		"silent, unknown":             {MachineEvidence{Request: "digest"}, lifecycle.Unproved},
		"controller silent, shut off": {MachineEvidence{Request: "digest", Domain: request.Domain, Owned: true, State: "shut off", Power: "On"}, lifecycle.Quiescent},
		"controller silent, running":  {MachineEvidence{Request: "digest", Domain: request.Domain, Owned: true, State: "running"}, lifecycle.Live},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, tc.evidence)}}
			state, err := NewMachine(runner).Quiescent(context.Background(), probe)
			if len(runner.requests) != 1 || runner.requests[0].MaterialValues["inspectDefinition"] != "" {
				t.Fatal("quiescence asked for a persistent definition")
			}
			if err != nil || state.State != tc.want {
				t.Fatalf("quiescence = %+v (%v), want %s", state, err, tc.want)
			}
			if tc.want == lifecycle.Quiescent {
				return
			}
			if state.Stop != "bootwright machine stop --context lab-b --name "+request.Identity.Object {
				t.Fatalf("a machine that is not idle did not name the command that stops it: %q", state.Stop)
			}
			if name == "silent, unknown" && (state.Remedy != "restore libvirt, systemd and podman on the provider host" ||
				!strings.Contains(state.Reason, "systemd and podman")) {
				t.Fatalf("a machine nothing answered for names %+v", state)
			}
		})
	}
	runner := &fakeRunner{err: errors.New("unreachable")}
	state, err := NewMachine(runner).Quiescent(context.Background(), probe)
	if err != nil || state.State != lifecycle.Unproved {
		t.Fatalf("an unreachable host = %+v (%v), want unproved", state, err)
	}
}

func hostProbe(t *testing.T) lifecycle.Probe {
	t.Helper()
	requests, err := HostRequests(labCatalog(), "controller", testContext)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := requests[0].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.Probe{Context: "lab-b", Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "provider-host", Request: canonical},
		RequestDigest:   "digest",
	}}
}

func hostQuiescence(t *testing.T, guests HostGuests) (lifecycle.Quiescence, *fakeRunner) {
	t.Helper()
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, guests)}}
	state, err := NewHost(runner).Quiescent(context.Background(), hostProbe(t))
	if err != nil {
		t.Fatalf("provider host quiescence failed: %v", err)
	}
	return state, runner
}

// The provider host probes its networks and trunks once, read-only and
// unrecorded, for a domain this context does not own; its own Machines are
// left out of the probe form, since each is probed itself.
func TestTheProviderHostProbeExcludesThisContextsMachines(t *testing.T) {
	state, runner := hostQuiescence(t, HostGuests{Request: "digest",
		NetworkGuests: []GuestListing{{Name: "lab", GuestsAnswered: true}}, Trunks: []GuestListing{{Name: "trunk", GuestsAnswered: true}}})
	if state.State != lifecycle.Quiescent || state.Reason != "no other domain is plugged into its networks or trunks" {
		t.Fatalf("a host carrying only its own Machines = %+v", state)
	}
	if len(runner.requests) != 1 || runner.requests[0].Operation != "observe" || !runner.requests[0].ReadOnly || !runner.requests[0].Unrecorded ||
		runner.requests[0].MaterialValues["quiescence"] != "true" {
		t.Fatalf("the probe ran %+v", runner.requests)
	}
	for kind, guests := range map[string]HostGuests{
		"network": {Request: "digest", NetworkGuests: []GuestListing{{Name: "lab", GuestsAnswered: true, Foreign: []string{"other-vm"}}}},
		"trunk":   {Request: "digest", Trunks: []GuestListing{{Name: "trunk", GuestsAnswered: true, Foreign: []string{"other-vm"}}}},
	} {
		state, _ := hostQuiescence(t, guests)
		if state.State != lifecycle.Live || state.Stop != "" || !strings.Contains(state.Reason, kind+" ") || !strings.Contains(state.Reason, "carries domain other-vm") ||
			!strings.Contains(state.Remedy, "stop domain other-vm or detach it from "+kind) {
			t.Fatalf("a foreign domain on a %s = %+v", kind, state)
		}
	}
}

// The probe names the Machines this removal removes, so only their domains
// are left out; a leaked Machine's domain reads in use, and a listing with
// more foreign domains than it carries says so.
func TestTheProviderHostProbeExcludesOnlyTheRemovedMachines(t *testing.T) {
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, HostGuests{Request: "digest",
		NetworkGuests: []GuestListing{{Name: "lab", GuestsAnswered: true, Foreign: []string{"Machine leaked"}}}})}}
	probe := hostProbe(t)
	probe.Machines = []string{"node-1", "node-2"}
	state, err := NewHost(runner).Quiescent(context.Background(), probe)
	if err != nil || runner.requests[0].MaterialValues["machines"] != "node-1,node-2" {
		t.Fatalf("the probe ran %+v (%v)", runner.requests, err)
	}
	if state.State != lifecycle.Live || state.Reason != "network lab carries the domain of Machine leaked, which this removal does not remove" {
		t.Fatalf("a leaked Machine's domain = %+v", state)
	}
	state, _ = hostQuiescence(t, HostGuests{Request: "digest", NetworkGuests: []GuestListing{{Name: "lab", GuestsAnswered: true, More: true, Foreign: []string{"vm-000"}}}})
	if state.State != lifecycle.Live || state.Reason != "network lab carries more domains than the probe lists, among them domain vm-000" {
		t.Fatalf("a crowded network = %+v", state)
	}
}

func TestTheProviderHostProbeNamesAnUnansweredListingUnproved(t *testing.T) {
	state, _ := hostQuiescence(t, HostGuests{Request: "digest", NetworkGuests: []GuestListing{{Name: "lab", GuestsAnswered: false}}})
	if state.State != lifecycle.Unproved || !state.Unanswered {
		t.Fatalf("an unanswered listing = %+v", state)
	}
	for name, runner := range map[string]*fakeRunner{
		"runner failure":    {err: errors.New("unreachable")},
		"another request":   {result: lifecycle.RunResult{Evidence: encode(t, HostGuests{Request: "other"})}},
		"the evidence form": {result: lifecycle.RunResult{Evidence: json.RawMessage(`{"request":"digest","postcondition":false,"uri":true}`)}},
	} {
		state, err := NewHost(runner).Quiescent(context.Background(), hostProbe(t))
		if err != nil || state.State != lifecycle.Unproved || state.Unanswered {
			t.Fatalf("%s = %+v (%v), want unproved", name, state, err)
		}
	}
}

func TestStartPowerRequiresAPositiveDomainInventoryOrAnIdentifiedStoppedDomain(t *testing.T) {
	requests, err := MachineRequests(labCatalog(), "controller", testContext)
	if err != nil {
		t.Fatal(err)
	}
	request := requests[0]
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	probe := lifecycle.Probe{Context: "lab", Block: reconciliation.Block{
		BlockDefinition: reconciliation.BlockDefinition{ID: "machine-node", Request: canonical}, RequestDigest: "digest",
	}}
	off := MachineEvidence{Request: "digest", Answered: true, Domain: request.Domain, Owned: true, System: request.UUID, State: domainOff}
	for _, tc := range []struct {
		name   string
		change func(*MachineEvidence)
		state  string
	}{
		{"off", func(e *MachineEvidence) {}, lifecycle.Quiescent},
		{"running", func(e *MachineEvidence) { e.State = "running" }, lifecycle.Live},
		{"foreign", func(e *MachineEvidence) { e.Owned = false }, lifecycle.Unproved},
		{"unanswered", func(e *MachineEvidence) { e.Answered = false; e.Power = "Off" }, lifecycle.Unproved},
		{"absent", func(e *MachineEvidence) { *e = MachineEvidence{Request: "digest", Answered: true, Absent: true} }, lifecycle.Quiescent},
		{"unreported", func(e *MachineEvidence) { *e = MachineEvidence{Request: "digest", Answered: true} }, lifecycle.Unproved},
		{"idle host", func(e *MachineEvidence) { *e = MachineEvidence{Request: "digest", Answered: true, HostIdle: true} }, lifecycle.Quiescent},
		{"idle host unanswered", func(e *MachineEvidence) { *e = MachineEvidence{Request: "digest", HostIdle: true} }, lifecycle.Unproved},
		{"idle host naming a domain", func(e *MachineEvidence) { e.HostIdle = true }, lifecycle.Unproved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := off
			tc.change(&evidence)
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encode(t, evidence)}}
			state, err := NewMachine(runner).StartPower(context.Background(), probe)
			if err != nil || state.State != tc.state || len(runner.requests) != 1 {
				t.Fatalf("start power = %+v, %v", state, err)
			}
			run := runner.requests[0]
			if !run.ReadOnly || !run.Unrecorded || run.MaterialValues["startPower"] != "true" || len(run.Materials) != len(lifecycle.Materials(request.Placement)) {
				t.Fatal("admission opened more than read-only access to the hypervisor")
			}
		})
	}
}

type evidenceValidator interface {
	Apply(context.Context, lifecycle.Execution) (lifecycle.Result, error)
	Destroy(context.Context, lifecycle.Execution) (lifecycle.Result, error)
	Observe(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
	ObserveRemoval(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
	ValidateEvidence(reconciliation.Block, reconciliation.Verb, json.RawMessage) error
}

func TestTheHostAndMachineValidateTheirOwnEvidence(t *testing.T) {
	hosts, _ := HostRequests(labCatalog(), "controller", testContext)
	machines, _ := MachineRequests(labCatalog(), "controller", testContext)
	hostCanonical, _ := hosts[0].Canonical()
	machineCanonical, _ := machines[0].Canonical()
	block := func(id string, canonical []byte) reconciliation.Block {
		return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Request: canonical}, RequestDigest: "digest"}
	}
	for _, target := range []struct {
		name            string
		block           reconciliation.Block
		capability      func(Runner) evidenceValidator
		present, absent json.RawMessage
		other           json.RawMessage
	}{
		{
			name: "host", block: block("substrate-host-lab-libvirt", hostCanonical),
			capability: func(runner Runner) evidenceValidator { return NewHost(runner) },
			present:    hostEvidence(hosts[0], "digest"),
			absent:     encode(t, HostEvidence{CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "digest", URI: true}),
			other:      hostEvidence(hosts[0], "other"),
		},
		{
			name: "machine", block: block("machine-rhel-01", machineCanonical),
			capability: func(runner Runner) evidenceValidator { return NewMachine(runner) },
			present:    machineEvidence(machines[0], "digest"),
			absent:     encode(t, MachineEvidence{Absent: true, Answered: true, Listener: observed(false), Postcondition: true, Request: "digest"}),
			other:      machineEvidence(machines[0], "other"),
		},
	} {
		t.Run(target.name, func(t *testing.T) {
			execution := lifecycle.Execution{Block: target.block}
			present := target.capability(&fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: target.present}})
			absent := target.capability(&fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: target.absent}})
			applied, err := present.Apply(context.Background(), execution)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := present.Observe(context.Background(), execution)
			if err != nil || observed.Effect != reconciliation.EffectCompleted {
				t.Fatalf("observation %+v (%v)", observed, err)
			}
			destroyed, err := absent.Destroy(context.Background(), execution)
			if err != nil {
				t.Fatal(err)
			}
			removed, err := absent.ObserveRemoval(context.Background(), execution)
			if err != nil || removed.Effect != reconciliation.EffectCompleted {
				t.Fatalf("removal observation %+v (%v)", removed, err)
			}
			validator := target.capability(nil)
			for name, c := range map[string]struct {
				verb reconciliation.Verb
				data json.RawMessage
			}{
				"apply": {reconciliation.Apply, applied.Evidence}, "observe": {reconciliation.Apply, observed.Evidence},
				"destroy": {reconciliation.Destroy, destroyed.Evidence}, "observe removal": {reconciliation.Destroy, removed.Evidence},
			} {
				if err := validator.ValidateEvidence(target.block, c.verb, c.data); err != nil {
					t.Fatalf("own %s evidence refused: %v", name, err)
				}
			}
			own := target.present
			for name, c := range map[string]struct {
				verb reconciliation.Verb
				data json.RawMessage
			}{
				"undecodable":        {reconciliation.Apply, json.RawMessage("[")},
				"unknown member":     {reconciliation.Apply, append(own[:len(own)-1:len(own)-1], `,"extra":1}`...)},
				"another request":    {reconciliation.Apply, target.other},
				"a removal applied":  {reconciliation.Apply, target.absent},
				"a presence removed": {reconciliation.Destroy, target.present},
				"nil apply":          {reconciliation.Apply, nil},
				"nil destroy":        {reconciliation.Destroy, nil},
			} {
				if validator.ValidateEvidence(target.block, c.verb, c.data) == nil {
					t.Fatalf("%s evidence accepted", name)
				}
			}
		})
	}
}
