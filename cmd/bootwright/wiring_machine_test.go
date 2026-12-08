package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	machineaccess "github.com/crmarques/bootwright/internal/machine/access"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
	"github.com/crmarques/bootwright/internal/trust/enrollment"
)

// provedEvidence is the bare-metal proof the capability's own golden freezes,
// compact as the engine hands it over.
func provedEvidence(t *testing.T) []byte {
	t.Helper()
	golden, err := os.ReadFile(filepath.Join("..", "..", "internal", "substrate", "baremetal", "testdata", "evidence-proved.golden"))
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, golden); err != nil {
		t.Fatal(err)
	}
	return compact.Bytes()
}

// An installation attempt is handed the evidence of every block it depends
// on, another Machine's proof among them, so the pin it reads is only the
// proof of the exact Machine it installs, decoded by the bare-metal capability
// that wrote it; a libvirt realization of the same name proves no identity.
func TestTheInstallationsReadTheBareMetalPinOfTheirOwnMachine(t *testing.T) {
	t.Parallel()
	proof := provedEvidence(t)
	another := bytes.ReplaceAll(bytes.ReplaceAll(proof,
		[]byte("4c4c4544-0042-3510-8052-b4c04f4d4e31"), []byte("4c4c4544-0042-3510-8052-b4c04f4d4e32")),
		[]byte("CZJ2440ABC"), []byte("CZJ2440ABD"))
	done := func(object, implementation string, evidence []byte) lifecycle.BlockEvidence {
		return lifecycle.BlockEvidence{
			Kind: "Machine", Object: object, Implementation: implementation,
			Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: evidence,
		}
	}
	proved := []lifecycle.BlockEvidence{
		done("metal-02", baremetal.Implementation, another),
		done("metal-01", libvirt.MachineImplementation, []byte(`{"domain":"lab-metal-01"}`)),
		{Kind: "ArtifactServer", Object: "metal-01", Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: another},
		done("metal-01", baremetal.Implementation, proof),
	}
	for name, test := range map[string]struct {
		machine string
		want    machine.HardwareIdentity
		pinned  bool
	}{
		"its own proof":       {"metal-01", machine.HardwareIdentity{UUID: "4c4c4544-0042-3510-8052-b4c04f4d4e31", Serial: "CZJ2440ABC"}, true},
		"another's proof":     {"metal-02", machine.HardwareIdentity{UUID: "4c4c4544-0042-3510-8052-b4c04f4d4e32", Serial: "CZJ2440ABD"}, true},
		"no proof of its own": {"metal-03", machine.HardwareIdentity{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			identity, pinned, err := provedIdentities{}.PinnedIdentity(test.machine, proved)
			if err != nil || pinned != test.pinned || identity != test.want {
				t.Fatalf("pin of %s = %+v, %t (%v), want %+v", test.machine, identity, pinned, err, test.want)
			}
		})
	}
	if _, _, err := (provedIdentities{}).PinnedIdentity("metal-04", []lifecycle.BlockEvidence{
		done("metal-04", baremetal.Implementation, []byte(strings.Replace(string(proof), `"postcondition":true`, `"postcondition":false`, 1))),
	}); err == nil {
		t.Fatal("a proof that proves nothing was read as a pin")
	}
}

// destroyCurrent answers the applied evidence of a context whose current
// destroy has not yet taken a physical Machine back: the apply that destroy
// takes back holds the proof.
type destroyCurrent struct {
	proof []byte
	asked []string
}

func (d *destroyCurrent) AppliedEvidence(_ context.Context, contextName, kind, object string) ([]lifecycle.BlockEvidence, error) {
	d.asked = append(d.asked, contextName+" "+kind+"/"+object)
	return []lifecycle.BlockEvidence{{
		Kind: kind, Object: object, Implementation: baremetal.Implementation,
		Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: d.proof,
	}}, nil
}

// A physical Machine's power pin is read from the apply lineage behind the
// current operation, so while a destroy is current it is still the identity
// that apply proved, never an unpinned request.
func TestAPhysicalMachinesPowerPinIsTheApplysWhileADestroyIsCurrent(t *testing.T) {
	t.Parallel()
	reader := &destroyCurrent{proof: provedEvidence(t)}
	identity, found, err := machineIdentities{reconciler: reader}.ProvedIdentity(context.Background(), "lab", "metal-01")
	if err != nil || !found || identity != (machine.HardwareIdentity{UUID: "4c4c4544-0042-3510-8052-b4c04f4d4e31", Serial: "CZJ2440ABC"}) {
		t.Fatalf("pin = %+v, %t (%v)", identity, found, err)
	}
	if len(reader.asked) != 1 || reader.asked[0] != "lab Machine/metal-01" {
		t.Fatalf("asked %v", reader.asked)
	}
}

