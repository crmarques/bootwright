package lifecycle_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
)

func vsphereJourneyObject(kind api.Kind, name, spec string) api.Object {
	var native any
	decoder := json.NewDecoder(strings.NewReader(spec))
	decoder.UseNumber()
	if err := decoder.Decode(&native); err != nil {
		panic(err)
	}
	return api.NewObject(kind, name, api.Value{}, vsphereJourneyValue(native))
}

func vsphereJourneyValue(value any) api.Value {
	switch v := value.(type) {
	case map[string]any:
		fields := api.MapValue()
		for key, child := range v {
			fields = fields.With(key, vsphereJourneyValue(child))
		}
		return fields
	case []any:
		var values []api.Value
		for _, child := range v {
			values = append(values, vsphereJourneyValue(child))
		}
		return api.ListValue(values...)
	case string:
		return api.StringValue(v)
	case json.Number:
		return api.IntegerValue(string(v))
	}
	panic("unsupported journey value")
}

// vsphereJourneyCatalog is one anaconda-installed vSphere Machine beside the
// local controller.
func vsphereJourneyCatalog() api.Catalog {
	return api.NewCatalog([]api.Object{
		vsphereJourneyObject(api.Machine, "control", `{"os":{"provided":{}},"access":{"local":{}}}`),
		vsphereJourneyObject(api.Machine, "node", `{"hardware":{"providerRef":"virtual","profileRef":"large","nics":[{"name":"eth0","segmentRef":"private"}]},"os":{"install":{"profileRef":"linux","hostKeyRef":"node-key"}}}`),
		vsphereJourneyObject(api.MachineInstallProfile, "linux", `{"installer":{"anaconda":{}}}`),
		vsphereJourneyObject(api.InfraProvider, "virtual", `{"vsphere":{"vcenters":[{"server":"vc.example.test","port":8443,"credentialsRef":"login","trustBundleRef":"ca"}],"placements":[{"name":"site","server":"vc.example.test","datacenter":"/dc","computeCluster":"/dc/host/group","resourcePool":"/dc/host/group/Resources","datastore":"/dc/datastore/store","folder":"/dc/vm/guests"}],"machineProfiles":[{"name":"large","placementRef":"site","cpu":2,"memoryMiB":8192,"diskGiB":30}]},"segments":[{"name":"private","vsphere":{"portgroup":"/dc/network/private"}}]}`),
	})
}

const vcenterUUID = "00000000-0000-4000-a000-000000000001"

// vcenter is the vSphere adapter double over one vCenter. An apply records
// its creation intent through the attempt's prepared record, submits the
// clone, and is killed before it reports anything: the VM it submitted then
// exists, owned and in its creating phase, and only the intent names it.
type vcenter struct {
	mutex    sync.Mutex
	vm       bool
	calls    []string
	intents  []string
	pinned   []string
	request  vsphere.Request
	recorded json.RawMessage
}

func (v *vcenter) Run(ctx context.Context, run lifecycle.RunRequest) (lifecycle.RunResult, error) {
	v.mutex.Lock()
	defer v.mutex.Unlock()
	v.calls = append(v.calls, run.Operation)
	v.intents, v.pinned = append(v.intents, run.MaterialValues["intents"]), append(v.pinned, run.MaterialValues["pinned"])
	owner := v.request.Owner + ":" + run.MaterialValues["operation"]
	absent := vsphere.Evidence{Request: run.Digest, Answered: true, Absent: true, Postcondition: true, VCenterUUID: vcenterUUID,
		VMHome: "[store] node/node.vmx", StagingDatastoreRef: "datastore-5", Disks: []vsphere.Disk{}}
	switch run.Operation {
	case "apply":
		intent, _ := json.Marshal(vsphere.Intent{Block: v.request.Identity.Block, Datacenter: "datacenter-3", EventSince: vsphere.EventSince{Key: 4200, Time: "2026-01-02T12:03:05Z"},
			Folder: "group-v7", Name: v.request.Name, Owner: owner, Source: "create", VCenterUUID: vcenterUUID})
		if run.Prepare == nil || !run.PrepareRequired {
			return lifecycle.RunResult{}, errors.New("the apply was handed no required intent record")
		}
		if err := run.Prepare(ctx, intent); err != nil {
			return lifecycle.RunResult{}, err
		}
		v.recorded, v.vm = intent, true
		return lifecycle.RunResult{}, errors.New("the adapter was killed after it submitted the clone")
	case "destroy":
		v.vm = false
		return vsphereResult(absent)
	}
	if !v.vm {
		return vsphereResult(absent)
	}
	if run.MaterialValues["intents"] != "["+string(v.recorded)+"]" && run.MaterialValues["pinned"] == "{}" {
		return vsphereResult(vsphere.Evidence{Request: run.Digest, Disks: []vsphere.Disk{}})
	}
	return vsphereResult(vsphere.Evidence{Request: run.Digest, Answered: true, Owned: true, VCenterUUID: vcenterUUID,
		InstanceUUID: "00000000-0000-4000-a000-000000000002", MoRef: "vm-17", Owner: owner, Power: "poweredOff",
		VMHome: "[store] node/node.vmx", StagingDatastoreRef: "datastore-5",
		Disks: []vsphere.Disk{{Name: "root", Key: 2000, Backing: "[store] node/node.vmdk", UUID: strings.Repeat("a", 32), Datastore: "datastore-1"}}})
}

