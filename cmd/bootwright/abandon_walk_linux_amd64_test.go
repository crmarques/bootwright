package main

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A cluster block whose apply ended unknown is resolved by a destroy that
// abandons the provided tiebreaker through the removal's own check, which
// reads the abandonment the destroy plan froze: no tiebreaker run happens.
func TestAPartlyAbandonedCephClusterResolvesWithoutObservingTheTiebreaker(t *testing.T) {
	t.Parallel()
	const input, cluster, tiebreaker = "physical-tiebreaker-signon", "ceph-cluster-ceph-shape", "ceph-dc3-arbiter"
	walkSkip(t, input)
	engine := walkOf(t, input)
	ctx := context.Background()
	engine.runner.fault = func(request lifecycle.RunRequest) (lifecycle.RunResult, error, bool) {
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnknown}, nil, request.Operation == "apply" && request.Block == cluster
	}
	planned, err := engine.service.Plan(ctx, lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Apply})
	if err != nil {
		t.Fatalf("the apply preview refuses: %+v", diagnostics.Of(err))
	}
	request := lifecycle.ApplyRequest{ContextName: engine.name, SkipConfirmation: true, Unattended: true, Authorizations: planned.Authorizations}
	_, err = engine.service.Apply(ctx, request)
	for attempts := 0; attempts < 4 && engine.provideSecrets(err); attempts++ {
		_, err = engine.service.Apply(ctx, request)
	}
	if err == nil {
		t.Fatal("the apply whose cluster block ended unknown completed")
	}
	engine.runner.known()
	engine.runner.drained()
	command := lifecycle.Command{Relaxations: map[string]string{tiebreaker: lifecycle.Abandon}}
	removal, err := engine.service.Plan(ctx, lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Destroy, Command: command})
	if err != nil {
		t.Fatalf("the abandoning destroy preview refuses: %+v", diagnostics.Of(err))
	}
	engine.stopMachines(removal.PowerOff)
	operator := engine.attended(confirm.Func(func(context.Context, confirm.Question) error { return nil }))
	_, err = operator.Destroy(ctx, lifecycle.DestroyRequest{ContextName: engine.name, SkipConfirmation: true, Authorizations: removal.Authorizations, Command: command})
	log := engine.runner.drained()
	resolved := false
	for _, entry := range log {
		if entry.sent == nil || entry.sent.Block != cluster {
			continue
		}
		if entry.sent.MaterialValues["retirement"] == "tiebreaker" {
			t.Fatalf("the destroy ran the abandoned tiebreaker's %s (%v)", entry.sent.Operation, refusalCodes(err))
		}
		resolved = resolved || entry.sent.Operation == lifecycle.ObserveOperation
	}
	if !resolved {
		t.Fatalf("the destroy never read the unknown cluster block: %+v", diagnostics.Of(err))
	}
}
