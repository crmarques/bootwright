package lifecycle

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// The state owner's tables, and the file that declares each vocabulary a table
// must cover, both read from this package's directory.
const (
	transitionSpec = "../../../specs/state-reconciliation.md"
	stateSource    = "../state.go"
)

// TestTransitionTablesMatchSpec drives the transition code with every row of
// the state owner's tables and requires each table to cover its whole
// vocabulary, or for the state machine every durable state the test knows, so
// a row added, removed or changed on either side fails here.
func TestTransitionTablesMatchSpec(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(transitionSpec)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	for name, check := range map[string]func(*testing.T, []string){
		"state machine":              checkStateMachine,
		"base transition rules":      checkTransitionRules,
		"base transition matrix":     checkBaseTransitionMatrix,
		"attempt outcomes":           checkAttemptOutcomes,
		"outcome join":               checkOutcomeJoin,
		"resolution outcomes":        checkResolutionOutcomes,
		"removal checks":             checkRemovalChecks,
		"block transitions":          checkBlockTransitions,
		"operation state precedence": checkOperationPrecedence,
		"every table is read":        checkEveryTableRead,
	} {
		t.Run(name, func(t *testing.T) { check(t, lines) })
	}
}

func checkTransitionRules(t *testing.T, lines []string) {
	rows := specTable(t, lines, "### Base transition rules", "Rule", "Transition", "When")
	if len(rows) != len(transitionRules) {
		t.Fatalf("the spec has %d base transition rules, and the classifier has %d", len(rows), len(transitionRules))
	}
	for i, rule := range transitionRules {
		if rows[i][0] != "`"+rule.id+"`" || rows[i][1] != "`"+string(rule.kind)+"`" {
			t.Errorf("rule %d is %s → %s in Go and %s → %s in the spec", i+1, rule.id, rule.kind, rows[i][0], rows[i][1])
		}
	}
}

func checkBaseTransitionMatrix(t *testing.T, lines []string) {
	rows := specTable(t, lines, "### Base transition matrix", "Standing", "Apply rule", "Destroy rule")
	standings := map[string]standing{"empty": {}}
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		for _, state := range declaredValues(t, "OperationState") {
			pending := state != string(reconciliation.OperationDone)
			standings[string(verb)+" "+state] = standing{
				held: true, verb: verb, state: reconciliation.OperationState(state),
				pending: pending, unknown: state == string(reconciliation.OperationUnknown),
			}
		}
	}
	standings["apply done, additive"] = standing{held: true, verb: reconciliation.Apply, state: reconciliation.OperationDone, additive: true}
	standings["destroy done, pending blocks"] = standing{held: true, verb: reconciliation.Destroy, state: reconciliation.OperationDone, pending: true}
	standings["destroy done, finalization owed"] = standing{held: true, verb: reconciliation.Destroy, state: reconciliation.OperationDone, finalizing: true}
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		for _, state := range []reconciliation.OperationState{reconciliation.OperationRunning, reconciliation.OperationUnknown, reconciliation.OperationFailed} {
			standings[string(verb)+" "+string(state)+", blocks settled"] = standing{held: true, verb: verb, state: state}
		}
	}
	seen, rules := map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		name := row[0]
		facts, ok := standings[name]
		if !ok {
			t.Errorf("undeclared standing %q", name)
			continue
		}
		cover(t, seen, name)
		for column, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
			rule := matchingTransition(verb, facts)
			if want := specCode(t, row[column+1]); rule.id != want {
				t.Errorf("%s on %s selected %q, want %q", verb, name, rule.id, want)
			}
			rules[rule.id] = true
		}
	}
	for name := range standings {
		if !seen[name] {
			t.Errorf("missing standing %q", name)
		}
	}
	for _, rule := range transitionRules {
		if !rules[rule.id] {
			t.Errorf("transition rule %q has no reachable matrix cell", rule.id)
		}
	}
}

// stateMachineCase is one durable state a state-machine row covers, reached
// through the engine's own journeys, and the decision each verb takes over it.
type stateMachineCase struct {
	arrange        func(*testing.T, *harness)
	apply, destroy string
	staged         string
	floor          reconciliation.Stage
	lower, higher  string
	lowerWidens    bool
	clusters       []string
	other          string
	dryRun         reconciliation.Verb
	next           string
	reopens        bool
	finalizes      bool
	shown          previewShape
}

type previewShape struct {
	refused, continuation, finalizes bool
	next                             string
}

var refused = previewShape{refused: true}

// refuses is the decision of a verb that refuses with stop.
func refuses(stop diagnostics.Stop) string { return "refuse " + stop.Code }

func continuing(next string) previewShape { return previewShape{continuation: true, next: next} }

func finalizing(next string) previewShape {
	return previewShape{continuation: true, finalizes: true, next: next}
}

func planning(next string) previewShape { return previewShape{next: next} }

type stateMachineRow struct {
	transition string
	cases      map[string]stateMachineCase
}

const restoringTransition = "the row of that apply's state: `apply` continues it; `destroy` starts a fresh destroy of what the context owns, the steps it started and every step it keeps; `destroy --from-stage` starts a fresh staged destroy of what the context owns, which also takes back the steps it never started"

const stagedUnfinishedTransition = "the row of that destroy's state, at the stage and clusters it froze: `destroy`, or `destroy --from-stage` at that stage with those clusters, continues it, or replaces a failed one with a fresh staged destroy of what it has not removed; `destroy --from-stage` at an earlier stage, or naming more clusters or none, replaces it with a fresh staged destroy of what the context still owns, [widening](#staged-destroy) it and resolving its unproved blocks first; at a later stage, or naming clusters that leave out one it froze, it refuses"

const exitByDeletion = "none: `apply` and `destroy`, with or without `--stage` or `--from-stage`, refuse, naming `context delete --purge`, with `--allow-orphans` unless the evidence is pristine, which cannot list what it abandons over evidence the guard cannot read"

