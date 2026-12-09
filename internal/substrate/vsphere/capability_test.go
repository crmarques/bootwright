package vsphere

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

func object(kind api.Kind, name, spec string) api.Object {
	var native any
	decoder := json.NewDecoder(strings.NewReader(spec))
	decoder.UseNumber()
	if err := decoder.Decode(&native); err != nil {
		panic(err)
	}
	return api.NewObject(kind, name, api.Value{}, fixtureValue(native))
}

func fixtureValue(value any) api.Value {
	switch v := value.(type) {
	case map[string]any:
		fields := api.MapValue()
		for key, child := range v {
			fields = fields.With(key, fixtureValue(child))
		}
		return fields
	case []any:
		var values []api.Value
		for _, child := range v {
			values = append(values, fixtureValue(child))
		}
		return api.ListValue(values...)
	case string:
		return api.StringValue(v)
	case json.Number:
		return api.IntegerValue(string(v))
	default:
		panic("unsupported fixture value")
	}
}

func declarationCatalog(installer string) api.Catalog {
	return api.NewCatalog([]api.Object{
		object(api.Machine, "control", `{"os":{"provided":{}},"access":{"local":{}}}`),
		object(api.Machine, "node", `{"hardware":{"providerRef":"virtual","profileRef":"large","nics":[{"name":"eth0","segmentRef":"trunk","macAddress":"00:50:56:01:02:03"},{"name":"eth1","segmentRef":"private"}]},"os":{"install":{"profileRef":"linux","hostKeyRef":"node-key"}}}`),
		object(api.MachineInstallProfile, "linux", `{"installer":{"`+installer+`":{}}}`),
		object(api.Network, "guest", `{"vlan":93}`),
		object(api.InfraProvider, "virtual", `{"vsphere":{"vcenters":[{"server":"vc.example.test","port":8443,"credentialsRef":"login","trustBundleRef":"ca"}],"placements":[{"name":"site","server":"vc.example.test","datacenter":"/dc","computeCluster":"/dc/host/group","resourcePool":"/dc/host/group/Resources","datastore":"/dc/datastore/store","folder":"/dc/vm/guests"}],"machineProfiles":[{"name":"large","placementRef":"site","cpu":2,"memoryMiB":8192,"diskGiB":30,"tpm":{},"template":"/dc/vm/templates/linux","dataDisks":[{"name":"data","sizeGiB":45}]}]},"segments":[{"name":"trunk","mtu":9000,"taggedNetworkRefs":["guest"],"vsphere":{"portgroup":"/dc/network/trunk"}},{"name":"private","vsphere":{"portgroup":"/dc/network/private"}}]}`),
	})
}

const ownership = "ctx-cccccccccccccccccccccccccccccccc"

func declaration(t *testing.T, installer string) Request {
	t.Helper()
	requests, err := Requests(declarationCatalog(installer), "control", "sample", ownership)
	if err != nil || len(requests) != 1 {
		t.Fatalf("requests: %v, %v", requests, err)
	}
	return requests[0]
}

