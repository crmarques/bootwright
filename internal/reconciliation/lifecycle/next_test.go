package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestASelectedContinuationResolvesAnUnknownBlockOutsideItsSelection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		stagedDefinition("artifacts", reconciliation.StageInfrastructureServices),
		stagedDefinition("provider-metal", reconciliation.StageSubstrates),
		stagedDefinition("host-node", reconciliation.StageMachines, "provider-metal"),
	})
	h.capability.outcomeFor = map[string]Result{
		"artifacts": {Outcome: reconciliation.OutcomeUnknown},
	}
	first, _ := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if first == nil || first.Receipt.State != string(reconciliation.OperationUnknown) {
		t.Fatalf("first apply = %+v", first)
	}
	h.capability.outcomeFor = nil
	h.capability.observes = nil
	result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Stages: []string{"substrates", "machines"}, SkipConfirmation: true})
	if result == nil {
		t.Fatalf("the selected continuation returned no result: %v", err)
	}
	if !slices.Contains(h.capability.observes, "artifacts") {
		t.Fatalf("the selected continuation observed %v, not the unknown block outside its selection (%v)", h.capability.observes, err)
	}
}

func TestAChosenStopNamesThePlainContinuationAndWhatRemains(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, Stages: []string{"infrastructure-services"}, SkipConfirmation: true})
	if err != nil || result.Receipt.State != "paused" || result.NextCommand != "bootwright apply --context lab" {
		t.Fatalf("chosen stop = %+v, %v", result, err)
	}
	want := RemainingSteps{Count: 6, Stages: []string{"substrates", "machines", "clusters", "add-ons"}}
	if result.Remaining == nil || result.Remaining.Count != want.Count || !slices.Equal(result.Remaining.Stages, want.Stages) {
		t.Fatalf("remaining = %+v, want %+v", result.Remaining, want)
	}
	whole, err := newPlannedHarness(t, nestedDefinitions()).service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || whole.Remaining != nil {
		t.Fatalf("a completed apply named what remains: %+v, %v", whole.Remaining, err)
	}
}

func TestAFailureUnderASelectionNamesTheSameSelection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, outcome := range []reconciliation.Outcome{reconciliation.OutcomeFailed, reconciliation.OutcomeUnknown} {
		h := newPlannedHarness(t, nestedDefinitions())
		h.capability.outcomeFor = map[string]Result{"provider-metal": {Outcome: outcome}}
		result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Stages: []string{"infrastructure-services", "substrates"}, SkipConfirmation: true})
		want := "bootwright apply --context lab --stage infrastructure-services,substrates"
		if result == nil || result.NextCommand != want || result.Remaining != nil {
			t.Fatalf("%s under a selection = %+v, %v", outcome, result, err)
		}
		reported := diagnostics.Of(err)
		if len(reported) == 0 || !strings.Contains(reported[len(reported)-1].Remediation, want) {
			t.Fatalf("%s under a selection reported %+v", outcome, reported)
		}
		status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
		if err != nil || len(status.NextSteps) == 0 || status.NextSteps[0] != want {
			t.Fatalf("status after the %s apply offers %+v, %v", outcome, status, err)
		}
	}
}

