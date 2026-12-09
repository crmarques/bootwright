package lifecycle

import (
	"context"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func rootEffect(machine, object string) reconciliation.LocatedEffect {
	return reconciliation.LocatedEffect{Class: reconciliation.EffectConfiguration, Location: "machine/" + machine + "/root", Object: object}
}

// releasedMachine realizes its Machine and releases it, as a bare-metal
// Machine's removal does, leaving the root in place.
type releasedMachine struct{ coveringMachine }

func (releasedMachine) hostRelation() HostRelation { return Realizes }

func (m releasedMachine) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(m, block)
}

func (releasedMachine) ReleasesMachine(block reconciliation.Block) bool { return block.ID == "machine" }

func TestAnEffectWithNoDispositionRefusesBeforeRegistration(t *testing.T) {
	t.Parallel()
	h, _ := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	h.capability.effects = map[string][]reconciliation.LocatedEffect{"storage": {rootEffect("rhel-02", "the storage unit")}}
	_, err := destroy(h)
	reported := diagnostics.Of(err)
	if firstCode(err) != "destroy.inverse-unstated" || !strings.Contains(reported[0].Message, "storage") || !strings.Contains(reported[0].Message, "machine/rhel-02/root") || len(h.capability.destroys) != 0 {
		t.Fatalf("an effect with no disposition = %v, removed %v", reported, h.capability.destroys)
	}
	if current, _ := durableOperation(t, h); current.ID != applied.ID {
		t.Fatalf("an effect with no disposition registered %s", current.ID)
	}
}

func TestAnEffectOnACoveredLocationLeavesWithItsCoveringStep(t *testing.T) {
	t.Parallel()
	applied, err := reconciliation.NewPlan(reconciliation.Apply, hostedDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		coverage    string
		releases    bool
		relaxations map[string]string
		claim       string
		reason      string
		exit        string
		unbound     bool
		want        reconciliation.Disposition
	}{
		"a step that does not retire":            {coverage: reconciliation.CoverageDeleted, unbound: true, want: reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: []string{"machine"}}},
		"a removed claim on a deleted Machine":   {coverage: reconciliation.CoverageDeleted, unbound: true, claim: reconciliation.DispositionRemoved, want: reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}},
		"a removed claim on a waived host stays": {coverage: reconciliation.CoverageRootErased, relaxations: map[string]string{"rhel-01": EraseRetain}, claim: reconciliation.DispositionRemoved, want: reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}},
		"a host that stays":                      {coverage: reconciliation.CoverageDataDisks, want: reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: []string{"machine"}}},
		"a removed claim on a host that stays":   {coverage: reconciliation.CoverageDataDisks, claim: reconciliation.DispositionRemoved, want: reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}},
		"a deleting Machine step":                {coverage: reconciliation.CoverageDeleted, want: reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: []string{"machine"}}},
		"a released Machine":                     {releases: true, want: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedReleasedMachine}},
		"a released Machine keeps a claim naming an exit": {releases: true, claim: reconciliation.DispositionRetained, reason: reconciliation.RetainedNotRead, exit: "eject it with the BMC's own tools",
			want: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedNotRead, Exit: "eject it with the BMC's own tools"}},
		"a claim with no exit gives way to the release": {releases: true, claim: reconciliation.DispositionRetained, reason: reconciliation.RetainedNotRead, want: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedReleasedMachine}},
		"a waiver overrides a claim naming an exit": {coverage: reconciliation.CoverageRootErased, relaxations: map[string]string{"rhel-01": EraseRetain}, claim: reconciliation.DispositionRetained, reason: reconciliation.RetainedNotRead, exit: "eject it with the BMC's own tools",
			want: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorWaiver}},
		"an erase waived": {coverage: reconciliation.CoverageRootErased, relaxations: map[string]string{"rhel-01": EraseRetain}, want: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorWaiver}},
	} {
		t.Run(name, func(t *testing.T) {
			effect := rootEffect("rhel-01", "the storage unit")
			effect.Disposition = reconciliation.Disposition{Kind: test.claim, Reason: test.reason, Exit: test.exit}
			testCapability := &testCapability{effects: map[string][]reconciliation.LocatedEffect{"storage": {effect}}}
			c := &retiringTestCapability{onlineTestCapability: &onlineTestCapability{testCapability: testCapability}, hosts: map[string][]string{"storage": {"rhel-01"}}}
			covers, needs := test.coverage, reconciliation.NeedHostReleased
			if test.unbound {
				needs = ""
			}
			resolver := coverageResolver(c, &covers, &needs)
			if test.releases {
				resolver[CapabilityBinding{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}] = releasedMachine{coveringMachine{machineBinding{c}, &covers}}
			}
			preview, err := RemovalPreview(context.Background(), resolver, applied, test.relaxations)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			storage, _ := preview.Plan.Block("storage")
			if storage.Inverse == nil || len(storage.Inverse.Effects) != 1 || !storage.Inverse.Effects[0].Disposition.Equal(test.want) {
				t.Fatalf("the step froze %+v, want its effect %+v", storage.Inverse, test.want)
			}
		})
	}
}

