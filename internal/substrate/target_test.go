package substrate

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

// targetCatalog holds one provider of each realized arm, a guest on the
// libvirt one, a server on the bare-metal one, and an OS-ready Machine that
// authors a controller without being on any provider at all.
func targetCatalog() api.Catalog {
	environment := obj(api.Environment, "env", m("controller", m("machineRef", "controller")))
	controller := obj(api.Machine, "controller", m("os", m("provided", m())))
	host := obj(api.Machine, "host", m("os", m("provided", m())))
	libvirt := obj(api.InfraProvider, "lab", m("libvirt", m("machineRef", "host", "uri", "qemu:///system",
		"bmcEmulation", m("certificateRef", "emulated-bmc-tls", "bindAddress", "192.0.2.1", "port", api.IntegerValue("8000"),
			"auth", m("credentialsRef", "emulated-bmc")))))
	guests := obj(api.NetworkConfig, "guests", m("nmstate", m("interfaces",
		list(m("name", "enp1s0", "type", "ethernet")))))
	guest := obj(api.Machine, "guest", m("hardware", m("providerRef", "lab", "profileRef", "small", "nics", list(m("name", "enp1s0"))),
		"network", m("configRef", "guests"),
		"os", m("install", m("profileRef", "rhel"))))
	metal := obj(api.InfraProvider, "floor", m("baremetal", m("defaults", m("bmc", m("credentialsRef", "shared")))))
	server := obj(api.Machine, "server", m("hardware", m("providerRef", "floor",
		"bmc", m("address", "https://bmc.example.test/redfish/v1/Systems/1", "credentialsRef", "server-bmc", "tls", m("verification", "none")),
		"nics", list(m("name", "eno1", "macAddress", "AA:BB:CC:DD:EE:01"), m("name", "eno2", "macAddress", "aa:bb:cc:dd:ee:02")),
		"rootDisk", m("hints", m("deviceName", "/dev/sda"))),
		"os", m("install", m("profileRef", "rhel", "hostKeyRef", "server-host-key"))))
	standalone := obj(api.Machine, "bastion", m("os", m("provided", m()),
		"hardware", m("bmc", m("address", "https://bastion-bmc.example.test/redfish/v1/Systems/self",
			"credentialsRef", "bastion-bmc"))))
	return api.NewCatalog([]api.Object{environment, controller, host, libvirt, guests, guest, metal, server, standalone})
}

func targetOf(t *testing.T, name string) Target {
	t.Helper()
	catalog := targetCatalog()
	machine, ok := catalog.Find(api.Machine, name)
	if !ok {
		t.Fatalf("fixture has no Machine %q", name)
	}
	target, err := TargetFor(catalog, machine, "lab", "controller")
	if err != nil {
		t.Fatalf("deriving %s: %v", name, diagnostics.Of(err))
	}
	return target
}

// A Machine its substrate creates is reached through the controller that
// realization emulates, proved through the hypervisor's own channel, and acted
// on from the host running it.
func TestAVirtualMachineIsReachedThroughItsEmulatedController(t *testing.T) {
	target := targetOf(t, "guest")
	if target.Substrate != ArmLibvirt || target.Physical {
		t.Fatalf("target = %+v", target)
	}
	if target.Controller.Endpoint != ControllerEndpoint("192.0.2.1", 8000, (LibvirtIdentity{Context: "lab"}).DomainUUID("guest")) {
		t.Fatalf("endpoint = %q", target.Controller.Endpoint)
	}
	if target.Controller.CredentialsRef != "emulated-bmc" {
		t.Fatalf("credentials = %q", target.Controller.CredentialsRef)
	}
	if target.Identity.Channel != ChannelGuestAgent {
		t.Fatalf("channel = %q", target.Identity.Channel)
	}
	if target.Identity.Domain != DomainName("lab", "guest") || target.Identity.URI != "qemu:///system" {
		t.Fatalf("identity = %+v", target.Identity)
	}
	if target.PlacementMachine.Name() != "host" {
		t.Fatalf("placement = %q", target.PlacementMachine.Name())
	}
	if len(target.Interfaces) != 1 || target.Interfaces[0].Name != "enp1s0" {
		t.Fatalf("interfaces = %+v", target.Interfaces)
	}
	if target.Interfaces[0].MACAddress != (LibvirtIdentity{Context: "lab"}).InterfaceMAC("guest", "enp1s0") {
		t.Fatalf("address = %q", target.Interfaces[0].MACAddress)
	}
}

