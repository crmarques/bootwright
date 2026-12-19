package providers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

const testConsumer = "0f0e0d0c-0b0a-4908-8706-050403020100"

type journalMap map[string]map[string][]byte

func (j journalMap) Outputs(producer, attempt string) (map[string][]byte, error) {
	return j[producer+"@"+attempt], nil
}

func (j journalMap) SaveOutputs(producer, attempt string, parts map[string][]byte) error {
	j[producer+"@"+attempt] = parts
	return nil
}

type removalRunner struct {
	t            *testing.T
	bmc          *controller
	books        []string
	vars         object
	refusal      error
	registration object
	omitRelease  bool
}

func (f *removalRunner) Local(_ context.Context, bk runner.Book, vars any) ([]byte, error) {
	v := vars.(map[string]any)
	switch bk.Path {
	case "machine/power.yml":
		verb := textField(v["bootwright_machine_power_request"].(object), "verb")
		f.books = append(f.books, "power "+verb)
		f.bmc.powered = verb == "start"
		power := map[bool]string{true: "on", false: "off"}[f.bmc.powered]
		return json.Marshal(object{"evidence": object{"request": v["bootwright_machine_power_digest"], "machine": "node", "power": power, "postcondition": true}})
	case "managedos/install_destroy.yml":
		f.books = append(f.books, bk.Path)
		f.vars = v
		if f.refusal != nil {
			return nil, f.refusal
		}
		return json.Marshal(object{"evidence": object{"request": v["bootwright_os_install_digest"], "absent": true, "postcondition": true, "registration": f.registration, "accessReleased": !f.omitRelease && v["bootwright_os_install_values"].(object)["releaseAccess"] == true}})
	case "managedos/erase_destroy.yml", "managedos/erase_observe.yml":
		f.books = append(f.books, bk.Path)
		return json.Marshal(object{"evidence": object{"version": "physical-erase-v1", "request": v["bootwright_physical_erase_digest"], "prepared": false, "removed": false}})
	}
	f.t.Fatal("unexpected playbook", bk.Path)
	return nil, nil
}

func (f *removalRunner) Prepared(context.Context, runner.Book, any, func([]byte) error) ([]byte, error) {
	f.t.Fatal("removal prepared an apply")
	return nil, nil
}

type removalRig struct {
	d       osInstall
	run     *removalRunner
	bmc     *controller
	journal journalMap
	job     osJob
	s       plan.Step
	r       engine.Record
}

func newRemovalRig(t *testing.T, registered bool) removalRig {
	t.Helper()
	bmc := &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01"}
	host := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc.example.test/redfish/v1/Systems/1", CredentialsRef: "bmc", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: bmc.mac}}}
	read := func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("test"), "password": []byte("fake")}, map[string][]byte{"ca.crt": []byte("synthetic")}, nil
	}
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{OnRemoval: "metadataClear"}}
	s := plan.Step{ID: "Machine/node", Object: "Machine/node", Action: "destroy", Request: strings.Repeat("a", 64)}
	h := newPhysical(workspace.Store{Root: t.TempDir()}, "ctx-"+strings.Repeat("0", 32), s.Object, hw, host, bmc, read)
	h.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	proof, err := h.inspect(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	h.proof = proof
	run := &removalRunner{t: t, bmc: bmc, registration: object{"consumer": testConsumer, "state": "unregistered"}}
	journal := journalMap{}
	d := osInstall{runtime: &runtime{active: workspace.Context{Name: "lab", ID: "ctx-" + strings.Repeat("0", 32)}}, hardware: h, run: run, outputs: journal, name: "node", m: &api.MachineSpec{Hardware: hw}}
	job := osJob{hash: strings.Repeat("b", 64), root: inspectedDisk{Serial: "alpha", WWN: "0x5000000000000001", Size: 8192},
		values: object{"marker": "{}", "creator": "op-install"},
		parts:  map[string][]byte{"fleetIdentity": []byte("fleet"), "controllerUser": []byte("test"), "controllerPassword": []byte("fake"), "rhsmActivationKey": []byte("secret")}}
	job.request = object{"identity": object{"object": "node"}, "address": "192.0.2.10"}
	id := proof.Identity()
	r := engine.Record{Object: s.Object, Request: s.Request, Identity: id, Creator: "op-install", Attempt: 1, Outcome: "retiring", RetirementID: "op-destroy",
		Receipts: []engine.Receipt{{Kind: "RootDisk", Name: job.root.receiptName(), UID: job.root.WWN, Basis: id}}}
	if registered {
		job.request["registration"] = object{"satellite": object{"hostname": "satellite.example.test"}}
		r.Receipts = append(r.Receipts, consumerReceipt(job.request, testConsumer, id)...)
	}
	keys, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	journal[s.ID+"/installation@"+attempt(r)] = keys
	return removalRig{d: d, run: run, bmc: bmc, journal: journal, job: job, s: s, r: r}
}

