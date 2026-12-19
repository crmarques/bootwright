package v1alpha1

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
)

// DNSRecord describes the answers for a name in a managed resolver.
type DNSRecord struct {
	Addresses []string `json:"addresses"`
	Name      string   `json:"name"`
	Subtree   bool     `json:"subtree,omitempty"`
}

// DNSRecords uses the same installation address reservations as the installer.
func DNSRecords(objects []Object) ([]DNSRecord, []string, error) {
	g, err := newInfrastructure(objects)
	if err != nil {
		return nil, nil, err
	}
	var machines, clusters string
	for _, o := range objects {
		if e, ok := o.Spec.(*EnvironmentSpec); ok {
			machines = cmp.Or(e.Domains.Machines, e.Domains.Base)
			clusters = cmp.Or(e.Domains.Clusters, e.Domains.Base)
		}
	}
	if machines == "" {
		return nil, nil, errors.New("DNS requires environment domains")
	}
	records := map[string]DNSRecord{}
	add := func(name, address string, subtree bool) {
		ip, err := netip.ParseAddr(address)
		if err != nil || !usableIP(ip) {
			return
		}
		r := records[name]
		r.Name, r.Subtree = name, subtree
		r.Addresses = append(r.Addresses, ip.String())
		records[name] = r
	}
	var zones []string
	for _, o := range objects {
		name := o.Metadata.Name
		switch s := o.Spec.(type) {
		case *MachineSpec:
			if s.Network == nil {
				continue
			}
			for _, a := range s.Network.Addresses {
				add(name+"."+machines, a.Address, false)
			}
			for _, a := range s.Network.Contacts {
				add(name+"."+machines, a.Address, false)
			}
		case *OpenShiftClusterSpec:
			zone := name + "." + clusters
			zones = append(zones, zone)
			for _, node := range s.Nodes {
				add(cmp.Or(node.FQDN, node.Name+"."+zone), g.installNetworks[node.MachineRef].ip.String(), false)
			}
			var node string
			if len(s.Nodes) == 1 {
				node = g.installNetworks[s.Nodes[0].MachineRef].ip.String()
			}
			resolved := s.ResolveEndpoints(g.index, node)
			add("api."+zone, resolved.API.Address, false)
			add("api-int."+zone, resolved.APIInternal.Address, false)
			add("apps."+zone, resolved.Ingress.Address, true)
		case *CephObjectGatewaySpec:
			cluster, ok := lookup[CephClusterSpec](g.index, CephCluster, s.ClusterRef)
			if !ok {
				continue
			}
			fqdn := s.EndpointName(name, clusters)
			services, err := cluster.serviceIndex()
			if err != nil {
				return nil, nil, err
			}
			for _, service := range services {
				if service.kind != "ingress" || service.backend != s.ServiceRef {
					continue
				}
				ips, err := service.virtualIPs()
				if err != nil {
					return nil, nil, err
				}
				for _, item := range ips {
					value, _ := item.(string)
					if p, err := netip.ParsePrefix(value); err == nil {
						value = p.Addr().String()
					}
					add(fqdn, value, false)
				}
			}
		}
	}
	var result []DNSRecord
	for _, name := range slices.Sorted(maps.Keys(records)) {
		r := records[name]
		if !validDomain(r.Name) {
			return nil, nil, errors.New("invalid derived DNS name")
		}
		slices.Sort(r.Addresses)
		r.Addresses = slices.Compact(r.Addresses)
		result = append(result, r)
	}
	slices.Sort(zones)
	return result, zones, nil
}

func checkDNSOwners(objects []Object) error {
	var machines, clusters string
	for _, o := range objects {
		if e, ok := o.Spec.(*EnvironmentSpec); ok {
			machines = cmp.Or(e.Domains.Machines, e.Domains.Base)
			clusters = cmp.Or(e.Domains.Clusters, e.Domains.Base)
		}
	}
	if clusters == "" {
		return nil
	}
	type claim struct{ owner, source string }
	names := map[string]claim{}
	var conflicts []error
	for _, o := range objects {
		reserve := func(name, owner, field string) {
			name = strings.ToLower(strings.TrimSuffix(name, "."))
			source := o.Identity() + "." + field
			if prev, ok := names[name]; ok && prev.owner != owner {
				conflicts = append(conflicts, &ObjectProblem{Identity: o.Identity(), Field: field, Code: "input.invalid", Cause: fmt.Errorf("%s conflicts with DNS owner %s", field, prev.source)})
				return
			}
			names[name] = claim{owner, source}
		}
		switch s := o.Spec.(type) {
		case *MachineSpec:
			reserve(o.Metadata.Name+"."+machines, o.Identity(), "metadata.name")
		case *OpenShiftClusterSpec:
			zone := o.Metadata.Name + "." + clusters
			for _, endpoint := range []string{"api", "api-int", "apps"} {
				reserve(endpoint+"."+zone, o.Identity(), "spec.install.endpoints")
			}
			for i, node := range s.Nodes {
				reserve(cmp.Or(node.FQDN, node.Name+"."+zone), Machine.ID(node.MachineRef), fmt.Sprintf("spec.nodes[%d].fqdn", i))
			}
		case *CephObjectGatewaySpec:
			reserve(s.EndpointName(o.Metadata.Name, clusters), o.Identity(), "spec.endpoint.fqdn")
		}
	}
	return errors.Join(conflicts...)
}
