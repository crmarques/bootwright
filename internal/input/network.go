package input

import (
	"cmp"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/yamltext"
)

const networksInvalid = "networks.invalid"

// Address is one static address of a Machine.
type Address struct {
	Name      string
	Path      string // the entry in `spec.network.addresses`
	IP        netip.Addr
	Interface string
	Network   *Object // in which it lies
}

// Addresses gives the static addresses of a Machine.
func (m *Model) Addresses(machine *Object) []Address {
	var found []Address
	for i, a := range machine.list("spec.network.addresses") {
		address := Address{Path: yamltext.Item("spec.network.addresses", i)}
		address.Name, _ = a["name"].(string)
		address.Interface, _ = a["interface"].(string)
		text, _ := a["address"].(string)
		address.IP, _ = netip.ParseAddr(text)
		for _, n := range m.Objects("Network") {
			if n.has(address.IP) && n.reaches(machine) {
				address.Network = n
			}
		}
		found = append(found, address)
	}
	return found
}

// InstallAddress gives the address that the install of a Machine uses (NETWORKS-16).
func (m *Model) InstallAddress(machine *Object) (Address, bool) {
	all := m.Addresses(machine)
	if name := machine.Text("spec.network.installAddressRef"); name != "" {
		all = slices.DeleteFunc(all, func(a Address) bool { return a.Name != name })
	} else if len(all) > 1 {
		var outside []string
		for _, r := range machine.defaultRoutes() {
			outside = append(outside, r.device)
		}
		all = slices.DeleteFunc(all, func(a Address) bool { return !slices.Contains(outside, a.Interface) })
	}
	if len(all) != 1 {
		return Address{}, false
	}
	return all[0], true
}

// ranges gives the subnets of a Network by the path of each. One that is no range is left out.
func (o *Object) ranges() map[string]netip.Prefix {
	found := map[string]netip.Prefix{}
	for _, family := range []string{"ipv4", "ipv6"} {
		at := "spec." + family
		if r, err := netip.ParsePrefix(o.Text(at + ".cidr")); err == nil && r.Addr().Is4() == (family == "ipv4") {
			found[at] = r.Masked()
		}
	}
	return found
}

// has says whether an address is one for a host in a Network.
func (o *Object) has(ip netip.Addr) bool {
	for _, r := range o.ranges() {
		if isHost(r, ip) {
			return true
		}
	}
	return false
}

// isHost says whether a machine can have an address: not that of the range itself, and not the IPv4 broadcast.
func isHost(r netip.Prefix, ip netip.Addr) bool {
	if !r.Contains(ip) {
		return false
	}
	if r.Addr().BitLen()-r.Bits() < 2 {
		return true // a link between two hosts, or a single one
	}
	return ip != r.Addr() && (!ip.Is4() || r.Contains(ip.Next()))
}

// reaches says whether the site of a Machine is one of the sites of a Network.
func (o *Object) reaches(machine *Object) bool {
	sites := texts(o.Get("spec.siteRefs"))
	return len(sites) == 0 || slices.Contains(sites, machine.Text("spec.siteRef"))
}

// device is one interface of an NMState document.
type device struct {
	name, kind string
	at         string // its path in the MachineNetworkConfig
	mtu        int64  // 0: not said
	vlan       int64  // 0: no VLAN interface
	below      []string
	fields     map[string]any
}

// networkConfig gives the MachineNetworkConfig of a Machine, or nil. One itself gives itself.
func (o *Object) networkConfig() *Object {
	if o.Kind.Name == "Machine" {
		return o.refers("spec.network.configRef")
	}
	return o
}

