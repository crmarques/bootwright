package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

// lostBindingStates are the operations whose continuation or fresh removal
// reopens bind-1, the binding their apply froze, each holding the host
// reservation that apply took.
func lostBindingStates() map[string]func(*testing.T) *harness {
	ctx := context.Background()
	reserved := func(t *testing.T) *harness {
		h := newPlannedHarness(t, chainedDefinitions())
		h.capability.reservations = reservationOf("alpha")
		return h
	}
	return map[string]func(*testing.T) *harness{
		"a failed apply": func(t *testing.T) *harness {
			h := reserved(t)
			applyChained(t, h, map[string]Result{"charlie": {Outcome: reconciliation.OutcomeFailed}})
			return h
		},
		"a completed apply": func(t *testing.T) *harness {
			h := reserved(t)
			completeApply(t, h)
			return h
		},
		"a failed apply whose blocks are all done": func(t *testing.T) *harness {
			h := reserved(t)
			completeApply(t, h)
			leaveFailedWithEveryBlockDone(t, h)
			return h
		},
		"an unknown destroy": func(t *testing.T) *harness {
			h := reserved(t)
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
				t.Fatal("a removal whose block lost its outcome reported success")
			}
			h.capability.outcomes = nil
			return h
		},
		"a failed destroy": func(t *testing.T) *harness {
			h := reserved(t)
			failedChainedRemoval(t, h)
			return h
		},
	}
}

// finalizedRemovalStates are removals whose blocks are all done while their
// record lags, each naming bind-1 and holding the reservation an apply of alpha
// takes, which the failed one's harness is given since it declares none. Only a
// destroy acts on one, and it finalizes it, which reopens no binding.
func finalizedRemovalStates() map[string]func(*testing.T) *harness {
	return map[string]func(*testing.T) *harness{
		"a running destroy whose blocks are all done":  runningDestroyWithEveryBlockDone,
		"an unknown destroy whose blocks are all done": unknownDestroyWithEveryBlockDone,
		"a failed destroy whose blocks are all done": func(t *testing.T) *harness {
			h, _ := failedRemovalWithEveryBlockDone(t)
			h.workspace.reservations = reservationOf("alpha")
			return h
		},
	}
}

// runningDestroyWithEveryBlockDone applies alpha and removes it with a removal
// killed as it records itself done, after alpha's record of its removal
// landed, which is what a kill between the last outcome and the last write
// leaves.
func runningDestroyWithEveryBlockDone(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{destructive("alpha")})
	h.capability.consumes = map[string][]string{"alpha": dataLoss()}
	h.capability.reservations = reservationOf("alpha")
	if err := authorized(ctx, h.service, reconciliation.Apply); err != nil {
		t.Fatal(err)
	}
	applied, killed := currentOperation(t, h), false
	h.workspace.area.landing = func(operation, target string, files map[string][]byte) error {
		if operation != "replace" || path.Base(target) != "operation.json" || strings.HasPrefix(target, applied+"/") {
			return nil
		}
		if strings.Contains(string(files[path.Join(path.Dir(target), "blocks", "alpha", "state.json")]), `"state":"done"`) {
			killed = true
			return errors.New("killed")
		}
		return nil
	}
	if err := authorized(ctx, h.service, reconciliation.Destroy); err == nil {
		t.Fatal("a removal killed as it recorded itself done reported success")
	}
	h.workspace.area.landing = nil
	if !killed {
		t.Fatal("the removal never recorded itself done")
	}
	requireRecordedWithEveryBlockDone(t, h, reconciliation.Destroy, reconciliation.OperationRunning)
	return h
}

// deleteBinding leaves the keyring without bind-1, as an earlier defect or an
// operator's edit of it does, while the operation still names it.
func deleteBinding(t *testing.T, h *harness) {
	t.Helper()
	operation, _ := durableOperation(t, h)
	if !slices.Contains(operation.Bindings, "bind-1") || len(h.workspace.reservations) == 0 {
		t.Fatalf("the %s %s names %v beside reservations %v", operation.Verb, operation.State, operation.Bindings, h.workspace.reservations)
	}
	h.binder.lost = []string{"bind-1"}
}

