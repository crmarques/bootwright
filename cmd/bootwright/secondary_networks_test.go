//go:build linux && amd64

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

const workloadsMapping = "        bridgeMapping:\n          bridge: br-workloads\n          interface: enp2s0\n"

// A node's bridge interface names a declared secondary network.
func TestANodeBridgeInterfaceNamesADeclaredSecondaryNetwork(t *testing.T) {
	t.Parallel()
	override := exampleEdit{networksCluster, "      machineRef: networks-04\n", "      machineRef: networks-04\n\n      bridgeInterfaces:\n        - networkRef: tenants\n          interface: enp2s0\n"}
	requireRefusal(t, editedExample(t, "lab-networks", override), "api.reference", "OpenShiftCluster/networks", "$.spec.nodes[3].bridgeInterfaces[0].networkRef")
}

// A secondary network's native vlan and IPAM subnets are checked against the
// Network the bridge interface's segment carries.
func TestASecondaryNetworkMatchesTheNetworkItsSegmentCarries(t *testing.T) {
	t.Parallel()
	tagged := exampleEdit{networksCluster, workloadsMapping, workloadsMapping + "\n        vlan: 140\n"}
	refusal := requireRefusal(t, editedExample(t, "lab-networks", tagged), "api.invariant", "OpenShiftCluster/networks", "$.spec.networking.secondaryNetworks[0].vlan")
	for _, want := range []string{"secondary network workloads reaches interface enp2s0 of node master-0", "carries no tagged Network with vlan 140"} {
		if !strings.Contains(refusal.Message, want) {
			t.Fatalf("refusal = %+v", refusal)
		}
	}
	subnets := func(cidr string) exampleEdit {
		return exampleEdit{networksCluster, "        ipam:\n          mode: Disabled\n", "        ipam:\n          mode: Enabled\n\n          subnets:\n            - " + cidr + "\n"}
	}
	refusal = requireRefusal(t, editedExample(t, "lab-networks", subnets("203.0.113.0/25")), "api.invariant", "OpenShiftCluster/networks", "$.spec.networking.secondaryNetworks[0].ipam.subnets[0]")
	if !strings.Contains(refusal.Message, "is not the ipv4 cidr of Network/lab-secondary") || !strings.Contains(refusal.Remediation, "203.0.113.0/24") {
		t.Fatalf("refusal = %+v", refusal)
	}
	refusal = requireRefusal(t, editedExample(t, "lab-networks", subnets("203.0.113.0/24")), "api.invariant", "OpenShiftCluster/networks", "$.spec.networking.secondaryNetworks[0].ipam.excludeSubnets")
	if !strings.Contains(refusal.Message, "pods can take 203.0.113.1, held by the provider host's address on managed Network/lab-secondary") || !strings.Contains(refusal.Remediation, "add 203.0.113.1/32") {
		t.Fatalf("refusal = %+v", refusal)
	}
	excluded := exampleEdit{networksCluster, "        ipam:\n          mode: Disabled\n", "        ipam:\n          mode: Enabled\n\n          subnets:\n            - 203.0.113.0/24\n\n          excludeSubnets:\n            - 203.0.113.1/32\n"}
	compileAcceptance(t, editedExample(t, "lab-networks", excluded))
}

const machineSecondary = "\n      - name: machine\n        topology: Localnet\n\n        bridgeMapping:\n          bridge: br-ex\n\n        ipam:\n          mode: Enabled\n\n          subnets:\n            - 198.51.100.0/24\n"

// Pod IPAM over a whole Network leaves out every address a host, gateway or
// endpoint holds on it.
func TestPodIPAMExcludesTheAddressesHeldOnItsNetwork(t *testing.T) {
	t.Parallel()
	network := func(exclude string) exampleEdit {
		return exampleEdit{networksCluster, "            network.example.test/workloads: enabled\n", "            network.example.test/workloads: enabled\n" + machineSecondary + exclude + "\n        namespaceSelector:\n          matchLabels:\n            network.example.test/machine: enabled\n"}
	}
	_, _, err := wireCompiler().Compile(context.Background(), editedExample(t, "lab-networks", network("\n          excludeSubnets:\n            - 198.51.100.0/28\n            - 198.51.100.128/29\n")))
	held := []string{}
	for _, d := range diagnostics.Of(err) {
		if d.Field == "$.spec.networking.secondaryNetworks[1].ipam.excludeSubnets" {
			held = append(held, d.Message)
		}
	}
	if len(held) != 5 || !strings.Contains(held[0], "IPAM subnet 198.51.100.0/24 of secondary network machine spans Network/lab-guests, so pods can take 198.51.100.21, held by node master-0 (Machine/networks-01)") {
		t.Fatalf("refusals = %q in %v", held, diagnostics.Of(err))
	}
	_, _, err = wireCompiler().Compile(context.Background(), editedExample(t, "lab-networks", network("")))
	want := []string{"198.51.100.1, held by the gateway of Network/lab-guests", "198.51.100.10, held by the api endpoint of OpenShiftCluster/networks", "198.51.100.11, held by the ingress endpoint of OpenShiftCluster/networks"}
	for _, d := range diagnostics.Of(err) {
		for i, w := range want {
			if strings.Contains(d.Message, w) {
				want[i] = ""
			}
		}
	}
	if strings.Join(want, "") != "" {
		t.Fatalf("missing %q in %v", want, diagnostics.Of(err))
	}
	compileAcceptance(t, editedExample(t, "lab-networks", network("\n          excludeSubnets:\n            - 198.51.100.0/27\n            - 198.51.100.128/29\n")))
}

