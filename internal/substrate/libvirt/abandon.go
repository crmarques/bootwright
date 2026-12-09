package libvirt

import (
	"context"
	"fmt"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (MachineCapability) Loci(block reconciliation.Block) []lifecycle.Locus {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil || request.Placement.Local() || request.Placement.Machine == "" {
		return nil
	}
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.Abandon}}}
}

func (MachineCapability) AbandonHost(block reconciliation.Block) (string, bool, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil || request.Placement.Local() || request.Placement.Machine == "" {
		return "", err == nil, err
	}
	return request.Placement.Machine, true, nil
}

func (c MachineCapability) Relax(_ context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, fmt.Errorf("the libvirt Machine %s offers no %s relaxation for Machine/%s", block.Object, method, machine)
	}
	return lifecycle.Removal{Reads: true, Description: "leave the libvirt domain of " + block.Object + ", its disks and virtual BMC on the lost provider host in place, contacting nothing",
		Impacts: []string{"abandon-virtual-machine " + block.Object},
		Effects: []reconciliation.LocatedEffect{
			reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.RootOf(block.Object), "the virtual machine "+block.Object+" and its disks"),
			reconciliation.RetainedEffect(reconciliation.EffectConfiguration, request.Placement.Location(), "the libvirt domain, disk directory and virtual BMC of "+block.Object, reconciliation.RetainedAbandonment),
		}}, nil
}

func (HostCapability) Loci(block reconciliation.Block) []lifecycle.Locus {
	request, err := DecodeHostRequest(block.Request)
	if err != nil || request.Placement.Local() || request.Placement.Machine == "" {
		return nil
	}
	return []lifecycle.Locus{{Machine: request.Placement.Machine, Methods: []string{lifecycle.Abandon}, Whole: true}}
}

func (c HostCapability) Relax(_ context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, fmt.Errorf("the libvirt provider %s offers no %s relaxation for Machine/%s", block.Object, method, machine)
	}
	effects := []reconciliation.LocatedEffect{reconciliation.RetainedEffect(reconciliation.EffectConfiguration, request.Placement.Location(), "the libvirt networks, bridges and media pool of "+block.Object, reconciliation.RetainedAbandonment)}
	for _, effect := range hostEffects(request) {
		if effect.Disposition.Kind == reconciliation.DispositionRetained {
			effects = append(effects, effect)
		}
	}
	return lifecycle.Removal{Reads: true, Description: "leave the libvirt networks, bridges and media pool of " + block.Object + " on the lost Machine/" + machine + " in place, contacting nothing",
		Impacts: []string{"abandon-provider-host " + block.Object},
		Effects: effects,
	}, nil
}