// removalReader answers as a context whose current destroy names current
// blocks of a Machine, and whose source apply lineage names applied ones.
type removalReader struct {
	current, applied []lifecycle.BlockEvidence
	asked            []string
}

func (r *removalReader) MachinePowerEvidence(context.Context, string, string) ([]lifecycle.BlockEvidence, error) {
	r.asked = append(r.asked, "current")
	return r.current, nil
}

func (r *removalReader) AppliedEvidence(context.Context, string, string, string) ([]lifecycle.BlockEvidence, error) {
	r.asked = append(r.asked, "applied")
	return r.applied, nil
}

// A destroy that replaces a failed one names only the blocks that one left, so
// a Machine whose realization block it no longer names while its apply
// completed that block was removed by the destroy it replaced; one whose
// current block stands is read from that block alone.
func TestARealizationAReplacementDestroyNoLongerNamesIsRemoved(t *testing.T) {
	t.Parallel()
	realizes := machineBindingService().DeletingMachineRealizer
	block := func(verb reconciliation.Verb, state reconciliation.BlockState) lifecycle.BlockEvidence {
		return lifecycle.BlockEvidence{Kind: "Machine", Object: "node-0", Implementation: kubevirt.MachineImplementation, Verb: verb, State: state}
	}
	removed := machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockDone}
	for name, test := range map[string]struct {
		reader *removalReader
		want   machine.OwnershipState
		found  bool
		asked  []string
	}{
		"removed by the replaced destroy": {&removalReader{applied: []lifecycle.BlockEvidence{block(reconciliation.Apply, reconciliation.BlockDone)}}, removed, true, []string{"current", "applied"}},
		"its removal pending":             {&removalReader{current: []lifecycle.BlockEvidence{block(reconciliation.Destroy, reconciliation.BlockPending)}}, machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockPending}, true, []string{"current"}},
		"never realized by its apply":     {&removalReader{applied: []lifecycle.BlockEvidence{block(reconciliation.Apply, reconciliation.BlockFailed)}}, machine.OwnershipState{}, false, []string{"current", "applied"}},
		"never planned":                   {&removalReader{}, machine.OwnershipState{}, false, []string{"current", "applied"}},
	} {
		t.Run(name, func(t *testing.T) {
			state, found, err := power.NewEvidenceRealization(test.reader, realizes).Realization(context.Background(), "lab", "node-0")
			if err != nil || found != test.found || state != test.want || !slices.Equal(test.reader.asked, test.asked) {
				t.Fatalf("realization = %+v, %t (%v) after %v", state, found, err, test.reader.asked)
			}
		})
	}
}

