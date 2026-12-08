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

// Online removal of an instance is parked until its review: it no longer
// derives the online mode and refuses on kept hosts, while the destroy
// operation it would run still removes its objects only by their recorded
// uids, and a removal that also takes the nodes still runs nothing.
func TestAnAddonOnRunningKeptNodesIsParkedAndItsRemovalStaysByUID(t *testing.T) {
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
	if err != nil || facts.KeptOnline || capability.Contract().KeptHosts.Implementation != OnlineRemovalImplementation || capability.Contract().RetiresOffline == "" {
		t.Fatalf("facts %+v and contract %+v derive the parked online removal", facts, capability.Contract())
	}
	records := lifecycle.RemovalRecords{State: reconciliation.BlockDone, Completed: true, Previous: execution.PreviousEvidence}
	if answer := capability.KeptHostsRefusal(execution.Block, records, lifecycle.HostsKept); answer.Verdict != lifecycle.KeptRefused || answer.Reason != "online removal of an add-on instance stays parked until its review" {
		t.Fatalf("the parked online removal answered %+v", answer)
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
