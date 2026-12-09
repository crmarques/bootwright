package vsphere

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestAVSphereMachineOffersOnlyItsOwnAbandonmentAndLeavesItsObjects(t *testing.T) {
	t.Parallel()
	_, execution, _ := fixture(t)
	block := execution.Block
	capability := MachineCapability{}
	loci := capability.Loci(block)
	if len(loci) != 1 || loci[0].Machine != block.Object || loci[0].GuardsOthers || len(loci[0].Methods) != 1 || loci[0].Methods[0] != lifecycle.Abandon {
		t.Fatalf("loci = %+v", loci)
	}
	removal, err := capability.Relax(context.Background(), block, lifecycle.Abandon, block.Object)
	if err != nil || len(reconciliation.ConsumedBy(removal.Effects)) != 0 || len(removal.Effects) != 2 {
		t.Fatalf("abandonment = %+v, %v", removal, err)
	}
	for _, effect := range removal.Effects {
		provider := strings.HasPrefix(effect.Location, reconciliation.LocationProvider+"/")
		if provider != (effect.Disposition.Kind == reconciliation.DispositionRetained && effect.Disposition.Reason == reconciliation.RetainedAbandonment) || !provider && effect.Disposition.Kind != "" {
			t.Fatalf("an abandoned effect states the wrong disposition: %+v", effect)
		}
	}
	if _, err := capability.Relax(context.Background(), block, lifecycle.Abandon, "other"); err == nil {
		t.Fatal("the abandonment of another Machine was offered")
	}
}
