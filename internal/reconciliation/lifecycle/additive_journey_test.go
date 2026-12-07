package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestAContextAppliedWithoutPackagesGainsAnInstanceInASecondOperation(t *testing.T) {
	t.Parallel()
	for name, initial := range map[string][]api.Object{
		"an added binding":                  nil,
		"a binding that declared no member": {addonBinding("cluster")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, initial...)
			root := f.root(t)
			ranBefore := slices.Clone(f.capability.applies)
			f.publish("rev-2", addonBinding("cluster", "nmstate"))
			result, err := apply(f.harness)
			if err != nil || result.Receipt.State != "done" {
				t.Fatalf("apply = %+v (%v)", result, diagnostics.Of(err))
			}
			head, plan := headPlan(t, f.harness)
			if head.ID == root.ID || head.Predecessor != root.ID || head.Verb != reconciliation.Apply || head.State != reconciliation.OperationDone {
				t.Fatalf("the head is %+v beside the root %s", head, root.ID)
			}
			if got := blockIDs(plan); !slices.Equal(got, []string{"addon-nmstate"}) {
				t.Fatalf("the additive plan holds %v", got)
			}
			if block, _ := plan.Block("addon-nmstate"); !slices.Equal(block.Prerequisites, []string{"producer-a"}) || len(block.Dependencies) != 0 {
				t.Fatalf("the added block waits for %v and has prerequisites %v", block.Dependencies, block.Prerequisites)
			}
			if got := f.capability.applies[len(ranBefore):]; !slices.Equal(got, []string{"addon-nmstate"}) {
				t.Fatalf("the additive apply ran %v", got)
			}
			if !slices.Equal(f.binder.bound[len(f.binder.bound)-1:], []string{addonSecret}) || len(f.binder.released) != 0 {
				t.Fatalf("bound %v released %v, want the added block's Secret bound and no binding released", f.binder.bound, f.binder.released)
			}
			if len(head.Bindings) != 1 || slices.Contains(root.Bindings, head.Bindings[0]) {
				t.Fatalf("the head binds %v beside the root's %v", head.Bindings, root.Bindings)
			}
			if lent := f.capability.material; len(lent) == 0 {
				t.Fatal("the added block was lent no material")
			} else if _, held := lent[len(lent)-1][addonSecret]; !held {
				t.Fatalf("the added block was lent %v", lent[len(lent)-1])
			}
			again, err := apply(f.harness)
			if err != nil || !again.Settled || len(f.capability.applies) != len(ranBefore)+1 {
				t.Fatalf("a repeated apply = %+v (%v) after %v", again, err, f.capability.applies)
			}
			owned, err := f.service.Ownership(context.Background(), testContextName)
			if err != nil || len(owned) < 2 {
				t.Fatalf("ownership = %v (%v), want both operations' objects", owned, err)
			}
		})
	}
}

func TestADiffOverAnAdditiveLineageReportsTheInputSame(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	if _, err := apply(f.harness); err != nil {
		t.Fatal(err)
	}
	result, err := f.service.Diff(context.Background(), DiffRequest{ContextName: testContextName})
	if err != nil || result.Plan.State != "same" || result.Input != "unchanged" {
		t.Fatalf("diff = %+v (%v)", result, err)
	}
}

func TestAPlanOverACompletedApplyPreviewsTheAdditiveApplyAndAnApplyPresentsIt(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	preview, err := f.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Verb != "apply" || preview.AddsTo != root.ID || preview.Continuation || preview.Receipt.Next != "apply" || len(preview.Steps) != 1 || preview.Steps[0].ID != "addon-nmstate" {
		t.Fatalf("the preview is %+v", preview)
	}
	if _, err := apply(f.harness); err != nil {
		t.Fatal(err)
	}
	if shown := f.presenter.presented[len(f.presenter.presented)-1]; shown.AddsTo != root.ID || len(shown.Authorizations) != 0 {
		t.Fatalf("the apply presented %+v", shown)
	}
}

