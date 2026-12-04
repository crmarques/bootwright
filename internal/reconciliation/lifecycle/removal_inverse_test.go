package lifecycle

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func leavesWith(plan reconciliation.Plan) map[string][]string {
	frozen := map[string][]string{}
	for _, block := range plan.Blocks {
		if block.Inverse != nil && len(block.Inverse.LeavesWith) != 0 {
			frozen[block.ID] = block.Inverse.LeavesWith
		}
	}
	return frozen
}

func flaggedDestroys(c *testCapability, from int) map[string]bool {
	flagged := map[string]bool{}
	for _, execution := range c.executions[from:] {
		flagged[execution.Block.ID] = flagged[execution.Block.ID] || execution.RetiredWithHosts
	}
	return flagged
}

func TestARemovalFreezesWhatEachStepLeavesWithAndHandsThatToItsCapability(t *testing.T) {
	t.Parallel()
	h, _ := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	completeApply(t, h)
	applied := len(h.capability.executions)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	removal, _ := durableOperation(t, h)
	frozen := leavesWith(frozenPlan(t, h, removal.ID))
	if len(frozen) != 1 || !slices.Equal(frozen["storage"], []string{"machine"}) {
		t.Fatalf("the removal froze leaves-with %v, want storage with machine alone", frozen)
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	if result, err := destroy(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("continuation = %+v (%v)", result, err)
	}
	if flagged := flaggedDestroys(h.capability, applied); !flagged["storage"] || flagged["installation"] || flagged["machine"] || flagged["host"] {
		t.Fatalf("the frozen answer reached %v, want storage alone", flagged)
	}
}

func TestARecomputedLeavesWithThatDiffersRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	for name, arrange := range map[string]func(*retiringTestCapability){
		"a step this build no longer retires":                          func(c *retiringTestCapability) { c.removes["machine"] = false },
		"a step an earlier build registered without the frozen member": nil,
	} {
		t.Run(name, func(t *testing.T) {
			hosts := []string{"rhel-01"}
			if arrange == nil {
				hosts = nil
			}
			h, capability := retiringHarness(t, hostedDefinitions(), hosts)
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			requireFired(t, func() error { _, err := destroy(h); return err }())
			registered, _ := durableOperation(t, h)
			if arrange == nil {
				capability.hosts["storage"] = []string{"rhel-01"}
			} else {
				arrange(capability)
			}
			calls := len(h.capability.calls)
			_, err := destroy(h)
			if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
				t.Fatalf("a moved answer = %v after calls %v (%v)", diagnostics.Of(err), h.capability.calls[calls:], err)
			}
			reported := diagnostics.Of(err)[0]
			if !strings.Contains(reported.Message, "storage") || !strings.Contains(reported.Remediation, registered.ID) {
				t.Fatalf("refusal = %+v, want the step and the removal named", reported)
			}
			if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != "destroy.inverse-moved" {
				t.Fatalf("the preview of a moved answer = %v", diagnostics.Of(err))
			}
			if after, _ := durableOperation(t, h); after.ID != registered.ID || after.State != registered.State {
				t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
			}
		})
	}
}

func TestAFailedRemovalWithoutTheFrozenMemberIsReplacedByOneThatFreezesIt(t *testing.T) {
	t.Parallel()
	h, capability := retiringHarness(t, hostedDefinitions(), nil)
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	failed, _ := durableOperation(t, h)
	if failed.State != reconciliation.OperationFailed || len(leavesWith(frozenPlan(t, h, failed.ID))) != 0 {
		t.Fatalf("seeded removal = %+v", failed)
	}
	capability.hosts["storage"] = []string{"rhel-01"}
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Operation == failed.ID {
		t.Fatalf("replacement = %+v (%v)", result, err)
	}
	if frozen := leavesWith(frozenPlan(t, h, result.Receipt.Operation)); !slices.Equal(frozen["storage"], []string{"machine"}) {
		t.Fatalf("the replacement froze leaves-with %v", frozen)
	}
}

type unstatedCapability struct{ *testCapability }

func (c unstatedCapability) Removal(ctx context.Context, block reconciliation.Block) (Removal, error) {
	removal, err := c.testCapability.Removal(ctx, block)
	if block.ID == "service" {
		removal.Impacts = nil
		removal.Effects = []reconciliation.LocatedEffect{reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.LocationController, "the unit of service")}
	}
	return removal, err
}

