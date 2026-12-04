package lifecycle

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func convergedCluster(kind api.Kind, name string, machines ...string) api.Object {
	var nodes []api.Value
	for _, machine := range machines {
		nodes = append(nodes, api.MapValue(api.FieldValue{Name: "machineRef", Value: api.StringValue(machine)}))
	}
	if kind == api.CephCluster {
		return api.NewObject(kind, name, api.MapValue(), api.MapValue(api.FieldValue{Name: "topology", Value: api.MapValue(api.FieldValue{Name: "nodes", Value: api.ListValue(nodes...)})}))
	}
	return api.NewObject(kind, name, api.MapValue(), api.MapValue(api.FieldValue{Name: "nodes", Value: api.ListValue(nodes...)}))
}

func admittedOwners(t *testing.T, clusters ...api.Object) ([]string, error) {
	t.Helper()
	catalog := api.NewCatalog(append(clusters, api.NewObject(api.Machine, "node-a", api.MapValue(), api.MapValue())))
	machine := reconciliation.BlockDefinition{ID: "machine-node-a", Kind: string(api.Machine), Object: "node-a", Stage: reconciliation.StageMachines}
	admitted, err := admitDefinitions(nil, compilation.NewState(catalog, catalog, nil), CapabilityBinding{Kind: string(api.Machine), Implementation: "machine-v1"},
		[]reconciliation.BlockDefinition{machine}, false, clusterMachineOwners(catalog), map[string]bool{}, false)
	if err != nil {
		return nil, err
	}
	return admitted[0].ClusterOwners, nil
}

func TestClusterMachineOwnersFreezesEveryOwnerOfAConvergedNode(t *testing.T) {
	t.Parallel()
	owners, err := admittedOwners(t, convergedCluster(api.OpenShiftCluster, "ocp", "node-a", "node-b"), convergedCluster(api.CephCluster, "ceph", "node-a"))
	if err != nil || !slices.Equal(owners, []string{"ceph", "ocp"}) {
		t.Fatalf("the converged node's Machine step is owned by %v (%v), want both clusters", owners, err)
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "machine-node-a", Kind: string(api.Machine), Object: "node-a", Stage: reconciliation.StageMachines, ClusterOwners: owners}}
	if (stagedFloor{stage: reconciliation.StageMachines, clusters: []string{"ocp"}}).ownsMachine(block, true) {
		t.Fatal("--stage machines --clusters ocp seeds the release of a Machine the Ceph cluster also owns")
	}
	if !(stagedFloor{stage: reconciliation.StageMachines, clusters: []string{"ceph", "ocp"}}).ownsMachine(block, true) {
		t.Fatal("--stage machines naming both clusters does not seed their shared Machine")
	}
	_, err = admittedOwners(t, convergedCluster(api.OpenShiftCluster, "ocp", "node-a"), convergedCluster(api.CephCluster, "ceph", "node-a"), convergedCluster(api.CephCluster, "ceph-b", "node-a"))
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "plan.input-invalid" || reported[0].Cause != diagnostics.CauseInput {
		t.Fatalf("a Machine of three clusters = %+v", reported)
	}
}
