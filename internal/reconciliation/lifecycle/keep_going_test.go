package lifecycle

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type refusingRemoval struct {
	*testCapability
	outcome reconciliation.Outcome
	failure error
}

func (r *refusingRemoval) Destroy(ctx context.Context, execution Execution) (Result, error) {
	result, err := r.testCapability.Destroy(ctx, execution)
	if execution.Block.ID == "worker-a" && r.failure != nil {
		return Result{Outcome: r.outcome}, r.failure
	}
	return result, err
}

var targetLocalRemoval = diagnostics.Stop{
	Code: "test.removal-local", Cause: diagnostics.CauseTarget, Certainty: diagnostics.CertaintyNone, Confinement: diagnostics.ConfinementTarget,
}

type refusingApply struct{ *testCapability }

func (r refusingApply) Apply(ctx context.Context, execution Execution) (Result, error) {
	result, err := r.testCapability.Apply(ctx, execution)
	if err == nil && execution.Block.ID == "worker-a" {
		return Result{Outcome: reconciliation.OutcomeFailed}, targetLocalRemoval.Fail("target refused", "")
	}
	return result, err
}

func TestApplyKeepGoingStartsOnlyIndependentWorkAfterAConfinedFailure(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{false, true} {
		first, peer, other := definition("worker-a"), definition("worker-b"), definition("worker-c")
		first.Throttle = reconciliation.CephOrchestratorKey("alpha")
		peer.Throttle = first.Throttle
		h := scheduled(t, 1, first, peer, other,
			windowed("preflight", "dependent"),
			keyed(dependent("dependent", first.ID, "preflight"), "bmc-media:independent"))
		h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: refusingApply{h.capability}} })
		asked := ApplyRequest{ContextName: testContextName, Command: Command{KeepGoing: keep}, SkipConfirmation: true}
		result, err := h.service.Apply(t.Context(), asked)
		expected := []string{"worker-a"}
		unstarted := []string{"worker-c"}
		if keep {
			expected = append(expected, "worker-c")
			unstarted = nil
		}
		if err == nil || result == nil || result.Receipt.State != "failed" || result.KeepGoing != keep ||
			!slices.Equal(h.capability.applies, expected) || !slices.Equal(result.UnstartedBranches, unstarted) ||
			strings.HasSuffix(result.NextCommand, " --keep-going") != keep {
			t.Fatalf("keep-going %t: result %+v (%+v), attempts %v", keep, result, diagnostics.Of(err), h.capability.applies)
		}
	}
}

