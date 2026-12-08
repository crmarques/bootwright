package lifecycle_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// OD55: the session writes a Machine's power intent before it starts it, and
// returns every Machine it started off by the end of the destroy.
func TestThePowerIntentIsDurableBeforeTheSessionStartsAMachine(t *testing.T) {
	t.Parallel()
	var journey *lifecycle.CapabilityJourney
	var starts, unrecorded int
	journey, cluster, fleet := startingRetirementJourney(t, func(start bool) error {
		if start {
			starts++
			if len(journey.PowerIntents(t)) == 0 {
				unrecorded++
			}
		}
		return nil
	})
	result, err := journey.Service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || len(fleet.removed) != 2 {
		t.Fatalf("destroy = %s (%+v), removed %v; actions %v", result.Receipt.State, diagnostics.Of(err), fleet.removed, cluster.calls)
	}
	if starts == 0 || unrecorded != 0 || len(journey.PowerIntents(t)) != 0 {
		t.Fatalf("the session started %d Machines, %d with no durable intent, and left intents %v", starts, unrecorded, journey.PowerIntents(t))
	}
}

// OD55: a Machine the session started and could not return off keeps its
// intent, refuses lifecycle.power-left-on naming it and is listed by status;
// the next destroy adopts the intent and closes it once it proves the Machine
// off.
func TestAPutBackThatCannotStopLeavesItsIntentOpenAndTheNextDestroyClosesIt(t *testing.T) {
	t.Parallel()
	broken, refused, starts := true, 0, 0
	journey, cluster, fleet := startingRetirementJourney(t, func(start bool) error {
		if start {
			starts++
		}
		if !start && broken {
			refused++
			return unprovedStop.Fail("the stop has no answer", "")
		}
		return nil
	})
	destroy := lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}
	_, err := journey.Service.Destroy(context.Background(), destroy)
	if refused == 0 {
		t.Fatal("the planted stop refusal did not fire")
	}
	reported := diagnostics.Of(err)
	left := slices.IndexFunc(reported, func(d diagnostics.Diagnostic) bool { return d.Code == "lifecycle.power-left-on" })
	if left < 0 || !strings.Contains(reported[left].Message, "Machine/example-node-a") ||
		!strings.Contains(reported[left].Remediation, "bootwright machine stop --context lab --name example-node-a") || len(fleet.removed) != 0 {
		t.Fatalf("the unreturned Machines were not named: %+v (removed %v, actions %v)", reported, fleet.removed, cluster.calls)
	}
	// The fixture's hosts share one power state, so the session finds the
	// second already on and holds it with no intent of its own.
	if intents := journey.PowerIntents(t); !slices.Equal(intents, []string{"example-node-a"}) {
		t.Fatalf("open intents = %v", intents)
	}
	status, err := journey.Service.Status(context.Background(), lifecycle.StatusRequest{ContextName: lifecycle.JourneyContext})
	if err != nil || len(status.PowerIntents) != 1 || !slices.Contains(status.NextSteps, "bootwright machine stop --context lab --name example-node-a") {
		t.Fatalf("status = %+v, %+v (%v)", status.PowerIntents, status.NextSteps, err)
	}
	broken, started := false, starts
	if started == 0 {
		t.Fatal("the first destroy started no Machine, so the adoption proves nothing")
	}
	result, err := journey.Service.Destroy(context.Background(), destroy)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || len(fleet.removed) != 2 || len(journey.PowerIntents(t)) != 0 {
		t.Fatalf("the next destroy = %s (%+v), removed %v, intents %v", result.Receipt.State, diagnostics.Of(err), fleet.removed, journey.PowerIntents(t))
	}
	if starts != started {
		t.Fatalf("the destroy that adopted the open intent started its Machine again (%d starts, %d before)", starts, started)
	}
}
