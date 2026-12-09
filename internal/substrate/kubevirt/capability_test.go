package kubevirt

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

func TestNamesStayWithinTheMigrationLimitAndDeriveFromContextAndMachine(t *testing.T) {
	long := strings.Repeat("a", 37) + "-" + strings.Repeat("b", 25)
	for _, machine := range []string{"master-0", long, strings.Repeat("c", 63)} {
		vm := substrate.KubeVirtName(testContext, machine)
		if len(vm) > substrate.MaxKubeVirtName || len(vm+"-media") > 63 || strings.HasSuffix(vm[:len(vm)-9], "-") {
			t.Fatalf("%q derives %q, past the migration or DataVolume limit or ending in a dash before its digits", machine, vm)
		}
		if vm != substrate.KubeVirtName(testContext, machine) || vm == substrate.KubeVirtName("other", machine) {
			t.Fatalf("%q: the name is not deterministic per context and Machine", machine)
		}
	}
	if got := substrate.KubeVirtName(testContext, long); !strings.HasPrefix(got, strings.Repeat("a", 37)+"-") || len(got) != 46 {
		t.Fatalf("a 38-byte cut ending in a dash is trimmed: %q", got)
	}
	// The collection's derivation (kubevirt_machine.name) is held to this value.
	if got := substrate.KubeVirtName("lab", "master-0"); got != "master-0-"+kubevirtNameDigits {
		t.Fatalf("KubeVirtName(lab, master-0) = %q", got)
	}
}

const kubevirtNameDigits = "538954ed"

func TestTheMachineRequestPinsDerivedMACsAndResolvesEachNetwork(t *testing.T) {
	request := machineRequest(t)
	vm := substrate.KubeVirtName(testContext, "master-0")
	if request.Name != vm || request.RootVolume != vm+"-root" || request.MediaVolume != vm+"-media" || request.Namespace != "guests" ||
		request.StorageClass != "guest-block" || request.CPU != 8 || request.MemoryMiB != 16384 || request.DiskGiB != 120 || request.TPM != nil {
		t.Fatalf("request = %+v", request)
	}
	want := []Interface{
		{MACAddress: substrate.InterfaceMAC(testContext, "master-0", "enp1s0"), Name: "enp1s0", Network: "guest-l2"},
		{MACAddress: substrate.InterfaceMAC(testContext, "master-0", "enp2s0"), Name: "enp2s0", Network: "storage-net"},
	}
	if !slices.Equal(request.Interfaces, want) || !strings.HasPrefix(want[0].MACAddress, "52:54:00:") {
		t.Fatalf("interfaces = %+v, want %+v", request.Interfaces, want)
	}
	persistent, err := MachineRequests(labCatalog(provider(field("tpm", api.MapValue()))), "controller", testContext)
	if err != nil || persistent[0].TPM == nil || !persistent[0].TPM.Persistent {
		t.Fatalf("a declared tpm renders persistent by default: %+v, %v", persistent, err)
	}
	transient, err := MachineRequests(labCatalog(provider(field("tpm", api.MapValue(field("persistent", api.BoolValue(false)))))), "controller", testContext)
	if err != nil || transient[0].TPM == nil || transient[0].TPM.Persistent {
		t.Fatalf("an authored persistent: false is frozen: %+v, %v", transient, err)
	}
	host := hostRequest(t)
	if host.KubeconfigRef != "host-kubeconfig" || len(host.Access) != len(verbs) || !slices.Equal(host.MACAddresses, slices.Sorted(slices.Values([]string{want[0].MACAddress, want[1].MACAddress}))) ||
		!slices.Equal(host.Networks, []Network{{Attachment: "lab-guests", Name: "guest-l2", Namespace: "guests"}, {Attachment: "storage", Derived: "storage-net", Name: "storage-net", Namespace: "guests"}}) {
		t.Fatalf("host request = %+v", host)
	}
}

func TestTheTargetNamesTheVirtualMachineAndItsKubeconfig(t *testing.T) {
	catalog := labCatalog()
	machine, _ := catalog.Find(api.Machine, "master-0")
	target, err := substrate.TargetFor(catalog, machine, testContext, "controller")
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if target.Port != substrate.ArmKubeVirt || target.Delivery != substrate.DeliveryPush || target.Physical ||
		target.Controller.Endpoint != "kubevirt:guests/"+substrate.KubeVirtName(testContext, "master-0") ||
		target.Controller.CredentialsRef != "host-kubeconfig" || target.Identity.Channel != substrate.ChannelNone ||
		target.PlacementMachine.Name() != "controller" || len(target.Interfaces) != 2 {
		t.Fatalf("target = %+v", target)
	}
	if user, password := substrate.ControllerCredential(substrate.ArmKubeVirt); user != secrets.ValuePart || password != "" {
		t.Fatalf("the kubeconfig is lent as %q and %q", user, password)
	}
}

