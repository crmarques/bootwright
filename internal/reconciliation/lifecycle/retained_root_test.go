package lifecycle

import (
	"bytes"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type firewallOnHost struct{ *retiringTestCapability }

func (firewallOnHost) RetainedRootResidue(reconciliation.Block) string {
	return "the firewall services and openings Bootwright added"
}

type dataOnlyErase struct{ machineBinding }

func (dataOnlyErase) RetainsRoot(block reconciliation.Block) bool { return block.ID == "machine" }

const retainedRootRow = "Machine/rhel-01 keeps its root disk, so the firewall services and openings Bootwright added stay on it, although this destroy records them removed"

func retainedRootRows(warnings []diagnostics.Diagnostic) []string {
	var rows []string
	for _, warning := range warnings {
		if warning.Code == "destroy.retained-root-residue" {
			rows = append(rows, warning.Message)
		}
	}
	return rows
}

// The interim guard for C07-F01: a destroy whose host removal keeps the root
// names what the retired step leaves there before confirmation and in its
// run, and records nothing of it.
func TestADestroyThatKeepsAPhysicalRootNamesTheFirewallLeftOnIt(t *testing.T) {
	t.Parallel()
	h, c := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	h.service.capabilities = boundResolver{
		{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: firewallOnHost{c},
		{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        dataOnlyErase{machineBinding{c}},
	}
	completeApply(t, h)
	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if err != nil || !slices.Equal(retainedRootRows(preview.Warnings), []string{retainedRootRow}) {
		t.Fatalf("preview warnings = %+v (%v)", preview, err)
	}
	h.presenter.presented = nil
	result, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || h.confirmer.asked != 1 || len(h.presenter.presented) != 1 ||
		!slices.Equal(retainedRootRows(h.presenter.presented[0].Warnings), []string{retainedRootRow}) {
		t.Fatalf("confirmed destroy = %+v (%v), presented %+v", result, err, h.presenter.presented)
	}
	if !slices.Equal(retainedRootRows(result.Warnings), []string{retainedRootRow}) {
		t.Fatalf("run warnings = %+v", result.Warnings)
	}
	if frozen := leavesWith(frozenPlan(t, h, result.Receipt.Operation)); !slices.Equal(frozen["storage"], []string{"machine"}) {
		t.Fatalf("the frozen leaves-with moved: %v", frozen)
	}
	for name, data := range h.workspace.area.files {
		if bytes.Contains(data, []byte("keeps its root disk")) {
			t.Fatalf("%s recorded the run-time row", name)
		}
	}
}

func TestADestroyThatErasesTheRootNamesNothingLeftOnIt(t *testing.T) {
	t.Parallel()
	h, c := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	h.service.capabilities = boundResolver{
		{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: firewallOnHost{c},
		{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        machineBinding{c},
	}
	completeApply(t, h)
	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if err != nil || len(retainedRootRows(preview.Warnings)) != 0 {
		t.Fatalf("preview warnings = %+v (%v)", preview.Warnings, err)
	}
}