// stateMachineRows is what each row of the state machine means, keyed by the
// durable state it names: the exact transition it states, and the durable
// states it covers with the decision each verb takes there. A decision is
// "fresh apply" or "fresh destroy" for a registration, "add" for an additive
// apply, "continue" for a
// continuation or resolution of the operation itself, "finalize", "settle",
// "release" for what an interrupted registration left, or "refuse".
func stateMachineRows() map[string]stateMachineRow {
	ctx := context.Background()
	destroyed := func(t *testing.T, h *harness) {
		completeApply(t, h)
		if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
	}
	failed := func(block string, outcome reconciliation.Outcome) func(*testing.T, *harness) {
		return func(t *testing.T, h *harness) { applyChained(t, h, map[string]Result{block: {Outcome: outcome}}) }
	}
	return map[string]stateMachineRow{
		"no operation, or completed destroy": {
			transition: "start a fresh apply; a `destroy`, with or without `--from-stage`, settles without effect, over no operation first releasing what an interrupted registration left",
			cases: map[string]stateMachineCase{
				"no operation": {arrange: func(*testing.T, *harness) {}, apply: "fresh apply", staged: "settle", floor: reconciliation.StageClusters, destroy: "settle", dryRun: reconciliation.Apply, next: "", shown: planning("apply")},
				"no operation beside what an interrupted registration left": {
					arrange: func(t *testing.T, h *harness) {
						h.workspace.evidence = evidenceBytes(t, reconciliation.Apply, reconciliation.OperationRunning)
					},
					apply: "fresh apply", staged: "release", floor: reconciliation.StageClusters, destroy: "release", dryRun: reconciliation.Apply, next: "", shown: planning("apply"),
				},
				"a completed destroy": {arrange: destroyed, apply: "fresh apply", staged: "settle", floor: reconciliation.StageClusters, destroy: "settle", dryRun: reconciliation.Apply, next: "none", shown: planning("apply")},
			},
		},
		"no operation beside evidence or records no index accounts for": {
			transition: exitByDeletion,
			cases: map[string]stateMachineCase{
				"a lost index beside a completed apply": {
					arrange: func(t *testing.T, h *harness) { completeApply(t, h); lose(h, "index.json") },
					apply:   refuses(engineUnindexedRecords), staged: refuses(engineUnindexedRecords), floor: reconciliation.StageClusters, destroy: refuses(engineUnindexedRecords), dryRun: reconciliation.Apply, next: "", shown: refused,
				},
				"a lost index beside a completed removal": {
					arrange: func(t *testing.T, h *harness) { destroyed(t, h); lose(h, "index.json") },
					apply:   refuses(engineUnindexedRecords), staged: refuses(engineUnindexedRecords), floor: reconciliation.StageClusters, destroy: refuses(engineUnindexedRecords), dryRun: reconciliation.Apply, next: "", shown: refused,
				},
				"no operation beside evidence the guard cannot read": {
					arrange: func(_ *testing.T, h *harness) { h.workspace.evidence = []byte("{") },
					apply:   refuses(engineUnindexedRecords), staged: refuses(engineUnindexedRecords), floor: reconciliation.StageClusters, destroy: refuses(engineUnindexedRecords), dryRun: reconciliation.Apply, next: "", shown: refused,
				},
			},
		},
		"completed destroy holding a block that is not `done`": {
			transition: exitByDeletion,
			cases: map[string]stateMachineCase{
				"a completed destroy that lost a block record": {
					arrange: func(t *testing.T, h *harness) {
						destroyed(t, h)
						lose(h, path.Join(currentOperation(t, h), "blocks", "charlie")+"/")
					},
					apply: refuses(destroyRecordsMissing), staged: refuses(destroyRecordsMissing), floor: reconciliation.StageClusters, destroy: refuses(destroyRecordsMissing), dryRun: reconciliation.Apply, next: "none", shown: refused,
				},
				"a completed staged destroy that lost a block record": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						stagedDestroy(t, h, reconciliation.StageClusters)
						lose(h, path.Join(currentOperation(t, h), "blocks", "charlie")+"/")
					},
					apply: refuses(destroyRecordsMissing), staged: refuses(destroyRecordsMissing), floor: reconciliation.StageClusters, destroy: refuses(destroyRecordsMissing), dryRun: reconciliation.Apply, next: "none", shown: refused,
				},
			},
		},
		"apply running": {
			transition: "continue that exact apply, or start a fresh destroy of the blocks it started; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done`",
			cases: map[string]stateMachineCase{
				"an apply whose executor died": {
					arrange: func(t *testing.T, h *harness) {
						failed("alpha", reconciliation.OutcomeFailed)(t, h)
						leaveExecutorDead(t, h, "alpha")
					},
					apply: "continue", staged: refuses(destroyStageKeepsUnfinished), floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Apply, next: "resolve", reopens: true, shown: continuing("resolve"),
				},
			},
		},
		"apply failed": {
			transition: "continue that exact apply, or start a fresh destroy of the blocks it started; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done`",
			cases: map[string]stateMachineCase{
				"an apply whose last block failed": {arrange: failed("charlie", reconciliation.OutcomeFailed), apply: "continue", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Apply, next: "continue-apply", reopens: true, shown: continuing("continue-apply")},
			},
		},
		"apply failed, every block `done`": {
			transition: "an `apply` finalizes it, recording it `done` and publishing its implied evidence, or start a fresh destroy of its whole frozen plan; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done`",
			cases: map[string]stateMachineCase{
				"an apply whose record lags its blocks": {
					arrange: func(t *testing.T, h *harness) { completeApply(t, h); leaveFailedWithEveryBlockDone(t, h) },
					apply:   "finalize", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Apply, next: "continue-apply", reopens: true, finalizes: true, shown: finalizing("continue-apply"),
				},
			},
		},
		"apply paused": {
			transition: "continue that exact apply under any stage selection, or start a fresh destroy of the blocks it started; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done`",
			cases: map[string]stateMachineCase{
				"an apply paused at a stage boundary": {
					arrange: func(t *testing.T, h *harness) {
						applyChained(t, h, nil, string(reconciliation.StageInfrastructureServices))
					},
					apply: "continue", staged: "settle", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Apply, next: "continue-apply", reopens: true, shown: continuing("continue-apply"),
				},
			},
		},
		"apply unknown": {
			transition: "continue it, resolving every unproved block first and then retrying what resolution leaves `failed` (D146), or start a fresh destroy of the blocks it started, which resolves them first; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done`",
			cases: map[string]stateMachineCase{
				"an apply whose last block lost its outcome": {arrange: failed("charlie", reconciliation.OutcomeUnknown), apply: "continue", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Apply, next: "resolve", reopens: true, shown: continuing("resolve")},
			},
		},
		"apply done": {
			transition: "start a fresh destroy of its whole frozen plan and its predecessors', which first resolves every unproved block; an `apply` of the unchanged input settles without effect, an [inert edit](#change-after-apply) settles with a zero-step record, an input that only adds add-on instances or a CephSignOn starts an [additive apply](#additive-apply), and apply refuses other changed input; it also refuses while a block of these plans is not `done`, naming that destroy and `context delete --purge`; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done`",
			cases: map[string]stateMachineCase{
				"a completed apply": {arrange: func(t *testing.T, h *harness) { completeApply(t, h) }, apply: "settle", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy")},
				"a completed apply under an input that only adds an instance": {
					arrange: additiveOver(false), apply: "add", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Apply, next: "none", reopens: true, shown: planning("apply"),
				},
				"a completed restoring apply": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						stagedDestroy(t, h, reconciliation.StageClusters)
						completeApply(t, h)
					},
					apply: "settle", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed additive apply": {
					arrange: additiveOver(true), apply: "settle", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under an input that mixes an addition with a change": {
					arrange: additiveMixed, apply: refuses(applyInputChanged), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under a changed input": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						h.service = publishEdit(t, h.workspace, h.service)
					},
					apply: refuses(applyInputChanged), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under an input that adds an object": {
					arrange: changedOver(diffState(servers("v1", "alpha", "bravo", "charlie", "delta")...)),
					apply:   refuses(applyInputChanged), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under an input that changes an object": {
					arrange: changedOver(diffState(append(servers("v1", "alpha", "bravo"), serverObject("charlie", "v2"))...)),
					apply:   refuses(applyInputChanged), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under an input that removes an object": {
					arrange: changedOver(diffState(servers("v1", "alpha", "bravo")...)),
					apply:   refuses(applyInputChanged), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under an input whose bytes changed but declare the same objects": {
					arrange: changedOver(diffState(servers("v1", "alpha", "bravo", "charlie")...)),
					apply:   "settle", staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under an input that no longer compiles": {
					arrange: changedOver(nil),
					apply:   refuses(applyInputChanged), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply under another build": {
					arrange: func(t *testing.T, h *harness) {
						changedOver(diffState(servers("v1", "alpha", "bravo")...))(t, h)
						otherBuilds()[0].switchTo(h)
					},
					apply: refuses(applyInputChanged), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
				"a completed apply that lost a block record": {
					arrange: func(t *testing.T, h *harness) {
						lose(h, path.Join(completeApply(t, h), "blocks", "charlie")+"/")
					},
					apply: refuses(applyRecordsMissing), staged: "fresh destroy", floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "none", reopens: true, shown: planning("destroy"),
				},
			},
		},
		"destroy running": {
			transition: "continue that exact destroy, or, under a relaxation its frozen plan does not hold, start a fresh destroy of what it has not removed, which resolves every unproved block first; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it",
			cases: map[string]stateMachineCase{
				"a removal whose executor died": {
					arrange: func(t *testing.T, h *harness) {
						failedChainedRemoval(t, h)
						leaveExecutorDead(t, h, "bravo")
					},
					apply: refuses(engineOtherVerbIncomplete), staged: refuses(destroyStageChanged), floor: reconciliation.StageClusters, destroy: "continue", dryRun: reconciliation.Destroy, next: "resolve", reopens: true, shown: continuing("resolve"),
				},
			},
		},
		"destroy paused": {
			transition: "continue that exact destroy, or, under a relaxation its frozen plan does not hold, start a fresh destroy of what it has not removed, which resolves every unproved block first; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it; one paused on a source proof a keep-going destroy deferred admits the blocks it holds only once that proof reads positive, and an [abandoned removal](#abandoned-removal) ends it without that proof",
			cases: map[string]stateMachineCase{
				"a removal paused at the online boundary": {
					arrange: func(t *testing.T, h *harness) {
						h.capability.definitions = []reconciliation.BlockDefinition{
							stagedDefinition("host", reconciliation.StageSubstrates),
							stagedDefinition("machine", reconciliation.StageMachines, "host"),
							stagedDefinition("installation", reconciliation.StageClusters, "machine"),
							stagedDefinition("storage", reconciliation.StageClusters, "installation"),
						}
						h.reconfigure(func(c *TestConfig) {
							c.Capabilities = testResolver{capability: &onlineTestCapability{testCapability: h.capability, online: map[string]bool{"storage": true}, runsOn: map[string][]string{"storage": {"machine"}}}}
						})
						completeApply(t, h)
						h.capability.quiescence = map[string]Quiescence{"machine": {State: Live, Reason: "its domain is running"}}
						if result, err := destroy(h); firstCode(err) != "destroy.in-use" || result == nil || result.Receipt.State != string(reconciliation.OperationPaused) {
							t.Fatalf("online boundary = %+v (%v)", result, err)
						}
					},
					apply: refuses(engineOtherVerbIncomplete), staged: refuses(destroyStageChanged), floor: reconciliation.StageClusters, destroy: "continue", dryRun: reconciliation.Destroy, next: "continue-destroy", reopens: true, shown: continuing("continue-destroy"),
				},
			},
		},
		"destroy failed": {
			transition: "start a fresh destroy of what it has not removed; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it",
			cases: map[string]stateMachineCase{
				"a removal whose block failed": {arrange: failedChainedRemoval, apply: refuses(engineOtherVerbIncomplete), staged: refuses(destroyStageChanged), floor: reconciliation.StageClusters, destroy: "fresh destroy", dryRun: reconciliation.Destroy, next: "destroy", reopens: true, shown: planning("destroy")},
			},
		},
		"staged destroy done (trimmed)": {
			transition: "every block is `done`; `apply` starts a [restoring apply](#restoring-apply), which refuses an input or build that would change a step the context keeps, that declares a step no staged destroy took back, or that drops a taken-back step reading a kept step's produced output, and then the preview and next action name `destroy`; an input that declares none of the taken-back steps settles; `destroy` starts a fresh destroy of what the context still owns, which replaces the staged destroy; `destroy --from-stage` settles without effect when what the staged destroy froze covers it, at the same or a later stage naming the clusters it froze, a subset of them, or none when it froze none, and otherwise starts a fresh staged destroy of what the context still owns, which replaces it; `context update` is admitted, since the context guard allows an update over `{none, retained}` and refuses disposal over its retained ownership, which the staged destroy keeps for the steps the context keeps",
			cases: map[string]stateMachineCase{
				"a staged destroy from the clusters stage": {
					arrange: func(t *testing.T, h *harness) {
						h.capability.definitions[1].Stage = reconciliation.StageMachines
						completeApply(t, h)
						stagedDestroy(t, h, reconciliation.StageClusters)
					},
					apply: "restore", destroy: "fresh destroy", staged: "settle", lower: "fresh destroy", higher: "settle", dryRun: reconciliation.Apply, next: "apply", reopens: true, shown: planning("apply"),
				},
				"a staged destroy from the clusters stage of one cluster": {
					arrange: func(t *testing.T, h *harness) { narrowedStagedRemoval(t, h, false) },
					apply:   "restore", destroy: "fresh destroy", staged: "settle", clusters: []string{"b"}, other: "fresh destroy", dryRun: reconciliation.Apply, next: "apply", reopens: true, shown: planning("apply"),
				},
				"a staged destroy from the clusters stage under a changed input": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						stagedDestroy(t, h, reconciliation.StageClusters)
						h.update("rev-edited", desiredstate.Sources{Roots: []string{"/synthetic"}, Files: []desiredstate.SourceFile{
							desiredstate.NewSourceFile("/synthetic/environment.yaml", []byte("kind: Environment\n# edited\n")),
						}})
					},
					apply: "restore", destroy: "fresh destroy", staged: "settle", dryRun: reconciliation.Apply, next: "apply", reopens: true, shown: planning("apply"),
				},
				"a staged destroy from the clusters stage under an input that changes a kept step": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						stagedDestroy(t, h, reconciliation.StageClusters)
						h.capability.definitions[1].Request = []byte(`{"moved":true,"name":"bravo"}`)
					},
					apply: refuses(applyKeptBlockChanged), destroy: "fresh destroy", staged: "settle", dryRun: reconciliation.Destroy, next: "destroy", reopens: true, shown: planning("destroy"),
				},
				"a staged destroy from the clusters stage under an input that drops what it took back": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						stagedDestroy(t, h, reconciliation.StageClusters)
						h.capability.definitions = h.capability.definitions[:2]
					},
					apply: "restore", destroy: "fresh destroy", staged: "settle", dryRun: reconciliation.Apply, next: "apply", reopens: true, shown: planning("apply"),
				},
			},
		},
		"restoring apply running, paused, unknown or failed": {
			transition: restoringTransition,
			cases: map[string]stateMachineCase{
				"a restoring apply whose block failed": {
					arrange: failedRestore, apply: "continue", destroy: "fresh destroy", staged: "fresh destroy", floor: reconciliation.StageClusters,
					dryRun: reconciliation.Apply, next: "continue-apply", reopens: true, shown: continuing("continue-apply"),
				},
				"a restoring apply whose executor died": {
					arrange: runningRestore, apply: "continue", destroy: "fresh destroy", staged: "fresh destroy", floor: reconciliation.StageClusters,
					dryRun: reconciliation.Apply, next: "resolve", reopens: true, shown: continuing("resolve"),
				},
				"a restoring apply paused at a stage boundary": {
					arrange: pausedRestore, apply: "continue", destroy: "fresh destroy", staged: "fresh destroy", floor: reconciliation.StageClusters,
					dryRun: reconciliation.Apply, next: "continue-apply", reopens: true, shown: continuing("continue-apply"),
				},
				"a restoring apply whose block lost its outcome": {
					arrange: unknownRestore, apply: "continue", destroy: "fresh destroy", staged: "fresh destroy", floor: reconciliation.StageClusters,
					dryRun: reconciliation.Apply, next: "resolve", reopens: true, shown: continuing("resolve"),
				},
			},
		},
		"staged destroy running, paused, unknown or failed": {
			transition: stagedUnfinishedTransition,
			cases: map[string]stateMachineCase{
				"a staged destroy whose block failed": {
					arrange: failedStagedRemoval, apply: refuses(engineOtherVerbIncomplete), destroy: "fresh destroy", staged: "fresh destroy", lower: "fresh destroy", lowerWidens: true, higher: refuses(destroyStageChanged), dryRun: reconciliation.Destroy, next: "destroy", reopens: true, shown: planning("destroy"),
				},
				"a staged destroy narrowed to one cluster whose block failed": {
					arrange: func(t *testing.T, h *harness) { narrowedStagedRemoval(t, h, true) }, apply: refuses(engineOtherVerbIncomplete), destroy: "fresh destroy", staged: "fresh destroy", lower: "fresh destroy", lowerWidens: true, higher: refuses(destroyStageChanged), clusters: []string{"b"}, other: refuses(destroyStageChanged), dryRun: reconciliation.Destroy, next: "destroy", reopens: true, shown: planning("destroy"),
				},
				"a staged destroy whose executor died": {
					arrange: func(t *testing.T, h *harness) {
						failedStagedRemoval(t, h)
						leaveExecutorDead(t, h, failedBlockOf(t, h))
					},
					apply: refuses(engineOtherVerbIncomplete), destroy: "continue", staged: "continue", lower: "fresh destroy", lowerWidens: true, higher: refuses(destroyStageChanged), dryRun: reconciliation.Destroy, next: "resolve", reopens: true, shown: continuing("resolve"),
				},
				"a staged destroy paused before its next block": {
					arrange: func(t *testing.T, h *harness) {
						stagedRemovalStoppedBeforeItsFirstStep(t, h)
						rewriteState(t, h, path.Join(currentOperation(t, h), "status.json"), string(reconciliation.OperationPaused))
					},
					apply: refuses(engineOtherVerbIncomplete), destroy: "continue", staged: "continue", lower: "fresh destroy", lowerWidens: true, higher: refuses(destroyStageChanged), dryRun: reconciliation.Destroy, next: "continue-destroy", reopens: true, shown: continuing("continue-destroy"),
				},
				"a staged destroy whose block lost its outcome": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
						if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true}); err == nil {
							t.Fatal("a staged destroy whose block lost its outcome reported success")
						}
						h.capability.outcomes = nil
					},
					apply: refuses(engineOtherVerbIncomplete), destroy: "continue", staged: "continue", lower: "fresh destroy", lowerWidens: true, higher: refuses(destroyStageChanged), dryRun: reconciliation.Destroy, next: "resolve", reopens: true, shown: continuing("resolve"),
				},
			},
		},
		"destroy unknown": {
			transition: "continue it, resolving every unproved block first and then retrying what resolution leaves `failed` (D146), or, under a relaxation its frozen plan does not hold, start a fresh destroy of what it has not removed, which resolves them first; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it",
			cases: map[string]stateMachineCase{
				"a removal whose first block lost its outcome": {
					arrange: func(t *testing.T, h *harness) {
						completeApply(t, h)
						h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
						if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
							t.Fatal("a removal whose block lost its outcome reported success")
						}
						h.capability.outcomes = nil
					},
					apply: refuses(engineOtherVerbIncomplete), staged: refuses(destroyStageChanged), floor: reconciliation.StageClusters, destroy: "continue", dryRun: reconciliation.Destroy, next: "resolve", reopens: true, shown: continuing("resolve"),
				},
			},
		},
	}
}

