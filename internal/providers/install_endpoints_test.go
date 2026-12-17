package providers

import (
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func clusterVariant(t *testing.T, rt *runtime, name string) api.OpenShiftClusterSpec {
	t.Helper()
	spec, ok := rt.index["OpenShiftCluster/"+name].Spec.(*api.OpenShiftClusterSpec)
	if !ok {
		t.Fatal("missing cluster", name)
	}
	return *spec
}

func source(kind string, ref, bind string) *api.OpenShiftEndpoint {
	return &api.OpenShiftEndpoint{Source: &api.OpenShiftEndpointSource{Type: kind, LoadBalancerRef: ref, BindAddressRef: bind}}
}

// Proves: OPENSHIFT-47, OPENSHIFT-22, OPENSHIFT-23
func TestInstallEndpointsFromSources(t *testing.T) {
	const zone = "hub-east.example.test"
	rt := platformRuntime(t)
	rt.index["LoadBalancer/edge"] = api.Object{Kind: api.LoadBalancer, Metadata: api.Metadata{Name: "edge"}, Spec: &api.LoadBalancerSpec{BindAddresses: []api.BindAddress{{Name: "api", Address: "192.0.2.200"}, {Name: "apps", Address: "192.0.2.201"}}}}
	for _, tc := range []struct {
		name      string
		nodes     int
		endpoints *api.OpenShiftEndpoints
		node      string
		want      []object
		vips      []object
	}{
		{"single node by default", 1, nil, "192.0.2.10", []object{
			{"name": "api." + zone, "address": "192.0.2.10"},
			{"name": "api-int." + zone, "address": "192.0.2.10"},
			{"name": "console-openshift-console.apps." + zone, "address": "192.0.2.10"},
		}, []object{}},
		{"single node by source", 1, &api.OpenShiftEndpoints{API: source("node", "", ""), Ingress: source("node", "", "")}, "192.0.2.10", []object{
			{"name": "api." + zone, "address": "192.0.2.10"},
			{"name": "api-int." + zone, "address": "192.0.2.10"},
			{"name": "console-openshift-console.apps." + zone, "address": "192.0.2.10"},
		}, []object{}},
		{"load balancer", 3, &api.OpenShiftEndpoints{API: source("loadBalancer", "edge", "api"), Ingress: source("loadBalancer", "edge", "apps")}, "", []object{
			{"name": "api." + zone, "address": "192.0.2.200"},
			{"name": "api-int." + zone, "address": "192.0.2.200"},
			{"name": "console-openshift-console.apps." + zone, "address": "192.0.2.201"},
		}, []object{}},
		{"external", 3, &api.OpenShiftEndpoints{API: &api.OpenShiftEndpoint{Source: &api.OpenShiftEndpointSource{Type: "external"}, Address: "192.0.2.50"}, Ingress: &api.OpenShiftEndpoint{Source: &api.OpenShiftEndpointSource{Type: "external"}, Address: "192.0.2.51"}}, "", []object{
			{"name": "api." + zone, "address": "192.0.2.50"},
			{"name": "api-int." + zone, "address": "192.0.2.50"},
			{"name": "console-openshift-console.apps." + zone, "address": "192.0.2.51"},
		}, []object{}},
		{"installer", 3, &api.OpenShiftEndpoints{API: &api.OpenShiftEndpoint{Address: "192.0.2.76"}, Ingress: &api.OpenShiftEndpoint{Address: "192.0.2.77"}}, "", []object{
			{"name": "api." + zone, "address": "192.0.2.76"},
			{"name": "api-int." + zone, "address": "192.0.2.76"},
			{"name": "console-openshift-console.apps." + zone, "address": "192.0.2.77"},
		}, []object{
			{"slot": "api", "address": "192.0.2.76", "bridge": ""},
			{"slot": "ingress", "address": "192.0.2.77", "bridge": ""},
		}},
		{"unresolved slot", 3, &api.OpenShiftEndpoints{API: source("loadBalancer", "edge", ""), Ingress: source("loadBalancer", "edge", "apps")}, "", []object{
			{"name": "console-openshift-console.apps." + zone, "address": "192.0.2.201"},
		}, []object{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := clusterVariant(t, rt, "hub-east")
			spec.Nodes = spec.Nodes[:tc.nodes]
			spec.Install.Endpoints = tc.endpoints
			endpoints, vips := installEndpoints(spec.ResolveEndpoints(rt.index, tc.node), zone)
			if !reflect.DeepEqual(endpoints, tc.want) || !reflect.DeepEqual(vips, tc.vips) {
				t.Fatalf("endpoints %v vips %v", endpoints, vips)
			}
		})
	}
}
