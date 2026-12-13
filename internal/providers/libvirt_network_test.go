package providers

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestLibvirtNetworkRequests(t *testing.T) {
	rt := &runtime{active: workspace.Context{Name: "lab", ID: "ctx-" + strings.Repeat("a", 32)}, op: &engine.Operation{}, index: map[string]api.Object{"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}}}}
	spec := &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{{Name: "small", CPU: 1, MemoryMiB: 2048, DiskGiB: 16}}}
	a, b := 31, 32
	rt.index["Network/lab"] = api.Object{Spec: &api.NetworkSpec{IPv4: &api.Subnet{CIDR: "192.0.2.0/26", Gateway: "192.0.2.1"}, Libvirt: &api.LibvirtNetwork{ProviderRef: "host", Bridge: "lab0"}}}
	rt.index["Network/db"] = api.Object{Spec: &api.NetworkSpec{VLAN: &a, IPv4: &api.Subnet{CIDR: "192.0.2.64/26", Gateway: "192.0.2.65"}, Libvirt: &api.LibvirtNetwork{ProviderRef: "host", Bridge: "trunk", Forward: "none", RoutedNetworkRefs: []string{"apps"}}}}
	rt.index["Network/apps"] = api.Object{Spec: &api.NetworkSpec{VLAN: &b, IPv4: &api.Subnet{CIDR: "192.0.2.128/26", Gateway: "192.0.2.129"}, Libvirt: &api.LibvirtNetwork{ProviderRef: "host", Bridge: "trunk"}}}
	host, err := rt.libvirt(&libvirtFixture{}, "host", spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(host.receipts()) != 4 || len(host.managed) != 3 {
		t.Fatal("expected a pool, a single shared trunk and two legs")
	}
	guest, err := host.machine("vm", &api.MachineHardware{ProfileRef: "small", NICs: []api.MachineNIC{{Name: "main", AttachmentRef: "db"}}})
	if err != nil || guest.guest["interfaces"].([]object)[0]["network"] != "bootwright-lab-db" {
		t.Fatal("managed guest attachment", err)
	}
	delete(rt.index, "Network/apps")
	delete(rt.index, "Network/db")
	flat, err := rt.libvirt(&libvirtFixture{}, "host", spec)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal([]object{host.request, flat.request})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-I", "-B", "-c", `
import json,sys
sys.path.insert(0,"../../ansible/collections")
from ansible_collections.bootwright.core.plugins.module_utils import libvirt_routing as filters,libvirt_nm_connections as nm
req,flat=json.load(sys.stdin)
model=filters.model(req)
assert model["managed"]==["lab0","trunk","trunk.31","trunk.32"]
assert model["routed"]==[("trunk.31","trunk.32"),("trunk.32","trunk.31")]
assert model["nat_legs"]==["trunk.32"]
assert len(nm.wanted(req))==3
for host in (req,flat):
    table=filters.model(host)
    assert "iifname @managed oifname @managed" in filters.ruleset(table)
    assert "virtnetworkd.service" in filters.unit_content(table).decode()
`)
	cmd.Stdin = bytes.NewReader(data)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native libvirt request: %v\n%s", err, output)
	}
}