// changedOver completes an apply of three servers, then publishes another
// revision that compiles to after, or to nothing when after is nil.
func changedOver(after *compilation.State) func(*testing.T, *harness) {
	return func(t *testing.T, h *harness) {
		compiler := sourcesCompiler{states: map[string]*compilation.State{}, errs: map[string]error{}}
		compiler.states[digestOf(h.workspace.inputs)] = diffState(servers("v1", "alpha", "bravo", "charlie")...)
		h.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
		completeApply(t, h)
		sources := diffSources("kind: Environment\n# edited\n")
		if after != nil {
			compiler.states[digestOf(sources)] = after
		}
		h.update("rev-edited", sources)
	}
}

func additiveOver(completed bool) func(*testing.T, *harness) {
	return func(t *testing.T, h *harness) {
		f := installAddons(h, "", addonBinding("cluster"))
		completeApply(t, h)
		f.publish("rev-2", addonBinding("cluster", "nmstate"))
		if completed {
			completeApply(t, h)
		}
	}
}

func additiveMixed(t *testing.T, h *harness) {
	f := installAddons(h, "", serverObject("alpha", "v1"))
	completeApply(t, h)
	f.publish("rev-2", serverObject("alpha", "v2"), addonBinding("cluster", "nmstate"))
}

// admittedApply is where each apply decision may appear: a fresh apply only
// over no operation, an add and a settle only over a completed apply, a
// continuation only over an incomplete apply and a finalization only over a
// failed apply whose blocks are all done. Every other durable state refuses an
// apply.
var admittedApply = map[string][]string{
	"fresh apply": {"no operation, or completed destroy"},
	"restore":     {"staged destroy done (trimmed)"},
	"add":         {"apply done"},
	"settle":      {"apply done"},
	"continue":    {"apply running", "apply failed", "apply paused", "apply unknown", "restoring apply running, paused, unknown or failed"},
	"finalize":    {"apply failed, every block `done`"},
	"refuse":      nil,
	"update":      {"apply done", "staged destroy done (trimmed)"},
}