func TestLibvirtExplicitHostKeySelectsDeliveredIdentity(t *testing.T) {
	catalog := targetCatalog()
	guest, _ := catalog.Find(api.Machine, "guest")
	guest = guest.WithSpec(guest.Spec().WithPath(api.StringValue("guest-host-key"), "os", "install", "hostKeyRef"))
	target, err := TargetFor(catalog, guest, "lab", "controller")
	if err != nil || target.Identity.Channel != ChannelDeliveredKey || target.Identity.HostKeyRef != "guest-host-key" || target.Identity.URI != "" || target.Identity.Domain != "" || target.Physical {
		t.Fatalf("explicit host key did not select a private, pinned identity: %+v %v", target, err)
	}
}

// An emulated controller on an IPv6 listener is named with the address
// bracketed, so its endpoint reads under the one grammar an authored controller
// address meets and claims the same bracketed authority. An IPv4 listener's
// endpoint is unchanged.
func TestAnIPv6EmulatedControllerEndpointBracketsItsAddress(t *testing.T) {
	uuid := (LibvirtIdentity{Context: "lab"}).DomainUUID("guest")
	objects := targetCatalog().Objects()
	for index, object := range objects {
		if object.Kind() == api.InfraProvider && object.Name() == "lab" {
			objects[index] = object.WithSpec(object.Spec().WithPath(api.StringValue("fd00::1"), "libvirt", "bmcEmulation", "bindAddress"))
		}
	}
	catalog := api.NewCatalog(objects)
	guest, _ := catalog.Find(api.Machine, "guest")
	target, err := TargetFor(catalog, guest, "lab", "controller")
	if err != nil {
		t.Fatalf("deriving guest: %v", diagnostics.Of(err))
	}
	want := "https://[fd00::1]:8000/redfish/v1/Systems/" + uuid
	if target.Controller.Endpoint != want || ControllerEndpoint("fd00::1", 8000, uuid) != want {
		t.Fatalf("endpoint = %q, want %q", target.Controller.Endpoint, want)
	}
	if endpoint, ok := NormalizeControllerEndpoint(want); !ok || endpoint != want {
		t.Fatalf("the controller address grammar read %q as %q, ok = %v", want, endpoint, ok)
	}
	if key := infrastructureservices.ControllerReservationKey(want).String(); key != "bmc:[fd00::1]:8000/"+uuid {
		t.Fatalf("claim key = %q", key)
	}
	if socket := ControllerSocket("fd00::1", 8000); socket != "[fd00::1]:8000" {
		t.Fatalf("socket = %q", socket)
	}
	if endpoint := ControllerEndpoint("192.0.2.1", 8000, uuid); endpoint != "https://192.0.2.1:8000/redfish/v1/Systems/"+uuid {
		t.Fatalf("IPv4 endpoint = %q", endpoint)
	}
}

// A physical Machine is reached at the controller it authors, from the
// controller Machine, and carries both the hardware it must prove and the key
// its installation will deliver.
func TestAPhysicalMachineIsReachedAtTheControllerItAuthors(t *testing.T) {
	target := targetOf(t, "server")
	if target.Substrate != ArmBaremetal || !target.Physical {
		t.Fatalf("target = %+v", target)
	}
	if target.Controller.Endpoint != "https://bmc.example.test/redfish/v1/Systems/1" {
		t.Fatalf("endpoint = %q", target.Controller.Endpoint)
	}
	if target.Controller.TLSVerify {
		t.Fatal("a declared verification opt-out must reach the consumer")
	}
	if target.Identity.Channel != ChannelDeliveredKey || target.Identity.HostKeyRef != "server-host-key" {
		t.Fatalf("identity = %+v", target.Identity)
	}
	if target.Identity.Domain != "" || target.Identity.URI != "" {
		t.Fatal("a machine with no hypervisor names none")
	}
	if target.RootDeviceHints.DeviceName != "/dev/sda" {
		t.Fatalf("root device = %q", target.RootDeviceHints.DeviceName)
	}
	if target.PlacementMachine.Name() != "controller" {
		t.Fatalf("placement = %q", target.PlacementMachine.Name())
	}
}

// Every declared address is compared in one spelling, so hardware reporting a
// different case still proves the machine.
func TestDeclaredHardwareAddressesAreComparableInOneSpelling(t *testing.T) {
	interfaces := targetOf(t, "server").Interfaces
	if len(interfaces) != 2 {
		t.Fatalf("interfaces = %+v", interfaces)
	}
	for _, declared := range interfaces {
		if declared.MACAddress != "aa:bb:cc:dd:ee:01" && declared.MACAddress != "aa:bb:cc:dd:ee:02" {
			t.Fatalf("address is not canonical: %q", declared.MACAddress)
		}
	}
}