func TestAPlanOverACompletedApplyPreviewsTheAdditiveApplyOnlyForAnAddedInstance(t *testing.T) {
	t.Parallel()
	type preview struct {
		initial []api.Object
		next    []api.Object
		stages  []string
		verb    string
		adds    bool
		code    string
	}
	for name, want := range map[string]preview{
		"unchanged input":                          {verb: "destroy"},
		"unchanged input under a stage selection":  {stages: []string{"add-ons"}, verb: "destroy", code: "destroy.stage-selected"},
		"an added instance":                        {next: []api.Object{addonBinding("cluster", "nmstate")}, verb: "apply", adds: true},
		"an added instance under --stage add-ons":  {next: []api.Object{addonBinding("cluster", "nmstate")}, stages: []string{"add-ons"}, verb: "apply", adds: true},
		"a changed object":                         {initial: []api.Object{serverObject("s", "v1")}, next: []api.Object{serverObject("s", "v2")}, verb: "destroy"},
		"a changed object under a stage selection": {initial: []api.Object{serverObject("s", "v1")}, next: []api.Object{serverObject("s", "v2")}, stages: []string{"add-ons"}, verb: "destroy", code: "destroy.stage-selected"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, want.initial...)
			root := f.root(t)
			if want.next != nil {
				f.publish("rev-2", want.next...)
			}
			result, err := f.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Verb(want.verb), ContextName: testContextName, Stages: want.stages})
			if want.code != "" {
				if found := diagnostics.Of(err); len(found) == 0 || found[0].Code != want.code {
					t.Fatalf("plan = %+v (%v), want %s", result, found, want.code)
				}
				return
			}
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			if result.Verb != want.verb || result.Receipt.Next != want.verb || (result.AddsTo == root.ID) != want.adds || result.Continuation {
				t.Fatalf("plan previews %s (next %s, adds to %q), want %s", result.Verb, result.Receipt.Next, result.AddsTo, want.verb)
			}
		})
	}
}

func TestAnUpdatedInputIsReportedAsAnAdditionOnlyWhenTheAdditiveApplyAdmitsIt(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]struct {
		initial, next []api.Object
		adds          bool
	}{
		"unchanged input":   {},
		"a binding only":    {next: []api.Object{addonBinding("cluster", "nmstate")}, adds: true},
		"a changed object":  {initial: []api.Object{serverObject("s", "v1")}, next: []api.Object{serverObject("s", "v2")}},
		"an addition mixed": {initial: []api.Object{serverObject("s", "v1")}, next: []api.Object{serverObject("s", "v2"), addonBinding("cluster", "nmstate")}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, want.initial...)
			root := f.root(t)
			candidate := f.workspace.inputs
			if want.next != nil {
				candidate = diffSources("kind: Environment\n# candidate\n")
				f.compiler.states[digestOf(candidate)] = diffState(want.next...)
			}
			before := slices.Clone(f.capability.applies)
			adds, err := f.service.AddsTo(context.Background(), testContextName, candidate)
			if err != nil || (adds == root.ID) != want.adds || (adds != "" && !want.adds) {
				t.Fatalf("AddsTo = %q (%v), want an addition to %s: %v", adds, err, root.ID, want.adds)
			}
			if !slices.Equal(f.capability.applies, before) {
				t.Fatalf("the reading ran %v", f.capability.applies[len(before):])
			}
			if head, _ := durableOperation(t, f.harness); head.ID != root.ID {
				t.Fatalf("the reading registered %s", head.ID)
			}
		})
	}
}

