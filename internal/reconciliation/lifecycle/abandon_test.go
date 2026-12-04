package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// abandoningTestCapability leaves in place the removal of the blocks it names,
// as the provided-Machine enrollment leaves its managed login.
type abandoningTestCapability struct {
	*testCapability
	abandonable map[string]bool
}

func (c *abandoningTestCapability) Loci(block reconciliation.Block) []Locus {
	return machineLocus(block, c.abandonable[block.ID], Abandon)
}

func (c *abandoningTestCapability) Relax(_ context.Context, block reconciliation.Block, _, _ string) (Removal, error) {
	return Removal{Description: "leave " + block.Object + " in place", Impacts: []string{"abandon-" + block.Object}, Consumes: []string{reconciliation.AuthorizationDataLoss}}, nil
}

func unprovedEnrollment(t *testing.T) *harness {
	t.Helper()
	h := scheduled(t, 1, definition("provider"), dependent("enrollment", "provider"), definition("artifact"))
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"enrollment": true}}}
	})
	h.capability.secrets = []string{"lab-bmc-credentials"}
	h.capability.outcomeFor = map[string]Result{"enrollment": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("the interrupted enrollment completed")
	}
	h.capability.observeErr = machine.EnrollmentRefused("Machine/enrollment could not prove remote sudo in a terminal for operator",
		"check that sshd allows terminal allocation and that this account can sudo to root")
	return h
}

func abandoning(machines ...string) map[string]string {
	relaxations := map[string]string{}
	for _, name := range machines {
		relaxations[name] = Abandon
	}
	return relaxations
}

func blockCalls(h *harness, block string) []string {
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	var calls []string
	for _, call := range h.capability.calls {
		if strings.HasSuffix(call, ":"+block) {
			calls = append(calls, call)
		}
	}
	for _, removed := range h.capability.destroys {
		if removed == block {
			calls = append(calls, "destroy:"+block)
		}
	}
	for _, probed := range h.capability.probes {
		if probed == block {
			calls = append(calls, "probe:"+block)
		}
	}
	return calls
}

func TestAnAbandonedEnrollmentLetsTheDestroyCompleteWithoutReachingItsHost(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	refused := slices.IndexFunc(diagnostics.Of(err), func(d diagnostics.Diagnostic) bool { return d.Code == "destroy.unproved-effects" })
	if refused < 0 || len(h.capability.destroys) != 0 {
		t.Fatalf("unproved enrollment = %v, effects = %v", diagnostics.Of(err), h.capability.destroys)
	}
	exit := "bootwright destroy --context " + testContextName + " --authorize abandon=enrollment"
	if remedy := diagnostics.Of(err)[refused].Remediation; !strings.Contains(remedy, exit) ||
		!strings.Contains(remedy, "destroy --dry-run --context "+testContextName+" --authorize abandon=enrollment") {
		t.Fatalf("refusal names no abandonment exit: %q", remedy)
	}
	before := len(blockCalls(h, "enrollment"))

	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Relaxations: abandoning("enrollment")}})
	if err != nil || len(preview.Steps) != 3 || preview.Steps[1].ID != "enrollment" ||
		preview.Steps[1].Description != "leave enrollment in place" || len(preview.Steps[1].Consumes) != 0 || len(preview.Authorizations) != 0 {
		t.Fatalf("abandonment preview = %+v, %v", preview, err)
	}

	result, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}})
	if err != nil || result == nil || result.Receipt.State != "done" || !slices.Equal(h.capability.destroys, []string{"artifact", "provider"}) {
		t.Fatalf("abandoning destroy = %+v, %v, effects = %v", result, err, h.capability.destroys)
	}
	if calls := blockCalls(h, "enrollment"); len(calls) != before {
		t.Fatalf("the abandoned enrollment was reached: %v", calls[before:])
	}
	if !slices.ContainsFunc(result.Blocks, func(b BlockResult) bool {
		return b.ID == "enrollment" && b.State == "done" && b.Outcome == string(reconciliation.OutcomeAbandoned)
	}) {
		t.Fatalf("abandoned block = %+v", result.Blocks)
	}
	if !bytes.Equal(h.workspace.evidence, pristineEvidence(t)) || !slices.Equal(h.binder.released, []string{"bind-1"}) {
		t.Fatalf("completed abandonment left evidence %s, released %v", h.workspace.evidence, h.binder.released)
	}
}