// TestApplyAdmitsOnlyItsFiveScenarios holds every apply decision the state
// machine declares to a fresh apply, a continuation or finalization of the
// same apply, a settle, an add, a restore, or a refusal, each in its own rows.
// A new scenario edits this test, the row and the code together.
var claimScenarios = map[changeClaim][]string{claimAdd: {"add"}, claimInert: {"settle"}, claimRecreate: {"restore"}, claimKeepFrozen: {"add", "restore"}, claimMergedEdges: {"continue"}, claimTakenBack: {"restore"}, claimUpdate: {"update"}}

func TestApplyAdmitsOnlyItsFiveScenarios(t *testing.T) {
	t.Parallel()
	for _, claim := range changeClaims {
		scenarios, found := claimScenarios[claim]
		if !found {
			t.Errorf("admitChange's claim %s maps to no apply scenario", claim)
		}
		for _, scenario := range scenarios {
			if _, admitted := admittedApply[scenario]; !admitted || scenario == "refuse" {
				t.Errorf("admitChange's claim %s maps to %q, which is no apply scenario", claim, scenario)
			}
		}
	}
	for row, known := range stateMachineRows() {
		for name, test := range known.cases {
			kind := test.apply
			if strings.HasPrefix(kind, "refuse ") {
				kind = "refuse"
			}
			rows, admitted := admittedApply[kind]
			if !admitted {
				t.Errorf("row %q, %s: the apply decides %q, which no scenario admits", row, name, test.apply)
				continue
			}
			if kind != "refuse" && !slices.Contains(rows, row) {
				t.Errorf("row %q, %s: the apply decides %q, admitted only in %q", row, name, test.apply, rows)
			}
		}
	}
}

// relaxationSupersedes names the rows whose destroy an erase relaxation the
// frozen plan does not hold turns from a continuation into a fresh destroy.
var relaxationSupersedes = map[string]bool{"destroy running": true, "destroy paused": true, "destroy unknown": true, "staged destroy running, paused, unknown or failed": true}

