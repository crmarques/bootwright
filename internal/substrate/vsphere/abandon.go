package vsphere

import (
	"context"
	"fmt"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (MachineCapability) Loci(block reconciliation.Block) []lifecycle.Locus {
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.Abandon}}}
}

func (c MachineCapability) Relax(_ context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, fmt.Errorf("the vSphere Machine %s offers no %s relaxation for Machine/%s", block.Object, method, machine)
	}
	return lifecycle.Removal{Reads: true, Description: "leave the vSphere VM " + r.Name + " of " + block.Object + ", its VMDKs and staged media in place, contacting nothing",
		Impacts: []string{"abandon-virtual-machine " + r.Name},
		Effects: []reconciliation.LocatedEffect{
			reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.RootOf(block.Object), "the vSphere VM "+r.Name+" and its recorded VMDKs"),
			reconciliation.RetainedEffect(reconciliation.EffectRegenerable, reconciliation.LocationProvider+"/"+r.Provider, "the installer ISO staged for "+r.Name, reconciliation.RetainedAbandonment),
		}}, nil
}