func TestAnAbandonmentRefusesAnUnattendedDestroyAndAMachineItCannotLeave(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Unattended: true, Command: Command{Relaxations: abandoning("enrollment")}})
	if firstCode(err) != "authorize.relaxation-unattended" || len(h.capability.destroys) != 0 {
		t.Fatalf("unattended abandonment = %v, effects = %v", err, h.capability.destroys)
	}
	_, err = h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("artifact")}})
	if firstCode(err) != "authorize.unneeded" || !strings.Contains(diagnostics.Of(err)[0].Message, "abandon=artifact") || len(h.capability.destroys) != 0 {
		t.Fatalf("inapplicable abandonment = %v, effects = %v", err, h.capability.destroys)
	}
	if _, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Relaxations: abandoning("artifact")}}); firstCode(err) != "authorize.unneeded" {
		t.Fatalf("inapplicable abandonment preview = %v", err)
	}
}

func TestKeepGoingDefersAnEnrollmentAccessRefusalUntilItIsAbandoned(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	request := DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true}
	partial, err := h.service.Destroy(t.Context(), request)
	if err == nil || partial == nil || partial.Receipt.State != "paused" || !slices.Equal(h.capability.destroys, []string{"artifact"}) {
		t.Fatalf("partial destroy = %+v, %v, effects = %v", partial, err, h.capability.destroys)
	}
	before := len(blockCalls(h, "enrollment"))
	request.Command.Relaxations = abandoning("enrollment")
	finished, err := h.service.Destroy(t.Context(), request)
	if err != nil || finished == nil || finished.Receipt.State != "done" || finished.Receipt.Operation == partial.Receipt.Operation ||
		!slices.Equal(h.capability.destroys, []string{"artifact", "provider"}) {
		t.Fatalf("abandoning a deferred proof = %+v, %v, effects = %v", finished, err, h.capability.destroys)
	}
	if calls := blockCalls(h, "enrollment"); len(calls) != before {
		t.Fatalf("the abandoned enrollment was reached: %v", calls[before:])
	}
}

func TestAnAbandoningDestroyDefersNoOtherEnrollmentProof(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 2, definition("provider"), dependent("enrollment", "provider"), dependent("enrollmenttwo", "provider"), definition("artifact"))
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"enrollment": true, "enrollmenttwo": true}}}
	})
	h.capability.secrets = []string{"lab-bmc-credentials"}
	h.capability.outcomeFor = map[string]Result{"enrollment": {Outcome: reconciliation.OutcomeUnknown}, "enrollmenttwo": {Outcome: reconciliation.OutcomeUnknown}}
	var started sync.WaitGroup
	started.Add(2)
	h.capability.hold = func(block string) {
		if strings.HasPrefix(block, "enrollment") {
			started.Done()
			started.Wait()
		}
	}
	if _, err := apply(h); err == nil {
		t.Fatal("the interrupted enrollments completed")
	}
	h.capability.hold = nil
	if calls := blockCalls(h, "enrollmenttwo"); !slices.Equal(calls, []string{"apply:enrollmenttwo"}) {
		t.Fatalf("the second enrollment never started: %v", calls)
	}
	h.capability.observeErr = machine.EnrollmentRefused("Machine/enrollment could not prove first access as operator", "check SSH authentication")
	request := DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true}
	partial, err := h.service.Destroy(t.Context(), request)
	if err == nil || partial == nil || partial.Receipt.State != "paused" || !slices.Equal(h.capability.destroys, []string{"artifact"}) {
		t.Fatalf("keep-going destroy = %+v, %v, effects = %v", partial, err, h.capability.destroys)
	}
	request.Command.Relaxations = abandoning("enrollment")
	for range 2 {
		_, err = h.service.Destroy(t.Context(), request)
		refused := slices.IndexFunc(diagnostics.Of(err), func(d diagnostics.Diagnostic) bool { return d.Code == "destroy.unproved-effects" })
		if refused < 0 || !strings.Contains(diagnostics.Of(err)[refused].Message, "enrollmenttwo") ||
			!strings.Contains(diagnostics.Of(err)[refused].Remediation, "--authorize abandon=enrollment --authorize abandon=enrollmenttwo") ||
			!slices.Equal(h.capability.destroys, []string{"artifact"}) {
			t.Fatalf("partial abandonment beside a deferred proof = %v, effects = %v", diagnostics.Of(err), h.capability.destroys)
		}
	}
	if _, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{KeepGoing: true}, Readiness: true}); err != nil {
		t.Fatalf("keep-going preview after a refused abandonment = %v", err)
	}
	request.Command.Relaxations = abandoning("enrollment", "enrollmenttwo")
	finished, err := h.service.Destroy(t.Context(), request)
	if err != nil || finished == nil || finished.Receipt.State != "done" || !slices.Equal(h.capability.destroys, []string{"artifact", "provider"}) {
		t.Fatalf("abandoning both = %+v, %v, effects = %v", finished, err, h.capability.destroys)
	}
	if !bytes.Equal(h.workspace.evidence, pristineEvidence(t)) {
		t.Fatalf("completed abandonment left evidence %s", h.workspace.evidence)
	}
}

