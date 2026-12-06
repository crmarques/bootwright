package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// Status offers a next step only where that verb's decision would pass over
// the records status read. An offered verb decides: it presents its plan and,
// declined, writes nothing, and a plan previewing it names the next action
// status names. Each verb status leaves out refuses before it
// presents or writes anything, and so does a plan previewing that verb.
func TestStatusOffersOnlyTheVerbsTheRecordsAllow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	failed := map[string]Result{"charlie": {Outcome: reconciliation.OutcomeFailed}}
	for _, row := range []struct {
		name    string
		arrange func(*testing.T, *harness)
		steps   []string
		next    string
		left    leftOut
	}{
		{
			name: "a lost index",
			left: leftOut{apply: engineUnindexedRecords, destroy: engineUnindexedRecords},
			arrange: func(t *testing.T, h *harness) {
				completeApply(t, h)
				lose(h, "index.json")
			},
			steps: []string{"bootwright context delete --name lab --purge --allow-orphans"},
		},
		{
			name: "a lost index beside pristine evidence",
			left: leftOut{apply: engineUnindexedRecords, destroy: engineUnindexedRecords},
			arrange: func(t *testing.T, h *harness) {
				completeRemoval(t, h)
				lose(h, "index.json")
			},
			steps: []string{"bootwright context delete --name lab --purge"},
		},
		{
			name: "a lost index beside unreadable evidence",
			left: leftOut{apply: engineUnindexedRecords, destroy: engineUnindexedRecords},
			arrange: func(t *testing.T, h *harness) {
				completeApply(t, h)
				lose(h, "index.json")
				h.workspace.evidence = []byte("{")
			},
			steps: []string{"bootwright context delete --name lab --purge --allow-orphans"},
		},
		{
			name: "a completed destroy holding a block not done",
			left: leftOut{apply: destroyRecordsMissing, destroy: destroyRecordsMissing},
			arrange: func(t *testing.T, h *harness) {
				completeRemoval(t, h)
				lose(h, path.Join(currentOperation(t, h), "blocks", "bravo")+"/")
			},
			steps: []string{"bootwright context delete --name lab --purge"}, next: "delete-context",
		},
		{
			name: "a lost block record",
			left: leftOut{apply: engineRecordsContradict, destroy: engineRecordsContradict},
			arrange: func(t *testing.T, h *harness) {
				applyChained(t, h, failed)
				lose(h, path.Join(currentOperation(t, h), "blocks", "charlie", "state.json"))
			},
			steps: []string{abandonContext}, next: "delete-context",
		},
		{
			name: "a dependency not done beside a dependent that started",
			left: leftOut{destroy: engineRecordsContradict},
			arrange: func(t *testing.T, h *harness) {
				applyChained(t, h, failed)
				rewriteState(t, h, path.Join(currentOperation(t, h), "blocks", "bravo", "state.json"), string(reconciliation.BlockFailed))
			},
			steps: []string{"bootwright apply --context lab", abandonContext}, next: "continue-apply",
		},
		{
			name: "a failed apply that started nothing",
			left: leftOut{destroy: engineRecordsContradict},
			arrange: func(t *testing.T, h *harness) {
				applyChained(t, h, map[string]Result{"alpha": {Outcome: reconciliation.OutcomeFailed}})
				lose(h, path.Join(currentOperation(t, h), "blocks", "alpha")+"/")
			},
			steps: []string{"bootwright apply --context lab", abandonContext}, next: "continue-apply",
		},
		{
			name: "a running destroy with a lost block record",
			left: leftOut{apply: engineOtherVerbIncomplete, destroy: engineRecordsContradict},
			arrange: func(t *testing.T, h *harness) {
				failedChainedRemoval(t, h)
				removal := currentOperation(t, h)
				leaveExecutorDead(t, h, "bravo")
				lose(h, path.Join(removal, "blocks", "charlie", "state.json"))
			},
			steps: []string{abandonContext}, next: "delete-context",
		},
		{
			name: "a failed destroy",
			left: leftOut{apply: engineOtherVerbIncomplete},
			arrange: func(t *testing.T, h *harness) {
				applyChained(t, h, nil)
				h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
				result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
				if err == nil || result == nil || result.Receipt.State != "failed" || result.Receipt.Next != "destroy" {
					t.Fatalf("the failed removal = %+v (%v), want a receipt naming destroy", result, err)
				}
				h.capability.outcomes = nil
			},
			steps: []string{"bootwright destroy --context lab"}, next: "destroy",
		},
		{
			name: "a failed destroy with a lost block record",
			left: leftOut{apply: engineOtherVerbIncomplete},
			arrange: func(t *testing.T, h *harness) {
				failedChainedRemoval(t, h)
				lose(h, path.Join(currentOperation(t, h), "blocks", "charlie", "state.json"))
			},
			steps: []string{"bootwright destroy --context lab"}, next: "destroy",
		},
		{
			// bravo reads unknown as a superseding removal killed once its
			// resolution landed, before it recorded what that left, leaves it;
			// its block records give the removal unknown, so it is resolved
			// and continued, which reads every record.
			name: "a failed destroy holding an unknown block beside a lost block record",
			left: leftOut{apply: engineOtherVerbIncomplete, destroy: engineRecordsContradict},
			arrange: func(t *testing.T, h *harness) {
				failedChainedRemoval(t, h)
				removal := currentOperation(t, h)
				rewriteState(t, h, path.Join(removal, "blocks", "bravo", "state.json"), string(reconciliation.BlockUnknown))
				lose(h, path.Join(removal, "blocks", "charlie", "state.json"))
			},
			steps: []string{abandonContext}, next: "delete-context",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newPlannedHarness(t, chainedDefinitions())
			row.arrange(t, h)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil {
				t.Fatal(err)
			}
			next, previewed := "", reconciliation.Apply
			if status.Lifecycle != nil {
				next, previewed = status.Lifecycle.Next, reconciliation.Verb(status.Lifecycle.Verb)
			}
			if status.NextSteps == nil || !slices.Equal(status.NextSteps, row.steps) || next != row.next {
				t.Fatalf("status offers %q and names next %q, want %q and %q", status.NextSteps, next, row.steps, row.next)
			}
			requirePreviewDecidesIfOffered(t, h, previewed, row.steps, row.next, row.left)
			for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
				requireDecidesIfOffered(t, h, verb, offers(row.steps, verb), row.left)
			}
		})
	}
}

