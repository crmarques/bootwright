package providers

import (
	"errors"
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func gatewayCluster(services ...map[string]any) *api.CephClusterSpec {
	c := &api.CephClusterSpec{}
	c.Orchestration.Services = services
	return c
}

func TestGatewayFactsNameTheEndpointAndItsListener(t *testing.T) {
	// Proves: PACKAGES-54
	g := &api.CephObjectGatewaySpec{ClusterRef: "ceph-a", ServiceRef: "rgw.default", Realm: "r", ZoneGroup: "zg", Zone: "z"}
	rgw := func(spec map[string]any) map[string]any {
		return map[string]any{"service_type": "rgw", "service_id": "default", "spec": spec}
	}
	ingress := func(port int) map[string]any {
		return map[string]any{"service_type": "ingress", "service_id": "rgw.default", "spec": map[string]any{"backend_service": "rgw.default", "frontend_port": port, "ssl": true}}
	}
	cases := []struct {
		name     string
		services []map[string]any
		port     int
		tls      bool
	}{
		{"plain default", []map[string]any{rgw(map[string]any{})}, 80, false},
		{"plain port", []map[string]any{rgw(map[string]any{"rgw_frontend_port": 8080})}, 8080, false},
		{"tls default", []map[string]any{rgw(map[string]any{"ssl": true})}, 443, true},
		{"ingress wins", []map[string]any{rgw(map[string]any{"rgw_frontend_port": 8080}), ingress(8443)}, 8443, true},
	}
	for _, c := range cases {
		facts, err := gatewayFacts("objects", g, gatewayCluster(c.services...), "clusters.example.test")
		if err != nil {
			t.Fatal(c.name, err)
		}
		want := map[string]any{"name": "objects", "cluster": "ceph-a", "endpoint": "objects.ceph-a.clusters.example.test", "port": c.port, "tls": c.tls, "realm": "r", "zoneGroup": "zg", "zone": "z"}
		if !reflect.DeepEqual(facts, want) {
			t.Fatalf("%s: got %v, want %v", c.name, facts, want)
		}
	}
	g.Endpoint = &api.CephGatewayEndpoint{FQDN: "s3.example.test"}
	facts, err := gatewayFacts("objects", g, gatewayCluster(rgw(map[string]any{})), "clusters.example.test")
	if err != nil || facts["endpoint"] != "s3.example.test" {
		t.Fatal("the declared endpoint name is not the fact", facts, err)
	}
}

func TestGatewayFactsRefuseAnAmbiguousListener(t *testing.T) {
	// Proves: PACKAGES-54
	g := &api.CephObjectGatewaySpec{ClusterRef: "ceph-a", ServiceRef: "rgw.default"}
	rgw := map[string]any{"service_type": "rgw", "service_id": "default"}
	front := func(id string) map[string]any {
		return map[string]any{"service_type": "ingress", "service_id": id, "spec": map[string]any{"backend_service": "rgw.default", "frontend_port": 443}}
	}
	for name, services := range map[string][]map[string]any{
		"no service":    {},
		"two ingresses": {rgw, front("a"), front("b")},
	} {
		if _, err := gatewayFacts("objects", g, gatewayCluster(services...), "example.test"); !errors.Is(err, unverifiedCeph) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}