func TestDestroyKeepGoingContinuesAnIndependentRemovalAndRetriesWhatRemains(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"), dependent("worker-b", "provider"))
	capability := &refusingRemoval{
		testCapability: h.capability, outcome: reconciliation.OutcomeFailed,
		failure: targetLocalRemoval.Fail("the provider refused this guest's removal", "restore the guest's native removal"),
	}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: capability} })
	h.capability.secrets = []string{"lab-bmc-credentials"}
	completeApply(t, h)

	request := DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true}
	result, err := h.service.Destroy(t.Context(), request)
	if err == nil || result == nil || result.Receipt.State != "failed" {
		t.Fatalf("incomplete removal = %+v, %v", result, err)
	}
	if !slices.Equal(h.capability.destroys, []string{"worker-a", "worker-b"}) {
		t.Fatalf("removals = %v", h.capability.destroys)
	}
	assertRemainingRemoval(t, result.Blocks)
	if len(h.binder.released) != 0 {
		t.Fatalf("partial destroy released %v", h.binder.released)
	}
	if !strings.HasSuffix(result.NextCommand, " --keep-going") {
		t.Fatalf("next command = %q", result.NextCommand)
	}
	status, err := h.service.Status(t.Context(), StatusRequest{ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	assertRemainingRemoval(t, status.Lifecycle.Blocks)

	before := untouchedOf(h)
	preview, err := h.service.Plan(t.Context(), PlanRequest{
		ContextName: testContextName, Verb: reconciliation.Destroy, Readiness: true, Command: Command{KeepGoing: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	before.require(t, h)
	if !preview.KeepGoing || len(preview.Steps) != 2 ||
		preview.Steps[0].ID != "worker-a" || preview.Steps[0].PreviousFailure == nil ||
		preview.Steps[0].PreviousFailure.Code != targetLocalRemoval.Code ||
		preview.Steps[1].ID != "provider" || !slices.Equal(preview.Steps[1].After, []int{1}) {
		t.Fatalf("retry preview = %+v", preview)
	}

	// A subsequent inverse can prove the operator already removed the guest.
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnchanged}}
	capability.failure = nil
	result, err = h.service.Destroy(t.Context(), request)
	if err != nil || result == nil || result.Receipt.State != "done" || result.Blocks[0].Outcome != "unchanged" ||
		!slices.Equal(h.capability.destroys, []string{"worker-a", "worker-b", "worker-a", "provider"}) {
		t.Fatalf("retry = %+v, %v, removals = %v", result, err, h.capability.destroys)
	}
	if !slices.Equal(h.binder.released, []string{"bind-1"}) {
		t.Fatalf("completed destroy released %v", h.binder.released)
	}
}

func assertRemainingRemoval(t *testing.T, blocks []BlockResult) {
	t.Helper()
	if len(blocks) != 3 || blocks[0].ID != "worker-a" || blocks[0].Failure == nil ||
		blocks[0].Failure.Code != targetLocalRemoval.Code || blocks[1].ID != "worker-b" || blocks[1].State != "done" ||
		blocks[2].ID != "provider" || !slices.Equal(blocks[2].WaitsFor, []string{"worker-a"}) {
		t.Fatalf("remaining cleanup = %+v", blocks)
	}
}

func TestDestroyKeepGoingFencesTheFailedBlocksThrottle(t *testing.T) {
	t.Parallel()
	provider := definition("provider")
	a, b, c := dependent("worker-a", provider.ID), dependent("worker-b", provider.ID), dependent("worker-c", provider.ID)
	a.Throttle = reconciliation.CephOrchestratorKey("alpha")
	b.Throttle = a.Throttle
	c.Throttle = reconciliation.CephOrchestratorKey("bravo")
	h := scheduled(t, 1, provider, a, b, c)
	h.reconfigure(func(config *TestConfig) {
		config.Capabilities = testResolver{capability: &refusingRemoval{
			testCapability: h.capability, outcome: reconciliation.OutcomeFailed,
			failure: targetLocalRemoval.Fail("target refused", ""),
		}}
	})
	completeApply(t, h)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true})
	if err == nil || !slices.Equal(h.capability.destroys, []string{"worker-a", "worker-c"}) {
		t.Fatalf("destroy reported %v after %v", err, h.capability.destroys)
	}
}

func TestKeepGoingSettlesQueuedFailuresBeforeAdmittingAnotherBlock(t *testing.T) {
	t.Parallel()
	first, peer, other := definition("first"), definition("peer"), definition("other")
	first.Throttle = reconciliation.CephOrchestratorKey("alpha")
	peer.Throttle = first.Throttle
	run := windowScheduler(t, reconciliation.BlockStates{
		"first": reconciliation.BlockPending, "peer": reconciliation.BlockPending, "other": reconciliation.BlockPending,
	}, first, peer, other)
	run.service.capabilities = testResolver{}
	run.bound, run.keepGoing = 2, true
	run.running["first"], run.running["other"] = true, true
	run.worked["first"], run.worked["other"] = true, true
	run.throttled[first.Throttle] = 1
	run.results <- step{block: "other", state: reconciliation.BlockDone}
	run.results <- step{block: "first", state: reconciliation.BlockFailed, err: targetLocalRemoval.Fail("target refused", "")}
	run.admit(t.Context())
	if len(run.running) != 0 || run.states.Of(peer.ID) != reconciliation.BlockPending || !run.fenced["key:"+first.Throttle] {
		t.Fatalf("running = %v, peer = %s, fence = %v", run.running, run.states.Of(peer.ID), run.fenced)
	}
}

func TestDestroyKeepGoingStopsOnUnprovedOrUnclassifiedFailures(t *testing.T) {
	for _, test := range []struct {
		name    string
		keep    bool
		outcome reconciliation.Outcome
		failure error
	}{
		{"default", false, reconciliation.OutcomeFailed, targetLocalRemoval.Fail("target refused", "")},
		{"unclassified", true, reconciliation.OutcomeFailed, errors.New("the shared runtime failed")},
		{"mixed-causes", true, reconciliation.OutcomeFailed, errors.Join(targetLocalRemoval.Fail("target refused", ""), errors.New("the store failed"))},
		{"unproved", true, reconciliation.OutcomeUnknown, targetLocalRemoval.Fail("target refused", "")},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			h := scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"), dependent("worker-b", "provider"))
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = testResolver{capability: &refusingRemoval{testCapability: h.capability, outcome: test.outcome, failure: test.failure}}
			})
			completeApply(t, h)
			_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: test.keep}, SkipConfirmation: true})
			if err == nil || !slices.Equal(h.capability.destroys, []string{"worker-a"}) {
				t.Fatalf("err = %v, removals = %v", err, h.capability.destroys)
			}
		})
	}
}

