package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

var uncoveredDisk = Unremovable{Kind: "Machine", Object: "metal-01", Field: "spec.hardware.dataDisks",
	Reason: "selects /dev/disk/by-id/wwn-0x5000000000000001 with no erase policy", Remedy: "declare the disk with a non-retain onRemoval, then apply again"}

func unremovableRefusal(row Unremovable) diagnostics.Diagnostic {
	return diagnostics.Diagnostic{Severity: "error", Code: "plan.removal-unavailable", Message: row.Kind + "/" + row.Object + " " + row.Reason,
		Object: &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: row.Kind, Name: row.Object}, Field: row.Field, Remediation: row.Remedy,
		Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput, Certainty: diagnostics.CertaintyNone}
}

func TestAFreshApplyRefusesABlockItsDestroyCouldNotRemoveAndAdmitsTheDeclaredExit(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "beta")
	h.capability.unremovable = map[string][]Unremovable{"beta": {uncoveredDisk}}
	_, planned := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	_, applied := apply(h)
	want := []diagnostics.Diagnostic{unremovableRefusal(uncoveredDisk)}
	for verb, err := range map[string]error{"plan": planned, "apply": applied} {
		if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, want) {
			t.Fatalf("%s reported %+v, want %+v", verb, reported, want)
		}
	}
	if len(h.workspace.area.files) != 0 || len(h.workspace.logArea.files) != 0 || h.workspace.mutations != 0 || len(h.binder.bound) != 0 ||
		len(h.workspace.reservations) != 0 || len(h.capability.applies) != 0 {
		t.Fatalf("a refused plan wrote %d records and %d logs in %d mutations, bound %v, reserved %v and ran %v",
			len(h.workspace.area.files), len(h.workspace.logArea.files), h.workspace.mutations, h.binder.bound, h.workspace.reservations, h.capability.applies)
	}
	h.capability.unremovable = nil
	if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName}); err != nil {
		t.Fatalf("the declared exit does not plan: %v", diagnostics.Of(err))
	}
	if result, err := apply(h); err != nil || result.Receipt.State != "done" {
		t.Fatalf("the declared exit does not apply: %+v (%v)", result, diagnostics.Of(err))
	}
}

func TestAFreshApplyRefusesABlockWhoseRequestItsRemovalCheckCannotRead(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	h.capability.unreadable = "alpha"
	_, err := apply(h)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "plan.capability-defect" || reported[0].Message != "the request of block alpha cannot be read, so its removal cannot be checked" {
		t.Fatalf("apply reported %+v", reported)
	}
	if len(h.workspace.area.files) != 0 || len(h.binder.bound) != 0 {
		t.Fatalf("a refused plan wrote %d records and bound %v", len(h.workspace.area.files), h.binder.bound)
	}
}

func TestAContinuationAndADestroyAreNeverRefusedForARemovalPrerequisite(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "beta")
	h.capability.errorFor = map[string]error{"beta": errors.New("seeded failure")}
	if _, err := apply(h); err == nil {
		t.Fatal("the seeded failure did not fire")
	}
	failed, _ := durableOperation(t, h)
	h.capability.errorFor = nil
	h.capability.unremovable = map[string][]Unremovable{"alpha": {uncoveredDisk}, "beta": {uncoveredDisk}}
	warning := unremovableRefusal(uncoveredDisk)
	warning.Severity = "warning"
	if preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName}); err != nil || !preview.Continuation ||
		!reflect.DeepEqual(preview.Warnings, []diagnostics.Diagnostic{warning, warning}) {
		t.Fatalf("the continuation preview = %+v (%v), want each unmet removal prerequisite as a warning", preview, diagnostics.Of(err))
	}
	if result, err := apply(h); err != nil || result.Receipt.State != "done" || result.Receipt.Operation != failed.ID {
		t.Fatalf("continuation = %+v (%v)", result, diagnostics.Of(err))
	}
	if result, err := destroy(h); err != nil || result.Receipt.State != "done" {
		t.Fatalf("destroy = %+v (%v)", result, diagnostics.Of(err))
	}
}

