package providers

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/services"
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

// vsphereRuntime moves the three control-plane guests of hub-east onto one
// vSphere placement.
func vsphereRuntime(t *testing.T) (*runtime, *api.OpenShiftClusterSpec, *api.VSphereProvider) {
	t.Helper()
	rt := platformRuntime(t)
	provider := &api.VSphereProvider{
		VCenters:   []api.VCenter{{Name: "main", Server: "vc.example.test", CredentialsRef: "v-admin", TrustBundleRef: "v-ca"}},
		Placements: []api.VSpherePlacement{{Name: "compute", VCenterRef: "main", Datacenter: "/dc", ComputeCluster: "/dc/host/compute", ResourcePool: "/dc/host/compute/Resources", Datastore: "/dc/datastore/fast", Folder: "/dc/vm/hub-east"}},
		NetworkAttachments: []api.VSphereAttachment{
			{NetworkAttachment: api.NetworkAttachment{Name: "virtual-cluster-machine", UntaggedNetworkRef: "machine-east"}, Portgroup: "machine-east-pg"},
			{NetworkAttachment: api.NetworkAttachment{Name: "virtual-cluster-ceph-public", UntaggedNetworkRef: "ceph-public"}, Portgroup: "ceph-public-pg"},
		},
		MachineProfiles: []api.MachineProfile{{Name: "master", PlacementRef: "compute"}},
	}
	rt.index["MachineProvider/x-vsphere"] = api.Object{Kind: api.MachineProvider, Metadata: api.Metadata{Name: "x-vsphere"}, Spec: &api.MachineProviderSpec{VSphere: provider}}
	spec := rt.index["OpenShiftCluster/hub-east"].Spec.(*api.OpenShiftClusterSpec)
	spec.Nodes = spec.Nodes[:3]
	for _, node := range spec.Nodes {
		machine := rt.index["Machine/"+node.MachineRef].Spec.(*api.MachineSpec)
		machine.Hardware.ProviderRef, machine.Hardware.ProfileRef = "x-vsphere", "master"
	}
	spec.Access = &api.OpenShiftAccess{VCenterCredentials: []api.VCenterCredential{{ProviderRef: "x-vsphere", VCenterRef: "main", CredentialsRef: "hub-east-vcenter"}}}
	return rt, spec, provider
}

// Proves: OPENSHIFT-60, OPENSHIFT-S20
func TestInstallConfigVSpherePlatform(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		rt, spec, _ := vsphereRuntime(t)
		if explicit {
			spec.Install.Platform = &api.OpenShiftPlatform{VSphere: &struct{}{}}
		}
		docs, err := rt.documents("hub-east")
		if err != nil {
			t.Fatal(err)
		}
		want := object{"vsphere": object{
			"apiVIPs":     []string{"192.0.2.76"},
			"ingressVIPs": []string{"192.0.2.77"},
			"vcenters":    []object{{"server": "vc.example.test", "port": 443, "datacenters": []string{"dc"}, "user": "", "password": ""}},
			"failureDomains": []object{{"name": "generated-failure-domain", "region": "generated-region", "zone": "generated-zone", "server": "vc.example.test", "topology": object{
				"datacenter": "dc", "computeCluster": "/dc/host/compute", "datastore": "/dc/datastore/fast", "resourcePool": "/dc/host/compute/Resources", "folder": "/dc/vm/hub-east", "networks": []string{"machine-east-pg"},
			}}},
		}}
		if !reflect.DeepEqual(docs.install["platform"], want) {
			t.Fatalf("explicit %v: platform %v", explicit, docs.install["platform"])
		}
		if docs.vsphere == nil || docs.vsphere.CredentialsRef != "hub-east-vcenter" {
			t.Fatalf("domain %+v", docs.vsphere)
		}
	}
}

// validate resolves the domain from the declared install address, apply from
// the rendered node network: both must name the same domain.
//
// Proves: OPENSHIFT-60
func TestVSphereDomainAgreesWithValidate(t *testing.T) {
	rt, spec, _ := vsphereRuntime(t)
	docs, err := rt.documents("hub-east")
	if err != nil {
		t.Fatal(err)
	}
	declared, err := spec.VSphereDomain(rt.index, func(ref string) string {
		m := rt.index["Machine/"+ref].Spec.(*api.MachineSpec)
		for _, a := range m.Network.Addresses {
			if a.Name == m.Network.InstallAddressRef {
				return a.Address
			}
		}
		return ""
	})
	if err != nil || !reflect.DeepEqual(declared, *docs.vsphere) {
		t.Fatalf("validate %+v err %v, apply %+v", declared, err, *docs.vsphere)
	}
}

// Proves: OPENSHIFT-60, OPENSHIFT-S27
func TestInstallConfigRefusesAVSphereClusterAcrossPlacements(t *testing.T) {
	rt, spec, provider := vsphereRuntime(t)
	second := provider.Placements[0]
	second.Name = "compute-b"
	provider.Placements = append(provider.Placements, second)
	provider.MachineProfiles = append(provider.MachineProfiles, api.MachineProfile{Name: "master-b", PlacementRef: "compute-b"})
	rt.index["Machine/"+spec.Nodes[2].MachineRef].Spec.(*api.MachineSpec).Hardware.ProfileRef = "master-b"
	_, err := rt.documents("hub-east")
	if err == nil || !strings.Contains(err.Error(), "uses another placement") {
		t.Fatalf("got %v", err)
	}
}

// Proves: OPENSHIFT-65, OPENSHIFT-S20
func TestVSphereLoginIsLentNotFrozen(t *testing.T) {
	rt, _, _ := vsphereRuntime(t)
	rt.read = func(ref, _ string) (map[string][]byte, map[string][]byte, error) {
		if ref != "hub-east-vcenter" {
			return nil, nil, errors.New("unexpected secret")
		}
		return map[string][]byte{"username": []byte("ocp@vsphere.example.test"), "password": []byte("s3cr:et")}, nil, nil
	}
	docs, err := rt.documents("hub-east")
	if err != nil {
		t.Fatal(err)
	}
	d := clusterInstall{runtime: rt, name: "hub-east"}
	parts := map[string][]byte{}
	request, ca, err := d.vsphereLogin(*docs.vsphere, parts)
	if err != nil {
		t.Fatal(err)
	}
	if request["credentialsRef"] != "hub-east-vcenter" || ca != "v-ca" || string(parts["vCenterUsername"]) != "ocp@vsphere.example.test" || string(parts["vCenterPassword"]) != "s3cr:et" {
		t.Fatalf("request %v ca %q parts %v", request, ca, parts)
	}
	frozen, err := json.Marshal([]any{docs.install, docs.agent, docs.manifests, request})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"ocp@vsphere.example.test", "s3cr:et", "v-admin"} {
		if bytes.Contains(frozen, []byte(secret)) {
			t.Fatalf("the frozen request holds %q", secret)
		}
	}
	rt.read = func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("ocp")}, nil, nil
	}
	if _, _, err := d.vsphereLogin(*docs.vsphere, map[string][]byte{}); !errors.Is(err, services.PendingCredential) {
		t.Fatalf("an incomplete login: %v", err)
	}
}