// An emulated controller, or a KubeVirt VirtualMachine's port, is an effect
// of the arm's machine block, so power reads that block of the current plan and never the installation that follows
// it on the same Machine, whatever order the evidence lists them in, nor a
// bare-metal claim, which creates no controller.
func TestPowerAsksTheMachineBlockNotTheInstallation(t *testing.T) {
	t.Parallel()
	realizes := machineBindingService().DeletingMachineRealizer
	block := func(implementation string, verb reconciliation.Verb, state reconciliation.BlockState) lifecycle.BlockEvidence {
		return lifecycle.BlockEvidence{Kind: "Machine", Object: "rhel-01", Implementation: implementation, Verb: verb, State: state}
	}
	for name, test := range map[string]struct {
		published []lifecycle.BlockEvidence
		want      machine.OwnershipState
		found     bool
	}{
		"installation failed": {[]lifecycle.BlockEvidence{
			block(installation.Implementation, reconciliation.Apply, reconciliation.BlockFailed),
			block(libvirt.MachineImplementation, reconciliation.Apply, reconciliation.BlockDone),
		}, machine.OwnershipState{Verb: "apply", State: "done"}, true},
		"installation unproved": {[]lifecycle.BlockEvidence{
			block(installation.Implementation, reconciliation.Apply, reconciliation.BlockUnknown),
			block(libvirt.MachineImplementation, reconciliation.Apply, reconciliation.BlockDone),
		}, machine.OwnershipState{Verb: "apply", State: "done"}, true},
		"installation running": {[]lifecycle.BlockEvidence{
			block(installation.Implementation, reconciliation.Apply, reconciliation.BlockRunning),
			block(libvirt.MachineImplementation, reconciliation.Apply, reconciliation.BlockDone),
		}, machine.OwnershipState{Verb: "apply", State: "done"}, true},
		"machine block failed": {[]lifecycle.BlockEvidence{
			block(libvirt.MachineImplementation, reconciliation.Apply, reconciliation.BlockFailed),
		}, machine.OwnershipState{Verb: "apply", State: "failed"}, true},
		"removal pending": {[]lifecycle.BlockEvidence{
			block(installation.Implementation, reconciliation.Destroy, reconciliation.BlockDone),
			block(libvirt.MachineImplementation, reconciliation.Destroy, reconciliation.BlockPending),
		}, machine.OwnershipState{Verb: "destroy", State: "pending"}, true},
		"a KubeVirt machine block": {[]lifecycle.BlockEvidence{
			block(installation.Implementation, reconciliation.Apply, reconciliation.BlockFailed),
			block(kubevirt.MachineImplementation, reconciliation.Apply, reconciliation.BlockDone),
		}, machine.OwnershipState{Verb: "apply", State: "done"}, true},
		"a KubeVirt removal pending": {[]lifecycle.BlockEvidence{
			block(kubevirt.MachineImplementation, reconciliation.Destroy, reconciliation.BlockPending),
		}, machine.OwnershipState{Verb: "destroy", State: "pending"}, true},
		"nothing planned":       {nil, machine.OwnershipState{}, false},
		"only the installation": {[]lifecycle.BlockEvidence{block(installation.Implementation, reconciliation.Apply, reconciliation.BlockDone)}, machine.OwnershipState{}, false},
		"only a bare-metal claim": {[]lifecycle.BlockEvidence{block(baremetal.Implementation, reconciliation.Apply, reconciliation.BlockDone)},
			machine.OwnershipState{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			state, found, err := power.NewEvidenceRealization(&removalReader{current: test.published}, realizes).Realization(context.Background(), "lab", "rhel-01")
			if err != nil || state != test.want || found != test.found {
				t.Fatalf("realization = %+v, %t, want %+v, %t", state, found, test.want, test.found)
			}
		})
	}
}

func machineBindingService() lifecycle.Service {
	return lifecycle.New(nil, nil, nil, nil, nil, nil, buildCapabilities(systemClock{}, controllerDependencies{}, nil), lifecycle.Options{})
}

func TestRealizesMachineIsTheContractsDeletingRealizers(t *testing.T) {
	resolver := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	service := lifecycle.New(nil, nil, nil, nil, nil, nil, resolver, lifecycle.Options{})
	var got []string
	for _, binding := range resolver.Bindings() {
		if binding.Kind == "Machine" && service.DeletingMachineRealizer(binding.Implementation) {
			got = append(got, binding.Implementation)
		}
	}
	slices.Sort(got)
	want := []string{kubevirt.MachineImplementation, libvirt.MachineImplementation, vsphere.Implementation}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("deleting Machine realizers = %v, want %v", got, want)
	}
}

// An interactive process shows the host-key plan on its own standard output
// before the prompt; one without an output binds no presenter, and enrollment
// then refuses to ask.
func TestTrustEnrollmentPresentsOnTheProcessStandardOutput(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	options := trustOptions(machineDependencies{Streams: machineaccess.Streams{Out: &out}}, nil)
	if options.Presenter == nil {
		t.Fatal("an interactive process binds no trust plan presenter")
	}
	report := enrollment.Report{Context: "lab", Pending: 1, Hosts: []enrollment.HostReport{
		{Machine: "node-a", Address: "192.0.2.10", Port: 22, Action: enrollment.ActionAdd, KeyType: "ssh-ed25519", Fingerprint: "SHA256:aaa"},
	}}
	if err := options.Presenter.PresentTrustPlan(context.Background(), report); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "  Host-key trust plan for context lab: 1 machine(s) checked, 1 pending\n") ||
		!strings.Contains(out.String(), "SHA256:aaa") {
		t.Fatalf("standard output = %q", out.String())
	}
	if trustOptions(machineDependencies{}, nil).Presenter != nil {
		t.Fatal("a process without standard output bound a presenter")
	}
}

// hostCustodyStub holds one produced entry, recording each read.
type hostCustodyStub struct {
	reads    []custody.ReadProducedRequest
	entry    secretstore.ProducedMaterial
	found    bool
	material []secrets.Material
}

