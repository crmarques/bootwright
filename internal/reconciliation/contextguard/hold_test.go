package contextguard

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func TestTheGuardVerdictsDoNotMove(t *testing.T) {
	t.Parallel()
	shapes := []*contexts.CurrentOperation{nil, {}}
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		for _, state := range []reconciliation.OperationState{reconciliation.OperationRunning, reconciliation.OperationPaused, reconciliation.OperationFailed, reconciliation.OperationUnknown, reconciliation.OperationDone} {
			shapes = append(shapes, &contexts.CurrentOperation{Operation: "op-1", Verb: string(verb), State: string(state)})
			if verb == reconciliation.Destroy {
				shapes = append(shapes, &contexts.CurrentOperation{Operation: "op-1", Verb: string(verb), State: string(state), Staged: true},
					&contexts.CurrentOperation{Operation: "op-1", Verb: string(verb), State: string(state), Staged: true, Releasing: true})
			}
		}
	}
	for _, operation := range []reconciliation.MutationOperation{reconciliation.MutationNone, reconciliation.MutationPending, reconciliation.MutationFailed, reconciliation.MutationUnknown, reconciliation.MutationApplied} {
		for _, ownership := range []reconciliation.MutationOwnership{reconciliation.OwnershipNone, reconciliation.OwnershipRetained} {
			data, err := reconciliation.Evidence{Operation: operation, Ownership: ownership}.Bytes()
			if err != nil {
				continue
			}
			alone, err := (Guard{}).Check(context.Background(), data, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, current := range shapes {
				got, err := (Guard{}).Check(context.Background(), data, current)
				if err != nil || got.Update != alone.Update || got.Dispose != alone.Dispose || got.Applied != alone.Applied || got.Current != current || got.Hold == "" {
					t.Fatalf("%s/%s over %+v = %+v (%v), evidence alone %+v", operation, ownership, current, got, err, alone)
				}
			}
		}
	}
	owed, _ := reconciliation.Evidence{Operation: reconciliation.MutationPending, Ownership: reconciliation.OwnershipRetained}.Bytes()
	for _, row := range []struct {
		current *contexts.CurrentOperation
		want    string
	}{
		{nil, contexts.HoldUnregistered},
		{&contexts.CurrentOperation{Verb: "apply", State: "running"}, contexts.HoldInterrupted},
		{&contexts.CurrentOperation{Verb: "destroy", State: "paused"}, contexts.HoldInterrupted},
		{&contexts.CurrentOperation{Verb: "apply", State: "failed"}, contexts.HoldFailed},
		{&contexts.CurrentOperation{Verb: "apply", State: "unknown"}, contexts.HoldUnknown},
		{&contexts.CurrentOperation{Verb: "apply", State: "done"}, contexts.HoldFinalizationOwed},
		{&contexts.CurrentOperation{Verb: "destroy", State: "done"}, contexts.HoldFinalizationOwed},
	} {
		if got, _ := (Guard{}).Check(context.Background(), owed, row.current); got.Hold != row.want {
			t.Errorf("%+v holds %q, want %q", row.current, got.Hold, row.want)
		}
	}
	applied, _ := reconciliation.EvidenceFor(reconciliation.Apply, reconciliation.OperationDone, false)
	data, _ := applied.Bytes()
	if got, _ := (Guard{}).Check(context.Background(), data, &contexts.CurrentOperation{Verb: "apply", State: "done"}); got.Hold != contexts.HoldOwnsObjects {
		t.Errorf("a finalized apply holds %q", got.Hold)
	}
	trimmed, _ := reconciliation.EvidenceFor(reconciliation.Destroy, reconciliation.OperationDone, true)
	data, _ = trimmed.Bytes()
	for releasing, want := range map[bool]string{true: contexts.HoldStagedReleasing, false: contexts.HoldOwnsObjects} {
		if got, _ := (Guard{}).Check(context.Background(), data, &contexts.CurrentOperation{Verb: "destroy", State: "done", Staged: true, Releasing: releasing}); got.Hold != want {
			t.Errorf("a done staged destroy releasing=%v holds %q, want %q", releasing, got.Hold, want)
		}
	}
}