func TestAnInterruptedAdditiveApplyContinuesWithoutRerunningTheLineage(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.capability.errorFor = map[string]error{"addon-nmstate": errors.New("seeded failure")}
	if _, err := apply(f.harness); err == nil {
		t.Fatal("the seeded failure did not fire")
	}
	failed, _ := durableOperation(t, f.harness)
	if failed.State != reconciliation.OperationFailed || failed.Predecessor != root.ID {
		t.Fatalf("the additive apply is %s beside predecessor %q", failed.State, failed.Predecessor)
	}
	f.capability.errorFor = nil
	if result, err := apply(f.harness); err != nil || result.Receipt.State != "done" || result.Receipt.Operation != failed.ID {
		t.Fatalf("continuation = %+v (%v)", result, diagnostics.Of(err))
	}
	if got := f.capability.applies; !slices.Equal(got, []string{"producer-a", "addon-nmstate", "addon-nmstate"}) {
		t.Fatalf("the applies ran %v", got)
	}
}

func TestAContinuationRefusesWhenAPrerequisiteNoLongerReadsDone(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.capability.errorFor = map[string]error{"addon-nmstate": errors.New("seeded failure")}
	_, _ = apply(f.harness)
	f.capability.errorFor = nil
	lose(f.harness, root.ID+"/blocks/producer-a")
	_, err := apply(f.harness)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "apply.prerequisite-lost" || !strings.Contains(reported[0].Message, "prerequisite producer-a") || !strings.Contains(reported[0].Message, "pending") {
		t.Fatalf("continuation reported %+v (%v)", reported, err)
	}
	if len(f.capability.applies) != 2 {
		t.Fatalf("a refused continuation ran %v", f.capability.applies)
	}
}

func TestAnAdditiveRegistrationCrashedBeforeItsIndexWriteLeavesThePredecessorCurrent(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.workspace.area.fail["replace index.json"] = errors.New("interrupted")
	if _, err := apply(f.harness); err == nil {
		t.Fatal("an interrupted registration reported success")
	}
	current, _ := durableOperation(t, f.harness)
	if current.ID != root.ID || current.State != reconciliation.OperationDone {
		t.Fatalf("the current operation is %s (%s), want the predecessor", current.ID, current.State)
	}
	if applied := evidenceBytes(t, reconciliation.Apply, reconciliation.OperationDone); !bytes.Equal(f.workspace.evidence, applied) {
		t.Fatalf("evidence = %q, want %q", f.workspace.evidence, applied)
	}
	if slices.Contains(f.binder.released, root.Bindings[0]) || len(f.binder.released) != 1 {
		t.Fatalf("released %v, want only the binding the interrupted registration created", f.binder.released)
	}
	delete(f.workspace.area.fail, "replace index.json")
	if _, err := apply(f.harness); err != nil {
		t.Fatalf("the repeated apply: %v", diagnostics.Of(err))
	}
	if head, _ := durableOperation(t, f.harness); head.Predecessor != root.ID {
		t.Fatalf("the repeated apply registered %+v", head)
	}
}

func TestAnAdditiveApplyStoppedAfterItRegisteredKeepsItsLineagesBindings(t *testing.T) {
	t.Parallel()
	head := "op-" + strings.Repeat("02", 16)
	for name, fault := range map[string]struct {
		target string
		cause  error
	}{
		"its operation log cannot be opened": {"append " + path.Join(head, "operation.jsonl"), errors.New("no space")},
		"its block records cannot be read":   {"read " + path.Join(head, "blocks", "addon-nmstate", "state.json"), errors.New("input/output error")},
		"it is interrupted":                  {"read " + path.Join(head, "blocks", "addon-nmstate", "state.json"), context.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAdditiveFixture(t)
			root := f.root(t)
			f.publish("rev-2", addonBinding("cluster", "nmstate"))
			if strings.HasPrefix(fault.target, "append ") {
				f.workspace.logArea.fail[fault.target] = fault.cause
			} else {
				f.workspace.area.fail[fault.target] = fault.cause
			}
			if _, err := apply(f.harness); err == nil {
				t.Fatal("an additive apply stopped after its registration reported success")
			}
			delete(f.workspace.logArea.fail, fault.target)
			delete(f.workspace.area.fail, fault.target)
			registered, _ := durableOperation(t, f.harness)
			if registered.ID != head || registered.Predecessor != root.ID {
				t.Fatalf("the fault did not land after the registration: the current operation is %s", registered.ID)
			}
			if len(f.capability.applies) != 1 {
				t.Fatalf("the stopped apply ran %v", f.capability.applies)
			}
			for _, binding := range slices.Concat(root.Bindings, registered.Bindings) {
				if slices.Contains(f.binder.released, binding) {
					t.Fatalf("released %v, which holds %s, a binding of the lineage", f.binder.released, binding)
				}
			}
		})
	}
}

