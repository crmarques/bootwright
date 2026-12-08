// Package networking compiles typed secondary-network intent into cluster objects.
package networking

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/containercluster/openshift"
	"github.com/crmarques/bootwright/internal/machine"
)

func field(name string, v api.Value) api.FieldValue { return api.FieldValue{Name: name, Value: v} }
func mapping(values ...api.FieldValue) api.Value    { return api.MapValue(values...) }
func text(v string) api.Value                       { return api.StringValue(v) }
func object(version, kind, name string, spec api.Value) co.Object {
	return co.Object{Ref: co.Ref{APIVersion: version, Kind: kind, Name: name}, Body: mapping(field("apiVersion", text(version)), field("kind", text(kind)), field("metadata", mapping(field("name", text(name)))), field("spec", spec))}
}
func condition(ref co.Ref, typ string) co.Check {
	return co.Check{Condition: &co.ConditionCheck{Ref: ref, Type: typ, Status: "True"}}
}
func crd(name string) co.Check {
	return condition(co.Ref{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition", Name: name}, "Established")
}

// Render returns a create-only program with NNCP readiness before any CUDN.
func Render(cluster api.Object, catalog api.Catalog) (co.Program, error) {
	return RenderForwarding(cluster, catalog, nil)
}

func RenderForwarding(cluster api.Object, catalog api.Catalog, forwarded []string) (co.Program, error) {
	networks := cluster.Spec().Get("networking", "secondaryNetworks").Items()
	program := co.Program{Version: co.Version, Steps: []co.Step{}, Checks: []co.Check{}}
	if len(networks) == 0 && len(forwarded) == 0 {
		return program, nil
	}
	policies := co.Phase{Gate: []co.Check{crd("nodenetworkconfigurationpolicies.nmstate.io")}}
	networkPhase := co.Phase{Gate: []co.Check{crd("clusteruserdefinednetworks.k8s.ovn.org")}}
	for _, node := range cluster.Spec().Get("nodes").Items() {
		var native api.Value
		if bound, found := catalog.Find(api.Machine, node.Get("machineRef").Text()); found {
			native, _ = machine.ComposeNetwork(bound, catalog)
		}
		policy := nodePolicy(node, networks, native, forwarded)
		policies.Objects = append(policies.Objects, policy)
		revert, err := nodeRevert(node, policy.Ref, networks, native, forwarded, priorForwarding(cluster))
		if err != nil {
			return co.Program{}, err
		}
		program.Reverts = append(program.Reverts, revert)
		check := condition(policy.Ref, "Available")
		check.Condition.FailOn = []co.Failure{{Type: "Degraded", Status: "True"}, {Type: "Ignored", Status: "True", Reason: "NoMatchingNode"}}
		if len(networks) == 0 {
			program.Checks = append(program.Checks, check)
		} else {
			networkPhase.Gate = append(networkPhase.Gate, check)
		}
	}
	for _, network := range networks {
		resource := userNetwork(network)
		networkPhase.Objects = append(networkPhase.Objects, resource)
		check := condition(resource.Ref, "NetworkCreated")
		check.Condition.FailOn = []co.Failure{{Type: "NetworkCreated", Status: "False", Reason: "SyncError"}}
		program.Checks = append(program.Checks, check)
	}
	phases := []co.Phase{policies}
	if len(networks) > 0 {
		phases = append(phases, networkPhase)
	}
	for _, phase := range phases {
		steps, err := co.CompilePhase(phase)
		if err != nil {
			return co.Program{}, err
		}
		program.Steps = append(program.Steps, steps...)
	}
	if err := co.Validate(program, co.Options{}); err != nil {
		return co.Program{}, fmt.Errorf("secondary networks: %w", err)
	}
	return program, nil
}
func nodePolicy(node api.Value, networks []api.Value, native api.Value, forwarded []string) co.Object {
	interfaces := []api.Value{}
	mappings := []api.Value{}
	seen := map[string]bool{}
	for _, network := range networks {
		mapped := network.Get("bridgeMapping")
		bridge := mapped.Get("bridge").Text()
		iface := openshift.BridgeInterface(node, network)
		if iface != "" && !seen[bridge] {
			seen[bridge] = true
			ports := []api.Value{mapping(field("name", text(iface)))}
			if nic, addressed := addressedInterface(native, iface); addressed && mapped.Get("hostAddresses").Text() == "bridge" {
				ports = append(ports, mapping(field("name", text(bridge))))
				interfaces = append(interfaces, bridgeInterface(bridge, nic), restatedPort(nic))
			}
			interfaces = append(interfaces, mapping(field("name", text(bridge)), field("type", text("ovs-bridge")), field("state", text("up")), field("bridge", mapping(field("allow-extra-patch-ports", api.BoolValue(true)), field("options", mapping(field("stp", api.BoolValue(false)), field("mcast-snooping-enable", api.BoolValue(true)))), field("port", api.ListValue(ports...))))))
		}
		mappings = append(mappings, mapping(field("localnet", network.Get("name")), field("bridge", text(bridge)), field("state", text("present"))))
	}
	interfaces = forwardInterfaces(interfaces, native, forwarded)
	slices.SortFunc(interfaces, func(a, b api.Value) int {
		return cmp.Or(cmp.Compare(a.Get("name").Text(), b.Get("name").Text()), cmp.Compare(a.Get("type").Text(), b.Get("type").Text()))
	})
	desired := mapping()
	if len(mappings) > 0 {
		desired = desired.With("ovn", mapping(field("bridge-mappings", api.ListValue(mappings...))))
	}
	if len(interfaces) > 0 {
		desired = desired.With("interfaces", api.ListValue(interfaces...))
	}
	return object("nmstate.io/v1", "NodeNetworkConfigurationPolicy", "bootwright-"+node.Get("name").Text(), mapping(field("nodeSelector", mapping(field("kubernetes.io/hostname", node.Get("name")))), field("desiredState", desired)))
}

func nodeRevert(node api.Value, policy co.Ref, networks []api.Value, native api.Value, forwarded []string, forwarding bool) (co.Revert, error) {
	interfaces, mappings, seen, leaves := []api.Value{}, []api.Value{}, map[string]bool{}, []string{}
	for _, network := range networks {
		mapped := network.Get("bridgeMapping")
		bridge := mapped.Get("bridge").Text()
		if iface := openshift.BridgeInterface(node, network); iface != "" && !seen[bridge] {
			seen[bridge] = true
			if _, addressed := addressedInterface(native, iface); addressed && mapped.Get("hostAddresses").Text() == "bridge" {
				interfaces = append(interfaces, mapping(field("name", text(bridge)), field("type", text("ovs-interface")), field("state", text("absent"))))
			}
			switch nic, declared := declaredInterface(native, iface); {
			case declared && !restated(interfaces, iface):
				interfaces = append(interfaces, nativePort(nic))
			case !declared && !slices.Contains(leaves, iface):
				leaves = append(leaves, iface)
			}
			interfaces = append(interfaces, mapping(field("name", text(bridge)), field("type", text("ovs-bridge")), field("state", text("absent"))))
		}
		mappings = append(mappings, mapping(field("localnet", network.Get("name")), field("state", text("absent"))))
	}
	for _, name := range forwarded {
		nic, addressed := addressedInterface(native, name)
		if !addressed {
			continue
		}
		if !restated(interfaces, name) {
			interfaces = append(interfaces, nativePort(nic))
		}
		for i, entry := range interfaces {
			if entry.Get("name").Text() == name && entry.Get("state").Text() == "up" {
				interfaces[i] = entry.With("ipv4", entry.Get("ipv4").With("forwarding", api.BoolValue(forwarding)))
			}
		}
	}
	slices.SortFunc(interfaces, func(a, b api.Value) int {
		return cmp.Or(cmp.Compare(a.Get("name").Text(), b.Get("name").Text()), cmp.Compare(a.Get("type").Text(), b.Get("type").Text()))
	})
	desired := mapping()
	if len(mappings) > 0 {
		desired = desired.With("ovn", mapping(field("bridge-mappings", api.ListValue(mappings...))))
	}
	if len(interfaces) > 0 {
		desired = desired.With("interfaces", api.ListValue(interfaces...))
	}
	value, err := desired.NativeChecked(api.NativeOptions{RefuseAbsent: true, RefuseDuplicates: true})
	if err != nil {
		return co.Revert{}, err
	}
	body, err := co.Canonical(value)
	if err != nil {
		return co.Revert{}, err
	}
	name := node.Get("name").Text()
	enactment := co.Ref{APIVersion: "nmstate.io/v1beta1", Kind: "NodeNetworkConfigurationEnactment", Name: name + "." + policy.Name}
	target := co.Enacted{ConditionCheck: co.ConditionCheck{Ref: enactment, Type: "Available", Status: "True", FailOn: []co.Failure{{Type: "Failing", Status: "True"}, {Type: "Aborted", Status: "True"}}}, Generation: "status.policyGeneration", Subject: "node " + name,
		Unmatched: &co.Failure{Type: "Ignored", Status: "True", Reason: "NoMatchingNode"}}
	retrigger := &co.Retrigger{Path: "spec.maxUnavailable", Values: []json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"100%"`)}}
	revert := co.Revert{Object: policy, Path: "spec.desiredState", Value: body, Enacted: []co.Enacted{target}, Retrigger: retrigger}
	if len(leaves) > 0 {
		revert.Leaves = leaves
	}
	return revert, nil
}

func priorForwarding(cluster api.Object) bool {
	return cluster.Spec().Get("networking", "ovnKubernetesConfig", "gatewayConfig", "ipForwarding").Text() == "Global"
}

func restated(interfaces []api.Value, name string) bool {
	return slices.ContainsFunc(interfaces, func(entry api.Value) bool { return entry.Get("name").Text() == name && entry.Get("state").Text() == "up" })
}

func declaredInterface(native api.Value, name string) (api.Value, bool) {
	for _, nic := range native.Get("interfaces").Items() {
		if nic.Get("name").Text() == name {
			return nic, true
		}
	}
	return api.Value{}, false
}

func nativePort(nic api.Value) api.Value {
	port := mapping(field("name", nic.Get("name")), field("type", nic.Get("type")), field("state", text("up")), field("ipv4", declaredFamily(nic.Get("ipv4"))), field("ipv6", declaredFamily(nic.Get("ipv6"))))
	if nic.Has("mtu") {
		port = port.With("mtu", nic.Get("mtu"))
	}
	return port
}

func declaredFamily(mode api.Value) api.Value {
	if !mode.Present() {
		return mapping(field("enabled", api.BoolValue(false)))
	}
	return mode.Default("enabled", api.BoolValue(true))
}

func forwardInterfaces(interfaces []api.Value, native api.Value, forwarded []string) []api.Value {
	for _, name := range forwarded {
		restated := false
		for i, entry := range interfaces {
			if entry.Get("name").Text() == name && entry.Get("type").Text() == "ovs-interface" {
				interfaces[i] = entry.With("ipv4", entry.Get("ipv4").With("forwarding", api.BoolValue(true)))
				restated = true
			}
		}
		if nic, addressed := addressedInterface(native, name); !restated && addressed {
			interfaces = append(interfaces, mapping(field("name", nic.Get("name")), field("type", nic.Get("type")), field("state", text("up")), field("ipv4", addressFamily(nic.Get("ipv4", "address"), false).With("forwarding", api.BoolValue(true)))))
		}
	}
	return interfaces
}

func addressedInterface(native api.Value, name string) (api.Value, bool) {
	for _, nic := range native.Get("interfaces").Items() {
		if nic.Get("name").Text() == name {
			return nic, nic.Get("ipv4", "address").Len()+nic.Get("ipv6", "address").Len() > 0
		}
	}
	return api.Value{}, false
}

func bridgeInterface(bridge string, port api.Value) api.Value {
	nic := mapping(field("name", text(bridge)), field("type", text("ovs-interface")), field("state", text("up")), field("copy-mac-from", port.Get("name")), field("ipv4", addressFamily(port.Get("ipv4", "address"), false)), field("ipv6", addressFamily(port.Get("ipv6", "address"), true)))
	if port.Has("mtu") {
		nic = nic.With("mtu", port.Get("mtu"))
	}
	return nic
}

func addressFamily(addresses api.Value, autoconf bool) api.Value {
	if addresses.Len() == 0 {
		return mapping(field("enabled", api.BoolValue(false)))
	}
	family := mapping(field("enabled", api.BoolValue(true)), field("dhcp", api.BoolValue(false)))
	if autoconf {
		family = family.With("autoconf", api.BoolValue(false))
	}
	return family.With("address", addresses)
}

func restatedPort(port api.Value) api.Value {
	disabled := mapping(field("enabled", api.BoolValue(false)))
	return mapping(field("name", port.Get("name")), field("type", port.Get("type")), field("state", text("up")), field("ipv4", disabled), field("ipv6", disabled))
}
func userNetwork(n api.Value) co.Object {
	ipam := n.Get("ipam")
	mode := ipam.Get("mode").Text()
	if mode == "" {
		mode = "Disabled"
	}
	nativeIPAM := mapping(field("mode", text(mode)))
	if ipam.Has("lifecycle") {
		nativeIPAM = nativeIPAM.With("lifecycle", ipam.Get("lifecycle"))
	}
	localnet := mapping(field("role", text("Secondary")), field("physicalNetworkName", n.Get("name")), field("ipam", nativeIPAM))
	for _, key := range []string{"subnets", "excludeSubnets"} {
		if ipam.Has(key) {
			localnet = localnet.With(key, ipam.Get(key))
		}
	}
	if n.Has("mtu") {
		localnet = localnet.With("mtu", n.Get("mtu"))
	}
	if n.Has("vlan") {
		localnet = localnet.With("vlan", mapping(field("mode", text("Access")), field("access", mapping(field("id", n.Get("vlan"))))))
	}
	return object("k8s.ovn.org/v1", "ClusterUserDefinedNetwork", n.Get("name").Text(), mapping(field("namespaceSelector", n.Get("namespaceSelector")), field("network", mapping(field("topology", text("Localnet")), field("localnet", localnet)))))
}
