package v1alpha1

import (
	"slices"
	"strings"
	"testing"
)

// Exercise effective values, including Environment defaults, across the full
// two-site example. Never contact a provider or consume Secret values.
func TestInfrastructureGraph(t *testing.T) {
	objects, _ := exampleDocuments(t)
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(objects)
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		change     func(map[string]Object)
	}{
		{"duplicate assignment", "already assigned", func(index map[string]Object) {
			a, _ := lookup[MachineSpec](index, Machine, "hub-east-master-01")
			b, _ := lookup[MachineSpec](index, Machine, "hub-east-master-02")
			b.Network.Addresses[0].Address = a.Network.Addresses[0].Address
		}},
		{"VIP on node", "already assigned", func(index map[string]Object) {
			a, _ := lookup[MachineSpec](index, Machine, "hub-east-master-01")
			c, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "hub-east")
			c.Install.Endpoints.API.Address = a.Network.Addresses[0].Address
		}},
		{"unreachable site", "reachable Network", func(index map[string]Object) {
			a, _ := lookup[MachineSpec](index, Machine, "hub-east-master-01")
			a.SiteRef = "dc2"
		}},
		{"missing NIC on second machine", "distinct hardware NIC", func(index map[string]Object) {
			m, _ := lookup[MachineSpec](index, Machine, "hub-east-master-02")
			m.Hardware.NICs[1].Name = "other"
		}},
		{"inactive bond port lacks its network", "NIC attachment", func(index map[string]Object) {
			m, _ := lookup[MachineSpec](index, Machine, "ocp-east-01")
			index["BareMetalHost/"+m.Hardware.HostRef].Spec.(*BareMetalHostSpec).NICs[1].AttachmentRef = "machine-west"
		}},
		{"invalid bridge capacity", "MTU", func(index map[string]Object) {
			n, _ := lookup[NetworkSpec](index, Network, "ceph-cluster")
			mtu := 1500
			n.MTU = &mtu
		}},
		{"wrong media Secret type", "tlsCertificate", func(index map[string]Object) {
			s, _ := lookup[ArtifactServerSpec](index, ArtifactServer, "artifact-server")
			s.TLS.SecretRef = "openshift-pull-secret"
		}},
		{"orphan machine", "exactly one OpenShiftCluster", func(index map[string]Object) {
			c, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "hub-east")
			c.Nodes = c.Nodes[:len(c.Nodes)-1]
		}},
		{"impossible spread", "distinct site", func(index map[string]Object) {
			c, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "hub-east")
			c.Placement.Spread[0].Across = "site"
		}},
		{"ambiguous boot endpoint", "explicit endpointRef", func(index map[string]Object) {
			c, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "ocp-east")
			c.Install.Agent.RedfishVirtualMedia.ArtifactServer.EndpointRef = ""
		}},
		{"KubeVirt host missing", "hostClusterRef", func(index map[string]Object) {
			p, _ := lookup[MachineProviderSpec](index, MachineProvider, "kubevirt-ocp-east")
			p.KubeVirt.HostClusterRef = "unknown"
		}},
		{"unknown service contact", "addressRef", func(index map[string]Object) {
			s, _ := lookup[ArtifactServerSpec](index, ArtifactServer, "artifact-server")
			s.Endpoints[0].AddressRef = "not-a-contact"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects, _ := exampleDocuments(t)
			tc.change(objectIndex(objects))
			if err := ValidateInfrastructure(objects); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestEffectiveAddressRanges(t *testing.T) {
	objects, _ := exampleDocuments(t)
	g, err := newInfrastructure(objects)
	if err != nil {
		t.Fatal(err)
	}
	index := g.index
	claim := func(name, value string) rangeClaim {
		return rangeClaim{binding: "load-balancer", target: index["OpenShiftCluster/"+name], values: []any{value}}
	}
	east := claim("ocp-east", "192.0.2.100-192.0.2.109")
	if err := g.validateAddressRanges([]rangeClaim{east, claim("ocp-west", "192.0.2.232/30")}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ target, value, want string }{
		{"hub-east", "192.0.2.104/30", "overlaps"},
		{"ocp-west", "192.0.2.100-192.0.2.109", "outside"},
		{"ocp-east", "192.0.2.74/32", "reserved"},
		{"ocp-east", "192.0.2.88/32", "reserved"},
		{"ocp-east", "192.0.2.119-192.0.2.100", "ordered"},
		{"ocp-east", "192.0.2.85/30", "CIDR"},
		{"ocp-east", "192.0.2.111-2001:db8::1", "ordered"},
	} {
		err := g.validateAddressRanges([]rangeClaim{east, claim(tc.target, tc.value)})
		if err == nil || !strings.Contains(err.Error(), tc.target) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s on %s expected %s, got %v", tc.value, tc.target, tc.want, err)
		}
	}
	if r, ok := parseInterval("2001:db8::/32"); !ok || r.last.String() != "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff" {
		t.Errorf("incorrect IPv6 range %v", r)
	}
}

func TestStandaloneProvisioning(t *testing.T) {
	files := map[string][]byte{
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
		"existing.yaml": namedWire(NTPServer, "existing", `external:
  address: time.example.test`),
	}
	objects, err := DecodeBlueprint(files)
	if err != nil {
		t.Fatal(err)
	}
	index := objectIndex(objects)
	time, _ := lookup[NTPServerSpec](index, NTPServer, "time")
	existing, _ := lookup[NTPServerSpec](index, NTPServer, "existing")
	if existing.Managed != nil || time.Managed == nil || len(time.Managed.UpstreamSources) != 1 {
		t.Fatal("a safe default must apply only within an explicitly selected service mode")
	}
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal(err)
	}

	files["hypervisor.yaml"] = namedWire(MachineProvider, "hypervisor", `libvirt:
  machineRef: controller

  machineProfiles:
    - name: small
      cpu: 1
      memoryMiB: 1024
      diskGiB: 8`)
	files["guest.yaml"] = namedWire(Machine, "guest", `hardware:
  providerRef: hypervisor
  profileRef: small

os:
  uninstalled: {}`)
	objects, err = DecodeBlueprint(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal(err)
	}
	guest, _ := lookup[MachineSpec](objectIndex(objects), Machine, "guest")
	guest.OS = MachineOS{ClusterInstalled: &struct{}{}}
	if err := ValidateInfrastructure(objects); err == nil {
		t.Fatal("clusterInstalled cannot stand in for an uninstalled guest")
	}
	// Proves: MACHINES-72, MACHINES-S27
	controller, _ := lookup[MachineSpec](objectIndex(objects), Machine, "controller")
	controller.Access = &MachineAccess{SSH: &MachineSSH{AddressRef: "lan", User: "core", KeyPairRef: "fleet"}}
	guest.OS = MachineOS{Install: &MachineInstall{ProfileRef: "rhel"}}
	if err := ValidateInfrastructure(objects); err == nil || !strings.Contains(err.Error(), "machineRef is the controller") {
		t.Fatal("a guest of a hypervisor reached over SSH was accepted for install:", err)
	}
}

