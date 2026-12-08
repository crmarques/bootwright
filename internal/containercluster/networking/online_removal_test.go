package networking

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheNetworkBlockReportsNodeStateRetainedOnOnlineRemoval(t *testing.T) {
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
	retained, removed := []string{}, 0
	for _, effect := range removal.Effects {
		switch effect.Disposition.Kind {
		case reconciliation.DispositionRetained:
			if effect.Class != reconciliation.EffectHostSetting || effect.Disposition.Reason != reconciliation.RetainedSetOnly {
				t.Fatalf("node state is retained as %+v", effect)
			}
			retained = append(retained, effect.Object)
		case reconciliation.DispositionRemoved:
			removed++
		}
	}
	if len(retained) == 0 || !strings.Contains(retained[0], "node interface configuration policy") || removed == 0 || !removal.Reads {
		t.Fatalf("an online network removal retains %v and removes %d objects", retained, removed)
	}
	var _ lifecycle.KeptHostRemoval = capability
}
