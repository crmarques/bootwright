package v1alpha1

import (
	"fmt"
	"slices"
)

// The layout of a Machine's network and the interface that carries its install address.
type installLayout struct {
	networkLayout
	iface string
}

// OVN-Kubernetes encapsulates pod traffic in Geneve, which adds this many
// bytes to every packet.
const ovnOverhead = 100

var bridgeTypes = []string{"linux-bridge", "ovs-bridge"}

var ovsTypes = []string{"ovs-bridge", "ovs-interface", "ovs-port"}

var ovnReservedInterfaces = []string{"br-int", "br-ex"}

func (l networkLayout) closure(name string) map[string]bool {
	seen := map[string]bool{}
	stack := []string{name}
	for len(stack) > 0 {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[next] {
			continue
		}
		seen[next] = true
		stack = append(stack, l.parents[next]...)
	}
	return seen
}

// Check what the agent installer cannot carry for a cluster node: it builds
// br-ex from the interface that holds the default route, so the install
// address must sit there, alone in its family, under no bridge of the template.
func (g *infrastructure) checkNodeNetwork(c *OpenShiftClusterSpec, index int, ref string) error {
	l, ok := g.installLayouts[ref]
	if !ok {
		return nil
	}
	at := fmt.Sprintf("spec.nodes[%d].machineRef", index)
	refuse := func(code, format string, args ...any) error {
		return &codedError{code, fmt.Errorf(at+": Machine/"+ref+" "+format, args...)}
	}
	names := make([]string, 0, len(l.interfaces))
	for name := range l.interfaces {
		names = append(names, name)
	}
	slices.Sort(names)
	stack := l.closure(l.iface)
	for _, name := range names {
		kind, _ := l.interfaces[name]["type"].(string)
		switch {
		case slices.Contains(ovnReservedInterfaces, name):
			return refuse("openshift.node-network-unsupported", "network template declares %q, which OVN-Kubernetes reserves", name)
		case slices.Contains(ovsTypes, kind):
			return refuse("openshift.node-network-unsupported", "network template declares %s interface %q; OVN-Kubernetes owns the Open vSwitch of a cluster node", kind, name)
		case slices.Contains(bridgeTypes, kind):
			ports := l.parents[name]
			if stack[name] || slices.ContainsFunc(ports, func(port string) bool { return stack[port] }) {
				return refuse("openshift.node-network-unsupported", "network template puts bridge %q on the install interface %q; the installer builds br-ex on that interface itself", name, l.iface)
			}
		}
	}
	ip := g.installNetworks[ref].ip
	routes := l.defaultRoutes[ip.BitLen()]
	if len(routes) > 1 {
		return refuse("openshift.node-network-unsupported", "network template has default routes of one address family on %d interfaces; keep one", len(routes))
	}
	if len(routes) == 1 && routes[0] != l.iface {
		return refuse("openshift.node-network-unsupported", "installs through %q, but the default route is on %q; put the install address on the interface that holds the default route", l.iface, routes[0])
	}
	if c.Networking == nil || c.Networking.OVNKubernetesConfig == nil || c.Networking.OVNKubernetesConfig.MTU == nil {
		return nil
	}
	mtu, err := l.mtu(l.iface)
	if err != nil {
		return err
	}
	if limit := mtu - ovnOverhead; *c.Networking.OVNKubernetesConfig.MTU > limit {
		return refuse("openshift.ovn-mtu-exceeded", "carries the install address on %q with MTU %d; spec.networking.ovnKubernetesConfig.mtu %d exceeds %d, the interface MTU minus the %d bytes of OVN encapsulation", l.iface, mtu, *c.Networking.OVNKubernetesConfig.MTU, limit, ovnOverhead)
	}
	return nil
}