func (rig removalRig) remove(t *testing.T) (engine.Observation, error) {
	t.Helper()
	return rig.d.removeInstalled(t.Context(), rig.s, rig.r, rig.job, rig.d.hardware.proof, true)
}

// Proves: OS-32, OS-45
func TestInstallRecordsRegisteredConsumer(t *testing.T) {
	request := object{"registration": object{}}
	consumer, err := registeredConsumer(request, object{"registration": object{"consumer": testConsumer, "state": "owned"}})
	if err != nil || consumer != testConsumer {
		t.Fatal(consumer, err)
	}
	for _, registration := range []object{{}, {"consumer": testConsumer, "state": "pending"}, {"consumer": "not-a-uuid", "state": "owned"}} {
		if _, err := registeredConsumer(request, object{"registration": registration}); !errors.Is(err, installUnverified) {
			t.Fatal("accepted an unproved registration", registration)
		}
	}
	if consumer, err := registeredConsumer(object{}, object{}); err != nil || consumer != "" {
		t.Fatal("an unregistered install needs no consumer", consumer, err)
	}
	receipts := consumerReceipt(object{"registration": object{}}, testConsumer, "id")
	if len(receipts) != 1 || receipts[0].Name != hostedRHSM || receipts[0].UID != testConsumer {
		t.Fatal(receipts)
	}
}

// Proves: OS-50, OS-51, OS-53, OS-S3
func TestDestroyUnregistersBeforeErase(t *testing.T) {
	rig := newRemovalRig(t, true)
	o, err := rig.remove(t)
	if err != nil || o.State != "present" {
		t.Fatal(o, err)
	}
	want := []string{"power start", "managedos/install_destroy.yml", "power stop", "managedos/erase_destroy.yml"}
	if strings.Join(rig.run.books, ",") != strings.Join(want, ",") {
		t.Fatal("removal order", rig.run.books)
	}
	values := rig.run.vars["bootwright_os_install_values"].(object)
	if rig.run.vars["bootwright_os_install_digest"] != rig.job.hash || values["unregister"] != "guest" || values["creator"] != "op-install" || !strings.HasPrefix(textField(values, "hostKey"), textField(values, "hostKeyType")+" ") {
		t.Fatal("unregistration request", rig.run.vars["bootwright_os_install_digest"], values)
	}
	material := rig.run.vars["bootwright_os_install_material"].(map[string]string)
	if _, lent := material["rhsmActivationKey"]; lent || material["fleetIdentity"] == "" {
		t.Fatal("unregistration lent registration material", material)
	}
	if !withdrawn(rig.journal, rig.s, rig.r) {
		t.Fatal("unregistration not recorded for the retirement")
	}
	rig.run.books = nil
	if _, err = rig.remove(t); err != nil || strings.Join(rig.run.books, ",") != "managedos/erase_destroy.yml" {
		t.Fatal("repeated a recorded unregistration", rig.run.books, err)
	}
}

// Proves: OS-50
func TestDestroyWithoutRegistrationSkipsUnregistration(t *testing.T) {
	rig := newRemovalRig(t, false)
	if _, err := rig.remove(t); err != nil || strings.Join(rig.run.books, ",") != "managedos/erase_destroy.yml" {
		t.Fatal(rig.run.books, err)
	}
}

// Proves: OS-52
func TestDestroyKeepsForeignConsumer(t *testing.T) {
	rig := newRemovalRig(t, true)
	rig.run.registration = object{"consumer": "", "state": "retained"}
	if _, err := rig.remove(t); err != nil || len(rig.run.books) != 4 {
		t.Fatal(rig.run.books, err)
	}
	rig = newRemovalRig(t, true)
	rig.run.registration = object{"consumer": "11111111-2222-4333-8444-555555555555", "state": "unregistered"}
	if _, err := rig.remove(t); !errors.Is(err, retirementBlocked) || len(rig.run.books) != 2 {
		t.Fatal("accepted the removal of another consumer", rig.run.books, err)
	}
}

