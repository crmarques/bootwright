package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestHandoffReasons(t *testing.T) {
	t.Parallel()
	done := operationstore.Operation{ID: "op-1", Verb: reconciliation.Apply, State: reconciliation.OperationDone}
	running := done
	running.State = reconciliation.OperationRunning
	plan := reconciliation.Plan{Verb: reconciliation.Apply, Blocks: []reconciliation.Block{{BlockDefinition: reconciliation.BlockDefinition{ID: "alpha"}}}}
	prepared := plan
	prepared.Preparation = &reconciliation.PreparationScope{Command: "apply", Kind: "machines", Targets: []string{"rhel-01", "rhel-02"}}
	settled := reconciliation.BlockStates{"alpha": reconciliation.BlockDone}
	resume, suspend := signOnCommand(false, "lab", "edge"), signOnCommand(true, "lab", "edge")
	for name, row := range map[string]struct {
		operation operationstore.Operation
		frozen    reconciliation.Plan
		states    reconciliation.BlockStates
		held      handoffHeld
		want      []string
	}{
		"ready":            {done, plan, settled, handoffHeld{signOns: map[string]string{"edge": SignOnActive}}, []string{}},
		"preparation only": {done, prepared, settled, handoffHeld{}, []string{"the latest apply only prepared machines rhel-01, rhel-02; no environment is applied yet"}},
		"finalization owed": {done, plan, settled, handoffHeld{finish: "bootwright apply --context lab"},
			[]string{"the apply's finalization is owed at read time, or a later apply had not registered; bootwright apply --context lab finishes it without effects, and over a changed input then also plans the change"}},
		"suspended sign-on":  {done, plan, settled, handoffHeld{signOns: map[string]string{"edge": SignOnSuspended}}, []string{"the sign-on of cluster edge is suspended; " + resume + " restores it"}},
		"suspending sign-on": {done, plan, settled, handoffHeld{signOns: map[string]string{"edge": SignOnSuspending}}, []string{"the sign-on of cluster edge is suspending; " + suspend + " finishes the suspension, and " + resume + " then restores it"}},
		"resuming sign-on":   {done, plan, settled, handoffHeld{signOns: map[string]string{"edge": SignOnResuming}}, []string{"the sign-on of cluster edge is resuming; " + resume + " restores it"}},
		"damaged sign-on":    {done, plan, settled, handoffHeld{signOns: map[string]string{"edge": "unknown"}}, []string{"the sign-on of cluster edge is unknown: its suspension record cannot be read"}},
		"a running block is listed once": {running, plan, reconciliation.BlockStates{"alpha": reconciliation.BlockRunning}, handoffHeld{},
			[]string{"the apply is running, not done", "block alpha is running, not done"}},
		"an unknown block is unresolved": {running, plan, reconciliation.BlockStates{"alpha": reconciliation.BlockUnknown}, handoffHeld{},
			[]string{"the apply is running, not done", "block alpha is unknown, not done", "block alpha has an unresolved unknown outcome"}},
	} {
		got := handoff("lab", row.operation, row.frozen, row.states, "", row.held)
		if got.Ready != (len(row.want) == 0) || !slices.Equal(got.Reasons, row.want) {
			t.Errorf("%s: handoff = %+v, want %q", name, got, row.want)
		}
	}
}

func TestStatusHoldsTheHandoffBackOverAnOwedFinalization(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab")
	completeApply(t, h)
	h.workspace.evidence = evidenceBytes(t, reconciliation.Apply, reconciliation.OperationRunning)
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	want := "the apply's finalization is owed at read time, or a later apply had not registered; bootwright apply --context lab finishes it without effects, and over a changed input then also plans the change"
	if err != nil || status.Handoff.Ready || !slices.Equal(status.Handoff.Reasons, []string{want}) {
		t.Fatalf("handoff over an owed finalization = %+v (%v)", status.Handoff, err)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !status.Handoff.Ready {
		t.Fatalf("handoff after the finalization = %+v (%v)", status.Handoff, err)
	}
}

func TestStatusHoldsTheHandoffBackWhileASignOnIsSuspended(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, capability := appliedSignOn(t)
	ready := func() HandoffSummary {
		t.Helper()
		status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		return status.Handoff
	}
	if handoff := ready(); !handoff.Ready {
		t.Fatalf("an active sign-on holds the handoff back: %+v", handoff)
	}
	capability.suspendErr = errors.New("lost reply")
	if _, err := h.service.SignOn().Suspend(ctx, signOnAsked()); err == nil {
		t.Fatal("the planted suspend failure did not fire")
	}
	if handoff := ready(); handoff.Ready || !slices.Equal(handoff.Reasons, []string{"the sign-on of cluster edge is suspending; " + signOnCommand(true, testContextName, "edge") + " finishes the suspension, and " + signOnCommand(false, testContextName, "edge") + " then restores it"}) {
		t.Fatalf("a suspending sign-on reads %+v", handoff)
	}
	capability.suspendErr = nil
	if _, err := h.service.SignOn().Suspend(ctx, signOnAsked()); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if handoff := ready(); handoff.Ready || !slices.Equal(handoff.Reasons, []string{"the sign-on of cluster edge is suspended; " + signOnCommand(false, testContextName, "edge") + " restores it"}) {
		t.Fatalf("a suspended sign-on reads %+v", handoff)
	}
	frozen, _, err := h.service.compiler.Compile(ctx, h.workspace.inputs)
	if err != nil {
		t.Fatal(err)
	}
	sources := diffSources("kind: Environment\n# only a comment\n")
	compiler := sourcesCompiler{states: map[string]*compilation.State{
		digestOf(h.workspace.inputs): frozen, digestOf(sources): frozen,
	}}
	h.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
	h.update("rev-2", sources)
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("inert apply = %+v", diagnostics.Of(err))
	}
	if handoff := ready(); handoff.Ready || !slices.Equal(handoff.Reasons, []string{"the sign-on of cluster edge is suspended; " + signOnCommand(false, testContextName, "edge") + " restores it"}) {
		t.Fatalf("a suspended sign-on before the inert apply reads %+v", handoff)
	}
	if _, err := h.service.SignOn().Resume(ctx, signOnAsked()); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if handoff := ready(); !handoff.Ready {
		t.Fatalf("a resumed sign-on holds the handoff back: %+v", handoff)
	}
}