// destroy.inverse-unstated is an effect with no disposition: a step whose
// effect stays where it is, which neither its step removes nor the engine or
// its capability names a reason to keep, refuses before registration.
func TestARemovalStepThatStatesNoInverseRefusesBeforeRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "service")
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = boundResolver{{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: unstatedCapability{h.capability}}
	})
	_, err := destroy(h)
	if firstCode(err) != "destroy.inverse-unstated" || !strings.Contains(diagnostics.Of(err)[0].Message, "service") || len(h.capability.destroys) != 0 {
		t.Fatalf("an unstated inverse = %v, removed %v", diagnostics.Of(err), h.capability.destroys)
	}
	if current, _ := durableOperation(t, h); current.ID != applied.ID {
		t.Fatalf("an unstated inverse registered %s", current.ID)
	}
}

type nothingRetiring struct{ *retiringTestCapability }

func (c nothingRetiring) Removal(ctx context.Context, block reconciliation.Block) (Removal, error) {
	removal, err := c.retiringTestCapability.Removal(ctx, block)
	if block.ID == "storage" {
		removal.Impacts, removal.TakesNoAction = nil, true
	}
	return removal, err
}

func TestANoActionStepThatLeavesWithItsHostsRefusesBeforeRegistration(t *testing.T) {
	t.Parallel()
	h, c := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	h.reconfigure(func(cfg *TestConfig) {
		cfg.Capabilities = boundResolver{
			{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: nothingRetiring{c},
			{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        machineBinding{c},
		}
	})
	_, err := destroy(h)
	if firstCode(err) != "destroy.inverse-unstated" || !strings.Contains(diagnostics.Of(err)[0].Message, "storage") || len(h.capability.destroys) != 0 {
		t.Fatalf("nothing beside leaves-with = %v, removed %v", diagnostics.Of(err), h.capability.destroys)
	}
	if current, _ := durableOperation(t, h); current.ID != applied.ID {
		t.Fatalf("the refusal registered %s", current.ID)
	}
}

type recordedCapability struct {
	*testCapability
	nothing        map[string]bool
	shapes         map[string]reconciliation.Recorded
	decidedAtRun   bool
	attemptsDecide bool
	relaxes        bool
	refuse         map[string]error
	prepare        map[string]bool
	read           []RemovalRecords
}

func (c *recordedCapability) RecordedShape(block reconciliation.Block, records RemovalRecords) (reconciliation.Recorded, error) {
	c.read = append(c.read, records)
	if c.attemptsDecide && slices.ContainsFunc(records.RemovalAttempts, func(attempt RemovalAttempt) bool {
		return attempt.Prepared || !slices.Contains([]string{unbootedErase.Code, runningMachine.Code, targetMismatch.Code}, attempt.Code)
	}) {
		return reconciliation.Recorded{}, nil
	}
	if shape, ok := c.shapes[block.ID]; ok && records.State == reconciliation.BlockDone {
		return shape, nil
	}
	if c.nothing[block.ID] && records.State == reconciliation.BlockDone {
		return reconciliation.Recorded{Answer: reconciliation.RecordedNoAction}, nil
	}
	return reconciliation.Recorded{}, nil
}

func (c *recordedCapability) Destroy(ctx context.Context, execution Execution) (Result, error) {
	if refusal := c.refuse[execution.Block.ID]; refusal != nil {
		c.recordExecution(execution)
		if c.prepare[execution.Block.ID] {
			if err := execution.PrepareRemoval(ctx, json.RawMessage(`{"receipt":true}`)); err != nil {
				return Result{Outcome: reconciliation.OutcomeFailed}, err
			}
		}
		return Result{Outcome: AttemptOutcome(refusal)}, refusal
	}
	return c.testCapability.Destroy(ctx, execution)
}

func (c *recordedCapability) Loci(block reconciliation.Block) []Locus {
	return machineLocus(block, c.relaxes, eraseRelaxations...)
}

func (c *recordedCapability) Relax(_ context.Context, block reconciliation.Block, _, _ string) (Removal, error) {
	return Removal{Description: "retain " + block.Object, Effects: keptEffects("what " + block.Object + " holds")}, nil
}

func (c *recordedCapability) ShapedRemoval(ctx context.Context, block reconciliation.Block, recorded reconciliation.Recorded) (Removal, error) {
	if recorded.Answer == reconciliation.RecordedNoAction {
		return Removal{Description: "remove nothing of " + block.Object}, nil
	}
	removal, err := c.testCapability.Removal(ctx, block)
	removal.Description = recorded.Answer + " " + removal.Description
	return removal, err
}

func (c *recordedCapability) Contract() capability.Contract {
	return capability.Contract{DecidedAtRun: c.decidedAtRun}
}

func recordedHarness(t *testing.T, nothing map[string]bool) (*harness, *recordedCapability) {
	t.Helper()
	h := newHarness(t, "service", "web")
	h.capability.consumes = map[string][]string{"service": {reconciliation.AuthorizationDataLoss}}
	completeApply(t, h)
	recorded := &recordedCapability{testCapability: h.capability, nothing: nothing}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = boundResolver{{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: recorded}
	})
	return h, recorded
}

// pausedRemoval registers a removal whose first step's effect is unknown, so the next destroy continues it.
func pausedRemoval(t *testing.T, h *harness, authorizations ...string) reconciliation.Plan {
	t.Helper()
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: authorizations})
	requireFired(t, err)
	removal, _ := durableOperation(t, h)
	if removal.Verb != reconciliation.Destroy {
		t.Fatalf("the destroy registered no removal: %+v", removal)
	}
	return frozenPlan(t, h, removal.ID)
}

