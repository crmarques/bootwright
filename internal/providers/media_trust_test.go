package providers

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-66, MACHINES-S21
func TestVirtualMediaVerificationDrivesTheInsertTrust(t *testing.T) {
	imports := object{"trust": "importCertificate", "enableVerification": true, "restoreVerification": false, "removeCertificate": true}
	established := object{"trust": "established", "enableVerification": false, "restoreVerification": false, "removeCertificate": false}
	for _, c := range []struct {
		name  string
		media *api.BMCVirtualMedia
		want  object
	}{
		{"default", nil, imports},
		{"verified", &api.BMCVirtualMedia{Verification: "verified"}, imports},
		{"unverified", &api.BMCVirtualMedia{Verification: "unverified"}, established},
	} {
		host := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc.example.test/redfish/v1/Systems/1", VirtualMedia: c.media}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: "00:00:5e:00:53:01"}}}
		d := newPhysical(workspace.Store{}, "owner", "n1", &api.MachineHardware{}, host, nil, nil)
		if got, _ := json.Marshal(d.mediaTrust()); string(got) != string(mustJSON(t, c.want)) {
			t.Errorf("%s: trust %s, want %s", c.name, got, mustJSON(t, c.want))
		}
	}

	host := goldenPortHost()
	root, _ := json.Marshal(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true})
	j := installJob{media: object{"deliveryKind": "fetch"}, roots: map[string]inspectedDisk{}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	n := installNode{spec: api.OpenShiftNode{MachineRef: "n1"}, machine: &api.MachineSpec{Hardware: &api.MachineHardware{}}, host: "n1",
		net: nodeNetwork{Install: "192.0.2.11", Interfaces: []map[string]string{{"name": "eth0", "macAddress": "00:00:5e:00:53:01"}}}}
	ci := clusterInstall{runtime: &runtime{}, bootProof: &bootIntent{roots: map[string][]byte{"Machine/n1": root}}}
	node, err := ci.node(t.Context(), &j, n, 0, host, engine.Record{Identity: "id"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, node["controller"].(object)["virtualMedia"]); string(got) != string(mustJSON(t, imports)) {
		t.Fatalf("cluster node media trust %s", got)
	}
}

// Proves: MACHINES-67, MACHINES-S24
func TestMediaVerificationStaysOutOfTheInstallIdentity(t *testing.T) {
	rt := platformRuntime(t)
	const name = "ceph-dc1-01"
	m := rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	p := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	root := inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true}
	identity := map[bool]string{}
	trust := map[bool]any{}
	for _, unverified := range []bool{false, true} {
		host := &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}, mediaUnverified: unverified}
		d := osInstall{runtime: rt, name: name, m: m, profile: p, hardware: host}
		j, err := d.documents(root)
		if err != nil {
			t.Fatal(err)
		}
		identity[unverified], trust[unverified] = digest(j.request), d.bootMediaTrust(j.request)
	}
	if identity[false] != identity[true] {
		t.Fatal("the media trust moved the install identity")
	}
	if string(mustJSON(t, trust[false])) == string(mustJSON(t, trust[true])) || mustJSON(t, trust[false])[0] != '{' {
		t.Fatalf("the next boot lost its media trust: %v", trust)
	}
}

var (
	servingLeaf   = []byte("-----BEGIN CERTIFICATE-----\nc3ludGhldGljIGxlYWY=\n-----END CERTIFICATE-----\n")
	servingIssuer = []byte("-----BEGIN CERTIFICATE-----\nc3ludGhldGljIGlzc3Vlcg==\n-----END CERTIFICATE-----\n")
)

// Proves: MACHINES-66, MACHINES-S21
func TestTheBMCReceivesTheServingChain(t *testing.T) {
	bare := bytes.TrimSuffix(servingLeaf, []byte("\n"))
	for _, c := range []struct {
		name  string
		parts map[string][]byte
		want  string
	}{
		{"issued", map[string][]byte{"tls.crt": servingLeaf, "ca.crt": servingIssuer}, string(servingLeaf) + string(servingIssuer)},
		{"chain already served", map[string][]byte{"tls.crt": append(slices.Clone(servingLeaf), servingIssuer...), "ca.crt": servingIssuer}, string(servingLeaf) + string(servingIssuer)},
		{"no authority", map[string][]byte{"tls.crt": servingLeaf}, string(servingLeaf)},
		{"no final newline", map[string][]byte{"tls.crt": bare, "ca.crt": servingIssuer}, string(servingLeaf) + string(servingIssuer)},
	} {
		if got := servingChain(c.parts); string(got) != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
