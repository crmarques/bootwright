package v1alpha1

import (
	"errors"
	"net/netip"
)

// NetworkSpec declares the addresses and link capability of a network.
type NetworkSpec struct {
	VLAN    *int            `json:"vlan,omitempty"`
	MTU     *int            `json:"mtu,omitempty"`
	Sites   []string        `json:"sites,omitzero"`
	IPv4    *Subnet         `json:"ipv4,omitempty"`
	IPv6    *Subnet         `json:"ipv6,omitempty"`
	Libvirt *LibvirtNetwork `json:"libvirt,omitempty"`
}

type Subnet struct {
	CIDR    string `json:"cidr"`
	Gateway string `json:"gateway,omitempty"`
}

type LibvirtNetwork struct {
	ProviderRef       string   `json:"providerRef"`
	Bridge            string   `json:"bridge"`
	Forward           string   `json:"forward,omitempty" enum:"nat,none"`
	HostAddress       string   `json:"hostAddress,omitempty"`
	TaggedNetworkRefs []string `json:"taggedNetworkRefs,omitzero"`
	RoutedNetworkRefs []string `json:"routedNetworkRefs,omitzero"`
}

// NetworkConfigSpec keeps the native NMState document intact. Its static
// addresses come from MachineNetwork during composition.
type NetworkConfigSpec struct {
	DNS     []ServerReference `json:"dns,omitzero"`
	NMState map[string]any    `json:"nmstate"`
}

func (s NetworkSpec) validate() error {
	if s.IPv4 == nil && s.IPv6 == nil {
		return errors.New("spec requires ipv4 or ipv6")
	}
	if s.VLAN != nil && (*s.VLAN < 1 || *s.VLAN > 4094) {
		return errors.New("spec.vlan must be in 1..4094")
	}
	if s.MTU != nil && (*s.MTU < 576 || *s.MTU > 65536 || (s.IPv6 != nil && *s.MTU < 1280)) {
		return errors.New("spec.mtu is outside the range for the declared address family")
	}
	if s.IPv4 != nil && !s.IPv4.validPrefix(true) {
		return errors.New("spec.ipv4 has an invalid prefix or gateway")
	}
	if s.IPv6 != nil && !s.IPv6.validPrefix(false) {
		return errors.New("spec.ipv6 has an invalid prefix or gateway")
	}
	return nil
}

func (s Subnet) validPrefix(ipv4 bool) bool {
	prefix, err := netip.ParsePrefix(s.CIDR)
	if err != nil || prefix.Masked().String() != s.CIDR || prefix.Addr().Is4() != ipv4 {
		return false
	}
	address := prefix.Addr()
	if address.IsLoopback() || address.IsMulticast() || address.Is4In6() {
		return false
	}
	if (ipv4 && prefix.Bits() < 8) || (!ipv4 && (prefix.Bits() < 16 || prefix.Contains(netip.IPv6Loopback()))) {
		return false
	}
	if s.Gateway == "" {
		return true
	}
	gateway, err := netip.ParseAddr(s.Gateway)
	if err != nil || !prefix.Contains(gateway) {
		return false
	}
	// Both endpoints of a /31 are usable. Larger subnets reserve their ends.
	return !ipv4 || prefix.Bits() >= 31 || (gateway != address && prefix.Contains(gateway.Next()))
}
