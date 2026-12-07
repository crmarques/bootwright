package substrate

import (
	"cmp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// GuestMAC is one address held by a Machine NIC or a provider's tagged trunk.
// A trunk names its bridge in NIC and leaves Machine empty.
type GuestMAC struct {
	MAC, Machine, NIC, Provider string
	Derived                     bool
}

// GuestMACClaims lists the addresses a context's realized Machines and
// provider trunks use. It derives only names and reads no host.
func GuestMACClaims(catalog api.Catalog, contextName string) []GuestMAC {
	var claims []GuestMAC
	for _, provider := range catalog.OfKind(api.InfraProvider) {
		arm := Variant(provider)
		if arm == "" {
			continue
		}
		for _, machine := range HostedMachines(catalog, provider.Name()) {
			for _, nic := range MachineNICs(machine) {
				mac, derived := guestMACAddress(arm, contextName, machine, nic)
				if mac != "" {
					claims = append(claims, GuestMAC{MAC: mac, Machine: machine.Name(), NIC: nic, Provider: provider.Name(), Derived: derived})
				}
			}
		}
		if arm == ArmLibvirt {
			claims = append(claims, trunkMACClaims(catalog, provider, contextName)...)
		}
	}
	slices.SortFunc(claims, func(a, b GuestMAC) int {
		return cmp.Or(strings.Compare(a.Provider, b.Provider), strings.Compare(a.Machine, b.Machine), strings.Compare(a.NIC, b.NIC))
	})
	return claims
}

func guestMACAddress(arm Arm, contextName string, machine api.Object, nic string) (string, bool) {
	authored := MachineMAC(machine, nic)
	switch arm {
	case ArmBaremetal:
		return strings.ToLower(authored), false
	case ArmVSphere:
		return NICAddress(arm, contextName, machine, nic), authored == ""
	default:
		return InterfaceMAC(contextName, machine.Name(), nic), true
	}
}

func trunkMACClaims(catalog api.Catalog, provider api.Object, contextName string) []GuestMAC {
	var claims []GuestMAC
	seen := map[string]bool{}
	for _, segment := range Segments(catalog, provider).Items() {
		network, managed := ManagedSegmentNetwork(segment)
		if !managed || !network.Tagged() || seen[network.Bridge] {
			continue
		}
		seen[network.Bridge] = true
		claims = append(claims, GuestMAC{MAC: TrunkMAC(contextName, provider.Name(), network.Bridge),
			NIC: network.Bridge, Provider: provider.Name(), Derived: true})
	}
	return claims
}

func (claim GuestMAC) owner() string {
	if claim.Machine == "" {
		return "InfraProvider/" + claim.Provider + " trunk " + claim.NIC
	}
	return "Machine/" + claim.Machine + " NIC " + claim.NIC
}

// GuestMACCollision refuses the first collision involving a derived address.
// Admission already compares addresses that both Machines authored.
func GuestMACCollision(catalog api.Catalog, contextName string) error {
	seen := map[string]GuestMAC{}
	for _, claim := range GuestMACClaims(catalog, contextName) {
		if before, found := seen[claim.MAC]; found {
			if before.Derived || claim.Derived {
				remedy := guestMACShared.Remedy
				if before.Derived && claim.Derived && before.Machine == claim.Machine && claim.Machine != "" {
					remedy = "rename one of the two NICs in spec.hardware.nics of Machine/" + claim.Machine
				}
				return guestMACShared.Fail(before.owner()+" and "+claim.owner()+" share MAC address "+claim.MAC, remedy)
			}
			continue
		}
		seen[claim.MAC] = claim
	}
	return nil
}
