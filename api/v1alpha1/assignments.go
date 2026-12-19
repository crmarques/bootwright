package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
)

type deploymentNetwork struct {
	name     string
	spec     *NetworkSpec
	prefixes []netip.Prefix
}

// Different networks at isolated sites may reuse an address.
type addressKey struct {
	network string
	ip      netip.Addr
}

func (n deploymentNetwork) reachable(site string) bool {
	return len(n.spec.SiteRefs) == 0 || slices.Contains(n.spec.SiteRefs, site)
}

func (n deploymentNetwork) contains(ip netip.Addr) bool {
	for _, p := range n.prefixes {
		if p.Contains(ip) {
			// A /31 has two usable addresses, unlike larger IPv4 subnets.
			return !ip.Is4() || p.Bits() >= 31 || ip != p.Addr() && p.Contains(ip.Next())
		}
	}
	return false
}

func (g *infrastructure) addNetwork(name string, s *NetworkSpec) error {
	n := deploymentNetwork{name: name, spec: s}
	for _, site := range s.SiteRefs {
		if !g.sites[site] {
			return errors.New("spec.siteRefs contains an unknown Environment site")
		}
	}
	for _, subnet := range []*Subnet{s.IPv4, s.IPv6} {
		if subnet != nil {
			p, err := netip.ParsePrefix(subnet.CIDR)
			if err != nil {
				return errors.New("invalid network prefix")
			}
			n.prefixes = append(n.prefixes, p)
		}
	}
	for _, prior := range g.networks {
		if len(s.SiteRefs) != 0 && !slices.ContainsFunc(s.SiteRefs, prior.reachable) {
			continue
		}
		if s.VLAN != nil && prior.spec.VLAN != nil && *s.VLAN == *prior.spec.VLAN {
			return fmt.Errorf("spec.vlan conflicts with Network/%s at a shared site", prior.name)
		}
		for _, p := range n.prefixes {
			if slices.ContainsFunc(prior.prefixes, p.Overlaps) {
				return fmt.Errorf("prefix overlaps Network/%s at a shared site", prior.name)
			}
		}
	}
	if l := s.Libvirt; l != nil {
		provider, ok := lookup[MachineProviderSpec](g.index, MachineProvider, l.ProviderRef)
		if !ok || provider.Libvirt == nil {
			return errors.New("spec.libvirt.providerRef must name a libvirt provider")
		}
		if slices.ContainsFunc(provider.Libvirt.NetworkAttachments, func(seg LibvirtAttachment) bool {
			return seg.Name == name || seg.Bridge == l.Bridge
		}) {
			return errors.New("spec.libvirt conflicts with a provider attachment or bridge")
		}
		for _, o := range g.index {
			p, ok := o.Spec.(*MachineProviderSpec)
			if !ok || p.Libvirt == nil || p.Libvirt.MachineRef != provider.Libvirt.MachineRef {
				continue
			}
			for _, a := range p.Libvirt.NetworkAttachments {
				if a.Bridge == l.Bridge {
					return fmt.Errorf("spec.libvirt.bridge conflicts with %s", o.Identity())
				}
			}
		}
		for _, prior := range g.networks {
			other := prior.spec.Libvirt
			if other == nil {
				continue
			}
			p, ok := lookup[MachineProviderSpec](g.index, MachineProvider, other.ProviderRef)
			if !ok || p.Libvirt == nil || p.Libvirt.MachineRef != provider.Libvirt.MachineRef {
				continue
			}
			shared := l.ProviderRef == other.ProviderRef && s.VLAN != nil && prior.spec.VLAN != nil && *s.VLAN != *prior.spec.VLAN
			if l.Bridge == other.Bridge && !shared {
				return fmt.Errorf("spec.libvirt.bridge conflicts with Network/%s", prior.name)
			}
			for _, ip := range n.prefixes {
				if slices.ContainsFunc(prior.prefixes, ip.Overlaps) {
					return fmt.Errorf("prefix overlaps Network/%s on this hypervisor", prior.name)
				}
			}
		}
		for i, refs := range [][]string{l.TaggedNetworkRefs, l.RoutedNetworkRefs} {
			seen := map[string]bool{}
			for _, ref := range refs {
				peer, ok := lookup[NetworkSpec](g.index, Network, ref)
				if !ok || peer.VLAN == nil || ref == name || seen[ref] || i == 1 && (peer.Libvirt == nil || peer.Libvirt.ProviderRef != l.ProviderRef || peer.Addressless()) {
					return fmt.Errorf("invalid libvirt peer Network/%s", ref)
				}
				seen[ref] = true
			}
		}
		if !s.Addressless() {
			ip, _ := s.LibvirtAddress()
			if !ip.IsValid() {
				return errors.New("spec.libvirt needs a hostAddress or gateway inside the Network")
			}
			g.claims[addressKey{name, ip}] = "Network/" + name
		}
	}
	g.networks = append(g.networks, n)
	return nil
}

