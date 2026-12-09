package hostfirewall

import (
	"slices"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type ListenerProofs struct{}

func (ListenerProofs) Planned(block reconciliation.Block, listener machine.ListenerRestriction) bool {
	if block.ID != FirewallBlockID(listener.Machine) || block.Object != listener.Machine ||
		block.Kind != installation.Kind || block.Implementation != FirewallImplementation {
		return false
	}
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil || request.Preparation || request.Identity.Object != listener.Machine || request.Identity.Block != block.ID {
		return false
	}
	return slices.ContainsFunc(request.Restrictions, func(restriction FirewallRestriction) bool {
		return restriction.Publisher == listener.Publisher && len(restriction.Ports) == 1 &&
			restriction.Ports[0] == (FirewallPort{Number: listener.Port, Transport: "tcp"}) && slices.Equal(restriction.Sources, listener.Sources)
	})
}

func (p ListenerProofs) Ready(proof lifecycle.BlockEvidence, listener machine.ListenerRestriction) bool {
	if proof.Operation == "" || proof.State != reconciliation.BlockDone || proof.Verb != reconciliation.Apply ||
		proof.CarriedRemoval || proof.Kind != installation.Kind || proof.Object != listener.Machine || proof.Implementation != FirewallImplementation ||
		!p.Planned(proof.Block, listener) {
		return false
	}
	return (Capability{}).ValidateEvidence(proof.Block, reconciliation.Apply, proof.Evidence) == nil
}
