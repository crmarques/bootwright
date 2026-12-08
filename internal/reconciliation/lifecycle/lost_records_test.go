package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/contextguard"
)

const reviewWithStatus = "review its durable state with bootwright status --context lab"

// abandonContext is the one exit of a removal no removal continues or replaces.
const abandonContext = "bootwright context delete --name lab --purge --allow-orphans"

const uncontinuableRemoval = reviewWithStatus + "; no removal continues or replaces it, so the only exit is to delete the context with " + abandonContext + ", which abandons what it may still own"

// The exits of the record states neither verb acts on: deleting the context,
// acknowledging orphans unless its evidence is pristine, and over evidence the
// guard cannot read abandoning what that acknowledgement cannot list.
const (
	plainDeletion    = "delete the context with bootwright context delete --name lab --purge"
	orphanedDeletion = plainDeletion + " --allow-orphans, which abandons what it may still own"
	unlistedDeletion = "abandon the context with bootwright context delete --name lab --purge --allow-orphans, which cannot list what it may still own"
)

// requireRefused runs verb over what the harness holds and requires it to
// refuse with exactly message and remedy before it takes the exclusive lock,
// writes, binds, releases or reaches the host.
func requireRefused(t *testing.T, h *harness, verb reconciliation.Verb, want diagnostics.Stop, message, remedy string) {
	t.Helper()
	ctx := context.Background()
	before, mutations := untouchedOf(h), h.workspace.mutations
	var err error
	if verb == reconciliation.Apply {
		_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	} else {
		_, err = h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	}
	reported := refusedAs(t, err, want)
	if reported.Message != message || reported.Remediation != remedy {
		t.Fatalf("the %s = %+v (%v), want the refusal %q", verb, reported, err, message)
	}
	before.require(t, h)
	if h.workspace.mutations != mutations {
		t.Fatalf("the refused %s took the exclusive lock %d times", verb, h.workspace.mutations-mutations)
	}
}

// requirePreviewRefused holds a plan preview to the refusal of the verb it
// decides as.
func requirePreviewRefused(t *testing.T, h *harness, want diagnostics.Stop, message, remedy string) {
	t.Helper()
	before := untouchedOf(h)
	_, err := h.service.Plan(context.Background(), PlanRequest{Verb: dryRunVerb(h.service, testContextName), ContextName: testContextName})
	if reported := refusedAs(t, err, want); reported.Message != message || reported.Remediation != remedy {
		t.Fatalf("the preview = %+v (%v), want the refusal %q", reported, err, message)
	}
	before.require(t, h)
}

// requireStatusNames holds status to the contradictions a refusal named, in
// the order it named them.
func requireStatusNames(t *testing.T, h *harness, entries ...string) {
	t.Helper()
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(status.Contradictions, entries) {
		t.Fatalf("status names %q, want %q", status.Contradictions, entries)
	}
}

func unindexedDirectory(id string) string {
	return "the operation directory " + id + " lists block records"
}

// A lost index reads as no operation. The records beside it still name what
// the context's operations started, and the evidence what they left, so a
// fresh apply refuses rather than register beside them, a destroy refuses
// rather than settle over them whatever the evidence reads, and status names
// each of them as both refusals do. Both refusals name deleting the context as
// the exit, acknowledging orphans only beside evidence that is not pristine.
func TestAVerbOverALostIndexRefusesAndStatusNamesWhatNoIndexAccountsFor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, test := range map[string]struct {
		arrange func(*testing.T, *harness) []string
		remedy  string
	}{
		"after a completed removal, beside pristine evidence": {remedy: plainDeletion, arrange: func(t *testing.T, h *harness) []string {
			applied := completeApply(t, h)
			if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
			if !sameEvidence(h.workspace.evidence, killPristine(t)) {
				t.Fatalf("the completed removal left evidence %q", h.workspace.evidence)
			}
			directories := slices.Sorted(slices.Values([]string{applied, currentOperation(t, h)}))
			return []string{unindexedDirectory(directories[0]), unindexedDirectory(directories[1])}
		}},
		"after a completed apply": {remedy: orphanedDeletion, arrange: func(t *testing.T, h *harness) []string {
			applied := completeApply(t, h)
			return []string{"the mutation evidence reads applied and retained for " + applied, unindexedDirectory(applied)}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "alpha")
			entries := test.arrange(t, h)
			lose(h, "index.json")
			if currentOperation(t, h) != "" {
				t.Fatal("the lost index still names an operation")
			}
			h.capability.applies, h.capability.destroys = nil, nil
			requireStatusNames(t, h, entries...)
			message := "the context holds operation records or evidence that no index names: " + strings.Join(entries, ", ")
			requirePreviewRefused(t, h, engineUnindexedRecords, message, test.remedy)
			requireRefused(t, h, reconciliation.Apply, engineUnindexedRecords, message, test.remedy)
			requireRefused(t, h, reconciliation.Destroy, engineUnindexedRecords, message, test.remedy)
		})
	}
}

