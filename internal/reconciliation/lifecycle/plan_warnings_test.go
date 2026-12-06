package lifecycle

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A capability's plan warnings are preview rows: a fresh plan shows them
// before confirmation, and the plan it freezes carries none of them.
func TestACapabilitysPlanWarningsAreShownAndNeverStored(t *testing.T) {
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{stagedDefinition("host", reconciliation.StageSubstrates)})
	row := diagnostics.Diagnostic{Severity: "warning", Code: "test.preview-row", Message: "a preview row only", Remediation: "read it"}
	h.capability.warnings = []diagnostics.Diagnostic{row}
	preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(preview.Warnings, func(d diagnostics.Diagnostic) bool { return reflect.DeepEqual(d, row) }) {
		t.Fatalf("the preview shows %+v", preview.Warnings)
	}
	frozen, err := json.Marshal(frozenPlan(t, h, completeApply(t, h)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(frozen), "preview row") || strings.Contains(string(frozen), "test.preview-row") {
		t.Fatalf("the frozen plan stored the preview row: %s", frozen)
	}
}