func TestAnAdditiveApplyRefusesWhatItDoesNotAddNamingTheBlock(t *testing.T) {
	t.Parallel()
	type refusal struct {
		initial   []api.Object
		next      []api.Object
		stop      diagnostics.Stop
		fragments []string
		prepare   func(*testing.T, *additiveFixture)
	}
	cases := map[string]refusal{
		"a changed existing instance": {
			initial: []api.Object{configuredBinding("nmstate", "stable")}, next: []api.Object{configuredBinding("nmstate", "next")},
			stop: applyInputChanged, fragments: []string{"changes ClusterAddonBinding/binding", "spec.packages.nmstate.channel"},
		},
		"a removed member": {
			initial: []api.Object{addonBinding("cluster", "nmstate", "metallb")}, next: []api.Object{addonBinding("cluster", "nmstate")},
			stop: applyInputChanged, fragments: []string{"changes ClusterAddonBinding/binding", "spec.packages.metallb"},
		},
		"an addition mixed with another change": {
			initial: []api.Object{serverObject("s", "v1")}, next: []api.Object{serverObject("s", "v2"), addonBinding("cluster", "nmstate")},
			stop: applyInputChanged, fragments: []string{"adds ClusterAddonBinding/binding", "changes ArtifactServer/s"},
		},
		"a last package the existing instance would wait for": {
			initial: []api.Object{addonBinding("cluster", "nmstate")}, next: []api.Object{addonBinding("cluster", "nmstate", "last")},
			stop: applyNotAnAddition, fragments: []string{"block addon-nmstate differently", "froze"},
		},
		"a lineage block that records no completion": {
			next: []api.Object{addonBinding("cluster", "nmstate")}, stop: applyRecordsMissing, fragments: []string{"records no block completion", "producer-a (pending)"},
			prepare: func(t *testing.T, f *additiveFixture) {
				root, _ := durableOperation(t, f.harness)
				lose(f.harness, root.ID+"/blocks/producer-a")
			},
		},
		"producer material custody that is unproved": {
			next: []api.Object{addonBinding("cluster", "nmstate")}, stop: applyNotAnAddition, fragments: []string{"addon-nmstate cannot be added", "unproved"},
			prepare: func(_ *testing.T, f *additiveFixture) { f.binder.unproved = map[string]bool{"producer-a/access": true} },
		},
		"producer material custody that is missing": {
			next: []api.Object{addonBinding("cluster", "nmstate")}, stop: applyNotAnAddition, fragments: []string{"addon-nmstate cannot be added", "missing"},
			prepare: func(_ *testing.T, f *additiveFixture) { f.binder.produced = nil },
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, test.initial...)
			f.root(t)
			ran := len(f.capability.applies)
			f.publish("rev-2", test.next...)
			if test.prepare != nil {
				test.prepare(t, f)
			}
			f.refusedWith(t, test.stop, test.fragments...)
			if len(f.capability.applies) != ran {
				t.Fatalf("a refused apply ran %v", f.capability.applies[ran:])
			}
		})
	}
}

func TestAnAddedBlockWhoseCapabilityAdmitsNoAdditionRefuses(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: f.capability.planningCapability} })
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.refusedWith(t, applyNotAnAddition, "addon-nmstate", "admits no addition")
}

func TestAnAddedBlockThatMayReadMaterialOutsideItsApplyRefuses(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: admitsWithoutTheFact{f.capability.planningCapability}}
	})
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.refusedWith(t, applyNotAnAddition, "addon-nmstate", "outside its own apply attempts")
}

type admitsWithoutTheFact struct{ *planningCapability }