func TestKeepGoingPreviewAndDestroyRespectAGlobalRefusal(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	completeApply(t, h)
	anotherHost(t, h)
	before := untouchedOf(h)
	preview, err := h.service.Plan(t.Context(), PlanRequest{
		ContextName: testContextName, Verb: reconciliation.Destroy, Readiness: true, Command: Command{KeepGoing: true},
	})
	if firstCode(err) != "engine.controller-other-host" || preview == nil ||
		!slices.ContainsFunc(preview.Checks, func(check PlanCheck) bool {
			return check.ID == "destroy-admission" && check.Status == "failed"
		}) {
		t.Fatalf("preview = %+v, err = %v", preview, err)
	}
	_, err = h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true})
	if firstCode(err) != "engine.controller-other-host" {
		t.Fatalf("destroy = %v", err)
	}
	before.require(t, h)
}

type retirementVerifier struct{ *retiringTestCapability }

func (*retirementVerifier) RetiresHost(terminal, dependent reconciliation.Block, machine string) bool {
	return terminal.ID == "verify" && dependent.ID == "storage" && machine == "storage-node"
}

func TestPendingRetirementUsesItsActualWitness(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{
		definition("storage"), dependent("verify", "storage"), onMachine(definition("other"), "storage-node"),
	})
	if err != nil {
		t.Fatal(err)
	}
	capability := &retirementVerifier{&retiringTestCapability{
		onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}},
		hosts:                map[string][]string{"storage": {"storage-node"}},
	}}
	service := NewForTest(TestConfig{Capabilities: testResolver{capability: capability}})
	phases := service.computePhases(plan)
	states := map[string]reconciliation.BlockState{
		"storage": reconciliation.BlockDone, "other": reconciliation.BlockDone, "verify": reconciliation.BlockFailed,
	}
	if pending := pendingRetirements(plan, phases, states); !slices.Equal(pending, []string{"storage"}) {
		t.Fatalf("pending retirement = %v, phases = %+v", pending, phases)
	}
	states["other"], states["verify"] = reconciliation.BlockPending, reconciliation.BlockDone
	if pending := pendingRetirements(plan, phases, states); len(pending) != 0 {
		t.Fatalf("retirement waits for unrelated work: %v", pending)
	}
}

func TestKeepGoingRetainsUnobservedEnrollmentAndRemovesIndependentEffects(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("enrollment", "provider"), definition("artifact"))
	h.capability.secrets = []string{"lab-bmc-credentials"}
	h.capability.outcomeFor = map[string]Result{"enrollment": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("the interrupted enrollment completed")
	}
	source := currentOperation(t, h)
	request := DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true}
	h.capability.observeErr = diagnostics.NewFailure("test.unknown", "ownership could not be read", "")
	if _, err := h.service.Destroy(t.Context(), request); !slices.ContainsFunc(diagnostics.Of(err), func(d diagnostics.Diagnostic) bool {
		return d.Code == "destroy.unproved-effects"
	}) || len(h.capability.destroys) != 0 {
		t.Fatalf("unclassified source error = %v, effects = %v", diagnostics.Of(err), h.capability.destroys)
	}
	h.capability.observeErr = machine.EnrollmentSudoTTYRefused("node", "operator")
	partial, err := h.service.Destroy(t.Context(), request)
	if err == nil || partial == nil || partial.Receipt.State != "paused" || !slices.Equal(h.capability.destroys, []string{"artifact"}) {
		t.Fatalf("partial destroy = %+v, %v, effects = %v", partial, err, h.capability.destroys)
	}
	if len(h.binder.released) != 0 || len(partial.Blocks) != 3 ||
		partial.Blocks[1].ID != "enrollment" || partial.Blocks[1].Unresolved == nil ||
		partial.Blocks[2].ID != "provider" || !slices.Equal(partial.Blocks[2].WaitsFor, []string{"enrollment"}) {
		t.Fatalf("partial blocks = %+v, released = %v", partial.Blocks, h.binder.released)
	}
	if !slices.Contains(h.capability.probes, "provider") {
		t.Fatalf("deferred provider skipped mandatory quiescence: %v", h.capability.probes)
	}
	status, err := h.service.Status(t.Context(), StatusRequest{ContextName: testContextName})
	if err != nil || status.Lifecycle.Blocks[1].Unresolved == nil {
		t.Fatalf("retained enrollment status = %+v, %v", status, err)
	}
	before := untouchedOf(h)
	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{KeepGoing: true}, Readiness: true})
	if err != nil || preview.Steps[1].Selection != StepResolve {
		t.Fatalf("retained enrollment preview = %+v, %v", preview, err)
	}
	before.require(t, h)
	if _, err := destroy(h); err == nil || !slices.Equal(h.capability.destroys, []string{"artifact"}) {
		t.Fatalf("plain destroy passed the unresolved proof: %v, effects = %v", err, h.capability.destroys)
	}
	rewriteState(t, h, path.Join(partial.Receipt.Operation, "status.json"), string(reconciliation.OperationRunning))
	h.workspace.evidence = evidenceBytes(t, reconciliation.Destroy, reconciliation.OperationRunning)
	sourceRecord := path.Join(source, "blocks", "enrollment", "state.json")
	record := h.workspace.area.files[sourceRecord]
	delete(h.workspace.area.files, sourceRecord)
	if _, err := h.service.Destroy(t.Context(), request); firstCode(err) != "engine.records-damaged" ||
		!slices.Equal(h.capability.destroys, []string{"artifact"}) {
		t.Fatalf("missing original enrollment record admitted work: %v, effects = %v", err, h.capability.destroys)
	}
	h.workspace.area.files[sourceRecord] = record
	h.capability.observeErr = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: []byte(`{"ok":true}`)}}
	finished, err := destroy(h)
	if err != nil || finished == nil || finished.Receipt.Operation != partial.Receipt.Operation || finished.Receipt.State != "done" ||
		!slices.Equal(h.capability.destroys, []string{"artifact", "enrollment", "provider"}) ||
		!slices.Equal(h.binder.released, []string{"bind-1"}) {
		t.Fatalf("resumed destroy = %+v, %v, effects = %v, released = %v", finished, err, h.capability.destroys, h.binder.released)
	}
}

