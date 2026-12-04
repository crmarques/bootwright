package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type admissionCall struct {
	id       string
	starting string
	dryRun   bool
	locked   bool
}

// recordedAdmissions is a list of two invocation rows around an attempt row
// guarded to one block; each invocation row records what it read.
func recordedAdmissions(h *harness, attemptBlock string) *[]admissionCall {
	calls := &[]admissionCall{}
	record := func(id string) AdmissionCheck {
		return admissionFunc(func(_ context.Context, request AdmissionRequest) ([]PlanCheck, error) {
			ids := []string{}
			for _, block := range request.Starting {
				ids = append(ids, block.ID)
			}
			*calls = append(*calls, admissionCall{id: id, starting: strings.Join(ids, ","), dryRun: request.DryRun, locked: h.workspace.transacting})
			return []PlanCheck{{ID: id, Status: CheckPassed, Summary: id + " holds"}}, nil
		})
	}
	h.reconfigure(func(c *TestConfig) {
		c.Options.Admissions = []Admission{
			{ID: "first", Point: AdmitInvocation, Check: record("first")},
			{ID: "attempt", Point: AdmitAttempt, Deferred: "proved before its block", Guard: func(_ reconciliation.Plan, block reconciliation.Block) bool { return block.ID == attemptBlock },
				Check: admissionFunc(func(context.Context, AdmissionRequest) ([]PlanCheck, error) { return nil, nil })},
			{ID: "second", Point: AdmitInvocation, Check: record("second")},
		}
	})
	return calls
}

func previewThenApply(t *testing.T, h *harness, calls *[]admissionCall, stages []string) (preview, applied []admissionCall, checks []PlanCheck) {
	t.Helper()
	*calls = nil
	result, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Apply, Stages: stages, Readiness: true})
	if err != nil {
		t.Fatal(err)
	}
	preview = slices.Clone(*calls)
	*calls = nil
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, Stages: stages, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	return preview, slices.Clone(*calls), result.Checks
}

func sameRows(preview, applied []admissionCall) bool {
	if len(preview) != len(applied) {
		return false
	}
	for index := range preview {
		if preview[index].id != applied[index].id || preview[index].starting != applied[index].starting {
			return false
		}
	}
	return true
}

func TestTheDryRunRunsTheInvocationRowsApplyRunsBeforeRegistration(t *testing.T) {
	t.Parallel()
	alpha := definition("alpha")
	bravo := definition("bravo")
	bravo.Stage = reconciliation.StageMachines
	bravo.Dependencies = []string{"alpha"}
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{alpha, bravo})
	calls := recordedAdmissions(h, "bravo")

	preview, applied, checks := previewThenApply(t, h, calls, []string{"infrastructure-services"})
	if len(applied) != 4 || !sameRows(preview, applied[:2]) || !sameRows(preview, applied[2:]) || preview[0].starting != "alpha" {
		t.Fatalf("a fresh staged apply previews %+v and runs %+v", preview, applied)
	}
	if !preview[0].dryRun || applied[0].dryRun || applied[0].locked || !applied[2].locked {
		t.Fatalf("the dry run, the admission and the transaction's re-check read %+v then %+v", preview, applied)
	}
	if slices.ContainsFunc(checks, func(check PlanCheck) bool { return check.ID == "attempt" }) {
		t.Fatalf("an attempt row whose block does not start is listed: %+v", checks)
	}

	preview, applied, checks = previewThenApply(t, h, calls, nil)
	if len(applied) != 4 || !sameRows(preview, applied[:2]) || !sameRows(preview, applied[2:]) || preview[0].starting != "bravo" {
		t.Fatalf("a continuation over bravo previews %+v and runs %+v", preview, applied)
	}
	ids := []string{}
	for _, check := range checks {
		ids = append(ids, check.ID+"="+check.Status)
	}
	if !slices.Equal(ids, []string{"first=passed", "attempt=deferred", "second=passed"}) {
		t.Fatalf("the continuation's dry run lists %v, want the list's order with the attempt row deferred", ids)
	}
}

func TestAFailedOrUnknownInvocationRowRefusesWithNoRegistration(t *testing.T) {
	t.Parallel()
	for status, code := range map[string]string{CheckFailed: "engine.admission-failed", CheckUnknown: "engine.admission-unknown"} {
		h := newHarness(t, "artifact-server-lab")
		h.reconfigure(func(c *TestConfig) {
			c.Options.Admissions = []Admission{{ID: "planted", Point: AdmitInvocation, Check: admissionFunc(func(context.Context, AdmissionRequest) ([]PlanCheck, error) {
				return []PlanCheck{{ID: "planted", Status: status, Summary: "the planted row does not hold", Remedy: "fix the planted row"}}, nil
			})}}
		})
		_, previewErr := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Apply, Readiness: true})
		_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
		for _, refusal := range []error{previewErr, err} {
			if reported := diagnostics.Of(refusal); len(reported) != 1 || reported[0].Code != code || reported[0].Remediation != "fix the planted row" {
				t.Fatalf("a %s row refuses with %+v", status, reported)
			}
		}
		index, indexErr := h.service.options.Operations(h.workspace.area, h.workspace.logArea).Index(context.Background())
		if indexErr != nil || index.Current != "" || len(h.capability.applies) != 0 || len(h.binder.bound) != 0 {
			t.Fatalf("a %s row registered %+v, bound %v or ran %v", status, index, h.binder.bound, h.capability.applies)
		}
	}
}

func TestAFailedAttemptRowRefusesOnlyItsBlockBeforeTheEffect(t *testing.T) {
	t.Parallel()
	alpha := definition("alpha")
	bravo := definition("bravo")
	bravo.Stage = reconciliation.StageMachines
	bravo.Dependencies = []string{"alpha"}
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{alpha, bravo})
	ran := []string{}
	h.reconfigure(func(c *TestConfig) {
		c.Options.Admissions = []Admission{{ID: "block-firewall", Point: AdmitAttempt, Deferred: "proved before bravo",
			Guard: func(_ reconciliation.Plan, block reconciliation.Block) bool { return block.ID == "bravo" },
			Check: admissionFunc(func(_ context.Context, request AdmissionRequest) ([]PlanCheck, error) {
				ran = append(ran, request.Block.ID)
				return []PlanCheck{{ID: "block-firewall", Status: CheckFailed, Summary: "a required socket is closed"}}, nil
			})}}
	})
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("a failed attempt row admitted its block")
	}
	if _, states := durableOperation(t, h); !slices.Equal(ran, []string{"bravo"}) || states["alpha"] != reconciliation.BlockDone || states["bravo"] == reconciliation.BlockDone || slices.Contains(h.capability.applies, "bravo") {
		t.Fatalf("the attempt row ran for %v, states %v, effects %v", ran, states, h.capability.applies)
	}
}