func (c *hostCustodyStub) ReadProduced(_ context.Context, request custody.ReadProducedRequest) (secretstore.ProducedMaterial, bool, error) {
	c.reads = append(c.reads, request)
	entry := c.entry
	entry.Material = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("administrator-kubeconfig")})
	c.material = append(c.material, entry.Material)
	return entry, c.found, nil
}

// lendRunner answers each run with answer, as the access role does.
type lendRunner struct {
	runs   []lifecycle.RunRequest
	answer func(lifecycle.RunRequest) lifecycle.RunResult
}

func (r *lendRunner) Run(_ context.Context, invoked lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.runs = append(r.runs, invoked)
	return r.answer(invoked), nil
}

// lent answers a lend with the evidence and the one output the access role
// leaves.
func lendAnswer(invoked lifecycle.RunRequest) lifecycle.RunResult {
	var request kubevirt.LendRequest
	_ = json.Unmarshal(invoked.Canonical, &request)
	evidence, _ := json.Marshal(kubevirt.LendEvidence{ExpirationSeconds: request.ExpirationSeconds, Postcondition: true, Request: invoked.Digest,
		Secret: request.Secret, Server: "https://api.host.example.test:6443", Version: "substrate-access-kubevirt-evidence-v1"})
	return lifecycle.RunResult{Outcome: "unchanged", Evidence: evidence, Produced: []lifecycle.Produced{{Name: "kubeconfig",
		Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("token-kubeconfig")})}}}
}

// A power run on a hosted Machine borrows the host installation's proved
// administrator kubeconfig for its lend run alone, bound to the power
// request's digest, and clears it; a missing or unproved entry lends nothing
// and names the apply that completes the host.
func TestAHostedPowerLendBorrowsOnlyTheHostsProvedKubeconfig(t *testing.T) {
	t.Parallel()
	lend := power.HostLend{Runtime: lifecycle.Runtime{Context: lifecycle.ContextIdentity{Name: "lab"}}, Cluster: "host", Namespace: "nested",
		Machine: "node-0", Placement: machine.Placement{Machine: "controller", Connection: "local"}, Digest: strings.Repeat("c", 64), Deadline: 16 * time.Minute}
	held, runner := &hostCustodyStub{found: true}, &lendRunner{answer: lendAnswer}
	lent, back, err := hostedAccess{lender: kubevirt.NewLender(runner), custody: held}.LendHostAccess(context.Background(), lend)
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := lent.Part(secrets.ValuePart); string(value) != "token-kubeconfig" {
		t.Fatalf("lent %q", value)
	}
	if len(held.reads) != 1 || held.reads[0] != (custody.ReadProducedRequest{ContextName: "lab", Block: agentinstall.InstallBlockID("host"), Name: agentinstall.KubeconfigOutput}) {
		t.Fatalf("custody reads %+v", held.reads)
	}
	if len(runner.runs) != 1 || runner.runs[0].Implementation != kubevirt.HostImplementation || runner.runs[0].Operation != lifecycle.LendOperation ||
		runner.runs[0].Digest != lend.Digest || !runner.runs[0].ReadOnly || !runner.runs[0].Unrecorded || runner.runs[0].Deadline == 0 {
		t.Fatalf("lend runs %+v", runner.runs)
	}
	if material := runner.runs[0].Material; len(material) != 1 || len(runner.runs[0].Materials) != 1 || runner.runs[0].Materials[0].Variable != "kubeconfig" {
		t.Fatalf("the lend run was handed %d materials over %+v", len(material), runner.runs[0].Materials)
	}
	if value, _ := held.material[0].Part(secrets.ValuePart); strings.Trim(string(value), "\x00") != "" {
		t.Fatal("the administrator kubeconfig outlived its lend")
	}
	back()
	if len(runner.runs) != 2 || runner.runs[1].Operation != lifecycle.RevokeOperation || runner.runs[1].Digest != lend.Digest ||
		!runner.runs[1].ReadOnly || !runner.runs[1].Unrecorded || len(runner.runs[1].Outputs) != 0 || len(held.reads) != 2 {
		t.Fatalf("the return ran %+v after %d custody reads", runner.runs, len(held.reads))
	}
	if value, _ := lent.Part(secrets.ValuePart); strings.Trim(string(value), "\x00") != "" {
		t.Fatal("the lent kubeconfig outlived its return")
	}
	for name, stub := range map[string]*hostCustodyStub{"missing": {}, "unproved": {found: true, entry: secretstore.ProducedMaterial{Unproved: true}}} {
		runner := &lendRunner{answer: lendAnswer}
		_, _, err := hostedAccess{lender: kubevirt.NewLender(runner), custody: stub}.LendHostAccess(context.Background(), lend)
		if found := diagnostics.Of(err); len(found) != 1 || found[0].Code != "access.unavailable" || !strings.Contains(found[0].Remediation, "bootwright apply --context lab") || len(runner.runs) != 0 {
			t.Fatalf("%s: %+v (%v) after %d runs", name, found, err, len(runner.runs))
		}
		if value, _ := stub.material[0].Part(secrets.ValuePart); strings.Trim(string(value), "\x00") != "" {
			t.Fatalf("%s: a refused entry was not cleared", name)
		}
	}
	borrow := kubevirt.UtilityExecution(lifecycle.Execution{Context: "lab"}, "host", hostedAccess{custody: held}.administrator).LendProduced
	if _, err := borrow(context.Background(), lifecycle.ProducedInput{Kind: "OpenShiftCluster", Object: "other", Output: "kubeconfig"}); err == nil {
		t.Fatal("a power lend borrowed another cluster's kubeconfig")
	}
}