// losePart keeps bind-1 listed while the version it binds lost its part file,
// which the local keyring reports as its artifact check does
// (internal/secrets/localkeyring/artifacts.go), as the command-level test over
// a real keyring observes.
func losePart(t *testing.T, h *harness) {
	t.Helper()
	deleteBinding(t, h)
	h.binder.lost = nil
	h.binder.unreadable = map[string]error{"bind-1": secretstore.Failure("store.corrupt", "referenced secret artifact is missing")}
}

// corruptListing leaves the keyring as a missing part file leaves the local
// one: every session it opens reads the artifacts first, so its listing fails
// exactly as a reopen of bind-1 does
// (internal/secrets/localkeyring/localkeyring.go).
func corruptListing(t *testing.T, h *harness) {
	t.Helper()
	losePart(t, h)
	h.binder.bindingsErr = secretstore.Failure("store.corrupt", "referenced secret artifact is missing")
}

// countedReopens counts every reopen of a binding, so a test proves a verb
// reopened none.
type countedReopens struct {
	*testBinder
	reopened int
}

func (b *countedReopens) Reopen(ctx context.Context, request custody.BindingRequest) ([]secretstore.BoundMaterial, error) {
	b.reopened++
	return b.testBinder.Reopen(ctx, request)
}

// Over an apply whose blocks are all done and whose frozen binding is lost,
// status offers that apply first: it finalizes the apply without reopening the
// binding. Status then offers the orphan-acknowledged deletion alone, because
// the removal that follows a completed apply reopens the binding.
func TestStatusOffersTheFinalizingApplyBeforeTheDeletionOfALostBinding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	exit := "bootwright context delete --name lab --purge --allow-orphans"
	h := lostBindingStates()["a failed apply whose blocks are all done"](t)
	deleteBinding(t, h)
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || len(status.Contradictions) != 1 || !slices.Equal(status.NextSteps, []string{"bootwright apply --context lab", exit}) {
		t.Fatalf("status = %+v (%v)", status, err)
	}
	counted := &countedReopens{testBinder: h.binder}
	h.reconfigure(func(c *TestConfig) {
		c.Binder = counted
		c.Options.Confirmer = nil
	})
	result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName})
	if err != nil || !result.Settled || result.Recovered != RecoveredFinalization || result.Receipt.State != "done" || counted.reopened != 0 {
		t.Fatalf("the offered apply = %+v (%v), reopening %d bindings", result, err, counted.reopened)
	}
	status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || len(status.Contradictions) != 1 || !slices.Equal(status.NextSteps, []string{exit}) {
		t.Fatalf("status after the finalization = %+v (%v)", status, err)
	}
}

// One keyring health reading decides status, a plan preview and both verbs
// over a binding the keyring no longer lists and over a listing that fails.
// A listing that fails reporting its material corrupt or undecryptable fails
// the reopen the same way, so every surface reads the frozen binding as lost,
// names it in the reopen's words and offers only the deletion. Any other
// failing listing leaves the keyring unavailable: the plan and both verbs
// refuse with the secret store's own failure before anything is presented,
// and status names that failure and offers the store's own remedy first and the
// deletion second, no verb.
func TestBindingHealthAgreesAcrossStatusPlanAndBothVerbs(t *testing.T) {
	t.Parallel()
	exit := []string{"bootwright context delete --name lab --purge --allow-orphans"}
	for name, test := range map[string]struct {
		lose   func(*testing.T, *harness)
		code   string
		why    string
		remedy string
	}{
		"a binding the keyring no longer lists": {lose: deleteBinding, code: "engine.binding-lost", why: "which the context's keyring no longer lists"},
		"a corrupt keyring": {lose: failListing("store.corrupt", "referenced secret artifact is missing"), code: "engine.binding-lost",
			why: "whose material the context's keyring cannot read: referenced secret artifact is missing"},
		"an undecryptable keyring": {lose: failListing("store.crypto", "secret material could not be decrypted"), code: "engine.binding-lost",
			why: "whose material the context's keyring cannot read: secret material could not be decrypted"},
		"a keyring whose key is unavailable": {lose: failListing("store.key-unavailable", "secret encryption key is missing or unsafe"), code: "secret.store.key-unavailable",
			remedy: "make the Secret store key or unlock session available and repeat the command"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			arrange := func(t *testing.T) *harness {
				h := lostBindingStates()["a failed apply"](t)
				test.lose(t, h)
				return h
			}
			h := arrange(t)
			operation, _ := durableOperation(t, h)
			report := reportOver(t, arrange)
			named := "the apply " + operation.ID + " (failed) froze the Secret binding bind-1, " + test.why + "; "
			if test.why == "" {
				named = "the context's keyring cannot list its Secret bindings (secret.store.key-unavailable: secret encryption key is missing or unsafe), so no verb reopens the Secret binding bind-1 the apply " + operation.ID + " (failed) froze"
			}
			offers := exit
			if test.remedy != "" {
				offers = append([]string{test.remedy}, exit...)
			}
			if len(report.Status.Contradictions) != 1 || !strings.HasPrefix(report.Status.Contradictions[0], named) || !slices.Equal(report.Status.NextSteps, offers) {
				t.Fatalf("status names %q and offers %q", report.Status.Contradictions, report.Status.NextSteps)
			}
			for verb, refused := range map[string]verbReport{"plan": report.Plan, "apply": report.Apply, "destroy": report.Destroy} {
				if refused.Code != test.code || refused.Presented != "" || test.why != "" && !strings.HasPrefix(refused.Message, named) {
					t.Fatalf("the %s = %+v", verb, refused)
				}
			}
		})
	}
}

