package environment_test

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/environment"
)

// fakeArmMembers is everything a second CephCluster implementation adds for
// selection and admission: its own membership, read from its own arm.
func fakeArmMembers(object api.Object) (environment.Membership, bool) {
	if object.Kind() != api.CephCluster {
		return environment.Membership{}, false
	}
	return environment.MembersOf("$.spec.array.nodes", object.Spec().Get("array", "nodes")), true
}

func fakeArmStorage(name string, machines ...string) api.Object {
	nodes := []api.Value{}
	for _, machine := range machines {
		nodes = append(nodes, selectionValue("name", machine, "machineRef", machine))
	}
	return selectionObject(api.CephCluster, name, "array", selectionValue("nodes", api.ListValue(nodes...)))
}

// A second CephCluster implementation, whose nodes live under its own arm,
// is selected and admitted by its published membership alone: selection keeps
// its node Machines and admission keeps the controller out of them, with no
// edit to the environment package.
func TestASecondStorageArmPassesSelectionAndAdmissionThroughItsMembership(t *testing.T) {
	objects := selectionFixture(selectionEnvironment("env", "storageClusters", []string{"array-1"}),
		fakeArmStorage("array-1", "array-node"), selectionObject(api.Machine, "array-node"))
	kept := selectionIdentities(environment.Select(api.NewCatalog(objects), nil, fakeArmMembers).Catalog.Objects())
	if !slices.Contains(kept, "CephCluster/array-1") || !slices.Contains(kept, "Machine/array-node") {
		t.Fatalf("the second arm's node Machine was dropped: %v", kept)
	}
	if kept := selectionIdentities(environment.Select(api.NewCatalog(objects), nil, testClusterMembers).Catalog.Objects()); slices.Contains(kept, "Machine/array-node") {
		t.Fatalf("membership read from another arm kept the node: %v", kept)
	}
	env, controller := controllerEnvironment(), controllerMachine(true, true)
	catalog := api.NewCatalog([]api.Object{env, controller, fakeArmStorage("array-1", "ctl")})
	issues := environment.Validate(env, catalog, fakeArmMembers)
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "controller must remain outside cluster node membership; it is a node of CephCluster/array-1") {
		t.Fatalf("admission = %+v", issues)
	}
}

// A Machine may be a node of one container and one storage cluster, never of
// three clusters, and validation names it and its clusters.
func TestAMachineOfMoreThanTwoClustersRefusesAtValidation(t *testing.T) {
	env, controller := controllerEnvironment(), controllerMachine(true, true)
	two := api.NewCatalog([]api.Object{env, controller, fakeArmStorage("array-1", "node"), fakeArmStorage("array-2", "node")})
	if issues := environment.Validate(env, two, fakeArmMembers); len(issues) != 0 {
		t.Fatalf("a Machine of two clusters = %+v", issues)
	}
	three := api.NewCatalog([]api.Object{env, controller, fakeArmStorage("array-1", "node"), fakeArmStorage("array-2", "node"), fakeArmStorage("array-3", "node", "other")})
	issues := environment.Validate(env, three, fakeArmMembers)
	if len(issues) != 1 || issues[0].Code != "api.invariant" ||
		issues[0].Message != "Machine/node is a node of more than 2 clusters: CephCluster/array-1, CephCluster/array-2, CephCluster/array-3" {
		t.Fatalf("a Machine of three clusters = %+v", issues)
	}
}