func TestARemovalFreezesWhatTheApplyRecordsProveAndEveryContinuationProvesIt(t *testing.T) {
	t.Parallel()
	h, recorded := recordedHarness(t, map[string]bool{"service": true})
	preview, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(preview.Steps, func(step PlanStep) bool { return step.ID == "service" })
	if index < 0 || preview.Steps[index].Nothing != RecordedNothing || len(preview.Steps[index].Consumes) != 0 || len(preview.Steps[index].Impacts) != 0 {
		t.Fatalf("the preview states %+v, want nothing to take back and no data-loss", preview.Steps)
	}
	frozen := pausedRemoval(t, h)
	service, _ := frozen.Block("service")
	web, _ := frozen.Block("web")
	if !RecordedNoAction(service) || len(service.Consumes) != 0 || RecordedNoAction(web) || len(web.Impacts) == 0 {
		t.Fatalf("the removal froze service %+v and web %+v", service.BlockDefinition, web.BlockDefinition)
	}
	read := len(recorded.read)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the continuation = %+v, %v (%v)", result, diagnostics.Of(err), err)
	}
	if len(recorded.read) == read || !slices.Contains(h.capability.destroys, "service") {
		t.Fatalf("the continuation read the records %d times and destroyed %v; a step with nothing to take back still calls its capability", len(recorded.read)-read, h.capability.destroys)
	}
}

func TestARecordedAnswerThatMovedRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		planned, now           map[string]bool
		plannedShape, nowShape map[string]reconciliation.Recorded
		decidedAtRun           bool
		refuses                bool
	}{
		"records no longer prove nothing":                   {planned: map[string]bool{"service": true}, now: map[string]bool{}, refuses: true},
		"records now prove nothing":                         {planned: map[string]bool{}, now: map[string]bool{"service": true}, refuses: true},
		"records settle to nothing for a run-time decision": {planned: map[string]bool{}, now: map[string]bool{"service": true}, decidedAtRun: true},
		"records now answer another shape": {plannedShape: map[string]reconciliation.Recorded{"service": {Answer: reconciliation.RecordedSkip}},
			nowShape: map[string]reconciliation.Recorded{"service": {Answer: reconciliation.RecordedGuest}}, refuses: true},
		"records answer the same shape with another probe wait": {plannedShape: map[string]reconciliation.Recorded{"service": {Answer: reconciliation.RecordedProbe, WaitSeconds: 600}},
			nowShape: map[string]reconciliation.Recorded{"service": {Answer: reconciliation.RecordedProbe, WaitSeconds: 900}}},
		"records no longer answer a shape": {plannedShape: map[string]reconciliation.Recorded{"service": {Answer: reconciliation.RecordedSkip}}, refuses: true, decidedAtRun: true},
	} {
		t.Run(name, func(t *testing.T) {
			h, recorded := recordedHarness(t, tc.planned)
			recorded.decidedAtRun, recorded.shapes = tc.decidedAtRun, tc.plannedShape
			var authorizations []string
			if !tc.planned["service"] || tc.plannedShape != nil {
				authorizations = []string{reconciliation.AuthorizationDataLoss}
			}
			frozen := pausedRemoval(t, h, authorizations...)
			if want, shaped := tc.plannedShape["service"]; shaped {
				if service, _ := frozen.Block("service"); service.Inverse == nil || !reflect.DeepEqual(service.Inverse.Recorded, &want) || !strings.HasPrefix(service.Description, want.Answer+" ") {
					t.Fatalf("the removal froze service %+v, want the recorded answer %+v", service.BlockDefinition, want)
				}
			}
			registered, _ := durableOperation(t, h)
			recorded.nothing, recorded.shapes = tc.now, tc.nowShape
			calls := len(h.capability.calls)
			h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
			result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: authorizations})
			if !tc.refuses {
				if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
					t.Fatalf("the continuation = %+v, %v (%v)", result, diagnostics.Of(err), err)
				}
				return
			}
			if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
				t.Fatalf("a moved answer = %v after calls %v (%v)", diagnostics.Of(err), h.capability.calls[calls:], err)
			}
			if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, "service") || !strings.Contains(reported.Remediation, registered.ID) {
				t.Fatalf("refusal = %+v, want the step and the removal named", reported)
			}
			if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != "destroy.inverse-moved" {
				t.Fatalf("the preview of a moved answer = %v", diagnostics.Of(err))
			}
			if after, _ := durableOperation(t, h); after.ID != registered.ID || after.State != registered.State {
				t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
			}
		})
	}
}

