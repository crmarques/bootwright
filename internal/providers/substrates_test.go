package providers

import (
	"errors"
	"maps"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestSubstratesCoverEveryBackend(t *testing.T) {
	// Proves: ARCHITECTURE-7, PROVIDERS-25
	arms := []*api.MachineProviderSpec{
		{Baremetal: &api.BaremetalProvider{}},
		{Libvirt: &api.LibvirtProvider{}},
		{VSphere: &api.VSphereProvider{}},
		{KubeVirt: &api.KubeVirtProvider{}},
	}
	var names []string
	for _, spec := range arms {
		name, _, err := substrateOf(spec)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if got := slices.Sorted(maps.Keys(substrates)); !slices.Equal(got, slices.Sorted(slices.Values(names))) {
		t.Fatalf("substrate rows %v, backends %v", got, names)
	}
	for name, row := range substrates {
		want := []string(nil)
		if name == "kubevirt" {
			want = []string{virtctlClient}
		}
		if !slices.Equal(row.tools, want) || !slices.Equal(row.tools, workspace.SubstrateClients(name)) {
			t.Errorf("%s tools %v, want %v", name, row.tools, want)
		}
	}
	nic := api.MachineNIC{Name: "eth0", MACAddress: "00:00:5e:00:53:01"}
	if got := substrates["baremetal"].mac("owner", "m", nic); got != nic.MACAddress {
		t.Errorf("baremetal MAC %s", got)
	}
	if got := substrates["vsphere"].mac("owner", "m", nic); got != nic.MACAddress {
		t.Errorf("vSphere keeps a declared MAC, got %s", got)
	}
	if _, _, err := substrateOf(&api.MachineProviderSpec{Libvirt: &api.LibvirtProvider{}, KubeVirt: &api.KubeVirtProvider{}}); err == nil {
		t.Error("two arms selected a substrate")
	}
}

// Only bare metal reviews its own root disk, and only a guest whose provider
// creates the root disk takes the allocation review. A libvirt domain, a
// wrapped installer or a missing driver is refused as before.
func TestClusterInstallReviewRefusesUnprovedNodes(t *testing.T) {
	if _, ok := any(&physical{}).(rootHost); !ok {
		t.Fatal("bare metal lost its root review")
	}
	for _, d := range []engine.Driver{&sphereVM{}, &virtMachine{}} {
		if _, ok := d.(rootHost); ok {
			t.Errorf("%T claims a bare-metal root review", d)
		}
		if _, ok := d.(createdRoot); !ok {
			t.Errorf("%T lost its guest review", d)
		}
	}
	for _, d := range []engine.Driver{&physical{}, &domain{}, &hypervisor{}, &sphereHost{}, &virtHost{}, osInstall{}, workerJoin{}} {
		if _, ok := d.(createdRoot); ok {
			t.Errorf("%T takes the guest review", d)
		}
	}
	cluster := plan.Step{ID: "OpenShiftCluster/virt", Object: "OpenShiftCluster/virt", Action: "install"}
	steps := map[string]plan.Step{
		"Machine/n1":          {ID: "Machine/n1", Request: "request-n1"},
		"MachineProvider/lab": {ID: "MachineProvider/lab", Request: "request-lab"},
	}
	index := map[string]api.Object{"Machine/n1": {Spec: &api.MachineSpec{Hardware: &api.MachineHardware{ProviderRef: "lab"}}}}
	install := clusterInstall{
		runtime: &runtime{index: index, steps: steps, active: workspace.Context{ID: "ctx-00000000000000000000000000000001"}},
		spec:    &api.OpenShiftClusterSpec{Nodes: []api.OpenShiftNode{{Name: "n1", MachineRef: "n1"}}},
		name:    "virt",
	}
	for _, node := range []engine.Driver{&domain{}, osInstall{guest: &sphereVM{}}, nil} {
		drivers := map[string]engine.Driver{cluster.ID: install}
		if node != nil {
			drivers["Machine/n1"] = node
		}
		run := engine.Execution{Operation: goldenOperation(goldenPlan(cluster)), State: &engine.State{Records: map[string]engine.Record{}}, Drivers: drivers}
		decisions := decide("create", cluster)
		effects, err := ReviewEffects(run, decisions)
		if err != nil || len(effects) != 0 || decisions[0].Decision != "blocked" || decisions[0].Reason != "safety.isolation-required" {
			t.Errorf("%T node passed the disk review: %v %v %v", node, decisions, effects, err)
		}
		if _, err := install.diskEffects(diskReview{run.State.Records, drivers}, decisions[0]); !errors.Is(err, diskUnproved) {
			t.Errorf("%T node: %v", node, err)
		}
	}
}
