package driver

import (
	"encoding/json"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func previousReceipts(execution lifecycle.Execution, version string) ([]co.Receipt, error) {
	if len(execution.PreviousEvidence) == 0 {
		return nil, nil
	}
	evidence, err := DecodeEvidence(execution.PreviousEvidence, execution.Block.RequestDigest, version)
	return evidence.Receipts, err
}

func Destroyed(execution lifecycle.Execution, result lifecycle.RunResult, ran error, version string) (lifecycle.Result, error) {
	safe := SafeEvidence(result.Evidence, execution.Block.RequestDigest, version)
	if ran != nil {
		if e, err := DecodeEvidence(safe, execution.Block.RequestDigest, version); err == nil && e.Unenacted != nil {
			ran = unenacted(*e.Unenacted)
		}
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(ran), Evidence: safe}, ran
	}
	effect, err := removedEffect(execution, result.Evidence, version)
	if err != nil || effect != reconciliation.EffectCompleted || !result.Outcome.Settled() {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown, Evidence: safe}, clusterobjectsRemovalUnproved.Fail("the online removal did not prove absent every object its apply created", "")
	}
	return lifecycle.Result{Outcome: result.Outcome, Evidence: safe}, nil
}

func RemovalObserved(execution lifecycle.Execution, result lifecycle.RunResult, ran error, version string) (lifecycle.Observation, error) {
	safe := SafeEvidence(result.Evidence, execution.Block.RequestDigest, version)
	if ran != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: safe}, ran
	}
	effect, err := removedEffect(execution, result.Evidence, version)
	if err != nil {
		effect = reconciliation.EffectUnknown
	}
	return lifecycle.Observation{Effect: effect, Evidence: safe}, nil
}

func removedEffect(execution lifecycle.Execution, data json.RawMessage, version string) (reconciliation.EffectState, error) {
	receipts, err := previousReceipts(execution, version)
	if err != nil {
		return reconciliation.EffectUnknown, err
	}
	return Removed(data, receipts, execution.Block.RequestDigest, version)
}

func unenacted(u co.Unenacted) error {
	if u.Unmatched {
		return clusterobjectsRevertUnmatched.Fail(u.Subject+" no longer matches "+Label(u.Object)+": "+u.Reason,
			"if "+u.Subject+" left the cluster, the state "+Label(u.Object)+" applied there left with it: delete "+Label(u.Object)+" yourself, then repeat the destroy, which reads it absent and continues; if "+u.Subject+" is still in the cluster, give it back the labels the object selects, then repeat the destroy; or destroy the hosts with their cluster, which needs no revert")
	}
	return clusterobjectsRevertUnenacted.Fail(u.Subject+" did not enact the revert of "+Label(u.Object)+": "+u.Reason,
		"read the conditions of "+Label(u.Enactment)+", correct on "+u.Subject+" what its failure condition names, then repeat the destroy, which has "+u.Subject+" apply the revert again and deletes "+Label(u.Object)+" once it reports the revert enacted; or destroy the hosts with their cluster, which needs no revert")
}
