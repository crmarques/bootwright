package providers

import (
	"context"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// RecoverReplacement never admits the candidate draft as the source of truth.
// The operator must have restored the original roster by native means.
func RecoverReplacement(ctx context.Context, store workspace.Store, active workspace.Context, state *engine.State, local runner.LocalRunner) (ReplacementReview, *engine.Operation, error) {
	var v ReplacementReview
	x := state.Replacement
	if x == nil || len(x.ID) != 64 || strings.Trim(x.ID, "0123456789abcdef") != "" || x.Before == "" || x.PrepareProof == "" || x.Prepared.IsZero() || x.Generation == "" || x.SourceIdentity == "" {
		return v, nil, unsafeSwap
	}
	current, err := active.Head(ctx)
	if err != nil {
		return v, nil, err
	}
	rt := &runtime{active: active, store: store}
	prior, _, err := rt.membershipSource(ctx, state, x.Cluster)
	if err != nil || prior.op.Commit != x.Before {
		return v, nil, unsafeSwap
	}
	op := prior.op
	op.Command, op.Scope = "maintenance recover", x.Cluster
	op.Commits, err = active.Pins(ctx, prior.b.Objects, op.Plan, x.Before)
	if err != nil {
		return v, nil, err
	}
	v = ReplacementReview{Intent: *x, Phase: "recover"}
	v.Required = v.checks()
	v.File = protected.Replacements.Path(active.ID, x.ID+".recover")
	var proof replacementEvidence
	admission, err := protected.Replacements.Admit(v.File, active.ID, time.Now(), &proof, func() bool { return v.accepts(proof, time.Now()) })
	if err != nil {
		return v, op, nil
	}
	if err = v.observeOriginal(ctx, store, active, prior, state, local); err != nil {
		return v, nil, err
	}
	v.Evidence = digest([]any{active.ID, current, op.Commits, op.Tools, op.SecretVersions, admission.SHA256})
	return v, op, nil
}

func (v *ReplacementReview) observeOriginal(ctx context.Context, store workspace.Store, active workspace.Context, prior *runtime, state *engine.State, local runner.LocalRunner) error {
	x := v.Intent
	drivers, err := Bind(ctx, store, active, prior.b, prior.op, local, false)
	if err != nil {
		return err
	}
	for _, id := range []string{"Machine/" + x.From, x.Cluster} {
		r := state.Records[id]
		expected := x.SourceIdentity
		if id == x.Cluster {
			expected = x.Generation
		}
		if drivers[id] == nil || prior.steps[id].ID != id || r.Outcome != "done" || r.Identity != expected || expected == "" || r.StopRequired {
			return unsafeSwap
		}
		observed, err := drivers[id].Observe(ctx, prior.steps[id], r)
		if err != nil || !observed.Verified || observed.LiveDrift || observed.Advanced || observed.State != "present" || observed.Identity != r.Identity {
			return unsafeSwap
		}
		if id == x.Cluster && !v.originalMembership(observed.Receipts) {
			return unsafeSwap
		}
	}
	v.preserved = true
	return nil
}
