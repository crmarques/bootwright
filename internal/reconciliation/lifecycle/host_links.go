package lifecycle

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// ownHost is the Machine a block realizes, claims or prepares, read from its Facts alone.
func (s Service) ownHost(block reconciliation.Block) (HostLink, bool) {
	facts, _ := s.factsOf(block)
	for _, link := range facts.Hosts {
		if link.Relation.Own() {
			return link, true
		}
	}
	return HostLink{}, false
}

func (s Service) stepOf(block reconciliation.Block, machine string) bool {
	link, own := s.ownHost(block)
	return own && link.Machine == machine
}

func (s Service) realizes(block reconciliation.Block) bool {
	link, own := s.ownHost(block)
	return own && link.Relation == Realizes
}

func (s Service) isStep(block reconciliation.Block) bool {
	_, own := s.ownHost(block)
	return own
}

var ownRelations = map[capability.Role]HostRelation{capability.RealizesMachine: Realizes, capability.ClaimsMachine: Claims, capability.PreparesHost: Prepares}

func (s Service) misLinked(block reconciliation.Block) error {
	role := contractOf(s.capabilityOf(block)).Role
	if !capability.KnownRole(role) {
		return nil
	}
	facts, _ := s.factsOf(block)
	var own []HostLink
	for _, link := range facts.Hosts {
		if link.Relation.Own() {
			own = append(own, link)
		}
	}
	want, links := ownRelations[role]
	if links && len(own) == 1 && own[0] == (HostLink{Machine: block.Object, Relation: want}) || !links && len(own) == 0 {
		return nil
	}
	return engineWiringMissing.Fail("the "+block.Kind+" binding "+block.Implementation+" links block "+block.ID+" to a Machine other than its "+string(role)+" role gives", "")
}