// The hypervisor Machine of a provider holds no address in an addressless
// Network that the provider carries.
func (g *infrastructure) hostAddressless(machine string, ip netip.Addr) string {
	for _, n := range g.networks {
		if !n.spec.Addressless() || !n.contains(ip) {
			continue
		}
		if p, ok := lookup[MachineProviderSpec](g.index, MachineProvider, n.spec.Libvirt.ProviderRef); ok && p.Libvirt != nil && p.Libvirt.MachineRef == machine {
			return n.name
		}
	}
	return ""
}

func (g *infrastructure) reserve(owner, address string, allowed func(deploymentNetwork) bool) (deploymentNetwork, error) {
	ip, err := netip.ParseAddr(address)
	var selected deploymentNetwork
	if err == nil && usableIP(ip) {
		for _, n := range g.networks {
			if n.contains(ip) && allowed(n) {
				if selected.name != "" {
					return selected, errors.New("address is ambiguous across reachable Networks")
				}
				selected = n
			}
		}
	}
	if selected.name == "" {
		return selected, errors.New("no usable address in a reachable Network")
	}
	key := addressKey{selected.name, ip}
	if prior := g.claims[key]; prior != "" {
		return selected, fmt.Errorf("address already assigned to %s in Network/%s", prior, selected.name)
	}
	g.claims[key] = owner
	return selected, nil
}

// Read only the NMState paths needed to match interfaces and select an
// install address. Leave native, provider-specific values intact.
type networkLayout struct {
	interfaces map[string]map[string]any
	defaults   map[string]bool
	// Interfaces that carry a default route, by address width in bits.
	defaultRoutes map[int][]string
	nextHops      map[int][]netip.Addr
	parents       map[string][]string
}

func nativeMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func (c MachineNetworkConfigSpec) layout() (networkLayout, error) {
	layout := networkLayout{interfaces: make(map[string]map[string]any), defaults: make(map[string]bool), defaultRoutes: make(map[int][]string), nextHops: make(map[int][]netip.Addr), parents: make(map[string][]string)}
	resolver := nativeMap(c.NMState["dns-resolver"])
	if _, ok := nativeMap(resolver["config"])["server"]; ok && c.DNS != nil {
		return layout, errors.New("spec.dns conflicts with nmstate.dns-resolver.config.server")
	}
	interfaces, ok := c.NMState["interfaces"].([]any)
	if !ok && c.NMState["interfaces"] != nil {
		return layout, errors.New("spec.nmstate.interfaces must be a list")
	}
	seen := make(map[string]bool)
	for i, v := range interfaces {
		iface := nativeMap(v)
		name, _ := iface["name"].(string)
		kind, _ := iface["type"].(string)
		if len(name) == 0 || len(name) > 15 || kind == "" || seen[name] {
			return layout, fmt.Errorf("spec.nmstate.interfaces[%d] requires a unique name and type", i)
		}
		seen[name] = true
		for _, family := range []string{"ipv4", "ipv6"} {
			if data, found := iface[family]; found {
				settings := nativeMap(data)
				addresses, ok := settings["address"].([]any)
				if settings == nil || settings["address"] != nil && (!ok || len(addresses) > 0) {
					return layout, fmt.Errorf("spec.nmstate.interfaces[%d].%s must be a mapping without static addresses", i, family)
				}
			}
		}
		if iface["state"] != "absent" && iface["state"] != "ignore" {
			layout.interfaces[name] = iface
			if parent, ok := iface["controller"].(string); ok && parent != "" {
				layout.parents[parent] = append(layout.parents[parent], name)
			}
			if kind == "vlan" {
				vlan := nativeMap(iface["vlan"])
				base, _ := vlan["base-iface"].(string)
				id, _ := vlan["id"].(int)
				if base == "" || id < 1 || id > 4094 {
					return layout, fmt.Errorf("spec.nmstate.interfaces[%d] needs a VLAN id and base-iface", i)
				}
				layout.parents[name] = append(layout.parents[name], base)
			}
			for _, block := range []string{"link-aggregation", "bridge"} {
				ports, _ := nativeMap(iface[block])["port"].([]any)
				for _, entry := range ports {
					port, _ := entry.(string)
					if block == "bridge" {
						port, _ = nativeMap(entry)["name"].(string)
					}
					if port == "" {
						return layout, fmt.Errorf("spec.nmstate.interfaces[%d] contains an invalid port", i)
					}
					layout.parents[name] = append(layout.parents[name], port)
				}
			}
		}
	}
	routes, _ := nativeMap(c.NMState["routes"])["config"].([]any)
	for _, item := range routes {
		r := nativeMap(item)
		dest, _ := r["destination"].(string)
		if p, err := netip.ParsePrefix(dest); err == nil && p.Bits() == 0 && r["state"] != "absent" {
			if raw, exists := r["next-hop-address"]; exists {
				text, _ := raw.(string)
				hop, err := netip.ParseAddr(text)
				if err != nil || hop.BitLen() != p.Addr().BitLen() {
					return layout, errors.New("invalid default route next-hop-address")
				}
				layout.nextHops[hop.BitLen()] = append(layout.nextHops[hop.BitLen()], hop)
			}
			if name, ok := r["next-hop-interface"].(string); ok {
				layout.defaults[name] = true
				if bits := p.Addr().BitLen(); !slices.Contains(layout.defaultRoutes[bits], name) {
					layout.defaultRoutes[bits] = append(layout.defaultRoutes[bits], name)
				}
			}
		}
	}
	return layout, nil
}