// A destroy completes only once every block of its plan is done, so a
// completed one holding a block that is not done, as a lost record reads,
// proves nothing removed that block's effect. Neither verb settles or plans
// over it: each refuses naming the block and, since the removal's completion
// left pristine evidence, a plain deletion of the context as the exit, and
// status names the block too.
func TestACompletedDestroyHoldingABlockNotDoneRefusesEitherVerb(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	completeApply(t, h)
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	removal := currentOperation(t, h)
	lose(h, path.Join(removal, "blocks", "bravo")+"/")
	requireStatusNames(t, h, "bravo (pending)")
	message := "the completed destroy " + removal + " records no block completion for these blocks, so nothing proves their effects removed: bravo (pending)"
	requirePreviewRefused(t, h, destroyRecordsMissing, message, plainDeletion)
	requireRefused(t, h, reconciliation.Apply, destroyRecordsMissing, message, plainDeletion)
	requireRefused(t, h, reconciliation.Destroy, destroyRecordsMissing, message, plainDeletion)
}

// The deletion a refusal names is the one the context guard admits, decided
// from the guard's own reading of the evidence, however the record is
// spelled: a plain deletion over evidence it reads as pristine, an
// acknowledged one over any other evidence it reads, and over evidence it
// cannot read the acknowledged deletion that cannot list what it abandons,
// the only one the context service then admits. Evidence of no bytes, as a
// ready context's store reads an absent file, is named absent or empty rather
// than an unrecognized record.
func TestTheDeletionARefusalNamesIsTheOneTheGuardAdmits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	unrecognized := "the mutation evidence reads an unrecognized record"
	for name, test := range map[string]struct{ evidence, remedy, entry string }{
		"respelled pristine evidence":  {`{"generation":1,"version":1,"operation":"none","ownership":"none"}` + "\n", unlistedDeletion, unrecognized},
		"evidence naming no operation": {`{"version":1,"generation":2,"operation":"applied","ownership":"retained"}` + "\n", unlistedDeletion, unrecognized},
		"evidence of no generation":    {`{"version":1,"operation":"none","ownership":"none"}` + "\n", unlistedDeletion, unrecognized},
		"corrupt evidence":             {`{`, unlistedDeletion, unrecognized},
		"unsupported evidence":         {`{"version":2,"operation":"none","ownership":"none"}` + "\n", unlistedDeletion, unrecognized},
		"absent or empty evidence":     {``, unlistedDeletion, "the mutation evidence is absent or empty"},
	} {
		disposition, err := (contextguard.Guard{}).Check(ctx, []byte(test.evidence), nil)
		admitted := orphanedDeletion
		switch {
		case err != nil:
			admitted = unlistedDeletion
		case disposition.Dispose:
			admitted = plainDeletion
		}
		if admitted != test.remedy {
			t.Fatalf("%s: the guard grants %+v (%v), so the remedy is %q, not %q", name, disposition, err, admitted, test.remedy)
		}
		t.Run(name+" beside no operation", func(t *testing.T) {
			h := newHarness(t, "alpha")
			h.workspace.evidence = []byte(test.evidence)
			requireStatusNames(t, h, test.entry)
			message := "the context holds operation records or evidence that no index names: " + test.entry
			requirePreviewRefused(t, h, engineUnindexedRecords, message, test.remedy)
			requireRefused(t, h, reconciliation.Apply, engineUnindexedRecords, message, test.remedy)
			requireRefused(t, h, reconciliation.Destroy, engineUnindexedRecords, message, test.remedy)
		})
		t.Run(name+" beside a completed destroy holding a block that is not done", func(t *testing.T) {
			h := newHarness(t, "alpha", "bravo")
			completeApply(t, h)
			if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
			removal := currentOperation(t, h)
			lose(h, path.Join(removal, "blocks", "bravo")+"/")
			h.workspace.evidence = []byte(test.evidence)
			message := "the completed destroy " + removal + " records no block completion for these blocks, so nothing proves their effects removed: bravo (pending)"
			requireRefused(t, h, reconciliation.Apply, destroyRecordsMissing, message, test.remedy)
			requireRefused(t, h, reconciliation.Destroy, destroyRecordsMissing, message, test.remedy)
		})
	}
}