func TestDeferredEnrollmentProtectsItsNativePowerTarget(t *testing.T) {
	t.Parallel()
	machineBlock := onMachine(dependent("machine", "provider"), "node")
	independent := onMachine(definition("independent"), "other")
	definitions := []reconciliation.BlockDefinition{definition("enrollment"), dependent("provider", "enrollment"), machineBlock, independent}
	gate, err := reconciliation.StopGateDefinition("managed", []reconciliation.Block{{BlockDefinition: machineBlock}, {BlockDefinition: independent}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := reconciliation.NewPlan(reconciliation.Destroy, append(definitions, gate))
	if err != nil {
		t.Fatal(err)
	}
	service := Service{capabilities: testResolver{capability: machineCapability{&testCapability{}}, bindings: []CapabilityBinding{
		{Kind: machineBlock.Kind, Implementation: machineBlock.Implementation},
	}}}
	held := heldRemovalBlocks(plan, map[string]error{"enrollment": machine.EnrollmentSudoTTYRefused("node", "operator")})
	block, _ := plan.Block(gate.ID)
	stops, _, err := service.gateMembers(invocation{plan: plan, gates: gateEntry{held: held}}, block, func(string) bool { return false })
	if err != nil || len(stops) != 1 || stops[0].ID != independent.ID || !held["machine"] {
		t.Fatalf("stops = %+v (%v), held = %v", stops, err, held)
	}
}

// Keep-going holds back only a confined failure's domain: a removal sharing
// its exclusive key waits, while an unrelated removal proceeds.
func TestKeepGoingHoldsBackOnlyTheConfinedFailuresDomain(t *testing.T) {
	t.Parallel()
	sharing := func(id string) reconciliation.BlockDefinition {
		value := dependent(id, "provider")
		value.Exclusive = []string{"path:/shared-pool"}
		return value
	}
	h := scheduled(t, 1, definition("provider"), sharing("worker-a"), sharing("worker-b"), dependent("worker-c", "provider"))
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &refusingRemoval{
			testCapability: h.capability, outcome: reconciliation.OutcomeFailed, failure: targetLocalRemoval.Fail("the provider refused this guest's removal", ""),
		}}
	})
	completeApply(t, h)
	result, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true})
	if err == nil || result == nil || result.Receipt.State != "failed" {
		t.Fatalf("keep-going removal = %+v, %v", result, err)
	}
	failed := slices.Index(h.capability.destroys, "worker-a")
	if failed < 0 || !slices.Contains(h.capability.destroys, "worker-c") || slices.Index(h.capability.destroys, "worker-b") > failed {
		t.Fatalf("removals after a confined failure of worker-a = %v", h.capability.destroys)
	}
	if !slices.Contains(h.capability.destroys[failed+1:], "worker-c") {
		t.Fatalf("the unrelated worker-c did not run after the confined failure: %v", h.capability.destroys)
	}
}

