package main

import (
	"net/netip"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/firewall"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

var controllerHostFirewallNeed = reconciliation.NeedClass{Kinds: []string{string(api.Environment)}, Target: string(api.Machine), Provision: machine.FirewallDirect,
	Rule: "the controller Machine, when its firewall is managed: its preparation and each grant that waits for no bridge provider"}

func controllerHostFirewalls(catalog api.Catalog) ([]reconciliation.ObjectRef, error) {
	controller, err := lifecycle.ControllerMachine(catalog)
	if err != nil {
		return nil, err
	}
	if machine.ManagesFirewall(catalog, controller) {
		return []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: controller, Family: machine.FirewallDirect}}, nil
	}
	return nil, nil
}

var providerHostFirewallNeed = reconciliation.NeedClass{Kinds: []string{libvirt.HostKind}, Target: string(api.Machine), Provision: machine.FirewallPrepared,
	Fields: []string{"spec.libvirt.machineRef"}, Rule: "when that Machine is provided and its firewall is managed"}

func providerHostFirewall(catalog api.Catalog, placement machine.Placement) []reconciliation.ObjectRef {
	if host, found := catalog.Find(api.Machine, placement.Machine); found && api.MachineProvided(host) && machine.ManagesFirewall(catalog, host.Name()) {
		return []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: host.Name(), Family: machine.FirewallPrepared}}
	}
	return nil
}

func serviceHostPorts(catalog api.Catalog) ([]hostfirewall.HostPortRequirement, error) {
	controller, err := lifecycle.ControllerMachine(catalog)
	if err != nil {
		return nil, err
	}
	var requirements []hostfirewall.HostPortRequirement
	identity := lifecycle.ContextIdentity{Name: "firewall-requirements"}
	add := func(host, publisher string, addresses []string, ports []hostfirewall.HostPort) {
		if !machine.ManagesFirewall(catalog, host) {
			return
		}
		addresses = slices.DeleteFunc(slices.Clone(addresses), func(address string) bool {
			return !machine.FirewallGrantAddress(address)
		})
		if len(addresses) == 0 {
			return
		}
		slices.Sort(addresses)
		requirements = append(requirements, hostfirewall.HostPortRequirement{Machine: host, Publisher: publisher, Addresses: slices.Compact(addresses), Ports: ports,
			Exposure: machine.ExposureService, Open: machine.OpenOperatorAccess})
	}
	for _, definition := range managedServiceDefinitions() {
		requests, err := managedservice.NewCapability(definition, nil).Requests(catalog, controller, identity)
		if err != nil {
			return nil, err
		}
		for _, request := range requests {
			ports := []hostfirewall.HostPort{{Number: request.Port, Transport: "tcp"}}
			if definition.Kind == api.DNSServer {
				ports = append(ports, hostfirewall.HostPort{Number: request.Port, Transport: "udp"})
			}
			if definition.Kind == api.NTPServer {
				ports = []hostfirewall.HostPort{{Number: request.Port, Transport: "udp"}}
			}
			add(request.Placement.Machine, request.Identity.Block, request.ProbeTargets(), ports)
		}
	}
	requests, err := artifactserver.Requests(catalog, controller, identity)
	if err != nil {
		return nil, err
	}
	for _, request := range requests {
		var addresses []string
		var ports []hostfirewall.HostPort
		if request.BindAddress != "0.0.0.0" && request.BindAddress != "::" {
			addresses = append(addresses, request.BindAddress)
		} else {
			for _, endpoint := range request.Endpoints {
				addresses = append(addresses, endpoint.Address)
			}
		}
		for _, listener := range request.Listeners {
			ports = append(ports, hostfirewall.HostPort{Number: listener.Port, Transport: "tcp"})
		}
		add(request.Placement.Machine, request.Identity.Block, addresses, ports)
	}
	guests, err := libvirt.MachineRequests(catalog, controller, "firewall-requirements")
	if err != nil {
		return nil, err
	}
	controlHost, _ := catalog.Find(api.Machine, controller)
	for _, request := range guests {
		if !machine.FirewallGrantAddress(request.Controller.Address) {
			continue
		}
		bind := netip.MustParseAddr(request.Controller.Address)
		var sources []string
		for _, address := range machine.IPAddresses(controlHost) {
			ip := netip.MustParseAddr(address).Unmap()
			if ip.BitLen() == bind.BitLen() && ip.IsGlobalUnicast() {
				sources = append(sources, netip.PrefixFrom(ip, ip.BitLen()).String())
			}
		}
		slices.Sort(sources)
		requirements = append(requirements, hostfirewall.HostPortRequirement{
			Machine: request.Placement.Machine, Publisher: request.Identity.Block,
			Addresses: []string{bind.String()}, Ports: []hostfirewall.HostPort{{Number: request.Controller.Port, Transport: "tcp"}},
			Exposure: machine.ExposureHostControl, Sources: slices.Compact(sources),
		})
	}
	return requirements, nil
}

func frozenHostFirewall(plan reconciliation.Plan, socketBlock string) (hostfirewall.FirewallRequest, bool) {
	ancestors := firewallAncestors(plan, socketBlock)
	for _, block := range plan.Blocks {
		if !ancestors[block.ID] || block.Implementation != hostfirewall.FirewallImplementation {
			continue
		}
		request, err := hostfirewall.DecodeFirewallRequest(block.Request)
		if err != nil || !request.Direct || !request.Placement.Local() {
			continue
		}
		if slices.ContainsFunc(request.Services, func(service hostfirewall.FirewallService) bool { return service.Publisher == socketBlock }) ||
			slices.ContainsFunc(request.Restrictions, func(rule hostfirewall.FirewallRestriction) bool {
				return rule.Destination != "" && rule.Publisher == socketBlock
			}) {
			return request, true
		}
	}
	return hostfirewall.FirewallRequest{}, false
}

func firewallAncestors(plan reconciliation.Plan, id string) map[string]bool {
	found := map[string]bool{}
	queue := []string{id}
	for len(queue) != 0 {
		next := queue[0]
		queue = queue[1:]
		if found[next] {
			continue
		}
		found[next] = true
		if block, ok := plan.Block(next); ok {
			queue = append(queue, block.Dependencies...)
		}
	}
	return found
}

func blockSockets(plan reconciliation.Plan, block reconciliation.Block) ([]firewall.Socket, map[string]bool) {
	required := firewallAncestors(plan, block.ID)
	var sockets []firewall.Socket
	for _, ancestor := range plan.Blocks {
		if !required[ancestor.ID] {
			continue
		}
		request, managed := frozenHostFirewall(plan, ancestor.ID)
		if !managed {
			continue
		}
		for _, rule := range request.Restrictions {
			if rule.Publisher == ancestor.ID && rule.Destination != "" {
				for _, port := range rule.Ports {
					sockets = append(sockets, firewall.Socket{Object: ancestor.Kind + "/" + ancestor.Object, Block: ancestor.ID, Address: rule.Destination, Port: port.Number, Protocol: port.Transport})
				}
			}
		}
		for _, service := range request.Services {
			if service.Publisher != ancestor.ID {
				continue
			}
			for _, address := range service.Addresses {
				for _, port := range service.Ports {
					sockets = append(sockets, firewall.Socket{Object: ancestor.Kind + "/" + ancestor.Object, Block: ancestor.ID, Address: address, Port: port.Number, Protocol: port.Transport})
				}
			}
		}
	}
	return sockets, required
}