// failListing leaves bind-1 listed by a keyring whose listing fails with code.
func failListing(code, message string) func(*testing.T, *harness) {
	return func(t *testing.T, h *harness) {
		t.Helper()
		deleteBinding(t, h)
		h.binder.lost = nil
		h.binder.bindingsErr = secretstore.Failure(code, message)
	}
}

// A continuation or fresh removal whose frozen binding the keyring no longer
// lists refuses before it is presented or confirmed, and one whose binding is
// listed but whose material cannot be read refuses the same way once it
// reopens it. Neither registers, runs, probes, releases a reservation or a
// binding, or writes a record, and a retry refuses identically. Restoring the
// keyring is one exit: the same verb then goes on.
func TestALostFrozenBindingRefusesEveryContinuationAndRemovalBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	reopens := map[string][]reconciliation.Verb{
		"a failed apply":                           {reconciliation.Apply, reconciliation.Destroy},
		"a completed apply":                        {reconciliation.Destroy},
		"a failed apply whose blocks are all done": {reconciliation.Destroy},
		"an unknown destroy":                       {reconciliation.Destroy},
		"a failed destroy":                         {reconciliation.Destroy},
	}
	for state, arrange := range lostBindingStates() {
		for _, loss := range []struct {
			name     string
			lose     func(*testing.T, *harness)
			why      string
			reopened bool
		}{
			{name: "a deleted binding", lose: deleteBinding, why: "which the context's keyring no longer lists"},
			{name: "a bound version whose part is missing", lose: losePart, reopened: true,
				why: "whose material the context's keyring cannot read: referenced secret artifact is missing"},
		} {
			for _, verb := range reopens[state] {
				t.Run(state+", "+loss.name+", "+string(verb), func(t *testing.T) {
					h := arrange(t)
					loss.lose(t, h)
					operation, _ := durableOperation(t, h)
					before := untouchedOf(h)
					var first diagnostics.Diagnostic
					for attempt := 1; attempt <= 3; attempt++ {
						presented, asked := len(h.presenter.presented), h.confirmer.asked
						var err error
						if verb == reconciliation.Apply {
							_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName})
						} else {
							_, err = h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName})
						}
						reported := diagnostics.Of(err)
						if len(reported) != 1 {
							t.Fatalf("attempt %d: want one diagnostic, got %+v (%v)", attempt, reported, err)
						}
						before.require(t, h)
						if attempt == 1 {
							first = reported[0]
						} else if !reflect.DeepEqual(reported[0], first) {
							t.Fatalf("attempt %d refused %+v, the first %+v", attempt, reported[0], first)
						}
						reached := 0
						if loss.reopened {
							reached = 1
						}
						if len(h.presenter.presented)-presented != reached || h.confirmer.asked-asked != reached {
							t.Fatalf("attempt %d presented %d plans and asked %d times", attempt, len(h.presenter.presented)-presented, h.confirmer.asked-asked)
						}
					}
					if first.Code != "engine.binding-lost" ||
						!strings.HasPrefix(first.Message, "the "+string(operation.Verb)+" "+operation.ID+" ("+string(operation.State)+") froze the Secret binding bind-1, "+loss.why+"; ") ||
						!strings.Contains(first.Message, "ArtifactServer/alpha") ||
						first.Remediation != "run bootwright context delete --name lab --purge --allow-orphans, which abandons the objects named here where they are: Bootwright supports no restore of a keyring" {
						t.Fatalf("the refusal = %+v", first)
					}
					h.binder.lost, h.binder.unreadable = nil, nil
					h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
					result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
					if err != nil || result.Receipt.State != "done" || len(h.workspace.reservations) != 0 || !slices.Contains(h.binder.released, "bind-1") {
						t.Fatalf("once the keyring is restored the destroy = %+v (%v), leaving %v and releasing %v", result, err, h.workspace.reservations, h.binder.released)
					}
				})
			}
		}
	}
}

