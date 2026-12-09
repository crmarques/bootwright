package lifecycle

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// sharedLeafHarness is alpha and bravo, bravo after alpha, both holding the
// updated Secret as a leaf, applied at ver-1 with ver-2 now current.
func sharedLeafHarness(t *testing.T, script *leafScript) *harness {
	t.Helper()
	alpha, bravo := definition("alpha"), definition("bravo")
	alpha.Request = json.RawMessage(`{"name":"alpha","tlsRef":"` + updatedSecret + `","tokenRef":"alpha-token"}`)
	bravo.Dependencies = []string{"alpha"}
	bravo.Request = json.RawMessage(`{"name":"bravo","tlsRef":"` + updatedSecret + `"}`)
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{alpha, bravo})
	h.capability.secrets = []string{updatedSecret, "alpha-token"}
	trackVersions(h)
	withScript(h, map[string][]string{"alpha": {updatedSecret}, "bravo": {updatedSecret}}, script)
	completeApply(t, h)
	h.binder.versions[updatedSecret] = "ver-2"
	h.binder.versionMaterial = map[string]secrets.Material{"ver-2": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("renewed")})}
	return h
}

func applyUpdating(h *harness) (*OperationResult, error) {
	return h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
}

func updateMember(t *testing.T, h *harness) (string, reconciliation.BlockStates) {
	t.Helper()
	ctx := context.Background()
	store := h.service.store(h.workspace.view())
	tip := updateTip(t, h)
	if tip == "" {
		return "", nil
	}
	plan, err := store.ReadPlan(ctx, tip)
	if err != nil {
		t.Fatal(err)
	}
	states, err := store.BlockStates(ctx, tip, plan)
	if err != nil {
		t.Fatal(err)
	}
	return tip, states
}

// One update member places the new version through every holder in their
// frozen order, lending each only its leaves, and the apply goes on.
func TestASharedSecretIsUpdatedThroughTwoHoldersInDAGOrder(t *testing.T) {
	t.Parallel()
	script := &leafScript{}
	h := sharedLeafHarness(t, script)
	original, _ := h.binder.material[updatedSecret].Part(secrets.ValuePart)
	applies := len(h.capability.applies)
	if _, err := applyUpdating(h); err != nil {
		t.Fatalf("the apply = %+v", diagnostics.Of(err))
	}
	if calls := script.recorded(); !slices.Equal(calls, []string{"update:alpha", "update:bravo"}) {
		t.Fatalf("the update calls = %v, want alpha then bravo", calls)
	}
	for _, lent := range script.lent {
		if len(lent) != 1 || lent[updatedSecret] != "renewed" {
			t.Fatalf("an update step was lent %v, want only the renewed leaf", lent)
		}
	}
	for _, pinned := range script.pinned {
		if len(pinned) != 1 || pinned[updatedSecret] != string(original) {
			t.Fatalf("an update step was lent the pinned leaves %v, want only the version its step held", pinned)
		}
	}
	tip, states := updateMember(t, h)
	if states.Of("alpha") != reconciliation.BlockDone || states.Of("bravo") != reconciliation.BlockDone {
		t.Fatalf("the update %s left %v", tip, states)
	}
	presents := heldLineage(t, h).presenting()
	if h.binder.pins[presents.of("alpha")][updatedSecret] != "ver-2" || h.binder.pins[presents.of("bravo")][updatedSecret] != "ver-2" {
		t.Fatalf("the holders present %s and %s, want bindings pinning ver-2", presents.of("alpha"), presents.of("bravo"))
	}
	if len(h.capability.applies) != applies {
		t.Fatalf("the update ran an apply step: %v", h.capability.applies[applies:])
	}
	if _, err := applyUpdating(h); err != nil || len(script.recorded()) != 2 {
		t.Fatalf("the next apply = %+v with update calls %v, want nothing to update", diagnostics.Of(err), script.recorded())
	}
}

func TestTheGatewayUpdateIsLinkedToItsApplyAdmission(t *testing.T) {
	h := sharedLeafHarness(t, &leafScript{})
	journalled(t, h)
	if _, err := applyUpdating(h); err != nil {
		t.Fatalf("updating apply: %+v", diagnostics.Of(err))
	}
	tip, _ := updateMember(t, h)
	result, err := h.service.Status(t.Context(), StatusRequest{ContextName: testContextName, History: true})
	if err != nil {
		t.Fatal(err)
	}
	history := result.History
	if len(history.Contradictions) != 0 {
		t.Fatalf("update has contradictory journals: %v", history.Contradictions)
	}
	for _, logged := range history.Invocations {
		if slices.Contains(logged.Operations, tip) && logged.Receipt.Admission.Verb == "apply" {
			return
		}
	}
	t.Fatalf("the update %s has no apply admission in history: %+v", tip, history.Invocations)
}

