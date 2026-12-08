package substrate

import (
	"cmp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// GuestMAC identifies a Machine NIC or a trunk that names its bridge as NIC.
type GuestMAC struct {
	MAC, Machine, NIC, Provider string
	Derived                     bool
}

// GuestMACClaims derives Machine and provider trunk addresses without host reads.
func GuestMACClaims(catalog api.Catalog, contextName string) []GuestMAC {
	return (LibvirtIdentity{Context: contextName}).GuestMACClaims(catalog)
}

func (identity LibvirtIdentity) GuestMACClaims(catalog api.Catalog) []GuestMAC {
	var claims []GuestMAC
	for _, provider := range catalog.OfKind(api.InfraProvider) {
		arm := Variant(provider)
		if arm == "" {
			continue
		}
		for _, machine := range HostedMachines(catalog, provider.Name()) {
			for _, nic := range MachineNICs(machine) {
				mac, derived := guestMACAddress(arm, identity, machine, nic)
				if mac != "" {
					claims = append(claims, GuestMAC{MAC: mac, Machine: machine.Name(), NIC: nic, Provider: provider.Name(), Derived: derived})
				}
			}
		}
		if arm == ArmLibvirt {
			claims = append(claims, trunkMACClaims(catalog, provider, identity)...)
		}
	}
	slices.SortFunc(claims, func(a, b GuestMAC) int {
		return cmp.Or(strings.Compare(a.Provider, b.Provider), strings.Compare(a.Machine, b.Machine), strings.Compare(a.NIC, b.NIC))
	})
	return claims
}

func guestMACAddress(arm Arm, identity LibvirtIdentity, machine api.Object, nic string) (string, bool) {
	authored := MachineMAC(machine, nic)
	switch arm {
	case ArmBaremetal:
		return strings.ToLower(authored), false
	case ArmVSphere:
		return NICAddress(arm, identity.Context, machine, nic), authored == ""
	case ArmLibvirt:
		return identity.InterfaceMAC(machine.Name(), nic), true
	default:
		return InterfaceMAC(identity.Context, machine.Name(), nic), true
	}
}

func trunkMACClaims(catalog api.Catalog, provider api.Object, identity LibvirtIdentity) []GuestMAC {
	var claims []GuestMAC
	seen := map[string]bool{}
	for _, segment := range Segments(catalog, provider).Items() {
		network, managed := ManagedSegmentNetwork(segment)
		if !managed || !network.Tagged() || seen[network.Bridge] {
			continue
		}
		seen[network.Bridge] = true
		claims = append(claims, GuestMAC{MAC: identity.TrunkMAC(provider.Name(), network.Bridge),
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

// GuestMACCollision reports derived-address collisions. Admission checks authored pairs.
func GuestMACCollision(catalog api.Catalog, contextName string) error {
	return (LibvirtIdentity{Context: contextName}).GuestMACCollision(catalog)
}

func (identity LibvirtIdentity) GuestMACCollision(catalog api.Catalog) error {
	seen := map[string]GuestMAC{}
	for _, claim := range identity.GuestMACClaims(catalog) {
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