// Proves: OS-54, OS-55, OS-S4
func TestDestroyBlocksOnSilentSystem(t *testing.T) {
	rig := newRemovalRig(t, true)
	rig.run.refusal = &runner.PlayError{Reason: protocol.NewText("registration-unreachable")}
	_, err := rig.remove(t)
	if !errors.Is(err, registrationUnreachable) || !strings.Contains(err.Error(), testConsumer) || !strings.Contains(err.Error(), "satellite.example.test") {
		t.Fatal(err)
	}
	if strings.Join(rig.run.books, ",") != "power start,managedos/install_destroy.yml" || !rig.bmc.powered || withdrawn(rig.journal, rig.s, rig.r) {
		t.Fatal("continued after a silent system", rig.run.books, rig.bmc.powered)
	}
	o, err := rig.d.removeInstalled(t.Context(), rig.s, rig.r, rig.job, rig.d.hardware.proof, false)
	if err != nil || o.State != "present" {
		t.Fatal("a retried retirement must find the machine it started", o, err)
	}
	rig.run.refusal, rig.run.books = nil, nil
	if _, err = rig.d.hardware.inspect(t.Context(), rig.s); err != nil {
		t.Fatal(err)
	}
	if _, err = rig.remove(t); err != nil || strings.Join(rig.run.books, ",") != "managedos/install_destroy.yml,power stop,managedos/erase_destroy.yml" {
		t.Fatal("retry booted again", rig.run.books, err)
	}
}

// Proves: OS-53
func TestDestroyPreviewNeedsStoppedRegisteredMachine(t *testing.T) {
	rig := newRemovalRig(t, true)
	rig.r.RetirementID = ""
	o, err := rig.d.removeInstalled(t.Context(), rig.s, rig.r, rig.job, rig.d.hardware.proof, false)
	if err != nil || o.State != "present" || o.Pin == "" || len(rig.run.books) != 0 {
		t.Fatal(o, err, rig.run.books)
	}
	rig.d.hardware.power = "On"
	if _, err = rig.d.removeInstalled(t.Context(), rig.s, rig.r, rig.job, rig.d.hardware.proof, false); !errors.Is(err, retirementBlocked) {
		t.Fatal("previewed a running machine", err)
	}
	rig.r.Receipts = rig.r.Receipts[:1]
	if _, err = rig.d.removeInstalled(t.Context(), rig.s, rig.r, rig.job, rig.d.hardware.proof, false); !errors.Is(err, installUnverified) {
		t.Fatal("a registered install without its consumer", err)
	}
}

// Proves: OS-50, OS-S3
func TestDestroyUnregistersBeforeRetainingDisks(t *testing.T) {
	rig := newRemovalRig(t, true)
	rig.d.m.Hardware.RootDisk.OnRemoval = "retain"
	o, err := rig.remove(t)
	if err != nil || o.State != "absent" || !o.Stopped || strings.Join(rig.run.books, ",") != "power start,managedos/install_destroy.yml,power stop" {
		t.Fatal(o, err, rig.run.books)
	}
}

// Proves: OS-55
func TestRetainedRootRequiresAccessReceipt(t *testing.T) {
	rig := newRemovalRig(t, false)
	rig.d.m.Hardware.RootDisk.OnRemoval = "retain"
	rig.d.hardware.erase = false
	rig.run.omitRelease = true
	if _, err := rig.remove(t); !errors.Is(err, retirementBlocked) || releasedAccess(rig.journal, rig.s, rig.r) {
		t.Fatal(err)
	}
	rig.run.omitRelease = false
	rig.d.hardware.power = "On"
	if o, err := rig.remove(t); err != nil || o.State != "absent" || !releasedAccess(rig.journal, rig.s, rig.r) {
		t.Fatal(o, err)
	}
	rig.run.books = nil
	if _, err := rig.remove(t); err != nil || len(rig.run.books) != 0 {
		t.Fatal(err, rig.run.books)
	}
}
