package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func retainedEffect(machine string) reconciliation.LocatedEffect {
	effect := rootEffect(machine, "what the step keeps")
	effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorHost}
	return effect
}

func TestAnInterruptedApplyThenFreshDestroyRecordsUnreadSteps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		setup    func(*harness)
		observed []Observation
	}{
		{name: "an add-on instance, whose check reads nothing", setup: func(h *harness) { h.capability.unread = map[string]bool{"install": true} },
			observed: []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted}}},
		{name: "a provided time step, whose check reads nothing and retains", setup: func(h *harness) {
			h.capability.unread = map[string]bool{"install": true}
			h.capability.effects = map[string][]reconciliation.LocatedEffect{"install": {retainedEffect("rhel-01")}}
		}, observed: []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted}}},
		{name: "an agent installation, whose check reads a running cluster it keeps", setup: func(h *harness) {
			h.capability.effects = map[string][]reconciliation.LocatedEffect{"install": {retainedEffect("rhel-01")}}
		}, observed: []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "install")
			tc.setup(h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			if _, err := apply(h); err == nil {
				t.Fatal("an unknown outcome completed")
			}
			applied, _ := currentRecord(t, h)
			h.capability.observations = tc.observed
			result, err := destroy(h)
			if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("destroy = %+v, %+v", result, diagnostics.Of(err))
			}
			if !slices.Contains(h.capability.calls, "observe-removal:install") || !slices.Contains(h.capability.calls, "observe:install") {
				t.Fatalf("calls = %v", h.capability.calls)
			}
			resolution, found, err := storeOf(h).LastResolution(context.Background(), applied.ID, "install", 1)
			if err != nil || !found || resolution.Effect != reconciliation.EffectUnknown || resolution.Outcome != reconciliation.OutcomeFailed {
				t.Fatalf("the apply block resolved %+v, %t, %v", resolution, found, err)
			}
			if record, err := storeOf(h).Block(context.Background(), applied.ID, "install"); err != nil || record.State != reconciliation.BlockFailed {
				t.Fatalf("the apply block is %+v, %v", record, err)
			}
			if !slices.Contains(h.capability.destroys, "install") {
				t.Fatalf("the removal did not run: %v", h.capability.destroys)
			}
		})
	}
}

func TestAReadingCheckOfAWholeRemovalStillProvesNoEffect(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	applied, _ := currentRecord(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted}}
	if _, err := destroy(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	resolution, found, err := storeOf(h).LastResolution(context.Background(), applied.ID, "install", 1)
	if err != nil || !found || resolution.Effect != reconciliation.EffectNoEffect || resolution.Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("the apply block resolved %+v, %t, %v", resolution, found, err)
	}
}

func TestARefusedQuiescenceLeavesNoNoEffectRecord(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.unread = map[string]bool{"install": true}
	h.capability.outcomeFor = map[string]Result{"install": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	applied, _ := currentRecord(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted}}
	h.capability.quiescence = map[string]Quiescence{
		"install": {State: Live, Reason: "rhel-01 is running", Stop: "bootwright machine stop --name rhel-01"},
	}
	if _, err := destroy(h); firstCode(err) != "destroy.in-use" {
		t.Fatalf("destroy over a running machine = %v", diagnostics.Of(err))
	}
	resolution, found, err := storeOf(h).LastResolution(context.Background(), applied.ID, "install", 1)
	if err != nil || !found || resolution.Effect == reconciliation.EffectNoEffect || resolution.Effect != reconciliation.EffectUnknown {
		t.Fatalf("the unread apply block resolved %+v, %t, %v", resolution, found, err)
	}
}

func takenBackFill(h *harness) {
	h.capability.noAction = map[string]bool{"fill": true}
	h.capability.effects = map[string][]reconciliation.LocatedEffect{"fill": {{Class: reconciliation.EffectRegenerable, Location: "service/ArtifactServer/registry",
		Object: "the images this fill pushed into it", Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionTakenBackBy}}}}
}

