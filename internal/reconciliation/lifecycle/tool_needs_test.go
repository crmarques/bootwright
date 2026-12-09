package lifecycle

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type declaredToolLookup struct{ *testCapability }

func (declaredToolLookup) ClientTools(reconciliation.Block) []string {
	return []string{installer.Kind}
}

type undeclaredToolLookup struct {
	*testCapability
	refused error
}

func (c *undeclaredToolLookup) Apply(ctx context.Context, execution Execution) (Result, error) {
	if _, err := execution.LocateTool(ctx, installer); err != nil {
		c.refused = err
		return Result{}, err
	}
	return c.testCapability.Apply(ctx, execution)
}

func TestAnUndeclaredClientLookupRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifacts")
	capability := &undeclaredToolLookup{testCapability: h.capability}
	h.reconfigure(func(config *TestConfig) {
		config.Capabilities = testResolver{capability: capability}
	})
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err == nil || len(h.capability.applies) != 0 {
		t.Fatalf("apply returned %v, recorded host effects %v", diagnostics.Of(err), h.capability.applies)
	}
	if code := firstCode(capability.refused); code != "plan.capability-defect" {
		t.Fatalf("tool lookup refused with %s, want plan.capability-defect", code)
	}
}