var (
	unbootedErase = diagnostics.Stop{Code: "erase.install-unbooted", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryRepeat, Meaning: "nothing was erased", Remedy: "repeat the destroy"}
	runningMachine = diagnostics.Stop{Code: "erase.machine-running", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "no media was inserted", Remedy: "stop the machine"}
	targetMismatch = diagnostics.Stop{Code: "erase.target-mismatch", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "the controller answers as another system", Remedy: "correct the controller"}
	partialErase = diagnostics.Stop{Code: "erase.worker-failed", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "no target is proved erased", Remedy: "repeat the destroy"}
)

// refusedAtRun registers a removal that froze the effect of service, whose
// records then prove nothing to take back, and continues it to a capability
// that decides at run and refuses service with refusal.
func refusedAtRun(t *testing.T, refusal diagnostics.Stop) (*harness, *recordedCapability, operationstore.Operation) {
	t.Helper()
	h, recorded := recordedHarness(t, map[string]bool{})
	recorded.decidedAtRun, recorded.attemptsDecide = true, true
	frozen := pausedRemoval(t, h, reconciliation.AuthorizationDataLoss)
	if service, _ := frozen.Block("service"); RecordedNoAction(service) {
		t.Fatal("the removal froze nothing to take back before the records proved it")
	}
	registered, _ := durableOperation(t, h)
	recorded.nothing = map[string]bool{"service": true}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectNoEffect}}
	recorded.refuse = map[string]error{"service": refusal.Fail("the frozen effect of service was refused", refusal.Remedy)}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: []string{reconciliation.AuthorizationDataLoss}}); firstCode(err) != refusal.Code {
		t.Fatalf("the continuation = %v (%v), want the capability's %s", diagnostics.Of(err), err, refusal.Code)
	}
	if failed, _ := durableOperation(t, h); failed.ID != registered.ID || failed.State != reconciliation.OperationFailed {
		t.Fatalf("the refused removal = %+v, want %s failed", failed, registered.ID)
	}
	recorded.refuse = nil
	return h, recorded, registered
}

// A frozen effect the records now prove has nothing to take back reaches a
// capability that decides at run; its refusal before any effect ends the
// removal failed, and the repeated destroy replaces it with one that takes
// nothing back.
func TestARunTimeRefusalOfAFrozenEffectIsReplacedByARemovalThatRecordedNoAction(t *testing.T) {
	t.Parallel()
	h, _, registered := refusedAtRun(t, unbootedErase)
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the repeated destroy = %+v, %v (%v)", result, diagnostics.Of(err), err)
	}
	replacement, _ := durableOperation(t, h)
	plan := frozenPlan(t, h, replacement.ID)
	if service, _ := plan.Block("service"); replacement.ID == registered.ID || !RecordedNoAction(service) || len(service.Consumes) != 0 {
		t.Fatalf("the replacement %s froze service %+v, want nothing to take back", replacement.ID, service.BlockDefinition)
	}
}

