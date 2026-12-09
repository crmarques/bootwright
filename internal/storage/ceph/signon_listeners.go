package ceph

import (
	"cmp"
	"context"
	"maps"
	"net/netip"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

type bypassListener struct {
	name  string
	hosts []string
	port  int
}

func bypassListeners(cluster api.Object) ([]bypassListener, []string, error) {
	listeners := []bypassListener{
		{name: "dashboard", hosts: cephcluster.DashboardListenerHosts(cluster), port: cephcluster.DashboardListenerPort},
		{name: "prometheus-module", hosts: cephcluster.PrometheusModuleHosts(cluster), port: cephcluster.PrometheusModulePort},
	}
	var gateway []string
	for _, service := range cluster.Spec().Get("services").Items() {
		serviceType := service.Get("service_type").Text()
		port := cephcluster.MonitoringListenerPort(service)
		if serviceType != "mgmt-gateway" && port == 0 {
			continue
		}
		hosts, issues := cephcluster.ResolveServicePlacement(cluster, service)
		if len(issues) != 0 {
			return nil, nil, failure("api.invariant", "native service placement could not be resolved", "correct the service placement")
		}
		if serviceType == "mgmt-gateway" {
			gateway = append(gateway, hosts...)
		} else {
			listeners = append(listeners, bypassListener{name: cephcluster.NativeServiceName(service), hosts: hosts, port: port})
		}
	}
	return listeners, gateway, nil
}

func listenerSources(catalog api.Catalog, cluster api.Object, nodes map[string]string, clients []string) ([]string, error) {
	prefixes := map[string]bool{}
	for _, host := range clients {
		object, found := catalog.Find(api.Machine, nodes[host])
		addresses := machine.IPAddresses(object)
		if !found || len(addresses) == 0 {
			return nil, cephRequestInvalid.Fail("CephCluster "+cluster.Name()+" has no declared client address for dashboard restrictions on host "+host, "declare its Machine addresses")
		}
		for _, raw := range addresses {
			address, _ := netip.ParseAddr(raw)
			prefixes[netip.PrefixFrom(address, address.BitLen()).String()] = true
		}
	}
	for _, service := range cluster.Spec().Get("services").Items() {
		kind := service.Get("service_type").Text()
		if kind != "mgmt-gateway" && (kind != "ingress" || service.Get("spec", "backend_service").Text() != "mgmt-gateway") {
			continue
		}
		if a, ok := virtualAddress(service.Get("spec", "virtual_ip").Text()); ok {
			prefixes[netip.PrefixFrom(a, a.BitLen()).String()] = true
		}
	}
	sources, valid := machine.ListenerSources(slices.Sorted(maps.Keys(prefixes)))
	if !valid {
		return nil, cephRequestInvalid.Fail("CephCluster "+cluster.Name()+" has no valid bounded source set for dashboard restrictions", "correct the addresses of the gateway and its Ceph clients")
	}
	return sources, nil
}

func signOnListenerRequirements(catalog api.Catalog, cluster api.Object) ([]HostPortRequirement, error) {
	if !signOnCapable(cluster) {
		return nil, nil
	}
	listeners, gateway, err := bypassListeners(cluster)
	if err != nil {
		return nil, err
	}
	nodes := map[string]string{}
	for _, node := range cluster.Spec().Get("topology", "nodes").Items() {
		nodes[node.Get("name").Text()] = node.Get("machineRef").Text()
	}
	clients := append(gateway, cluster.Spec().Get("cephadm", "bootstrap", "nodeRef").Text())
	for _, listener := range listeners {
		clients = append(clients, listener.hosts...)
	}
	sources, err := listenerSources(catalog, cluster, nodes, clients)
	if err != nil {
		return nil, err
	}
	consumerSources := sources
	if slices.ContainsFunc(catalog.OfKind(api.CephConsumer), func(obj api.Object) bool { return obj.Spec().Get("clusterRef").Text() == cluster.Name() }) {
		consumerSources, err = listenerSources(catalog, cluster, nodes, slices.Sorted(maps.Keys(nodes)))
		if err != nil {
			return nil, err
		}
	}
	out := []HostPortRequirement{}
	for _, listener := range listeners {
		subjectSources := sources
		if listener.port == cephcluster.PrometheusModulePort && listener.name == "prometheus-module" {
			subjectSources = consumerSources
		}
		publisher := reconciliation.BlockIdentity("ceph-dashboard-listener-", cluster.Name()+"-"+listener.name)
		for _, host := range listener.hosts {
			out = append(out, HostPortRequirement{Machine: nodes[host], Publisher: publisher, Ports: []HostPort{{Number: listener.port, Transport: "tcp"}},
				Exposure: machine.ExposureAuthBypass, Sources: subjectSources})
		}
	}
	return out, nil
}

func signOnRestrictions(catalog api.Catalog, cluster api.Object) ([]machine.ListenerRestriction, error) {
	requirements, err := signOnListenerRequirements(catalog, cluster)
	if err != nil {
		return nil, err
	}
	out := make([]machine.ListenerRestriction, 0, len(requirements))
	for _, requirement := range requirements {
		out = append(out, machine.ListenerRestriction{Machine: requirement.Machine, Publisher: requirement.Publisher,
			Port: requirement.Ports[0].Number, Sources: requirement.Sources})
	}
	slices.SortFunc(out, compareSignOnRestrictions)
	return out, nil
}

func compareSignOnRestrictions(a, b machine.ListenerRestriction) int {
	return cmp.Or(strings.Compare(a.Machine, b.Machine), strings.Compare(a.Publisher, b.Publisher))
}

func withSignOnFirewalls(requires []reconciliation.ObjectRef, restrictions []machine.ListenerRestriction) []reconciliation.ObjectRef {
	for _, listener := range restrictions {
		ref := reconciliation.ObjectRef{Kind: string(api.Machine), Object: listener.Machine, Family: machine.FirewallListenerRestrictions}
		if !slices.Contains(requires, ref) {
			requires = append(requires, ref)
		}
	}
	return requires
}

func signOnRestrictionsValid(listeners []machine.ListenerRestriction, machines []string) bool {
	if len(listeners) == 0 || len(listeners) > 10*len(machines) {
		return false
	}
	for index, listener := range listeners {
		if !slices.Contains(machines, listener.Machine) || !reconciliation.ValidSegment(listener.Publisher) ||
			listener.Port < 1 || listener.Port > 65535 || listener.Port == 22 ||
			index > 0 && compareSignOnRestrictions(listeners[index-1], listener) >= 0 {
			return false
		}
		if sources, valid := machine.ListenerSources(listener.Sources); !valid || !slices.Equal(sources, listener.Sources) {
			return false
		}
	}
	return true
}

type SignOnFirewallProofs interface {
	Planned(reconciliation.Block, machine.ListenerRestriction) bool
	Ready(lifecycle.BlockEvidence, machine.ListenerRestriction) bool
	DeclinesDashboard(context.Context, string) bool
}

func (c SignOnCapability) requireFirewall(ctx context.Context, e lifecycle.Execution, request SignOnRequest) error {
	proofs := provedFor(e)
	for _, listener := range request.Restrictions {
		found := slices.ContainsFunc(proofs, func(proof lifecycle.BlockEvidence) bool {
			return proof.Block.ID == machine.FirewallBlockID(listener.Machine) &&
				c.firewall != nil && c.firewall.Ready(proof, listener)
		})
		if !found {
			return cephSignOnFirewallUnproved.Fail("CephSignOn "+request.Object+" did not prove the source restriction for "+listener.Publisher+" on Machine/"+listener.Machine,
				"verify that managed firewall and repeat apply before enabling single sign-on")
		}
	}
	for _, target := range request.NegativeTargets {
		if !c.firewall.DeclinesDashboard(ctx, target) {
			return cephSignOnFirewallUnproved.Fail("CephSignOn "+request.Object+" could not prove that the controller is excluded from a manager dashboard listener",
				"verify the managed firewall restrictions and repeat the sign-on command")
		}
	}
	return nil
}

func signOnTargetsValid(targets []string, hosts int) bool {
	if len(targets) > hosts || len(targets) != 0 && !strictlySorted(targets) {
		return false
	}
	for _, target := range targets {
		addr, err := netip.ParseAddr(target)
		if err != nil || addr.Is4In6() || addr.Zone() != "" || addr.String() != target {
			return false
		}
	}
	return true
}

func negativeSignOnTargets(catalog api.Catalog, request SignOnRequest, hosts []Host) []string {
	controller, _ := catalog.Find(api.Machine, request.Controller)
	addresses := machine.IPAddresses(controller)
	if len(addresses) == 0 {
		return nil
	}
	for _, listener := range request.Restrictions {
		for _, source := range listener.Sources {
			prefix, _ := netip.ParsePrefix(source)
			for _, raw := range addresses {
				addr, _ := netip.ParseAddr(raw)
				if prefix.Contains(addr) {
					return nil
				}
			}
		}
	}
	managers := map[string]bool{}
	name := reconciliation.BlockIdentity("ceph-dashboard-listener-", request.Cluster+"-dashboard")
	for _, listener := range request.Restrictions {
		if listener.Publisher == name {
			managers[listener.Machine] = true
		}
	}
	targets := map[string]bool{}
	for _, host := range hosts {
		if !managers[host.Machine] {
			continue
		}
		address, err := netip.ParseAddr(host.Address)
		if err != nil || address.Is4In6() || address.Zone() != "" {
			return nil
		}
		targets[address.String()] = true
	}
	return slices.Sorted(maps.Keys(targets))
}
