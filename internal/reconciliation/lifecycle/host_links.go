package lifecycle

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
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