// devices gives the interfaces that the configuration of a Machine declares, by name.
func (o *Object) devices() map[string]device {
	config := o.networkConfig()
	found := map[string]device{}
	if config == nil {
		return found
	}
	for i, f := range config.list("spec.nmstate.interfaces") {
		d := device{at: yamltext.Item("spec.nmstate.interfaces", i), fields: f}
		d.name, _ = f["name"].(string)
		d.kind, _ = f["type"].(string)
		d.mtu, _ = f["mtu"].(int64)
		block := func(name string) map[string]any { inner, _ := f[name].(map[string]any); return inner }
		d.vlan, _ = block("vlan")["id"].(int64)
		for _, inner := range []string{"vlan", "mac-vlan", "mac-vtap", "vxlan"} {
			if base, _ := block(inner)["base-iface"].(string); base != "" {
				d.below = append(d.below, base)
			}
		}
		d.below = append(d.below, texts(block("link-aggregation")["port"])...)
		for _, port := range entries(block("bridge")["port"]) {
			name, _ := port["name"].(string)
			d.below = append(d.below, name)
		}
		found[d.name] = d
	}
	return found
}

// descend follows an interface down. It gives the ports at the end, the VLAN interface on the way, and the frame size.
func descend(devices map[string]device, name string) (ports []string, tagged *device, mtu int64) {
	seen := map[string]bool{}
	var down func(name string) int64
	down = func(name string) int64 {
		d, ok := devices[name]
		if seen[name] {
			return 0
		}
		seen[name] = true
		if d.vlan != 0 && tagged == nil {
			tagged = &d
		}
		if !ok || len(d.below) == 0 {
			ports = append(ports, name)
		}
		lowest := int64(0)
		for _, inner := range d.below {
			if size := down(inner); lowest == 0 || size != 0 && size < lowest {
				lowest = size
			}
		}
		if d.mtu != 0 {
			return d.mtu
		}
		return lowest
	}
	if mtu = down(name); mtu == 0 {
		mtu = 1500
	}
	return ports, tagged, mtu
}

type route struct {
	at, device, gateway string
	family              string // `ipv4` or `ipv6`
}

// defaultRoutes gives the default routes of the main table.
func (o *Object) defaultRoutes() []route {
	config := o.networkConfig()
	if config == nil {
		return nil
	}
	var found []route
	for i, f := range config.list("spec.nmstate.routes.config") {
		destination, _ := f["destination"].(string) // `nmstate` has no schema here, so any type can stand in it
		family := map[string]string{"0.0.0.0/0": "ipv4", "::/0": "ipv6"}[destination]
		table, _ := f["table-id"].(int64)
		if family == "" || table != 0 && table != 254 || f["state"] == "absent" {
			continue
		}
		r := route{at: yamltext.Item("spec.nmstate.routes.config", i), family: family}
		r.device, _ = f["next-hop-interface"].(string)
		r.gateway, _ = f["next-hop-address"].(string)
		found = append(found, r)
	}
	return found
}

// ports gives the NICs of a Machine: those of its physical host, or its own.
func (o *Object) ports() (owner *Object, at string, provider *Object) {
	owner = cmp.Or(o.refers("spec.hardware.hostRef"), o)
	at, way := owner.hardware()
	return owner, at, owner.refers(way)
}

// hardware gives the paths of the NICs and of the provider in a Machine or a BareMetalHost.
func (o *Object) hardware() (nics, provider string) {
	if o.Kind.Name == "Machine" {
		return "spec.hardware.nics", "spec.hardware.providerRef"
	}
	return "spec.nics", "spec.providerRef"
}

// carried gives the Networks that arrive at a NIC of a Machine. ok is false when nothing says so.
func (o *Object) carried(name string) (untagged string, tagged []string, ok bool) {
	owner, at, provider := o.ports()
	if provider == nil {
		return "", nil, false
	}
	if i := provider.Implementation("MachineProvider"); i != nil && i.Physical != (owner != o) {
		return "", nil, false // MACHINES-57 reports it
	}
	attachments := provider.list("spec.networkAttachments")
	for _, nic := range owner.list(at) {
		if nic["name"] != name {
			continue
		}
		for _, a := range attachments {
			if nic["attachmentRef"] == a["name"] || nic["attachmentRef"] == nil && len(attachments) == 1 {
				untagged, _ = a["untaggedNetworkRef"].(string)
				tagged = slices.Sorted(slices.Values(texts(a["taggedNetworkRefs"])))
				return untagged, tagged, untagged != "" || tagged != nil // PROVIDERS-2 reports an empty one
			}
		}
	}
	return "", nil, false
}