func (c MachineNetworkConfigSpec) validate() error {
	_, err := c.layout()
	return err
}

func (l networkLayout) bind(m *MachineNetwork, h *MachineHardware) (map[string]string, error) {
	matches := make(map[string]string)
	for i, match := range m.InterfaceMatches {
		if matches[match.Interface] != "" || l.interfaces[match.Interface]["type"] != "ethernet" {
			return nil, fmt.Errorf("spec.network.interfaceMatches[%d] requires an available, unique ethernet interface", i)
		}
		matches[match.Interface] = match.NICRef
	}
	bound := make(map[string]bool)
	for name, iface := range l.interfaces {
		if iface["type"] != "ethernet" {
			continue
		}
		nic := matches[name]
		if nic == "" {
			nic = name
		}
		if bound[nic] || !slices.ContainsFunc(h.NICs, func(n MachineNIC) bool { return n.Name == nic }) {
			return nil, errors.New("every ethernet interface must bind to a distinct hardware NIC")
		}
		matches[name], bound[nic] = nic, true
	}
	return matches, nil
}

// Check every underlying NIC, including inactive bond ports. Reading both
// sides of a controller relationship can yield the same interface twice.
func (l networkLayout) checkStack(name string, network deploymentNetwork, bound map[string]string, attachments map[string]NetworkAttachment) error {
	type link struct {
		name   string
		tagged bool
	}
	stack := []link{{name: name}}
	seen := make(map[link]bool)
	mtu := 1500
	if network.spec.MTU != nil {
		mtu = *network.spec.MTU
	}
	for len(stack) > 0 {
		hop := stack[0]
		stack = stack[1:]
		if seen[hop] {
			continue
		}
		seen[hop] = true
		current := hop.name
		iface := l.interfaces[current]
		if iface == nil {
			return errors.New("missing or inactive interface in the network stack")
		}
		if id, ok := nativeMap(iface["vlan"])["id"].(int); ok {
			if hop.tagged || network.spec.VLAN == nil || id != *network.spec.VLAN {
				return errors.New("interface VLAN conflicts with the Network")
			}
			hop.tagged = true
		}
		if nic, ok := bound[current]; ok {
			attachment := attachments[nic]
			if hop.tagged && !slices.Contains(attachment.TaggedNetworkRefs, network.name) || !hop.tagged && attachment.UntaggedNetworkRef != network.name {
				return errors.New("Network is outside the NIC attachment or requires a different VLAN mode")
			}
		}
		for _, parent := range l.parents[current] {
			stack = append(stack, link{name: parent, tagged: hop.tagged})
		}
	}
	// An unconfigured VLAN inherits its parent's MTU. Do not project a
	// Network's upper bound back into the native interface configuration.
	value, err := l.mtu(name)
	if err != nil {
		return err
	}
	if value > mtu {
		return errors.New("interface MTU exceeds the Network capability")
	}
	return nil
}

