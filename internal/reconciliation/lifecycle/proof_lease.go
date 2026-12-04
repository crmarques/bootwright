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

type leaseHold struct {
	consumer string
	lessors  map[string]bool
	kept     bool
}

func (c *scheduler) leasesFor(lessor, consumer, key string) bool {
	return slices.Contains(c.leases[lessor][consumer], key)
}

func (c *scheduler) leaseFree(block reconciliation.Block) bool {
	for _, key := range block.Exclusive {
		if hold, leased := c.leasedKeys[key]; leased && hold.consumer != block.ID && !c.leasesFor(block.ID, hold.consumer, key) {
			return false
		}
	}
	for consumer, keys := range c.leases[block.ID] {
		for _, key := range keys {
			if holder, busy := c.held[key]; busy && !c.leasesFor(holder, consumer, key) {
				return false
			}
			if hold, leased := c.leasedKeys[key]; leased && hold.consumer != consumer {
				return false
			}
		}
	}
	return true
}

func (c *scheduler) takeLease(block reconciliation.Block) {
	for key, hold := range c.leasedKeys {
		if hold.consumer == block.ID {
			delete(c.leasedKeys, key)
		}
	}
	if c.onlyObserved(block.ID) {
		return
	}
	for consumer, keys := range c.leases[block.ID] {
		for _, key := range keys {
			hold, leased := c.leasedKeys[key]
			if !leased {
				hold = &leaseHold{consumer: consumer, lessors: map[string]bool{}}
				c.leasedKeys[key] = hold
			}
			hold.lessors[block.ID] = true
		}
	}
}

func (c *scheduler) onlyObserved(block string) bool {
	return c.observed[block] && !c.worked[block]
}

func (c *scheduler) settleLease(finished step) {
	for key, hold := range c.leasedKeys {
		if !hold.lessors[finished.block] {
			continue
		}
		delete(hold.lessors, finished.block)
		if finished.state == reconciliation.BlockDone && !c.onlyObserved(finished.block) && c.leaseKept(hold.consumer) {
			hold.kept = true
		}
		if len(hold.lessors) == 0 && !hold.kept {
			delete(c.leasedKeys, key)
		}
	}
}

func (c *scheduler) leaseKept(consumer string) bool {
	index := slices.IndexFunc(c.plan.Blocks, func(block reconciliation.Block) bool { return block.ID == consumer })
	if index < 0 || !c.selection.Admits(c.plan.Blocks[index]) || c.states.Of(consumer) != reconciliation.BlockPending || c.worked[consumer] {
		return false
	}
	for _, dependency := range c.plan.Blocks[index].Dependencies {
		at := slices.IndexFunc(c.plan.Blocks, func(block reconciliation.Block) bool { return block.ID == dependency })
		switch {
		case at < 0:
			return false
		case c.states.Of(dependency) == reconciliation.BlockDone, c.running[dependency]:
		case c.states.Of(dependency) != reconciliation.BlockPending || c.worked[dependency] || !c.selection.Admits(c.plan.Blocks[at]):
			return false
		}
	}
	return true
}