// A lost reply leaves the step unknown; the next apply observes it and goes
// forward: a completed observation finishes the step without running it
// again, an unperformed one runs it again in the same invocation.
func TestALostUpdateReplyIsResolvedByObservationAndContinuesForward(t *testing.T) {
	t.Parallel()
	for name, observed := range map[string]reconciliation.EffectState{"completed": reconciliation.EffectCompleted, "no-effect": reconciliation.EffectNoEffect} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			script := &leafScript{outcome: map[string]reconciliation.Outcome{"alpha": reconciliation.OutcomeUnknown}}
			h := sharedLeafHarness(t, script)
			_, err := applyUpdating(h)
			if err == nil {
				t.Fatal("the apply over a lost update reply succeeded")
			}
			for _, reported := range diagnostics.Of(err) {
				if strings.Contains(reported.Remediation, "bootwright update") {
					t.Fatalf("the lost reply names a command no CLI has: %q", reported.Remediation)
				}
			}
			if _, states := updateMember(t, h); states.Of("alpha") != reconciliation.BlockUnknown || states.Of("bravo") != reconciliation.BlockPending {
				t.Fatalf("the lost reply left %v, want alpha unknown and bravo pending", states)
			}
			script.mutex.Lock()
			script.outcome, script.observed = nil, map[string]reconciliation.EffectState{"alpha": observed}
			script.mutex.Unlock()
			if _, err := applyUpdating(h); err != nil {
				t.Fatalf("the resolving apply = %+v", diagnostics.Of(err))
			}
			want := []string{"update:alpha", "observe-update:alpha", "update:bravo"}
			if observed == reconciliation.EffectNoEffect {
				want = []string{"update:alpha", "observe-update:alpha", "update:alpha", "update:bravo"}
			}
			if calls := script.recorded(); !slices.Equal(calls, want) {
				t.Fatalf("the update calls = %v, want %v", calls, want)
			}
			if _, states := updateMember(t, h); states.Of("alpha") != reconciliation.BlockDone || states.Of("bravo") != reconciliation.BlockDone {
				t.Fatalf("the update left %v", states)
			}
		})
	}
}

// A failed update step keeps its holder presenting the version it pins; the
// binding moves once the step is recorded done.
func TestTheBindingMovesOnlyWhenTheUpdateStepIsRecordedDone(t *testing.T) {
	t.Parallel()
	script := &leafScript{outcome: map[string]reconciliation.Outcome{"bravo": reconciliation.OutcomeFailed}}
	h := sharedLeafHarness(t, script)
	before := heldLineage(t, h).presenting()
	if _, err := applyUpdating(h); err == nil {
		t.Fatal("the apply over a failed update step succeeded")
	}
	presents := heldLineage(t, h).presenting()
	if presents.of("bravo") != before.of("bravo") || h.binder.pins[presents.of("alpha")][updatedSecret] != "ver-2" {
		t.Fatalf("after bravo failed: alpha presents %s and bravo %s, want alpha moved and bravo at %s", presents.of("alpha"), presents.of("bravo"), before.of("bravo"))
	}
	script.mutex.Lock()
	script.outcome = nil
	script.mutex.Unlock()
	if _, err := applyUpdating(h); err != nil {
		t.Fatalf("the forward apply = %+v", diagnostics.Of(err))
	}
	if presents := heldLineage(t, h).presenting(); h.binder.pins[presents.of("bravo")][updatedSecret] != "ver-2" {
		t.Fatalf("bravo presents %s once done, want a binding pinning ver-2", presents.of("bravo"))
	}
}

// removalLends records the value of the updated Secret each removal is lent.
func removalLends(h *harness) func() map[string]string {
	var mutex sync.Mutex
	seen := map[string]string{}
	h.capability.mutex.Lock()
	h.capability.presenting = func(execution Execution) bool {
		value, _ := execution.Material[updatedSecret].Part(secrets.ValuePart)
		mutex.Lock()
		seen[execution.Block.ID] = string(value)
		mutex.Unlock()
		return true
	}
	h.capability.mutex.Unlock()
	return func() map[string]string {
		mutex.Lock()
		defer mutex.Unlock()
		return maps.Clone(seen)
	}
}