func TestAnInterruptedAbandonmentResolvesWithoutReachingItsHost(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	interrupted := false
	h.workspace.area.landing = func(operation, target string, _ map[string][]byte) error {
		if operation == "replace" && !interrupted && strings.HasSuffix(target, "/blocks/enrollment/attempt-000001.json") {
			interrupted = true
			return errors.New("the controller lost power")
		}
		return nil
	}
	request := DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}}
	if _, err := h.service.Destroy(t.Context(), request); err == nil || !interrupted {
		t.Fatalf("interrupted abandonment = %v, fired = %t", err, interrupted)
	}
	before := len(blockCalls(h, "enrollment"))
	result, err := h.service.Destroy(t.Context(), request)
	if err != nil || result == nil || result.Receipt.State != "done" || !slices.Equal(h.capability.destroys, []string{"artifact", "provider"}) {
		t.Fatalf("continued abandonment = %+v, %v, effects = %v", result, err, h.capability.destroys)
	}
	if calls := blockCalls(h, "enrollment"); len(calls) != before {
		t.Fatalf("the abandoned enrollment was reached: %v", calls[before:])
	}
	if !slices.ContainsFunc(result.Blocks, func(b BlockResult) bool {
		return b.ID == "enrollment" && b.Outcome == string(reconciliation.OutcomeAbandoned)
	}) {
		t.Fatalf("continued abandoned block = %+v", result.Blocks)
	}
}

func TestACapabilityCannotReportAnAbandonment(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeAbandoned}}
	result, err := apply(h)
	if err == nil || result == nil || result.Receipt.State != string(reconciliation.OperationUnknown) {
		t.Fatalf("forged abandonment = %+v, %v", result, err)
	}
}

// A destroy that replaces an unproved removal under an abandonment its plan
// does not hold repeats itself, when its resolution proves nothing, with the
// abandonment.
func TestAnAbandoningReplacementRepeatsItsAbandonmentWhenResolutionProvesNothing(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"bravo": true}}}
	})
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := destroy(h); err == nil {
		t.Fatal("a removal whose block lost its outcome reported success")
	}
	h.capability.outcomes = nil
	replaced, _ := currentRecord(t, h)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("bravo")}})
	reported := diagnostics.Of(err)
	if firstCode(err) != engineOutcomeUnknown.Code || !strings.Contains(reported[0].Remediation, "repeat bootwright destroy --context "+testContextName) ||
		!strings.Contains(reported[0].Remediation, "--authorize abandon=bravo") {
		t.Fatalf("the abandoning replacement returned %+v", reported)
	}
	if current, _ := currentRecord(t, h); current.ID != replaced.ID {
		t.Fatalf("the unresolved replacement registered %s", current.ID)
	}
}

// partlyAbandoning offers the abandonment of the enrollment Machine's part of
// the artifact step beside a part on the artifact's own Machine that guards
// others, as a stretch Ceph cluster offers its provided tiebreaker's part.
type partlyAbandoning struct {
	*abandoningTestCapability
	guards      string
	relaxations map[string][]string
}