func TestPlansAProofBlockAndAMachineBlockThatRequiresIt(t *testing.T) {
	host, err := NewHost(nil, nil).Plan(context.Background(), planInput(labCatalog(), reconciliation.Apply))
	if err != nil || len(host.Definitions) != 1 || host.Definitions[0].Stage != reconciliation.StageSubstrates || !slices.Equal(host.Secrets, []string{"host-kubeconfig"}) {
		t.Fatalf("host plan = %+v, %v", host, err)
	}
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		plan, err := NewMachine(nil).Plan(context.Background(), planInput(labCatalog(), verb))
		if err != nil || len(plan.Definitions) != 1 {
			t.Fatalf("machine plan = %+v, %v", plan, err)
		}
		definition := plan.Definitions[0]
		if definition.Stage != reconciliation.StageMachines || !slices.Equal(definition.Requires, []reconciliation.ObjectRef{{Kind: HostKind, Object: "lab-kubevirt", Family: "substrate-host"}}) ||
			len(definition.Consumes) != 0 || len(plan.Reservations) != 0 || !slices.Equal(plan.Secrets, []string{"host-kubeconfig"}) {
			t.Fatalf("%s definition = %+v", verb, definition)
		}
	}
}

func TestBothBlocksReadTheKubeconfigAsAnAccessCredential(t *testing.T) {
	for _, block := range []reconciliation.Block{hostBlock(t), machineBlock(t)} {
		var capability lifecycle.SecretClassifier = NewHost(nil, nil)
		if block.Implementation == MachineImplementation {
			capability = NewMachine(nil)
		}
		classes, err := capability.SecretClasses(block)
		access := classes.Named(secrets.AccessCredential)
		if err != nil || !slices.Equal(access, []string{"host-kubeconfig"}) {
			t.Fatalf("%s reads %q as access credentials, %v", block.Implementation, access, err)
		}
	}
}

func hostBlock(t *testing.T) reconciliation.Block {
	t.Helper()
	canonical, err := hostRequest(t).Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: HostBlockID("lab-kubevirt"), Kind: HostKind, Object: "lab-kubevirt",
		Implementation: HostImplementation, Request: canonical}, RequestDigest: strings.Repeat("a", 64)}
}

func machineBlock(t *testing.T) reconciliation.Block {
	t.Helper()
	canonical, err := machineRequest(t).Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: MachineBlockID("master-0"), Kind: MachineKind, Object: "master-0",
		Implementation: MachineImplementation, Request: canonical}, RequestDigest: strings.Repeat("b", 64)}
}

func provedHostEvidence(t *testing.T, block reconciliation.Block, uid string) lifecycle.BlockEvidence {
	t.Helper()
	request := hostRequest(t)
	networks := []NetworkEvidence{}
	for _, network := range request.Networks {
		networks = append(networks, provedNetwork(network))
	}
	evidence := encoded(t, HostEvidence{Failures: []HostFailure{}, KubeSystemUID: adapterprotocol.UID(uid), MACPool: "outside", Networks: networks, Postcondition: true,
		ReadWriteMany: true, Request: adapterprotocol.Digest(block.RequestDigest), RootAccessModes: []AccessMode{"ReadWriteMany"}, RootVolumeMode: "Block",
		SchedulableNodes: 3, Server: "https://api.host.example.test:6443", StorageClass: "guest-block",
		UploadProxy: adapterprotocol.NewText("https://cdi-uploadproxy.apps.host.example.test"), Version: adapterprotocol.NewText("v1.34.2")})
	return lifecycle.BlockEvidence{Block: block, Kind: HostKind, Object: "lab-kubevirt", Implementation: HostImplementation,
		Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: evidence}
}

func provedNetwork(network Network) NetworkEvidence {
	if network.Derived != "" {
		return NetworkEvidence{Attachment: adapterprotocol.KubernetesName(network.Attachment), CNIType: "ovn-k8s-cni-overlay", MTU: 1500, Present: true, Topology: "localnet"}
	}
	spoofed := true
	return NetworkEvidence{Attachment: adapterprotocol.KubernetesName(network.Attachment), CNIType: "bridge", MACSpoofCheck: &spoofed, Present: true}
}

func machineFixture(t *testing.T, digest string, change func(*MachineEvidence)) []byte {
	t.Helper()
	request := machineRequest(t)
	evidence := MachineEvidence{
		Answered: true, KubeSystemUID: "cluster-1", Owned: true, Postcondition: true,
		Receipts: []Receipt{{Basis: "created", Kind: "VirtualMachine", Name: adapterprotocol.KubernetesName(request.Name), UID: "vm-1"}},
		Request:  adapterprotocol.Digest(digest), Server: "https://api.host.example.test:6443", VirtualMachine: adapterprotocol.KubernetesName(request.Name),
		Volumes: []VolumeEvidence{{Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.RootVolume), Present: true}, {Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.MediaVolume)}},
	}
	if change != nil {
		change(&evidence)
	}
	return encoded(t, evidence)
}