func (admitsWithoutTheFact) AdmitAdded(reconciliation.Plan, reconciliation.Block) error { return nil }

func TestAnAddedBlockTheCapabilityRefusesNamesTheCapabilitysReason(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.capability.planningCapability.testCapability.definitions = append(f.capability.planningCapability.testCapability.definitions, definition("extra"))
	f.refusedWith(t, applyNotAnAddition, "the block extra cannot be added", "outside its own apply attempts")
}

func TestADestroyRemovesBothOperationsInOneRemovalInstancesFirstAndListsTheLineage(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	if _, err := apply(f.harness); err != nil {
		t.Fatal(err)
	}
	head, _ := durableOperation(t, f.harness)
	if _, err := destroy(f.harness); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if got := f.capability.destroys; !slices.Equal(got, []string{"addon-nmstate", "producer-a"}) {
		t.Fatalf("destroyed %v, want the instance before the cluster's blocks", got)
	}
	if shown := f.presenter.presented[len(f.presenter.presented)-1]; shown.Verb != "destroy" || !slices.Equal(shown.TakesBack, []string{root.ID, head.ID}) {
		t.Fatalf("the destroy presented %+v", shown)
	}
	removal, _ := durableOperation(t, f.harness)
	if removal.Verb != reconciliation.Destroy || removal.Source != head.ID || removal.State != reconciliation.OperationDone {
		t.Fatalf("the removal is %+v", removal)
	}
}

func TestAnUnresolvedAddedInstanceNamesTheContinuationBeforeTheDestroy(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.capability.outcomeFor["addon-nmstate"] = Result{Outcome: reconciliation.OutcomeUnknown}
	_, err := apply(f.harness)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "apply.unresolved" {
		t.Fatalf("the unknown outcome reported %+v (%v)", reported, err)
	}
	f.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}}
	_, err = apply(f.harness)
	reported = diagnostics.Of(err)
	if len(reported) == 0 || !strings.Contains(reported[0].Remediation, "remove the object, then repeat bootwright apply") || strings.Contains(reported[0].Remediation, "destroy and apply again") {
		t.Fatalf("the resolution reported %+v (%v)", reported, err)
	}
}

func TestAnUnresolvedInstanceOfAPlainApplyKeepsItsRemedy(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t, addonBinding("cluster", "nmstate"))
	f.capability.outcomeFor["addon-nmstate"] = Result{Outcome: reconciliation.OutcomeUnknown}
	_, _ = apply(f.harness)
	f.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}}
	_, err := apply(f.harness)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || !strings.Contains(reported[0].Remediation, "destroy and apply again") {
		t.Fatalf("the resolution reported %+v (%v)", reported, err)
	}
}

func TestAnInterruptedAdditiveApplyIsContinuedByAnotherBuildThatFreezesTheSameBlocks(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.capability.errorFor = map[string]error{"addon-nmstate": errors.New("seeded failure")}
	_, _ = apply(f.harness)
	f.capability.errorFor = nil
	f.reconfigure(func(c *TestConfig) { c.Options.Executable = Executable{Version: "v2", Commit: "fedcba9"} })
	result, err := apply(f.harness)
	if err != nil || result.Receipt.State != "done" {
		t.Fatalf("continuation under another build = %+v (%v)", result, diagnostics.Of(err))
	}
}

