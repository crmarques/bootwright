package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type proofLease map[string][]string

func (s Service) proofLeases(plan reconciliation.Plan) map[string]proofLease {
	if plan.Verb != reconciliation.Apply || s.capabilities == nil {
		return nil
	}
	leases := map[string]proofLease{}
	for _, block := range plan.Blocks {
		capability, found := s.capabilities.Resolve(block.Kind, block.Implementation)
		lessor, ok := capability.(ProofLessor)
		if !found || !ok || !lessor.LeasesProof(block) {
			continue
		}
		lease, leased := proofLease{}, []string{}
		for _, consumer := range plan.Blocks {
			if !slices.Contains(consumer.Dependencies, block.ID) {
				continue
			}
			for _, key := range consumer.Exclusive {
				if !slices.Contains(leased, key) {
					leased = append(leased, key)
					lease[consumer.ID] = append(lease[consumer.ID], key)
				}
			}
		}
		if len(lease) != 0 {
			leases[block.ID] = lease
		}
	}
	return leases
}

func (l proofLease) keys() []string {
	var keys []string
	for _, consumer := range l {
		keys = append(keys, consumer...)
	}
	return keys
}
