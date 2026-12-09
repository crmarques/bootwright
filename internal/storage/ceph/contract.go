package ceph

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (c Capability) Contract() capability.Contract {
	contract := capability.Contract{Role: capability.Cluster, Faces: []capability.Face{capability.Relax, capability.SecretUpdate}, RetirementNeed: reconciliation.NeedHostReleased, CarriesRemovalPreparation: true, KeptHosts: keptTeardown(), EntryPower: capability.EntryRunning,
		Preparation: "its manager retirement records the managers it stopped before it powers their hosts off, which no later read can prove (specs/state-reconciliation.md#operation-records)"}
	contract.Outputs = coreContractOutputs(c.kind)
	switch c.kind {
	case api.CephFilesystem:
		contract.Convergible = []capability.Convergible{
			{Fields: []string{"filesystem.activeCount", "filesystem.standbyCountWanted", "filesystem.standbyReplay"},
				Reason: "the filesystem has the recorded identity and pools (specs/ceph-resources.md#cephfilesystem)"},
			{Fields: []string{"filesystem.groups[].mode", "filesystem.groups[].uid", "filesystem.groups[].gid", "filesystem.groups[].pool", "filesystem.groups[].sizeBytes"},
				Reason: "the group belongs to this filesystem operation (specs/ceph-resources.md#cephfilesystem)"},
		}
	case api.CephSubvolume:
		contract.Convergible = []capability.Convergible{
			{Fields: []string{"subvolume.mode"}, Reason: "an owned creation attempt has not recorded the path yet and only the mode differs (specs/ceph-resources.md#cephsubvolume)"},
		}
	}
	return contract
}

func (ImageCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Service, Faces: []capability.Face{capability.RecordProves}, EntryPower: capability.EntryRunning,
		NoMaterialRule: "a registry credential has no rule but the registry's login, which the step itself performs (specs/secrets.md#bound-material-proof)"}
}

func (ConsumerCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetirementNeed: reconciliation.NeedHostReleased, KeptHosts: keptTeardown(), EntryPower: capability.EntryRunning,
		Outputs: []capability.Output{{Name: ConsumerOutput, Identity: capability.IdentityEvidence, Borrowable: true}}}
}

func coreContractOutputs(kind api.Kind) []capability.Output {
	const secrets = "cluster info --secrets"
	switch kind {
	case api.CephCluster:
		outputs := []capability.Output{{Name: DashboardOutput, Identity: capability.IdentityEvidence, Reveal: secrets}, {Name: MonitoringOutput, Identity: capability.IdentityEvidence, Reveal: secrets},
			{Name: AdminPasswordOutput, Identity: capability.IdentityEvidence, Reveal: secrets}, {Name: AdminPasswordOutput + "-update", Identity: capability.IdentityEvidence}}
		for _, login := range append(slices.Clone(credentialServiceTypes), GrafanaLogin) {
			outputs = append(outputs, capability.Output{Name: login + "-update", Identity: capability.IdentityEvidence})
		}
		return outputs
	case api.CephClient:
		return []capability.Output{{Name: ClientOutput, Identity: capability.IdentityEvidence, Reveal: "cluster keyring", RevealFlag: "client"}}
	case api.CephObjectUser:
		return []capability.Output{{Name: ObjectUserOutput, Identity: capability.IdentityEvidence, Reveal: "cluster info", RevealFlag: "object-user"}}
	}
	return nil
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