// checkStateMachine requires the table to hold exactly the rows the test
// knows, each stating its transition word for word, and drives the decision
// both verbs take over every durable state each row covers.
func checkStateMachine(t *testing.T, lines []string) {
	rows := stateMachineRows()
	covered := map[string]bool{}
	for _, row := range specTable(t, lines, "## State machine", "Durable state", "Allowed lifecycle transition") {
		known, found := rows[row[0]]
		if !found || row[1] != known.transition {
			t.Errorf("row %q states a transition the test does not know", row)
			continue
		}
		cover(t, covered, row[0])
		for name, test := range known.cases {
			h := newPlannedHarness(t, chainedDefinitions())
			test.arrange(t, h)
			for verb, want := range map[reconciliation.Verb]string{reconciliation.Apply: test.apply, reconciliation.Destroy: test.destroy} {
				if got := decisionOver(t, h, verb); got != want {
					t.Errorf("row %q, %s: the %s decides %q, want %q", row[0], name, verb, got, want)
				}
			}
			if test.staged != "" {
				floor := stagedFloor{stage: test.floor}
				if test.floor == "" {
					floor = currentFloor(t, h)
				}
				if got, decided := decisionAtFloor(t, h, floor); got != test.staged || decided.widens != nil {
					t.Errorf("row %q, %s: the destroy at the frozen stage decides %q widening %+v, want %q widening nothing", row[0], name, got, decided.widens, test.staged)
				}
			}
			if test.other != "" {
				floor := currentFloor(t, h)
				floor.clusters = test.clusters
				if got, decided := decisionAtFloor(t, h, floor); got != test.other || decided.widens != nil {
					t.Errorf("row %q, %s: the destroy at the frozen stage naming %v decides %q widening %+v, want %q widening nothing", row[0], name, test.clusters, got, decided.widens, test.other)
				}
			}
			for offset, want := range map[int]string{-1: test.lower, 1: test.higher} {
				if want == "" {
					continue
				}
				floor := floorBeside(t, h, offset)
				got, decided := decisionAtFloor(t, h, floor)
				wantWidening := offset < 0 && test.lowerWidens
				if got != want || wantWidening != (decided.widens != nil) {
					t.Errorf("row %q, %s: the destroy at the %s stage decides %q widening %+v, want %q (widening: %t)", row[0], name, floor, got, decided.widens, want, wantWidening)
				}
			}
			relaxed := test.destroy
			if relaxationSupersedes[row[0]] {
				relaxed = "fresh destroy"
			}
			if got, err := decisionUnder(t, h, relaxingDestroy, map[string]string{"alpha": EraseRetain}); got != relaxed {
				t.Errorf("row %q, %s: a destroy under an erase relaxation its plan does not hold decides %q (%v), want %q", row[0], name, got, err, relaxed)
			}
			request := dryRunOf(t, h, test.dryRun)
			if decision, want := dryRunDecision(t, h, request), dryRunWants(test, request); decision != want {
				t.Errorf("row %q, %s: %s decides %q, want %q", row[0], name, dryRunNamed(request), decision, want)
			}
			if next := currentNextAction(t, h); next != test.next {
				t.Errorf("row %q, %s: the next action is %q, want %q", row[0], name, next, test.next)
			}
			if reopened := currentFrozenReopen(t, h); (len(reopened.reopens) != 0) != test.reopens || reopened.finalizes != test.finalizes {
				t.Errorf("row %q, %s: the frozen reopen is %+v, want reopens %v and finalizes %v", row[0], name, reopened, test.reopens, test.finalizes)
			}
			requirePreviewShape(t, h, row[0]+", "+name, test)
		}
	}
	for state := range rows {
		if !covered[state] {
			t.Errorf("the table has no row for the durable state %q", state)
		}
	}
}

// dryRunOf is the dry run of verb an operator types over what the harness
// holds: the floor and clusters the current operation's continuation command
// names for that verb, and no other.
func dryRunOf(t *testing.T, h *harness, verb reconciliation.Verb) PlanRequest {
	t.Helper()
	request := PlanRequest{Verb: verb, ContextName: testContextName}
	fields := strings.Fields(currentContinuation(t, h))
	if verb != reconciliation.Destroy || len(fields) < 2 || fields[1] != string(verb) {
		return request
	}
	for index := 2; index+1 < len(fields); index++ {
		switch fields[index] {
		case "--from-stage":
			request.Command.Floor = fields[index+1]
		case "--clusters":
			request.Command.FloorClusters = strings.Split(fields[index+1], ",")
		}
	}
	return request
}

// dryRunVerb is the dry run an operator previews first over what the context
// named holds: the verb of an unfinished operation, a destroy after a
// completed apply, and an apply otherwise.
func dryRunVerb(service Service, name string) reconciliation.Verb {
	ctx := context.Background()
	verb := reconciliation.Apply
	_ = service.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := service.store(view)
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return err
		}
		operation, err := store.ReadOperation(ctx, index.Current)
		switch {
		case err != nil:
		case operation.State != reconciliation.OperationDone:
			verb = operation.Verb
		case operation.Verb == reconciliation.Apply:
			verb = reconciliation.Destroy
		}
		return err
	})
	return verb
}

func dryRunNamed(request PlanRequest) string {
	return strings.Join(append([]string{string(request.Verb), "--dry-run"}, stagedFloor{stage: reconciliation.Stage(request.Command.Floor), clusters: request.Command.FloorClusters}.flags()...), " ")
}

// dryRunWants is the decision the row names for the dry run: its verb's, or
// the destroy's at the stage it froze where the dry run names that stage.
func dryRunWants(test stateMachineCase, request PlanRequest) string {
	switch {
	case request.Command.Floor != "":
		return test.staged
	case request.Verb == reconciliation.Destroy:
		return test.destroy
	}
	return test.apply
}

// dryRunDecision is the decision the dry run's verb takes at its floor.
func dryRunDecision(t *testing.T, h *harness, request PlanRequest) string {
	t.Helper()
	if request.Command.Floor == "" {
		return decisionOver(t, h, request.Verb)
	}
	decision, _ := decisionAtFloor(t, h, stagedFloor{stage: reconciliation.Stage(request.Command.Floor), clusters: request.Command.FloorClusters})
	return decision
}

// stagedRemovalStoppedBeforeItsFirstStep registers a staged destroy from the
// clusters stage whose first step's start never lands, so every step it froze
// is still pending.
func stagedRemovalStoppedBeforeItsFirstStep(t *testing.T, h *harness) {
	t.Helper()
	applied := completeApply(t, h)
	h.workspace.area.landing = func(operation, target string, _ map[string][]byte) error {
		if operation == "write" && path.Base(target) == "attempt-000001.json" && !strings.HasPrefix(target, applied+"/") {
			return errors.New("killed")
		}
		return nil
	}
	defer func() { h.workspace.area.landing = nil }()
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true}); err == nil {
		t.Fatal("a staged destroy whose first start never landed reported success")
	}
}

// failedBlockOf is the first block of the current operation whose record
// reads failed.
func failedBlockOf(t *testing.T, h *harness) string {
	t.Helper()
	operation, plan := currentRecord(t, h)
	states, err := h.service.store(h.workspace.view()).BlockStates(context.Background(), operation.ID, plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range plan.Blocks {
		if states[block.ID] == reconciliation.BlockFailed {
			return block.ID
		}
	}
	t.Fatalf("the operation %s holds no failed block: %v", operation.ID, states)
	return ""
}

func decisionAtFloor(t *testing.T, h *harness, floor stagedFloor) (string, operationPlan) {
	t.Helper()
	ctx := context.Background()
	var decided operationPlan
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		decision := h.service.serving(command{floor: floor}).decider(nil)
		var err error
		decided, err = decision.decide(ctx, view, reconciliation.Destroy, reconciliation.Selection{})
		return err
	})
	if err != nil {
		code := firstCode(err)
		if !refusedBeforeEffect(code) {
			t.Fatalf("the destroy at %s refuses %s: %v", floor, code, err)
		}
		return "refuse " + code, operationPlan{}
	}
	return decisionNamed(decided), decided
}

// floorBeside is the floor offset stages from the one the current operation froze.
func floorBeside(t *testing.T, h *harness, offset int) stagedFloor {
	t.Helper()
	floors, current := reconciliation.Floors(), currentFloor(t, h)
	return current.at(floors[slices.Index(floors, current.stage)+offset])
}

func narrowedStagedRemoval(t *testing.T, h *harness, fails bool) {
	t.Helper()
	h.capability.definitions = []reconciliation.BlockDefinition{
		stagedDefinition("alpha", reconciliation.StageInfrastructureServices),
		ownedClusterBlock("cluster-a", api.OpenShiftCluster, "a", "alpha"),
		ownedClusterBlock("cluster-b", api.OpenShiftCluster, "b", "alpha"),
		clusterAddOn("gitops-a", "a"),
	}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = anyKindResolver{testResolver{capability: h.capability}} })
	completeApply(t, h)
	if fails {
		h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	}
	if _, err := clusterDestroy(h, reconciliation.StageClusters, "a"); (err != nil) != fails {
		t.Fatalf("destroy --from-stage clusters --clusters a returned %v", err)
	}
	h.capability.outcomes = nil
}

func currentFloor(t *testing.T, h *harness) stagedFloor {
	t.Helper()
	operation, _ := currentRecord(t, h)
	if operation.Stage == nil {
		t.Fatalf("the current operation %s froze no stage", operation.ID)
	}
	return floorOf(operation.Stage)
}