// hostedRemoval names each block's host Machines; the unreadable block's
// Machines become unreadable once its removal ran, after the removal plan
// read them.
type hostedRemoval struct {
	*refusingRemoval
	hosts      map[string][]string
	unreadable string
	ran        atomic.Bool
}

func (h *hostedRemoval) Destroy(ctx context.Context, execution Execution) (Result, error) {
	if execution.Block.ID == h.unreadable {
		defer h.ran.Store(true)
	}
	return h.refusingRemoval.Destroy(ctx, execution)
}

func (h *hostedRemoval) hostMachines(block reconciliation.Block) ([]string, error) {
	if block.ID == h.unreadable && h.ran.Load() {
		return nil, errors.New("the host Machines cannot be read")
	}
	return h.hosts[block.ID], nil
}

func keepGoingPastAHostedFailure(t *testing.T, unreadable string) []string {
	t.Helper()
	h := scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"), dependent("worker-b", "provider"), dependent("worker-c", "provider"))
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &hostedRemoval{
			refusingRemoval: &refusingRemoval{testCapability: h.capability, outcome: reconciliation.OutcomeFailed, failure: targetLocalRemoval.Fail("the provider refused this guest's removal", "")},
			hosts:           map[string][]string{"worker-a": {"host-1"}, "worker-b": {"host-1"}, "worker-c": {"host-2"}},
			unreadable:      unreadable,
		}}
	})
	completeApply(t, h)
	h.capability.destroys = nil
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true}); err == nil {
		t.Fatal("a keep-going removal past a confined failure completed")
	}
	return h.capability.destroys
}

// Keep-going holds back a removal on a Machine the confined failure runs on,
// while a removal on another Machine proceeds.
func TestKeepGoingHoldsBackARemovalOnTheConfinedFailuresMachine(t *testing.T) {
	t.Parallel()
	destroys := keepGoingPastAHostedFailure(t, "")
	failed := slices.Index(destroys, "worker-a")
	if failed < 0 || slices.Contains(destroys[failed+1:], "worker-b") || !slices.Contains(destroys, "worker-c") {
		t.Fatalf("removals after a confined failure on host-1 = %v", destroys)
	}
}

// A confined failure whose Machines cannot be read stops admission, since
// its domain is unknown.
func TestKeepGoingStopsAdmissionWhenTheConfinedFailuresMachinesAreUnreadable(t *testing.T) {
	t.Parallel()
	destroys := keepGoingPastAHostedFailure(t, "worker-a")
	if failed := slices.Index(destroys, "worker-a"); failed < 0 || len(destroys[failed+1:]) != 0 {
		t.Fatalf("removals after a confined failure with unreadable Machines = %v", destroys)
	}
}

func (c *hostedRemoval) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(c, block)
}

func TestAStopStepWhoseMachinesAreAllHeldRecordsItHeldThem(t *testing.T) {
	t.Parallel()
	machineBlock := onMachine(dependent("machine", "provider"), "node")
	independent := onMachine(definition("independent"), "other")
	definitions := []reconciliation.BlockDefinition{definition("enrollment"), dependent("provider", "enrollment"), machineBlock, independent}
	gate, err := reconciliation.StopGateDefinition("managed", []reconciliation.Block{{BlockDefinition: machineBlock}, {BlockDefinition: independent}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := reconciliation.NewPlan(reconciliation.Destroy, append(definitions, gate))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := plan.Block(gate.ID)
	for name, want := range map[string]gateEvidence{
		"all held":       {Machines: []string{}, Proof: "held"},
		"one stopped":    {Machines: []string{"other"}, Proof: "power"},
		"one proved off": {Machines: []string{"other"}, Proof: "entry"},
	} {
		run := invocation{plan: plan, gates: gateEntry{held: map[string]bool{"machine": true, "independent": true}, provedOff: map[string]bool{"independent": name == "one proved off"}}}
		var stops []reconciliation.Block
		if name != "all held" {
			run.gates.held["independent"] = false
			stops = []reconciliation.Block{{BlockDefinition: independent}}
		}
		if got := entryEvidence(run, block, stops); !slices.Equal(got.Machines, want.Machines) || got.Proof != want.Proof {
			t.Errorf("%s: the stop step records %+v, want %+v", name, got, want)
		}
	}
}
