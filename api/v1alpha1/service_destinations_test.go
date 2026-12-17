package v1alpha1

import (
	"strings"
	"testing"
)

func TestProxyDestinationGrammar(t *testing.T) {
	for _, raw := range []string{"repo.example.test", ".example.test", "repo.example.test:8443", "192.0.2.1", "[2001:db8::1]:443", "2001:db8::1"} {
		if _, err := ParseProxyDestination(raw); err != nil {
			t.Errorf("rejected %q: %v", raw, err)
		}
	}
	for _, raw := range []string{"", ".", "host:0", "host:65536", "host:22\nhttp_access allow all", "foo bar", "host:", "https://example.test", "a.*", "[host]:80", "2001:db8::1%scope"} {
		if _, err := ParseProxyDestination(raw); err == nil {
			t.Errorf("admitted %q", raw)
		}
	}
}

func TestCloudDNS(t *testing.T) {
	objects, _ := exampleDocuments(t)
	records, zones, err := DNSRecords(objects)
	if err != nil {
		t.Fatal(err)
	}
	if len(zones) != 4 {
		t.Fatalf("missing local zones %v", zones)
	}
	lookup := map[string]DNSRecord{}
	for _, record := range records {
		lookup[record.Name] = record
	}
	for _, zone := range zones {
		for _, label := range []string{"api", "api-int", "apps"} {
			record := lookup[label+"."+zone]
			if len(record.Addresses) == 0 || record.Subtree != (label == "apps") {
				t.Fatalf("wrong record for %s.%s", label, zone)
			}
		}
	}
	if len(lookup["rgw-default.ceph-stretch.clusters.example.test"].Addresses) != 1 {
		t.Fatal("missing object gateway VIP")
	}
	for _, o := range objects {
		if dns, ok := o.Spec.(*DNSServerSpec); ok {
			dns.External = nil
			dns.Managed = &ManagedDNSServer{ManagedService: ManagedService{MachineRef: "controller", BindAddress: "192.0.2.10"}, ForwardZones: []DNSForwardZone{{Domain: "child." + zones[0], Forwarders: []string{"192.0.2.1"}}}}
			if err := ValidateInfrastructure(objects); err == nil || !strings.Contains(err.Error(), "overlaps local cluster zone") {
				t.Fatal("cluster DNS forwarded", err)
			}
			return
		}
	}
	t.Fatal("missing DNS fixture")
}

// Proves: SERVICES-24
func TestCloudDNSIngressVirtualIPList(t *testing.T) {
	objects, _ := exampleDocuments(t)
	swapped := false
	for _, o := range objects {
		cluster, ok := o.Spec.(*CephClusterSpec)
		if !ok {
			continue
		}
		for _, service := range cluster.Orchestration.Services {
			spec, _ := service["spec"].(map[string]any)
			if service["service_type"] == "ingress" && spec["backend_service"] == "rgw.default" {
				delete(spec, "virtual_ip")
				spec["virtual_ips_list"] = []any{"198.51.100.53/24", "198.51.100.52/24"}
				swapped = true
			}
		}
	}
	if !swapped {
		t.Fatal("missing object gateway ingress fixture")
	}
	if err := ValidateInfrastructure(objects); err != nil {
		t.Fatal(err)
	}
	records, _, err := DNSRecords(objects)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range records {
		if record.Name == "rgw-default.ceph-stretch.clusters.example.test" {
			if strings.Join(record.Addresses, ",") != "198.51.100.52,198.51.100.53" || record.Subtree {
				t.Fatalf("wrong object gateway record %+v", record)
			}
			return
		}
	}
	t.Fatal("missing object gateway record for a virtual IP list")
}

func TestServiceImageReference(t *testing.T) {
	s := ManagedService{BindAddress: "192.0.2.5"}
	for _, s.Image = range []string{"reg.example.test/project/time:2.3", "registry:443/one@sha256:" + strings.Repeat("a", 64)} {
		if err := s.validateBinding(nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, s.Image = range []string{"reg.example.test/project/time:latest", "registry:99999/service:1", "registry.example.test:443/service", "https://registry.example.test/service:1", "registry.example.test/time@sha256:short", "user:pass@registry.example.test/service:1"} {
		if s.validateBinding(nil) == nil {
			t.Fatal("admitted unsafe service image")
		}
	}
}