// decisionOver names the decision verb takes over what the harness holds,
// read under the shared lock as the verb reads it, without acting on it.
func decisionOver(t *testing.T, h *harness, verb reconciliation.Verb) string {
	t.Helper()
	ctx := context.Background()
	var decided operationPlan
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		var err error
		decided, err = h.service.serving(command{}).decider(nil).decide(ctx, view, verb, reconciliation.Selection{})
		return err
	})
	if err != nil {
		code := firstCode(err)
		if !refusedBeforeEffect(code) {
			t.Fatalf("the %s refuses %s: %v", verb, code, err)
		}
		return "refuse " + code
	}
	return decisionNamed(decided)
}

func decisionNamed(decided operationPlan) string {
	switch {
	case decided.finalize:
		return "finalize"
	case decided.unclaimed:
		return "release"
	case decided.noop || decided.fresh && decided.predecessor != "" && decided.restores == "" && len(decided.plan.Blocks) == 0:
		return "settle"
	case decided.fresh && decided.restores != "":
		return "restore"
	case decided.fresh && decided.predecessor != "":
		return "add"
	case decided.fresh:
		return "fresh " + string(decided.verb)
	}
	return "continue"
}

func currentFrozenReopen(t *testing.T, h *harness) frozenReopen {
	t.Helper()
	ctx := context.Background()
	var reopened frozenReopen
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		var err error
		reopened, err = frozenReopenOf(ctx, h.service.store(view), h.service.capabilities)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}

// requirePreviewShape runs the row's dry run as the operator types it and
// holds what it shows, and the decision it leaves once a due finalization is
// done, to the row.
func requirePreviewShape(t *testing.T, h *harness, where string, test stateMachineCase) {
	t.Helper()
	ctx := context.Background()
	request := dryRunOf(t, h, test.dryRun)
	want := dryRunWants(test, request)
	result, refusal := h.service.Plan(ctx, request)
	if refusal != nil {
		code := firstCode(refusal)
		if !test.shown.refused || !refusedBeforeEffect(code) {
			t.Errorf("%s: %s refuses %s (%v), want %+v", where, dryRunNamed(request), code, refusal, test.shown)
		} else if want != "refuse "+code {
			t.Errorf("%s: %s refuses %s, but the row decides %q", where, dryRunNamed(request), code, want)
		}
		return
	}
	got := previewShape{continuation: result.Continuation, finalizes: result.Finalizes, next: result.Receipt.Next}
	if test.shown.refused || got != test.shown || result.Verb != string(test.dryRun) {
		t.Errorf("%s: %s shows %+v of the %s, want %+v", where, dryRunNamed(request), got, result.Verb, test.shown)
	}
	floor, err := floorOfCommand(request.Command.Floor, request.Command.FloorClusters, request.Command.Objects, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	service := h.service.serving(command{floor: floor})
	var after operationPlan
	if err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		var err error
		_, after, _, err = service.preview(ctx, service.decider(nil), view, request.Verb, reconciliation.Selection{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if result.Finalizes && decisionNamed(after) != "settle" || !result.Finalizes && decisionNamed(after) != want {
		t.Errorf("%s: %s returns the decision %q after finalization, beside the row's %q", where, dryRunNamed(request), decisionNamed(after), want)
	}
}

// currentContinuation is the command the current operation's records name to
// continue it, or empty where the index names none.
func currentContinuation(t *testing.T, h *harness) string {
	t.Helper()
	ctx := context.Background()
	var command string
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		store := h.service.store(view)
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return err
		}
		operation, err := store.ReadOperation(ctx, index.Current)
		if err != nil {
			return err
		}
		frozen, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return err
		}
		states, _, err := blockRecords(ctx, store, operation.ID, frozen)
		command = continuationCommand(testContextName, operation, frozen, states)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return command
}

// currentNextAction is what the current operation's records call for, or empty
// where the index names none.
func currentNextAction(t *testing.T, h *harness) string {
	t.Helper()
	ctx := context.Background()
	var next string
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		store := h.service.store(view)
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return err
		}
		operation, err := store.ReadOperation(ctx, index.Current)
		if err != nil {
			return err
		}
		frozen, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return err
		}
		states, _, err := blockRecords(ctx, store, operation.ID, frozen)
		if err != nil {
			return err
		}
		next, err = h.service.serving(command{}).decider(nil).nextOver(ctx, view, store, operation, frozen, states)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func checkAttemptOutcomes(t *testing.T, lines []string) {
	covered := map[string]bool{}
	for _, row := range specTable(t, lines, "### Attempt outcomes", "Adapter outcome", "Effect state", "Block") {
		outcome := specCode(t, row[0])
		effect, block, err := reconciliation.AttemptTransition(reconciliation.Outcome(outcome))
		if err != nil || row[1] != specList(string(effect)) || row[2] != specList(string(block)) {
			t.Errorf("row %q: the code records %q and %q (%v)", row, effect, block, err)
		}
		cover(t, covered, outcome)
	}
	requireVocabulary(t, covered, "Outcome")
}

// checkOutcomeJoin drives the join of a returned outcome with the certainty
// of the stops in its error, and the outcome a refused proof of a finished run
// justifies, with every row of the state owner's join table.
func checkOutcomeJoin(t *testing.T, lines []string) {
	possible := diagnostics.Stop{Code: "test.possible", Certainty: diagnostics.CertaintyPossible}
	unproved := diagnostics.Stop{Code: "test.unproved", Certainty: diagnostics.CertaintyUnproved}
	boundary := diagnostics.Stop{Code: "test.boundary", Certainty: diagnostics.CertaintyPossible, RetryBoundary: "journaled"}
	carries := map[string][]error{
		"a stop of certainty `unproved`":         {unproved.Fail("x", "")},
		"no stop of certainty `unproved`":        {possible.Fail("x", ""), boundary.Fail("x", ""), diagnostics.NewFailure("test.plain", "x", "")},
		"anything":                               {nil, possible.Fail("x", ""), unproved.Fail("x", "")},
		"only declared retry boundaries":         {boundary.Fail("x", "")},
		"any stop but a declared retry boundary": {nil, possible.Fail("x", ""), unproved.Fail("x", ""), errors.New("lost")},
	}
	rows := specTableHeaded(t, lines, "### Attempt outcomes", "Returned outcome", "Its error carries", "Recorded outcome")
	covered := map[string]bool{}
	for _, row := range rows {
		errs, ok := carries[row[1]]
		if !ok {
			t.Fatalf("row %q: the test builds no error for %q", row, row[1])
		}
		want := reconciliation.Outcome(specCode(t, row[2]))
		for _, err := range errs {
			var got reconciliation.Outcome
			if row[0] == "a refused proof of a finished run" {
				got = ProofOutcome(err)
			} else {
				got = joinedOutcome(reconciliation.Outcome(specCode(t, row[0])), err)
			}
			if got != want {
				t.Errorf("row %q: the code records %q for %v", row, got, err)
			}
		}
		covered[row[0]+"/"+row[1]] = true
	}
	for _, required := range []string{"`failed`/a stop of certainty `unproved`", "`failed`/no stop of certainty `unproved`",
		"a refused proof of a finished run/only declared retry boundaries"} {
		if !covered[required] {
			t.Errorf("the join table holds no row %q", required)
		}
	}
}

func checkResolutionOutcomes(t *testing.T, lines []string) {
	covered := map[string]bool{}
	for _, row := range specTable(t, lines, "### Resolution outcomes", "Observation proves", "Effect state", "Block") {
		effect := specCode(t, row[1])
		recorded, block, err := reconciliation.ResolutionTransition(reconciliation.EffectState(effect))
		if row[0] == "" || err != nil || string(recorded) != effect || row[2] != specList(string(block)) {
			t.Errorf("row %q: the code records %q and %q (%v)", row, recorded, block, err)
		}
		cover(t, covered, effect)
	}
	requireVocabulary(t, covered, "EffectState")
}