// An instance the root apply holds is explained as a plain apply's whichever
// operation the explanation is asked through, and only an instance of an
// additive apply that has not completed is explained as an addition.
func TestAnInstanceIsExplainedByTheApplyThatHoldsIt(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t, addonBinding("cluster", "nmstate"))
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate", "metallb"))
	f.capability.errorFor = map[string]error{"addon-metallb": errors.New("seeded failure")}
	if _, err := apply(f.harness); err == nil {
		t.Fatal("the seeded failure did not fire")
	}
	head, plan := headPlan(t, f.harness)
	if head.State == reconciliation.OperationDone {
		t.Fatalf("the additive apply is %s", head.State)
	}
	ctx, store := context.Background(), lineageReader(f.harness)
	added, held := plan.Block("addon-metallb")
	if !held {
		t.Fatal("the additive plan holds no addon-metallb")
	}
	rootPlan, err := store.ReadPlan(ctx, head.Predecessor)
	if err != nil {
		t.Fatal(err)
	}
	rooted, held := rootPlan.Block("addon-nmstate")
	if !held {
		t.Fatal("the root plan holds no addon-nmstate")
	}
	if got := f.service.explainIn(ctx, store, head, reconciliation.Apply, added, nil); got.Remedy != "remove the object" {
		t.Errorf("an instance of the additive apply is explained %+v", got)
	}
	if got := f.service.explainIn(ctx, store, head, reconciliation.Apply, rooted, nil); got.Remedy != "destroy and apply again" {
		t.Errorf("an instance of the root apply seen through the additive head is explained %+v", got)
	}
	head.State = reconciliation.OperationDone
	if got := f.service.explainIn(ctx, store, head, reconciliation.Apply, added, nil); got.Remedy != "destroy and apply again" {
		t.Errorf("an instance of a completed additive apply is explained %+v", got)
	}
}

func TestAnAdditionThatNeedsAHostReservationRefusesWhileOneThePlanHeldIsAdmitted(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.capability.reserves = "metallb"
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "metallb"))
	ran := len(f.capability.applies)
	f.refusedWith(t, applyNotAnAddition, "host reservation", "additive apply never takes")
	if len(f.capability.applies) != ran {
		t.Fatalf("a refused apply ran %v", f.capability.applies[ran:])
	}

	held := newAdditiveFixture(t, addonBinding("cluster", "metallb"))
	held.capability.reserves = "metallb"
	held.root(t)
	held.publish("rev-2", addonBinding("cluster", "metallb", "nmstate"))
	if _, err := apply(held.harness); err != nil {
		t.Fatalf("an addition beside a reservation the frozen plan held refused: %+v", diagnostics.Of(err))
	}
	if head, _ := durableOperation(t, held.harness); head.Predecessor == "" {
		t.Fatalf("the apply was no addition: %+v", head)
	}
}

func TestADiffWithoutObserveDoesNotProveTheCustodyOfAnAddition(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.binder.produced = nil
	result, err := f.service.Diff(context.Background(), DiffRequest{ContextName: testContextName})
	if err != nil || !result.Adds {
		t.Fatalf("diff = %+v (%v), want an addition predicted without proving custody", result, err)
	}
	f.refusedWith(t, applyNotAnAddition, "addon-nmstate cannot be added", "missing")
}

func TestADiffReportsAnObservationFailureOfAnAdditionRatherThanNoAddition(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	fault := errors.New("the record store failed")
	f.capability.admitFault = fault
	result, err := f.service.Diff(context.Background(), DiffRequest{ContextName: testContextName})
	if !errors.Is(err, fault) {
		t.Fatalf("diff = %+v (%v), want the failed observation returned rather than an input that adds nothing", result, err)
	}
}

// unreadableOnceArmed fails the next read of one operation record once armed,
// with the typed failure an unreadable record reports.
type unreadableOnceArmed struct {
	OperationStore
	id    string
	fault *armedFault
}

type armedFault struct {
	armed, fired bool
	skip         int
}

func (s unreadableOnceArmed) ReadOperation(ctx context.Context, id string) (operationstore.Operation, error) {
	if s.fault.armed && id == s.id {
		if s.fault.skip == 0 {
			s.fault.armed, s.fault.fired = false, true
			return operationstore.Operation{}, failure("context.state", "the operation record "+id+" is unreadable", "restore the context store")
		}
		s.fault.skip--
	}
	return s.OperationStore.ReadOperation(ctx, id)
}