func TestTheMachineReadsEachEvidenceFormForItsVerb(t *testing.T) {
	request, digest := machineRequest(t), strings.Repeat("b", 64)
	absent := func(e *MachineEvidence) {
		e.Absent, e.Owned, e.VirtualMachine, e.Volumes = true, false, "", []VolumeEvidence{{Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.RootVolume)}, {Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.MediaVolume)}}
	}
	for name, test := range map[string]struct {
		change         func(*MachineEvidence)
		apply, destroy reconciliation.EffectState
	}{
		"present":            {nil, reconciliation.EffectCompleted, reconciliation.EffectNoEffect},
		"absent":             {absent, reconciliation.EffectNoEffect, reconciliation.EffectCompleted},
		"root still binding": {func(e *MachineEvidence) { e.Postcondition, e.Volumes[0].Present = false, false }, reconciliation.EffectPartial, reconciliation.EffectPartial},
		"claim left behind": {func(e *MachineEvidence) {
			absent(e)
			e.Absent, e.Postcondition = false, false
			e.Volumes = append(e.Volumes, VolumeEvidence{Kind: "PersistentVolumeClaim", Name: adapterprotocol.KubernetesName(request.RootVolume), Present: true})
		}, reconciliation.EffectPartial, reconciliation.EffectPartial},
		"foreign same name": {func(e *MachineEvidence) { e.Owned, e.Foreign, e.Postcondition = false, true, false }, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"host unanswered": {func(e *MachineEvidence) {
			absent(e)
			e.Answered = false
		}, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"running instance": {func(e *MachineEvidence) {
			absent(e)
			e.Instance = "Running"
		}, reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"no receipt": {func(e *MachineEvidence) { e.Receipts = nil }, reconciliation.EffectUnknown, reconciliation.EffectNoEffect},
	} {
		evidence := machineFixture(t, digest, test.change)
		if got, _ := lifecycle.ReadEffect(machineReading(request, digest), reconciliation.Apply, evidence); got != test.apply {
			t.Errorf("%s: apply reads %s, want %s", name, got, test.apply)
		}
		if got, _ := lifecycle.ReadEffect(machineReading(request, digest), reconciliation.Destroy, evidence); got != test.destroy {
			t.Errorf("%s: destroy reads %s, want %s", name, got, test.destroy)
		}
	}
	if ValidateMachinePresence(machineFixture(t, strings.Repeat("c", 64), nil), request, digest) == nil {
		t.Fatal("evidence for another request was accepted")
	}
}

func TestTheMachineRunPinsTheProvedHostAndCarriesItsReceipts(t *testing.T) {
	block := machineBlock(t)
	proved := provedHostEvidence(t, hostBlock(t), "cluster-1")
	run := &runner{result: lifecycle.RunResult{Outcome: "changed", Evidence: machineFixture(t, block.RequestDigest, nil)}}
	execution := lifecycle.Execution{Block: block, ApplyOperation: "op-1", ApplyRegistered: "2026-10-28T10:00:00Z", Context: testContext,
		ApplyProved: []lifecycle.BlockEvidence{proved}, PreviousEvidence: machineFixture(t, block.RequestDigest, nil)}
	result, err := NewMachine(run).Apply(context.Background(), execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("apply = %+v, %v", result, diagnostics.Of(err))
	}
	sent := run.requests[0]
	var pinned proof
	if err := json.Unmarshal([]byte(sent.MaterialValues["pinned"]), &pinned); err != nil || pinned.KubeSystemUID != "cluster-1" ||
		pinned.StorageClass != "guest-block" || len(pinned.Receipts) != 1 || pinned.Receipts[0].UID != "vm-1" {
		t.Fatalf("pinned = %+v, %v", pinned, err)
	}
	if sent.MaterialValues["operation"] != "op-1" || sent.MaterialValues["block"] != block.ID || sent.Deadline != machineDeadline || sent.Deadline > lifecycle.MaxDeadline {
		t.Fatalf("values = %v, deadline %s", sent.MaterialValues, sent.Deadline)
	}
	if !slices.ContainsFunc(sent.Materials, func(file lifecycle.MaterialFile) bool {
		return file.Secret == "host-kubeconfig" && file.Part == secrets.ValuePart && file.Variable == "kubeconfig"
	}) {
		t.Fatalf("materials = %+v", sent.Materials)
	}
	moved := execution
	moved.ApplyProved = []lifecycle.BlockEvidence{provedHostEvidence(t, hostBlock(t), "cluster-2")}
	if _, err := NewMachine(&runner{}).Apply(context.Background(), moved); err == nil || !strings.Contains(diagnostics.Of(err)[0].Message, "not the one") {
		t.Fatalf("a kubeconfig reaching another cluster was not refused: %v", err)
	}
	unproved := execution
	unproved.ApplyProved = nil
	if _, err := NewMachine(&runner{}).Apply(context.Background(), unproved); err == nil {
		t.Fatal("a machine block without its provider's proof ran")
	}
}

func TestQuiescenceIsAnAbsentOrFinalInstanceAHostAnswered(t *testing.T) {
	block := machineBlock(t)
	for name, test := range map[string]struct {
		change func(*MachineEvidence)
		state  string
	}{
		"absent instance":    {nil, lifecycle.Quiescent},
		"running instance":   {func(e *MachineEvidence) { e.Instance = "Running" }, lifecycle.Live},
		"pending instance":   {func(e *MachineEvidence) { e.Instance = "Pending" }, lifecycle.Live},
		"succeeded instance": {func(e *MachineEvidence) { e.Instance = "Succeeded" }, lifecycle.Quiescent},
		"failed instance":    {func(e *MachineEvidence) { e.Instance = "Failed" }, lifecycle.Quiescent},
		"host unanswered":    {func(e *MachineEvidence) { e.Answered = false }, lifecycle.Unproved},
	} {
		run := &runner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: machineFixture(t, block.RequestDigest, test.change)}}
		probe := lifecycle.Probe{ApplyOperation: "op-1", Context: testContext, Block: block,
			ApplyProved: []lifecycle.BlockEvidence{provedHostEvidence(t, hostBlock(t), "cluster-1")}}
		got, err := NewMachine(run).Quiescent(context.Background(), probe)
		if err != nil || got.State != test.state || got.State != lifecycle.Quiescent && !strings.Contains(got.Stop, "machine stop") {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

func TestTheClaimIsTheServerNamespaceAndName(t *testing.T) {
	block := machineBlock(t)
	reservation, claimed, err := NewMachine(nil).ProvedClaim(testContext, block, machineFixture(t, block.RequestDigest, nil))
	request := machineRequest(t)
	if err != nil || !claimed || !slices.Equal(reservation.Keys, []string{"kubevirt-vm:api.host.example.test:6443/guests/" + request.Name}) {
		t.Fatalf("claim = %+v, %v, %v", reservation, claimed, err)
	}
	for server, want := range map[string]string{"https://192.0.2.10": "kubevirt-vm:192.0.2.10:443/ns/vm", "https://[2001:db8::1]": "kubevirt-vm:[2001:db8::1]:443/ns/vm"} {
		if got, ok := ClaimKey(server, "ns", "vm"); !ok || got != want {
			t.Errorf("%s claims %q", server, got)
		}
	}
	for _, server := range []string{"http://api.example.test", "https://user@api.example.test", "https://api.example.test/prefix"} {
		if _, ok := ClaimKey(server, "ns", "vm"); ok {
			t.Errorf("%s names a claim", server)
		}
	}
	if _, claimed, _ := NewMachine(nil).ProvedClaim(testContext, block, machineFixture(t, block.RequestDigest, func(e *MachineEvidence) { e.Owned, e.Foreign = false, true })); claimed {
		t.Fatal("a foreign VirtualMachine was claimed")
	}
}

func TestTheProofRefusesWhatItCouldNotProve(t *testing.T) {
	block := hostBlock(t)
	request := hostRequest(t)
	held := provedHostEvidence(t, block, "cluster-1").Evidence
	if err := ValidateHostPresence(held, request, block.RequestDigest); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	var evidence HostEvidence
	if err := json.Unmarshal(held, &evidence); err != nil {
		t.Fatal(err)
	}
	failing := evidence
	failing.Failures = []HostFailure{{Cause: "root-class-not-rwx", Detail: adapterprotocol.NewHostText[adapterprotocol.DefaultBound]("guest-block")}}
	if err := ValidateHostPresence(encoded(t, failing), request, block.RequestDigest); err == nil || !strings.Contains(diagnostics.Of(err)[0].Message, "ReadWriteMany") {
		t.Fatalf("a failed check passed: %v", err)
	}
	shipped := evidence
	shipped.Networks = slices.Clone(evidence.Networks)
	shipped.Networks[0].CNIType = "cnv-bridge"
	if err := ValidateHostPresence(encoded(t, shipped), request, block.RequestDigest); err != nil {
		t.Fatalf("a cnv-bridge attachment was refused: %v", diagnostics.Of(err))
	}
	missing := evidence
	missing.Networks = missing.Networks[:1]
	if ValidateHostPresence(encoded(t, missing), request, block.RequestDigest) == nil {
		t.Fatal("a proof missing a network passed")
	}
	for name, change := range map[string]func(*HostEvidence){
		"no schedulable node":      func(e *HostEvidence) { e.SchedulableNodes = 0 },
		"a single-node root":       func(e *HostEvidence) { e.RootAccessModes = []AccessMode{"ReadWriteOnce"} },
		"a macvlan attachment":     func(e *HostEvidence) { e.Networks[0].CNIType = CNIOther },
		"a layer2 derived network": func(e *HostEvidence) { e.Networks[1].Topology = "layer2" },
		"a bridge for a derived": func(e *HostEvidence) {
			e.Networks[1] = NetworkEvidence{Attachment: "storage", CNIType: "bridge", Present: true}
		},
	} {
		changed := evidence
		changed.Networks = slices.Clone(evidence.Networks)
		change(&changed)
		if ValidateHostPresence(encoded(t, changed), request, block.RequestDigest) == nil {
			t.Errorf("a proof with %s passed", name)
		}
	}
	run := &runner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: encoded(t, HostEvidence{Absent: true, Failures: []HostFailure{}, Networks: []NetworkEvidence{}, Postcondition: true, Request: adapterprotocol.Digest(block.RequestDigest)})}}
	if result, err := NewHost(run, nil).Destroy(context.Background(), lifecycle.Execution{Block: block}); err != nil || result.Outcome != reconciliation.OutcomeUnchanged ||
		len(run.requests[0].Materials) != 0 {
		t.Fatalf("destroy = %+v, %v", result, err)
	}
}

func TestUnsupportedRefusesWhatTheArmDoesNotRealize(t *testing.T) {
	installed := node("master-0")
	installed = installed.WithSpec(installed.Spec().With("os", api.MapValue(field("install", api.MapValue(text("profileRef", "rhel"))))))
	udn := provider()
	attachments := udn.Spec().Get("segments").Items()
	attachments[1] = attachments[1].WithPath(api.MapValue(text("apiGroup", "k8s.ovn.org"), text("kind", "UserDefinedNetwork"), text("name", "tenant")), "kubevirt", "networkRef")
	udn = udn.WithSpec(udn.Spec().With("segments", api.ListValue(attachments...)))
	for name, catalog := range map[string]api.Catalog{
		"install profile": api.NewCatalog([]api.Object{controller(), networkConfig(), installed, provider()}),
		"zero size":       labCatalog(provider(number("diskGiB", "0"))),
		"UDN":             labCatalog(udn),
	} {
		refused := NewHost(nil, nil).Unsupported(compilation.NewState(catalog, catalog, nil))
		if len(refused) != 1 || refused[0].Name != "master-0" {
			t.Errorf("%s: %+v", name, refused)
		}
	}
	if refused := NewHost(nil, nil).Unsupported(compilation.NewState(labCatalog(), labCatalog(), nil)); len(refused) != 0 {
		t.Fatalf("the lab is refused: %+v", refused)
	}
}

func TestEveryCapabilityDeadlineCoversItsFrozenBudgets(t *testing.T) {
	if hostDeadline > lifecycle.MaxDeadline || machineDeadline > lifecycle.MaxDeadline {
		t.Fatal("a deadline passes the run ceiling")
	}
	if machineDeadline < substrate.KubeVirtPowerWait+2*substrate.KubeVirtPowerWait || machineDeadline < 1100*time.Second+time.Minute {
		t.Fatalf("the machine deadline %s does not cover the role's 1100 s waits", machineDeadline)
	}
	run := &runner{result: lifecycle.RunResult{Outcome: "unchanged"}}
	_, _ = NewHost(run, nil).Apply(context.Background(), lifecycle.Execution{Block: hostBlock(t)})
	if len(run.requests) != 1 || run.requests[0].Deadline != hostDeadline {
		t.Fatalf("host runs = %+v", run.requests)
	}
}

func TestThePinIsTheClusterAndVirtualMachineTheBlockRecorded(t *testing.T) {
	block := machineBlock(t)
	record := lifecycle.BlockEvidence{Block: block, Kind: MachineKind, Object: "master-0", Implementation: MachineImplementation,
		Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: machineFixture(t, block.RequestDigest, nil)}
	pin, found, err := PinnedIdentity("master-0", []lifecycle.BlockEvidence{record})
	if err != nil || !found || pin.UUID != "cluster-1" || pin.Serial != "vm-1" {
		t.Fatalf("pin = %+v, %v, %v", pin, found, err)
	}
	if !substrate.PortPinned(substrate.ArmKubeVirt) || substrate.PortPinned(substrate.ArmLibvirt) {
		t.Fatal("only the KubeVirt port is pinned")
	}
	unproved := record
	unproved.Evidence = machineFixture(t, block.RequestDigest, func(e *MachineEvidence) { e.Receipts = nil })
	if _, found, err := PinnedIdentity("master-0", []lifecycle.BlockEvidence{unproved}); found || err != nil {
		t.Fatal("a block with no VirtualMachine receipt pins it")
	}
	if _, found, _ := PinnedIdentity("other", []lifecycle.BlockEvidence{record}); found {
		t.Fatal("another Machine's record pins this one")
	}
}

func TestStartPowerRequiresClusterAndVMIdentityAndNeverLendsHostedAccess(t *testing.T) {
	block := machineBlock(t)
	request := machineRequest(t)
	probe := lifecycle.Probe{Context: testContext, Block: block}
	run := &runner{}
	capability := NewMachine(run)
	observed := MachineEvidence{Request: adapterprotocol.Digest(block.RequestDigest), Answered: true, Absent: true, Server: "https://host.example.test", KubeSystemUID: "cluster-1"}
	test := func(want string) {
		t.Helper()
		run.result = lifecycle.RunResult{Outcome: "unchanged", Evidence: encoded(t, observed)}
		state, err := capability.StartPower(context.Background(), probe)
		if err != nil || state.State != want || len(run.requests) != 1 {
			t.Fatalf("start power = %+v, %v", state, err)
		}
		if call := run.requests[0]; !call.ReadOnly || !call.Unrecorded || call.Operation != "observe" || call.MaterialValues["startPower"] != "true" {
			t.Fatal("admission made a different request than the external read")
		}
		run.requests = nil
	}
	test(lifecycle.Quiescent)
	observed.Answered = false
	test(lifecycle.Unproved)
	observed.Answered, observed.Absent, observed.Owned, observed.VirtualMachine = true, false, true, adapterprotocol.KubernetesName(request.Name)
	observed.Receipts = []Receipt{{Kind: "VirtualMachine", Name: adapterprotocol.KubernetesName(request.Name), UID: "vm-1"}}
	test(lifecycle.Unproved)
	probe.PreviousEvidence = encoded(t, observed)
	test(lifecycle.Quiescent)
	observed.Instance = "Running"
	test(lifecycle.Live)
	observed.Instance, observed.Foreign = "Succeeded", true
	test(lifecycle.Unproved)
	observed.Instance, observed.Foreign, observed.KubeSystemUID = "", false, "cluster-2"
	test(lifecycle.Unproved)
	if container, err := capability.PowerContainer(probe.Block); err != nil || container != (reconciliation.ObjectRef{}) {
		t.Fatalf("an external Machine is contained by %+v, %v", container, err)
	}
	request.HostCluster, request.KubeconfigRef = "managed", ""
	probe.Block.Request, _ = request.Canonical()
	state, err := capability.StartPower(context.Background(), probe)
	if err != nil || state.State != lifecycle.Unproved || len(run.requests) != 0 {
		t.Fatalf("hosted access was lent before registration: %+v, %v", state, err)
	}
	container, err := capability.PowerContainer(probe.Block)
	if err != nil || container != (reconciliation.ObjectRef{Kind: "OpenShiftCluster", Object: "managed"}) {
		t.Fatalf("a hosted Machine is contained by %+v, %v", container, err)
	}
}

func TestTemplateCloneRequiresTheExactRecordedBacking(t *testing.T) {
	ref := SnapshotRef{Namespace: "golden-images", Name: "rhel-9-v3", UID: "snapshot-uid"}
	source := SnapshotEvidence{
		Namespace: adapterprotocol.KubernetesName(ref.Namespace), SnapshotName: adapterprotocol.KubernetesName(ref.Name), SnapshotUID: adapterprotocol.UID(ref.UID), ClusterUID: "cluster-1",
		SnapshotContentUID: "content-uid", VolumeSnapshot: "snapshot-root", VolumeSnapshotUID: "root-uid",
		VolumeSnapshotContent: "backing", VolumeSnapshotContentUID: "backing-uid",
		Driver: "csi.example.test", RestoreBytes: 40 << 30,
	}
	providerBlock := hostBlock(t)
	hostRequest := hostRequest(t)
	hostRequest.TemplateSnapshots = []SnapshotRef{ref}
	proved := provedHostEvidence(t, providerBlock, string(source.ClusterUID))
	proved.Block.Request = encoded(t, hostRequest)
	missing := proved
	hostEvidence, err := decodeHostEvidence(proved.Evidence, proved.Block.RequestDigest)
	if err != nil {
		t.Fatal(err)
	}
	hostEvidence.TemplateSnapshots = []SnapshotEvidence{source}
	proved.Evidence = encoded(t, hostEvidence)
	block := machineBlock(t)
	machineRequest := machineRequest(t)
	machineRequest.TemplateSnapshot = &ref
	block.Request = encoded(t, machineRequest)
	completed := func(e *MachineEvidence) {
		e.TemplateSnapshot = &source
		e.Receipts = append(e.Receipts, Receipt{Kind: "PersistentVolumeClaim", Name: adapterprotocol.KubernetesName(machineRequest.RootVolume), UID: "pvc-uid", Basis: "owner-referenced"})
		e.Volumes = append(e.Volumes, VolumeEvidence{Kind: "PersistentVolumeClaim", Name: adapterprotocol.KubernetesName(machineRequest.RootVolume), Present: true})
	}
	result := machineFixture(t, block.RequestDigest, completed)
	execution := lifecycle.Execution{Block: block, ApplyOperation: "op-1", ApplyRegistered: "2026-11-01T10:00:00Z",
		ApplyProved: []lifecycle.BlockEvidence{missing}}
	unproved := &runner{}
	if _, err := NewMachine(unproved).Apply(context.Background(), execution); err == nil || len(unproved.requests) != 0 {
		t.Fatalf("the machine ran without snapshot proof: %v", err)
	}

	execution.ApplyProved = []lifecycle.BlockEvidence{proved}
	run := &runner{result: lifecycle.RunResult{Outcome: "changed", Evidence: result}}
	if _, err := NewMachine(run).Apply(context.Background(), execution); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	var sent proof
	if err := json.Unmarshal([]byte(run.requests[0].MaterialValues["pinned"]), &sent); err != nil ||
		sent.TemplateSnapshot == nil || *sent.TemplateSnapshot != source || sent.TemplateCloneCompleted {
		t.Fatalf("incorrect backing proof: %+v, %v", sent, err)
	}

	other := source
	other.VolumeSnapshotContentUID = "replaced"
	run.result.Evidence = machineFixture(t, block.RequestDigest, func(e *MachineEvidence) {
		completed(e)
		e.TemplateSnapshot = &other
	})
	if _, err := NewMachine(run).Apply(context.Background(), execution); err == nil {
		t.Fatal("completed evidence for a replacement backing was accepted")
	}
}

func TestMachineEvidenceClaimingAPostconditionWithoutAnAnswerIsRefused(t *testing.T) {
	digest := strings.Repeat("b", 64)
	if _, err := decodeMachineEvidence(machineFixture(t, digest, nil), digest); err != nil {
		t.Fatalf("answered evidence: %v", diagnostics.Of(err))
	}
	contradictory := machineFixture(t, digest, func(e *MachineEvidence) { e.Answered = false; e.Receipts = []Receipt{{}} })
	err := ValidateMachineAbsence(contradictory, digest)
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != kubevirtHostSilent.Code {
		t.Fatalf("contradictory evidence was not refused as silent: %v", reported)
	}
	stored, err := decodeMachineEvidence(contradictory, digest)
	if err != nil || stored.Postcondition || len(stored.Receipts) != 1 {
		t.Fatalf("evidence an earlier build stored reads %+v (%v), want its receipts kept without its postcondition", stored, diagnostics.Of(err))
	}
}

func TestTheProofAndMachineValidateTheirOwnEvidence(t *testing.T) {
	host := hostBlock(t)
	proved := provedHostEvidence(t, host, "cluster-1")
	released := encoded(t, HostEvidence{Absent: true, Failures: []HostFailure{}, Networks: []NetworkEvidence{}, Postcondition: true, Request: adapterprotocol.Digest(host.RequestDigest)})
	hostExecution := lifecycle.Execution{Block: host, ApplyOperation: "op-1", ApplyRegistered: "2026-10-28T10:00:00Z", Context: testContext}
	machine := machineBlock(t)
	request := machineRequest(t)
	gone := machineFixture(t, machine.RequestDigest, func(e *MachineEvidence) {
		e.Absent, e.Owned, e.VirtualMachine, e.Volumes = true, false, "", []VolumeEvidence{{Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.RootVolume)}, {Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.MediaVolume)}}
	})
	machineExecution := lifecycle.Execution{Block: machine, ApplyOperation: "op-1", ApplyRegistered: "2026-10-28T10:00:00Z", Context: testContext,
		ApplyProved: []lifecycle.BlockEvidence{proved}, PreviousEvidence: machineFixture(t, machine.RequestDigest, nil)}
	type written struct {
		verb reconciliation.Verb
		data json.RawMessage
	}
	result := func(r lifecycle.Result, err error) json.RawMessage {
		t.Helper()
		if err != nil || !r.Outcome.Settled() {
			t.Fatalf("result %+v (%v)", r, diagnostics.Of(err))
		}
		return r.Evidence
	}
	observation := func(o lifecycle.Observation, err error) json.RawMessage {
		t.Helper()
		if err != nil || o.Effect != reconciliation.EffectCompleted {
			t.Fatalf("observation %+v (%v)", o, diagnostics.Of(err))
		}
		return o.Evidence
	}
	present := func(data json.RawMessage) *runner {
		return &runner{result: lifecycle.RunResult{Outcome: "changed", Evidence: data}}
	}
	ctx := context.Background()
	for _, target := range []struct {
		name      string
		block     reconciliation.Block
		validator func(reconciliation.Block, reconciliation.Verb, json.RawMessage) error
		own       []written
		applied   json.RawMessage
		other     json.RawMessage
		removed   json.RawMessage
	}{
		{
			name: "proof", block: host, validator: NewHost(nil, nil).ValidateEvidence,
			own: []written{
				{reconciliation.Apply, result(NewHost(present(proved.Evidence), nil).Apply(ctx, hostExecution))},
				{reconciliation.Apply, observation(NewHost(present(proved.Evidence), nil).Observe(ctx, hostExecution))},
				{reconciliation.Destroy, result(NewHost(present(released), nil).Destroy(ctx, hostExecution))},
				{reconciliation.Destroy, observation(NewHost(present(released), nil).ObserveRemoval(ctx, hostExecution))},
			},
			applied: proved.Evidence, removed: released,
			other: provedHostEvidence(t, reconciliation.Block{RequestDigest: strings.Repeat("c", 64)}, "cluster-1").Evidence,
		},
		{
			name: "machine", block: machine, validator: NewMachine(nil).ValidateEvidence,
			own: []written{
				{reconciliation.Apply, result(NewMachine(present(machineFixture(t, machine.RequestDigest, nil))).Apply(ctx, machineExecution))},
				{reconciliation.Apply, observation(NewMachine(present(machineFixture(t, machine.RequestDigest, nil))).Observe(ctx, machineExecution))},
				{reconciliation.Destroy, result(NewMachine(present(gone)).Destroy(ctx, machineExecution))},
				{reconciliation.Destroy, observation(NewMachine(present(gone)).ObserveRemoval(ctx, machineExecution))},
			},
			applied: machineFixture(t, machine.RequestDigest, nil), removed: gone,
			other: machineFixture(t, strings.Repeat("c", 64), nil),
		},
	} {
		t.Run(target.name, func(t *testing.T) {
			for _, own := range target.own {
				if err := target.validator(target.block, own.verb, own.data); err != nil {
					t.Fatalf("own %s evidence refused: %v", own.verb, diagnostics.Of(err))
				}
			}
			for name, c := range map[string]written{
				"undecodable":        {reconciliation.Apply, json.RawMessage("[")},
				"unknown member":     {reconciliation.Apply, append(target.applied[:len(target.applied)-1:len(target.applied)-1], `,"extra":1}`...)},
				"another request":    {reconciliation.Apply, target.other},
				"a removal applied":  {reconciliation.Apply, target.removed},
				"a presence removed": {reconciliation.Destroy, target.applied},
				"nil apply":          {reconciliation.Apply, nil},
				"nil destroy":        {reconciliation.Destroy, nil},
			} {
				if target.validator(target.block, c.verb, c.data) == nil {
					t.Fatalf("%s evidence accepted", name)
				}
			}
		})
	}
}

