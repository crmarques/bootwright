package lifecycle

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestProveInverseRefusesAMovedUnreadFact(t *testing.T) {
	t.Parallel()
	unread := func(h *harness, _ *retiringTestCapability) { h.capability.unread = map[string]bool{"storage": true} }
	reads := func(h *harness, _ *retiringTestCapability) { h.capability.unread = nil }
	for name, test := range map[string]struct {
		freeze, move func(*harness, *retiringTestCapability)
		frozen       string
	}{
		"a check that now reads nothing":    {freeze: nil, move: unread, frozen: "reads its target"},
		"a check that now reads its target": {freeze: unread, move: reads, frozen: "does not read its target"},
	} {
		t.Run(name, func(t *testing.T) {
			h, registered := movedRemoval(t, reconciliation.OutcomeUnknown, test.freeze, test.move)
			plan := currentPlan(t, h)
			if inverse := blockOf(&plan, "storage").Inverse; (inverse != nil && inverse.Unread) != (test.freeze != nil) {
				t.Fatalf("the frozen storage inverse = %+v", inverse)
			}
			requireMovedBeforeAnyEffect(t, h, registered, "storage", "destroy.inverse-moved")
			_, err := destroy(h)
			if message := diagnostics.Of(err)[0].Message; !strings.Contains(message, test.frozen) {
				t.Fatalf("refusal = %q, want what the plan froze: %s", message, test.frozen)
			}
		})
	}
}
