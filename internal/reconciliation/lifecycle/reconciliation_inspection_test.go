package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestUpdatePolicyReportsUnsupportedChangesPastTheDisplayLimit(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	before, after := servers("v1", "alpha"), servers("v1", "alpha")
	for i := range 33 {
		name := fmt.Sprintf("network-%02d", i)
		base := api.MapValue(api.FieldValue{Name: "description", Value: api.StringValue("before")})
		changed := base.With("description", api.StringValue("after"))
		if i == 32 {
			changed = changed.With("mtu", api.IntegerValue("9000"))
		}
		before = append(before, api.NewObject(api.Network, name, api.Value{}, base))
		after = append(after, api.NewObject(api.Network, name, api.Value{}, changed))
	}
	f.compiler.states[digestOf(f.workspace.inputs)] = diffState(before...)
	f.apply(t)
	candidate := diffSources("candidate input")
	candidate.Files = append(candidate.Files, desiredstate.NewSourceFile("/synthetic/unselected.yaml", []byte("additional input")))
	f.compiler.states[digestOf(candidate)] = diffState(after...)
	f.update("rev-55555555555555555555555555555555", candidate)

	host, binder := &countingHost{HostIdentity: f.service.host}, &countingBinder{SecretBinder: f.service.binder}
	f.service.host, f.service.binder = host, binder
	writes := countWrites(f.harness)
	result, err := f.service.Diff(context.Background(), DiffRequest{ContextName: "lab", UpdatePolicy: true})
	if err != nil {
		t.Fatal(err)
	}
	policy := result.UpdatePolicy
	if policy == nil || policy.Verdict != "blocked" || !slices.Contains(policy.Reasons, "unsupported-change") ||
		!slices.Contains(policy.Reasons, "source-change-unproved") || !slices.Contains(policy.Reasons, "scope-unsupported") {
		t.Fatalf("policy = %+v", policy)
	}
	if len(policy.Changes) != 68 || policy.Changes[33].Rule != "" ||
		!slices.Equal(policy.Changes[33].Path, []string{"spec", "mtu"}) {
		t.Fatalf("expected the first unsupported field after 33 replacements, got %+v", policy.Changes)
	}
	assertNothingWritten(t, f.harness, writes)
	if host.asked != 0 || binder.reopened != 0 {
		t.Fatalf("policy asked the host %d times and reopened %d bindings", host.asked, binder.reopened)
	}
}

func TestHistoryIncludesFailedAttemptBeforeSuccessfulRetry(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	ctx := context.Background()
	f.capability.errorFor = map[string]error{"alpha": errors.New("failed fixture effect")}
	if _, err := f.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("the first apply unexpectedly succeeded")
	}
	f.capability.errorFor = nil
	applyID := f.apply(t)
	destroyID := f.destroy(t)
	writes := countWrites(f.harness)
	result, err := f.service.Status(ctx, StatusRequest{ContextName: "lab", History: true})
	if err != nil {
		t.Fatal(err)
	}
	if h := result.History; h == nil || h.Selected != testRevision || h.Current != destroyID ||
		len(h.Operations) != 2 || h.Operations[0].ID != applyID || h.Operations[1].ID != destroyID {
		t.Fatalf("history = %+v", h)
	}
	operation := result.History.Operations[0]
	attempts := operation.Blocks[0].Attempts
	if operation.State != reconciliation.OperationDone || len(attempts) < 2 ||
		attempts[0].Outcome != reconciliation.OutcomeFailed || attempts[len(attempts)-1].Effect != reconciliation.EffectCompleted {
		t.Fatalf("recorded operation = %+v, attempts = %+v", operation, attempts)
	}
	assertNothingWritten(t, f.harness, writes)
}