func TestAnAnsweredHostWithMachineDriftReturnsAReadOnlyUnknownObservation(t *testing.T) {
	block := machineBlock(t)
	execution := lifecycle.Execution{Block: block, ApplyOperation: "op-1", Context: testContext,
		Continuation: "bootwright apply --context " + testContext + " --authorize data-loss=preview",
		ApplyProved:  []lifecycle.BlockEvidence{provedHostEvidence(t, hostBlock(t), "cluster-1")}}
	request := machineRequest(t)
	render := machineDriftRefusal(execution, request)
	invoked := &runner{err: render.WithDetail("template.metadata.labels.app.kubernetes.io@managed-by")}
	observed, err := NewMachine(invoked).Observe(context.Background(), execution)
	if err != nil || observed.Effect != reconciliation.EffectUnknown || observed.Unknown == nil || observed.Unknown.Kind != lifecycle.UnknownDriftedFrozen ||
		!strings.Contains(observed.Unknown.Detail, "spec.template.metadata.labels.app.kubernetes.io/managed-by") ||
		len(invoked.requests) != 1 || invoked.requests[0].Refusals["machine-drifted"] == nil {
		t.Fatalf("observation = %+v, %v, requests = %d", observed, err, len(invoked.requests))
	}
	failure := diagnostics.Of(render.WithDetail("template.raw-guest-text"))[0]
	if strings.Contains(failure.Message, "raw-guest-text") || !strings.Contains(failure.Remediation, execution.Continuation) ||
		!strings.Contains(failure.Remediation, "bootwright destroy --context "+testContext+" --from-stage machines --dry-run") {
		t.Fatal(failure)
	}
	if got := frozenField("dataVolumeTemplates.0.spec.source.snapshot.name"); got != "spec.dataVolumeTemplates[0].spec.source.snapshot.name" {
		t.Fatal(got)
	}
}
