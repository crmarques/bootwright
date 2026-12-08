package instance

import (
	"context"
	"testing"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func removalEvidence(t *testing.T, digest string, postcondition bool, removed ...co.Ref) []byte {
	return encoded(t, Evidence{Version: EvidenceVersion, Request: digest, Postcondition: postcondition, Retired: true, Removed: removed,
		Evidence: co.Evidence{Receipts: []co.Receipt{}, Observations: []co.ObjectObservation{}, Checks: []co.CheckResult{}, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}}})
}

// An instance whose cluster's nodes a staged destroy keeps running derives the
// online mode, names its kept contract, and removes its objects through the
// adapter's destroy operation over the receipts its apply recorded; only a
// removal read that finds every receipt gone completes it, so a lost reply
// resolves by not-found. A removal that also takes the nodes still runs nothing.
func TestAnAddonOnRunningKeptNodesDerivesOnlineAndRemovesByUID(t *testing.T) {
	request := fixtureRequest(t)
	execution := fixtureExecution(t, request)
	applied := fixtureEvidence(t, request, execution.Block.RequestDigest)
	execution.PreviousEvidence = encoded(t, applied)
	refs := []co.Ref{}
	for _, receipt := range applied.Receipts {
		refs = append(refs, receipt.Ref)
	}
	runner := &scriptedRunner{}
	capability := New(runner, fixtureRegistry(t), nil)
	facts, err := capability.Facts(execution.Block)
	if err != nil || !facts.KeptOnline || capability.Contract().KeptHosts.Implementation != OnlineRemovalImplementation || capability.Contract().RetiresOffline == "" {
		t.Fatalf("facts %+v and contract %+v do not remove the instance while its nodes run", facts, capability.Contract())
	}
	var _ lifecycle.KeptHostRemoval = capability
	execution.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node"}}
	runner.result = lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: removalEvidence(t, execution.Block.RequestDigest, true, refs...)}
	result, err := capability.Destroy(context.Background(), execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || len(runner.calls) != 1 || runner.calls[0].Operation != "destroy" {
		t.Fatalf("an online removal = %+v %v over %d runs", result, err, len(runner.calls))
	}
	if err := capability.ValidateEvidence(execution.Block, reconciliation.Destroy, result.Evidence); err != nil {
		t.Fatal(err)
	}
	runner.result = lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: removalEvidence(t, execution.Block.RequestDigest, false, refs[0])}
	if result, err := capability.Destroy(context.Background(), execution); err == nil || result.Outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("a removal that left a receipt present = %+v %v", result, err)
	}
	runner.result = lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: removalEvidence(t, execution.Block.RequestDigest, true, refs...)}
	observed, err := capability.ObserveRemoval(context.Background(), execution)
	last := runner.calls[len(runner.calls)-1]
	if err != nil || observed.Effect != reconciliation.EffectCompleted || last.Operation != "observe" || last.MaterialValues["removal"] != "true" {
		t.Fatalf("the removal read = %+v %v as %s %q", observed, err, last.Operation, last.MaterialValues["removal"])
	}
	before := len(runner.calls)
	execution.Block.Inverse = nil
	if result, err := capability.Destroy(context.Background(), execution); err != nil || result.Outcome != reconciliation.OutcomeUnchanged || len(runner.calls) != before {
		t.Fatalf("a removal with the cluster's nodes = %+v %v and ran the adapter", result, err)
	}
}

func TestTheOnlineRemovalKeptContractIsItsOwn(t *testing.T) {
	kept := Capability{}.Contract().KeptHosts
	if kept != (capability.Identity{Implementation: OnlineRemovalImplementation, ContentDigest: OnlineRemovalContentDigest()}) || kept.ContentDigest == ContentDigest() {
		t.Fatalf("the kept contract %+v is not the online removal's own", kept)
	}
}