// failedRemovalWithEveryBlockDone leaves a failed removal whose resolution
// proved alpha done before a kill.
func failedRemovalWithEveryBlockDone(t *testing.T) (*harness, string) {
	t.Helper()
	return failedRemovalResolvedAs(t, reconciliation.EffectCompleted, reconciliation.BlockDone)
}

// startRetry records the start of block's next attempt in operation and
// nothing after it, as an attempt whose executor died once its start landed
// leaves the block: running, with an attempt that recorded no outcome.
func startRetry(t *testing.T, h *harness, operation, block string) {
	t.Helper()
	ctx := context.Background()
	store := h.service.store(h.workspace.view())
	plan, err := store.ReadPlan(ctx, operation)
	if err != nil {
		t.Fatal(err)
	}
	frozen, found := plan.Block(block)
	if !found {
		t.Fatalf("the operation %s froze no block %s", operation, block)
	}
	if _, err := store.StartAttempt(ctx, operation, block, h.service.ranUnder(frozen)); err != nil {
		t.Fatal(err)
	}
}

// failedRemovalResolvedAs removes alpha with a removal that fails and is then
// left running, as a kill before it recorded the failure leaves it; continues
// it with a retry whose start lands and then reports a failure, which records
// the removal running beside alpha's running record, as its block records give
// it (F09-06); rewrites that record failed, which the generic finalization
// rule must still read; and then supersedes it
// with a removal whose resolution observes effect and lands alpha's record
// reading alpha, killed there, before it recorded what that proved.
func failedRemovalResolvedAs(t *testing.T, effect reconciliation.EffectState, alpha reconciliation.BlockState) (*harness, string) {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("a removal whose block failed reported success")
	}
	removal := currentOperation(t, h)
	record := path.Join(removal, "blocks", "alpha", "state.json")
	startRetry(t, h, removal, "alpha")
	if landed := string(h.workspace.area.files[record]); !strings.Contains(landed, `"state":"running","attempts":2`) {
		t.Fatalf("the retry start did not land: %s", landed)
	}
	requireRemovalRecords(t, h, removal, reconciliation.OperationFailed, reconciliation.BlockRunning)
	h.capability.observations = []Observation{{Effect: effect}}
	killed := false
	h.workspace.area.landing = func(_, _ string, files map[string][]byte) error {
		if strings.Contains(string(files[record]), `"state":"`+string(alpha)+`"`) {
			killed = true
			return errors.New("killed")
		}
		return nil
	}
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("a removal killed as its resolution landed reported success")
	}
	h.workspace.area.landing = nil
	if !killed {
		t.Fatal("the removal never resolved alpha")
	}
	// The removal's record lags its blocks, as one written before alpha's
	// resolution landed reads.
	rewriteState(t, h, path.Join(removal, "status.json"), string(reconciliation.OperationFailed))
	requireRemovalRecords(t, h, removal, reconciliation.OperationFailed, alpha)
	return h, removal
}

func requireRemovalRecords(t *testing.T, h *harness, removal string, state reconciliation.OperationState, alpha reconciliation.BlockState) {
	t.Helper()
	operation, states := durableOperation(t, h)
	if operation.ID != removal || operation.Verb != reconciliation.Destroy || operation.State != state ||
		!maps.Equal(states, map[string]reconciliation.BlockState{"alpha": alpha}) {
		t.Fatalf("the records read %s %s %s %v, want the removal %s %s with alpha %s", operation.ID, operation.Verb, operation.State, states, removal, state, alpha)
	}
}

