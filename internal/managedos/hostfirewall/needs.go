package hostfirewall

import (
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{installation.Kind}, Target: installation.Kind, Provision: installation.InstallFamily, Rule: "the Machine itself, whose installation its services' ports wait for"},
		{Kinds: []string{installation.Kind}, Target: "InfraProvider", Provision: substrate.HostFamily, Rule: "each provider whose managed bridge carries an address a direct grant opens"},
	}
}
