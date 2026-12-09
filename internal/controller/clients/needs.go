package clients

import (
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (c Capability) NeedClasses() []reconciliation.NeedClass {
	return append([]reconciliation.NeedClass{
		{Kinds: []string{Kind}, Target: "ArtifactServer", Provision: infrastructureservices.ManagedServiceFamily, Fields: []string{"spec.mirror.artifacts.serverRef"}},
		{Kinds: []string{Kind}, Target: "ArtifactServer", Provision: infrastructureservices.MirrorFillFamily, Fields: []string{"spec.mirror.artifacts.serverRef"}},
	}, c.prerequisiteNeeds...)
}