// A Machine no substrate realizes is still reachable when it authors its own
// controller, and needs no realization to have happened first.
func TestAnAuthoredControllerAnswersWithoutAProvider(t *testing.T) {
	target := targetOf(t, "bastion")
	if target.Substrate != "" || !target.Physical {
		t.Fatalf("target = %+v", target)
	}
	if target.Controller.Endpoint != "https://bastion-bmc.example.test/redfish/v1/Systems/self" {
		t.Fatalf("endpoint = %q", target.Controller.Endpoint)
	}
	if !target.Controller.TLSVerify {
		t.Fatal("verification is on unless the declaration opts out")
	}
	if target.Identity.Channel != "" {
		t.Fatal("nothing installs this machine, so it proves no identity")
	}
}

// A plain-HTTP controller leg has no TLS to verify, so its controller is
// never reported as verified, while an HTTPS leg keeps its declared mode.
func TestAPlainHTTPControllerLegIsNeverVerified(t *testing.T) {
	for address, verified := range map[string]bool{
		"http://bmc.example.test/redfish/v1/Systems/1":  false,
		"https://bmc.example.test/redfish/v1/Systems/1": true,
	} {
		machine := obj(api.Machine, "server", m("hardware", m("bmc", m("address", address, "credentialsRef", "bmc"))))
		controller, err := authoredController(machine)
		if err != nil || controller.TLSVerify != verified || BMCVerified(MachineBMC(machine)) != verified {
			t.Fatalf("%s: controller = %+v (%v), want verified %v", address, controller, err, verified)
		}
	}
}

// An address that does not name one exact ComputerSystem in its one spelling
// is refused. It is what a destructive operation is aimed at, so it may never
// be ambiguous, and nothing rewrites it: what admission reads, what the claim
// key holds and what a client sends are the same bytes.
func TestAControllerAddressMustNameOneExactSystem(t *testing.T) {
	const system = "/redfish/v1/Systems/1"
	for name, address := range map[string]string{
		"the collection":               "https://bmc.example.test/redfish/v1/Systems",
		"an empty id":                  "https://bmc.example.test/redfish/v1/Systems/",
		"a relative path":              system,
		"another tree":                 "https://bmc.example.test/redfish/v1/Chassis/1",
		"embedded user":                "https://root:secret@bmc.example.test" + system,
		"a nested child":               "https://bmc.example.test/redfish/v1/Systems/1/EthernetInterfaces",
		"no scheme":                    "bmc.example.test" + system,
		"empty":                        "",
		"redfish+http":                 "redfish+http://bmc.example.test" + system,
		"redfish+https":                "redfish+https://bmc.example.test" + system,
		"redfish-virtualmedia+http":    "redfish-virtualmedia+http://bmc.example.test" + system,
		"redfish-virtualmedia+https":   "redfish-virtualmedia+https://bmc.example.test" + system,
		"an upper-case scheme":         "HTTPS://bmc.example.test" + system,
		"surrounding whitespace":       "  https://bmc.example.test" + system + "  ",
		"embedded whitespace":          "https://bmc.example.test/redfish/v1/Systems/a b",
		"embedded tab":                 "https://bmc.example.test/redfish/v1/Systems/a\tb",
		"a trailing slash":             "https://bmc.example.test" + system + "/",
		"an empty query":               "https://bmc.example.test" + system + "?",
		"a query":                      "https://bmc.example.test" + system + "?a=b",
		"an empty fragment":            "https://bmc.example.test" + system + "#",
		"an empty port":                "https://bmc.example.test:" + system,
		"a leading-zero port":          "https://bmc.example.test:0443" + system,
		"an encoded dot":               "https://bmc.example.test/redfish/v1/Systems/%2e",
		"an encoded space":             "https://bmc.example.test/redfish/v1/Systems/a%20b",
		"the dot id":                   "https://bmc.example.test/redfish/v1/Systems/.",
		"the dot-dot id":               "https://bmc.example.test/redfish/v1/Systems/..",
		"an upper-case host":           "https://BMC.example.test" + system,
		"a non-canonical IPv6 literal": "https://[2001:DB8::1]" + system,
		"a zero-padded dotted host":    "https://192.000.002.001" + system,
		"a decimal host":               "https://3232235777" + system,
		"a one-digit host":             "https://1" + system,
		"an underscored host":          "https://bmc_1.example.test" + system,
		"a quote in the id":            "https://bmc.example.test/redfish/v1/Systems/a\"b",
		"a brace in the id":            "https://bmc.example.test/redfish/v1/Systems/a{b}",
		"a semicolon in the id":        "https://bmc.example.test/redfish/v1/Systems/a;b",
	} {
		t.Run(name, func(t *testing.T) {
			if endpoint, ok := NormalizeControllerEndpoint(address); ok || endpoint != "" {
				t.Fatalf("%q was accepted as %q", address, endpoint)
			}
		})
	}
	for _, address := range []string{
		"https://bmc.example.test" + system,
		"http://bmc.example.test" + system,
		"https://bmc.example.test:8443" + system,
		"https://[2001:db8::1]" + system,
		"https://192.0.2.1:8443" + system,
		"https://bmc.example.test/redfish/v1/Systems/System.Embedded.1",
		"https://bmc.example.test/redfish/v1/Systems/4c4c4544-0042-3510-8054-b2c04f4e3032",
		"https://bmc.example.test/redfish/v1/Systems/a-b_c~d",
	} {
		t.Run(address, func(t *testing.T) {
			if endpoint, ok := NormalizeControllerEndpoint(address); !ok || endpoint != address {
				t.Fatalf("endpoint = %q, ok = %v, want the address unchanged", endpoint, ok)
			}
		})
	}
}

