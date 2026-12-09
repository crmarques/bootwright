package kubevirt

import (
	"context"
	"fmt"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (MachineCapability) Loci(block reconciliation.Block) []lifecycle.Locus {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil || request.HostCluster != "" {
		return nil
	}
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.Abandon}}}
}

func (c MachineCapability) Relax(_ context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, fmt.Errorf("the KubeVirt Machine %s offers no %s relaxation for Machine/%s", block.Object, method, machine)
	}
	return lifecycle.Removal{Reads: true, Description: "leave the VirtualMachine " + request.Name + " of " + block.Object + " and its data volumes in " + request.Namespace + " in place, contacting nothing",
		Impacts: []string{"abandon-virtual-machine " + request.Name},
		Effects: []reconciliation.LocatedEffect{
			reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.RootOf(block.Object), "the virtual machine "+block.Object+" and its disks"),
			reconciliation.RetainedEffect(reconciliation.EffectConfiguration, reconciliation.LocationProvider+"/"+request.Provider, "the VirtualMachine and data volumes of "+block.Object+" in "+request.Namespace, reconciliation.RetainedAbandonment),
		}}, nil
}