// Every plan, apply and destroy status offers names the context it read, so a
// copied step never acts on another context's object of the same name, and a
// continuation, resolution or replacement carries every token its own decision
// requires, so the step runs past authorization exactly as offered. A fresh
// plan names its own tokens, so the first apply and a removal offered beside
// an incomplete apply carry none.
func TestNextStepsCarryTheContextAndTheTokensTheirDecisionNeeds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	authorized := []string{reconciliation.AuthorizationDataLoss}
	applied := func(outcomes map[string]Result, stages ...string) func(*testing.T, *harness) {
		return func(t *testing.T, h *harness) {
			h.capability.outcomeFor = outcomes
			defer func() { h.capability.outcomeFor = nil }()
			result, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab-b", Authorizations: authorized, SkipConfirmation: true, Stages: stages})
			if result == nil || (err == nil) != (len(outcomes) == 0) {
				t.Fatalf("the apply = %+v (%v)", result, err)
			}
		}
	}
	continued := "bootwright apply --context lab-b"
	for _, row := range []struct {
		name    string
		arrange func(*testing.T, *harness)
		steps   []string
	}{
		{name: "an idle context", arrange: func(*testing.T, *harness) {}, steps: []string{"bootwright apply --dry-run --context lab-b", "bootwright apply --context lab-b"}},
		{name: "a paused apply", arrange: applied(nil, string(reconciliation.StageInfrastructureServices)), steps: []string{continued, "bootwright destroy --context lab-b"}},
		{name: "a failed apply", arrange: applied(map[string]Result{"charlie": {Outcome: reconciliation.OutcomeFailed}}), steps: []string{continued, "bootwright destroy --context lab-b"}},
		{name: "an unknown apply", arrange: applied(map[string]Result{"charlie": {Outcome: reconciliation.OutcomeUnknown}}), steps: []string{continued, "bootwright destroy --context lab-b"}},
		{
			name: "a failed destroy",
			arrange: func(t *testing.T, h *harness) {
				applied(nil)(t, h)
				h.capability.consumes = map[string][]string{"bravo": authorized}
				h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
				defer func() { h.capability.outcomes = nil }()
				if result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab-b", Authorizations: authorized, SkipConfirmation: true}); err == nil || result.Receipt.State != "failed" {
					t.Fatalf("the removal = %+v (%v)", result, err)
				}
			},
			steps: []string{"bootwright destroy --context lab-b --authorize " + unfixed},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			definitions := chainedDefinitions()
			definitions[1].Consumes = authorized
			h := newPlannedHarness(t, definitions)
			renamed(h, "lab-b")
			shown := shownBinding(t, h, "lab-b")
			steps := make([]string, len(row.steps))
			for index, step := range row.steps {
				steps[index] = strings.ReplaceAll(step, "@shown@", shown)
			}
			row.arrange(t, h)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: "lab-b"})
			if err != nil || !slices.Equal(status.NextSteps, steps) {
				t.Fatalf("status = %+v (%v), want steps %q", status, err, steps)
			}
			for _, step := range status.NextSteps {
				noBareAuthorization(t, step)
			}
			if status.Lifecycle == nil {
				return
			}
			verb := reconciliation.Verb(strings.Fields(status.NextSteps[0])[1])
			tokens := authorizeTokens(status.NextSteps[0])
			if len(tokens) != 0 {
				tokens = reviewed(tokens, shownBinding(t, h, "lab-b"))
				requireAuthorizedAs(t, h, verb, nil, authorizeMissing)
			}
			requireAuthorizedAs(t, h, verb, tokens, diagnostics.Stop{})
		})
	}
}

