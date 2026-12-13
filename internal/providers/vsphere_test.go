package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

type centerFixture struct {
	center, disk string
	exists       bool
	creates      int
}

func (f *centerFixture) Local(ctx context.Context, book string, vars any) ([]byte, error) {
	return f.invoke(book, vars, nil)
}
func (f *centerFixture) Prepared(ctx context.Context, book string, vars any, save func([]byte) error) ([]byte, error) {
	return f.invoke(book, vars, save)
}
func (f *centerFixture) invoke(book string, vars any, save func([]byte) error) ([]byte, error) {
	v := vars.(object)
	const prefix = "bootwright_substrate_vsphere_"
	if _, err := os.Stat(v[prefix+"material"].(map[string]string)["controllerPassword"]); err != nil {
		return nil, err
	}
	e := object{"answered": true, "postcondition": true, "vcenterUUID": f.center, "request": v[prefix+"digest"]}
	if !strings.Contains(book, "host") {
		req := v[prefix+"request"].(object)
		values := v[prefix+"values"].(map[string]string)
		owner := req["owner"].(string) + ":" + values["operation"]
		source := "create"
		if req["template"] != nil {
			source = "vm-72"
			e["sourcePin"] = source + "/" + digest("template")
		}
		if save != nil {
			var pin object
			if json.Unmarshal([]byte(values["pinned"]), &pin) != nil || pin["vcenterUUID"] != f.center {
				return nil, hostNotReady
			}
			raw, _ := json.Marshal(object{"owner": owner, "block": values["block"], "name": req["name"], "vcenterUUID": f.center, "source": source, "folder": "group-v1", "datacenter": "datacenter-1", "eventSince": object{"time": "2026-01-01T00:00:00Z", "key": 1}})
			if err := save(raw); err != nil {
				return nil, err
			}
			f.creates++
			f.exists = true
		}
		if strings.HasSuffix(book, "destroy.yml") {
			f.exists = false
		}
		e["stagingDatastoreRef"] = "ds-1"
		e["absent"], e["owned"] = !f.exists, f.exists
		if f.exists {
			e["owner"], e["vmHome"], e["power"] = owner, "[ds] test/test.vmx", "poweredOff"
			e["moRef"], e["instanceUUID"], e["biosUUID"] = "vm-1", "vm-id", "abcd1234-1234-1234-1234-012345678910"
			e["disks"] = []object{{"name": "root", "uuid": f.disk, "backing": "[ds] test/root.vmdk", "key": 1, "datastore": "ds-1"}}
		}
	}
	return json.Marshal(object{"evidence": e})
}