func TestStandaloneRequestsGolden(t *testing.T) {
	for _, installer := range []string{"anaconda", "templateClone"} {
		r := declaration(t, installer)
		if r.Name == "" || r.Interfaces[0].MACAddress != "00:50:56:01:02:03" || !strings.HasPrefix(r.Interfaces[1].MACAddress, "00:50:56:") || r.Interfaces[1].MACAddress > "00:50:56:3f:ff:ff" ||
			r.Interfaces[0].MTU != 9000 || len(r.Interfaces[0].TaggedVLANs) != 1 || r.Interfaces[0].TaggedVLANs[0] != 93 || r.Template != "" != (installer == "templateClone") {
			t.Fatalf("wrong lowered request: %+v", r)
		}
		data, err := r.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		matchesGolden(t, installer, data, false)
		original, err := os.ReadFile(filepath.Join("testdata", installer+".golden"))
		if err != nil {
			t.Fatal(err)
		}
		var compact bytes.Buffer
		if err = json.Compact(&compact, original); err != nil {
			t.Fatal(err)
		}
		if _, err = DecodeRequest(compact.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
}

const operationID = "apply-17"

func fixture(t *testing.T) (Request, lifecycle.Execution, Evidence) {
	t.Helper()
	r := declaration(t, "anaconda")
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	b := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: r.Identity.Block, Kind: Kind, Object: "node", Implementation: Implementation, Request: data}, RequestDigest: digest}
	e := lifecycle.Execution{Context: "sample", ApplyOperation: operationID, ApplyRegistered: "2026-01-02T12:03:04Z", Block: b}
	observed := Evidence{Request: digest, Answered: true, Owned: true, Postcondition: true, VCenterUUID: "00000000-0000-4000-a000-000000000001", InstanceUUID: "00000000-0000-4000-a000-000000000002", MoRef: "vm-17", Owner: r.Owner + ":" + operationID, Power: "poweredOff", VMHome: "[store] node/node.vmx", StagingDatastoreRef: "datastore-5",
		Disks: []Disk{{Name: "root", Key: 2000, Backing: "[store] node/root.vmdk", UUID: strings.Repeat("a", 32), Datastore: "datastore-1"}, {Name: "data", Key: 2001, Backing: "[store] node/data.vmdk", UUID: strings.Repeat("b", 32), Datastore: "datastore-1"}}}
	return r, e, observed
}

type fakeRunner struct {
	e     Evidence
	calls []lifecycle.RunRequest
}

func (f *fakeRunner) Run(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
	f.calls = append(f.calls, r)
	data, _ := json.Marshal(f.e)
	return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: data}, nil
}