// requireAuthorizedAs runs verb in context lab-b with tokens under a declined
// confirmation: with the tokens its decision requires it presents its plan and
// asks, and without them it refuses with the stop before it presents anything.
func requireAuthorizedAs(t *testing.T, h *harness, verb reconciliation.Verb, tokens []string, left diagnostics.Stop) {
	t.Helper()
	requireAuthorizedIn(t, h, "lab-b", verb, tokens, left)
}

// requireAuthorizedIn is requireAuthorizedAs in the named context.
func requireAuthorizedIn(t *testing.T, h *harness, contextName string, verb reconciliation.Verb, tokens []string, left diagnostics.Stop) {
	t.Helper()
	h.confirmer.decline = true
	defer func() { h.confirmer.decline = false }()
	var err error
	if verb == reconciliation.Destroy {
		_, err = h.service.Destroy(context.Background(), DestroyRequest{ContextName: contextName, Authorizations: tokens})
	} else {
		_, err = h.service.Apply(context.Background(), ApplyRequest{ContextName: contextName, Authorizations: tokens})
	}
	if left.Code != "" {
		refusedAs(t, err, left)
	} else if err == nil || err.Error() != "declined" {
		t.Fatalf("the offered %s with %q = %v, want it to ask", verb, tokens, err)
	}
}

// completeRemoval leaves the context holding a completed destroy of what a
// completed apply realized, under pristine evidence.
func completeRemoval(t *testing.T, h *harness) {
	t.Helper()
	completeApply(t, h)
	if result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil || result.Receipt.State != "done" {
		t.Fatalf("the removal = %+v (%v)", result, err)
	}
	if !bytes.Equal(h.workspace.evidence, killPristine(t)) {
		t.Fatalf("the completed removal left evidence %q", h.workspace.evidence)
	}
}

// Where both verbs refuse and name a deletion of the context as the exit,
// status offers exactly the deletion that refusal names: over a lost index,
// over a completed removal holding a block that is not done, and over a lost
// frozen binding.
func TestStatusOffersTheDeletionItsRefusalNames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	refusals := map[string]diagnostics.Stop{
		"a lost index beside protected evidence":                                 engineUnindexedRecords,
		"a lost index beside pristine evidence":                                  engineUnindexedRecords,
		"a completed destroy holding a block not done beside pristine evidence":  destroyRecordsMissing,
		"a completed destroy holding a block not done beside protected evidence": destroyRecordsMissing,
		"a failed apply whose frozen binding is lost":                            engineBindingLost,
	}
	for name, arrange := range map[string]func(*testing.T) *harness{
		"a lost index beside protected evidence": func(t *testing.T) *harness {
			h := newPlannedHarness(t, chainedDefinitions())
			completeApply(t, h)
			lose(h, "index.json")
			return h
		},
		"a lost index beside pristine evidence": func(t *testing.T) *harness {
			h := newPlannedHarness(t, chainedDefinitions())
			completeRemoval(t, h)
			lose(h, "index.json")
			return h
		},
		"a completed destroy holding a block not done beside pristine evidence": func(t *testing.T) *harness {
			h := newPlannedHarness(t, chainedDefinitions())
			completeRemoval(t, h)
			lose(h, path.Join(currentOperation(t, h), "blocks", "bravo")+"/")
			return h
		},
		"a completed destroy holding a block not done beside protected evidence": func(t *testing.T) *harness {
			h := newPlannedHarness(t, chainedDefinitions())
			completeApply(t, h)
			h.binder.releaseErr = errors.New("the custody store cannot drop the binding")
			if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
				t.Fatal("a removal whose release failed reported success")
			}
			h.binder.releaseErr = nil
			lose(h, path.Join(currentOperation(t, h), "blocks", "bravo")+"/")
			return h
		},
		"a failed apply whose frozen binding is lost": func(t *testing.T) *harness {
			h := lostBindingStates()["a failed apply"](t)
			deleteBinding(t, h)
			return h
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || len(status.NextSteps) == 0 || !strings.HasPrefix(status.NextSteps[0], "bootwright context delete --name lab --purge") {
				t.Fatalf("status = %+v (%v)", status, err)
			}
			_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
			reported := refusedAs(t, err, refusals[name])
			if !containsCommand(reported.Remediation, status.NextSteps[0]) {
				t.Fatalf("status offers %q, the apply refused with %+v (%v)", status.NextSteps[0], reported, err)
			}
		})
	}
}

