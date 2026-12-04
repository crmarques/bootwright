package lifecycle

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

type runningAddon struct{ keptNodeAddon }

func (a runningAddon) Contract() capability.Contract {
	contract := a.keptNodeAddon.Contract()
	contract.EntryPower = capability.EntryRunning
	return contract
}

// OD15: a restoring apply whose re-added step needs its kept nodes running
// refuses lifecycle.start-power inside that step's attempt when a node does
// not start; repeating the apply continues it, starts the node and runs the
// step.
func TestARefusedStartIsContinuedByRepeatingTheApply(t *testing.T) {
	t.Parallel()
	cluster := keptClusterHarness(t, false, "")
	h := cluster.h
	h.service.capabilities.(keptResolver)[CapabilityBinding{Kind: "OpenShiftAddon", Implementation: "addon-v1"}] = runningAddon{keptNodeAddon{cluster.addon}}
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	var mutex sync.Mutex
	var started []string
	refuse := true
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(_ context.Context, _ Execution, proof BlockEvidence, on bool) error {
			mutex.Lock()
			defer mutex.Unlock()
			if !on {
				return nil
			}
			if refuse {
				return errors.New("management controller unreachable")
			}
			started = append(started, proof.Object)
			return nil
		}
	})
	cluster.addon.applies = nil
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if firstCode(err) != startPowerRefused.Code || len(cluster.addon.applies) != 0 {
		t.Fatalf("the restore with a node that does not start returned %v and applied %v", diagnostics.Of(err), cluster.addon.applies)
	}
	refuse = false
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the continued apply: %+v", diagnostics.Of(err))
	}
	if !slices.Equal(cluster.addon.applies, []string{"addon"}) || !slices.Equal(slices.Sorted(slices.Values(started)), []string{"node-1", "node-2"}) {
		t.Fatalf("the continuation applied %v after starting %v", cluster.addon.applies, started)
	}
}
