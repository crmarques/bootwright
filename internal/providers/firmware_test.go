package providers

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-36, MACHINES-37
func TestFirmwareRequest(t *testing.T) {
	on := true
	for _, c := range []struct {
		name string
		in   *api.MachineFirmware
		want string
	}{
		{"none", nil, "null"},
		{"prove", &api.MachineFirmware{Mode: "prove", SecureBoot: &on}, `{"mode":"prove","secureBoot":true}`},
		{"enforce", &api.MachineFirmware{SecureBoot: &on, BIOSAttributes: map[string]any{"WorkloadProfile": "Virtualization", "ProcVirtualization": true, "NumaGroupSize": int64(2), "Sockets": uint64(1), "Cores": 8}},
			`{"biosAttributes":[{"integer":8,"name":"Cores"},{"integer":2,"name":"NumaGroupSize"},{"boolean":true,"name":"ProcVirtualization"},{"integer":1,"name":"Sockets"},{"name":"WorkloadProfile","string":"Virtualization"}],"mode":"enforce","secureBoot":true}`},
	} {
		got, err := firmwareRequest(c.in)
		if err != nil {
			t.Fatal(c.name, err)
		}
		raw, _ := json.Marshal(got)
		if string(raw) != c.want {
			t.Errorf("%s: %s", c.name, raw)
		}
	}
	if _, err := firmwareRequest(&api.MachineFirmware{BIOSAttributes: map[string]any{"Big": uint64(math.MaxUint64)}}); !errors.Is(err, firmwareUnfit) {
		t.Fatal(err)
	}
}

// Proves: MACHINES-36
func TestOSInstallCarriesFirmware(t *testing.T) {
	rt := platformRuntime(t)
	const name = "ceph-dc1-01"
	m := *rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	hw := *m.Hardware
	hw.Firmware = &api.MachineFirmware{Mode: "enforce", BIOSAttributes: map[string]any{"ProcVirtualization": "Enabled"}}
	m.Hardware = &hw
	p := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	d := osInstall{runtime: rt, name: name, m: &m, profile: p, hardware: &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}}}
	j, err := d.documents(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(mustJSON(t, j.request["target"].(object)["firmware"])); got != `{"biosAttributes":[{"name":"ProcVirtualization","string":"Enabled"}],"mode":"enforce"}` {
		t.Fatal(got)
	}
}

// An OpenShift node that declares firmware is installed with it, not refused.
// Proves: MACHINES-36
func TestClusterNodeCarriesFirmware(t *testing.T) {
	on := true
	host := goldenPortHost()
	root, _ := json.Marshal(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true})
	j := installJob{media: object{"deliveryKind": "fetch"}, roots: map[string]inspectedDisk{}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	n := installNode{spec: api.OpenShiftNode{MachineRef: "n1"}, machine: &api.MachineSpec{Hardware: &api.MachineHardware{Firmware: &api.MachineFirmware{Mode: "prove", SecureBoot: &on}}}, host: "n1",
		net: nodeNetwork{Install: "192.0.2.11", Interfaces: []map[string]string{{"name": "eth0", "macAddress": "00:00:5e:00:53:01"}}}}
	ci := clusterInstall{runtime: &runtime{}, bootProof: &bootIntent{roots: map[string][]byte{"Machine/n1": root}}}
	node, err := ci.node(t.Context(), &j, n, 0, host, engine.Record{Identity: "id"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(mustJSON(t, node["firmware"])); got != `{"mode":"prove","secureBoot":true}` {
		t.Fatal(got)
	}
}