// A binding the keyring listed when the verb decided and lost before the verb
// reopened it refuses at that reopen, the same way and still before any
// effect.
func TestABindingLostAfterItWasListedRefusesAtItsReopen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := lostBindingStates()["a failed apply"](t)
	h.reconfigure(func(c *TestConfig) {
		c.Binder = &listedThen{testBinder: h.binder, then: func() { h.binder.lost = []string{"bind-1"} }}
	})
	before, presented := untouchedOf(h), len(h.presenter.presented)
	_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "engine.binding-lost" ||
		!strings.Contains(reported[0].Message, "froze the Secret binding bind-1, which the context's keyring no longer lists; ") {
		t.Fatalf("the apply = %+v (%v)", reported, err)
	}
	before.require(t, h)
	if len(h.presenter.presented) != presented+1 {
		t.Fatalf("the apply presented %d plans before its reopen", len(h.presenter.presented)-presented)
	}
}

// Only an invocation that moved the context on releases a binding its
// operation names, so a removal decided before another one completed and
// released that binding reports the change rather than a lost binding.
func TestABindingAnotherRemovalReleasedSinceTheDecisionReportsTheChange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	completeApply(t, h)
	h.reconfigure(func(c *TestConfig) {
		c.Workspace = &readThen{testWorkspace: h.workspace, then: func() {
			if result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil || result.Receipt.State != "done" {
				t.Fatalf("the other destroy = %+v (%v)", result, err)
			}
		}}
	})
	_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "engine.plan-moved" ||
		!strings.HasPrefix(reported[0].Message, "the context changed after this command read it") ||
		strings.Contains(reported[0].Remediation, "--allow-orphans") {
		t.Fatalf("the destroy = %+v (%v)", reported, err)
	}
}

// A removal whose blocks are all done is finalized by its own destroy, which
// reopens no binding, so a binding the keyring no longer lists refuses nothing
// there: status names no contradiction and offers that destroy, which records
// the removal done, releases its reservation and publishes pristine evidence
// without a confirmation or a presented plan, and a repeated destroy settles.
func TestALostBindingLeavesARemovalWhoseBlocksAreAllDoneToItsDestroy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for state, arrange := range finalizedRemovalStates() {
		t.Run(state, func(t *testing.T) {
			h := arrange(t)
			deleteBinding(t, h)
			removal := currentOperation(t, h)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || len(status.Contradictions) != 0 || !slices.Equal(status.NextSteps, []string{"bootwright destroy --context lab"}) {
				t.Fatalf("status = %+v (%v)", status, err)
			}
			h.reconfigure(func(c *TestConfig) { c.Options.Confirmer = nil })
			destroys, observes, presented := len(h.capability.destroys), len(h.capability.observes), len(h.presenter.presented)
			result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName})
			if err != nil || !result.Settled || result.Recovered != RecoveredFinalization || result.Receipt.Operation != removal || result.Receipt.State != "done" {
				t.Fatalf("the destroy = %+v, %+v (%v)", result, diagnostics.Of(err), err)
			}
			requireRecordedWithEveryBlockDone(t, h, reconciliation.Destroy, reconciliation.OperationDone)
			if !bytes.Equal(h.workspace.evidence, killPristine(t)) || len(h.workspace.reservations) != 0 {
				t.Fatalf("the destroy left evidence %q and reservations %v", h.workspace.evidence, h.workspace.reservations)
			}
			if len(h.capability.destroys) != destroys || len(h.capability.observes) != observes || len(h.presenter.presented) != presented {
				t.Fatal("the destroy ran or observed a block, or presented a plan")
			}
			if status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil ||
				len(status.Contradictions) != 0 || !slices.Equal(status.NextSteps, []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab"}) {
				t.Fatalf("status after the destroy = %+v (%v)", status, err)
			}
			if repeated, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName}); err != nil || !repeated.Settled || repeated.Recovered != "" {
				t.Fatalf("the repeated destroy = %+v (%v)", repeated, err)
			}
		})
	}
}