// refusedFirstAs is refusedAs for a refusal that carries further refusals
// before any effect beside the stop it leads with, as setup's does.
func refusedFirstAs(t *testing.T, err error, want diagnostics.Stop) {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != want.Code {
		t.Fatalf("reported %+v (%v), want a %s refusal first", reported, err, want.Code)
	}
	for _, item := range reported {
		if !refusedBeforeEffect(item.Code) {
			t.Fatalf("%s is no refusal before an effect", item.Code)
		}
	}
}

// leftOut is the stop each verb refuses with where status leaves it out.
type leftOut struct{ apply, destroy diagnostics.Stop }

func (l leftOut) of(t *testing.T, verb reconciliation.Verb) diagnostics.Stop {
	t.Helper()
	stop := l.apply
	if verb == reconciliation.Destroy {
		stop = l.destroy
	}
	if stop.Code == "" {
		t.Fatalf("no stop declared for the %s that status leaves out", verb)
	}
	return stop
}

// offers reports whether steps offer verb in the harness's context, with or
// without the tokens its decision requires.
func offers(steps []string, verb reconciliation.Verb) bool {
	command := "bootwright " + string(verb) + " --context " + testContextName
	return slices.ContainsFunc(steps, func(step string) bool {
		return step == command || strings.HasPrefix(step, command+" --authorize ")
	})
}

// containsCommand reports whether text names command whole, with no further
// flag after it.
func containsCommand(text, command string) bool {
	for offset := 0; ; {
		at := strings.Index(text[offset:], command)
		if at < 0 {
			return false
		}
		offset += at + len(command)
		if !strings.HasPrefix(text[offset:], " --") {
			return true
		}
	}
}