// A service effect has no Machine location the coverage can read: it leaves
// with every step its own step leaves with, so the service counts gone only
// once every host the step retires with is (ceph.md "Removal and
// concurrency").
func TestAServiceEffectLeavesWithEveryStepItsStepLeavesWith(t *testing.T) {
	t.Parallel()
	applied, err := reconciliation.NewPlan(reconciliation.Apply, hostedDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		coverage, relaxation, reason string
	}{
		"a deleting Machine step":            {coverage: reconciliation.CoverageDeleted},
		"a host that stays":                  {coverage: reconciliation.CoverageDataDisks},
		"a waived erase keeps it":            {coverage: reconciliation.CoverageRootErased, relaxation: EraseRetain, reason: reconciliation.RetainedOperatorWaiver},
		"an abandoned Machine step keeps it": {coverage: reconciliation.CoverageDeleted, relaxation: Abandon, reason: reconciliation.RetainedAbandonment},
	} {
		t.Run(name, func(t *testing.T) {
			effect := reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.ServiceOf("ceph", "storage"), "the storage pool")
			c := &retiringTestCapability{onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{effects: map[string][]reconciliation.LocatedEffect{"storage": {effect}}}}, hosts: map[string][]string{"storage": {"rhel-01"}}}
			covers, needs := test.coverage, reconciliation.NeedHostReleased
			var relaxations map[string]string
			if test.relaxation != "" {
				relaxations = map[string]string{"rhel-01": test.relaxation}
			}
			preview, err := RemovalPreview(context.Background(), coverageResolver(c, &covers, &needs), applied, relaxations)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			storage, _ := preview.Plan.Block("storage")
			want := reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: storage.Inverse.LeavesWith}
			if test.reason != "" {
				want = reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: test.reason}
			}
			if len(storage.Inverse.LeavesWith) == 0 || len(storage.Inverse.Effects) != 1 || !storage.Inverse.Effects[0].Disposition.Equal(want) {
				t.Fatalf("the step froze %+v, want its service effect %+v", storage.Inverse, want)
			}
		})
	}
}

// movedRemoval seeds a removal that stops after registering, under the
// first build's answers, then moves the answers and the frozen plan as the
// test says before each later decision.
func movedRemoval(t *testing.T, outcome reconciliation.Outcome, freeze, move func(*harness, *retiringTestCapability)) (*harness, operationstore.Operation) {
	t.Helper()
	h, capability := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	if freeze != nil {
		freeze(h, capability)
	}
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: outcome}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	registered, _ := durableOperation(t, h)
	move(h, capability)
	return h, registered
}