func TestAnAdditiveApplyRefusesAnAddedBlockItsDestroyCouldNotRemove(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.capability.unremovable = map[string][]Unremovable{"addon-nmstate": {uncoveredDisk}}
	h := f.harness
	files, logs, mutations, bound, reserved := len(h.workspace.area.files), len(h.workspace.logArea.files), h.workspace.mutations, len(h.binder.bound), len(h.workspace.reservations)
	_, err := apply(h)
	if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, []diagnostics.Diagnostic{unremovableRefusal(uncoveredDisk)}) {
		t.Fatalf("the additive apply reported %+v", reported)
	}
	if head, _ := headPlan(t, h); head.ID != root.ID || len(f.capability.applies) != 1 ||
		len(h.workspace.area.files) != files || len(h.workspace.logArea.files) != logs || h.workspace.mutations != mutations ||
		len(h.binder.bound) != bound || len(h.workspace.reservations) != reserved {
		t.Fatalf("a refused addition left head %s, ran %v, wrote %d records, %d logs in %d mutations, bound %d and reserved %d",
			head.ID, f.capability.applies, len(h.workspace.area.files)-files, len(h.workspace.logArea.files)-logs, h.workspace.mutations-mutations, len(h.binder.bound)-bound, len(h.workspace.reservations)-reserved)
	}
	f.capability.unremovable = nil
	if result, err := apply(f.harness); err != nil || result.Receipt.State != "done" {
		t.Fatalf("the declared exit does not add: %+v (%v)", result, diagnostics.Of(err))
	}
}

func TestARestoringApplyRefusesARestoredStepItsDestroyCouldNotRemove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, chainedDefinitions())
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	removal, _ := currentRecord(t, h)
	h.capability.unremovable = map[string][]Unremovable{"alpha": {uncoveredDisk}, "charlie": {uncoveredDisk}}
	h.capability.applies = nil
	files, logs, mutations, bound, reserved := len(h.workspace.area.files), len(h.workspace.logArea.files), h.workspace.mutations, len(h.binder.bound), len(h.workspace.reservations)
	_, planned := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	_, applied := apply(h)
	want := []diagnostics.Diagnostic{unremovableRefusal(uncoveredDisk)}
	for verb, err := range map[string]error{"plan": planned, "apply": applied} {
		if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, want) {
			t.Fatalf("the restoring %s reported %+v, want only the restored step's %+v", verb, reported, want)
		}
	}
	if current, _ := currentRecord(t, h); current.ID != removal.ID || len(h.capability.applies) != 0 ||
		len(h.workspace.area.files) != files || len(h.workspace.logArea.files) != logs || h.workspace.mutations != mutations ||
		len(h.binder.bound) != bound || len(h.workspace.reservations) != reserved {
		t.Fatalf("a refused restore left head %s, ran %v, wrote %d records, %d logs in %d mutations, bound %d and reserved %d",
			current.ID, h.capability.applies, len(h.workspace.area.files)-files, len(h.workspace.logArea.files)-logs, h.workspace.mutations-mutations, len(h.binder.bound)-bound, len(h.workspace.reservations)-reserved)
	}
	h.capability.unremovable = map[string][]Unremovable{"alpha": {uncoveredDisk}}
	result := restoreWith(t, h)
	if restoring, plan := currentRecord(t, h); restoring.Restores != removal.ID || !slices.Equal(planIDs(plan), []string{"charlie"}) || result.Receipt.State != "done" {
		t.Fatalf("the declared exit restored %+v over %v: %+v", restoring, planIDs(plan), result.Receipt)
	}
}

func TestAPreparedApplyRefusesAnInstallationItsDestroyCouldNotRemove(t *testing.T) {
	t.Parallel()
	h := automaticHarness(t)
	h.capability.definitions[2].Consumes = nil
	h.capability.unremovable = map[string][]Unremovable{"installation": {uncoveredDisk}}
	_, err := apply(h)
	if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, []diagnostics.Diagnostic{unremovableRefusal(uncoveredDisk)}) || slices.Contains(h.capability.applies, "installation") {
		t.Fatalf("the prepared apply reported %+v and ran %v", reported, h.capability.applies)
	}
	h.capability.unremovable = nil
	if result, err := apply(h); err != nil || result.Receipt.State != "done" || !slices.Contains(h.capability.applies, "installation") {
		t.Fatalf("the declared exit does not install: %+v ran %v (%v)", result, h.capability.applies, diagnostics.Of(err))
	}
}
