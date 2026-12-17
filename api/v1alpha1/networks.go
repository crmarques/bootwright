package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// NetworkSpec declares the addresses and link capability of a network.
type NetworkSpec struct {
	VLAN     *int            `json:"vlan,omitempty"`
	MTU      *int            `json:"mtu,omitempty"`
	SiteRefs []string        `json:"siteRefs,omitzero"`
	IPv4     *Subnet         `json:"ipv4,omitempty"`
	IPv6     *Subnet         `json:"ipv6,omitempty"`
	Libvirt  *LibvirtNetwork `json:"libvirt,omitempty" explicit:"*"`
}

type Subnet struct {
	CIDR    string `json:"cidr"`
	Gateway string `json:"gateway,omitempty"`
}

type LibvirtNetwork struct {
	ProviderRef       string   `json:"providerRef"`
	Bridge            string   `json:"bridge"`
	Forward           string   `json:"forward,omitempty" enum:"nat,none"`
	HostAddressing    string   `json:"hostAddressing,omitempty" enum:"static,none"`
	HostAddress       string   `json:"hostAddress,omitempty"`
	TaggedNetworkRefs []string `json:"taggedNetworkRefs,omitzero"`
	RoutedNetworkRefs []string `json:"routedNetworkRefs,omitzero"`
}

// MachineNetworkConfigSpec keeps the native NMState document intact. Its static
// addresses come from MachineNetwork during composition.
type MachineNetworkConfigSpec struct {
	DNS     []ServerReference `json:"dns,omitzero"`
	NMState map[string]any    `json:"nmstate"`
}

func usableIP(ip netip.Addr) bool {
	return ip.IsValid() && ip.Zone() == "" && !ip.Is4In6() && !ip.IsUnspecified() && !ip.IsMulticast()
}

func validHost(host string) bool {
	ip, err := netip.ParseAddr(host)
	if err == nil {
		return usableIP(ip)
	}
	return validDomain(host)
}

var bridgeName = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,14}$`)

// Addressless reports a managed Network that the host carries without an address.
func (s NetworkSpec) Addressless() bool {
	return s.Libvirt != nil && s.Libvirt.HostAddressing == "none"
}

// LibvirtAddress selects the single family configured on the host.
func (s NetworkSpec) LibvirtAddress() (netip.Addr, string) {
	if s.Libvirt == nil || s.Addressless() {
		return netip.Addr{}, ""
	}
	host := s.Libvirt.HostAddress
	subnets := []*Subnet{s.IPv4, s.IPv6}
	for _, sub := range subnets {
		if host == "" && sub != nil {
			host = sub.Gateway
		}
	}
	ip, err := netip.ParseAddr(host)
	if err == nil && usableIP(ip) {
		for _, sub := range subnets {
			if sub == nil {
				continue
			}
			prefix, err := netip.ParsePrefix(sub.CIDR)
			if err == nil && prefix.Contains(ip) && (!ip.Is4() || prefix.Bits() >= 31 || ip != prefix.Addr() && prefix.Contains(ip.Next())) {
				return ip, sub.CIDR
			}
		}
	}
	return netip.Addr{}, ""
}

func (s NetworkSpec) validate() error {
	if l := s.Libvirt; l != nil {
		if !bridgeName.MatchString(l.Bridge) {
			return errors.New("spec.libvirt.bridge must name a host bridge")
		}
		if s.VLAN != nil && (s.IPv6 != nil || s.MTU != nil && *s.MTU != 1500 || strings.Contains(l.Bridge, ".") || len(fmt.Sprintf("%s.%d", l.Bridge, *s.VLAN)) > 15) {
			return errors.New("tagged libvirt networks require IPv4, MTU 1500 and a valid VLAN device name")
		}
		if len(l.RoutedNetworkRefs) > 0 && s.VLAN == nil {
			return errors.New("spec.libvirt.routedNetworkRefs requires a tagged Network")
		}
		if s.Addressless() && (s.VLAN == nil || l.Forward != "none" || l.HostAddress != "" || len(l.RoutedNetworkRefs) > 0) {
			return errors.New("spec.libvirt.hostAddressing none requires a tagged Network, forward none, no hostAddress and no routedNetworkRefs")
		}
	}

	seen := make(map[string]bool)
	for _, site := range s.SiteRefs {
		if !validName(site) || seen[site] {
			return errors.New("spec.siteRefs requires distinct site names")
		}
		seen[site] = true
	}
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
	if err != nil || !usableIP(gateway) || !prefix.Contains(gateway) {
		return false
	}
	// Both endpoints of a /31 are usable. Larger subnets reserve their ends.
	return !ipv4 || prefix.Bits() >= 31 || (gateway != address && prefix.Contains(gateway.Next()))
}
