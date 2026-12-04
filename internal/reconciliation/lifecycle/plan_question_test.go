package lifecycle

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// The question an apply asks names the digest of the plan it presented, the
// digest its preview printed when nothing changed between them, and counts the
// steps and those that consume data-loss.
func TestTheQuestionNamesThePresentedPlansDigest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{destructive("artifacts")})
	preview, err := h.service.Plan(ctx, PlanRequest{ContextName: "lab", Verb: reconciliation.Apply})
	if err != nil || preview.Plan == "" {
		t.Fatalf("preview = %+v (%v)", preview, err)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", Authorizations: preview.Authorizations}); err != nil {
		t.Fatal(err)
	}
	presented := h.presenter.presented[len(h.presenter.presented)-1]
	if len(h.confirmer.questions) != 1 {
		t.Fatalf("asked %+v", h.confirmer.questions)
	}
	asked := h.confirmer.questions[0]
	if asked.Context != "lab" || asked.Plan == nil || asked.Plan.Digest != presented.Plan || asked.Plan.Digest != preview.Plan ||
		asked.Plan.Steps != len(presented.Steps) || asked.Plan.Consuming != 1 || asked.Plan.Attended {
		t.Fatalf("the question %+v binds %+v, the plan printed %q and the preview %q", asked, asked.Plan, presented.Plan, preview.Plan)
	}
}