// An arm no capability implements refuses before anything registers, and the
// refusal is derived in one place so adding an arm narrows it exactly once.
func TestAnUnrealizedSubstrateRefuses(t *testing.T) {
	unknown := obj(api.InfraProvider, "vc", m("unspecified", m()))
	machine := obj(api.Machine, "vm", m("hardware", m("providerRef", "vc"), "os", m("clusterInstalled", m())))
	catalog := api.NewCatalog([]api.Object{
		obj(api.Environment, "env", m("controller", m("machineRef", "controller"))),
		obj(api.Machine, "controller", m("os", m("provided", m()))), unknown, machine,
	})
	if _, err := TargetFor(catalog, machine, "lab", "controller"); err == nil {
		t.Fatal("an unrealized substrate was accepted")
	}
	var unrealizable [][3]string
	for _, found := range Unrealizable(catalog) {
		unrealizable = append(unrealizable, [3]string{found.Object.Identity(), found.Reason, found.Remediation})
	}
	want := [][3]string{
		{"InfraProvider/vc", "this executable realizes no provider on the substrate it declares",
			"remove InfraProvider/vc and the Machines it hosts from the selected Environment, or declare them on a baremetal, kubevirt, libvirt or vsphere provider"},
		{"Machine/vm", "its provider InfraProvider/vc is on a substrate this executable does not realize",
			"host Machine/vm on a baremetal, kubevirt, libvirt or vsphere provider, declare its operating system provided, or remove it from the selected Environment"},
	}
	if !slices.Equal(unrealizable, want) {
		t.Fatalf("unrealizable = %q, want %q", unrealizable, want)
	}
	if len(Unrealizable(targetCatalog())) != 0 {
		t.Fatal("every arm of the fixture is realized")
	}
}

// A physical machine that declares no hardware to prove itself by is refused
// at derivation, because the proof before an erasure has nothing to compare.
func TestAPhysicalMachineWithoutDeclaredHardwareRefuses(t *testing.T) {
	metal := obj(api.InfraProvider, "floor", m("baremetal", m()))
	machine := obj(api.Machine, "bare", m("hardware", m("providerRef", "floor", "bmc", m("address", "https://b.example.test/redfish/v1/Systems/1",
		"credentialsRef", "bmc")),
		"os", m("install", m("profileRef", "rhel"))))
	catalog := api.NewCatalog([]api.Object{
		obj(api.Environment, "env", m("controller", m("machineRef", "controller"))),
		obj(api.Machine, "controller", m("os", m("provided", m()))), metal, machine,
	})
	_, err := TargetFor(catalog, machine, "lab", "controller")
	if reported := diagnostics.Of(err); err == nil || len(reported) != 1 || reported[0].Message != "the Machine declares no hardware NIC to prove it by" {
		t.Fatalf("a physical machine with no declared NIC: %v", reported)
	}
}

