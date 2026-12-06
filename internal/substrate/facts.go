package substrate

import (
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/secrets"
)

type facts struct {
	requiredInstallKey bool
	clusterMachines    bool
	templateClone      bool
	taggedCarriage     bool
	precedesController bool
	virtual            bool
	deliveredHostKey   bool
	delivery           string
	accessCredential   bool
	bridgedGuests      bool
	tools              []string
	credential         [2]secrets.Part
	portPinned         bool
	emulatedBMC        bool
	hypervisorClient   bool
	templateField      string
	controllerName     string
}

var account = [2]secrets.Part{secrets.UsernamePart, secrets.PasswordPart}

var armFacts = map[Arm]facts{
	ArmBaremetal: {requiredInstallKey: true, clusterMachines: true, taggedCarriage: true, deliveredHostKey: true, delivery: DeliveryFetch, accessCredential: true, credential: account, controllerName: "BMC"},
	ArmLibvirt:   {clusterMachines: true, taggedCarriage: true, precedesController: true, virtual: true, deliveredHostKey: true, delivery: DeliveryFetch, bridgedGuests: true, credential: account, emulatedBMC: true, hypervisorClient: true, controllerName: "emulated management controller"},
	ArmVSphere:   {requiredInstallKey: true, templateField: "template", templateClone: true, taggedCarriage: true, virtual: true, delivery: DeliveryPush, accessCredential: true, deliveredHostKey: true, portPinned: true, credential: account, controllerName: "VM on its vCenter"},
	ArmKubeVirt:  {templateField: "templateSnapshotRef", clusterMachines: true, virtual: true, delivery: DeliveryPush, accessCredential: true, tools: []string{"virtctl"}, credential: [2]secrets.Part{secrets.ValuePart}, portPinned: true, controllerName: "VirtualMachine on its host cluster"},
}

// TemplateSourceField names an arm's authoring field for a native template source.
func TemplateSourceField(arm Arm) string { return armFacts[arm].templateField }

func UsesTemplateSnapshot(catalog api.Catalog, machine api.Object) bool {
	_, profile, found := SelectedProfile(catalog, machine)
	install, available := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	return found && profile.Has("templateSnapshotRef") && available && install.Spec().Has("installer", "templateClone")
}

func RequiresInstallHostKey(provider api.Object) bool {
	return armFacts[Variant(provider)].requiredInstallKey
}

func SupportsDeliveredHostKey(provider api.Object) bool {
	return armFacts[Variant(provider)].deliveredHostKey
}

func PortPinned(arm Arm) bool { return armFacts[arm].portPinned }

func EmulatedBMC(arm Arm) bool { return armFacts[arm].emulatedBMC }

func ControllerName(arm Arm) string { return armFacts[arm].controllerName }

func ControllerCredential(arm Arm) (user, password secrets.Part) {
	credential, ok := armFacts[arm]
	if !ok {
		return secrets.UsernamePart, secrets.PasswordPart
	}
	return credential.credential[0], credential.credential[1]
}

func DeliveryOf(arm Arm) string {
	if fact, ok := armFacts[arm]; ok {
		return fact.delivery
	}
	return DeliveryFetch
}

func ControllerCredentialIsAccess(arm Arm) bool { return armFacts[arm].accessCredential }

func BridgedGuests(arm Arm) bool { return armFacts[arm].bridgedGuests }

func ProviderTools(provider api.Object) []string { return armFacts[Variant(provider)].tools }

// ClientsOf names the controller clients one substrate arm runs its effects with.
func ClientsOf(arm Arm) []string { return slices.Clone(armFacts[arm].tools) }

func IsRealized(provider api.Object) bool {
	return slices.Contains(Realized(), Variant(provider))
}

func HostMachine(provider api.Object) string {
	return provider.Spec().Get("libvirt", "machineRef").Text()
}

func ProvidersHostedOn(catalog api.Catalog, machine string) []string {
	var hosted []string
	for _, provider := range ProvidersOn(catalog, ArmLibvirt) {
		if HostMachine(provider) == machine {
			hosted = append(hosted, provider.Name())
		}
	}
	return hosted
}