// Status offers setup in place of every step that the controller setup gates:
// beside no operation, the first apply claims the host only once its setup
// completed, and over an incomplete operation, a continuation or resolution
// that still has a block to run re-proves that setup first, and a fresh
// removal, a replacement included, proves it before it resolves or registers
// anything. A finalization is not held to it and stays offered. Each offered
// verb decides; each verb setup replaces refuses naming setup, before any
// effect.
func TestStatusOffersSetupWhereSetupGatesTheVerb(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	failedReceipt := func(h *harness) { h.workspace.controller.Prepared = false }
	for _, row := range []struct {
		name    string
		arrange func(*testing.T) *harness
		steps   []string
		gated   []reconciliation.Verb
		left    leftOut
	}{
		{
			name: "no controller record and no operation",
			arrange: func(t *testing.T) *harness {
				h := newHarness(t, "alpha")
				h.workspace.controller.Exists, h.workspace.controller.Initialized = false, false
				return h
			},
			steps: []string{"bootwright install"}, gated: []reconciliation.Verb{reconciliation.Apply},
		},
		{
			name: "a failed receipt and no operation",
			arrange: func(t *testing.T) *harness {
				h := newHarness(t, "alpha")
				failedReceipt(h)
				return h
			},
			steps: []string{"bootwright install"}, gated: []reconciliation.Verb{reconciliation.Apply},
		},
		{
			name: "a failed receipt over an unknown apply",
			arrange: func(t *testing.T) *harness {
				h := newHarness(t, "alpha")
				applyChained(t, h, map[string]Result{"alpha": {Outcome: reconciliation.OutcomeUnknown}})
				failedReceipt(h)
				return h
			},
			steps: []string{"bootwright install"}, gated: []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy},
		},
		{
			name: "a failed receipt over a lagging apply",
			arrange: func(t *testing.T) *harness {
				h, _ := laggingApply(t)
				failedReceipt(h)
				return h
			},
			steps: []string{"bootwright apply --context lab", "bootwright install"}, gated: []reconciliation.Verb{reconciliation.Destroy},
		},
		{
			name: "a failed receipt over a failed destroy",
			left: leftOut{apply: engineOtherVerbIncomplete},
			arrange: func(t *testing.T) *harness {
				h := newPlannedHarness(t, chainedDefinitions())
				failedChainedRemoval(t, h)
				failedReceipt(h)
				return h
			},
			steps: []string{"bootwright install"}, gated: []reconciliation.Verb{reconciliation.Destroy},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := row.arrange(t)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.NextSteps, row.steps) {
				t.Fatalf("status = %+v (%v), want steps %q", status, err, row.steps)
			}
			for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
				offered := offers(row.steps, verb)
				switch {
				case slices.Contains(row.gated, verb):
					requireSetupRefuses(t, h, verb)
				case offered && verb == reconciliation.Apply && status.Lifecycle != nil && status.Lifecycle.Next == "continue-apply":
					requireFinalizes(t, row.arrange(t))
				case offered || status.Lifecycle != nil:
					requireDecidesIfOffered(t, h, verb, offered, row.left)
				}
			}
		})
	}
}

// requireSetupRefuses runs verb confirmed over records whose continuation or
// first claim the controller setup gates. It refuses naming setup before any
// block runs, is probed or observed, and the context still holds the operation
// it held.
func requireSetupRefuses(t *testing.T, h *harness, verb reconciliation.Verb) {
	t.Helper()
	ctx := context.Background()
	held := currentOperation(t, h)
	applies, destroys, observes := len(h.capability.applies), len(h.capability.destroys), len(h.capability.observes)
	var err error
	if verb == reconciliation.Apply {
		_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	} else {
		_, err = h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	}
	reported := diagnostics.Of(err)
	if len(reported) != 1 || (reported[0].Code != "engine.controller-unprepared" && reported[0].Code != "engine.runtime-unprepared") ||
		!strings.Contains(reported[0].Remediation, "bootwright install") {
		t.Fatalf("the %s status replaces with setup = %+v (%v), want a refusal naming setup", verb, reported, err)
	}
	if len(h.capability.applies) != applies || len(h.capability.destroys) != destroys || len(h.capability.observes) != observes {
		t.Fatalf("the refused %s ran, removed or observed a block", verb)
	}
	if now := currentOperation(t, h); now != held {
		t.Fatalf("the refused %s left the context holding %q, not %q", verb, now, held)
	}
}

// requireFinalizes runs the apply status offers over an apply whose blocks are
// all done: it finalizes the apply without a block, an observation or a
// presented plan, whatever the controller setup reads.
func requireFinalizes(t *testing.T, h *harness) {
	t.Helper()
	h.reconfigure(func(c *TestConfig) { c.Options.Confirmer = nil })
	applies, observes, presented := len(h.capability.applies), len(h.capability.observes), len(h.presenter.presented)
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName})
	if err != nil || !result.Settled || result.Recovered != RecoveredFinalization || result.Receipt.State != "done" {
		t.Fatalf("the offered apply = %+v (%v)", result, err)
	}
	if len(h.capability.applies) != applies || len(h.capability.observes) != observes || len(h.presenter.presented) != presented {
		t.Fatal("the finalization ran, observed or presented something")
	}
}

// failedChainedRemoval removes charlie and then fails removing bravo, which
// records the removal failed with alpha still pending.
func failedChainedRemoval(t *testing.T, h *harness) {
	t.Helper()
	applyChained(t, h, nil)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("a removal whose block failed reported success")
	}
	h.capability.outcomes = nil
}

