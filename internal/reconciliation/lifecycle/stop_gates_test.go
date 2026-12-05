package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func managedGateHarness(t *testing.T) (*harness, *powerMachine) {
	t.Helper()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	m := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Quiescent}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: m, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	completeApply(t, h)
	return h, m
}

func gateReadings(m *powerMachine) int {
	return len(slices.DeleteFunc(slices.Clone(m.readings), func(probe Probe) bool { return probe.Admission }))
}

func TestADestroyOverADestroyStopsEveryManagedTargetAtItsGate(t *testing.T) {
	t.Parallel()
	for name, first := range map[string]Result{"a replacement of a failed destroy": {Outcome: reconciliation.OutcomeFailed}, "a continuation re-proving its done gate": {Outcome: reconciliation.OutcomeUnknown}} {
		t.Run(name, func(t *testing.T) {
			h, m := managedGateHarness(t)
			m.outcomes = []Result{first}
			if err := destroyWith(h); err == nil {
				t.Fatal("destroy should have been interrupted")
			}
			interrupted, _ := durableOperation(t, h)
			if state := blockState(t, h, "gate-managed"); state != reconciliation.BlockDone {
				t.Fatalf("the first destroy left its managed stop step %q", state)
			}
			m.observations = []Observation{{Effect: reconciliation.EffectNoEffect}}
			m.state = Live
			var events []string
			h.reconfigure(func(c *TestConfig) {
				c.Options.DriveMachine = func(_ context.Context, _ Execution, proof BlockEvidence, on bool) error {
					if on {
						t.Error("the stop step started a Machine")
					}
					events = append(events, "stop:"+proof.Object)
					m.state = Quiescent
					return nil
				}
			})
			removed := len(m.destroys)
			if err := destroyWith(h); err != nil {
				t.Fatalf("the second destroy = %+v", diagnostics.Of(err))
			}
			if !slices.Equal(events, []string{"stop:node-a"}) || len(m.destroys) != removed+1 {
				t.Fatalf("the second destroy stopped %v and removed %v", events, m.destroys[removed:])
			}
			if first.Outcome == reconciliation.OutcomeUnknown {
				if finished, _ := durableOperation(t, h); finished.ID != interrupted.ID {
					t.Fatalf("the continuation registered %s over %s", finished.ID, interrupted.ID)
				}
			}
		})
	}
}

func TestAGateSettledByTheEntryProofReadsNoPower(t *testing.T) {
	t.Parallel()
	h, m := managedGateHarness(t)
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(context.Context, Execution, BlockEvidence, bool) error {
			t.Error("a gate the entry proof settled drove a Machine")
			return nil
		}
	})
	if err := destroyWith(h); err != nil {
		t.Fatalf("the destroy = %+v", diagnostics.Of(err))
	}
	if read := gateReadings(m); read != 0 {
		t.Fatalf("the stop step the entry proof settled read power %d times", read)
	}
}

// A stop step starts its attempt behind the declared retry boundary, which
// holds only an apply's block: records that would hold an apply's retry
// leave a destroy's stop step free to start its next attempt.
func TestAStopStepOfADestroyStartsPastTheDeclaredRetryBoundary(t *testing.T) {
	t.Parallel()
	h, m := managedGateHarness(t)
	m.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if err := destroyWith(h); err == nil {
		t.Fatal("destroy should have failed")
	}
	m.state = Live
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(context.Context, Execution, BlockEvidence, bool) error {
			return errors.New("the BMC refused the power request")
		}
	})
	if err := destroyWith(h); err == nil {
		t.Fatal("destroy should have failed at its stop step")
	}
	if state := blockState(t, h, "gate-managed"); state != reconciliation.BlockFailed {
		t.Fatalf("the failed stop left its step %q", state)
	}
	ctx := context.Background()
	store := storeOf(h)
	operation, _ := durableOperation(t, h)
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		t.Fatal(err)
	}
	gate := plan.Blocks[slices.IndexFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.ID == "gate-managed" })]
	if !reconciliation.IsStopGate(gate.BlockDefinition) || operation.Verb != reconciliation.Destroy {
		t.Fatalf("the step %s of a %s operation is not a destroy's stop step", gate.ID, operation.Verb)
	}
	resolution, err := store.StartResolution(ctx, operation.ID, gate.ID, 1, h.service.ranUnder(gate), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteResolution(ctx, operation.ID, gate.ID, 1, resolution, reconciliation.OutcomeFailed, reconciliation.EffectUnknown, reconciliation.BlockFailed, nil, nil); err != nil {
		t.Fatal(err)
	}
	asApply := operation
	asApply.Verb = reconciliation.Apply
	if !retryUnobserved(ctx, store, asApply, gate.ID) {
		t.Fatal("the planted records would not hold an apply's retry")
	}
	number, err := h.service.startAttempt(ctx, invocation{store: store, operation: operation}, gate)
	if err != nil || number != 2 {
		t.Fatalf("the stop step's next attempt = %d, %v", number, err)
	}
}