// A lost frozen binding has a golden of what status, a plan preview and both
// verbs report over each operation that names it. Status names the operation
// and the binding, and offers the deletion that abandons what it owns, after
// the apply that finalizes an apply whose blocks are all done; a plan
// previewing the verb refuses as that verb does. A binding still listed whose
// material cannot be read is found only when a verb reopens it, unless the
// listing itself fails as that reopen would. A removal whose blocks are all
// done is left to the destroy that finalizes it.
func TestALostFrozenBindingMatchesItsGolden(t *testing.T) {
	t.Parallel()
	variants := map[string]func(*testing.T) *harness{}
	for _, states := range []map[string]func(*testing.T) *harness{lostBindingStates(), finalizedRemovalStates()} {
		for state, arrange := range states {
			variants[state+" whose binding is deleted"] = func(t *testing.T) *harness {
				h := arrange(t)
				deleteBinding(t, h)
				return h
			}
		}
	}
	variants["a failed apply whose bound version lost a part"] = func(t *testing.T) *harness {
		h := lostBindingStates()["a failed apply"](t)
		losePart(t, h)
		return h
	}
	variants["a failed apply whose keyring listing fails"] = func(t *testing.T) *harness {
		h := lostBindingStates()["a failed apply"](t)
		corruptListing(t, h)
		return h
	}
	variants["a failed apply whose keyring key is unavailable"] = func(t *testing.T) *harness {
		h := lostBindingStates()["a failed apply"](t)
		failListing("store.key-unavailable", "secret encryption key is missing or unsafe")(t, h)
		return h
	}
	reports := map[string]recordStateReport{}
	for variant, arrange := range variants {
		reports[variant] = reportOver(t, arrange)
	}
	data, err := json.Marshal(reports)
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "lifecycle-lost-binding", withoutIdentities(data), false)
}

// A transition that reopens no frozen binding never reads the keyring's
// listing, so the first apply of a context goes on while that listing fails.
func TestAnApplyReopeningNoBindingIgnoresAnUnavailableKeyring(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	h.binder.bindingsErr = secretstore.Failure("store.key-unavailable", "secret encryption key is missing or unsafe")
	result, err := apply(h)
	if err != nil || result.Receipt.State != "done" {
		t.Fatalf("the first apply = %+v (%+v)", result, diagnostics.Of(err))
	}
}

// A keyring listing that fails with no diagnostic of its own refuses as the
// secret store's failure, with the store's remedy and the abandon, and a
// failure that reports several diagnostics keeps every one after the first.
func TestAnUnavailableKeyringAlwaysRefusesWithACodeAndKeepsEveryDiagnostic(t *testing.T) {
	t.Parallel()
	plain := unavailableKeyring("lab", errors.New("listing failed"))
	reported := diagnostics.Of(plain)
	want := "run bootwright secret check --context lab to see which Secrets are usable, or run bootwright context delete --name lab --purge --allow-orphans, which abandons what the operation owns where it is"
	if len(reported) != 1 || reported[0].Code != "secret.store" || reported[0].Remediation != want {
		t.Fatalf("a plain listing failure refuses with %+v", reported)
	}
	several := &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{
		{Severity: "error", Code: "secret.store.conflict", Message: "the store changed"},
		{Severity: "error", Code: "secret.store", Message: "a second cause"},
	}}
	if reported := diagnostics.Of(unavailableKeyring("lab", several)); len(reported) != 2 || reported[1].Message != "a second cause" {
		t.Fatalf("a listing failure with two diagnostics refuses with %+v", reported)
	}
}