// A failed removal whose blocks are all done has a record that lags them, as
// an unknown one does. The destroy finalizes it without a confirmation, a
// presented plan or another effect, releasing its bindings and publishing
// pristine evidence, and then settles; an apply still refuses the incomplete
// destroy.
func TestAFailedRemovalWhoseBlocksAreAllDoneIsFinalizedByTheDestroy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, removal := failedRemovalWithEveryBlockDone(t)
	requireStatusNames(t, h)
	before := untouchedOf(h)
	_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Message != "an incomplete destroy must be continued before another operation" {
		t.Fatalf("the apply = %+v (%v)", reported, err)
	}
	before.require(t, h)
	h.reconfigure(func(c *TestConfig) { c.Options.Confirmer = nil })
	destroys, observes, presented := len(h.capability.destroys), len(h.capability.observes), len(h.presenter.presented)
	result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName})
	if err != nil || !result.Settled || result.Recovered != RecoveredFinalization || result.Receipt.Operation != removal || result.Receipt.State != "done" {
		t.Fatalf("the destroy = %+v, %+v (%v)", result, diagnostics.Of(err), err)
	}
	requireRemovalRecords(t, h, removal, reconciliation.OperationDone, reconciliation.BlockDone)
	if !sameEvidence(h.workspace.evidence, killPristine(t)) || !slices.Equal(h.binder.released, []string{"bind-1"}) {
		t.Fatalf("the destroy left evidence %q and released %v", h.workspace.evidence, h.binder.released)
	}
	if len(h.capability.destroys) != destroys || len(h.capability.observes) != observes || len(h.presenter.presented) != presented {
		t.Fatal("the destroy ran or observed a block, or presented a plan")
	}
}

// A continuation refuses records that contradict what its operation started
// before it restores, raises or marks anything, and status names what it
// refuses: a block that lost its record beside an attempt of it, which a start
// would refuse only after the operation was marked running, including a first
// start interrupted as an attempt beside no block record.
func TestAContinuationOverContradictedRecordsRefusesBeforeItMarksItsOperation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, test := range map[string]struct {
		arrange func(*testing.T, *harness) string
		verb    reconciliation.Verb
		entry   string
		// named is what status names where it is more than the entry: what a
		// removal of the same records refuses too.
		named []string
	}{
		"a failed apply whose failed block lost its record": {
			arrange: func(t *testing.T, h *harness) string {
				applyChained(t, h, map[string]Result{"charlie": {Outcome: reconciliation.OutcomeFailed}})
				lose(h, path.Join(currentOperation(t, h), "blocks", "charlie", "state.json"))
				return currentOperation(t, h)
			},
			verb: reconciliation.Apply, entry: lostRecord("charlie"), named: []string{lostRecord("charlie"), failedWithoutFailure},
		},
		"a running apply whose first start was interrupted beside no block record": {
			arrange: func(t *testing.T, h *harness) string {
				interrupted := false
				h.workspace.area.landing = func(operation, target string, files map[string][]byte) error {
					if operation != "replace" || path.Base(target) != "state.json" || path.Base(path.Dir(target)) != "alpha" {
						return nil
					}
					if _, exists := files[path.Join(path.Dir(target), "attempt-000001.json")]; exists {
						interrupted = true
						return errors.New("interrupted")
					}
					return nil
				}
				if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
					t.Fatal("an interrupted start reported success")
				}
				h.workspace.area.landing = nil
				current := currentOperation(t, h)
				lose(h, path.Join(current, "blocks", "alpha", "state.json"))
				if !interrupted || !strings.Contains(string(h.workspace.area.files[path.Join(current, "blocks", "alpha", "attempt-000001.json")]), `"phase":"running"`) {
					t.Fatal("the interruption left no running attempt beside the lost block record")
				}
				return current
			},
			verb: reconciliation.Apply, entry: lostRecord("alpha"),
		},
		"a running destroy whose done block lost its record": {
			arrange: func(t *testing.T, h *harness) string {
				applyChained(t, h, nil)
				h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
				if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
					t.Fatal("a removal whose block failed reported success")
				}
				h.capability.outcomes = nil
				removal := currentOperation(t, h)
				leaveExecutorDead(t, h, "bravo")
				lose(h, path.Join(removal, "blocks", "charlie", "state.json"))
				return removal
			},
			verb: reconciliation.Destroy, entry: lostRecord("charlie"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, chainedDefinitions())
			current := test.arrange(t, h)
			h.capability.applies, h.capability.destroys, h.capability.observes = nil, nil, nil
			named := test.named
			if named == nil {
				named = []string{test.entry}
			}
			requireStatusNames(t, h, named...)
			message := "the incomplete " + string(test.verb) + " " + current + " holds records that contradict what it started, so it cannot be continued: " + test.entry
			remedy := reviewWithStatus
			if test.verb == reconciliation.Destroy {
				remedy = uncontinuableRemoval
			}
			requireRefused(t, h, test.verb, engineRecordsContradict, message, remedy)
			requirePreviewRefused(t, h, engineRecordsContradict, message, remedy)
		})
	}
}

