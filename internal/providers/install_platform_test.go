package providers

import (
	"errors"
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func external(address string) *api.OpenShiftEndpoint {
	return &api.OpenShiftEndpoint{Source: &api.OpenShiftEndpointSource{Type: "external"}, Address: address}
}

// Proves: OPENSHIFT-5, OPENSHIFT-47
func TestInstallConfigPlatform(t *testing.T) {
	for _, tc := range []struct {
		name      string
		nodes     int
		endpoints *api.OpenShiftEndpoints
		platform  *api.OpenShiftPlatform
		want      object
	}{
		{"installer", 0, nil, nil, object{"baremetal": object{"apiVIPs": []string{"192.0.2.76"}, "ingressVIPs": []string{"192.0.2.77"}}}},
		{"external", 3, &api.OpenShiftEndpoints{API: external("192.0.2.50"), Ingress: external("192.0.2.51")}, nil, object{"none": object{}}},
		{"load balancer", 3, &api.OpenShiftEndpoints{API: source("loadBalancer", "edge", "api"), Ingress: source("loadBalancer", "edge", "apps")}, nil, object{"none": object{}}},
		{"explicit none", 3, &api.OpenShiftEndpoints{API: external("192.0.2.50"), Ingress: external("192.0.2.51")}, &api.OpenShiftPlatform{None: &struct{}{}}, object{"none": object{}}},
		{"single node", 1, nil, nil, object{"none": object{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := platformRuntime(t)
			rt.index["LoadBalancer/edge"] = api.Object{Kind: api.LoadBalancer, Metadata: api.Metadata{Name: "edge"}, Spec: &api.LoadBalancerSpec{BindAddresses: []api.BindAddress{{Name: "api", Address: "192.0.2.200"}, {Name: "apps", Address: "192.0.2.201"}}}}
			spec := rt.index["OpenShiftCluster/hub-east"].Spec.(*api.OpenShiftClusterSpec)
			if tc.nodes > 0 {
				spec.Nodes = spec.Nodes[:tc.nodes]
				spec.Install.Endpoints = tc.endpoints
				spec.Install.Platform = tc.platform
			}
			docs, err := rt.documents("hub-east")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(docs.install["platform"], tc.want) {
				t.Fatalf("platform %v", docs.install["platform"])
			}
		})
	}
}

// Proves: OPENSHIFT-60
func TestInstallConfigRefusesVSphere(t *testing.T) {
	rt := platformRuntime(t)
	spec := rt.index["OpenShiftCluster/hub-east"].Spec.(*api.OpenShiftClusterSpec)
	spec.Install.Platform = &api.OpenShiftPlatform{VSphere: &struct{}{}}
	if _, err := rt.documents("hub-east"); !errors.Is(err, installUnverified) {
		t.Fatal(err)
	}
}