func TestRegisteredMachineRequestBindsTheFrozenPlacementCredentialAndPin(t *testing.T) {
	for _, tc := range []struct {
		arm, implementation, name, request, evidence, digest, ca string
	}{
		{"baremetal", baremetal.Implementation, "server", "request-claim-bundle.golden", "evidence-proved.golden",
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "server-bmc-ca"},
		{"libvirt", libvirt.MachineImplementation, "rhel-01", "request-machine-ssd.golden", "evidence-machine-ssd.golden",
			"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "lab-bmc-tls"},
	} {
		t.Run(tc.arm, func(t *testing.T) {
			proof := substratePowerProof(t, tc.arm, tc.implementation, tc.name, tc.request, tc.evidence, tc.digest)
			got, pin, err := registeredMachineRequest(proof, power.Stop)
			if err != nil || got.Force || got.Placement.Machine == "" || pin.UUID == "" || got.Identity.Object != tc.name ||
				got.Controller.TrustBundleRef != tc.ca || !got.Controller.TLSVerify || got.Controller.Endpoint != got.MachinePort.Endpoint {
				t.Fatalf("registered request = %+v, pin = %+v, %v", got, pin, err)
			}
			unreadable := proof
			unreadable.Block.Request = []byte(`{}`)
			if request, identity, err := registeredMachineRequest(unreadable, power.Start); err == nil || identity.Present() || request.Controller.Endpoint != "" {
				t.Fatal("unreadable realized Machine supplied a management endpoint or pin")
			}
			proof.State = reconciliation.BlockPending
			if _, _, err := registeredMachineRequest(proof, power.Start); err == nil {
				t.Fatal("pending machine supplied a power request")
			}
			proof.State, proof.Block.RequestDigest = reconciliation.BlockDone, "different"
			if _, _, err := registeredMachineRequest(proof, power.Start); err == nil {
				t.Fatal("evidence from a different request supplied a power request")
			}
		})
	}
}

func substratePowerProof(t *testing.T, arm, implementation, name, request, evidence, digest string) lifecycle.BlockEvidence {
	t.Helper()
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "internal", "substrate", arm, "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, data); err != nil {
			t.Fatal(err)
		}
		return compact.Bytes()
	}
	proof := lifecycle.BlockEvidence{Operation: "op-1", Kind: "Machine", Object: name, Implementation: implementation,
		Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: read(evidence),
		Block: reconciliation.Block{RequestDigest: digest, BlockDefinition: reconciliation.BlockDefinition{
			ID: "machine-" + name, Kind: "Machine", Object: name, Implementation: implementation, Request: read(request),
		}}}
	return proof
}

