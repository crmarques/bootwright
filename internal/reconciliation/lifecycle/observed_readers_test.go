package lifecycle

import (
	"context"
	"path"
	"strings"
	"testing"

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
