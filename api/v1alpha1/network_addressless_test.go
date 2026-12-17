package v1alpha1

import (
	"strings"
	"testing"
)

func addresslessFiles(t *testing.T) map[string][]byte {
	t.Helper()
	return map[string][]byte{
		"environment.yaml": environmentWith(`NTPServer:
  managed:
    upstreamSources:
      - time.example.test`),
		"controller.yaml": namedWire(Machine, "controller", `os:
  provided: {}

access:
  local: {}

network:
  contacts:
    - name: lan
      address: 192.0.2.6`),
		"ntp.yaml": namedWire(NTPServer, "time", `managed:
  machineRef: controller

  endpoints:
    - name: client
      addressRef: lan`),
		"hypervisor.yaml": namedWire(MachineProvider, "hypervisor", `libvirt:
  machineRef: controller

  machineProfiles:
    - name: small
      cpu: 1
      memoryMiB: 1024
      diskGiB: 8`),
		"staging.yaml": namedWire(Network, "staging", `vlan: 31

ipv4:
  cidr: 198.51.100.0/24
  gateway: 198.51.100.1

libvirt:
  providerRef: hypervisor
  bridge: trunk
  forward: none
  hostAddressing: none`),
		"other.yaml": namedWire(Network, "other", `vlan: 32

ipv4:
  cidr: 203.0.113.0/24
  gateway: 203.0.113.1

libvirt:
  providerRef: hypervisor
  bridge: trunk
  forward: none`),
	}
}

func addresslessObjects(t *testing.T, files map[string][]byte) []Object {
	t.Helper()
	objects, err := DecodeBlueprint(files)
	if err != nil {
		t.Fatal(err)
	}
	return objects
}

// Proves: NETWORKS-31, NETWORKS-36
func TestAnAddresslessManagedNetworkHoldsNoHostAddress(t *testing.T) {
	objects := addresslessObjects(t, addresslessFiles(t))
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal(err)
	}
	staging, _ := lookup[NetworkSpec](objectIndex(objects), Network, "staging")
	if ip, cidr := staging.LibvirtAddress(); ip.IsValid() || cidr != "" || staging.Libvirt.HostAddress != "" {
		t.Fatal("an addressless Network defaulted its gateway onto the host", ip, cidr)
	}
	g, err := newInfrastructure(objects)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.reserve("Machine/guest", "198.51.100.1", func(deploymentNetwork) bool { return true }); err != nil {
		t.Fatal("a guest may declare any address of the Network, including a gateway the host never holds:", err)
	}
	if _, err := g.reserve("Machine/guest", "198.51.100.20", func(deploymentNetwork) bool { return true }); err != nil {
		t.Fatal(err)
	}
}

// Proves: NETWORKS-36
func TestAnAddresslessManagedNetworkRefusesHostCapabilities(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(files map[string][]byte)
		want   string
	}{
		"untagged": {func(f map[string][]byte) {
			f["staging.yaml"] = namedWire(Network, "staging", `ipv4:
  cidr: 198.51.100.0/24

libvirt:
  providerRef: hypervisor
  bridge: staging0
  forward: none
  hostAddressing: none`)
		}, "hostAddressing none requires a tagged Network"},
		"host address": {func(f map[string][]byte) {
			f["staging.yaml"] = []byte(strings.Replace(string(f["staging.yaml"]), "    hostAddressing: none", "    hostAddressing: none\n    hostAddress: 198.51.100.2", 1))
		}, "hostAddressing none requires a tagged Network"},
		"NAT": {func(f map[string][]byte) {
			f["staging.yaml"] = []byte(strings.Replace(string(f["staging.yaml"]), "forward: none", "forward: nat", 1))
		}, "hostAddressing none requires a tagged Network"},
		"default forward": {func(f map[string][]byte) {
			f["staging.yaml"] = []byte(strings.Replace(string(f["staging.yaml"]), "    forward: none\n", "", 1))
		}, "hostAddressing none requires a tagged Network"},
		"own routing": {func(f map[string][]byte) {
			f["staging.yaml"] = []byte(strings.Replace(string(f["staging.yaml"]), "    hostAddressing: none", "    hostAddressing: none\n    routedNetworkRefs:\n      - other", 1))
		}, "hostAddressing none requires a tagged Network"},
		"routed by a peer": {func(f map[string][]byte) {
			f["other.yaml"] = []byte(strings.Replace(string(f["other.yaml"]), "    forward: none", "    forward: none\n    routedNetworkRefs:\n      - staging", 1))
		}, "invalid libvirt peer Network/staging"},
		"unknown value": {func(f map[string][]byte) {
			f["staging.yaml"] = []byte(strings.Replace(string(f["staging.yaml"]), "hostAddressing: none", "hostAddressing: dhcp", 1))
		}, "hostAddressing"},
		"hypervisor service address": {func(f map[string][]byte) {
			f["controller.yaml"] = []byte(strings.Replace(string(f["controller.yaml"]), "192.0.2.6", "198.51.100.6", 1))
		}, "lies in addressless Network/staging"},
		"service bind address": {func(f map[string][]byte) {
			f["ntp.yaml"] = []byte(strings.Replace(string(f["ntp.yaml"]), "    endpoints:", "    bindAddress: 198.51.100.7\n\n    endpoints:", 1))
		}, "lies in addressless Network/staging"},
	} {
		t.Run(name, func(t *testing.T) {
			files := addresslessFiles(t)
			tc.change(files)
			objects, err := DecodeBlueprint(files)
			if err == nil {
				err = ValidateInfrastructure(objects)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

// Proves: NETWORKS-31
func TestAStaticManagedNetworkStillNeedsAHostAddress(t *testing.T) {
	files := addresslessFiles(t)
	files["staging.yaml"] = []byte(strings.Replace(string(files["staging.yaml"]), "    gateway: 198.51.100.1\n", "", 1))
	files["staging.yaml"] = []byte(strings.Replace(string(files["staging.yaml"]), "    hostAddressing: none", "    hostAddressing: static", 1))
	objects := addresslessObjects(t, files)
	if err := ValidateInfrastructure(objects); err == nil || !strings.Contains(err.Error(), "needs a hostAddress or gateway") {
		t.Fatal(err)
	}
}
