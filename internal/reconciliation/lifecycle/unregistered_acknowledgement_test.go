package lifecycle

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// modifierCapability offers every relaxation a destroy modifier names for
// every step, so a token naming the Machine of a step the destroy removes is
// one the plan can freeze.
type modifierCapability struct {
	*testCapability
}

func (c *modifierCapability) RelaxesMachine(reconciliation.Block) bool { return true }

func (c *modifierCapability) Relax(ctx context.Context, block reconciliation.Block, method string) (Removal, error) {
	removal, err := c.testCapability.Removal(ctx, block)
	removal.Description = "remove " + block.Object + " relaxed to " + method
	return removal, err
}

func (c *modifierCapability) AbandonsMachine(reconciliation.Block) bool { return true }

func (c *modifierCapability) Abandon(_ context.Context, block reconciliation.Block) (Removal, error) {
	return Removal{Description: "leave " + block.Object + " in place", Impacts: []string{"abandon-" + block.Object}}, nil
}

func (c *modifierCapability) Unregistered(ctx context.Context, block reconciliation.Block) (Removal, bool, error) {
	removal, err := c.testCapability.Removal(ctx, block)
	removal.Description = "remove " + block.Object + " already unregistered"
	return removal, true, err
}

// An --unregistered name whose installation the destroy plan does not
// unregister refuses authorize.unneeded, through the preview and the destroy
// alike, also where the destroy removes nothing; a name the plan unregisters
// is admitted.
func TestAnUnregisteredNameTheDestroyDoesNotUnregisterRefusesOverNothingToRemove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, arrange := range map[string]func(*testing.T, *harness){
		"no operation": func(*testing.T, *harness) {},
		"a completed destroy": func(t *testing.T, h *harness) {
			completeApply(t, h)
			if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
		},
		"what an interrupted registration left": func(t *testing.T, h *harness) {
			h.workspace.evidence = evidenceBytes(t, reconciliation.Apply, reconciliation.OperationRunning)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for verb, run := range map[string]func(*harness) error{
				"preview": func(h *harness) error {
					_, err := h.service.Plan(ctx, PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Unregistered: []string{"charlie"}}})
					return err
				},
				"destroy": func(h *harness) error {
					_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, Command: Command{Unregistered: []string{"charlie"}}, SkipConfirmation: true})
					return err
				},
			} {
				h := newPlannedHarness(t, chainedDefinitions())
				h.reconfigure(func(c *TestConfig) {
					c.Capabilities = testResolver{capability: &modifierCapability{testCapability: h.capability}}
				})
				arrange(t, h)
				if err := run(h); firstCode(err) != authorizeUnneeded.Code {
					t.Errorf("the %s over %s naming --unregistered charlie returned %v, want %s", verb, name, err, authorizeUnneeded.Code)
				}
			}
		})
	}
	h := newPlannedHarness(t, chainedDefinitions())
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &modifierCapability{testCapability: h.capability}}
	})
	completeApply(t, h)
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, Command: Command{Unregistered: []string{"charlie"}}, SkipConfirmation: true}); err != nil {
		t.Fatalf("the destroy that unregisters charlie returned %v", err)
	}
	if block, _ := currentPlan(t, h).Block("charlie"); block.Relaxation != Unregistered {
		t.Fatalf("the destroy froze charlie's relaxation %q, want %q", block.Relaxation, Unregistered)
	}
}