// requireMovedBeforeAnyEffect holds a continuation and its preview to the
// refusal, with no capability call and the removal unchanged. A replacement
// of a failed removal plans again under this build, so it proves the frozen
// inverse only where an unproved step of it remains (decider.replacing).
func requireMovedBeforeAnyEffect(t *testing.T, h *harness, registered operationstore.Operation, step, code string) {
	t.Helper()
	calls := len(h.capability.calls)
	_, err := destroy(h)
	if firstCode(err) != code || len(h.capability.calls) != calls {
		t.Fatalf("a moved inverse = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
	}
	if reported := diagnostics.Of(err)[0]; code == "destroy.inverse-moved" && (!strings.Contains(reported.Message, step) || !strings.Contains(reported.Remediation, registered.ID)) {
		t.Fatalf("refusal = %+v, want the step %s and the removal named", reported, step)
	}
	if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != code {
		t.Fatalf("the preview of a moved inverse = %v", diagnostics.Of(err))
	}
	if code != "destroy.inverse-moved" {
		return
	}
	if after, _ := durableOperation(t, h); after.ID != registered.ID || after.State != registered.State {
		t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
	}
}

func TestARecomputedEffectOrBasisThatDiffersRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	declared := func(h *harness, _ *retiringTestCapability) {
		h.capability.effects = map[string][]reconciliation.LocatedEffect{"installation": {rootEffect("rhel-01", "the installed unit")}}
		h.capability.noAction = map[string]bool{"installation": true}
	}
	for name, move := range map[string]func(*harness, *retiringTestCapability){
		"a moved effect": func(h *harness, _ *retiringTestCapability) {
			h.capability.effects = map[string][]reconciliation.LocatedEffect{"installation": {rootEffect("rhel-01", "the installed units")}}
		},
		"a moved declaration of no action": func(h *harness, _ *retiringTestCapability) { h.capability.noAction = nil },
	} {
		t.Run(name, func(t *testing.T) {
			h, registered := movedRemoval(t, reconciliation.OutcomeUnknown, declared, move)
			requireMovedBeforeAnyEffect(t, h, registered, "installation", "destroy.inverse-moved")
		})
	}
	t.Run("a replacement with an unproved step", func(t *testing.T) {
		h, relaxer := relaxingHarness(t)
		claim := func(object string) {
			h.capability.effects = map[string][]reconciliation.LocatedEffect{"charlie": {reconciliation.RemovedEffect(reconciliation.EffectConfiguration, reconciliation.RootOf("charlie"), object)}}
		}
		claim("the charlie unit")
		replaced := unknownRelaxedRemoval(t, h, nil)
		claim("the charlie units")
		h.capability.mutex.Lock()
		h.capability.calls = nil
		h.capability.mutex.Unlock()
		h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
		_, err := destroyRelaxed(h, map[string]string{"bravo": EraseMetadataClear}, reconciliation.AuthorizationDataLoss)
		h.capability.mutex.Lock()
		calls := slices.Clone(h.capability.calls)
		h.capability.mutex.Unlock()
		if reported := diagnostics.Of(err); firstCode(err) != "destroy.inverse-moved" || len(calls) != 0 || !strings.Contains(reported[0].Message, "charlie") {
			t.Fatalf("the replacement of an unproved removal = %v after calls %v", reported, calls)
		}
		if len(relaxer.relaxed) == 0 || currentOperation(t, h) != replaced {
			t.Fatalf("the refusal was not a replacement's (relaxed %v) or registered %s over %s", relaxer.relaxed, currentOperation(t, h), replaced)
		}
	})
}