func registeredVSphereProof(t *testing.T) (lifecycle.BlockEvidence, vsphere.Request, vsphere.Evidence) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "substrate", "vsphere", "testdata", "anaconda.golden"))
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		t.Fatal(err)
	}
	data = compact.Bytes()
	request, err := vsphere.DecodeRequest(data)
	if err != nil {
		t.Fatal(err)
	}
	const operation = "op-1"
	digest := strings.Repeat("a", 64)
	evidence := vsphere.Evidence{
		Answered: true, Owned: true, Postcondition: true, Request: digest, Owner: request.Owner + ":" + operation,
		VCenterUUID: "11111111-1111-1111-1111-111111111111", InstanceUUID: "22222222-2222-2222-2222-222222222222",
		MoRef: "vm-12", Power: "poweredOff", VMHome: "[store] guest/config.vmx", StagingDatastoreRef: "datastore-1",
		Disks: []vsphere.Disk{
			{Name: "root", Key: 10, UUID: strings.Repeat("1", 32), Datastore: "datastore-1", Backing: "[store] guest/root.vmdk"},
			{Name: "data", Key: 11, UUID: strings.Repeat("2", 32), Datastore: "datastore-1", Backing: "[store] guest/data.vmdk"},
		},
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	proof := lifecycle.BlockEvidence{Operation: operation, Kind: "Machine", Object: request.Identity.Object, Implementation: vsphere.Implementation,
		Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: raw,
		Block: reconciliation.Block{RequestDigest: digest, BlockDefinition: reconciliation.BlockDefinition{
			ID: request.Identity.Block, Kind: "Machine", Object: request.Identity.Object, Implementation: vsphere.Implementation, Request: data}}}
	return proof, request, evidence
}

func TestRegisteredVSpherePowerAndInstallerUseTheSameOperationBoundVM(t *testing.T) {
	proof, request, evidence := registeredVSphereProof(t)
	pin, found, err := pinnedIdentity(proof.Object, []lifecycle.BlockEvidence{proof})
	if err != nil || !found || pin.UUID != evidence.VCenterUUID || !strings.Contains(pin.Serial, evidence.MoRef) || !strings.Contains(pin.Serial, evidence.InstanceUUID) {
		t.Fatalf("unexpected realized VM pin: %+v, %v", pin, err)
	}
	for _, verb := range []power.Verb{power.Start, power.Stop} {
		got, actual, err := registeredMachineRequest(proof, verb)
		if err != nil || actual != pin || got.Controller.Endpoint != request.Server || got.Controller.CredentialsRef != request.CredentialsRef ||
			got.Controller.TrustBundleRef != request.TrustBundleRef || !got.Controller.TLSVerify || got.Placement != request.Placement {
			t.Fatalf("%s power request = %+v, pin = %+v, %v", verb, got, actual, err)
		}
	}
	for name, change := range map[string]func(*lifecycle.BlockEvidence){
		"another operation":                   func(p *lifecycle.BlockEvidence) { p.Operation = "other-operation" },
		"unreadable VM request":               func(p *lifecycle.BlockEvidence) { p.Block.Request = []byte(`{}`) },
		"unrecognized machine implementation": func(p *lifecycle.BlockEvidence) { p.Implementation, p.Block.Implementation = "unknown", "unknown" },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := proof
			change(&invalid)
			req, pin, err := registeredMachineRequest(invalid, power.Start)
			if err == nil || pin.Present() || req.Controller.Endpoint != "" {
				t.Fatalf("unproved Machine yielded a power request: %+v, %+v, %v", req, pin, err)
			}
		})
	}
}

type warningLender struct{}

func (warningLender) LendHostAccess(ctx context.Context, execution lifecycle.Execution, _, _ string, _ machine.Placement, _ time.Duration) (secrets.Material, func(), error) {
	return secrets.Material{}, func() {
		execution.Warn(ctx, []operationstore.Warning{
			{Code: "ceph.unhealthy", Message: "a warning another code reports"},
			{Code: kubevirt.AccessUnrevoked, Message: "the token lent from host cluster host was not revoked"},
		})
	}, nil
}

func TestAHostedLendHandsThePowerServiceOnlyItsNotRevokedWarning(t *testing.T) {
	t.Parallel()
	var reported []string
	lend := power.HostLend{Runtime: lifecycle.Runtime{Context: lifecycle.ContextIdentity{Name: "lab"}}, Cluster: "host", Namespace: "nested",
		Machine: "node-0", Digest: strings.Repeat("c", 64), Deadline: time.Minute, NotRevoked: func(message string) { reported = append(reported, message) }}
	_, back, err := hostedAccess{lender: warningLender{}, custody: &hostCustodyStub{found: true}}.LendHostAccess(context.Background(), lend)
	if err != nil {
		t.Fatal(err)
	}
	back()
	if !slices.Equal(reported, []string{"the token lent from host cluster host was not revoked"}) {
		t.Fatalf("NotRevoked received %q", reported)
	}
}
