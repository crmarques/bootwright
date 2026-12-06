package ceph

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, Faces: []capability.Face{capability.Relax}, RetirementNeed: reconciliation.NeedHostReleased, CarriesRemovalPreparation: true, KeptHosts: keptTeardown(), EntryPower: capability.EntryRunning,
		Preparation: "its manager retirement records the managers it stopped before it powers their hosts off, which no later read can prove (specs/state-reconciliation.md#operation-records)"}
}

func (ImageCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Service, Faces: []capability.Face{capability.RecordProves}, EntryPower: capability.EntryRunning,
		NoMaterialRule: "a registry credential has no rule but the registry's login, which the step itself performs (specs/secrets.md#bound-material-proof)"}
}

func (ConsumerCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetirementNeed: reconciliation.NeedHostReleased, KeptHosts: keptTeardown(), EntryPower: capability.EntryRunning}
}

func (HostCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RunsOnHost, RetirementNeed: reconciliation.NeedHostReleased, CarriesRemovalPreparation: true,
		KeptHosts: capability.Identity{Implementation: KeptHostImplementation, ContentDigest: KeptHostContentDigest()}, EntryPower: capability.EntryRunning,
		Preparation: "its removal from a retained host records its receipt before it powers the host off, which no later read can prove (specs/state-reconciliation.md#operation-records)"}
}

func (PhysicalRetirementCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RunsOnHost, Faces: []capability.Face{capability.Relax, capability.RecordProves}, EntryPower: capability.EntryRunning,
		RecordsNoUnknownEvidence: "its observations read only the policy and receipts it recorded, and a record they cannot read is their failure (specs/ceph.md#devices-and-destructive-ownership)"}
}

func (SMBCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetirementNeed: reconciliation.NeedHostReleased, KeptHosts: keptTeardown(), EntryPower: capability.EntryRunning,
		NoMaterialRule: "the host access Secrets are proved by the Ceph host steps, and an SMB credential has no rule but the native service's own reading (specs/secrets.md#bound-material-proof)"}
}

func (SignOnCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetirementNeed: reconciliation.NeedHostReleased, KeptHosts: keptTeardown(), EntryPower: capability.EntryRunning}
}

func (ReplicationCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetirementNeed: reconciliation.NeedHostReleased, KeptHosts: keptTeardown(), EntryPower: capability.EntryRunning,
		NoMaterialRule: "the host access Secrets of both clusters are proved by their Ceph host steps (specs/secrets.md#bound-material-proof)"}
}

func keptTeardown() capability.Identity {
	return capability.Identity{Implementation: KeptImplementation, ContentDigest: KeptContentDigest()}
}
