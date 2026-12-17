package v1alpha1

import "testing"

// Proves: OPENSHIFT-5
func TestEffectivePlatform(t *testing.T) {
	nodes := func(n int) []OpenShiftNode { return make([]OpenShiftNode, n) }
	source := func(kind string) *OpenShiftEndpoints {
		return &OpenShiftEndpoints{API: &OpenShiftEndpoint{Source: &OpenShiftEndpointSource{Type: kind}}}
	}
	for _, tc := range []struct {
		name      string
		nodes     int
		endpoints *OpenShiftEndpoints
		platform  *OpenShiftPlatform
		vsphere   bool
		want      string
	}{
		{"single node", 1, nil, nil, false, PlatformNone},
		{"installer", 3, nil, nil, false, PlatformBaremetal},
		{"external", 3, source("external"), nil, false, PlatformNone},
		{"load balancer", 3, source("loadBalancer"), nil, true, PlatformNone},
		{"all vSphere", 3, nil, nil, true, PlatformVSphere},
		{"explicit baremetal", 3, nil, &OpenShiftPlatform{Baremetal: &OpenShiftBaremetal{}}, true, PlatformBaremetal},
		{"explicit none", 3, nil, &OpenShiftPlatform{None: &struct{}{}}, false, PlatformNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := OpenShiftClusterSpec{Nodes: nodes(tc.nodes), Install: OpenShiftInstall{Endpoints: tc.endpoints, Platform: tc.platform}}
			if got := spec.EffectivePlatform(tc.vsphere); got != tc.want {
				t.Fatalf("platform %s", got)
			}
		})
	}
}
