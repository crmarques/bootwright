package agentinstall

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (MediaCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, EntryPower: capability.EntryOff}
}

func (InstallCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, EntryPower: capability.EntryOff,
		Preparation: "its apply records that it boots its nodes from the image before any node is handed it, which the work area alone cannot prove (specs/state-reconciliation.md#operation-records)",
		Outputs: []capability.Output{{Name: KubeconfigOutput, Identity: capability.IdentityMaterial, Borrowable: true, Reveal: "cluster kubeconfig"},
			{Name: ConsolePasswordOutput, Identity: capability.IdentityEvidence, Reveal: "cluster info --secrets"},
			{Name: AdminPasswordOutput, Identity: capability.IdentityEvidence, Reveal: "cluster info --secrets"}, {Name: AdminPasswordOutput + "-update", Identity: capability.IdentityEvidence}}}
}
