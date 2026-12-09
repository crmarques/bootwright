package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestAReviewedPlanBindsItsScopeAndRecordedStanding(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h := newPlannedHarness(t, chainedDefinitions())
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || preview == nil || !ValidReviewDigest(preview.ReviewDigest) {
		t.Fatalf("the apply preview has no review digest: %+v (%v)", preview, err)
	}
	apply := ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{ExpectPlan: preview.ReviewDigest}}
	apply.Command.Parallelism = 2
	_, err = h.service.Apply(ctx, apply)
	refusedAs(t, err, enginePlanMoved)
	if len(h.capability.applies) != 0 || len(h.binder.bound) != 0 {
		t.Fatal("an unreviewed apply started or bound material")
	}
	apply.Command.Parallelism = 0
	apply.Command.Rollback = []string{"alpha"}
	_, err = h.service.Apply(ctx, apply)
	refusedAs(t, err, engineInputInvalid)
	apply.Command.Rollback = nil
	apply.Authorizations = []string{"rebind=credential"}
	_, err = h.service.Apply(ctx, apply)
	refusedAs(t, err, engineInputInvalid)
	apply.Authorizations = nil
	if _, err := h.service.Apply(ctx, apply); err != nil {
		t.Fatal(err)
	}
	_, err = h.service.Apply(ctx, apply)
	refusedAs(t, err, enginePlanMoved)

	preview, err = h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName})
	if err != nil || preview == nil || !ValidReviewDigest(preview.ReviewDigest) {
		t.Fatalf("the destroy preview has no review digest: %+v (%v)", preview, err)
	}
	destroy := DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{ExpectPlan: apply.Command.ExpectPlan}}
	_, err = h.service.Destroy(ctx, destroy)
	refusedAs(t, err, enginePlanMoved)
	if len(h.capability.destroys) != 0 {
		t.Fatal("an unreviewed destroy ran")
	}
	destroy.Command.ExpectPlan = preview.ReviewDigest
	if _, err := h.service.Destroy(ctx, destroy); err != nil {
		t.Fatal(err)
	}
}

func TestReviewedPlanRechecksTheSelectedBytesAtAdmission(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h := newPlannedHarness(t, chainedDefinitions())
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	h.reconfigure(func(c *TestConfig) {
		c.Options.Presenter = presenterFunc(func(context.Context, PlanResult) error {
			h.update("rev-selected-after-preview", desiredstate.Sources{})
			return nil
		})
	})
	_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{ExpectPlan: preview.ReviewDigest}})
	refusedAs(t, err, enginePlanMoved)
	if len(h.capability.applies) != 0 || len(h.binder.bound) != 0 {
		t.Fatal("an apply registered while the selected input moved")
	}
}

func TestAReviewedPreparationStopsAtThePlanItReviews(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h := automaticHarness(t)
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || preview == nil || !ValidReviewDigest(preview.ReviewDigest) {
		t.Fatalf("the preparation preview has no review digest: %+v (%v)", preview, err)
	}
	result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{ExpectPlan: preview.ReviewDigest}})
	if err != nil || result == nil || !slices.Equal(h.capability.applies, []string{"setup", "inventory"}) {
		t.Fatalf("reviewed preparation applied %v: %+v (%v)", h.capability.applies, result, err)
	}
}

func TestReviewedContinuationRechecksRecordedProgressBeforeAdmission(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h := newPlannedHarness(t, chainedDefinitions())
	start := ApplyRequest{ContextName: testContextName, Stages: []string{"infrastructure-services"}, SkipConfirmation: true}
	if result, err := h.service.Apply(ctx, start); err != nil || result == nil || result.Receipt.State != "paused" {
		t.Fatalf("initial apply: %+v (%v)", result, err)
	}
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || preview == nil || !ValidReviewDigest(preview.ReviewDigest) {
		t.Fatalf("the continuation has no review digest: %+v (%v)", preview, err)
	}
	otherInvocation := h.service
	h.reconfigure(func(c *TestConfig) {
		c.Options.Presenter = presenterFunc(func(ctx context.Context, _ PlanResult) error {
			_, err := otherInvocation.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
			return err
		})
	})
	_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{ExpectPlan: preview.ReviewDigest}})
	refusedAs(t, err, enginePlanMoved)
	if !slices.Equal(h.capability.applies, []string{"alpha", "bravo", "charlie"}) {
		t.Fatalf("the two invocations applied %v", h.capability.applies)
	}
}