func TestIsolatedNetworkAssignments(t *testing.T) {
	g := infrastructure{sites: map[string]bool{"east": true, "west": true}, claims: make(map[addressKey]string)}
	for _, site := range []string{"east", "west"} {
		n := &NetworkSpec{SiteRefs: []string{site}, IPv6: &Subnet{CIDR: "2001:db8::/64"}}
		if err := g.addNetwork(site, n); err != nil {
			t.Fatal(err)
		}
		if _, err := g.reserve(site, "2001:db8::1", func(n deploymentNetwork) bool { return n.reachable(site) }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.reserve("another", "2001:db8:0:0::1", func(n deploymentNetwork) bool { return n.reachable("west") }); err == nil {
		t.Fatal("different spellings must reserve the same address")
	}
	if _, err := g.reserve("untagged", "2001:db8::2", func(n deploymentNetwork) bool { return n.reachable("") }); err == nil {
		t.Fatal("a Machine without siteRef cannot use a site-local Network")
	}
}

func TestLoadBalancerAddressSelection(t *testing.T) {
	lb := &LoadBalancerSpec{BindAddresses: []BindAddress{{Name: "public", Address: "192.0.2.88"}}}
	g := infrastructure{index: map[string]Object{"LoadBalancer/edge": {Spec: lb}}}
	source := &OpenShiftEndpointSource{Type: "loadBalancer", LoadBalancerRef: "edge"}
	endpoint := &OpenShiftEndpoint{Source: source}
	c := &OpenShiftClusterSpec{Install: OpenShiftInstall{Endpoints: &OpenShiftEndpoints{API: endpoint, Ingress: endpoint}}}
	validate := func() error {
		if err := c.Install.validateEndpoints(false); err != nil {
			return err
		}
		return g.clusterAddresses("workload", c, nil, 32)
	}
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	lb.BindAddresses = append(lb.BindAddresses, BindAddress{Name: "internal", Address: "192.0.2.89"})
	if err := validate(); err == nil {
		t.Fatal("a new binding must not retarget a consumer silently")
	}
	source.BindAddressRef = "public"
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	endpoint.Address = "192.0.2.88"
	if err := validate(); err == nil {
		t.Fatal("a resolved address cannot have a literal override")
	}
}
