package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// poweringOff offers powered-off on the provider's part of the artifact step,
// a part that guards others as a Ceph data host whose root the erase covers,
// beside the artifact's own guarding part that offers nothing, as a host
// whose kept root must boot for its own cleanup.
type poweringOff struct {
	*testCapability
	relaxations map[string][]string
}

func (c *poweringOff) Loci(block reconciliation.Block) []Locus {
	if block.ID != "artifact" {
		return nil
	}
	return []Locus{{Machine: "provider", Methods: []string{PoweredOff}, GuardsOthers: true}, {Machine: "artifact", GuardsOthers: true}}
}

func (c *poweringOff) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (Removal, error) {
	removal, err := c.testCapability.Removal(ctx, block)
	removal.Impacts = append(removal.Impacts, "count "+machine+" stopped while its power control proves it off; its erase still runs")
	return removal, err
}

func (c *poweringOff) Destroy(ctx context.Context, execution Execution) (Result, error) {
	if execution.Block.ID == "artifact" {
		c.testCapability.mutex.Lock()
		c.relaxations = execution.Relaxations
		c.testCapability.mutex.Unlock()
	}
	return c.testCapability.Destroy(ctx, execution)
}

func poweredOffHarness(t *testing.T) (*harness, *poweringOff) {
	t.Helper()
	h := scheduled(t, 1, definition("provider"), definition("artifact"))
	off := &poweringOff{testCapability: h.capability}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: off} })
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return h, off
}

// powered-off relaxes a part that guards others, never leaves it in place:
// the step freezes it, still runs and reads it plan-wide, and the Machine's
// own step still runs.
func TestAPoweredOffPartFreezesOnAGuardingLocusAndKeepsEveryStep(t *testing.T) {
	t.Parallel()
	h, off := poweredOffHarness(t)
	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{PoweredOff: []string{"provider"}}})
	if err != nil || !slices.ContainsFunc(preview.Steps, func(step PlanStep) bool {
		return step.ID == "artifact" && slices.Contains(step.Impacts, "count provider stopped while its power control proves it off; its erase still runs")
	}) {
		t.Fatalf("powered-off preview = %+v, %v", preview.Steps, diagnostics.Of(err))
	}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{PoweredOff: []string{"provider"}}}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan := currentPlan(t, h)
	artifact, _ := plan.Block("artifact")
	provider, _ := plan.Block("provider")
	if artifact.Relaxation != "" || artifact.Inverse == nil || !slices.Equal(artifact.Inverse.Relaxed, []reconciliation.RelaxedLocus{{Machine: "provider", Method: PoweredOff}}) ||
		provider.Relaxation != "" || len(relaxedLoci(provider)) != 0 {
		t.Fatalf("frozen artifact %q %+v, provider %q %+v", artifact.Relaxation, artifact.Inverse, provider.Relaxation, provider.Inverse)
	}
	if !slices.Contains(h.capability.destroys, "artifact") || !slices.Contains(h.capability.destroys, "provider") || !slices.Equal(off.relaxations["provider"], []string{PoweredOff}) {
		t.Fatalf("destroys %v, relaxations the step read %v", h.capability.destroys, off.relaxations)
	}
}

// A Machine whose part offers no powered-off, as a Ceph host whose kept root
// must boot for its own FSID cleanup, refuses the token before registration;
// abandon= of a guarding part still refuses.
func TestPoweredOffRefusesAMachineWhosePartOffersIt(t *testing.T) {
	t.Parallel()
	h, _ := poweredOffHarness(t)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{PoweredOff: []string{"artifact"}}})
	if firstCode(err) != authorizeUnneeded.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "a kept root must boot for its own FSID cleanup") ||
		!strings.Contains(diagnostics.Of(err)[0].Remediation, "without --authorize powered-off=artifact") || len(h.capability.destroys) != 0 {
		t.Fatalf("powered-off of a part offering none = %v, effects %v", diagnostics.Of(err), h.capability.destroys)
	}
	_, err = h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("provider")}})
	if firstCode(err) != "destroy.abandon-unsafe" || len(h.capability.destroys) != 0 {
		t.Fatalf("abandoning a powered-off locus = %v, effects %v", diagnostics.Of(err), h.capability.destroys)
	}
}

