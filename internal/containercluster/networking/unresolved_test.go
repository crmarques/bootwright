package networking

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/addons"
	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A networking object the cluster's API did not answer for is read again by
// the next apply; only a foreign object keeps the destroy and apply remedy.
func TestAnUnreadNetworkObjectIsObservedAgainAndOnlyAForeignOneIsTakenBack(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: BlockID(request.Cluster), Request: data}, RequestDigest: strings.Repeat("a", 64)}
	program, err := request.Objects()
	if err != nil {
		t.Fatal(err)
	}
	var ref co.Ref
	for _, step := range program.Steps {
		if step.Create != nil {
			ref = step.Create.Ref
			break
		}
	}
	if ref.Name == "" {
		t.Fatal("no create")
	}
	for ownership, want := range map[co.Ownership]string{
		co.Unknown: "let the cluster's API answer its reads, then repeat apply, which observes it again",
		co.Foreign: "destroy and apply again",
	} {
		evidence := driver.Evidence{Version: EvidenceVersion, Request: block.RequestDigest, Evidence: co.Evidence{Receipts: []co.Receipt{}, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}, Checks: []co.CheckResult{},
			Observations: []co.ObjectObservation{{Ref: ref, Ownership: ownership}}}}
		raw, err := co.Canonical(evidence)
		if err != nil {
			t.Fatal(err)
		}
		unresolved, ok := New(networkRunner{}, addons.Registry{}).Unresolved(reconciliation.Apply, block, raw, nil)
		if !ok || unresolved.Remedy != want || !strings.Contains(unresolved.Reason, ref.Kind+"/"+ref.Name) {
			t.Fatalf("%s object: unresolved = %+v, %v; want the remedy %q", ownership, unresolved, ok, want)
		}
	}
}
