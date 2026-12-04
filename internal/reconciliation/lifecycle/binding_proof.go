package lifecycle

import (
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// bindingProver is the optional half of a capability whose bound material must
// be proved before registration. It reads only the material the invocation just
// bound or rebound, so a refusal leaves no operation, reservation or binding.
type bindingProver interface {
	ProveBinding(ctx context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error
}

// proveBindings proves a fresh apply's blocks and every block presenting a
// rebound Secret before any attempt; a refused rebind releases what it issued.
func (s Service) proveBindings(ctx context.Context, name string, decided operationPlan, material stepMaterial) error {
	var proved []string
	if decided.fresh && decided.verb == reconciliation.Apply {
		for _, block := range decided.plan.Blocks {
			if err := s.prove(ctx, name, block, material); err != nil {
				return err
			}
			proved = append(proved, block.ID)
		}
	}
	if len(decided.rebound) == 0 {
		return nil
	}
	targets, err := s.rebindTargets(decided)
	if err != nil {
		return err
	}
	for _, block := range targets {
		if slices.Contains(proved, block.ID) || !s.presentsRebound(block, decided.rebinds) {
			continue
		}
		proved = append(proved, block.ID)
		if err := s.prove(ctx, name, block, material); err != nil {
			if !decided.fresh {
				err = beside(err, s.releaseIssued(recordingContext(ctx), name, decided.rebound))
			}
			return err
		}
	}
	return nil
}

func (s Service) prove(ctx context.Context, name string, block reconciliation.Block, material stepMaterial) error {
	capability, found := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !found {
		return nil
	}
	if prover, ok := capability.(bindingProver); ok {
		lent, err := material.lendBound(block, ConsumeBindingProof)
		if err != nil {
			return err
		}
		defer clear(lent)
		return prover.ProveBinding(ctx, name, block, lent)
	}
	return nil
}

func (s Service) presentsRebound(block reconciliation.Block, rebinds []string) bool {
	capability, found := s.capabilities.Resolve(block.Kind, block.Implementation)
	referencer, names := capability.(SecretReferencer)
	if !found || !names {
		return false
	}
	references, err := referencer.SecretReferences(block)
	return err == nil && slices.ContainsFunc(rebinds, func(secret string) bool { return slices.Contains(references, secret) })
}