func TestPoweredOffIsAttended(t *testing.T) {
	t.Parallel()
	h, _ := poweredOffHarness(t)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Unattended: true, Command: Command{PoweredOff: []string{"provider"}}})
	if firstCode(err) != "authorize.relaxation-unattended" || !strings.Contains(diagnostics.Of(err)[0].Message, "--authorize powered-off=provider") || len(h.capability.destroys) != 0 {
		t.Fatalf("unattended powered-off = %v, effects = %v", diagnostics.Of(err), h.capability.destroys)
	}
	if !attendedRelaxation(relaxingOf(relaxingDestroy, nil, nil, []string{"provider"}), reconciliation.Plan{}) {
		t.Fatal("powered-off is not attended")
	}
}

// A continuation keeps the powered-off set its plan froze: naming none refuses.
func TestAPoweredOffDestroyContinuesOnlyUnderItsFrozenToken(t *testing.T) {
	t.Parallel()
	h, _ := poweredOffHarness(t)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{PoweredOff: []string{"provider"}}}); err == nil {
		t.Fatal("the interrupted destroy completed")
	}
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	if firstCode(err) != "authorize.relaxation-changed" || !strings.Contains(diagnostics.Of(err)[0].Message, "powered-off=provider") ||
		!strings.Contains(diagnostics.Of(err)[0].Remediation, "--authorize powered-off=provider") {
		t.Fatalf("a continuation naming no powered-off = %v", diagnostics.Of(err))
	}
}

func TestPoweredOffParsesApartFromEraseAndRefusesRetainAbandonAndAStage(t *testing.T) {
	t.Parallel()
	relaxations, err := ParseRelaxations([]string{"powered-off=m", "erase=m:metadataClear"})
	if err != nil || relaxations["m"] != EraseMetadataClear {
		t.Fatalf("powered-off beside metadataClear = %v, %v", relaxations, err)
	}
	if machines, err := ParsePoweredOff([]string{"erase=m:metadataClear", "powered-off=n", "powered-off=m"}); err != nil || !slices.Equal(machines, []string{"m", "n"}) {
		t.Fatalf("powered-off machines = %v, %v", machines, err)
	}
	for _, tokens := range [][]string{{"powered-off=m", "erase=m:retain"}, {"abandon=m", "powered-off=m"}, {"powered-off=m", "powered-off=m"}, {"powered-off"}, {"powered-off=M"}} {
		if _, err := ParseRelaxations(tokens); err == nil {
			t.Fatalf("%v parsed", tokens)
		}
	}
	if _, err := floorOfCommand(string(reconciliation.StageClusters), nil, nil, nil, []string{"m"}); firstCode(err) != engineInputInvalid.Code {
		t.Fatalf("a staged powered-off = %v", err)
	}
}

// partsRecorder offers powered-off on two guarding parts of one step and
// records the relaxed parts each Relax call is shown.
type partsRecorder struct {
	Capability
	seen [][]reconciliation.RelaxedLocus
}

func (c *partsRecorder) Loci(reconciliation.Block) []Locus {
	return []Locus{{Machine: "provider", Methods: []string{PoweredOff}, GuardsOthers: true}, {Machine: "artifact", Methods: []string{PoweredOff}, GuardsOthers: true}}
}

func (c *partsRecorder) Relax(_ context.Context, block reconciliation.Block, method, machine string) (Removal, error) {
	c.seen = append(c.seen, slices.Clone(relaxedLoci(block)))
	return Removal{Description: "relax " + block.ID, Impacts: []string{method + " " + machine}}, nil
}

