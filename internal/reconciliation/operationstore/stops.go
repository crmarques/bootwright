package operationstore

import (
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

var (
	// RecordsDamaged is the shared refusal for an invalid operation lineage.
	RecordsDamaged = diagnostics.Stop{Code: "engine.records-damaged", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "the context's operation records do not form the lineage or removal the operation needs", Remedy: "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine",
		Variable: true, Exits: []diagnostics.Exit{{Kind: diagnostics.ExitDeleteContext}}}
	operationsHistoryMoved = diagnostics.Stop{Code: "operations.history-moved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseConcurrency, Recovery: diagnostics.RecoveryWait,
		Meaning: "the operation index, invocation history or block cursor changed during a history read", Remedy: "retry after the active operation pauses or completes"}
	operationsRecordInvalid = diagnostics.Stop{Code: "operations.record-invalid", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "an operation record of the context, or the record this build was to write, carries trailing data, is over its bound or is not valid", Remedy: "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"}
	operationsDefect = diagnostics.Stop{Code: "operations.defect", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "the operation store was driven against a precondition its contract states, so the call recorded nothing", Remedy: "report the message as a defect"}
	operationsBound = diagnostics.Stop{Code: "operations.bound", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBound, Recovery: diagnostics.RecoveryChangeInput,
		Meaning: "a plan or record this build was to write exceeds its encoded size bound, so the call recorded nothing", Remedy: "declare fewer objects in the context, or split them across contexts, then repeat the command"}
	operationsRecordMissing = diagnostics.Stop{Code: "operations.record-missing", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "an operation the context names has no durable record to read", Remedy: "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"}
	operationsPlanMismatch = diagnostics.Stop{Code: "operations.plan-mismatch", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryAbandonContext,
		Meaning: "the frozen plan the context holds is not the plan its operation recorded", Remedy: "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"}
	operationsRecordUnsupported = diagnostics.Stop{Code: "operations.record-unsupported", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryRegisteringBuild,
		Meaning: "a record of the context is one this build cannot read: it fails closed decoding, is not canonical or carries another version", Remedy: "continue or remove the operation with the build that wrote the record, registered its operation or writes its version; when the record is at this build's version and names no other writer, continue or remove it with a later build if one added members this build does not know, and otherwise report the refusal and delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"}
	operationsPlanOtherBuild = diagnostics.Stop{Code: "operations.plan-other-build", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryRegisteringBuild,
		Meaning: "the frozen plan of an operation is not one this build could have produced", Remedy: "destroy the context with the build that registered the operation"}
	operationsRetentionFull = diagnostics.Stop{Code: "operations.retention-full", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBound, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "the context has retained the most operations or apply invocations it keeps, or its operation area cannot hold a new one, so none was registered", Remedy: "take back what the context owns with destroy, which frees no apply invocation, then delete the context and create it again"}
	operationsAreaReserved = diagnostics.Stop{Code: "operations.area-reserved", Level: diagnostics.LevelOperation, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBound, Recovery: diagnostics.RecoveryOtherVerb,
		Meaning: "the operation area keeps its remaining room for the removal of the apply, so it cannot hold another attempt", Remedy: "take back what the context owns with destroy, or delete the context and create it again"}
)

var stops = []diagnostics.Stop{operationsRecordInvalid, operationsDefect, operationsBound, operationsRecordMissing, operationsPlanMismatch, operationsRecordUnsupported, operationsPlanOtherBuild,
	operationsRetentionFull, operationsAreaReserved, operationsHistoryMoved, RecordsDamaged}

func Stops() []diagnostics.Stop { return slices.Clone(stops) }

func HistoryMoved() error { return operationsHistoryMoved.Fail("", "") }

// RecordUnreadable identifies an operation, plan or block record whose
// contents the current executable cannot read.
func RecordUnreadable(err error) bool {
	reported := diagnostics.Of(err)
	if len(reported) != 1 {
		return false
	}
	switch reported[0].Code {
	case operationsRecordInvalid.Code, operationsRecordMissing.Code, operationsPlanMismatch.Code,
		operationsRecordUnsupported.Code, operationsPlanOtherBuild.Code:
		return true
	default:
		return false
	}
}
