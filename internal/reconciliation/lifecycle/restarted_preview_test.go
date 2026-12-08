package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// OD55: a destroy's preview names what its power session does: a Machine an
// on row needs is started and stopped again, one a staged destroy keeps
// running is started and kept on, and a continuation also stops the Machines
// of the open intents it adopts, except an abandoned one's, which it closes.
func TestTheDestroyPreviewWordsEachSessionStartTruthfully(t *testing.T) {
	t.Parallel()
	step := func(id string, machines ...string) reconciliation.Block {
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Inverse: &reconciliation.Inverse{}}}
		for _, machine := range machines {
			block.Inverse.Hosts = append(block.Inverse.Hosts, reconciliation.HostNeed{Machine: machine, Power: reconciliation.PowerOn})
		}
		return block
	}
	abandoned := step("enrollment")
	abandoned.Relaxation, abandoned.Object = Abandon, "gone"
	decided := operationPlan{
		verb: reconciliation.Destroy, fresh: false,
		plan:      reconciliation.Plan{Verb: reconciliation.Destroy, Blocks: []reconciliation.Block{step("firewall", "node-a"), step("addon", "kept-1"), abandoned}},
		operation: operationstore.Operation{Stage: &operationstore.Stage{KeptPower: []operationstore.KeptPower{{Block: "kept-1", Machine: "kept-1", Power: operationstore.PoweredOn}}}},
		intents:   []string{"gone", "left-on", "node-a"},
	}
	again, keeps := Service{}.serving(command{}).restartedMachines(decided)
	if !slices.Equal(again, []string{"node-a", "left-on"}) || !slices.Equal(keeps, []string{"kept-1"}) {
		t.Fatalf("starts and stops again %v, starts and keeps on %v", again, keeps)
	}
}

// OD55: the preview of a continued restoring apply lists the kept Machines its
// unfinished steps start and stop again, as the fresh restore's did.
func TestAContinuedRestoreListsTheKeptMachinesItStarts(t *testing.T) {
	t.Parallel()
	cluster := keptClusterHarness(t, false, "")
	h := cluster.h
	h.service.capabilities.(keptResolver)[CapabilityBinding{Kind: "OpenShiftAddon", Implementation: "addon-v1"}] = runningAddon{keptNodeAddon{cluster.addon}}
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	h.reconfigure(func(c *TestConfig) {
		c.Options.DriveMachine = func(_ context.Context, _ Execution, _ BlockEvidence, on bool) error {
			if on {
				return errors.New("management controller unreachable")
			}
			return nil
		}
	})
	fresh, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Apply})
	if err != nil || len(fresh.PowersOn) == 0 {
		t.Fatalf("the fresh restore preview starts %v (%+v)", fresh.PowersOn, diagnostics.Of(err))
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); firstCode(err) != startPowerRefused.Code {
		t.Fatalf("the restore with a node that does not start returned %+v", diagnostics.Of(err))
	}
	continued, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Apply})
	if err != nil || !continued.Continuation || !slices.Equal(continued.PowersOn, fresh.PowersOn) {
		t.Fatalf("the continued restore preview starts %v, want %v (%+v)", continued.PowersOn, fresh.PowersOn, diagnostics.Of(err))
	}
}
