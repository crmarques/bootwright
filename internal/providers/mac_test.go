package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

const (
	goldenGuestMAC = "02:bf:88:80:b7:8b"
	goldenTrunkMAC = "02:a7:91:7f:cd:8e"
)

func macRuntime() *runtime {
	rt := &runtime{active: workspace.Context{Name: "lab", ID: "ctx-" + strings.Repeat("a", 32)}, op: &engine.Operation{}, index: map[string]api.Object{"Machine/controller": {Spec: &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}}}}
	rt.b = &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}}
	rt.b.Objects = []api.Object{{Spec: &api.NetworkSpec{IPv4: &api.Subnet{CIDR: "192.0.2.0/24"}}}}
	return rt
}

func guestOn(rt *runtime, provider string, spec *api.MachineProviderSpec) {
	rt.index["MachineProvider/"+provider] = api.Object{Spec: spec}
	hardware := &api.MachineHardware{ProviderRef: provider, NICs: []api.MachineNIC{{Name: "eth0"}}}
	guest := api.Object{Spec: &api.MachineSpec{Hardware: hardware, Network: &api.MachineNetwork{Addresses: []api.MachineAddress{{Name: "management", Interface: "eth0", Address: "192.0.2.12"}}}}}
	guest.Metadata.Name = "guest"
	rt.index["Machine/guest"] = guest
}

func TestGuestMACGoldens(t *testing.T) {
	// Proves: PROVIDERS-25
	for name, spec := range map[string]*api.MachineProviderSpec{
		"libvirt":  {Libvirt: &api.LibvirtProvider{MachineRef: "controller"}},
		"kubevirt": {KubeVirt: &api.KubeVirtProvider{}},
	} {
		rt := macRuntime()
		guestOn(rt, "host", spec)
		net, err := rt.network("guest")
		if err != nil || len(net.Interfaces) != 1 || net.Interfaces[0]["macAddress"] != goldenGuestMAC {
			t.Fatalf("%s install network MAC: %v %v", name, net.Interfaces, err)
		}
		rt.index["BareMetalHost/clash"] = api.Object{Spec: &api.BareMetalHostSpec{NICs: []api.PhysicalNIC{{Name: "lan", MACAddress: goldenGuestMAC}}}}
		if err := rt.uniqueMACs(); err == nil {
			t.Fatalf("%s: uniqueMACs missed the derived address", name)
		}
		delete(rt.index, "BareMetalHost/clash")
		if err := rt.uniqueMACs(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestLibvirtMACGoldens(t *testing.T) {
	// Proves: PROVIDERS-25
	rt := macRuntime()
	spec := &api.LibvirtProvider{MachineRef: "controller", MachineProfiles: []api.MachineProfile{{Name: "small", CPU: 1, MemoryMiB: 2048, DiskGiB: 16}}}
	vlan := 31
	rt.index["Network/lab"] = api.Object{Spec: &api.NetworkSpec{IPv4: &api.Subnet{CIDR: "192.0.2.0/26", Gateway: "192.0.2.1"}, Libvirt: &api.LibvirtNetwork{ProviderRef: "host", Bridge: "lab0"}}}
	rt.index["Network/db"] = api.Object{Spec: &api.NetworkSpec{VLAN: &vlan, IPv4: &api.Subnet{CIDR: "192.0.2.64/26", Gateway: "192.0.2.65"}, Libvirt: &api.LibvirtNetwork{ProviderRef: "host", Bridge: "trunk", Forward: "none"}}}
	host, err := rt.libvirt(&libvirtFixture{}, "host", spec)
	if err != nil {
		t.Fatal(err)
	}
	trunks, _ := host.request["trunks"].([]object)
	if len(trunks) != 1 || trunks[0]["mac"] != goldenTrunkMAC {
		t.Fatalf("trunk MAC: %v", trunks)
	}
	guest, err := host.machine("guest", &api.MachineHardware{ProfileRef: "small", NICs: []api.MachineNIC{{Name: "eth0", AttachmentRef: "db"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := guest.guest["interfaces"].([]object)[0]["macAddress"]; got != goldenGuestMAC {
		t.Fatalf("libvirt guest MAC %v", got)
	}
}

func TestUnknownProviderArmDerivesNoMAC(t *testing.T) {
	// Proves: PROVIDERS-25
	rt := macRuntime()
	guestOn(rt, "host", &api.MachineProviderSpec{})
	if net, err := rt.network("guest"); err == nil {
		t.Fatalf("install network accepted an unknown arm: %v", net.Interfaces)
	}
	if err := rt.uniqueMACs(); err == nil {
		t.Fatal("uniqueMACs accepted an unknown arm")
	}
}
