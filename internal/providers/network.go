package providers

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var layoutError = errors.New("network layout cannot be resolved")

func (p *runtime) servers(kind string, refs []api.ServerReference) ([]string, error) {
	var out []string
	for _, ref := range refs {
		var svc api.ManagedService
		var address string
		switch s := p.index[kind+"/"+ref.ServerRef].Spec.(type) {
		case *api.DNSServerSpec:
			if s.External != nil {
				address = s.External.Address
			} else {
				svc = s.Managed.ManagedService
			}
		case *api.NTPServerSpec:
			if s.External != nil {
				address = s.External.Address
			} else {
				svc = s.Managed.ManagedService
			}
		default:
			return nil, layoutError
		}
		if address == "" {
			var err error
			address, err = api.ServiceAddress(p.b.Objects, svc, ref.EndpointRef)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, address)
	}
	return out, nil
}

type nodeNetwork struct {
	Install    string
	State      object
	Interfaces []map[string]string
}

func (p *runtime) prefix(site, addr string) (int, error) {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return 0, layoutError
	}
	size := -1
	for _, o := range p.b.Objects {
		net, ok := o.Spec.(*api.NetworkSpec)
		if !ok || len(net.SiteRefs) > 0 && !slices.Contains(net.SiteRefs, site) {
			continue
		}
		for _, subnet := range []*api.Subnet{net.IPv4, net.IPv6} {
			if subnet == nil {
				continue
			}
			prefix, err := netip.ParsePrefix(subnet.CIDR)
			if err != nil {
				return 0, layoutError
			}
			if prefix.Contains(ip) {
				if size >= 0 {
					return 0, layoutError
				}
				size = prefix.Bits()
			}
		}
	}
	if size < 0 {
		return 0, layoutError
	}
	return size, nil
}

// NMState templates are shared. Clone before assigning the addresses and
// DNS servers belonging to this machine.
func (p *runtime) network(name string) (nodeNetwork, error) {
	var result nodeNetwork
	m, ok := p.index["Machine/"+name].Spec.(*api.MachineSpec)
	if !ok || m.Hardware == nil || m.Network == nil {
		return result, layoutError
	}
	n := m.Network
	hardware := m.Hardware
	nics := hardware.NICs
	if hardware.HostRef != "" {
		host, ok := p.index["BareMetalHost/"+hardware.HostRef].Spec.(*api.BareMetalHostSpec)
		if !ok {
			return result, layoutError
		}
		nics = host.MachineNICs()
	}
	names := map[string]string{}
	for _, match := range n.InterfaceMatches {
		names[match.NICRef] = match.Interface
	}
	var interfaces []any
	for _, nic := range nics {
		mac := nic.MACAddress
		if hardware.HostRef == "" {
			host, _ := p.index["MachineProvider/"+hardware.ProviderRef].Spec.(*api.MachineProviderSpec)
			var err error
			if mac, err = guestMAC(p.active.ID, host, name, nic); err != nil {
				return result, layoutError
			}
		}
		iface := cmp.Or(names[nic.Name], nic.Name)
		if mac == "" {
			return result, layoutError
		}
		result.Interfaces = append(result.Interfaces, map[string]string{"name": iface, "macAddress": mac})
		interfaces = append(interfaces, object{"name": iface, "type": "ethernet", "state": "up"})
	}
	result.State = object{"interfaces": interfaces}
	if n.ConfigRef != "" {
		cfg, ok := p.index["MachineNetworkConfig/"+n.ConfigRef].Spec.(*api.MachineNetworkConfigSpec)
		if !ok {
			return result, layoutError
		}
		data, err := json.Marshal(cfg.NMState)
		if err != nil || json.Unmarshal(data, &result.State) != nil {
			return result, layoutError
		}
		if len(cfg.DNS) > 0 {
			addresses, err := p.servers("DNSServer", cfg.DNS)
			if err != nil {
				return result, err
			}
			dns, _ := result.State["dns-resolver"].(object)
			if dns == nil {
				dns = object{}
				result.State["dns-resolver"] = dns
			}
			config, _ := dns["config"].(object)
			if config == nil {
				config = object{}
				dns["config"] = config
			}
			config["server"] = addresses
		}
	}
	interfaces, _ = result.State["interfaces"].([]any)
	for _, assign := range n.Addresses {
		bits, err := p.prefix(m.SiteRef, assign.Address)
		if err != nil {
			return result, err
		}
		if assign.Name == n.InstallAddressRef || len(n.Addresses) == 1 && n.InstallAddressRef == "" {
			result.Install = assign.Address
		}
		family := "ipv4"
		if ip, _ := netip.ParseAddr(assign.Address); ip.Is6() {
			family = "ipv6"
		}
		found := false
		for _, item := range interfaces {
			iface, _ := item.(object)
			if iface["name"] != assign.Interface {
				continue
			}
			if found {
				return result, layoutError
			}
			found = true
			settings, _ := iface[family].(object)
			if settings == nil {
				settings = object{"enabled": true, "dhcp": false}
				iface[family] = settings
			}
			if settings["enabled"] == false || settings["dhcp"] == true {
				return result, layoutError
			}
			list, _ := settings["address"].([]any)
			settings["address"] = append(list, object{"ip": assign.Address, "prefix-length": bits})
		}
		if !found {
			return result, layoutError
		}
	}
	if result.Install == "" {
		return result, layoutError
	}
	return result, nil
}

// Guests of a provider take the address that the provider derives. A
// provider that selects no known arm has no derivation to apply.
func guestMAC(owner string, provider *api.MachineProviderSpec, machine string, nic api.MachineNIC) (string, error) {
	switch {
	case provider == nil:
		return "", errors.New("machine provider is unresolved")
	case provider.VSphere != nil:
		return sphereMAC(owner, machine, nic), nil
	case provider.Libvirt != nil:
		return libvirtMAC(owner, machine, nic.Name), nil
	case provider.KubeVirt != nil:
		return (&virtHost{owner: owner}).mac(machine, nic.Name), nil
	case provider.Baremetal != nil:
		return nic.MACAddress, nil
	}
	return "", errors.New("machine provider selects no known arm")
}

// Check the entire inventory, including machines outside the selected plan.
// Only the controller knows the context ID needed to derive guest addresses.
func (p *runtime) uniqueMACs() error {
	used := map[string]bool{}
	for _, o := range p.index {
		var addresses []api.MachineNIC
		var provider *api.MachineProviderSpec
		switch m := o.Spec.(type) {
		case *api.BareMetalHostSpec:
			addresses = m.MachineNICs()
		case *api.MachineSpec:
			if m.Hardware == nil || m.Hardware.ProviderRef == "" {
				continue
			}
			provider, _ = p.index["MachineProvider/"+m.Hardware.ProviderRef].Spec.(*api.MachineProviderSpec)
			addresses = m.Hardware.NICs
		}
		for _, nic := range addresses {
			mac := nic.MACAddress
			if provider != nil {
				var err error
				if mac, err = guestMAC(p.active.ID, provider, o.Metadata.Name, nic); err != nil {
					return fmt.Errorf("input.invalid: %w", err)
				}
			}
			if mac == "" {
				continue
			}
			if used[mac] {
				return errors.New("input.invalid: duplicate effective MAC address")
			}
			used[mac] = true
		}
	}
	return nil
}