// An attempt refused before it acted, such as one over a running machine,
// leaves the replacement free to take nothing back.
func TestAReplacedRemovalsRefusalBeforeAnyEffectLetsTheReplacementTakeNothingBack(t *testing.T) {
	t.Parallel()
	h, recorded, registered := refusedAtRun(t, runningMachine)
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the repeated destroy = %+v, %v (%v)", result, diagnostics.Of(err), err)
	}
	replacement, _ := durableOperation(t, h)
	plan := frozenPlan(t, h, replacement.ID)
	if service, _ := plan.Block("service"); replacement.ID == registered.ID || !RecordedNoAction(service) {
		t.Fatalf("the replacement %s froze service %+v, want nothing to take back", replacement.ID, service.BlockDefinition)
	}
	if !slices.ContainsFunc(recorded.read, func(read RemovalRecords) bool {
		return slices.Contains(read.RemovalAttempts, RemovalAttempt{Code: runningMachine.Code})
	}) {
		t.Fatal("the replacement read no record of the refused attempt")
	}
}

// An attempt that recorded its removal preparation may have acted, whatever
// stop ended it, so the replacement keeps the effect.
func TestAReplacedRemovalsPreparedAttemptKeepsItsEffectWhateverItsStop(t *testing.T) {
	t.Parallel()
	h, recorded := recordedHarness(t, map[string]bool{})
	recorded.decidedAtRun, recorded.attemptsDecide = true, true
	recorded.refuse = map[string]error{"service": targetMismatch.Fail("the controller answers as another system after the receipt", targetMismatch.Remedy)}
	recorded.prepare = map[string]bool{"service": true}
	authorized := DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: []string{reconciliation.AuthorizationDataLoss}}
	if _, err := h.service.Destroy(context.Background(), authorized); firstCode(err) != targetMismatch.Code {
		t.Fatalf("the removal = %v (%v), want %s", diagnostics.Of(err), err, targetMismatch.Code)
	}
	registered, _ := durableOperation(t, h)
	recorded.refuse, recorded.nothing = nil, map[string]bool{"service": true}
	if result, err := h.service.Destroy(context.Background(), authorized); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the repeated destroy = %+v, %v (%v)", result, diagnostics.Of(err), err)
	}
	replacement, _ := durableOperation(t, h)
	if service, _ := frozenPlan(t, h, replacement.ID).Block("service"); replacement.ID == registered.ID || RecordedNoAction(service) {
		t.Fatalf("the replacement %s froze service %+v, want its effect taken back", replacement.ID, service.BlockDefinition)
	}
}

// A replaced removal that waived the effect only withdrew what it left, so
// its failed attempt leaves the replacement free to take nothing back.
func TestAReplacedRemovalsWaivedAttemptLetsTheReplacementTakeNothingBack(t *testing.T) {
	t.Parallel()
	h, recorded := recordedHarness(t, map[string]bool{})
	recorded.attemptsDecide, recorded.relaxes = true, true
	recorded.refuse = map[string]error{"service": partialErase.Fail("the withdrawal did not complete", partialErase.Remedy)}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true,
		Command: Command{Relaxations: map[string]string{"service": EraseRetain}}, Authorizations: []string{reconciliation.AuthorizationDataLoss}})
	if firstCode(err) != partialErase.Code {
		t.Fatalf("the waived removal = %v (%v), want %s", diagnostics.Of(err), err, partialErase.Code)
	}
	registered, _ := durableOperation(t, h)
	if service, _ := frozenPlan(t, h, registered.ID).Block("service"); service.Relaxation != EraseRetain {
		t.Fatalf("the removal froze service %+v, want it waived", service.BlockDefinition)
	}
	recorded.refuse, recorded.nothing = nil, map[string]bool{"service": true}
	if result, err := destroy(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the repeated destroy = %+v, %v (%v)", result, diagnostics.Of(err), err)
	}
	replacement, _ := durableOperation(t, h)
	if service, _ := frozenPlan(t, h, replacement.ID).Block("service"); replacement.ID == registered.ID || !RecordedNoAction(service) {
		t.Fatalf("the replacement %s froze service %+v, want nothing to take back", replacement.ID, service.BlockDefinition)
	}
}

// An attempt whose outcome was lost names no stop, and an observation that
// later failed does not lend it one.
func TestALostAttemptNamesNoStopWhateverItsResolutionReports(t *testing.T) {
	t.Parallel()
	h, recorded := recordedHarness(t, map[string]bool{})
	recorded.decidedAtRun, recorded.attemptsDecide = true, true
	pausedRemoval(t, h, reconciliation.AuthorizationDataLoss)
	h.capability.observeErr = unbootedErase.Fail("the observation could not read its records", unbootedErase.Remedy)
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: []string{reconciliation.AuthorizationDataLoss}}); err == nil {
		t.Fatal("a failed observation settled the lost attempt")
	}
	h.capability.observeErr = nil
	read := len(recorded.read)
	if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); err != nil {
		t.Fatalf("the preview = %v (%v)", diagnostics.Of(err), err)
	}
	if !slices.ContainsFunc(recorded.read[read:], func(records RemovalRecords) bool {
		return slices.Equal(records.RemovalAttempts, []RemovalAttempt{{}})
	}) {
		t.Fatalf("the lost attempt read as %+v, want one attempt with no stop", recorded.read[read:])
	}
}

