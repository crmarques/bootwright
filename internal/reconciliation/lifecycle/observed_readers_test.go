package lifecycle

import (
	"context"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// removalRecordingBlocks completes a removal of the chain, then rewrites its
// operation record to stored and every block record to blocks.
func removalRecordingBlocks(t *testing.T, stored reconciliation.OperationState, blocks reconciliation.BlockState) *harness {
	t.Helper()
	h := newPlannedHarness(t, chainedDefinitions())
	completeApply(t, h)
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	removal := currentOperation(t, h)
	rewriteState(t, h, path.Join(removal, "operation.json"), string(stored))
	for _, block := range []string{"alpha", "bravo", "charlie"} {
		rewriteState(t, h, path.Join(removal, "blocks", block, "state.json"), string(blocks))
	}
	return h
}

// The remedy of a refusal over a removal is the transition the rule takes
// over the state its block records give: a removal stored failed whose blocks
// read unknown is resolved and continued, so a take-back would only repeat
// that continuation, and a crashed removal stored running whose blocks all
// failed is replaced.
func TestARefusalOverARemovalOffersTheTakeBackItsBlockRecordsAdmit(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		stored    reconciliation.OperationState
		blocks    reconciliation.BlockState
		kind      transitionKind
		takesBack bool
	}{
		"failed beside unknown blocks": {reconciliation.OperationFailed, reconciliation.BlockUnknown, transitionResolve, false},
		"running beside failed blocks": {reconciliation.OperationRunning, reconciliation.BlockFailed, transitionReplaceRemoval, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h := removalRecordingBlocks(t, test.stored, test.blocks)
			err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
				store := h.service.store(view)
				index, err := store.Index(ctx)
				if err != nil {
					return err
				}
				read, err := h.service.serving(command{}).decider(nil).readStanding(ctx, view, store, reconciliation.Destroy, index.Current)
				if err != nil {
					return err
				}
				if got := classify(reconciliation.Destroy, read.held); got != test.kind {
					t.Fatalf("the destroy classifies %q, want %q", got, test.kind)
				}
				proof := h.service.proveExecution(ctx, view, read.operation, read.frozen, read.states)
				remedy := otherBuildRemediation(view, read.operation, proof.takesBack)
				offers := strings.Contains(remedy, "bootwright destroy --context "+testContextName)
				if proof.takesBack != test.takesBack || offers != test.takesBack {
					t.Fatalf("the removal stored %s beside %s blocks offers the take-back %t: %q", test.stored, test.blocks, offers, remedy)
				}
				if unbound := h.service.serving(command{}).unboundExit(view, read.operation, proof.takesBack); strings.Contains(unbound, "take back") != test.takesBack {
					t.Fatalf("the unbound exit of the removal stored %s reads %q", test.stored, unbound)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A failed removal holding an unknown step beside a lost step record is
// continued by the rule, which the lost record refuses; no removal replaces
// it, so the refusal and status name the one-context abandon.
func contradictedRemoval(t *testing.T, h *harness) (string, string) {
	t.Helper()
	failedChainedRemoval(t, h)
	removal := currentOperation(t, h)
	if _, states := durableOperation(t, h); states["bravo"] != reconciliation.BlockFailed || states["charlie"] != reconciliation.BlockDone {
		t.Fatalf("the removal left %v, want bravo failed beside charlie done", states)
	}
	rewriteState(t, h, path.Join(removal, "blocks", "bravo", "state.json"), string(reconciliation.BlockUnknown))
	lose(h, path.Join(removal, "blocks", "charlie", "state.json"))
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != engineRecordsContradict.Code || !strings.Contains(reported[0].Remediation, abandonContext) {
		t.Fatalf("destroy = %+v, want engine.records-contradict naming %s", reported, abandonContext)
	}
	return removal, reported[0].Remediation
}

func TestAnUncontinuableRemovalNamesTheContextsDeletion(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	_, remedy := contradictedRemoval(t, h)
	if !strings.Contains(remedy, "so the only exit is to delete the context") || strings.Contains(remedy, "--authorize") || strings.Contains(remedy, "--unregistered") {
		t.Fatalf("over steps that admit no relaxation the remedy reads %q, want deletion as the only exit", remedy)
	}
	for _, machine := range []string{"rhel-01", "bravo"} {
		_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: map[string]string{machine: Abandon}}})
		if code := firstCode(err); code != authorizeUnneeded.Code {
			t.Fatalf("destroy --authorize abandon=%s refused %s (%v), want %s: no relaxing replacement exists", machine, code, err, authorizeUnneeded.Code)
		}
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
	if err != nil || !slices.Contains(status.NextSteps, abandonContext) {
		t.Fatalf("status = %+v (%v), want its next step %s", status, err, abandonContext)
	}
}

func TestAnUncontinuableRemovalNamesTheReplacementsItsMachineStepsAdmit(t *testing.T) {
	t.Parallel()
	for name, request := range map[string]DestroyRequest{
		"abandon":      {Command: Command{Relaxations: map[string]string{"bravo": Abandon}}},
		"erase":        {Command: Command{Relaxations: map[string]string{"bravo": EraseRetain}}, Authorizations: []string{reconciliation.AuthorizationDataLoss}},
		"unregistered": {Command: Command{Unregistered: []string{"bravo"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newPlannedHarness(t, chainedDefinitions())
			modifier := &modifierCapability{testCapability: h.capability}
			h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: modifier} })
			removal, remedy := contradictedRemoval(t, h)
			for _, token := range []string{"--authorize abandon=bravo", "--authorize erase=bravo:metadataClear", "--authorize erase=bravo:retain", "--unregistered bravo"} {
				if !strings.Contains(remedy, token) {
					t.Fatalf("the remedy %q names no %s", remedy, token)
				}
			}
			if strings.Contains(remedy, "only exit") {
				t.Fatalf("the remedy %q calls the deletion the only exit beside a replacement", remedy)
			}
			h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
			request.ContextName, request.SkipConfirmation = testContextName, true
			if _, err := h.service.Destroy(context.Background(), request); err != nil {
				t.Fatalf("the named replacement refused: %v", err)
			}
			if current := readOperation(t, h, currentOperation(t, h)); current.ID == removal || current.Replaces != removal {
				t.Fatalf("the destroy registered %s replacing %q, want a replacement of %s", current.ID, current.Replaces, removal)
			}
		})
	}
}