func TestAFillTakenBackByItsRegistryRecordsUnreadAndRunsNothing(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("registry"), dependent("fill", "registry"))
	takenBackFill(h)
	h.capability.outcomeFor = map[string]Result{"fill": {Outcome: reconciliation.OutcomeUnknown}, "registry": {Outcome: reconciliation.OutcomeChanged}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	applied, _ := currentRecord(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}}
	result, err := destroy(h)
	if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("destroy = %+v, %+v", result, diagnostics.Of(err))
	}
	plan := currentPlan(t, h)
	inverse := blockOf(&plan, "fill").Inverse
	if inverse == nil || inverse.Basis != reconciliation.BasisDeclared || len(inverse.Effects) != 1 ||
		inverse.Effects[0].Disposition.Kind != reconciliation.DispositionTakenBackBy || !slices.Equal(inverse.Effects[0].Disposition.Blocks, []string{"registry"}) || len(inverse.LeavesWith) != 0 {
		t.Fatalf("the fill froze %+v", inverse)
	}
	if slices.Contains(h.capability.destroys, "fill") || slices.Contains(h.capability.calls, "observe-removal:fill") {
		t.Fatalf("the taken-back fill reached its capability: %v, %v", h.capability.destroys, h.capability.calls)
	}
	resolution, found, err := storeOf(h).LastResolution(context.Background(), applied.ID, "fill", 1)
	if err != nil || !found || resolution.Effect != reconciliation.EffectUnknown || resolution.Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("the fill resolved %+v, %t, %v", resolution, found, err)
	}
}

func TestATakenBackEffectWithNoTakerRefusesBeforeRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "fill")
	takenBackFill(h)
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	before := h.workspace.area.clone()
	if _, err := destroy(h); firstCode(err) != "destroy.inverse-unstated" || !sameFiles(h.workspace.area, before) {
		t.Fatalf("a fill with no Registry step = %v", diagnostics.Of(err))
	}
}

func TestATakenBackStepMarksNothingRetired(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("registry"), dependent("fill", "registry"))
	takenBackFill(h)
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	preview, err := RemovalPreview(context.Background(), h.service.capabilities, currentPlan(t, h), nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(preview.Retired) != 0 || len(frozenRetired(preview.Plan)) != 0 {
		t.Fatalf("a taken-back fill retired %v, %v", preview.Retired, frozenRetired(preview.Plan))
	}
}

func TestKeepGoingDefersSourceProofInAContextWithAFill(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("registry"), dependent("fill", "registry"), definition("base"), dependent("provider", "base"), dependent("enrollment", "provider"), definition("artifact"))
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"enrollment": true}}}
	})
	takenBackFill(h)
	h.capability.secrets = []string{"lab-bmc-credentials"}
	h.capability.outcomeFor = map[string]Result{"enrollment": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("the interrupted enrollment completed")
	}
	h.capability.observeErr = machine.EnrollmentRefused("Machine/enrollment could not prove remote sudo in a terminal for operator",
		"check that sshd allows terminal allocation and that this account can sudo to root")
	partial, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true})
	if err == nil || partial == nil || partial.Receipt.State != "paused" || !slices.Contains(h.capability.destroys, "registry") {
		t.Fatalf("a keep-going destroy beside a fill = %+v, %v, effects = %v", partial, diagnostics.Of(err), h.capability.destroys)
	}
	plan := currentPlan(t, h)
	if fill := blockOf(&plan, "fill"); fill.Inverse == nil || len(fill.Inverse.Takers()) != 1 {
		t.Fatalf("the destroy carries no taken-back fill: %+v", fill.Inverse)
	}
	again, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true})
	if err == nil || again == nil || again.Receipt.State != "paused" || again.Receipt.Operation != partial.Receipt.Operation {
		t.Fatalf("a keep-going continuation beside a fill = %+v, %v", again, diagnostics.Of(err))
	}
}

func TestADeclaredResolutionIsNotReadAsDamaged(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("enrollment", "provider"), definition("artifact"))
	h.capability.unread = map[string]bool{"enrollment": true}
	h.capability.secrets = []string{"lab-bmc-credentials"}
	h.capability.outcomeFor = map[string]Result{"enrollment": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("the interrupted enrollment completed")
	}
	applied, _ := currentRecord(t, h)
	request := DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true}
	h.capability.observeErr = machine.EnrollmentSudoTTYRefused("node", "operator")
	partial, err := h.service.Destroy(t.Context(), request)
	if err == nil || partial == nil || partial.Receipt.State != "paused" {
		t.Fatalf("partial destroy = %+v, %v", partial, err)
	}
	h.capability.observeErr = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted}}
	finished, err := destroy(h)
	if err != nil || finished == nil || finished.Receipt.Operation != partial.Receipt.Operation || finished.Receipt.State != "done" {
		t.Fatalf("resumed destroy = %+v, %+v", finished, diagnostics.Of(err))
	}
	resolution, found, err := storeOf(h).LastResolution(context.Background(), applied.ID, "enrollment", 1)
	if err != nil || !found || resolution.Effect != reconciliation.EffectUnknown || resolution.Outcome != reconciliation.OutcomeFailed {
		t.Fatalf("the deferred enrollment resolved %+v, %t, %v", resolution, found, err)
	}
	if _, err := h.service.Status(t.Context(), StatusRequest{ContextName: testContextName}); err != nil {
		t.Fatalf("status over a declared resolution = %+v", diagnostics.Of(err))
	}
}