func checkRemovalChecks(t *testing.T, lines []string) {
	covered, rows, declared := map[string]bool{}, map[string]bool{}, false
	taken := reconciliation.LocatedEffect{Class: reconciliation.EffectRegenerable, Location: "service/Registry/mirror", Object: "the images",
		Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionTakenBackBy, Blocks: []string{"registry"}}}
	whole := []*reconciliation.Inverse{nil}
	kept := []*reconciliation.Inverse{{Unread: true}, {Effects: []reconciliation.LocatedEffect{{Class: reconciliation.EffectData, Location: "controller", Object: "the unit", Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOutlivesContext}}}}, {LeavesWith: []string{"machine"}}, {Effects: []reconciliation.LocatedEffect{taken}}}
	bases := map[string][]*reconciliation.Inverse{
		"its check reads, and the step takes back every effect it froze":                                  whole,
		"its check reads nothing (`unread`), or it retains, leaves with or is taken back by another step": kept,
		"any": append(slices.Clone(whole), kept...),
	}
	for _, row := range specTableHeaded(t, lines, "### Resolution outcomes", "Removal's check proves, after an apply observation that did not prove completion", "Frozen basis", "Apply effect state", "Block") {
		observed, _, _ := strings.Cut(strings.TrimPrefix(row[0], "`"), "`")
		if observed == reconciliation.BasisDeclared {
			effect, unread := removalResolution(reconciliation.EffectUnknown, true, reconciliation.Block{})
			recorded, block, outcome := reconciliation.UnreadResolution()
			if !unread || effect != recorded || row[2] != specList(string(recorded)) || row[3] != specList(string(block)) || outcome != reconciliation.OutcomeFailed {
				t.Errorf("row %q: the code records %q, %q and outcome %q", row, recorded, block, outcome)
			}
			declared = true
			continue
		}
		inverses, known := bases[row[1]]
		if !known {
			t.Errorf("row %q names a basis the test cannot read", row)
			continue
		}
		for _, inverse := range inverses {
			effect, unread := removalResolution(reconciliation.EffectState(observed), false, reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Inverse: inverse}})
			recorded, block, err := reconciliation.ResolutionTransition(effect)
			if unread {
				recorded, block, _ = reconciliation.UnreadResolution()
			}
			if err != nil || row[2] != specList(string(recorded)) || row[3] != specList(string(block)) {
				t.Errorf("row %q under %+v: the code records %q and %q (%v)", row, inverse, recorded, block, err)
			}
		}
		cover(t, rows, observed+" under "+row[1])
		covered[observed] = true
	}
	requireVocabulary(t, covered, "EffectState")
	if !declared {
		t.Error("the table has no row for a removal step whose check is not asked")
	}
}

func checkBlockTransitions(t *testing.T, lines []string) {
	// What an attempt and a resolution can leave a block in, over every
	// outcome and effect the code declares.
	attempted, observed := map[string]bool{}, map[string]bool{}
	for _, outcome := range declaredValues(t, "Outcome") {
		_, block, err := reconciliation.AttemptTransition(reconciliation.Outcome(outcome))
		if err != nil {
			t.Fatal(err)
		}
		attempted[string(block)] = true
	}
	for _, effect := range declaredValues(t, "EffectState") {
		_, block, err := reconciliation.ResolutionTransition(reconciliation.EffectState(effect))
		if err != nil {
			t.Fatal(err)
		}
		observed[string(block)] = true
	}
	covered, renewed := map[string]bool{}, map[string]bool{}
	_, _, renewal := reconciliation.RenewalTransition()
	for _, row := range specTable(t, lines, "### Block transitions", "Block state", "Step", "Leads to") {
		state := reconciliation.BlockState(specCode(t, row[0]))
		if row[1] == specList("renew") {
			// A renewal moves the dependent's running attempt and each done
			// proof it renews, and nothing else.
			if state != reconciliation.BlockRunning && state != reconciliation.BlockDone || row[2] != specList(string(renewal)) {
				t.Errorf("row %q: a renewal moves a running dependent or a done proof to %s", row, renewal)
			}
			cover(t, renewed, string(state))
			continue
		}
		step := blockStep(t, state)
		var leads string
		switch step {
		case "attempt", "retry":
			leads = specList(string(startedFrom(t, state))) + ", then " + specList(inDeclaredOrder(t, attempted)...)
		case "observe":
			leads = specList(inDeclaredOrder(t, observed)...)
		default:
			leads = specList(string(state))
		}
		if row[1] != specList(step) || row[2] != leads {
			t.Errorf("row %q: the code takes step %q, leading to %s", row, step, leads)
		}
		cover(t, covered, string(state))
	}
	requireVocabulary(t, covered, "BlockState")
	if len(renewed) != 2 {
		t.Errorf("the table names the renewal of %v, want a running dependent and a done proof", renewed)
	}
}

// precedenceConditions is what each precedence row means, keyed by the
// operation state it derives.
var precedenceConditions = map[string]struct {
	text  string
	holds func(states []reconciliation.BlockState, boundary bool) bool
}{
	"unknown": {"any block is `unknown`", func(states []reconciliation.BlockState, _ bool) bool {
		return slices.Contains(states, reconciliation.BlockUnknown)
	}},
	"failed": {"any block is `failed`", func(states []reconciliation.BlockState, _ bool) bool {
		return slices.Contains(states, reconciliation.BlockFailed)
	}},
	"done": {"every block is `done`", func(states []reconciliation.BlockState, _ bool) bool {
		return !slices.ContainsFunc(states, func(state reconciliation.BlockState) bool { return state != reconciliation.BlockDone })
	}},
	"paused": {"its execution paused: it stopped uncancelled with work left, no block `running`, no log fault and every start recorded", func(states []reconciliation.BlockState, boundary bool) bool {
		return boundary && !slices.Contains(states, reconciliation.BlockRunning)
	}},
	"running": {"otherwise", func([]reconciliation.BlockState, bool) bool { return true }},
}

func checkOperationPrecedence(t *testing.T, lines []string) {
	covered, order := map[string]bool{}, []string{}
	for _, row := range specTable(t, lines, "### Operation state precedence", "Operation state", "Holds when") {
		state := specCode(t, row[0])
		if condition, known := precedenceConditions[state]; !known || row[1] != condition.text {
			t.Errorf("row %q names no condition the precedence check knows", row)
		}
		cover(t, covered, state)
		order = append(order, state)
	}
	requireVocabulary(t, covered, "OperationState")
	// Every sequence of up to three blocks, at and away from a boundary, must
	// take the state of the first row that holds for it.
	blocks := declaredValues(t, "BlockState")
	for length, total := 0, 1; length <= 3; length, total = length+1, total*len(blocks) {
		for index := range total {
			states := make([]reconciliation.BlockState, length)
			for position, rest := 0, index; position < length; position, rest = position+1, rest/len(blocks) {
				states[position] = reconciliation.BlockState(blocks[rest%len(blocks)])
			}
			for _, boundary := range []bool{false, true} {
				want := ""
				for _, state := range order {
					if condition, known := precedenceConditions[state]; known && condition.holds(states, boundary) {
						want = state
						break
					}
				}
				if got, err := reconciliation.NextOperationState(states, reconciliation.Pause(boundary)); err != nil || string(got) != want {
					t.Fatalf("blocks %v at boundary %t: the code derives %q (%v), the table %q", states, boundary, got, err, want)
				}
			}
		}
	}
}

// checkEveryTableRead requires each heading the tables come from to hold only
// the tables this test reads, so a table added beside one is held too.
func checkEveryTableRead(t *testing.T, lines []string) {
	read := map[string][]string{
		"## State machine":               {"Durable state"},
		"### Base transition rules":      {"Rule"},
		"### Base transition matrix":     {"Standing"},
		"### Attempt outcomes":           {"Adapter outcome", "Returned outcome"},
		"### Resolution outcomes":        {"Observation proves", "Removal's check proves, after an apply observation that did not prove completion"},
		"### Block transitions":          {"Block state"},
		"### Operation state precedence": {"Operation state"},
	}
	for heading, want := range read {
		start := slices.Index(lines, heading)
		if start < 0 {
			t.Fatalf("%s holds no %q heading", transitionSpec, heading)
		}
		var headers []string
		opened := false
		for _, line := range lines[start+1:] {
			if strings.HasPrefix(line, "#") {
				break
			}
			if table := strings.HasPrefix(line, "|"); table && !opened {
				headers = append(headers, strings.TrimSpace(strings.Split(line, "|")[1]))
			}
			opened = strings.HasPrefix(line, "|")
		}
		if !slices.Equal(headers, want) {
			t.Errorf("%q holds the tables headed %q, and this test reads %q", heading, headers, want)
		}
	}
}

