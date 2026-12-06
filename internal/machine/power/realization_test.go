package power

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type realizationReader struct {
	current, applied []lifecycle.BlockEvidence
	asked            []string
}

func (r *realizationReader) MachinePowerEvidence(context.Context, string, string) ([]lifecycle.BlockEvidence, error) {
	r.asked = append(r.asked, "current")
	return r.current, nil
}

func (r *realizationReader) AppliedEvidence(context.Context, string, string, string) ([]lifecycle.BlockEvidence, error) {
	r.asked = append(r.asked, "applied")
	return r.applied, nil
}

func TestARealizationIsTheBlockTheBoundImplementationsClaimAndNoOther(t *testing.T) {
	t.Parallel()
	block := func(implementation string, verb reconciliation.Verb, state reconciliation.BlockState) lifecycle.BlockEvidence {
		return lifecycle.BlockEvidence{Kind: "Machine", Object: "node", Implementation: implementation, Verb: verb, State: state}
	}
	realizes := func(implementation string) bool { return implementation == "realizer" }
	removed := machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockDone}
	for name, test := range map[string]struct {
		reader *realizationReader
		want   machine.OwnershipState
		found  bool
		asked  []string
	}{
		"the current plan's block wins over a later block": {&realizationReader{current: []lifecycle.BlockEvidence{
			block("other", reconciliation.Apply, reconciliation.BlockFailed), block("realizer", reconciliation.Apply, reconciliation.BlockDone),
		}}, machine.OwnershipState{Verb: "apply", State: "done"}, true, []string{"current"}},
		"the least settled deleting realizer wins": {&realizationReader{current: []lifecycle.BlockEvidence{
			block("realizer", reconciliation.Apply, reconciliation.BlockDone), block("realizer", reconciliation.Apply, reconciliation.BlockFailed),
		}}, machine.OwnershipState{Verb: "apply", State: "failed"}, true, []string{"current"}},
		"mixed removal and realization prove no current power authority": {&realizationReader{current: []lifecycle.BlockEvidence{
			block("realizer", reconciliation.Destroy, reconciliation.BlockDone), block("realizer", reconciliation.Apply, reconciliation.BlockDone),
		}}, machine.OwnershipState{Verb: "destroy", State: "unknown", MixedOwnership: true}, true, []string{"current"}},
		"a block the replaced destroy removed":        {&realizationReader{applied: []lifecycle.BlockEvidence{block("realizer", reconciliation.Apply, reconciliation.BlockDone)}}, removed, true, []string{"current", "applied"}},
		"an apply that never completed":               {&realizationReader{applied: []lifecycle.BlockEvidence{block("realizer", reconciliation.Apply, reconciliation.BlockFailed)}}, machine.OwnershipState{}, false, []string{"current", "applied"}},
		"only a block no bound implementation claims": {&realizationReader{current: []lifecycle.BlockEvidence{block("other", reconciliation.Apply, reconciliation.BlockDone)}}, machine.OwnershipState{}, false, []string{"current", "applied"}},
	} {
		t.Run(name, func(t *testing.T) {
			state, found, err := NewEvidenceRealization(test.reader, realizes).Realization(context.Background(), "lab", "node")
			if err != nil || found != test.found || state != test.want || !slices.Equal(test.reader.asked, test.asked) {
				t.Fatalf("realization = %+v, %t (%v) after %v", state, found, err, test.reader.asked)
			}
		})
	}
}

type failingRealization struct {
	realizationReader
	failing string
	err     error
}

func (r *failingRealization) MachinePowerEvidence(ctx context.Context, contextName, name string) ([]lifecycle.BlockEvidence, error) {
	if r.failing == "current" {
		return nil, r.err
	}
	return r.realizationReader.MachinePowerEvidence(ctx, contextName, name)
}

func (r *failingRealization) AppliedEvidence(ctx context.Context, contextName, kind, name string) ([]lifecycle.BlockEvidence, error) {
	if r.failing == "applied" {
		return nil, r.err
	}
	return r.realizationReader.AppliedEvidence(ctx, contextName, kind, name)
}

// A realization that cannot be read from either evidence refuses with that
// error rather than reading as no realization.
func TestARealizationThatCannotBeReadRefuses(t *testing.T) {
	t.Parallel()
	unreadable := errors.New("evidence unreadable")
	for _, failing := range []string{"current", "applied"} {
		reader := &failingRealization{failing: failing, err: unreadable}
		state, found, err := NewEvidenceRealization(reader, func(string) bool { return true }).Realization(context.Background(), "lab", "node")
		if !errors.Is(err, unreadable) || found || state != (machine.OwnershipState{}) {
			t.Errorf("%s evidence failing = %+v, %t (%v)", failing, state, found, err)
		}
	}
}

func TestMixedRealizationCannotReachTheController(t *testing.T) {
	for _, carried := range []bool{false, true} {
		for _, state := range []reconciliation.BlockState{reconciliation.BlockPending, reconciliation.BlockRunning, reconciliation.BlockFailed} {
			done := lifecycle.BlockEvidence{Implementation: "realizer", Verb: reconciliation.Destroy, State: reconciliation.BlockDone, CarriedRemoval: carried}
			removing := lifecycle.BlockEvidence{Implementation: "realizer", Verb: reconciliation.Destroy, State: state}
			for _, records := range [][]lifecycle.BlockEvidence{{done, removing}, {removing, done}} {
				reader := NewEvidenceRealization(&realizationReader{current: records}, func(string) bool { return true })
				_, ready, removed, err := reachable(func(name string) (machine.OwnershipState, bool, error) {
					return reader.Realization(t.Context(), "lab", name)
				}, "sample")
				if ready || removed || err != nil {
					t.Fatalf("mixed realization (%v, %t) reached the controller or claimed absence: %t, %t, %v", state, carried, ready, removed, err)
				}
			}
		}
	}
}