// Every member the inverse freezes is proved again before any effect, so a
// frozen plan whose member this build would compute otherwise refuses on
// continuation, on its preview and on a replacing destroy.
func TestProveInverseRefusesEveryFrozenMemberMoved(t *testing.T) {
	t.Parallel()
	unproved := map[string]string{}
	rows := map[string]func(*reconciliation.Plan){
		"Phase": func(plan *reconciliation.Plan) { inverseOfBlock(plan, "storage").Phase = reconciliation.PhasePreStop },
		"Inverted": func(plan *reconciliation.Plan) {
			edges := append([]string{}, blockOf(plan, "storage").Dependencies...)
			inverseOfBlock(plan, "storage").Inverted = &edges
		},
		"ReplaySafe": func(plan *reconciliation.Plan) {
			inverse := inverseOfBlock(plan, "storage")
			inverse.ReplaySafe = !inverse.ReplaySafe
		},
		"LeavesWith": func(plan *reconciliation.Plan) { inverseOfBlock(plan, "storage").LeavesWith = nil },
		"Covers": func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "machine").Covers = reconciliation.CoverageRootErased
		},
		"Needs": func(plan *reconciliation.Plan) { inverseOfBlock(plan, "storage").Needs = reconciliation.NeedRootGone },
		"Survivors": func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "storage").Survivors = []reconciliation.Survivor{{Machine: "rhel-02"}}
		},
		"KeptHosts": func(plan *reconciliation.Plan) { inverseOfBlock(plan, "storage").KeptHosts = []string{"rhel-01"} },
		"Blanks": func(plan *reconciliation.Plan) {
			inverse := inverseOfBlock(plan, "storage")
			inverse.KeptHosts, inverse.Blanks = []string{"rhel-01"}, []string{"rhel-01"}
			inverse.Effects = append(inverse.Effects, reconciliation.BlankedRoot("rhel-01"))
			slices.SortFunc(inverse.Effects, reconciliation.CompareEffects)
			blockOf(plan, "storage").Consumes = reconciliation.ConsumedBy(inverse.Effects)
		},
		"Effects": func(plan *reconciliation.Plan) {
			effect := rootEffect("rhel-01", "the storage unit")
			effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: []string{"machine"}}
			inverseOfBlock(plan, "storage").Effects = []reconciliation.LocatedEffect{effect}
		},
		"Recorded": func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "storage").Recorded = &reconciliation.Recorded{Answer: reconciliation.RecordedSkip}
		},
		"Effects taken back": func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "storage").Effects = []reconciliation.LocatedEffect{{Class: reconciliation.EffectRegenerable, Location: "service/ArtifactServer/registry",
				Object: "the images of the storage unit", Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionTakenBackBy, Blocks: []string{"machine"}}}}
		},
		"Basis": func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "storage").Basis = reconciliation.BasisDeclared
			blockOf(plan, "storage").Impacts = []string{}
		},
		"Hosts": func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "storage").Hosts = []reconciliation.HostNeed{{Machine: "rhel-02", Power: reconciliation.PowerOn}}
		},
		"Influence": func(plan *reconciliation.Plan) { inverseOfBlock(plan, "storage").Influence = []string{"rhel-02"} },
		"Unread":    func(plan *reconciliation.Plan) { inverseOfBlock(plan, "storage").Unread = true },
		"OnKept": func(plan *reconciliation.Plan) {
			inverse := inverseOfBlock(plan, "storage")
			inverse.OnKept, inverse.KeptReason = reconciliation.OnKeptUntouched, ""
		},
		"OnReleased": func(plan *reconciliation.Plan) {
			inverse := inverseOfBlock(plan, "storage")
			inverse.OnReleased = map[string]string{reconciliation.OnReleasedErase: reconciliation.OnReleasedRefuses}[inverse.OnReleased]
			if inverse.OnReleased == "" {
				inverse.OnReleased = reconciliation.OnReleasedErase
			}
		},
		"KeptReason": func(plan *reconciliation.Plan) {
			inverse := inverseOfBlock(plan, "storage")
			inverse.OnKept, inverse.KeptReason = reconciliation.OnKeptRefuses, "a reason an earlier build declared"
		},
		"Relaxed": func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "storage").Relaxed = []reconciliation.RelaxedLocus{{Machine: "rhel-01", Method: reconciliation.RelaxAbandon}}
		},
	}
	// A whole destroy never keeps hosts, so the record read refuses these
	// members there; the staged destroy that freezes them re-proves them in
	// the tests named.
	stagedOnly := map[string]string{
		"KeptHosts": "TestAKeptAnswerTheRecordsNoLongerProveRefusesBeforeAnyEffect",
		"Blanks":    "TestAContinuedRootDiskResetIsReprovedBeforeAnyEffect",
	}
	// A continuation naming no token refuses a frozen relaxation it does not
	// name; the continuation that names it is proved in the test named.
	tokenNamed := map[string]string{"Relaxed": "TestAContinuationRefusesAMovedRelaxedLocus"}
	members := reflect.TypeFor[reconciliation.Inverse]()
	for index := range members.NumField() {
		field := members.Field(index).Name
		_, proved := rows[field]
		if _, excepted := unproved[field]; proved == excepted {
			t.Errorf("the frozen inverse member %s has no mutation row and is not a listed exception", field)
		}
	}
	for field, mutate := range rows {
		t.Run(field, func(t *testing.T) {
			h, registered := movedRemoval(t, reconciliation.OutcomeUnknown, nil, func(h *harness, _ *retiringTestCapability) {
				refreeze(t, h, currentOperation(t, h), mutate)
			})
			step, code := "storage", "destroy.inverse-moved"
			if field == "Covers" {
				step = "machine"
			}
			if staged := stagedOnly[field]; staged != "" {
				code = "operations.record-invalid"
			}
			if named := tokenNamed[field]; named != "" {
				calls := len(h.capability.calls)
				if _, err := destroy(h); firstCode(err) != "authorize.relaxation-changed" || len(h.capability.calls) != calls {
					t.Fatalf("a continuation naming no relaxation = %v", diagnostics.Of(err))
				}
				code = "destroy.inverse-moved"
				if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != code {
					t.Fatalf("the preview of a moved inverse = %v", diagnostics.Of(err))
				}
				return
			}
			requireMovedBeforeAnyEffect(t, h, registered, step, code)
		})
	}
}

func blockOf(plan *reconciliation.Plan, id string) *reconciliation.Block {
	index := slices.IndexFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.ID == id })
	return &plan.Blocks[index]
}