func vsphereResult(evidence vsphere.Evidence) (lifecycle.RunResult, error) {
	data, err := json.Marshal(evidence)
	return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: data}, err
}

func (v *vcenter) took() ([]string, []string, []string) {
	v.mutex.Lock()
	defer v.mutex.Unlock()
	calls, intents, pinned := v.calls, v.intents, v.pinned
	v.calls, v.intents, v.pinned = nil, nil, nil
	return calls, intents, pinned
}

func holdVCenterSecrets(journey *lifecycle.CapabilityJourney) {
	journey.Holding("login", secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("provisioner"), secrets.PasswordPart: []byte("secret")}))
	journey.Holding("ca", secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte("-----BEGIN CERTIFICATE-----\n")}))
}

// An apply killed after it recorded its creation intent and submitted the
// clone leaves no evidence of the VM, only its intent. The destroy that
// follows reads the VM from that intent alone, resolves the unknown apply to
// the VM in its creating phase, removes exactly that VM and completes.
func TestAKilledVSphereApplyAfterSubmissionIsDestroyedFromItsIntent(t *testing.T) {
	t.Parallel()
	catalog := vsphereJourneyCatalog()
	requests, err := vsphere.Requests(catalog, "control", lifecycle.JourneyContext, lifecycle.JourneyOwnershipID)
	if err != nil || len(requests) != 1 {
		t.Fatalf("requests %+v (%v)", requests, diagnostics.Of(err))
	}
	adapter := &vcenter{request: requests[0]}
	capability := vsphere.NewMachine(adapter)
	plan, err := capability.Plan(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "control", Context: lifecycle.ContextIdentity{Name: lifecycle.JourneyContext, OwnershipID: lifecycle.JourneyOwnershipID}})
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan %+v (%v)", plan, diagnostics.Of(err))
	}
	plan.Definitions[0].Family = ""
	journey := lifecycle.NewCapabilityJourney(t, capability,
		lifecycle.CapabilityBinding{Kind: vsphere.Kind, Implementation: vsphere.Implementation, Family: reconciliation.ManagedMachineFamily}, plan).WithContextOwnership()
	holdVCenterSecrets(journey)
	block := plan.Definitions[0].ID
	_, err = journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
	calls, _, _ := adapter.took()
	if err == nil || len(calls) == 0 || calls[len(calls)-1] != "apply" || slices.Contains(calls[:len(calls)-1], "apply") {
		t.Fatalf("the killed apply ran %v (%v)", calls, diagnostics.Of(err))
	}
	records := journey.Records(t, block)
	if len(records) != 1 || string(records[0].Preparation) != string(adapter.recorded) || len(records[0].Evidence) != 0 && string(records[0].Evidence) != "null" ||
		records[0].Effect != reconciliation.EffectUnknown {
		t.Fatalf("the killed apply recorded %s effect %s evidence %s, want only its intent", records[0].Preparation, records[0].Effect, records[0].Evidence)
	}
	holdVCenterSecrets(journey)
	result, err := journey.Service.Destroy(context.Background(), lifecycle.DestroyRequest{
		ContextName: lifecycle.JourneyContext, Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true,
	})
	if err != nil || result.Receipt.Verb != "destroy" || result.Receipt.State != "done" {
		t.Fatalf("the destroy = %+v (%v)", result, diagnostics.Of(err))
	}
	calls, intents, pinned := adapter.took()
	if calls[len(calls)-1] != "destroy" || slices.Contains(calls[:len(calls)-1], "destroy") || slices.Contains(calls, "apply") || adapter.vm {
		t.Fatalf("the destroy ran %v and left the VM %v", calls, adapter.vm)
	}
	recorded := "[" + string(adapter.recorded) + "]"
	for index, call := range calls {
		if call == "observe" && pinned[index] == "{}" && intents[index] != recorded {
			t.Fatalf("observation %d of %v read without the apply's intent: %s", index, calls, intents[index])
		}
	}
	var held vsphere.Evidence
	if err := json.Unmarshal([]byte(pinned[len(pinned)-1]), &held); err != nil || !held.Owned || held.MoRef != "vm-17" || held.Postcondition {
		t.Fatalf("the removal was pinned to %s (%v), want the creating VM read from the intent", pinned[len(pinned)-1], err)
	}
	if reservations := journey.Reservations(); len(reservations) != 0 {
		t.Fatalf("the completed removal kept %v", reservations)
	}
}