// A block starts only once every dependency is done, and a done block never
// changes, so a dependency that reads anything but done beside a dependent
// that started contradicts the records, whatever it reads. A running block
// accounts for a failed apply only as the retry whose start landed and then
// failed, which counts the attempt it retried too; one that never retried
// cannot mask a failed block whose whole directory was lost. A removal refuses
// each, and status names it.
func TestARemovalRefusesADependencyNotDoneAndARunningBlockThatMasksALostFailure(t *testing.T) {
	t.Parallel()
	failed := map[string]Result{"charlie": {Outcome: reconciliation.OutcomeFailed}}
	rewritten := func(state reconciliation.BlockState) func(*testing.T, *harness) {
		return func(t *testing.T, h *harness) {
			applyChained(t, h, failed)
			rewriteState(t, h, path.Join(currentOperation(t, h), "blocks", "bravo", "state.json"), string(state))
		}
	}
	for name, test := range map[string]struct {
		definitions []reconciliation.BlockDefinition
		arrange     func(*testing.T, *harness)
		entry       string
	}{
		"a dependency rewritten failed while its dependent started": {
			definitions: chainedDefinitions(), arrange: rewritten(reconciliation.BlockFailed),
			entry: "bravo (failed, yet charlie, which depends on it, started)",
		},
		"a dependency rewritten running while its dependent started": {
			definitions: chainedDefinitions(), arrange: rewritten(reconciliation.BlockRunning),
			entry: "bravo (running, yet charlie, which depends on it, started)",
		},
		"a dependency rewritten unknown while its dependent started": {
			definitions: chainedDefinitions(), arrange: rewritten(reconciliation.BlockUnknown),
			entry: "bravo (unknown, yet charlie, which depends on it, started)",
		},
		"a running block beside a failed block whose directory was lost": {
			definitions: []reconciliation.BlockDefinition{definition("alpha"), definition("bravo")},
			arrange: func(t *testing.T, h *harness) {
				applyChained(t, h, map[string]Result{"bravo": {Outcome: reconciliation.OutcomeFailed}})
				leaveRunning(t, h, "alpha")
				lose(h, path.Join(currentOperation(t, h), "blocks", "bravo")+"/")
				if operation, states := durableOperation(t, h); operation.State != reconciliation.OperationFailed ||
					!maps.Equal(states, map[string]reconciliation.BlockState{"alpha": "running", "bravo": "pending"}) {
					t.Fatalf("the records read %s with %v", operation.State, states)
				}
			},
			entry: failedWithoutFailure,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, test.definitions)
			test.arrange(t, h)
			current := currentOperation(t, h)
			h.capability.applies, h.capability.destroys, h.capability.observes = nil, nil, nil
			requireRefused(t, h, reconciliation.Destroy, engineRecordsContradict, "the incomplete apply "+current+
				" holds records that contradict what it started, and a removal that skipped such a block would leave its effect in place: "+test.entry, reviewWithStatus)
			requireStatusNames(t, h, test.entry)
		})
	}
}

// An incomplete apply that records it started a block while no block record
// says so owns nothing its removal could take back. The removal refuses, and
// status names the operation it refuses over beside what else it contradicts.
func TestStatusNamesAnIncompleteApplyThatRecordsNoStartedBlock(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		outcome reconciliation.Outcome
		named   []string
	}{
		"an unknown apply": {outcome: reconciliation.OutcomeUnknown, named: []string{"the apply records unknown, yet no block of it started"}},
		"a failed apply":   {outcome: reconciliation.OutcomeFailed, named: []string{failedWithoutFailure, "the apply records failed, yet no block of it started"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "alpha")
			applyChained(t, h, map[string]Result{"alpha": {Outcome: test.outcome}})
			lose(h, path.Join(currentOperation(t, h), "blocks", "alpha")+"/")
			requireRefused(t, h, reconciliation.Destroy, engineRecordsContradict, "the operation this removal supersedes records no block it still owns", reviewWithStatus)
			requireStatusNames(t, h, test.named...)
		})
	}
}

