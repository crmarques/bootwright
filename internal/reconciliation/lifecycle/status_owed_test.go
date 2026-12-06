package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func interruptedRegistration(t *testing.T) *harness {
	h := newHarness(t, "alpha")
	h.workspace.evidence = evidenceBytes(t, reconciliation.Apply, reconciliation.OperationRunning)
	h.workspace.reservations = append(h.workspace.reservations, infrastructureservices.HostReservation{Context: testContextName, Kind: "listener", Service: "alpha", Keys: []string{"tcp:8443"}})
	return h
}

func TestStatusNamesAnOwedFinalization(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, row := range []struct {
		name     string
		verb     reconciliation.Verb
		complete func(*testing.T, *harness)
	}{
		{"apply", reconciliation.Apply, func(t *testing.T, h *harness) { completeApply(t, h) }},
		{"destroy", reconciliation.Destroy, completeRemoval},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			h := newPlannedHarness(t, chainedDefinitions())
			row.complete(t, h)
			settled, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || settled.Lifecycle.Finalization != "" {
				t.Fatalf("a finalized %s reads %+v (%v)", row.verb, settled.Lifecycle, err)
			}
			h.workspace.evidence = evidenceBytes(t, row.verb, reconciliation.OperationRunning)
			owed, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil {
				t.Fatal(err)
			}
			step := "bootwright " + string(row.verb) + " --context " + testContextName
			if owed.Lifecycle.Finalization != "owed" || !slices.Equal(owed.NextSteps, []string{step}) {
				t.Fatalf("an owed %s finalization reads %q with steps %q", row.verb, owed.Lifecycle.Finalization, owed.NextSteps)
			}
			calls := len(h.capability.calls)
			var finished *OperationResult
			if row.verb == reconciliation.Apply {
				finished, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
			} else {
				finished, err = h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
			}
			if err != nil || finished.Receipt.State != "done" || len(h.capability.calls) != calls {
				t.Fatalf("the own verb over an owed finalization = %+v (%v), %d effects", finished, err, len(h.capability.calls)-calls)
			}
			after, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || after.Lifecycle.Finalization != "" || len(after.NextSteps) != 0 && after.Lifecycle.Verb != "destroy" || after.Lifecycle.Verb == "destroy" && after.Lifecycle.Next != "apply" {
				t.Fatalf("after the finalization status reads %q with steps %q (%v)", after.Lifecycle.Finalization, after.NextSteps, err)
			}
		})
	}
}

func TestStatusNamesAnInterruptedRegistration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := interruptedRegistration(t)
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	if status.Registration == nil || *status.Registration != (RegistrationSummary{State: "interrupted", Reservations: 1}) {
		t.Fatalf("registration = %+v", status.Registration)
	}
	if !slices.Contains(status.NextSteps, "bootwright destroy --context "+testContextName) {
		t.Fatalf("steps = %q", status.NextSteps)
	}
	h.workspace.transacting = true
	if live, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || live.Registration == nil || live.Registration.State != "registering" {
		t.Fatalf("a registration another process holds = %+v (%v)", live.Registration, err)
	}
	h.workspace.transacting = false
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	released, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || released.Registration != nil || slices.Contains(released.NextSteps, "bootwright destroy --context "+testContextName) {
		t.Fatalf("after the release status reads %+v with steps %q (%v)", released.Registration, released.NextSteps, err)
	}
}