// A controller that declares a trust bundle carries it to every consumer, so
// the bundle is the one anchor of that leg whether the Machine is on a
// bare-metal provider or on none. An emulated controller serves plain HTTP
// and never carries one.
func TestTargetCarriesTheControllerTrustBundle(t *testing.T) {
	bundled := map[string]string{"server": "server-bmc-ca", "bastion": "bastion-bmc-ca"}
	objects := targetCatalog().Objects()
	for index, object := range objects {
		if bundle, ok := bundled[object.Name()]; ok && object.Kind() == api.Machine {
			objects[index] = object.WithSpec(object.Spec().WithPath(m("trustBundleRef", bundle),
				"hardware", "bmc", "tls"))
		}
	}
	bundled["guest"] = "emulated-bmc-tls"
	catalog := api.NewCatalog(objects)
	for _, name := range []string{"server", "bastion", "guest"} {
		machine, _ := catalog.Find(api.Machine, name)
		target, err := TargetFor(catalog, machine, "lab", "controller")
		if err != nil {
			t.Fatalf("deriving %s: %v", name, diagnostics.Of(err))
		}
		if target.Controller.TrustBundleRef != bundled[name] || !target.Controller.TLSVerify {
			t.Fatalf("%s's controller = %+v, want bundle %q", name, target.Controller, bundled[name])
		}
	}
	if bundle := targetOf(t, "server").Controller.TrustBundleRef; bundle != "" {
		t.Fatalf("a controller declaring no bundle carries %q", bundle)
	}
}

func TestEmulatedMediaUsesAutomaticVerifiedTrust(t *testing.T) {
	media := targetOf(t, "guest").Controller.VirtualMedia
	if media != (VirtualMedia{Trust: TrustImportCertificate, EnableVerification: true, RemoveCertificate: true}) {
		t.Fatalf("emulated media policy = %+v", media)
	}
}

func vsphereTargetFixture() (provider, guest, controller api.Object) {
	const server = "2001:db8::10"
	placement := m("name", "guests", "server", server, "datacenter", "/dc", "computeCluster", "/dc/host/compute",
		"resourcePool", "/dc/host/compute/Resources", "datastore", "/dc/datastore/guests", "folder", "/dc/vm/guests")
	profile := m("name", "small", "tpm", m(), "placementRef", "guests", "cpu", api.IntegerValue("2"), "memoryMiB", api.IntegerValue("4096"), "diskGiB", api.IntegerValue("20"))
	provider = obj(api.InfraProvider, "vc", m("vsphere", m("vcenters", list(m("server", server, "credentialsRef", "login", "trustBundleRef", "ca")),
		"machineProfiles", list(profile), "placements", list(placement)), "segments", list(m("name", "guests", "vsphere", m("portgroup", "/dc/network/guests")))))
	guest = obj(api.Machine, "guest", m("hardware", m("providerRef", "vc", "profileRef", "small", "nics", list(m("name", "lan", "macAddress", "00:50:56:3F:FE:AB"), m("name", "aux"))),
		"os", m("install", m("profileRef", "linux", "hostKeyRef", "guest-key"))))
	return provider, guest, obj(api.Machine, "controller", m("os", m("provided", m())))
}

