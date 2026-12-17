package providers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func goldenPortHost() *physical {
	d := &physical{claim: workspace.MachineClaim{Endpoint: "https://bmc.example.test/redfish/v1/Systems/1"}, login: "bmc-login", bundle: "bmc-ca",
		proof: workspace.MachineClaim{UUID: "11111111-1111-1111-1111-111111111111", Serial: "SERIAL-1", Addresses: []string{"00:00:5e:00:53:01"}}}
	d.read = func(login, bundle string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("user-" + login), "password": []byte("fake")}, map[string][]byte{"ca.crt": []byte("ca-" + bundle)}, nil
	}
	d.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	return d
}

func portLine(name string, v any, err error) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%s err=%v %s", name, err, raw)
}

// A portPin is copied field by field into the lent port material; it is never
// marshalled, so a field name never reaches a record, receipt, pin or request.
// The installed KubeVirt and bare-metal rows of machine-port.golden pin that
// material byte for byte.
func TestPortPinStaysOffTheWire(t *testing.T) {
	kind := reflect.TypeFor[portPin]()
	for i := range kind.NumField() {
		if tag := kind.Field(i).Tag; tag != "" {
			t.Errorf("portPin.%s carries the tag %q, so it could reach the wire", kind.Field(i).Name, tag)
		}
	}
	want, err := os.ReadFile(filepath.Join("testdata", "machine-port.golden"))
	if err != nil {
		t.Fatal(err)
	}
	const kubevirt = "eyJvd25lciI6ImN0eC1hYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYSIsInJvb3RDbGFpbSI6ImNsYWltIiwicm9vdFZvbHVtZSI6InJvb3QiLCJ2bSI6Im1hY2hpbmUifQ=="
	if !strings.Contains(string(want), `"port":{"endpoint":"kubevirt:guests/worker-1352bdab","mediaVolume":"worker-1352bdab-media","pinnedSerialVariable":"pinnedSerialBase64","pinnedUUIDVariable":"pinnedUUIDBase64","userVariable":"user","verify":true},"values":{"pinnedSerialBase64":"`+kubevirt) {
		t.Fatal("the KubeVirt guest's lent port lost its login-only form")
	}
}

// TestMachinePortGolden pins the machine-port material that power, cluster
// install and OS install hand to the playbooks for every substrate:
// ./scripts/go test ./internal/providers -run TestMachinePortGolden -update
func TestMachinePortGolden(t *testing.T) {
	ctx := t.Context()
	var lines []string
	power := func(arm string, c Control) {
		for _, write := range []bool{false, true} {
			p, err := c.access(ctx, write)
			lines = append(lines, portLine(fmt.Sprintf("power/%s write=%t", arm, write), object{"arm": p.arm, "controller": p.controller, "port": p.port, "values": p.values, "parts": p.parts}, err))
		}
	}
	install := func(arm string, ci clusterInstall, j installJob, n installNode, driver engine.Driver, r engine.Record) {
		node, err := ci.node(ctx, &j, n, 0, driver, r, true)
		lines = append(lines, portLine("install/"+arm, object{"node": node, "values": j.installValues, "parts": j.installParts, "roots": j.roots}, err))
	}

	host := goldenPortHost()
	power("baremetal", Control{driver: host})
	root := inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true}
	rootJSON, _ := json.Marshal(root)
	fetch := installJob{media: object{"deliveryKind": "fetch"}, roots: map[string]inspectedDisk{}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	bare := installNode{spec: api.OpenShiftNode{MachineRef: "n1", Labels: map[string]string{"zone": "a"}}, machine: &api.MachineSpec{Hardware: &api.MachineHardware{}}, host: "n1", tpm: true,
		net: nodeNetwork{Install: "192.0.2.11", Interfaces: []map[string]string{{"name": "eth0", "macAddress": "00:00:5e:00:53:01"}}}}
	install("baremetal", clusterInstall{runtime: &runtime{}, bootProof: &bootIntent{roots: map[string][]byte{"Machine/n1": rootJSON}}}, fetch, bare, host, engine.Record{Identity: "id"})
	unbundled := goldenPortHost()
	unbundled.bundle = ""
	power("baremetal-unbundled", Control{driver: unbundled})

	rig := newSphereRig(t)
	rig.vm.request["owner"] = strings.Repeat("0", 64)
	rec := rig.install(t)
	power("vsphere", Control{driver: rig.vm, record: rec})
	push := installJob{media: object{"deliveryKind": "push"}, roots: map[string]inspectedDisk{}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	guest := installNode{spec: api.OpenShiftNode{MachineRef: "guest"}, machine: &api.MachineSpec{Hardware: &api.MachineHardware{}}, host: "guest",
		net: nodeNetwork{Install: "192.0.2.12", Interfaces: []map[string]string{{"name": "eth0", "macAddress": "00:50:56:0a:00:01"}}}}
	install("vsphere", clusterInstall{runtime: rig.rt}, push, guest, rig.vm, rec)

	virt := newVirtRig(t)
	vrec := virt.install(t)
	power("kubevirt", Control{driver: virt.guest, record: vrec})
	kube := &runtime{op: &engine.Operation{}, steps: map[string]plan.Step{}, read: func(login, _ string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"kubeconfig": []byte("kubeconfig-" + login)}, nil, nil
	}}
	virt.host.runtime = kube
	push.installParts, push.installValues = map[string][]byte{}, map[string]string{}
	worker := guest
	worker.spec.MachineRef, worker.host = "worker", "worker"
	install("kubevirt", clusterInstall{runtime: kube}, push, worker, virt.guest, vrec)

	got := strings.Join(lines, "\n") + "\n"
	path := filepath.Join("testdata", "machine-port.golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != got {
		t.Errorf("machine-port material changed; rerun with -update if intended\n--- golden\n%s\n--- got\n%s", want, got)
	}
}
