package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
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
	_, planned := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName})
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
	if _, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName}); err != nil {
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
	_, err := apply(f.harness)
	if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, []diagnostics.Diagnostic{unremovableRefusal(uncoveredDisk)}) {
		t.Fatalf("the additive apply reported %+v", reported)
	}
	if head, _ := headPlan(t, f.harness); head.ID != root.ID || len(f.capability.applies) != 1 {
		t.Fatalf("a refused addition left head %s and ran %v", head.ID, f.capability.applies)
	}
	f.capability.unremovable = nil
	if result, err := apply(f.harness); err != nil || result.Receipt.State != "done" {
		t.Fatalf("the declared exit does not add: %+v (%v)", result, diagnostics.Of(err))
	}
}