func TestEveryCapabilityDeadlineCoversItsFrozenBudgets(t *testing.T) {
	r, e, obs := fixture(t)
	f := &fakeRunner{e: obs}
	if _, err := NewMachine(f).Apply(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	b := r.Budgets
	work := time.Duration(b.CreateSeconds+b.Tasks*b.TaskSeconds+b.OverheadSeconds) * time.Second
	grace := time.Duration(b.CancelSeconds+vcenterRequestSeconds) * time.Second
	if f.calls[0].Deadline != work+grace || f.calls[0].Grace != grace || r.Bound().Ceiling != lifecycle.MaxDeadline {
		t.Fatalf("VM deadline %s grace %s, want %s and %s", f.calls[0].Deadline, f.calls[0].Grace, work+grace, grace)
	}
	data, _ := r.Canonical()
	bound, err := NewMachine(f).RunBound(reconciliation.BlockDefinition{Request: data})
	if err != nil || bound.Deadline() != work+grace {
		t.Fatalf("run bound %+v (%v)", bound, err)
	}
	r.Budgets.Tasks = 0
	if data, _ = r.Canonical(); func() error { _, err := DecodeRequest(data); return err }() == nil {
		t.Fatal("a request without a task budget decoded")
	}
}

func TestAFrozenOwnerFromAnotherIncarnationCannotReachTheAdapter(t *testing.T) {
	r, e, observed := fixture(t)
	r.Identity.OwnershipID = "ctx-dddddddddddddddddddddddddddddddd"
	canonical, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block.Request = canonical
	runner := &fakeRunner{e: observed}
	if _, err := NewMachine(runner).Apply(t.Context(), e); err == nil || len(runner.calls) != 0 {
		t.Fatalf("the request's inconsistent incarnation reached %d runs, error %v", len(runner.calls), err)
	}
}

func TestMutationsAreBoundToTheOriginalVMAndOwnedDisks(t *testing.T) {
	r, e, obs := fixture(t)
	f := &fakeRunner{e: obs}
	c := NewMachine(f)
	if _, err := c.Destroy(t.Context(), e); err == nil || len(f.calls) != 0 {
		t.Fatal("unproved removal reached the runner")
	}
	result, err := c.Apply(t.Context(), e)
	if err != nil {
		t.Fatal(err)
	}
	e.PreviousEvidence = result.Evidence
	proof := lifecycle.BlockEvidence{Implementation: Implementation, Object: "node", Operation: operationID, State: reconciliation.BlockDone, Verb: reconciliation.Apply, Block: e.Block, Evidence: result.Evidence}
	identity, ok, err := PinnedIdentity("node", []lifecycle.BlockEvidence{proof})
	if err != nil || !ok || identity.UUID != obs.VCenterUUID || !strings.Contains(identity.Serial, obs.MoRef) {
		t.Fatalf("pin: %+v %v", identity, err)
	}
	var portPin pin
	if err := json.Unmarshal([]byte(identity.Serial), &portPin); err != nil || !slices.Equal(portPin.Disks, obs.Disks) {
		t.Fatalf("installation or power port lacks the original VMDK identities: %v", err)
	}
	for _, change := range []func(*Evidence){
		func(o *Evidence) { o.VCenterUUID = "00000000-0000-4000-a000-000000000009" },
		func(o *Evidence) { o.MoRef = "vm-19" }, func(o *Evidence) { o.InstanceUUID = "00000000-0000-4000-a000-000000000009" },
		func(o *Evidence) { o.Owner = r.Owner + ":foreign" }, func(o *Evidence) { o.Foreign = true },
		func(o *Evidence) { o.Disks[0].Datastore = "datastore-2" }, func(o *Evidence) { o.Disks = o.Disks[:1] }, func(o *Evidence) { o.Disks[0].UUID = o.Disks[1].UUID },
	} {
		f.e = obs
		f.e.Disks = append([]Disk(nil), obs.Disks...)
		change(&f.e)
		if got, err := c.Apply(t.Context(), e); err == nil || got.Outcome.Settled() {
			t.Fatalf("substituted VM or disk succeeded: %+v", f.e)
		}
	}
	f.e = Evidence{Request: obs.Request, Answered: true, Postcondition: true, Absent: true, VCenterUUID: obs.VCenterUUID, VMHome: obs.VMHome, StagingDatastoreRef: obs.StagingDatastoreRef, Disks: []Disk{}}
	if _, err := c.Destroy(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	run := f.calls[len(f.calls)-1]
	if run.MaterialValues["pinned"] != string(e.PreviousEvidence) || run.MaterialValues["operation"] != operationID || len(run.Materials) != 3 {
		t.Fatalf("removal lost pinned identity or private material files: %+v", run)
	}
	classes, err := c.SecretClasses(e.Block)
	if err != nil || classes["login"] != secrets.AccessCredential || classes["ca"] != secrets.TrustAnchor || classes.Add(secrets.EffectMaterial, "login")["login"] != secrets.EffectMaterial {
		t.Fatal("credential rebind escaped its access-only scope")
	}
}

func TestPartialCreationIsReplayableAndUnansweredReadsAreUnknown(t *testing.T) {
	_, e, obs := fixture(t)
	f := &fakeRunner{e: obs}
	f.e.Postcondition = false
	c := NewMachine(f)
	got, err := c.Observe(t.Context(), e)
	if err != nil || got.Effect != reconciliation.EffectPartial {
		t.Fatalf("partial observation: %+v %v", got, err)
	}
	e.PreviousEvidence = got.Evidence
	f.e.Postcondition = true
	if _, err := c.Apply(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	f.e.Answered = false
	got, _ = c.ObserveRemoval(t.Context(), e)
	if got.Effect != reconciliation.EffectUnknown {
		t.Fatal("an unanswered vCenter was reported absent")
	}
}

func TestInterruptedDiskRetirementContinuesOnlyRemoval(t *testing.T) {
	_, e, obs := fixture(t)
	e.PreviousEvidence, _ = json.Marshal(obs)
	runner := &fakeRunner{e: obs}
	runner.e.Postcondition, runner.e.Retiring = false, true
	capability := NewMachine(runner)
	partial, err := capability.ObserveRemoval(t.Context(), e)
	if err != nil || partial.Effect != reconciliation.EffectPartial {
		t.Fatalf("observation after disk retirement: %+v (%v)", partial, err)
	}
	e.PreviousEvidence = partial.Evidence
	probe := lifecycle.Probe{ApplyOperation: e.ApplyOperation, Context: e.Context, Block: e.Block, PreviousEvidence: partial.Evidence}
	if q, err := capability.Quiescent(t.Context(), probe); err != nil || q.State != lifecycle.Quiescent {
		t.Fatalf("cannot continue removal of the stopped VM: %+v (%v)", q, err)
	}
	calls := len(runner.calls)
	if _, err := capability.Apply(t.Context(), e); err == nil || len(runner.calls) != calls {
		t.Fatal("apply reached a retiring VM")
	}
	runner.e = Evidence{Request: obs.Request, VCenterUUID: obs.VCenterUUID, VMHome: obs.VMHome, StagingDatastoreRef: obs.StagingDatastoreRef,
		Answered: true, Absent: true, Postcondition: true, Disks: []Disk{}}
	if _, err := capability.Destroy(t.Context(), e); err != nil {
		t.Fatalf("retirement could not resume: %v", err)
	}
}

func TestPartialCloneRootCanOnlyResumeWithTheSameRoot(t *testing.T) {
	r, e, observed := fixture(t)
	r.Template = "/dc/vm/templates/linux"
	e.Block.Request, _ = r.Canonical()
	rootOnly := observed
	rootOnly.Disks = observed.Disks[:1]
	rootOnly.Postcondition = false
	runner := &fakeRunner{e: rootOnly}
	c := NewMachine(runner)
	partial, err := c.Observe(t.Context(), e)
	if err != nil || partial.Effect != reconciliation.EffectPartial {
		t.Fatalf("powered-off clone root observation: %+v, %v", partial, err)
	}
	e.PreviousEvidence = partial.Evidence
	before := len(runner.calls)
	if _, err := c.Destroy(t.Context(), e); err == nil || len(runner.calls) != before+1 || runner.calls[before].MaterialValues["pinned"] != string(partial.Evidence) {
		t.Fatal("a partial clone root was not taken back through its pinned receipt, or an unproved absence passed")
	}
	runner.e = observed
	if _, err := c.Apply(t.Context(), e); err != nil {
		t.Fatalf("cannot resume creation with original root: %v", err)
	}
	runner.e.Disks = slices.Clone(observed.Disks)
	runner.e.Disks[0].Key++
	if _, err := c.Apply(t.Context(), e); err == nil {
		t.Fatal("accepted substituted clone root")
	}
	runner.e = rootOnly
	runner.e.Power = "poweredOn"
	if got, _ := c.Observe(t.Context(), e); got.Effect != reconciliation.EffectUnknown {
		t.Fatal("a running partially configured clone authorized continuation")
	}
}

func TestDestroyReportsOnlyTheProvedRetainedVMConfiguration(t *testing.T) {
	_, execution, owned := fixture(t)
	owned.VMHome = "[store] " + strings.Repeat("long-directory/", 36) + "guest-Ω/config.vmx"
	execution.PreviousEvidence, _ = json.Marshal(owned)
	absent := Evidence{Request: owned.Request, VCenterUUID: owned.VCenterUUID, StagingDatastoreRef: owned.StagingDatastoreRef,
		VMHome: owned.VMHome, Absent: true, Answered: true, Postcondition: true, Disks: []Disk{}}
	runner := &fakeRunner{e: absent}
	c := NewMachine(runner)
	var lines []string
	var note string
	execution.Log = func(_ context.Context, record operationstore.LogRecord) error {
		if record.Event != "retained-vm-home" || record.Block != execution.Block.ID || len(record.Detail) > 512 {
			t.Fatalf("unexpected VM home log event: %+v", record)
		}
		lines = append(lines, record.Detail)
		return nil
	}
	execution.Progress = func(_ context.Context, group, status string, detail lifecycle.ByteProgress) {
		if group != "verify-absent" || status != "ok" {
			t.Fatalf("unexpected VM home progress: %s %s", group, status)
		}
		note = detail.Note
	}
	if _, err := c.Destroy(t.Context(), execution); err != nil {
		t.Fatal(err)
	}
	quoted := strconv.QuoteToASCII(owned.VMHome)
	if len(lines) < 2 || strings.Join(lines, "") != quoted || note != "Retained VM configuration "+quoted {
		t.Fatalf("retained VM configuration differs: %q, %q", lines, note)
	}
	execution.Operation, execution.Resolution, lines, note = "destroy-op", 1, nil, ""
	if got, err := c.ObserveRemoval(t.Context(), execution); err != nil || got.Effect != reconciliation.EffectCompleted || strings.Join(lines, "") != quoted {
		t.Fatalf("a resolved destroy lost its retained home: %q, %v", lines, err)
	}
	execution.Resolution = 0
	for _, home := range []string{"[store] another/guest.vmx", "", "[store] invalid\nname.vmx"} {
		runner.e.VMHome, lines, note = home, nil, ""
		if _, err := c.Destroy(t.Context(), execution); err == nil || len(lines) != 0 || note != "" {
			t.Fatalf("destroy reported an unproved configuration %q", home)
		}
	}
}

func TestRefusedNetworkOrTemplateDoesNotProduceAPartialMachineBatch(t *testing.T) {
	base := declarationCatalog("templateClone")
	provider, _ := base.Find(api.InfraProvider, "virtual")
	profile := provider.Spec().Get("vsphere", "machineProfiles").Items()[0]
	for _, tc := range []struct {
		name    string
		replace api.Object
		reason  string
	}{
		{"missing portgroup", provider.WithSpec(provider.Spec().With("segments", api.ListValue())), "no portgroup"},
		{"tagged network without VLAN", object(api.Network, "guest", "{}"), "requires a VLAN"},
		{"missing template", provider.WithSpec(provider.Spec().WithPath(api.ListValue(profile.Without("template")), "vsphere", "machineProfiles")), "requires an inventory template"},
		{"unknown installer", object(api.MachineInstallProfile, "linux", "{}"), "require an Anaconda ISO or template clone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := base.Objects()
			for i, existing := range objects {
				if existing.Identity() == tc.replace.Identity() {
					objects[i] = tc.replace
				}
			}
			requests, err := Requests(api.NewCatalog(objects), "control", "sample", ownership)
			issues := diagnostics.Of(err)
			if len(requests) != 0 || len(issues) != 1 || issues[0].Code != "api.invariant" || !strings.Contains(issues[0].Message, tc.reason) {
				t.Fatalf("expected %q without any requests, got %d requests and %+v", tc.reason, len(requests), issues)
			}
		})
	}
}

func TestSharedDerivedMACDoesNotProduceAPartialMachineBatch(t *testing.T) {
	const context = "sample"
	base := declarationCatalog("templateClone")
	guest, _ := base.Find(api.Machine, "node")
	mac := substrate.NICAddress(substrate.ArmVSphere, context, guest, "eth1")
	nics := guest.Spec().Get("hardware", "nics").Items()
	nics[0] = nics[0].With("macAddress", api.StringValue(mac))
	peer := api.NewObject(api.Machine, "peer", api.Value{}, guest.Spec().WithPath(api.ListValue(nics...), "hardware", "nics"))
	requests, err := Requests(api.NewCatalog(append(base.Objects(), peer)), "control", context, ownership)
	issues := diagnostics.Of(err)
	if len(requests) != 0 || len(issues) != 1 || issues[0].Code != "substrate.nic-mac-shared" {
		t.Fatalf("colliding Machines produced %d requests and %+v", len(requests), issues)
	}
}

func TestRemovalReportsLiveStoppedAndUnprovedMachinePower(t *testing.T) {
	_, execution, owned := fixture(t)
	pin, err := json.Marshal(owned)
	if err != nil {
		t.Fatal(err)
	}
	probe := lifecycle.Probe{ApplyOperation: execution.ApplyOperation, Context: execution.Context, Block: execution.Block, PreviousEvidence: pin}
	for _, tc := range []struct {
		power, want string
		answered    bool
	}{
		{"poweredOn", lifecycle.Live, true},
		{"suspended", lifecycle.Live, true},
		{"poweredOff", lifecycle.Quiescent, true},
		{"poweredOff", lifecycle.Unproved, false},
	} {
		reading := owned
		reading.Power, reading.Answered = tc.power, tc.answered
		f := &fakeRunner{e: reading}
		capability := NewMachine(f)
		q, err := capability.StartPower(t.Context(), probe)
		if err != nil || q.State != tc.want || len(f.calls) != 1 || f.calls[0].Operation != "observe" {
			t.Fatalf("power %s, answered %v: %+v (%v)", tc.power, tc.answered, q, err)
		}
		if tc.want == lifecycle.Live && q.Stop != "bootwright machine stop --context sample --name node" {
			t.Fatalf("live Machine has no actionable stop: %+v", q)
		}
	}
}

// C03-F01: an apply that stopped in the creating phase leaves an owned VM that
// its removal reads as partial and takes back, never naming an apply.
func TestARemovalTakesBackAVMItsApplyLeftCreating(t *testing.T) {
	_, e, obs := fixture(t)
	creating := obs
	creating.Postcondition = false
	runner := &fakeRunner{e: creating}
	capability := NewMachine(runner)
	if _, err := capability.Destroy(t.Context(), e); err == nil || strings.Contains(diagnostics.Of(err)[0].Remediation, "apply") || len(runner.calls) != 0 {
		t.Fatalf("a removal with no recorded VM = %v, calls %d", diagnostics.Of(err), len(runner.calls))
	}
	partial, err := capability.ObserveRemoval(t.Context(), lifecycle.Execution{Context: e.Context, ApplyOperation: e.ApplyOperation, ApplyRegistered: e.ApplyRegistered, Block: e.Block, PreviousEvidence: mustJSON(t, creating)})
	if err != nil || partial.Effect != reconciliation.EffectPartial {
		t.Fatalf("removal reading of a creating VM: %+v (%v)", partial, err)
	}
	e.PreviousEvidence = partial.Evidence
	probe := lifecycle.Probe{ApplyOperation: e.ApplyOperation, Context: e.Context, Block: e.Block, PreviousEvidence: partial.Evidence}
	if q, err := capability.Quiescent(t.Context(), probe); err != nil || q.State != lifecycle.Quiescent {
		t.Fatalf("the stopped creating VM blocks its removal: %+v (%v)", q, err)
	}
	runner.e = Evidence{Request: obs.Request, VCenterUUID: obs.VCenterUUID, VMHome: obs.VMHome, StagingDatastoreRef: obs.StagingDatastoreRef,
		Answered: true, Absent: true, Postcondition: true, Disks: []Disk{}}
	calls := len(runner.calls)
	if _, err := capability.Destroy(t.Context(), e); err != nil || len(runner.calls) != calls+1 || runner.calls[calls].Operation != "destroy" ||
		runner.calls[calls].MaterialValues["pinned"] != string(partial.Evidence) {
		t.Fatalf("the creating VM was not taken back: %v", diagnostics.Of(err))
	}
	runner.e = Evidence{Request: obs.Request, VCenterUUID: obs.VCenterUUID, Answered: true}
	if q, _ := capability.Quiescent(t.Context(), lifecycle.Probe{ApplyOperation: e.ApplyOperation, Context: e.Context, Block: e.Block}); q.State != lifecycle.Unproved ||
		!strings.Contains(q.Reason, "no task still creates it") {
		t.Fatalf("a vCenter that proved nothing, such as a clone task still running, = %+v", q)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A refusal raised before the adapter runs has its own stop of certainty none,
// so its attempt records failed; one raised after the adapter ran stays
// unproved, so its attempt records unknown and is observed before any retry.
func TestARefusalBeforeTheAdapterIsSplitFromOneAfterIt(t *testing.T) {
	r, e, obs := fixture(t)
	f := &fakeRunner{e: obs}
	c := NewMachine(f)
	result, err := c.Destroy(t.Context(), e)
	found := diagnostics.Of(err)
	if len(f.calls) != 0 || len(found) != 1 || found[0].Code != refused.Code || found[0].Certainty != diagnostics.CertaintyNone || result.Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("a removal with no recorded VM refused as %+v (%s)", found, result.Outcome)
	}
	f.e = obs
	f.e.Owner = r.Owner + ":foreign"
	result, err = c.Apply(t.Context(), e)
	found = diagnostics.Of(err)
	if len(f.calls) != 1 || len(found) != 1 || found[0].Code != unproved.Code || result.Outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("a foreign receipt after the adapter refused as %+v (%s)", found, result.Outcome)
	}
	for _, stop := range Stops() {
		if (stop.Code == refused.Code) != (stop.Certainty == diagnostics.CertaintyNone) {
			t.Fatalf("stop %s has certainty %s", stop.Code, stop.Certainty)
		}
	}
}

// C03-F04: the removal names what vsphere_machine.py destroy also sweeps, the
// staged installer ISO and the guestinfo seed, each with its impact, and keeps
// every disk attached after its recorded ones by device name.
func TestAVSphereRemovalNamesItsMediaAndSeedSweepAndKeepsLateDisks(t *testing.T) {
	r := declaration(t, "anaconda")
	removal := actions(reconciliation.Destroy, r)
	for _, impact := range []string{"remove-staged-media " + r.Name, "clear-guestinfo-seed " + r.Name, "remove-recorded-vmdks " + r.Name, "retain-vm-home " + r.Name} {
		if !slices.Contains(removal.Impacts, impact) {
			t.Errorf("the removal impacts %q lack %q", removal.Impacts, impact)
		}
	}
	want := map[string]string{
		"the installer ISO staged for " + r.Name:                                    reconciliation.DispositionRemoved,
		"the guestinfo seed of " + r.Name:                                           reconciliation.DispositionRemoved,
		"the disks attached to " + r.Name + " beyond its recorded disks root, data": reconciliation.DispositionRetained,
	}
	for _, effect := range removal.Effects {
		if kind, named := want[effect.Object]; named && kind == effect.Disposition.Kind {
			delete(want, effect.Object)
		}
	}
	if len(want) != 0 {
		t.Fatalf("the removal effects %+v lack %v", removal.Effects, want)
	}
	if apply := actions(reconciliation.Apply, r); len(apply.Effects) != 0 || len(apply.Impacts) != 1 {
		t.Fatalf("the apply reads %+v", apply)
	}
}

func TestTheMachineValidatesItsOwnEvidence(t *testing.T) {
	_, e, obs := fixture(t)
	f := &fakeRunner{e: obs}
	c := NewMachine(f)
	applied, err := c.Apply(t.Context(), e)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := c.Observe(t.Context(), e)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation %+v (%v)", observed, err)
	}
	e.PreviousEvidence = applied.Evidence
	f.e = Evidence{Request: obs.Request, Answered: true, Postcondition: true, Absent: true, VCenterUUID: obs.VCenterUUID, VMHome: obs.VMHome, StagingDatastoreRef: obs.StagingDatastoreRef, Disks: []Disk{}}
	destroyed, err := c.Destroy(t.Context(), e)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := c.ObserveRemoval(t.Context(), e)
	if err != nil || removed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("removal observation %+v (%v)", removed, err)
	}
	for name, c := range map[string]struct {
		verb reconciliation.Verb
		data json.RawMessage
	}{
		"apply": {reconciliation.Apply, applied.Evidence}, "observe": {reconciliation.Apply, observed.Evidence},
		"destroy": {reconciliation.Destroy, destroyed.Evidence}, "observe removal": {reconciliation.Destroy, removed.Evidence},
	} {
		if err := NewMachine(nil).ValidateEvidence(e.Block, c.verb, c.data); err != nil {
			t.Fatalf("own %s evidence refused: %v", name, err)
		}
	}
	other := e.Block
	other.RequestDigest = strings.Repeat("b", 64)
	creating := obs
	creating.Postcondition = false
	for name, c := range map[string]struct {
		block reconciliation.Block
		verb  reconciliation.Verb
		data  json.RawMessage
	}{
		"undecodable":       {e.Block, reconciliation.Apply, json.RawMessage("[")},
		"unknown member":    {e.Block, reconciliation.Apply, append(applied.Evidence[:len(applied.Evidence)-1:len(applied.Evidence)-1], `,"extra":1}`...)},
		"another request":   {other, reconciliation.Apply, applied.Evidence},
		"another removal":   {other, reconciliation.Destroy, destroyed.Evidence},
		"a creating VM":     {e.Block, reconciliation.Apply, mustJSON(t, creating)},
		"a present VM gone": {e.Block, reconciliation.Destroy, applied.Evidence},
		"an absent VM made": {e.Block, reconciliation.Apply, destroyed.Evidence},
		"nil apply":         {e.Block, reconciliation.Apply, nil},
		"nil destroy":       {e.Block, reconciliation.Destroy, nil},
	} {
		if NewMachine(nil).ValidateEvidence(c.block, c.verb, c.data) == nil {
			t.Fatalf("%s evidence accepted", name)
		}
	}
}
