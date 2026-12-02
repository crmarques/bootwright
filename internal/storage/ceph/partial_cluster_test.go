package ceph

import (
	"context"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestPartialClusterIsItsOwnUnprovedStopWhoseExitsAreWaitThenTheWholeDestroy(t *testing.T) {
	err := adapterRefusals()["partial-cluster"]
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "ceph.partial-cluster" || reported[0].Certainty != diagnostics.CertaintyUnproved || reported[0].Recovery != diagnostics.RecoveryWait {
		t.Fatalf("partial-cluster = %+v", reported)
	}
	if lifecycle.AttemptOutcome(err) != reconciliation.OutcomeUnknown {
		t.Fatalf("a partial-cluster refusal records %s, want unknown", lifecycle.AttemptOutcome(err))
	}
	remedy := reported[0].Remediation
	wait, destroy := strings.Index(remedy, "wait until"), strings.Index(remedy, "bootwright destroy --context <context>, then apply")
	if wait < 0 || destroy < wait || strings.Contains(remedy, "--stage") || !strings.Contains(remedy, "if that apply refuses partial-cluster again, waiting cannot clear it") {
		t.Fatalf("partial-cluster remedy %q does not name waiting, then the whole destroy", remedy)
	}
	if refusal := keptAccessRefusal("the dashboard login", lifecycle.RemovalRecords{State: reconciliation.BlockUnknown}); refusal == "" {
		t.Fatal("a staged destroy that keeps the hosts admitted an unknown cluster step, which the remedy says it refuses")
	}
}

func TestTheWholeDestroyRetiresAPartialClusterWhoseApplyProvedNothing(t *testing.T) {
	e := retiredExecutions(t)[api.CephCluster]
	e.ApplyProved = nil
	runner := &recordingRunner{}
	result, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).Destroy(context.Background(), e)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || runner.calls != 0 {
		t.Fatalf("retiring a cluster whose apply proved nothing = %+v (%v), runner calls %d", result, err, runner.calls)
	}
}