// installed gives the Machines whose operating system does not come from others.
func (m *Model) installed() []*Object {
	return slices.DeleteFunc(m.Objects("Machine"), func(o *Object) bool { return o.Get("spec.os.provided") != nil })
}

func sorted[V any](all map[string]V) []string { return slices.Sorted(maps.Keys(all)) }

func hasRange(m *loader, say say) {
	for _, o := range m.Objects("Network") {
		if o.Get("spec.ipv4") == nil && o.Get("spec.ipv6") == nil {
			say(o, "spec", "a Network needs `ipv4` or `ipv6`")
		}
	}
}

func firstOfRange(m *loader, say say) {
	for _, o := range m.Objects("Network") {
		for _, family := range []string{"ipv4", "ipv6"} {
			at := "spec." + family
			text := o.Text(at + ".cidr")
			if text == "" {
				continue
			}
			if r, ok := o.ranges()[at]; !ok {
				say(o, at+".cidr", "this is no range of %s addresses", strings.Replace(family, "ipv", "IPv", 1))
			} else if given, _ := netip.ParsePrefix(text); given.Addr() != r.Addr() {
				say(o, at+".cidr", "the range begins at `%s`: write `%s`", r.Addr(), r)
			}
		}
	}
}

func gateways(m *loader, say say) {
	for _, o := range m.Objects("Network") {
		for at, r := range o.ranges() {
			if text := o.Text(at + ".gateway"); text != "" {
				if ip, err := netip.ParseAddr(text); err != nil || !isHost(r, ip) {
					say(o, at+".gateway", "the gateway is no host address of `%s`", r)
				}
			}
		}
	}
}

func separateNetworks(m *loader, say say) {
	all := m.Objects("Network")
	for i, o := range all {
		for _, other := range all[:i] {
			mine, theirs := texts(o.Get("spec.siteRefs")), texts(other.Get("spec.siteRefs"))
			if len(mine) > 0 && len(theirs) > 0 && !slices.ContainsFunc(mine, func(site string) bool { return slices.Contains(theirs, site) }) {
				continue
			}
			if o.Get("spec.vlan") != nil && o.Get("spec.vlan") == other.Get("spec.vlan") {
				say(o, "spec.vlan", "`%s` has the same VLAN and a site in common", other.ID())
			}
			for at, r := range o.ranges() {
				if their, ok := other.ranges()[at]; ok && r.Overlaps(their) {
					say(o, at+".cidr", "the range overlaps `%s` of `%s`, which has a site in common", their, other.ID())
				}
			}
		}
	}
}

func addressInNetwork(m *loader, say say) {
	for _, o := range m.Objects("Machine") {
		for _, a := range m.Addresses(o) {
			switch {
			case !a.IP.IsValid():
				say(o, a.Path+".address", "this is no IP address")
			case a.Network == nil:
				say(o, a.Path+".address", "the address is no host address of a Network that this machine reaches")
			}
		}
	}
}

// addressed calls use for each static address that lies in a Network.
func (l *loader) addressed(use func(o *Object, a Address)) {
	for _, o := range l.installed() {
		for _, a := range l.Addresses(o) {
			if a.Network != nil {
				use(o, a)
			}
		}
	}
}