// A destroy over an update whose second step failed takes back the first
// holder with the version its done update placed and the second with the
// version it still pins, and never runs the update.
func TestADestroyWithAPendingUpdatePresentsEachHolderItsPinnedVersion(t *testing.T) {
	t.Parallel()
	script := &leafScript{outcome: map[string]reconciliation.Outcome{"bravo": reconciliation.OutcomeFailed}}
	h := sharedLeafHarness(t, script)
	original, _ := h.binder.material[updatedSecret].Part(secrets.ValuePart)
	if _, err := applyUpdating(h); err == nil {
		t.Fatal("the apply over a failed update step succeeded")
	}
	seen := removalLends(h)
	if _, err := destroy(h); err != nil {
		t.Fatalf("the destroy = %+v", diagnostics.Of(err))
	}
	if got := seen(); got["alpha"] != "renewed" || got["bravo"] != string(original) {
		t.Fatalf("the removals were lent %v, want alpha the renewed version and bravo %q", got, original)
	}
	if calls := script.recorded(); !slices.Equal(calls, []string{"update:alpha", "update:bravo"}) {
		t.Fatalf("the destroy ran update calls %v", calls)
	}
}

// A destroy first observes an update step left unknown, never runs it, and
// refuses only when the holder's removal reads the leaf.
func TestADestroyRefusesAnUnresolvedUpdateOnlyWhenRemovalReadsTheLeaf(t *testing.T) {
	t.Parallel()
	for _, reads := range []bool{true, false} {
		t.Run(map[bool]string{true: "reads", false: "lends nothing"}[reads], func(t *testing.T) {
			t.Parallel()
			script := &leafScript{outcome: map[string]reconciliation.Outcome{"bravo": reconciliation.OutcomeUnknown}}
			if reads {
				script.removal = map[string][]string{"bravo": {updatedSecret}}
			}
			h := sharedLeafHarness(t, script)
			if _, err := applyUpdating(h); err == nil {
				t.Fatal("the apply over a lost update reply succeeded")
			}
			destroys := len(h.capability.destroys)
			_, err := destroy(h)
			want := []string{"update:alpha", "update:bravo", "observe-update:bravo"}
			if calls := script.recorded(); !slices.Equal(calls, want) {
				t.Fatalf("the destroy made update calls %v, want %v", calls, want)
			}
			if reads {
				if firstCode(err) != "destroy.update-unresolved" || len(h.capability.destroys) != destroys {
					t.Fatalf("the destroy = %+v after %d removals, want destroy.update-unresolved before any", diagnostics.Of(err), len(h.capability.destroys)-destroys)
				}
				return
			}
			if err != nil {
				t.Fatalf("the destroy = %+v", diagnostics.Of(err))
			}
		})
	}
}

// A staged destroy over an update whose second step failed leaves that
// update behind; the next apply derives a fresh update over the trimmed
// context for the surviving holder still pending, and runs it forward.
func TestAnUpdateLeftBehindByADestroyIsRederivedForSurvivors(t *testing.T) {
	t.Parallel()
	definitions := chainedDefinitions()
	for index := range definitions[:2] {
		definitions[index].Request = json.RawMessage(`{"name":"` + definitions[index].ID + `","tlsRef":"` + updatedSecret + `"}`)
	}
	h := newPlannedHarness(t, definitions)
	trackVersions(h)
	script := &leafScript{outcome: map[string]reconciliation.Outcome{"bravo": reconciliation.OutcomeFailed}}
	withScript(h, map[string][]string{"alpha": {updatedSecret}, "bravo": {updatedSecret}}, script)
	completeApply(t, h)
	h.binder.versions[updatedSecret] = "ver-2"
	if _, err := applyUpdating(h); err == nil {
		t.Fatal("the apply over a failed update step succeeded")
	}
	left := updateTip(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	removal, _ := currentRecord(t, h)
	script.mutex.Lock()
	script.outcome = nil
	script.mutex.Unlock()
	if _, err := applyUpdating(h); err != nil {
		t.Fatalf("the apply over the trimmed context = %+v", diagnostics.Of(err))
	}
	if calls := script.recorded(); !slices.Equal(calls, []string{"update:alpha", "update:bravo", "update:bravo"}) {
		t.Fatalf("the update calls = %v, want bravo updated again alone", calls)
	}
	tip := updateTip(t, h)
	member, err := h.service.store(h.workspace.view()).ReadOperation(context.Background(), tip)
	if err != nil || tip == left || member.Update.Over != removal.ID || member.Update.Prior != left || len(member.Update.Moves) != 1 || member.Update.Moves[0].Step != "bravo" {
		t.Fatalf("the fresh update %s = %+v (%v), want bravo alone over %s after %s", tip, member.Update, err, removal.ID, left)
	}
	if presents := heldLineage(t, h).presenting(); h.binder.pins[presents.of("bravo")][updatedSecret] != "ver-2" {
		t.Fatalf("bravo presents %s, want a binding pinning ver-2", presents.of("bravo"))
	}
}