func TestADiffReportsAnUnreadableLineageRecordOfAnAdditionRatherThanNoAddition(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	if _, err := apply(f.harness); err != nil {
		t.Fatal(err)
	}
	f.publish("rev-3", addonBinding("cluster", "nmstate", "metallb"))
	request := DiffRequest{ContextName: testContextName}
	if result, err := f.service.Diff(context.Background(), request); err != nil || result == nil || !result.Adds {
		t.Fatalf("diff over a readable lineage = %+v (%+v)", result, diagnostics.Of(err))
	}
	fault := &armedFault{skip: 1}
	base := f.service.options.Operations
	f.reconfigure(func(c *TestConfig) {
		c.Options.Operations = func(area, logs operationstore.Area) OperationStore {
			return unreadableOnceArmed{OperationStore: base(area, logs), id: root.ID, fault: fault}
		}
	})
	// After planning, the inert-policy verdict reads the lineage once.
	// Fail the subsequent read of the root during addition admission.
	f.capability.planned = func() { fault.armed = !fault.fired }
	result, err := f.service.Diff(context.Background(), request)
	if !fault.fired {
		t.Fatal("no read of the root's operation record followed the planning of the input")
	}
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "context.state" || !strings.Contains(reported[0].Message, root.ID) {
		t.Fatalf("diff = %+v (%+v), want the unreadable record reported", result, reported)
	}
}

func secretObject(name, source string) api.Object {
	return api.NewObject(api.Secret, name, api.Value{}, api.MapValue(api.FieldValue{Name: "source", Value: api.StringValue(source)}))
}

// A Secret the added instance names for the first time is added beside it; a
// Secret that no added block names, that a lineage block already names, or
// that changed or went away is no addition.
func TestAnAdditiveApplyAdmitsOnlyANewSecretAnAddedBlockNames(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"), secretObject(addonSecret, "file:one"))
	if result, err := apply(f.harness); err != nil || result.Receipt.State != "done" {
		t.Fatalf("an added Secret the added block names refused: %+v (%v)", result, diagnostics.Of(err))
	}
	if head, _ := durableOperation(t, f.harness); head.Predecessor == "" {
		t.Fatalf("the apply was no addition: %+v", head)
	}
	refused := map[string]struct {
		initial, next []api.Object
		stop          diagnostics.Stop
		fragments     []string
	}{
		"an added Secret no added block names": {
			next: []api.Object{addonBinding("cluster", "nmstate"), secretObject("unrelated", "file:one")},
			stop: applyNotAnAddition, fragments: []string{"Secret unrelated is added", "no added block names it"},
		},
		"an added Secret a lineage block already names": {
			initial: []api.Object{addonBinding("cluster", "nmstate")},
			next:    []api.Object{addonBinding("cluster", "nmstate", "metallb"), secretObject(addonSecret, "file:one")},
			stop:    applyNotAnAddition, fragments: []string{"Secret " + addonSecret + " is added"},
		},
		"a changed Secret": {
			initial: []api.Object{secretObject(addonSecret, "file:one")},
			next:    []api.Object{addonBinding("cluster", "nmstate"), secretObject(addonSecret, "file:two")},
			stop:    applyInputChanged, fragments: []string{"changes Secret/" + addonSecret},
		},
		"a removed Secret": {
			initial: []api.Object{secretObject(addonSecret, "file:one")},
			next:    []api.Object{addonBinding("cluster", "nmstate")},
			stop:    applyInputChanged, fragments: []string{"removes Secret/" + addonSecret},
		},
	}
	for name, test := range refused {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, test.initial...)
			f.root(t)
			ran := len(f.capability.applies)
			f.publish("rev-2", test.next...)
			f.refusedWith(t, test.stop, test.fragments...)
			if len(f.capability.applies) != ran {
				t.Fatalf("a refused apply ran %v", f.capability.applies[ran:])
			}
		})
	}
}

