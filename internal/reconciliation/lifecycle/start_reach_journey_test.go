package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strconv"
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

// OD55: a restoring apply's re-added step whose apply column needs its kept
// nodes on holds them through the power session: each node found off is
// started once, after its intent is durable, before the step's effect, and
// put back off after it, leaving no intent.
func TestARestoredRunningStepStartsItsKeptNodesAndReturnsThemOff(t *testing.T) {
	t.Parallel()
	cluster := keptClusterHarness(t, false, "")
	h := cluster.h
	h.service.capabilities.(keptResolver)[CapabilityBinding{Kind: "OpenShiftAddon", Implementation: "addon-v1"}] = runningAddon{keptNodeAddon{cluster.addon}}
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	var mutex sync.Mutex
	var driven []string
	var intents int
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(ctx context.Context, _ Execution, proof BlockEvidence, on bool) error {
			recorded, err := storeOf(h).ReadPowerIntents(ctx)
			if err != nil {
				return err
			}
			mutex.Lock()
			defer mutex.Unlock()
			direction := "off:"
			if on {
				direction = "on:"
				intents = max(intents, len(recorded.Intents))
			}
			driven = append(driven, direction+proof.Object+":applied="+strconv.Itoa(len(cluster.addon.applies)))
			cluster.machine.mutex.Lock()
			cluster.machine.on[proof.Object] = on
			cluster.machine.mutex.Unlock()
			return nil
		}
	})
	cluster.addon.applies = nil
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the restore: %+v", diagnostics.Of(err))
	}
	slices.Sort(driven)
	want := []string{"off:node-1:applied=1", "off:node-2:applied=1", "on:node-1:applied=0", "on:node-2:applied=0"}
	recorded, err := storeOf(h).ReadPowerIntents(context.Background())
	if !slices.Equal(cluster.addon.applies, []string{"addon"}) || !slices.Equal(driven, want) || intents == 0 || err != nil || len(recorded.Intents) != 0 {
		t.Fatalf("applied %v, drove %v (want %v), intents at a start %d, left %v (%v)", cluster.addon.applies, driven, want, intents, recorded.Intents, err)
	}
}
