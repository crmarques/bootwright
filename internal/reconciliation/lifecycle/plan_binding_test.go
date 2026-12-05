package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type preparingCapability struct {
	*testCapability
	machine string
}

func (c preparingCapability) Facts(reconciliation.Block) (Facts, error) {
	return Facts{OnKept: RefusedWhileKept(NoKeptRemoval)}.Of(Prepares, c.machine), nil
}

func TestTheDestroyQuestionNamesTheMachineAConsumingPreparationAffects(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		machine string
		want    []string
	}{
		"a consuming step that prepares a Machine": {"rhel-01", []string{"rhel-01"}},
		"a consuming step bound to no Machine":     {"", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("install")})
			h.capability.consumes = map[string][]string{"install": dataLoss()}
			if tc.machine != "" {
				h.reconfigure(func(c *TestConfig) {
					c.Capabilities = testResolver{capability: preparingCapability{testCapability: h.capability, machine: tc.machine}}
				})
			}
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, Authorizations: dataLoss()}); err != nil {
				t.Fatalf("%+v", diagnostics.Of(err))
			}
			if len(h.confirmer.questions) != 1 {
				t.Fatalf("asked %+v", h.confirmer.questions)
			}
			asked := h.confirmer.questions[0]
			if asked.Kind != confirm.Destroy || asked.Plan == nil || asked.Plan.Consuming != 1 || !slices.Equal(asked.Plan.Machines, tc.want) {
				t.Fatalf("the destroy question binds %+v, want 1 consuming step on Machines %v", asked.Plan, tc.want)
			}
		})
	}
}

func TestTheDestroyQuestionOfAnAbandoningRunIsAttended(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{Relaxations: abandoning("enrollment")}}); err != nil {
		t.Fatal(err)
	}
	if len(h.confirmer.questions) != 1 || h.confirmer.questions[0].Plan == nil || !h.confirmer.questions[0].Plan.Attended {
		t.Fatalf("the abandoning destroy asked %+v, want an attended plan", h.confirmer.questions)
	}
}
