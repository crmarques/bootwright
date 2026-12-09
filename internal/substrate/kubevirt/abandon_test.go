package kubevirt

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestAKubeVirtMachineOffersOnlyItsOwnAbandonmentAndLeavesItsObjects(t *testing.T) {
	t.Parallel()
	block := machineBlock(t)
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
	for _, refused := range [][2]string{{lifecycle.EraseRetain, block.Object}, {lifecycle.Abandon, "other"}} {
		if _, err := capability.Relax(context.Background(), block, refused[0], refused[1]); err == nil {
			t.Fatalf("%s of Machine/%s was offered", refused[0], refused[1])
		}
	}
}

// A VirtualMachine on a cluster of this context goes with that cluster's
// removal, so it is never left in place.
func TestAKubeVirtMachineOnAContextHostClusterOffersNoAbandonment(t *testing.T) {
	t.Parallel()
	request := machineRequest(t)
	request.HostCluster, request.KubeconfigRef = "host", ""
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	block := machineBlock(t)
	block.Request = canonical
	if loci := (MachineCapability{}).Loci(block); len(loci) != 0 {
		t.Fatalf("a guest of a context host cluster offers %+v", loci)
	}
	if _, err := (MachineCapability{}).Relax(context.Background(), block, lifecycle.Abandon, block.Object); err == nil {
		t.Fatal("a guest of a context host cluster was abandoned")
	}
}
