package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// renamedExample reads a copy of the example with its Environment renamed, so
// two examples that differ only by their bindings compare block for block.
func renamedExample(t *testing.T, name, environment string) desiredstate.Sources {
	t.Helper()
	exampleDirectory(t, name)
	copied := filepath.Join(t.TempDir(), "input")
	if err := os.CopyFS(copied, os.DirFS(examplePath(t, name))); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(copied, "environment.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(data), "name: "+name, "name: "+environment, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{copied})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return sources
}

func exampleApplyPlan(t *testing.T, sources desiredstate.Sources, name string) (reconciliation.Plan, lifecycle.CapabilityResolver) {
	t.Helper()
	state, _ := compileAcceptance(t, sources)
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, State: state, Controller: "controller", Context: lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: name}}
	var definitions []reconciliation.BlockDefinition
	for _, binding := range resolver.Bindings() {
		capability, ok := resolver.Resolve(binding.Kind, binding.Implementation)
		if !ok {
			t.Fatal("unresolved binding", binding)
		}
		contribution, err := capability.Plan(context.Background(), input)
		if err != nil {
			t.Fatal(binding, err)
		}
		definitions = append(definitions, familied(binding, contribution.Definitions)...)
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	return plan, resolver
}

// The metallb binding lab-sno-ordered adds to lab-sno-nmstate is an addition to
// the plan that example froze: the real compiler and capabilities keep every
// frozen block and add one instance block that waits for the frozen NMState
// instance and the cluster installation as prerequisites. The harness runs no
// apply, so this tests the planning of the addition and the capability's
// admission of it, not a registered second operation.
func TestTheOrderedExampleIsAnAdditionToTheNMStateExample(t *testing.T) {
	t.Parallel()
	root, _ := exampleApplyPlan(t, renamedExample(t, "lab-sno-nmstate", "lab-sno-ordered"), "lab-sno-ordered")
	fresh, resolver := exampleApplyPlan(t, exampleDirectory(t, "lab-sno-ordered"), "lab-sno-ordered")
	delta := reconciliation.Compare(root, fresh)
	if first, differs := delta.First(); differs && first.Change != reconciliation.Added || delta.Count(reconciliation.Added) != 1 {
		t.Fatalf("the ordered example differs from the NMState one by %+v", delta)
	}
	added, err := reconciliation.Additive(fresh, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(added.Blocks) != 1 || added.Blocks[0].ID != "addon-metallb-sno" {
		t.Fatalf("the addition holds %+v, want only addon-metallb-sno", added.Blocks)
	}
	block := added.Blocks[0]
	for _, prerequisite := range []string{"addon-nmstate-sno", agentinstall.InstallBlockID("sno")} {
		if !slices.Contains(block.Prerequisites, prerequisite) {
			t.Errorf("the added block's prerequisites %v omit %s", block.Prerequisites, prerequisite)
		}
	}
	if len(block.Dependencies) != 0 {
		t.Errorf("the added block waits in its own plan for %v", block.Dependencies)
	}
	whole, err := reconciliation.Lineage(root, added)
	if err != nil {
		t.Fatal(err)
	}
	wholeDigest, _ := whole.Digest()
	freshDigest, _ := fresh.Digest()
	if wholeDigest != freshDigest {
		t.Fatal("the lineage of the NMState plan and the addition is not the ordered plan")
	}
	capability, ok := resolver.Resolve(block.Kind, block.Implementation)
	if !ok {
		t.Fatal("no capability for the added block")
	}
	if err := capability.(lifecycle.DeltaAdmitter).AdmitAdded(root, block); err != nil {
		t.Fatalf("the capability refuses the addition: %v", err)
	}
	if scoped, ok := capability.(lifecycle.ApplyOnlyMaterial); !ok || !scoped.ReadsMaterialOnlyInApply(block) {
		t.Fatal("the capability does not state that it reads bound material only in its own apply")
	}
}

func exampleWithout(t *testing.T, name string, dropped ...string) desiredstate.Sources {
	t.Helper()
	exampleDirectory(t, name)
	copied := filepath.Join(t.TempDir(), "input")
	if err := os.CopyFS(copied, os.DirFS(examplePath(t, name))); err != nil {
		t.Fatal(err)
	}
	for _, file := range dropped {
		if err := os.Remove(filepath.Join(copied, file)); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{copied})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return sources
}

// The observability example applied without its CephSignOn, its OIDCProvider
// and the Secrets only they name freezes every block the full example freezes,
// so the sign-on is an addition of its one block: the real compiler and
// capabilities freeze the day-one request for it, its dependencies become
// prerequisites, and the storage capability admits it.
func TestASignOnAddedToTheObservabilityExampleAddsOnlyItsBlock(t *testing.T) {
	t.Parallel()
	const name = "libvirt-4-nodes-ceph-observability"
	root, _ := exampleApplyPlan(t, exampleWithout(t, name, "storage/signon.yaml", "infra/components/oidc-provider.yaml",
		"secret-descriptors/oidc-ca.yaml", "secret-descriptors/oidc-client.yaml", "secret-descriptors/oidc-cookie.yaml"), name)
	fresh, resolver := exampleApplyPlan(t, exampleDirectory(t, name), name)
	delta := reconciliation.Compare(root, fresh)
	if first, differs := delta.First(); differs && first.Change != reconciliation.Added || delta.Count(reconciliation.Added) != 1 {
		t.Fatalf("the example with its sign-on differs from the one without by %+v", delta)
	}
	added, err := reconciliation.Additive(fresh, root)
	if err != nil {
		t.Fatal(err)
	}
	dayOne, _ := fresh.Block(ceph.SignOnBlockID("ceph-lab"))
	if len(added.Blocks) != 1 || added.Blocks[0].ID != dayOne.ID || added.Blocks[0].RequestDigest != dayOne.RequestDigest ||
		!slices.Equal(added.Blocks[0].Prerequisites, dayOne.Dependencies) || len(added.Blocks[0].Dependencies) != 0 {
		t.Fatalf("the addition holds %+v beside the day-one sign-on %+v", added.Blocks, dayOne)
	}
	capability, ok := resolver.Resolve(dayOne.Kind, dayOne.Implementation)
	if !ok {
		t.Fatal("no capability for the added sign-on")
	}
	if err := capability.(lifecycle.DeltaAdmitter).AdmitAdded(root, added.Blocks[0]); err != nil {
		t.Fatalf("the storage capability refuses the sign-on: %v", diagnostics.Of(err))
	}
	firewalls := 0
	for _, id := range added.Blocks[0].Prerequisites {
		old, held := root.Block(id)
		if !held || old.Implementation != hostfirewall.FirewallImplementation {
			continue
		}
		firewalls++
		current, ok := fresh.Block(id)
		if !ok || current.RequestDigest != old.RequestDigest {
			t.Fatalf("adding sign-on changed a frozen firewall %s", id)
		}
		missing := root
		missing.Blocks = slices.DeleteFunc(slices.Clone(root.Blocks), func(block reconciliation.Block) bool { return block.ID == id })
		if err := capability.(lifecycle.DeltaAdmitter).AdmitAdded(missing, added.Blocks[0]); err == nil {
			t.Fatalf("adding sign-on with missing firewall %s was admitted", id)
		}
	}
	if firewalls == 0 {
		t.Fatal("adding sign-on held no firewall prerequisites")
	}
	if scoped, ok := capability.(lifecycle.ApplyOnlyMaterial); !ok || !scoped.ReadsMaterialOnlyInApply(added.Blocks[0]) {
		t.Fatal("the sign-on does not state that it reads bound material only in its own apply")
	}
	objects := []lifecycle.AddedObject{{Kind: "CephSignOn", Name: "ceph-lab-sso"}, {Kind: "OIDCProvider", Name: "qualification-idp"}}
	if answerer, ok := capability.(lifecycle.AdditionAnswerer); !ok || !reflect.DeepEqual(answerer.Addition(added.Blocks[0]).Objects, objects) {
		t.Fatal("the sign-on does not claim its object and the provider it names")
	}
}

func TestTheRemovalPlanLiftsTheRestrictionAfterCephSignOnAndTheCluster(t *testing.T) {
	const name = "libvirt-4-nodes-ceph-observability"
	apply, resolver := exampleApplyPlan(t, exampleDirectory(t, name), name)
	signOn, _ := apply.Block(ceph.SignOnBlockID("ceph-lab"))
	preview, err := lifecycle.RemovalPreview(context.Background(), resolver, apply, nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	order := map[string]int{}
	for index, block := range preview.Plan.Blocks {
		order[block.ID] = index
	}
	cluster, clusterHeld := order[ceph.ClusterBlockID("ceph-lab")]
	signOnOrder, signOnHeld := order[signOn.ID]
	if !clusterHeld || !signOnHeld || signOnOrder >= cluster {
		t.Fatalf("the retirement order is %d for sign-on, %d for Ceph", signOnOrder, cluster)
	}
	firewalls := 0
	for _, id := range signOn.Dependencies {
		block, _ := apply.Block(id)
		if block.Implementation != hostfirewall.FirewallImplementation {
			continue
		}
		firewalls++
		if index, held := order[id]; !held || index <= cluster {
			t.Errorf("the restriction %s retires at %d before Ceph at %d", id, index, cluster)
		}
	}
	if firewalls == 0 {
		t.Fatal("sign-on did not freeze any listener firewalls")
	}
}