func inverseOfBlock(plan *reconciliation.Plan, id string) *reconciliation.Inverse {
	block := blockOf(plan, id)
	if block.Inverse == nil {
		block.Inverse = &reconciliation.Inverse{}
	}
	return block.Inverse
}

// refreeze rewrites an operation's frozen plan with one member moved, as an
// earlier build would have frozen it, and points its operation at the new
// digest, so only the re-proof can tell.
func refreeze(t *testing.T, h *harness, id string, mutate func(*reconciliation.Plan)) {
	t.Helper()
	target, digest := path.Join(id, "plan.json"), ""
	republish(t, h, target, target, func(plan *reconciliation.Plan) {
		mutate(plan)
		var err error
		if digest, err = plan.Digest(); err != nil {
			t.Fatal(err)
		}
	})
	changeOperation(t, h, id, func(operation *operationstore.Operation) { operation.PlanDigest = digest })
}

// A cluster's effect is gone only once every node it has is gone, and leaves
// with the covering step of each node, never the first node's alone.
func TestAClusterEffectLeavesWithTheCoveringStepOfEveryNode(t *testing.T) {
	t.Parallel()
	cluster := reconciliation.Location{Scope: reconciliation.LocationCluster, Name: "compact"}
	locations := effectLocations{
		covers: map[string][]effectCover{"node-1": {{block: "machine-node-1", coverage: reconciliation.CoverageDeleted}}},
		nodes:  map[string][]string{"compact": {"node-1", "node-2"}},
	}
	if gone := locations.gone(cluster, nil); gone != nil {
		t.Fatalf("a cluster with node-2 staying counts gone through %v", gone)
	}
	locations.covers["node-2"] = []effectCover{{block: "machine-node-2", coverage: reconciliation.CoverageDeleted}, {block: "erase-node-2", coverage: reconciliation.CoverageRootErased}}
	gone := locations.gone(cluster, nil)
	if want := [][]string{{"machine-node-1"}, {"machine-node-2", "erase-node-2"}}; !reflect.DeepEqual(gone, want) {
		t.Fatalf("the cluster is gone through %v, want %v", gone, want)
	}
	for leavesWith, want := range map[string][]string{"": {"machine-node-1", "machine-node-2"}, "erase-node-2": {"erase-node-2", "machine-node-1"}} {
		if blocks := leavingWith(gone, strings.Fields(leavesWith)); !slices.Equal(blocks, want) {
			t.Errorf("the cluster effect leaves with %v under leavesWith %q, want every node's step %v", blocks, leavesWith, want)
		}
	}
}

// A step that does not retire with its hosts still states in the destroy
// preview the step its effects leave with.
func TestThePreviewNamesTheStepANonRetiringStepsEffectLeavesWith(t *testing.T) {
	h, c := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	covers, needs := reconciliation.CoverageDeleted, ""
	h.reconfigure(func(cfg *TestConfig) { cfg.Capabilities = coverageResolver(c, &covers, &needs) })
	h.capability.effects = map[string][]reconciliation.LocatedEffect{"storage": {rootEffect("rhel-01", "the storage unit")}}
	completeApply(t, h)
	result, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for _, step := range result.Steps {
		if step.ID == "storage" && !slices.Equal(step.LeavesWith, []string{"machine"}) {
			t.Fatalf("the preview states the step %s leaves with %v, want [machine]", step.ID, step.LeavesWith)
		}
	}
}

// A continuation naming the relaxation its plan froze on a part of a step
// refuses destroy.inverse-moved before any effect when this build no longer
// offers that relaxation of that step.
func TestAContinuationRefusesAMovedRelaxedLocus(t *testing.T) {
	t.Parallel()
	h, registered := movedRemoval(t, reconciliation.OutcomeUnknown, nil, func(h *harness, _ *retiringTestCapability) {
		refreeze(t, h, currentOperation(t, h), func(plan *reconciliation.Plan) {
			inverseOfBlock(plan, "storage").Relaxed = []reconciliation.RelaxedLocus{{Machine: "rhel-01", Method: reconciliation.RelaxAbandon}}
		})
	})
	calls := len(h.capability.calls)
	_, err := destroyRelaxed(h, map[string]string{"rhel-01": Abandon})
	if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
		t.Fatalf("a moved relaxed part = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
	}
	if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, "storage") || !strings.Contains(reported.Message, "abandon=rhel-01") || !strings.Contains(reported.Remediation, registered.ID) {
		t.Fatalf("refusal = %+v, want the step, the token and the removal named", reported)
	}
}