func vlanIDs(m *loader, say say) {
	m.addressed(func(o *Object, a Address) {
		if _, tagged, _ := descend(o.devices(), a.Interface); tagged != nil && a.Network.Get("spec.vlan") != tagged.vlan {
			theirs := "no VLAN"
			if id := a.Network.Get("spec.vlan"); id != nil {
				theirs = fmt.Sprintf("the VLAN %v", id)
			}
			say(o, a.Path+".interface", "`%s` has the VLAN %d in `%s`, but `%s` has %s", tagged.name, tagged.vlan, o.refers("spec.network.configRef").ID(), a.Network.ID(), theirs)
		}
	})
}

func carriedNetworks(m *loader, say say) {
	m.addressed(func(o *Object, a Address) {
		ports, vlan, _ := descend(o.devices(), a.Interface)
		for _, port := range ports {
			untagged, tagged, ok := o.carried(port)
			if !ok {
				continue
			}
			owner, _, provider := o.ports()
			if vlan == nil && untagged != a.Network.Name {
				say(o, a.Path+".interface", "`%s` must arrive untagged at the port `%s` of `%s`, but its attachment in `%s` does not say so", a.Network.ID(), port, owner.ID(), provider.ID())
			} else if vlan != nil && !slices.Contains(tagged, a.Network.Name) {
				say(o, a.Path+".interface", "`%s` must arrive tagged at the port `%s` of `%s`, but its attachment in `%s` does not say so", a.Network.ID(), port, owner.ID(), provider.ID())
			}
		}
	})
}

func bondPorts(m *loader, say say) {
	for _, o := range m.installed() {
		devices := o.devices()
		for _, name := range sorted(devices) {
			d := devices[name]
			if d.kind != "bond" || len(d.below) == 0 {
				continue
			}
			untagged, tagged, known := o.carried(d.below[0])
			for _, port := range d.below[1:] {
				if u, t, ok := o.carried(port); ok && known && (u != untagged || !slices.Equal(t, tagged)) {
					say(o, "spec.network.configRef", "the ports `%s` and `%s` of `%s` get different Networks, so a failover would move the machine", d.below[0], port, name)
				}
			}
		}
	}
}

func frameSizes(m *loader, say say) {
	m.addressed(func(o *Object, a Address) {
		_, _, mtu := descend(o.devices(), a.Interface)
		if limit, _ := a.Network.Get("spec.mtu").(int64); mtu > limit {
			say(o, a.Path+".interface", "`%s` has the MTU %d, and `%s` carries at most %d", a.Interface, mtu, a.Network.ID(), limit)
		}
	})
}

func installAddresses(m *loader, say say) {
	for _, o := range m.installed() {
		if _, ok := m.InstallAddress(o); ok {
			continue
		}
		if len(m.Addresses(o)) == 0 {
			say(o, "spec.network.addresses", "the install needs a static address")
		} else {
			say(o, "spec.network.installAddressRef", "the machine has several addresses, and not exactly one is on the interface of the default route: name the one that the install uses")
		}
	}
}

func installFamily(m *loader, say say) {
	for _, o := range m.installed() {
		if a, ok := m.InstallAddress(o); ok && a.IP.IsValid() && !a.IP.Is4() {
			say(o, a.Path+".address", "the install uses this address, so it must be an IPv4 address")
		}
	}
}

func nextHops(m *loader, say say) {
	for _, o := range m.installed() {
		addresses := m.Addresses(o)
		for _, r := range o.defaultRoutes() {
			ok := len(addresses) == 0 || slices.ContainsFunc(addresses, func(a Address) bool {
				return a.Interface == r.device && (a.Network == nil || a.Network.Text("spec."+r.family+".gateway") == r.gateway)
			})
			if !ok {
				say(o, "spec.network.configRef", "the default route of `%s` goes to `%s`, which is no gateway of a Network in which this machine has an address on `%s`",
					o.refers("spec.network.configRef").ID(), r.gateway, r.device)
			}
		}
	}
}

