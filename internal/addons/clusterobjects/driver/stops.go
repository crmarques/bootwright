package driver

import (
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

var (
	clusterobjectsRuntimeUnavailable = diagnostics.Stop{Code: "clusterobjects.runtime-unavailable", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Confinement: diagnostics.ConfinementNone, Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the cluster object runtime or the custody of the cluster's produced input is not available, so no adapter ran", Remedy: "apply the controller and cluster stages first"}
	clusterobjectsIdentityUnavailable = diagnostics.Stop{Code: "clusterobjects.identity-unavailable", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "the apply that owns the cluster objects named no ownership identity, so no adapter ran", Remedy: "report the message as a defect"}
	clusterobjectsOperationUnsupported = diagnostics.Stop{Code: "clusterobjects.operation-unsupported", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "a cluster object run was asked for an operation other than apply, observe or destroy, so no adapter ran", Remedy: "report the message as a defect"}
	clusterobjectsPlacementUnbound = diagnostics.Stop{Code: "clusterobjects.placement-unbound", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the Secret a placement copies into the cluster is not bound to the operation, so no adapter ran", Remedy: "declare the Secret in the selected input so the apply binds it, or apply the export producer first"}
	clusterobjectsPlacementUnmapped = diagnostics.Stop{Code: "clusterobjects.placement-unmapped", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a Secret placement does not map exactly the parts of the Secret it copies, so no adapter ran", Remedy: "correct the package part mapping"}
	clusterobjectsEvidenceMismatch = diagnostics.Stop{Code: "clusterobjects.evidence-mismatch", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the evidence a cluster object adapter returned names another request or version", Remedy: "repeat the operation, which observes the objects again"}
	clusterobjectsRemovalUnproved = diagnostics.Stop{Code: "clusterobjects.removal-unproved", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "an online removal did not prove absent every object its apply created", Remedy: "repeat the destroy, which reads each receipted object again"}
	clusterobjectsRevertUnenacted = diagnostics.Stop{Code: "clusterobjects.revert-unenacted", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "a target reported a failure condition for the native revert an online removal applied, so the object was not deleted and the target keeps the state its tool left", Remedy: "read the failure condition of the enactment the message names, correct its cause on that target, then repeat the destroy, which has the target apply the revert again; or destroy the hosts with their cluster, which needs no revert"}
	clusterobjectsRevertUnmatched = diagnostics.Stop{Code: "clusterobjects.revert-unmatched", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the object an online removal reverts reports that no target matches it any more, because the target left the cluster or its labels moved, so the object was not deleted", Remedy: "if the target left the cluster, the state the object applied there left with it: delete the object yourself, then repeat the destroy, which reads it absent; otherwise give the target back the labels the object selects and repeat the destroy; or destroy the hosts with their cluster, which needs no revert"}
	clusterobjectsEvidenceUnsafe = diagnostics.Stop{Code: "clusterobjects.evidence-unsafe", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the evidence a cluster object adapter returned carries native values that may not be kept", Remedy: "repeat the operation, which observes the objects again"}
)

var stops = []diagnostics.Stop{clusterobjectsRuntimeUnavailable, clusterobjectsIdentityUnavailable, clusterobjectsOperationUnsupported,
	clusterobjectsPlacementUnbound, clusterobjectsPlacementUnmapped, clusterobjectsEvidenceMismatch, clusterobjectsEvidenceUnsafe, clusterobjectsRemovalUnproved, clusterobjectsRevertUnenacted, clusterobjectsRevertUnmatched}

func Stops() []diagnostics.Stop { return slices.Clone(stops) }