// Each part of a step is relaxed knowing every part the same step relaxes, so
// a capability that names per-Machine work (the Ceph manager round) states one
// plan for all of them, whichever part the merge takes first.
func TestEveryRelaxCallSeesEveryPartItsStepRelaxes(t *testing.T) {
	t.Parallel()
	recorder := &partsRecorder{}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "artifact", Object: "artifact"}}
	removal, relaxation, err := relaxedRemoval(t.Context(), recorder, block, Removal{}, map[string]string{"elsewhere": EraseRetain}, map[string]bool{"provider": true, "artifact": true})
	want := []reconciliation.RelaxedLocus{{Machine: "artifact", Method: PoweredOff}, {Machine: "provider", Method: PoweredOff}}
	if err != nil || !slices.Equal(relaxation.loci, want) || len(removal.Impacts) != 2 || len(recorder.seen) != 2 {
		t.Fatalf("relaxed %+v %+v, calls %v (%v)", removal, relaxation, recorder.seen, err)
	}
	for _, seen := range recorder.seen {
		if shown := append(slices.Clone(want), reconciliation.RelaxedLocus{Machine: "elsewhere", Method: EraseRetain}); !slices.Equal(seen, shown) {
			t.Errorf("a Relax call saw the parts %v, want every part and the waived root %v", seen, shown)
		}
	}
}

// The engine itself refuses powered-off beside a retain or an abandonment of
// the same Machine, in the preview and the destroy, before it registers.
func TestPoweredOffBesideARetainOrAbandonOfOneMachineRefusesAsInput(t *testing.T) {
	t.Parallel()
	h, _ := poweredOffHarness(t)
	for _, method := range []string{EraseRetain, Abandon} {
		command := Command{Relaxations: map[string]string{"provider": method}, PoweredOff: []string{"provider"}}
		if _, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: command}); firstCode(err) != engineInputInvalid.Code {
			t.Errorf("the preview of powered-off beside %s = %+v", method, diagnostics.Of(err))
		}
		_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: []string{reconciliation.AuthorizationDataLoss}, Command: command})
		if firstCode(err) != engineInputInvalid.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "powered-off=provider and ") || len(h.capability.destroys) != 0 {
			t.Errorf("the destroy of powered-off beside %s = %+v, destroys %v", method, diagnostics.Of(err), h.capability.destroys)
		}
	}
	if current, _ := currentRecord(t, h); current.Verb != reconciliation.Apply {
		t.Fatalf("a refused destroy registered %s", current.ID)
	}
}

// A frozen plan that holds powered-off beside another relaxation of one
// Machine is never continued: its own tokens are a usage error, and its
// preview refuses destroy.inverse-moved before any effect.
func TestAContinuationRefusesAFrozenPoweredOffBesideAnAbandonment(t *testing.T) {
	t.Parallel()
	h, _ := poweredOffHarness(t)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{PoweredOff: []string{"provider"}}}); err == nil {
		t.Fatal("the interrupted removal completed")
	}
	h.capability.outcomes = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectNoEffect}}
	refreeze(t, h, currentOperation(t, h), func(plan *reconciliation.Plan) {
		for index := range plan.Blocks {
			if plan.Blocks[index].ID == "artifact" {
				plan.Blocks[index].Inverse.Relaxed = []reconciliation.RelaxedLocus{{Machine: "provider", Method: Abandon}, {Machine: "provider", Method: PoweredOff}}
			}
		}
	})
	destroys := len(h.capability.destroys)
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("provider"), PoweredOff: []string{"provider"}}})
	if firstCode(err) != engineInputInvalid.Code || len(h.capability.destroys) != destroys {
		t.Fatalf("the continuation = %+v, destroys %v", diagnostics.Of(err), h.capability.destroys[destroys:])
	}
	_, err = h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if firstCode(err) != destroyInverseMoved.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "powered-off=provider beside another relaxation of Machine/provider") || len(h.capability.destroys) != destroys {
		t.Fatalf("the continuation under the frozen relaxations = %+v, destroys %v", diagnostics.Of(err), h.capability.destroys[destroys:])
	}
}

type withdrawingOff struct{ *poweringOff }

