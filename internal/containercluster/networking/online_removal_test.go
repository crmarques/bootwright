package networking

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheNetworkBlockRevertsEachNodeBeforeItDeletesItsPolicy(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	capability := Capability{}
	facts, err := capability.Facts(reconciliation.Block{})
	if err != nil || !facts.KeptOnline || facts.OnKept.Mode != reconciliation.OnKeptRecords {
		t.Fatalf("the network block facts %+v do not run its removal while its cluster runs", facts)
	}
	removal, err := capability.KeptHostsRemoval(t.Context(), reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: data}})
	if err != nil {
		t.Fatal(err)
	}
	reverted := 0
	for _, effect := range removal.Effects {
		if effect.Disposition.Kind == reconciliation.DispositionRetained {
			t.Fatalf("an online network removal still retains %+v", effect)
		}
		if effect.Class == reconciliation.EffectHostSetting && strings.Contains(effect.Object, "applied on node ") {
			reverted++
		}
	}
	if reverted == 0 || !removal.Reads || !strings.HasPrefix(removal.Impacts[0], "revert NodeNetworkConfigurationPolicy ") || !strings.Contains(removal.Impacts[0], " on node ") {
		t.Fatalf("an online network removal reverts %d nodes with impacts %v", reverted, removal.Impacts)
	}
	var _ lifecycle.KeptHostRemoval = capability
}

func TestEachNodePolicyFreezesItsNmstateRevert(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	program, err := request.Objects()
	if err != nil {
		t.Fatal(err)
	}
	policies := 0
	for _, step := range program.Steps {
		if step.Create != nil && step.Create.Kind == "NodeNetworkConfigurationPolicy" {
			policies++
		}
	}
	if policies == 0 || len(program.Reverts) != policies {
		t.Fatalf("%d policies freeze %d reverts", policies, len(program.Reverts))
	}
	for _, revert := range program.Reverts {
		target := revert.Enacted[0]
		if revert.Path != "spec.desiredState" || !strings.Contains(string(revert.Value), `"state":"absent"`) || strings.Contains(string(revert.Value), `"state":"present"`) ||
			target.Kind != "NodeNetworkConfigurationEnactment" || target.Name != strings.TrimPrefix(target.Subject, "node ")+"."+revert.Object.Name || target.Generation != "status.policyGeneration" {
			t.Fatalf("the revert of %s is %s waiting on %+v", revert.Object.Name, revert.Value, target)
		}
	}
}
