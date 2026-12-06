package cli

import (
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// revisionDamagedStatus is the status of an interrupted apply whose revision this
// build no longer compiles: the operation and its next steps read as before,
// the desired summaries hold only the revision, and the revision's damage
// names the removal and the build that registered the apply.
func revisionDamagedStatus() *lifecycle.StatusResult {
	result := liveStatus(false)
	result.MutationActive = false
	result.Desired = lifecycle.DesiredSummary{Revision: additiveRevision}
	result.Clusters, result.StorageClusters, result.Shared = []lifecycle.ClusterSummary{}, []lifecycle.ClusterSummary{}, []lifecycle.ServiceSummary{}
	result.Secrets = lifecycle.SecretSummary{}
	result.Lifecycle.Live = []lifecycle.LiveBlock{}
	result.NextSteps = []string{"bootwright apply --context lab", "bootwright destroy --context lab"}
	result.Damaged = []contexts.Damage{{
		Scope: contexts.RevisionDamage, Subject: additiveRevision, Code: "input.unknown-field",
		Message: "revision " + additiveRevision + " of context lab no longer compiles: field spec.retired is not part of this build's API",
		Exit: "take back what operation " + result.Lifecycle.Operation + " owns with bootwright destroy --context lab, which plans from its frozen plan, " +
			"or continue it with the build that registered it, " + result.Lifecycle.Executable,
	}}
	return result
}
