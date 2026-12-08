package libvirt

import (
	"net/netip"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/substrate"
)

func legsFor(catalog api.Catalog, provider api.Object, identity substrate.LibvirtIdentity) ([]Leg, []Trunk, error) {
	contextName := identity.Context
	var legs []Leg
	var trunks []Trunk
	for _, segment := range substrate.Segments(catalog, provider).Items() {
		managed, isManaged := substrate.ManagedSegmentNetwork(segment)
		if !isManaged || !managed.Tagged() {
			continue
		}
		name := segment.Get("name").Text()
		device := managed.HostDevice()
		if !substrate.SafeSegment(name) || !api.ValidLexical(api.LexicalBridge, managed.Bridge) || len(device) > substrate.MaxInterfaceName {
			return nil, nil, libvirtDeclarationInvalid.Fail("the tagged managed Network/"+name+" names no safe leg device", "rename Network/"+name+" or shorten its spec.libvirt.bridge")
		}
		if prefix, err := netip.ParsePrefix(managed.CIDR); err != nil || !prefix.Addr().Is4() {
			return nil, nil, refusal("api.value", "the tagged managed Network/"+name+" has no IPv4 subnet", "declare its spec.ipv4.cidr")
		}
		if !managed.Addressless {
			if prefix, err := netip.ParsePrefix(managed.Prefix); err != nil || !prefix.Addr().Is4() {
				return nil, nil, refusal("api.value", "the tagged managed Network/"+name+" has no IPv4 host address inside its subnet", "set spec.libvirt.hostAddress or an IPv4 gateway on Network/"+name)
			}
		} else if managed.Forward != "none" {
			return nil, nil, refusal("api.invariant", "addressless Network/"+name+" cannot enable NAT", "set spec.libvirt.forward: none")
		}
		connection := substrate.LegConnectionName(contextName, name)
		legs = append(legs, Leg{Address: managed.Prefix, CIDR: managed.CIDR, Device: device, Forward: managed.Forward, Name: connection, Network: name,
			Trunk: managed.Bridge, UUID: identity.ConnectionUUID(connection), VLAN: managed.VLAN})
		if !slices.ContainsFunc(trunks, func(trunk Trunk) bool { return trunk.Bridge == managed.Bridge }) {
			trunk := substrate.TrunkConnectionName(contextName, provider.Name(), managed.Bridge)
			trunks = append(trunks, Trunk{Bridge: managed.Bridge, MAC: identity.TrunkMAC(provider.Name(), managed.Bridge), Name: trunk,
				UUID: identity.ConnectionUUID(trunk)})
		}
	}
	slices.SortFunc(legs, func(x, y Leg) int { return strings.Compare(x.Name, y.Name) })
	slices.SortFunc(trunks, func(x, y Trunk) int { return strings.Compare(x.Name, y.Name) })
	return legs, trunks, nil
}