func NeedsHypervisorClient(provider api.Object) bool {
	return slices.ContainsFunc(Arms(), func(arm Arm) bool { return armFacts[arm].hypervisorClient && provider.Spec().Has(string(arm)) })
}

func NamesHostCluster(provider api.Object) bool { return HostCluster(provider) != "" }

func HostCluster(provider api.Object) string {
	if Variant(provider) != ArmKubeVirt {
		return ""
	}
	return provider.Spec().Get("kubevirt", "hostClusterRef").Text()
}

type ManagedNetwork struct {
	Prefix, CIDR, Bridge, Forward string
	Addressless                   bool
	VLAN                          int
}

func (n ManagedNetwork) Tagged() bool { return n.VLAN != 0 }

func (n ManagedNetwork) HostDevice() string {
	if n.Tagged() {
		return LegDevice(n.Bridge, n.VLAN)
	}
	return n.Bridge
}

func ManagedSegmentNetwork(segment api.Value) (ManagedNetwork, bool) {
	managed := segment.Get("managed")
	if !managed.Present() {
		return ManagedNetwork{}, false
	}
	vlan, _ := managed.Get("vlan").Int64()
	return ManagedNetwork{Prefix: managed.Get("address").Text(), CIDR: managed.Get("cidr").Text(), Addressless: managed.Get("hostAddressing").Text() == "none",
		Bridge: segment.Get("libvirt", "bridge").Text(), Forward: managed.Get("forward").Text(), VLAN: int(vlan)}, true
}

func SegmentMTU(segment api.Value) int64 {
	if mtu, ok := segment.Get("mtu").Int64(); ok {
		return mtu
	}
	return defaultMTU
}

func EmittedMTU(segment api.Value) int {
	if mtu := SegmentMTU(segment); mtu != defaultMTU {
		return int(mtu)
	}
	return 0
}

type AddressClaim struct{ Path, Address string }

func AddressClaims(o api.Object) []AddressClaim {
	if IsManagedNetwork(o) {
		if address, ok := HostAddress(o); ok {
			return []AddressClaim{{Path: "spec.libvirt.hostAddress", Address: address.Addr().String()}}
		}
		return nil
	}
	if o.Kind() != api.InfraProvider {
		return nil
	}
	return []AddressClaim{{Path: "spec.libvirt.bmcEmulation.bindAddress",
		Address: o.Spec().Get("libvirt", "bmcEmulation", "bindAddress").Text()}}
}

func SelectedProfile(catalog api.Catalog, machine api.Object) (api.Object, api.Value, bool) {
	provider, found := catalog.Find(api.InfraProvider, MachineProviderRef(machine))
	arm := Variant(provider)
	if !found || arm == "" {
		return provider, api.Value{}, false
	}
	for _, profile := range provider.Spec().Get(string(arm), "machineProfiles").Items() {
		if profile.Get("name").Text() == MachineProfileRef(machine) {
			return provider, profile, true
		}
	}
	return provider, api.Value{}, false
}

func ClusterBounds(arms ...Arm) (fanout int, allowance, margin time.Duration) {
	if len(arms) == 0 {
		arms = []Arm{ArmLibvirt}
	}
	fanout = 16
	for _, arm := range arms {
		bounds, ok := MachineBoundsFor(arm)
		if !ok {
			continue
		}
		fanout = min(fanout, bounds.Fanout)
		allowance = max(allowance, bounds.BootAllowance)
		margin = max(margin, bounds.NodeMargin)
	}
	return fanout, allowance, margin
}

func SupportsTemplateClone(arm Arm) bool { return armFacts[arm].templateClone }

func SupportsClusterMachines(arm Arm) bool { return armFacts[arm].clusterMachines }

func MachinePrecedesController(arm Arm) bool { return armFacts[arm].precedesController }

func TaggedCarriage(arm Arm) bool { return armFacts[arm].taggedCarriage }

func VirtualArm(arm Arm) bool { return armFacts[arm].virtual }