func TestVSphereTargetPinsTheSelectedControllerIdentityAndMedia(t *testing.T) {
	provider, guest, controller := vsphereTargetFixture()
	catalog := api.NewCatalog([]api.Object{provider, guest, controller})
	const ownerID = "ctx-cccccccccccccccccccccccccccccccc"
	target, err := TargetForContext(catalog, guest, LibvirtIdentity{Context: "lab", OwnershipID: ownerID}, controller.Name())
	if err != nil {
		t.Fatal(err)
	}
	if target.Substrate != ArmVSphere || target.Delivery != DeliveryPush || target.PlacementMachine.Identity() != controller.Identity() || target.Physical || !target.TPM2 {
		t.Fatalf("unexpected target: %+v", target)
	}
	if target.Controller.Endpoint != "https://[2001:db8::10]:443" || !target.Controller.TLSVerify || target.Controller.CredentialsRef != "login" || target.Controller.TrustBundleRef != "ca" {
		t.Fatalf("wrong vCenter session: %+v", target.Controller)
	}
	if target.Identity.Channel != ChannelDeliveredKey || target.Identity.HostKeyRef != "guest-key" {
		t.Fatalf("guest identity: %+v", target.Identity)
	}
	if len(target.Interfaces) != 2 || target.Interfaces[0] != (Interface{Name: "lan", MACAddress: "00:50:56:3f:fe:ab"}) || target.Interfaces[1].Name != "aux" {
		t.Fatalf("vNIC order or authored address changed: %+v", target.Interfaces)
	}
	addr := target.Interfaces[1].MACAddress
	if addr < "00:50:56:00:00:00" || addr > "00:50:56:3f:ff:ff" || addr != NICAddress(ArmVSphere, "lab", guest, "aux") || addr == NICAddress(ArmVSphere, "other", guest, "aux") {
		t.Fatalf("derived vSphere address %q", addr)
	}
	if got := NICAddress(ArmLibvirt, "lab", guest, "aux"); got != InterfaceMAC("lab", guest.Name(), "aux") {
		t.Fatalf("vSphere derivation changed libvirt's NIC address to %s", got)
	}
	port := target.MachinePort("Test")
	if !port.Verify || port.Endpoint != target.Controller.Endpoint || port.CAVariable != "controllerCATest" || port.PasswordVariable != "controllerPasswordTest" || port.PinnedUUIDVariable == "" || port.PinnedSerialVariable == "" {
		t.Fatalf("loss of trust or identity during port projection: %+v", port)
	}
	var media VSphereMedia
	if err := json.Unmarshal([]byte(port.MediaVolume), &media); err != nil {
		t.Fatal(err)
	}
	if media.Datacenter != "/dc" || media.Datastore != "/dc/datastore/guests" || media.Folder != "bootwright-vmedia" || media.Owner == "" || !strings.HasPrefix(media.Name, "bw-guest-") {
		t.Fatalf("media volume: %+v", media)
	}
	inventory, _, found := VSpherePlacement(provider, guest, catalog)
	if !found || inventory.ComputeCluster != "/dc/host/compute" || inventory.ResourcePool != "/dc/host/compute/Resources" || inventory.Folder != "/dc/vm/guests" {
		t.Fatalf("unresolved vSphere destination: %+v", inventory)
	}
	staged := provider.WithSpec(provider.Spec().WithPath(m("datastore", "/dc/datastore/private", "folder", "staging"), "vsphere", "isoStaging"))
	overridden := VSphereMediaFor(staged, inventory, "lab", guest.Name(), ownerID)
	if overridden.Folder != "staging" || overridden.Datastore != "/dc/datastore/private" || overridden.Name != media.Name || overridden.Owner != media.Owner {
		t.Fatalf("staging override changed machine ownership: %+v", overridden)
	}
	if VSphereMediaFor(provider, inventory, "other", guest.Name(), ownerID).Owner == media.Owner || VSphereMediaFor(provider, inventory, "lab", "peer", ownerID).Name == media.Name {
		t.Fatal("two different machines can retrieve the same media reservation")
	}
	other := VSphereMediaFor(provider, inventory, "lab", guest.Name(), "ctx-dddddddddddddddddddddddddddddddd")
	if other.Name != media.Name || other.Owner == media.Owner {
		t.Fatalf("a new incarnation did not keep the inventory address and replace its owner: %+v, %+v", media, other)
	}
}

func TestVSphereTargetRefusesIncompleteInventoryBeforeBinding(t *testing.T) {
	provider, guest, controller := vsphereTargetFixture()
	for _, tc := range []struct {
		name, code      string
		provider, guest api.Object
		controller      string
	}{
		{"missing provider", "api.reference", provider, guest.WithSpec(guest.Spec().WithPath(api.StringValue("missing"), "hardware", "providerRef")), controller.Name()},
		{"missing profile", "api.reference", provider, guest.WithSpec(guest.Spec().WithPath(api.StringValue("missing"), "hardware", "profileRef")), controller.Name()},
		{"missing vCenter", "api.reference", provider.WithSpec(provider.Spec().WithPath(list(), "vsphere", "vcenters")), guest, controller.Name()},
		{"missing placement", "api.reference", provider.WithSpec(provider.Spec().WithPath(list(), "vsphere", "placements")), guest, controller.Name()},
		{"missing controller", "api.reference", provider, guest, "missing"},
		{"missing vNIC", "api.required", provider, guest.WithSpec(guest.Spec().WithPath(list(), "hardware", "nics")), controller.Name()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := api.NewCatalog([]api.Object{tc.provider, tc.guest, controller})
			target, err := TargetFor(catalog, tc.guest, "lab", tc.controller)
			issues := diagnostics.Of(err)
			if len(issues) != 1 || issues[0].Code != tc.code || target.Controller.Endpoint != "" {
				t.Fatalf("target = %+v, issues = %+v", target, issues)
			}
		})
	}
}