func TestLabNetworksInterfacePoolAdmissionFollowsTheGatewayForwarding(t *testing.T) {
	t.Parallel()
	t.Run("IPv4", func(t *testing.T) {
		const setting = "        ipForwarding: Global\n"
		for _, mode := range []string{setting, "        ipForwarding: Restricted\n", ""} {
			compileAcceptance(t, editedExample(t, "lab-networks", exampleEdit{networksCluster, setting, mode}))
		}
		off := exampleEdit{networksCluster, "        routingViaHost: true\n", "        routingViaHost: false\n"}
		refusal := requireRefusal(t, editedExample(t, "lab-networks", off), "api.invariant", "ClusterAddonBinding/metallb", "$.spec.packages.metallb.pools[1].l2.interface")
		if !strings.Contains(refusal.Message, "needs gatewayConfig.routingViaHost: true") {
			t.Fatalf("unexpected IPv4 refusal: %+v", refusal)
		}
	})
	t.Run("IPv6", func(t *testing.T) {
		const binding = `apiVersion: bootwright.io/v1alpha1
kind: ClusterAddonBinding
metadata:
  name: metallb
spec:
  clusterRef: features
  packages:
    metallb:
      subscription:
        channel: example-channel
        startingCSV: metallb-operator.v0.0.0
      pools:
        - name: services
          addresses:
            - 2001:db8:3::160-2001:db8:3::167
          l2:
            interface: enp2s0
`
		const segment = `apiVersion: bootwright.io/v1alpha1
kind: Network
metadata:
  name: lab-routed
spec:
  provided: false
  ipv6:
    cidr: 2001:db8:3::/64
  libvirt:
    providerRef: lab-libvirt
    bridge: virbr-routed
    forward: none
    hostAddress: 2001:db8:3::1
`
		sources := func(forwarding string) desiredstate.Sources {
			gateway := "  networking:\n    ovnKubernetesConfig:\n      gatewayConfig:\n        routingViaHost: true\n"
			if forwarding != "" {
				gateway += "        ipForwarding: " + forwarding + "\n"
			}
			const dns = "    dns-resolver:\n"
			const secondNIC = `      - name: enp2s0
        type: ethernet
        state: up

        ipv4:
          enabled: false

        ipv6:
          enabled: true
          dhcp: false
          autoconf: false

`
			edits := []exampleEdit{
				{"clusters/features/cluster.yaml", "  networking:\n", gateway},
				{"infra/networkconfigs/lab-guests.yaml", dns, secondNIC + dns},
			}
			for number := 1; number <= 3; number++ {
				machine := fmt.Sprintf("infra/machines/features-%02d.yaml", number)
				edits = append(edits,
					exampleEdit{machine, "      - name: enp1s0\n", "      - name: enp1s0\n        segmentRef: lab-guests\n\n      - name: enp2s0\n        segmentRef: lab-routed\n"},
					exampleEdit{machine, "        interface: enp1s0\n", fmt.Sprintf("        interface: enp1s0\n\n      - name: routed\n        address: 2001:db8:3::%d\n        interface: enp2s0\n", 20+number)},
				)
			}
			input := editedExample(t, "lab-features-ipv6", edits...)
			input.Files = append(input.Files,
				desiredstate.NewSourceFile(filepath.Join(input.Roots[0], "metallb.yaml"), []byte(binding)),
				desiredstate.NewSourceFile(filepath.Join(input.Roots[0], "lab-routed.yaml"), []byte(segment)),
			)
			return input
		}
		compileAcceptance(t, sources("Global"))
		for _, mode := range []string{"Restricted", ""} {
			refusal := requireRefusal(t, sources(mode), "api.invariant", "ClusterAddonBinding/metallb", "$.spec.packages.metallb.pools[0].l2.interface")
			if !strings.Contains(refusal.Message, "needs gatewayConfig.ipForwarding: Global") {
				t.Fatalf("unexpected IPv6 refusal for %q: %+v", mode, refusal)
			}
		}
	})
}