func (c *withdrawingOff) Loci(block reconciliation.Block) []Locus {
	if block.ID != "artifact" {
		return nil
	}
	provider := Locus{Machine: "provider", Methods: []string{PoweredOff}, GuardsOthers: true}
	if slices.Contains(relaxedLoci(block), reconciliation.RelaxedLocus{Machine: "tie", Method: Abandon}) {
		provider.Methods = nil
	}
	return []Locus{{Machine: "tie", Methods: []string{Abandon}}, provider, {Machine: "artifact", GuardsOthers: true}}
}

// A step offers its powered-off part from the parts the same destroy already
// relaxes on it, so powered-off that an abandonment makes do nothing refuses
// authorize.unneeded before registration.
func TestPoweredOffAnAbandonmentMakesUselessRefusesAsUnneeded(t *testing.T) {
	t.Parallel()
	h, off := poweredOffHarness(t)
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: &withdrawingOff{off}} })
	_, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("tie"), PoweredOff: []string{"provider"}}})
	if firstCode(err) != authorizeUnneeded.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "--authorize powered-off=provider") || len(h.capability.destroys) != 0 {
		t.Fatalf("powered-off beside a withdrawing abandonment = %+v, destroys %v", diagnostics.Of(err), h.capability.destroys)
	}
}

// poweringBesideAWaiver offers powered-off on the artifact step only while
// the destroy waives the erase of the machine "waived", as a Ceph cluster
// step offers it for a dead data host only while a kept root makes its
// managers retire: that waiver is frozen on the waived machine's own step.
type poweringBesideAWaiver struct{ *poweringOff }

func (c *poweringBesideAWaiver) Loci(block reconciliation.Block) []Locus {
	switch block.ID {
	case "waived":
		return []Locus{{Machine: "waived", Methods: []string{EraseRetain}}}
	case "artifact":
		provider := Locus{Machine: "provider", GuardsOthers: true}
		if slices.Contains(relaxedLoci(block), reconciliation.RelaxedLocus{Machine: "waived", Method: EraseRetain}) {
			provider.Methods = []string{PoweredOff}
		}
		return []Locus{provider, {Machine: "artifact", GuardsOthers: true}}
	}
	return nil
}

func (c *poweringBesideAWaiver) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (Removal, error) {
	removal, err := c.poweringOff.Relax(ctx, block, method, machine)
	if method == EraseRetain {
		removal.Effects = append(removal.Effects, reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationMachine+"/"+machine+"/"+reconciliation.MachineDisk+"/wwn-0x5000000000000001",
			"the Ceph data on the selected disks of "+machine, reconciliation.RetainedOperatorWaiver))
	}
	return removal, err
}

// A step that offers powered-off from a root another step waives reads that
// plan-wide waiver at the plan and at a continuation, as its execution does:
// powered-off beside the waiver is frozen on the step and continues, and
// without the waiver it still refuses authorize.unneeded.
func TestAPoweredOffPartReadsAWaivedRootOfAnotherStep(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), definition("artifact"), definition("waived"))
	off := &poweringOff{testCapability: h.capability}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: &poweringBesideAWaiver{off}} })
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	_, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{PoweredOff: []string{"provider"}}})
	if firstCode(err) != authorizeUnneeded.Code || len(h.capability.destroys) != 0 {
		t.Fatalf("powered-off with every root erased = %v, effects %v", diagnostics.Of(err), h.capability.destroys)
	}
	command := Command{Relaxations: waiving("waived"), PoweredOff: []string{"provider"}}
	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: command})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Authorizations: preview.Authorizations, Command: command}); err == nil {
		t.Fatal("the interrupted destroy completed")
	}
	artifact, _ := currentPlan(t, h).Block("artifact")
	if artifact.Inverse == nil || !slices.Equal(artifact.Inverse.Relaxed, []reconciliation.RelaxedLocus{{Machine: "provider", Method: PoweredOff}}) {
		t.Fatalf("the artifact step froze %+v", artifact.Inverse)
	}
	h.capability.outcomes = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectNoEffect}}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: preview.Authorizations, Command: command}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if !slices.Equal(off.relaxations["waived"], []string{EraseRetain}) || !slices.Equal(off.relaxations["provider"], []string{PoweredOff}) {
		t.Fatalf("the artifact step read the relaxations %v", off.relaxations)
	}
}