func (c *partlyAbandoning) Loci(block reconciliation.Block) []Locus {
	if block.ID != "artifact" {
		return c.abandoningTestCapability.Loci(block)
	}
	return []Locus{{Machine: "enrollment", Methods: []string{Abandon}}, {Machine: c.guards, GuardsOthers: true}}
}

func (c *partlyAbandoning) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (Removal, error) {
	if block.ID != "artifact" {
		return c.abandoningTestCapability.Relax(ctx, block, method, machine)
	}
	removal, err := c.testCapability.Removal(ctx, block)
	removal.Description = "remove artifact, leaving the part of " + machine + " in place"
	return removal, err
}

func (c *partlyAbandoning) Destroy(ctx context.Context, execution Execution) (Result, error) {
	if execution.Block.ID == "artifact" {
		c.testCapability.mutex.Lock()
		c.relaxations = execution.Relaxations
		c.testCapability.mutex.Unlock()
	}
	return c.testCapability.Destroy(ctx, execution)
}

func partlyAbandoned(t *testing.T, guards string) (*harness, *partlyAbandoning) {
	t.Helper()
	h := unprovedEnrollment(t)
	partly := &partlyAbandoning{abandoningTestCapability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"enrollment": true}}, guards: guards}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: partly} })
	return h, partly
}

// An abandonment relaxes the part a step offers on the named Machine and
// freezes it in the step's inverse; the step still runs, and every
// capability reads the plan-wide relaxed parts.
func TestAPartlyAbandonedStepRunsAndReadsThePlanWideRelaxations(t *testing.T) {
	t.Parallel()
	h, partly := partlyAbandoned(t, "artifact")
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan := currentPlan(t, h)
	artifact, _ := plan.Block("artifact")
	enrollment, _ := plan.Block("enrollment")
	if artifact.Relaxation != "" || artifact.Inverse == nil || !slices.Equal(artifact.Inverse.Relaxed, []reconciliation.RelaxedLocus{{Machine: "enrollment", Method: Abandon}}) || enrollment.Relaxation != Abandon {
		t.Fatalf("frozen artifact %+v %+v, enrollment %q", artifact.Relaxation, artifact.Inverse, enrollment.Relaxation)
	}
	if !slices.Contains(h.capability.destroys, "artifact") || !slices.Equal(partly.relaxations["enrollment"], []string{Abandon}) {
		t.Fatalf("destroys %v, relaxations the step read %v", h.capability.destroys, partly.relaxations)
	}
}

// A Machine holding a part that guards other Machines is never abandoned:
// the token refuses before registration, naming the step.
func TestAbandoningAMachineThatGuardsOthersRefusesNamingTheGuardingStep(t *testing.T) {
	t.Parallel()
	h, _ := partlyAbandoned(t, "enrollment")
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}})
	if firstCode(err) != "destroy.abandon-unsafe" || !strings.Contains(diagnostics.Of(err)[0].Message, "the step artifact guards other Machines") || len(h.capability.destroys) != 0 {
		t.Fatalf("a guarding abandonment = %v, effects = %v", diagnostics.Of(err), h.capability.destroys)
	}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil && firstCode(err) == "destroy.abandon-unsafe" {
		t.Fatalf("the destroy without the abandonment = %v", diagnostics.Of(err))
	}
}

// A plan that holds an abandonment it did not freeze on a step whose part this
// executable relaxes by it refuses on continuation before the step runs,
// rather than running the step under a plan-wide abandonment.
func TestAContinuationRefusesAnAbandonmentTheStepNeverFroze(t *testing.T) {
	t.Parallel()
	h, _ := partlyAbandoned(t, "artifact")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}}); err == nil {
		t.Fatal("the interrupted removal completed")
	}
	h.capability.outcomes = nil
	h.capability.observeErr = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectNoEffect}}
	refreeze(t, h, currentOperation(t, h), func(plan *reconciliation.Plan) {
		for index := range plan.Blocks {
			if plan.Blocks[index].ID == "artifact" {
				plan.Blocks[index].Inverse.Relaxed = nil
				if !plan.Blocks[index].Inverse.Stated() {
					plan.Blocks[index].Inverse = nil
				}
			}
		}
	})
	destroys := len(h.capability.destroys)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}})
	if firstCode(err) != destroyInverseMoved.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "did not freeze it on the step artifact") || len(h.capability.destroys) != destroys {
		t.Fatalf("the unfrozen abandonment continued: %+v, destroys %v", diagnostics.Of(err), h.capability.destroys[destroys:])
	}
}