// requireDecidesIfOffered runs verb under a declined confirmation. Offered, it
// decides: it presents one plan and asks once. Left out, it refuses
// before it presents or asks. Either way it writes nothing.
func requireDecidesIfOffered(t *testing.T, h *harness, verb reconciliation.Verb, offered bool, left leftOut) {
	t.Helper()
	ctx := context.Background()
	before, mutations := untouchedOf(h), h.workspace.mutations
	presented, asked := len(h.presenter.presented), h.confirmer.asked
	h.confirmer.decline = true
	defer func() { h.confirmer.decline = false }()
	var err error
	if verb == reconciliation.Apply {
		_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName})
	} else {
		_, err = h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName})
	}
	decided := len(h.presenter.presented) == presented+1 && h.confirmer.asked == asked+1
	switch {
	case offered && (err == nil || err.Error() != "declined" || !decided):
		t.Fatalf("the offered %s did not decide: %v (presented %d, asked %d)", verb, err, len(h.presenter.presented)-presented, h.confirmer.asked-asked)
	case !offered:
		refusedFirstAs(t, err, left.of(t, verb))
		if len(h.presenter.presented) != presented || h.confirmer.asked != asked {
			t.Fatalf("the %s status leaves out = %v, want a refusal before it presents", verb, err)
		}
	}
	before.require(t, h)
	if h.workspace.mutations != mutations {
		t.Fatalf("the %s took the exclusive lock %d times", verb, h.workspace.mutations-mutations)
	}
}

// requirePreviewDecidesIfOffered holds a plan preview of verb to status: it
// decides where status offers verb, naming the next action status names, and
// refuses where status leaves it out.
func requirePreviewDecidesIfOffered(t *testing.T, h *harness, verb reconciliation.Verb, steps []string, next string, left leftOut) {
	t.Helper()
	before := untouchedOf(h)
	preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: verb, ContextName: testContextName})
	if offers(steps, verb) {
		if err != nil || preview.Verb != string(verb) || preview.Receipt.Next != next {
			t.Fatalf("the preview of the offered %s = %+v (%v), want one naming %q", verb, preview, err, next)
		}
	} else {
		refusedAs(t, err, left.of(t, verb))
	}
	before.require(t, h)
}

// Status and plan name what an incomplete operation calls for by one rule: a
// failed removal holding a block not done, an unknown one included, is
// replaced by a fresh removal; in any other operation a block that reads
// unknown is resolved before anything else, whatever state the operation
// records; and an operation whose blocks are all done is finalized by its own
// verb rather than resolved or replaced.
func TestStatusAndPlanNameTheSameNextAction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	unknownApply := func(t *testing.T, state reconciliation.OperationState) *harness {
		h := newHarness(t, "alpha")
		applyChained(t, h, map[string]Result{"alpha": {Outcome: reconciliation.OutcomeUnknown}})
		rewriteState(t, h, path.Join(currentOperation(t, h), "operation.json"), string(state))
		return h
	}
	for name, test := range map[string]struct {
		arrange func(*testing.T) *harness
		next    string
	}{
		"an unknown apply holding an unknown block": {
			arrange: func(t *testing.T) *harness { return unknownApply(t, reconciliation.OperationUnknown) }, next: "resolve",
		},
		"a running apply holding an unknown block": {
			arrange: func(t *testing.T) *harness { return unknownApply(t, reconciliation.OperationRunning) }, next: "resolve",
		},
		"an unknown apply whose blocks are all done":   {arrange: unknownApplyWithEveryBlockDone, next: "continue-apply"},
		"an unknown destroy whose blocks are all done": {arrange: unknownDestroyWithEveryBlockDone, next: "continue-destroy"},
		"a failed apply whose blocks are all done": {
			arrange: func(t *testing.T) *harness {
				h, _ := laggingApply(t)
				return h
			},
			next: "continue-apply",
		},
		"a failed destroy whose blocks are all done": {
			arrange: func(t *testing.T) *harness {
				h, _ := failedRemovalWithEveryBlockDone(t)
				return h
			},
			next: "continue-destroy",
		},
		"a failed destroy holding an unknown block": {
			arrange: func(t *testing.T) *harness {
				h, _ := failedRemovalResolvedAs(t, reconciliation.EffectUnknown, reconciliation.BlockUnknown)
				return h
			},
			next: "resolve",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := test.arrange(t)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || status.Lifecycle == nil {
				t.Fatalf("status = %+v (%v)", status, err)
			}
			preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Verb(status.Lifecycle.Verb), ContextName: testContextName})
			if err != nil {
				t.Fatal(err)
			}
			if status.Lifecycle.Next != test.next || preview.Receipt.Next != test.next {
				t.Fatalf("status names %q and plan %q, want %q", status.Lifecycle.Next, preview.Receipt.Next, test.next)
			}
		})
	}
}
