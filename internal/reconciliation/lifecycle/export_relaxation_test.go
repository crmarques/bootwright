package lifecycle

import (
	"context"
	"errors"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (p plannedCapability) Unregistered(ctx context.Context, block reconciliation.Block) (Removal, bool, error) {
	unregisterer, ok := p.Capability.(RemovalUnregisterer)
	if !ok {
		return Removal{}, false, nil
	}
	return unregisterer.Unregistered(ctx, block)
}

func (p plannedCapability) Loci(block reconciliation.Block) []Locus {
	loci, ok := p.Capability.(RemovalLoci)
	if !ok {
		return nil
	}
	return loci.Loci(block)
}

func (p plannedCapability) AbandonHost(block reconciliation.Block) (string, bool, error) {
	hosted, ok := p.Capability.(HostedAbandonment)
	if !ok {
		return "", false, nil
	}
	return hosted.AbandonHost(block)
}

func (p plannedCapability) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (Removal, error) {
	loci, ok := p.Capability.(RemovalLoci)
	if !ok {
		return Removal{}, errors.New("the journey capability relaxes no removal")
	}
	return loci.Relax(ctx, block, method, machine)
}