func TestBlankVSphere(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &centerFixture{center: "vc-1", disk: "disk-1"}
	rt := &runtime{active: c, op: &engine.Operation{ID: "op-" + strings.Repeat("a", 32)}, index: map[string]api.Object{"Network/lan": {Spec: &api.NetworkSpec{}}}, read: func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("user"), "password": []byte("test")}, nil, nil
	}}
	spec := &api.VSphereProvider{
		VCenters:           []api.VCenter{{Name: "primary", Server: "vc.example.test", CredentialsRef: "access"}},
		Placements:         []api.VSpherePlacement{{Name: "place", VCenterRef: "primary", Datacenter: "/dc", ComputeCluster: "/dc/host/cluster", Datastore: "/dc/datastore/data", Folder: "/dc/vm/test"}},
		NetworkAttachments: []api.VSphereAttachment{{NetworkAttachment: api.NetworkAttachment{Name: "lan", UntaggedNetworkRef: "lan"}, Portgroup: "/dc/network/lan"}},
		MachineProfiles:    []api.MachineProfile{{Name: "small", PlacementRef: "place", CPU: 2, MemoryMiB: 4096, DiskGiB: 40}},
	}
	provider := &sphereHost{runtime: rt, run: f, spec: spec, name: "host"}
	d, err := provider.machine("guest", &api.MachineHardware{ProfileRef: "small", NICs: []api.MachineNIC{{Name: "eth0", AttachmentRef: "lan"}}})
	if err != nil {
		t.Fatal(err)
	}
	isolated, err := provider.machine("standalone", &api.MachineHardware{ProfileRef: "small"})
	if err != nil || len(isolated.request["interfaces"].([]object)) != 0 {
		t.Fatal("blank VM requires no portgroup", err)
	}
	const assigned = "00:50:56:0a:00:01"
	hardware := &api.MachineHardware{ProviderRef: "host", ProfileRef: "small", NICs: []api.MachineNIC{{Name: "eth0", MACAddress: assigned}}}
	fixed, err := provider.machine("fixed", hardware)
	if err != nil || fixed.request["interfaces"].([]object)[0]["macAddress"] != assigned {
		t.Fatal("explicit address did not reach vCenter", err)
	}
	rt.index["Machine/fixed"] = api.Object{Spec: &api.MachineSpec{Hardware: hardware, Network: &api.MachineNetwork{Addresses: []api.MachineAddress{{Name: "management", Interface: "eth0", Address: "192.0.2.12"}}}}}
	rt.index["MachineProvider/host"] = api.Object{Spec: &api.MachineProviderSpec{VSphere: spec}}
	rt.b = &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}}
	rt.b.Objects = []api.Object{{Spec: &api.NetworkSpec{IPv4: &api.Subnet{CIDR: "192.0.2.0/24"}}}}
	net, err := rt.network("fixed")
	if err != nil || len(net.Interfaces) != 1 || net.Interfaces[0]["macAddress"] != assigned {
		t.Fatal("explicit address did not reach installer", err)
	}
	generated := api.Object{Spec: &api.MachineSpec{Hardware: &api.MachineHardware{ProviderRef: "host", NICs: []api.MachineNIC{{Name: "eth0"}}}}}
	generated.Metadata.Name = "guest"
	rt.index["Machine/guest"] = generated
	if err := rt.uniqueMACs(); err != nil {
		t.Fatal(err)
	}
	hardware.NICs[0].MACAddress = d.request["interfaces"].([]object)[0]["macAddress"].(string)
	if err := rt.uniqueMACs(); err == nil {
		t.Fatal("accepted conflict with generated address")
	}
	hardware.NICs[0].MACAddress = assigned
	host, err := provider.Observe(ctx, plan.Step{}, engine.Record{})
	if err != nil || !host.Verified {
		t.Fatal(err)
	}
	rt.op.SecretVersions = map[string]string{"access": "rotated"}
	if changed, err := provider.Observe(ctx, plan.Step{}, engine.Record{Receipts: host.Receipts}); err == nil && changed.Verified {
		t.Fatal("new credentials inherited old rights")
	}
	rt.op.SecretVersions = nil
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision", Request: "request"}
	o, err := d.Observe(ctx, s, engine.Record{})
	if err != nil || o.State != "absent" || o.Pin == "" {
		t.Fatal(o, err)
	}
	r := engine.Record{Creator: rt.op.ID, Attempt: 1, Registered: time.Now(), Request: s.Request, ApprovedPin: o.Pin, Outcome: "unknown"}
	if err = d.Act(ctx, s, r); err != nil {
		t.Fatal(err)
	}
	o, err = d.Observe(ctx, s, r)
	if err != nil || !o.Verified || len(o.Receipts) < 2 {
		t.Fatal(o, err)
	}
	r.Receipts, r.Identity, r.Outcome = o.Receipts, o.Identity, "done"
	o, err = d.Observe(ctx, s, r)
	if err != nil || !o.Verified || f.creates != 1 {
		t.Fatal("replay", o, err)
	}
	j := installJob{media: object{"deliveryKind": "push"}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	node := installNode{spec: api.OpenShiftNode{MachineRef: "guest"}, net: nodeNetwork{Interfaces: []map[string]string{{"name": "eth0", "macAddress": sphereMAC(c.ID, "guest", api.MachineNIC{Name: "eth0"})}}}}
	ci := clusterInstall{runtime: rt}
	target, err := ci.node(ctx, &j, node, 0, d, r, true)
	if err != nil || textField(target, "substrate") != "vsphere" || string(j.installParts["controllerPasswordNode0"]) != "test" {
		t.Fatal(target, err)
	}
	decoded, err := base64.StdEncoding.DecodeString(j.installValues["serialNode0"])
	var native object
	if err != nil || json.Unmarshal(decoded, &native) != nil || native["instanceUUID"] != "vm-id" || native["biosUUID"] != "abcd1234-1234-1234-1234-012345678910" || native["moRef"] != "vm-1" || native["vcenterUUID"] != "vc-1" || native["stagingDatastoreRef"] != "ds-1" || textField(native, "disks[0].uuid") != "disk-1" {
		t.Fatal("incomplete vSphere port", native)
	}
	if serialized, _ := json.Marshal(target); strings.Contains(string(serialized), `"test"`) {
		t.Fatal("password in public request")
	}
	damaged := r
	damaged.Receipts = nil
	if _, err = ci.node(ctx, &j, node, 0, d, damaged, true); err == nil {
		t.Fatal("unproved VM accepted for installation")
	}
	f.disk = "replacement"
	if o, err = d.Observe(ctx, s, r); err == nil && o.Verified {
		t.Fatal("accepted replacement")
	}
	f.disk = "disk-1"
	f.center = "different"
	if o, err = d.Observe(ctx, s, r); err == nil && o.Verified {
		t.Fatal("accepted new vCenter")
	}
	f.center = "vc-1"
	if err = d.Remove(ctx, s, r); err != nil || f.exists {
		t.Fatal("removal", err)
	}
	d.request["template"] = "/templates/test"
	s.ID += "/allocate"
	s.Action = "allocate"
	d.request["identity"].(object)["block"] = s.ID
	absent, err := d.Observe(ctx, s, engine.Record{})
	if err != nil || absent.Pin != "vc-1/vm-72/"+digest("template") {
		t.Fatal("template absent proof", err)
	}
	create := engine.Record{ApprovedPin: absent.Pin, Creator: "new", Attempt: 1, Registered: time.Now()}
	if err = d.Act(ctx, s, create); err != nil || f.creates != 2 {
		t.Fatal("clone intent", err)
	}
}

func TestVSphereRootHint(t *testing.T) {
	disks := []sphereDisk{{Name: "root", UUID: "6000C29a-aaaa-bbbb-cccc-000000000001"}, {Name: "data", UUID: "6000c29aaaaabbbbcccc000000000002"}}
	wwn, err := sphereRootWWN(disks)
	if err != nil || wwn != "0x6000c29aaaaabbbbcccc000000000001" {
		t.Fatal(wwn, err)
	}
	for _, bad := range []string{"", "6000c29aaaaabbbbcccc000000000001", "not-hex", "00000000000000000000000000000000"} {
		disks[1].UUID = bad
		if _, err = sphereRootWWN(disks); err == nil {
			t.Fatal("accepted ambiguous root")
		}
	}
}

func TestTemplatePin(t *testing.T) {
	version := digest("template and disk revision")
	ticket := "center/vm-72/" + version
	for _, bad := range []string{"center", "center/create/" + version, "center/vm-72/", "center/vm-72/" + version + "/other"} {
		if _, _, _, err := templatePin(bad); err == nil {
			t.Fatal("accepted invalid template pin")
		}
	}
	if vc, source, revision, err := templatePin(ticket); err != nil || vc != "center" || source != "vm-72" || revision != version {
		t.Fatal(err)
	}
}