// A failed removal holding a block not done is replaced by a fresh removal of
// what it has not proved gone, which reads no block record of it, so a record
// it lost contradicts nothing status offers: status names no contradiction
// beside the replacing destroy, and that destroy decides. A running removal,
// whose executor died with its block running, is resolved and continued,
// which reads every record, so its lost record is still named and nothing is
// offered.
func TestAFailedDestroysLostRecordIsNoContradiction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, test := range []struct {
		state          reconciliation.OperationState
		contradictions []string
		steps          []string
	}{
		{reconciliation.OperationFailed, []string{}, []string{"bootwright destroy --context lab"}},
		{reconciliation.OperationRunning, []string{lostRecord("charlie")}, []string{abandonContext}},
	} {
		t.Run(string(test.state), func(t *testing.T) {
			h := newPlannedHarness(t, chainedDefinitions())
			failedChainedRemoval(t, h)
			removal := currentOperation(t, h)
			if test.state != reconciliation.OperationFailed {
				leaveExecutorDead(t, h, "bravo")
			}
			lose(h, path.Join(removal, "blocks", "charlie", "state.json"))
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.Contradictions, test.contradictions) || !slices.Equal(status.NextSteps, test.steps) {
				t.Fatalf("status = %+v (%v), want contradictions %q and steps %q", status, err, test.contradictions, test.steps)
			}
			requireDecidesIfOffered(t, h, reconciliation.Destroy, offers(test.steps, reconciliation.Destroy), leftOut{destroy: engineRecordsContradict})
		})
	}
}

type inventoriedTestCapability struct{ *testCapability }

func (c inventoriedTestCapability) Apply(ctx context.Context, execution Execution) (Result, error) {
	result, err := c.testCapability.Apply(ctx, execution)
	if err == nil && execution.Block.ID == "charlie" {
		result.Evidence = json.RawMessage(`{"uid":"fixture-uid"}`)
	}
	return result, err
}

func (inventoriedTestCapability) OwnedClusterObjects(block reconciliation.Block, evidence json.RawMessage) []AddonClusterObject {
	if block.ID == "charlie" && len(evidence) != 0 {
		return []AddonClusterObject{{Kind: "Namespace", Name: "fixture", UID: "fixture-uid"}}
	}
	return nil
}

func TestStatusWithholdsAddonObjectsWhenRemovalRecordsAreLost(t *testing.T) {
	t.Parallel()
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "running removal", true: "unstarted replacement"}[replace], func(t *testing.T) {
			ctx := t.Context()
			h := newPlannedHarness(t, chainedDefinitions())
			h.reconfigure(func(c *TestConfig) {
				resolver := c.Capabilities.(testResolver)
				resolver.capability = inventoriedTestCapability{h.capability}
				c.Capabilities = resolver
			})
			read := func() *StatusResult {
				t.Helper()
				status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
				if err != nil {
					t.Fatal(err)
				}
				return status
			}
			applyChained(t, h, nil)
			if rows := read().AddonObjects; len(rows) != 1 {
				t.Fatalf("the completed apply reported %+v, want one add-on row", rows)
			}
			request := DestroyRequest{ContextName: testContextName, SkipConfirmation: true}
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
			if _, err := h.service.Destroy(ctx, request); err == nil {
				t.Fatal("the failed removal succeeded")
			}
			removal := currentOperation(t, h)
			lose(h, path.Join(removal, "blocks", "charlie", "state.json"))
			if rows := read().AddonObjects; len(rows) != 0 {
				t.Fatalf("the failed removal's missing record left unproved rows: %+v", rows)
			}
			if replace {
				stopped := false
				h.workspace.area.landing = func(_ string, target string, _ map[string][]byte) error {
					if path.Base(target) == "state.json" && strings.Contains(target, "/blocks/") {
						stopped = true
						return errors.New("interrupted before the replacement started a block")
					}
					return nil
				}
				_, err := h.service.Destroy(ctx, request)
				h.workspace.area.landing = nil
				if err == nil || !stopped || currentOperation(t, h) == removal {
					t.Fatalf("replacement did not register and stop before its first block: %v", err)
				}
			} else {
				leaveExecutorDead(t, h, "bravo")
			}
			status := read()
			if len(status.AddonObjects) != 0 || !replace && !slices.Contains(status.Contradictions, lostRecord("charlie")) {
				t.Fatalf("status reported %+v alongside %q", status.AddonObjects, status.Contradictions)
			}
		})
	}
}
