package substrate

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestGuestMACClaimsRefuseAcrossArms(t *testing.T) {
	const contextName = "claims-lab"
	provider := func(name string, arm Arm) api.Object {
		return obj(api.InfraProvider, name, m(string(arm), m()))
	}
	machine := func(name, provider string, nics ...api.Value) api.Object {
		return obj(api.Machine, name, m("hardware", m("providerRef", provider, "nics", list(nics...))))
	}
	standard := m("name", "eth0")
	libvirt := provider("lab-libvirt", ArmLibvirt)
	kubevirt := provider("lab-kubevirt", ArmKubeVirt)
	vsphere := provider("lab-vsphere", ArmVSphere)
	baremetal := provider("lab-metal", ArmBaremetal)
	trunks := provider("trunks", ArmLibvirt)
	tagged := taggedNetwork("tagged", trunks.Name(), "br-8654", "192.0.2.1/24", 101)

	// These names yield matching low bits under the existing address algorithms.
	aLibvirt := machine("n-574", libvirt.Name(), standard)
	bLibvirt := machine("n-6552", libvirt.Name(), standard)
	bKubevirt := machine("n-6552", kubevirt.Name(), standard)
	libvirtMAC := InterfaceMAC(contextName, aLibvirt.Name(), "eth0")
	aVSphere := machine("derived", vsphere.Name(), standard)
	vsphereMAC := NICAddress(ArmVSphere, contextName, aVSphere, "eth0")
	bVSphere := machine("authored", vsphere.Name(), m("name", "eth0", "macAddress", strings.ToUpper(vsphereMAC)))
	onePinned := machine("derived", vsphere.Name(), standard, m("name", "eth1", "macAddress", vsphereMAC))
	aMetal := machine("metal-a", baremetal.Name(), m("name", "eth0", "macAddress", strings.ToUpper(libvirtMAC)))
	bMetal := machine("metal-b", baremetal.Name(), m("name", "eth0", "macAddress", libvirtMAC))
	trunkPeer := machine("trunk-peer-325", libvirt.Name(), standard)
	sameMachine := machine("same-node", libvirt.Name(), m("name", "n-4122"), m("name", "n-12124"))

	for _, test := range []struct {
		name      string
		objects   []api.Object
		first     string
		second    string
		sharedMAC string
	}{
		{"within libvirt", []api.Object{libvirt, aLibvirt, bLibvirt}, "Machine/n-574 NIC eth0", "Machine/n-6552 NIC eth0", libvirtMAC},
		{"across virtual arms", []api.Object{libvirt, kubevirt, aLibvirt, bKubevirt}, "Machine/n-574 NIC eth0", "Machine/n-6552 NIC eth0", libvirtMAC},
		{"virtual and physical", []api.Object{libvirt, baremetal, aLibvirt, aMetal}, "Machine/n-574 NIC eth0", "Machine/metal-a NIC eth0", libvirtMAC},
		{"vSphere pins and derivation", []api.Object{vsphere, aVSphere, bVSphere}, "Machine/derived NIC eth0", "Machine/authored NIC eth0", vsphereMAC},
		{"one pinned NIC of one Machine", []api.Object{vsphere, onePinned}, "Machine/derived NIC eth0", "Machine/derived NIC eth1", vsphereMAC},
		{"trunk and guest", []api.Object{trunks, libvirt, tagged, trunkPeer}, "InfraProvider/trunks trunk br-8654", "Machine/trunk-peer-325 NIC eth0",
			TrunkMAC(contextName, trunks.Name(), "br-8654")},
		{"two NICs of one Machine", []api.Object{libvirt, sameMachine}, "Machine/same-node NIC n-4122", "Machine/same-node NIC n-12124",
			InterfaceMAC(contextName, sameMachine.Name(), "n-4122")},
		{"both authored", []api.Object{baremetal, aMetal, bMetal}, "", "", ""},
		{"distinct", []api.Object{libvirt, vsphere, aLibvirt, aVSphere}, "", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog := api.NewCatalog(test.objects)
			err := GuestMACCollision(catalog, contextName)
			if test.sharedMAC == "" {
				if err != nil {
					t.Fatalf("distinct or authored addresses were refused: %v", err)
				}
				return
			}
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "substrate.nic-mac-shared" {
				t.Fatalf("collision reports = %+v", reported)
			}
			if test.name == "one pinned NIC of one Machine" && !strings.Contains(reported[0].Remediation, "derives the shared address") {
				t.Errorf("the remedy does not distinguish the derived NIC from the pin: %s", reported[0].Remediation)
			}
			for _, want := range []string{test.first, test.second, test.sharedMAC} {
				if !strings.Contains(reported[0].Message, want) {
					t.Errorf("collision omitted %q from %q", want, reported[0].Message)
				}
			}
		})
	}
}

func TestGuestMACClaimsOneAddressForSharedTrunk(t *testing.T) {
	lab := topologyProvider("lab", "host", "8000", topologyProfile())
	catalog := api.NewCatalog([]api.Object{
		lab,
		taggedNetwork("storage", lab.Name(), "br-trunk", "192.0.2.1/24", 140),
		taggedNetwork("public", lab.Name(), "br-trunk", "203.0.113.1/24", 150),
	})
	want := GuestMAC{MAC: TrunkMAC("lab", lab.Name(), "br-trunk"), NIC: "br-trunk", Provider: lab.Name(), Derived: true}
	if claims := GuestMACClaims(catalog, "lab"); len(claims) != 1 || claims[0] != want {
		t.Fatalf("claims = %+v, want only %+v", claims, want)
	}
}