// A fresh destroy that resolves an unknown apply effect of a partly
// abandoned step through the removal's own check hands that check the
// relaxations the destroy plan froze.
func TestAResolutionReadOfAPartlyAbandonedStepCarriesTheFrozenRelaxations(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("enrollment", "provider"), definition("artifact"))
	partly := &partlyAbandoning{abandoningTestCapability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"enrollment": true}}, guards: "artifact"}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: partly} })
	h.capability.outcomeFor = map[string]Result{"artifact": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("the interrupted artifact completed")
	}
	h.capability.outcomeFor = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}, {Effect: reconciliation.EffectNoEffect}}
	before := len(h.capability.executions)
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	read := false
	for _, execution := range h.capability.executions[before:] {
		if execution.Block.ID != "artifact" || execution.Resolution == 0 || len(relaxedLoci(execution.Block)) == 0 {
			continue
		}
		read = true
		if !slices.Equal(execution.Relaxations["enrollment"], []string{Abandon}) {
			t.Errorf("the resolution's removal check of artifact read relaxations %v", execution.Relaxations)
		}
	}
	if !read {
		t.Fatal("no resolution read artifact through the removal's own check")
	}
}

type twoAbandonable struct{ *abandoningTestCapability }

func (c *twoAbandonable) Loci(block reconciliation.Block) []Locus {
	if block.ID != "artifact" {
		return c.abandoningTestCapability.Loci(block)
	}
	return []Locus{{Machine: "enrollment", Methods: []string{Abandon}}, {Machine: "provider", Methods: []string{Abandon}}}
}

// A step that offers two Machines' parts relaxes one: naming both is the
// operator's usage error, refused before registration.
func TestNamingTwoPartsOfOneStepRefusesAsUsage(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &twoAbandonable{&abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"enrollment": true}}}}
	})
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment", "provider")}})
	if firstCode(err) != engineInputInvalid.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "each relax a part of the removal step artifact") || len(h.capability.destroys) != 0 {
		t.Fatalf("two parts of one step = %+v", diagnostics.Of(err))
	}
}

// An unfinished staged destroy continued without --from-stage never takes
// abandon= or powered-off= through its replacement: a staged destroy never
// leaves a step in place nor counts a host stopped.
func TestAStagedContinuationRefusesAbandonAndPoweredOff(t *testing.T) {
	t.Parallel()
	for _, command := range []Command{{Relaxations: abandoning("charlie")}, {PoweredOff: []string{"charlie"}}} {
		h := newPlannedHarness(t, chainedDefinitions())
		h.reconfigure(func(c *TestConfig) {
			c.Capabilities = testResolver{capability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"charlie": true}}}
		})
		h.capability.outcomes = []Result{changedWithKubeconfig(), changedWithKubeconfig(), changedWithKubeconfig()}
		completeApply(t, h)
		h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
		if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageClusters)}, SkipConfirmation: true}); err == nil {
			t.Fatal("the interrupted staged destroy completed")
		}
		staged := currentOperation(t, h)
		h.capability.outcomes = nil
		h.capability.observations = []Observation{{Effect: reconciliation.EffectNoEffect}}
		destroys := len(h.capability.destroys)
		_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: command})
		if firstCode(err) != engineInputInvalid.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "which a staged destroy never does") ||
			!strings.Contains(diagnostics.Of(err)[0].Remediation, staged) || len(h.capability.destroys) != destroys {
			t.Errorf("continuing the staged destroy with %+v = %+v, destroys %v", command, diagnostics.Of(err), h.capability.destroys[destroys:])
		}
		if current := currentOperation(t, h); current != staged {
			t.Errorf("the refused continuation replaced %s with %s", staged, current)
		}
	}
}
