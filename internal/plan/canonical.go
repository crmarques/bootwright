package plan

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func orderedBy[T any](list []T, key func(T) string) []T {
	result := slices.Clone(list)
	slices.SortFunc(result, func(a, b T) int { return strings.Compare(key(a), key(b)) })
	return result
}

func serviceKey(item map[string]any) string {
	name, _ := item["service_type"].(string)
	if id, _ := item["service_id"].(string); id != "" {
		name += "." + id
	}
	return name
}

// Normalize copies. Source positions and the order of flows, overrides,
// release paths and VM profile disks must stay intact.
func canonical(o api.Object) api.Object {
	switch s := o.Spec.(type) {
	case *api.MachineSpec:
		m := *s
		if s.Hardware != nil {
			h := *s.Hardware
			h.DataDisks = orderedBy(h.DataDisks, func(d api.DataDisk) string { return d.SerialNumber })
			h.NICs = orderedBy(h.NICs, func(n api.MachineNIC) string { return n.Name })
			m.Hardware = &h
		}
		if s.Network != nil {
			n := *s.Network
			n.Addresses = orderedBy(n.Addresses, func(a api.MachineAddress) string { return a.Name })
			n.InterfaceMatches = orderedBy(n.InterfaceMatches, func(a api.InterfaceMatch) string { return a.Interface })
			m.Network = &n
		}
		o.Spec = &m
	case *api.OpenShiftClusterSpec:
		c := *s
		c.Install.Endpoints = s.CanonicalEndpoints()
		o.Spec = &c
	case *api.CephClusterSpec:
		c := *s
		c.Topology.Hosts = orderedBy(c.Topology.Hosts, func(h api.CephHost) string { return h.MachineRef })
		for i := range c.Topology.Hosts {
			h := &c.Topology.Hosts[i]
			h.Labels = slices.Clone(h.Labels)
			slices.Sort(h.Labels)
		}
		c.Orchestration.Services = orderedBy(c.Orchestration.Services, serviceKey)
		c.Orchestration.ServiceSecrets = orderedBy(c.Orchestration.ServiceSecrets, func(b api.CephServiceSecret) string { return b.ServiceRef + " " + b.Path })
		o.Spec = &c
	}
	return o
}