func TestTheNextCommandIsOneMapOverEveryJourney(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	failing := func(block string, outcome reconciliation.Outcome) func(*harness) {
		return func(h *harness) { h.capability.outcomeFor = map[string]Result{block: {Outcome: outcome}} }
	}
	cases := []struct {
		name    string
		arrange func(*harness)
		stages  []string
		destroy bool
		token   string
	}{
		{name: "a chosen stop", arrange: func(*harness) {}, stages: []string{"infrastructure-services"}, token: "continue-apply"},
		{name: "a failure under a selection", arrange: failing("provider-metal", reconciliation.OutcomeFailed), stages: []string{"infrastructure-services", "substrates"}, token: "continue-apply"},
		{name: "an unknown under a selection", arrange: failing("provider-metal", reconciliation.OutcomeUnknown), stages: []string{"substrates"}, token: "resolve"},
		{name: "a failure", arrange: failing("host-node", reconciliation.OutcomeFailed), token: "continue-apply"},
		{name: "an unknown", arrange: failing("host-node", reconciliation.OutcomeUnknown), token: "resolve"},
		{name: "a failed destroy", arrange: func(h *harness) {
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
		}, destroy: true, token: "destroy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newPlannedHarness(t, nestedDefinitions())
			tc.arrange(h)
			var result *OperationResult
			var err error
			if tc.destroy {
				result, err = h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
			} else {
				result, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Stages: tc.stages, SkipConfirmation: true})
			}
			if result == nil || result.NextCommand == "" || strings.Contains(result.NextCommand, "--dry-run") || result.Receipt.Next != tc.token {
				t.Fatalf("result = %+v, %v", result, err)
			}
			if reported := diagnostics.Of(err); len(reported) != 0 && !strings.Contains(reported[len(reported)-1].Remediation, result.NextCommand) {
				t.Fatalf("the terminal diagnostic names %q, not %q", reported[len(reported)-1].Remediation, result.NextCommand)
			}
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || len(status.NextSteps) == 0 || status.NextSteps[0] != result.NextCommand || status.Lifecycle.Next != tc.token {
				t.Fatalf("status offers %+v (next %q), not %q: %v", status.NextSteps, status.Lifecycle.Next, result.NextCommand, err)
			}
		})
	}
}

func TestACompletedDestroyReadsIdle(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	completeRemoval(t, h)
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
	want := []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab"}
	if err != nil || !slices.Equal(status.NextSteps, want) || status.Lifecycle == nil || status.Lifecycle.Next != "apply" {
		t.Fatalf("a completed destroy offers %+v (next %+v), want %q: %v", status.NextSteps, status.Lifecycle, want, err)
	}
}

func TestStatusNextTokenIsTheFirstStepsToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, chainedDefinitions())
	completeRemoval(t, h)
	lose(h, currentOperation(t, h)+"/blocks/bravo/")
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || len(status.NextSteps) == 0 || !strings.HasPrefix(status.NextSteps[0], "bootwright context delete ") || status.Lifecycle.Next != "delete-context" {
		t.Fatalf("a completed destroy holding a block not done offers %+v, next %q: %v", status.NextSteps, status.Lifecycle.Next, err)
	}
}

func TestContradictionsOverAnApplyOfferTheDeletion(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	applyChained(t, h, map[string]Result{"charlie": {Outcome: reconciliation.OutcomeFailed}})
	rewriteState(t, h, currentOperation(t, h)+"/blocks/bravo/state.json", string(reconciliation.BlockFailed))
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
	if err != nil || len(status.Contradictions) == 0 || !slices.ContainsFunc(status.NextSteps, func(step string) bool { return strings.HasPrefix(step, "bootwright context delete --name lab --purge") }) {
		t.Fatalf("contradictions %q offer %q: %v", status.Contradictions, status.NextSteps, err)
	}
}

func TestARefusedRestoreSaysWhyAndOffersTheLowerFloor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := stagedHarness(t)
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageMachines)
	admitted, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || admitted.Lifecycle.Restore == nil || !admitted.Lifecycle.Restore.Admitted {
		t.Fatalf("an admitted restore reads %+v: %v", admitted.Lifecycle, err)
	}
	h.capability.definitions[1].Request = json.RawMessage(`{"moved":true,"name":"host"}`)
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || status.Lifecycle.Restore == nil || status.Lifecycle.Restore.Refused == nil || status.Lifecycle.Restore.Refused.Code != applyKeptBlockChanged.Code {
		t.Fatalf("a refused restore reads %+v: %v", status.Lifecycle, err)
	}
	want := []string{
		"bootwright apply --dry-run --context lab",
		"bootwright destroy --dry-run --context lab --from-stage substrates",
		"bootwright destroy --context lab --from-stage substrates",
		"bootwright destroy --context lab",
	}
	if !slices.Equal(status.NextSteps, want) || status.Lifecycle.Next != "destroy" {
		t.Fatalf("a refused restore offers %q (next %q), want %q", status.NextSteps, status.Lifecycle.Next, want)
	}
}
