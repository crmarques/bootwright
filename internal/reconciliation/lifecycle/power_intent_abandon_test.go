package lifecycle

import (
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// OD55: an attended destroy that abandons a Machine closes the power intent an
// earlier command left open on it, in a fresh flow as in a continuation, so
// the next fresh flow does not refuse lifecycle.start-power on it.
func TestAFreshDestroyThatAbandonsAMachineClosesItsIntent(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	store := storeOf(h)
	if _, err := store.ReadPowerIntents(t.Context()); err != nil {
		t.Fatal(err)
	}
	left := operationstore.PowerIntent{Block: "enrollment", Found: operationstore.PowerFoundOff, Machine: "enrollment", Operation: "op-01010101010101010101010101010101", Step: "enrollment"}
	if err := store.PublishPowerIntents(t.Context(), operationstore.PowerIntents{Version: operationstore.PowerIntentsVersion, Intents: []operationstore.PowerIntent{left}}); err != nil {
		t.Fatal(err)
	}
	result, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}})
	if err != nil || result == nil || result.Receipt.State != "done" {
		t.Fatalf("the abandoning destroy = %+v, %+v", result, diagnostics.Of(err))
	}
	recorded, err := store.ReadPowerIntents(t.Context())
	if err != nil || len(recorded.Intents) != 0 {
		t.Fatalf("the abandoning destroy left the intents %+v (%v)", recorded.Intents, err)
	}
	if _, err := apply(h); firstCode(err) == startPowerRefused.Code {
		t.Fatalf("the next fresh apply refused the closed intent: %+v", diagnostics.Of(err))
	}
}