// specTable returns the data rows of the one table under an exact heading. It
// fails when the heading is missing or repeated, when another heading comes
// before a table, or when the header, separator or a row does not match.
func specTable(t *testing.T, lines []string, heading string, header ...string) [][]string {
	t.Helper()
	start := slices.Index(lines, heading)
	if start < 0 || slices.Contains(lines[start+1:], heading) {
		t.Fatalf("%s must hold exactly one %q heading", transitionSpec, heading)
	}
	var table [][]string
	for _, line := range lines[start+1:] {
		if strings.HasPrefix(line, "|") {
			cells := strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|"), "|")
			for index := range cells {
				cells[index] = strings.TrimSpace(cells[index])
			}
			table = append(table, cells)
			continue
		}
		if len(table) != 0 || strings.HasPrefix(line, "#") {
			break
		}
	}
	if len(table) < 3 || !slices.Equal(table[0], header) {
		t.Fatalf("%q holds no table headed %q", heading, header)
	}
	for index, row := range table[1:] {
		separator := index == 0 && slices.ContainsFunc(row, func(cell string) bool { return cell != "---" })
		if len(row) != len(header) || separator {
			t.Fatalf("%q has a malformed row %q", heading, row)
		}
	}
	return table[2:]
}

// specTableHeaded returns the data rows of the table under an exact heading
// whose header is the one named, for a heading that holds several tables.
func specTableHeaded(t *testing.T, lines []string, heading string, header ...string) [][]string {
	t.Helper()
	start := slices.Index(lines, heading)
	if start < 0 || slices.Contains(lines[start+1:], heading) {
		t.Fatalf("%s must hold exactly one %q heading", transitionSpec, heading)
	}
	var tables [][]string
	var current []string
	flush := func() {
		if len(current) != 0 {
			tables = append(tables, current)
			current = nil
		}
	}
	for _, line := range lines[start+1:] {
		if strings.HasPrefix(line, "#") {
			break
		}
		if strings.HasPrefix(line, "|") {
			current = append(current, line)
			continue
		}
		flush()
	}
	flush()
	for _, table := range tables {
		cells := func(line string) []string {
			parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|"), "|")
			for index := range parts {
				parts[index] = strings.TrimSpace(parts[index])
			}
			return parts
		}
		if len(table) < 3 || !slices.Equal(cells(table[0]), header) {
			continue
		}
		var rows [][]string
		for _, line := range table[2:] {
			row := cells(line)
			if len(row) != len(header) {
				t.Fatalf("%q has a malformed row %q", heading, row)
			}
			rows = append(rows, row)
		}
		return rows
	}
	t.Fatalf("%q holds no table headed %q", heading, header)
	return nil
}

// specCode reads a cell that must be exactly one code span.
func specCode(t *testing.T, cell string) string {
	t.Helper()
	value, opened := strings.CutPrefix(cell, "`")
	value, closed := strings.CutSuffix(value, "`")
	if !opened || !closed || value == "" || strings.Contains(value, "`") {
		t.Fatalf("cell %q is not one code span", cell)
	}
	return value
}

// specList writes values the way the tables list them: `a`, `b` or `c`.
func specList(values ...string) string {
	spans := make([]string, len(values))
	for index, value := range values {
		spans[index] = "`" + value + "`"
	}
	if len(spans) < 2 {
		return strings.Join(spans, "")
	}
	return strings.Join(spans[:len(spans)-1], ", ") + " or " + spans[len(spans)-1]
}

func cover(t *testing.T, covered map[string]bool, value string) {
	t.Helper()
	if covered[value] {
		t.Errorf("the table lists %q twice", value)
	}
	covered[value] = true
}

// requireVocabulary fails unless a table covered every value the code declares
// for its type, and nothing else.
func requireVocabulary(t *testing.T, covered map[string]bool, typeName string) {
	t.Helper()
	declared := declaredValues(t, typeName)
	for _, value := range declared {
		if !covered[value] {
			t.Errorf("the table has no row for the %s %q", typeName, value)
		}
	}
	for value := range covered {
		if !slices.Contains(declared, value) {
			t.Errorf("the table lists %q, which is no declared %s", value, typeName)
		}
	}
}

// declaredValues lists, in declaration order, the string constants the state
// source declares with one named type.
func declaredValues(t *testing.T, typeName string) []string {
	t.Helper()
	syntax, err := parser.ParseFile(token.NewFileSet(), stateSource, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	for _, declaration := range syntax.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.CONST {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			if typed, ok := value.Type.(*ast.Ident); !ok || typed.Name != typeName {
				continue
			}
			for _, expression := range value.Values {
				literal, ok := expression.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					t.Fatalf("a %s constant is not a string literal", typeName)
				}
				text, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				values = append(values, text)
			}
		}
	}
	if len(values) == 0 {
		t.Fatalf("%s declares no %s constant", stateSource, typeName)
	}
	return values
}

func inDeclaredOrder(t *testing.T, states map[string]bool) []string {
	t.Helper()
	return slices.DeleteFunc(declaredValues(t, "BlockState"), func(state string) bool { return !states[state] })
}

// blockStep names what the scheduler's own rules do next with a single block
// in one durable state: observe an unproved effect, start a ready block, retry
// a failed one, or nothing.
func blockStep(t *testing.T, state reconciliation.BlockState) string {
	t.Helper()
	plan := reconciliation.Plan{Verb: reconciliation.Apply, Blocks: []reconciliation.Block{
		{BlockDefinition: reconciliation.BlockDefinition{ID: "block", Stage: reconciliation.StageInfrastructureServices}},
	}}
	states := map[string]reconciliation.BlockState{"block": state}
	var steps []string
	if unproved(state) {
		steps = append(steps, "observe")
	}
	if len(reconciliation.Startable(plan, states, reconciliation.Selection{})) == 1 {
		steps = append(steps, "attempt")
	}
	if kind, admitted := firstAdmission(plan, states, reconciliation.Selection{}, nil, nil, nil); kind == StepRetry && len(admitted) == 1 {
		steps = append(steps, "retry")
	}
	switch len(steps) {
	case 0:
		return "none"
	case 1:
		return steps[0]
	}
	t.Fatalf("the block state %q admits every step of %v", state, steps)
	return ""
}

// startedFrom brings a block to a durable state through the operation store's
// own transitions, starts an attempt of it, and reports what that recorded.
func startedFrom(t *testing.T, state reconciliation.BlockState) reconciliation.BlockState {
	t.Helper()
	ctx := context.Background()
	store := operationstore.New(newArea(), newArea(), func() time.Time { return time.Unix(0, 0) })
	id := "op-" + strings.Repeat("01", 16)
	if state != reconciliation.BlockPending {
		reached := false
		for _, outcome := range declaredValues(t, "Outcome") {
			effect, block, err := reconciliation.AttemptTransition(reconciliation.Outcome(outcome))
			if err != nil || block != state {
				continue
			}
			number, err := store.StartAttempt(ctx, id, "block", registeringBuild(strings.Repeat("c", 64)))
			if err != nil {
				t.Fatal(err)
			}
			if err := store.CompleteAttempt(ctx, id, "block", number, reconciliation.Outcome(outcome), effect, block, nil); err != nil {
				t.Fatal(err)
			}
			reached = true
			break
		}
		if !reached {
			t.Fatalf("no attempt outcome leaves a block %q", state)
		}
	}
	if _, err := store.StartAttempt(ctx, id, "block", registeringBuild(strings.Repeat("c", 64))); err != nil {
		t.Fatal(err)
	}
	record, err := store.Block(ctx, id, "block")
	if err != nil {
		t.Fatal(err)
	}
	return record.State
}