// An attempt of a replaced removal that may have acted keeps the effect in
// the replacement's plan, and the replacement's attempt is told of it.
func TestAReplacedRemovalsAttemptKeepsItsEffectInTheReplacement(t *testing.T) {
	t.Parallel()
	h, recorded, registered := refusedAtRun(t, partialErase)
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: []string{reconciliation.AuthorizationDataLoss}})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the repeated destroy = %+v, %v (%v)", result, diagnostics.Of(err), err)
	}
	replacement, _ := durableOperation(t, h)
	plan := frozenPlan(t, h, replacement.ID)
	if service, _ := plan.Block("service"); replacement.ID == registered.ID || RecordedNoAction(service) {
		t.Fatalf("the replacement %s froze service %+v, want its effect taken back", replacement.ID, service.BlockDefinition)
	}
	if !slices.ContainsFunc(recorded.read, func(read RemovalRecords) bool {
		return slices.Contains(read.RemovalAttempts, RemovalAttempt{Code: partialErase.Code})
	}) {
		var all [][]RemovalAttempt
		for _, read := range recorded.read {
			all = append(all, read.RemovalAttempts)
		}
		t.Fatalf("the records of service named %+v, want the replaced removal's attempt", all)
	}
	told := slices.IndexFunc(h.capability.executions, func(execution Execution) bool {
		return execution.Operation == replacement.ID && execution.Block.ID == "service" && slices.Contains(execution.EarlierRemovalAttempts, RemovalAttempt{Code: partialErase.Code})
	})
	if told < 0 {
		t.Fatal("the replacement's attempt of service was not told of the replaced removal's attempt")
	}
}

func TestARelaxationOfAStepWithNothingToTakeBackIsUnneeded(t *testing.T) {
	t.Parallel()
	h, _ := recordedHarness(t, map[string]bool{"service": true})
	_, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Relaxations: map[string]string{"service": EraseRetain}}})
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "authorize.unneeded" || !strings.Contains(reported[0].Message, "records prove it has nothing to take back") {
		t.Fatalf("a relaxation of a step with nothing to take back = %+v (%v)", reported, err)
	}
}

// keptEffects declares each object retained on the controller, where no
// covering step reaches it, as the free retains text of a test double was.
func keptEffects(objects ...string) []reconciliation.LocatedEffect {
	var effects []reconciliation.LocatedEffect
	for _, object := range objects {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationController, object, reconciliation.RetainedOutlivesContext))
	}
	return effects
}

type actingNoAction struct {
	*recordedCapability
	removal Removal
}

func (c actingNoAction) ShapedRemoval(ctx context.Context, block reconciliation.Block, recorded reconciliation.Recorded) (Removal, error) {
	if recorded.Answer == reconciliation.RecordedNoAction {
		return c.removal, ctx.Err()
	}
	return c.recordedCapability.ShapedRemoval(ctx, block, recorded)
}

// A recorded no-action answer says the step takes nothing back, so a removal
// shaped for it that still performs an impact or removes an effect is a
// defect the freeze refuses before any step runs.
func TestARecordedNoActionThatStillActsRefusesTheFreeze(t *testing.T) {
	t.Parallel()
	for name, removal := range map[string]Removal{
		"an impact":        {Description: "remove nothing of service", Impacts: []string{"remove-service service"}},
		"a removed effect": {Description: "remove nothing of service", Effects: []reconciliation.LocatedEffect{reconciliation.RemovedEffect(reconciliation.EffectData, reconciliation.ServiceOf("web", "service"), "the service data")}},
	} {
		t.Run(name, func(t *testing.T) {
			h, recorded := recordedHarness(t, map[string]bool{"service": true})
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = boundResolver{{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: actingNoAction{recorded, removal}}
			})
			calls := len(h.capability.calls)
			_, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
			if firstCode(err) != "destroy.inverse-unstated" || len(h.capability.calls) != calls {
				t.Fatalf("a recorded no-action that acts froze %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
			}
		})
	}
}