func TestAnAdditiveApplyAdmitsACephSignOnWithTheProviderOnlyItNames(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	ran := slices.Clone(f.capability.applies)
	f.publish("rev-2", signOnOf("sso", "corp"), providerOf("corp", "https://idp.example.test"), secretObject(signOnSecret, "file:one"))
	if result, err := apply(f.harness); err != nil || result.Receipt.State != "done" {
		t.Fatalf("the added sign-on refused: %+v (%v)", result, diagnostics.Of(err))
	}
	head, plan := headPlan(t, f.harness)
	if head.Predecessor != root.ID || !slices.Equal(blockIDs(plan), []string{"signon-sso"}) {
		t.Fatalf("the head %+v plans %v", head, blockIDs(plan))
	}
	if block, _ := plan.Block("signon-sso"); !slices.Equal(block.Prerequisites, []string{"producer-a"}) || len(block.Dependencies) != 0 {
		t.Fatalf("the added sign-on waits for %v and has prerequisites %v", block.Dependencies, block.Prerequisites)
	}
	if got := f.capability.applies[len(ran):]; !slices.Equal(got, []string{"signon-sso"}) {
		t.Fatalf("the additive apply ran %v", got)
	}
	if !slices.Equal(f.binder.bound[len(f.binder.bound)-1:], []string{signOnSecret}) {
		t.Fatalf("bound %v, want only the sign-on's Secret in the added binding", f.binder.bound)
	}
	if _, err := destroy(f.harness); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if got := f.capability.destroys; !slices.Equal(got, []string{"signon-sso", "producer-a"}) {
		t.Fatalf("destroyed %v, want the sign-on before the cluster's blocks", got)
	}
	refused := map[string]struct {
		initial, next []api.Object
		stop          diagnostics.Stop
		fragments     []string
	}{
		"an added OIDCProvider no added sign-on names": {
			next: []api.Object{signOnOf("sso", "corp"), providerOf("corp", "https://idp.example.test"), providerOf("spare", "https://other.example.test")},
			stop: applyInputChanged, fragments: []string{"adds OIDCProvider/corp, OIDCProvider/spare", "CephSignOn/sso"},
		},
		"an added OIDCProvider alone": {
			next: []api.Object{providerOf("spare", "https://other.example.test")},
			stop: applyInputChanged, fragments: []string{"adds OIDCProvider/spare"},
		},
		"a changed OIDCProvider": {
			initial: []api.Object{providerOf("corp", "https://idp.example.test")},
			next:    []api.Object{signOnOf("sso", "corp"), providerOf("corp", "https://moved.example.test")},
			stop:    applyInputChanged, fragments: []string{"changes OIDCProvider/corp"},
		},
		"a sign-on beside another changed object": {
			initial: []api.Object{serverObject("s", "v1")},
			next:    []api.Object{serverObject("s", "v2"), signOnOf("sso", "corp"), providerOf("corp", "https://idp.example.test")},
			stop:    applyInputChanged, fragments: []string{"CephSignOn/sso", "changes ArtifactServer/s"},
		},
		"a removed sign-on beside an added one": {
			initial: []api.Object{signOnOf("old", "corp"), providerOf("corp", "https://idp.example.test")},
			next:    []api.Object{signOnOf("new", "corp"), providerOf("corp", "https://idp.example.test")},
			stop:    applyInputChanged, fragments: []string{"removes CephSignOn/old"},
		},
	}
	for name, test := range refused {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, test.initial...)
			f.root(t)
			ran := len(f.capability.applies)
			f.publish("rev-2", test.next...)
			f.refusedWith(t, test.stop, test.fragments...)
			if len(f.capability.applies) != ran {
				t.Fatalf("a refused apply ran %v", f.capability.applies[ran:])
			}
		})
	}
}

func TestAnAddedSignOnTheStorageCapabilityRefusesNamesItsReason(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.capability.admitFault = testRefusal.Fail("the completed apply installed no management gateway of CephCluster cluster", "declare a mgmt-gateway service")
	f.publish("rev-2", signOnOf("sso", "corp"), providerOf("corp", "https://idp.example.test"))
	_, err := apply(f.harness)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != testRefusal.Code || !strings.Contains(reported[0].Message, "no management gateway") {
		t.Fatalf("the refused sign-on reported %+v (%v)", reported, err)
	}
}