func noStaticAddress(m *loader, say say) {
	for _, o := range m.Objects("MachineNetworkConfig") {
		devices := o.devices()
		for _, name := range sorted(devices) {
			for _, family := range []string{"ipv4", "ipv6"} {
				block, _ := devices[name].fields[family].(map[string]any)
				if addresses, _ := block["address"].([]any); len(addresses) > 0 {
					say(o, devices[name].at+"."+family+".address", "a static address stands in `spec.network.addresses` of the Machine")
				}
			}
		}
	}
}

func noDynamicAddress(m *loader, say say) {
	for _, o := range m.installed() {
		for _, a := range m.Addresses(o) {
			d, ok := o.devices()[a.Interface]
			if !ok || !a.IP.IsValid() {
				continue
			}
			family := "ipv6"
			if a.IP.Is4() {
				family = "ipv4"
			}
			block, _ := d.fields[family].(map[string]any)
			if block["dhcp"] == true || block["autoconf"] == true {
				say(o, a.Path+".interface", "`%s` gets an address by itself in `%s`, so it cannot have a static one too", a.Interface, o.refers("spec.network.configRef").ID())
			}
		}
	}
}

func portNames(m *loader, say say) {
	for _, o := range m.installed() {
		owner, at, _ := o.ports()
		var nics []string
		for _, nic := range owner.list(at) {
			name, _ := nic["name"].(string)
			nics = append(nics, name)
		}
		devices := o.devices()
		for _, name := range sorted(devices) {
			if devices[name].kind == "ethernet" && !slices.Contains(nics, name) {
				say(o, "spec.network.configRef", "`%s` of `%s` is no port of `%s`", name, o.refers("spec.network.configRef").ID(), owner.ID())
			}
		}
		for _, a := range m.Addresses(o) {
			ports, _, _ := descend(devices, a.Interface)
			for _, port := range ports {
				if _, ok := devices[port]; !ok && !slices.Contains(nics, port) {
					say(o, a.Path+".interface", "the address needs the interface `%s`, which is neither in the network configuration nor a port of `%s`", port, owner.ID())
				}
			}
		}
	}
}

func nameServers(m *loader, say say) {
	for _, o := range m.Objects("MachineNetworkConfig") {
		inside, _ := yamltext.Lookup(o.Spec, "nmstate.dns-resolver.config.server")
		if servers, _ := inside.([]any); len(servers) > 0 && o.Get("spec.dns") != nil {
			say(o, "spec.dns", "`nmstate` also names DNS servers: keep them in one place")
		}
	}
}

func clusterRanges(m *loader, say say) {
	for _, o := range m.Objects("KubernetesCluster") {
		type claim struct {
			at string
			r  netip.Prefix
		}
		var own []claim
		read := func(at, text string) {
			r, err := netip.ParsePrefix(text)
			if err != nil || r.Masked() != r {
				say(o, at, "this is no range that begins at its first address")
				return
			}
			for _, other := range own {
				if r.Overlaps(other.r) {
					say(o, at, "the range overlaps `%s` in `%s`", other.r, other.at)
				}
			}
			for _, n := range m.Objects("Network") {
				for _, their := range n.ranges() {
					if r.Overlaps(their) {
						say(o, at, "the range overlaps `%s` of `%s`", their, n.ID())
					}
				}
			}
			own = append(own, claim{at, r})
		}
		for i, pods := range o.list("spec.networks.pods") {
			text, _ := pods["cidr"].(string)
			read(yamltext.Item("spec.networks.pods", i)+".cidr", text)
		}
		for i, text := range texts(o.Get("spec.networks.services")) {
			read(yamltext.Item("spec.networks.services", i), text)
		}
	}
}

func defaultRoutes(m *loader, say say) {
	for _, o := range m.Objects("MachineNetworkConfig") {
		first := map[string]bool{}
		for _, r := range o.defaultRoutes() {
			if first[r.family] {
				say(o, r.at, "the main table has a second default route for the same address family")
			}
			first[r.family] = true
		}
	}
}

var destination = regexp.MustCompile(`^\.?[A-Za-z0-9]([-A-Za-z0-9]*[A-Za-z0-9])?(\.[A-Za-z0-9]([-A-Za-z0-9]*[A-Za-z0-9])?)*$`)

