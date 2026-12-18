package providers

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-18, MACHINES-66, MACHINES-S11, MACHINES-S21
func TestVirtualMediaVerificationDrivesTheInsertTrust(t *testing.T) {
	imports := object{"trust": "importCertificate", "enableVerification": true, "restoreVerification": false, "removeCertificate": true}
	disabled := func(restore bool) object {
		return object{"trust": "disableVerification", "enableVerification": false, "restoreVerification": restore, "removeCertificate": false}
	}
	on, off := true, false
	for _, c := range []struct {
		name  string
		media *api.BMCVirtualMedia
		want  object
	}{
		{"default", nil, imports},
		{"verified", &api.BMCVirtualMedia{Verification: "verified"}, imports},
		{"unverified", &api.BMCVirtualMedia{Verification: "unverified"}, disabled(false)},
		{"unverified kept off", &api.BMCVirtualMedia{Verification: "unverified", RestoreVerification: &off}, disabled(false)},
		{"unverified restored", &api.BMCVirtualMedia{Verification: "unverified", RestoreVerification: &on}, disabled(true)},
	} {
		host := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc.example.test/redfish/v1/Systems/1", VirtualMedia: c.media}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: "00:00:5e:00:53:01"}}}
		d := newPhysical(workspace.Store{}, "owner", "n1", &api.MachineHardware{}, host, nil, nil)
		if got, _ := json.Marshal(d.mediaTrust()); string(got) != string(mustJSON(t, c.want)) {
			t.Errorf("%s: trust %s, want %s", c.name, got, mustJSON(t, c.want))
		}
		if exempt := c.want["trust"] == "disableVerification"; strings.Contains(d.TrustSource(), "media path can read or replace") != exempt {
			t.Errorf("%s: plan source %q", c.name, d.TrustSource())
		}
	}

	root, _ := json.Marshal(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true})
	for _, unverified := range []bool{false, true} {
		host := goldenPortHost()
		host.mediaUnverified, host.mediaRestore = unverified, unverified
		want := imports
		if unverified {
			want = disabled(true)
		}
		j := installJob{media: object{"deliveryKind": "fetch"}, roots: map[string]inspectedDisk{}, installParts: map[string][]byte{}, installValues: map[string]string{}}
		n := installNode{spec: api.OpenShiftNode{MachineRef: "n1"}, machine: &api.MachineSpec{Hardware: &api.MachineHardware{}}, host: "n1",
			net: nodeNetwork{Install: "192.0.2.11", Interfaces: []map[string]string{{"name": "eth0", "macAddress": "00:00:5e:00:53:01"}}}}
		ci := clusterInstall{runtime: &runtime{}, bootProof: &bootIntent{roots: map[string][]byte{"Machine/n1": root}}}
		node, err := ci.node(t.Context(), &j, n, 0, host, engine.Record{Identity: "id"}, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustJSON(t, node["controller"].(object)["virtualMedia"]); string(got) != string(mustJSON(t, want)) {
			t.Fatalf("cluster node media trust %s, want %s", got, mustJSON(t, want))
		}
	}
}

// Proves: MACHINES-18, MACHINES-S11
func TestThePlanShowsTheMediaExceptionPerMachine(t *testing.T) {
	exempt := &physical{mediaUnverified: true}
	ci := clusterInstall{runtime: &runtime{}, spec: &api.OpenShiftClusterSpec{Nodes: []api.OpenShiftNode{{MachineRef: "n1"}, {MachineRef: "n2"}}},
		drivers: map[string]engine.Driver{"Machine/n1": exempt, "Machine/n2": &physical{}}}
	if source := ci.TrustSource(); !strings.Contains(source, "Media exception on n1: ") || strings.Contains(source, "n1, n2:") {
		t.Fatalf("cluster plan source %q", source)
	}
	ci.drivers["Machine/n1"] = &physical{}
	if strings.Contains(ci.TrustSource(), "Media exception") {
		t.Fatal("a verified cluster shows a media exception")
	}
}

// Proves: MACHINES-18, MACHINES-67, MACHINES-S24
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
		if strings.Contains(d.TrustSource(), "Media exception: ") != unverified {
			t.Fatalf("install plan source %q", d.TrustSource())
		}
	}
	if identity[false] != identity[true] {
		t.Fatal("the media trust moved the install identity")
	}
	if string(mustJSON(t, trust[false])) == string(mustJSON(t, trust[true])) || mustJSON(t, trust[false])[0] != '{' {
		t.Fatalf("the next boot lost its media trust: %v", trust)
	}
	if got := trust[true].(object); got["trust"] != "disableVerification" || got["removeCertificate"] != false {
		t.Fatalf("the exception's boot trust %v", got)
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