const defaultInterfaceMTU = 1500

// The effective MTU of an interface: its own, else its VLAN base's, else the
// kernel default.
func (l networkLayout) mtu(name string) (int, error) {
	for range len(l.interfaces) + 1 {
		iface := l.interfaces[name]
		if value, ok := iface["mtu"].(int); ok {
			return value, nil
		}
		base, _ := nativeMap(iface["vlan"])["base-iface"].(string)
		if base == "" {
			return defaultInterfaceMTU, nil
		}
		name = base
	}
	return 0, errors.New("cyclic VLAN parent")
}

func (g *infrastructure) assignAddresses(name string, m *MachineSpec, attachments map[string]NetworkAttachment) error {
	n := m.Network
	if n == nil || len(n.Addresses) == 0 {
		return errors.New("spec.network requires a static install address")
	}
	var layout networkLayout
	if n.ConfigRef != "" {
		c, ok := lookup[MachineNetworkConfigSpec](g.index, MachineNetworkConfig, n.ConfigRef)
		if !ok {
			return errors.New("spec.network.configRef does not resolve")
		}
		var err error
		layout, err = c.layout()
		if err != nil {
			return err
		}
	} else {
		layout.interfaces = make(map[string]map[string]any)
		for _, nic := range m.Hardware.NICs {
			layout.interfaces[nic.Name] = map[string]any{"type": "ethernet"}
		}
	}
	bound, err := layout.bind(n, m.Hardware)
	if err != nil {
		return err
	}
	var selected addressKey
	var selectedInterface string
	for i, a := range n.Addresses {
		network, err := g.reserve("Machine/"+name, a.Address, func(n deploymentNetwork) bool { return n.reachable(m.SiteRef) })
		if err != nil {
			return fmt.Errorf("spec.network.addresses[%d]: %w", i, err)
		}
		iface := layout.interfaces[a.Interface]
		if iface == nil {
			return fmt.Errorf("spec.network.addresses[%d] references an unavailable interface", i)
		}
		ip, _ := netip.ParseAddr(a.Address)
		if host := g.hostAddressless(name, ip); host != "" {
			return fmt.Errorf("spec.network.addresses[%d] lies in addressless Network/%s of this Machine (NETWORKS-36)", i, host)
		}
		family := "ipv6"
		if ip.Is4() {
			family = "ipv4"
		}
		settings := nativeMap(iface[family])
		if settings["enabled"] == false || settings["dhcp"] == true || settings["autoconf"] == true {
			return fmt.Errorf("spec.network.addresses[%d] conflicts with the interface address policy", i)
		}
		if err := layout.checkStack(a.Interface, network, bound, attachments); err != nil {
			return fmt.Errorf("spec.network.addresses[%d]: %w", i, err)
		}
		if n.InstallAddressRef == a.Name || n.InstallAddressRef == "" && (len(n.Addresses) == 1 || layout.defaults[a.Interface]) {
			if selected.network != "" {
				return errors.New("spec.network.installAddressRef required for ambiguous install address")
			}
			if m.OS.Install != nil && !ip.Is4() {
				return errors.New("spec.os.install requires a static IPv4 install address")
			}
			subnet := network.spec.IPv4
			if !ip.Is4() {
				subnet = network.spec.IPv6
			}
			gateway, _ := netip.ParseAddr(subnet.Gateway)
			for _, hop := range layout.nextHops[ip.BitLen()] {
				if !hop.IsLinkLocalUnicast() && (hop != gateway || !network.contains(hop)) {
					return fmt.Errorf("spec.network.configRef: default route next-hop-address must match the gateway in Network/%s", network.name)
				}
			}
			selected, selectedInterface = addressKey{network.name, ip}, a.Interface
		}
	}
	if selected.network == "" {
		return errors.New("spec.network.installAddressRef does not resolve to one install address")
	}
	g.installNetworks[name] = selected
	g.installLayouts[name] = installLayout{layout, selectedInterface}
	return nil
}