func directDestinations(m *loader, say say) {
	for _, o := range m.Objects("EgressProfile") {
		for i, text := range texts(o.Get("spec.noProxy")) {
			_, noIP := netip.ParseAddr(text)
			_, noRange := netip.ParsePrefix(text)
			if noIP != nil && noRange != nil && !destination.MatchString(text) {
				say(o, yamltext.Item("spec.noProxy", i), "this must be a host name, a domain with a leading period, an IP address or a CIDR")
			}
		}
	}
}

// uniqueAddresses compares what Bootwright configures, the addresses of machines and of clusters, with each other
// and with everything that others hold.
func uniqueAddresses(m *loader, say say) {
	configured := map[netip.Addr]*Object{}
	claim := func(o *Object, at, text string) {
		ip, err := netip.ParseAddr(text)
		if err != nil {
			return
		}
		if other := configured[ip]; other != nil {
			say(o, at, "the address `%s` also stands in `%s`", ip, other.ID())
			return
		}
		configured[ip] = o
	}
	for _, o := range m.installed() {
		for _, a := range m.Addresses(o) {
			claim(o, a.Path+".address", a.IP.String())
		}
	}
	for _, o := range m.Objects("KubernetesCluster") {
		if !o.Built() || len(o.list("spec.nodes")) == 1 {
			continue // with one member, both endpoints are its address (CLUSTERS-33)
		}
		for _, name := range []string{"api", "ingress"} {
			claim(o, "spec.endpoints."+name+".address", o.Text("spec.endpoints."+name+".address"))
		}
	}
	other := func(o *Object, at, text string) {
		if ip, err := netip.ParseAddr(text); err == nil && configured[ip] != nil && configured[ip] != o {
			say(o, at, "the address `%s` also stands in `%s`", ip, configured[ip].ID())
		}
	}
	for _, o := range m.Objects("Network", "DNSServer", "NTPServer", "Machine", "KubernetesCluster") {
		for _, at := range []string{"spec.ipv4.gateway", "spec.ipv6.gateway", "spec.address", "spec.endpoints.api.address", "spec.endpoints.ingress.address"} {
			if o.Kind.Name != "KubernetesCluster" || !o.Built() {
				other(o, at, o.Text(at))
			}
		}
		for i, contact := range o.list("spec.network.contacts") {
			text, _ := contact["address"].(string)
			other(o, yamltext.Item("spec.network.contacts", i)+".address", text)
		}
	}
}

func clusterEndpoints(m *loader, say say) {
	for _, o := range m.Objects("KubernetesCluster") {
		if !o.Built() {
			continue
		}
		nodes := m.nodes(o)
		var networks []*Object
		for _, r := range o.References {
			if strings.HasPrefix(r.Path, "spec.networks.machineRefs[") {
				networks = append(networks, r.Object)
			}
		}
		if len(networks) == 0 {
			for _, node := range nodes {
				if a, ok := m.InstallAddress(node.Object); ok && a.Network != nil {
					networks = append(networks, a.Network)
				}
			}
		}
		for _, name := range []string{"api", "ingress"} {
			at := "spec.endpoints." + name
			text := o.Text(at + ".address")
			ip, err := netip.ParseAddr(text)
			switch {
			case len(nodes) == 1:
				if a, ok := m.InstallAddress(nodes[0].Object); text != "" && ok && ip != a.IP {
					say(o, at+".address", "a cluster with one member has the address of this member, `%s`: leave `endpoints` out", a.IP)
				}
			case text == "":
				say(o, at, "a cluster with several members needs an address of its own here")
			case err != nil:
				say(o, at+".address", "this is no IP address")
			case !slices.ContainsFunc(networks, func(n *Object) bool { return n.has(ip) }):
				say(o, at+".address", "the address is in no Network of the members")
			}
		}
	}
}
