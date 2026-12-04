package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type destroyPromptingCapability struct {
	*abandoningTestCapability
	prompt func(Probe) error
}

func (c *destroyPromptingCapability) PromptDestroyStart(_ context.Context, p Probe) error {
	return c.prompt(p)
}

func TestADestroyAsksEveryPasswordBeforeItsFirstEffect(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "tools")
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	progress := &testProgress{}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	var events []string
	h.reconfigure(func(c *TestConfig) {
		c.Options.BeginPrompts = func(ctx context.Context) (context.Context, func()) {
			events = append(events, "begin prompts")
			return ctx, func() { events = append(events, "end prompts") }
		}
		c.Capabilities = testResolver{capability: &destroyPromptingCapability{&abandoningTestCapability{testCapability: h.capability}, func(p Probe) error {
			if p.Context != "lab" || len(h.capability.destroys) != 0 || progress.location != "" || len(progress.rows) != 0 {
				t.Fatalf("prompt for %s after the operation started: destroys %v, log %q", p.Block.ID, h.capability.destroys, progress.location)
			}
			events = append(events, "prompt "+p.Block.ID)
			return failure("machine.enrollment", "no terminal for the password", "")
		}}}
	})
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result.Receipt.State != "done" || len(h.capability.destroys) != 2 {
		t.Fatalf("a password the step asks again stopped the destroy: %+v (%v), destroys %v", result, err, h.capability.destroys)
	}
	if want := []string{"begin prompts", "prompt artifact-server-lab", "prompt tools", "end prompts"}; !slices.Equal(events, want) {
		t.Fatalf("destroy start ran %v, want %v", events, want)
	}
}

func TestADestroyAsksNoPasswordForAnAbandonedMachine(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	var prompted []string
	underlying := h.service.capabilities.(testResolver).capability.(*abandoningTestCapability)
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &destroyPromptingCapability{underlying, func(p Probe) error {
			prompted = append(prompted, p.Block.ID)
			return nil
		}}}
	})
	result, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("enrollment")}})
	if err != nil || result.Receipt.State != "done" {
		t.Fatalf("abandoning destroy = %+v, %v", result, err)
	}
	if slices.Contains(prompted, "enrollment") || len(prompted) != 2 {
		t.Fatalf("destroy start prompted %v", prompted)
	}
}

func TestAResumedDestroyAsksNoPasswordForAStepAlreadyDone(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "tools")
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	failed, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil || failed == nil {
		t.Fatalf("the seeded failed destroy = %+v (%v)", failed, err)
	}
	var done []string
	for _, block := range failed.Blocks {
		if block.State == string(reconciliation.BlockDone) {
			done = append(done, block.ID)
		}
	}
	if len(done) != 1 {
		t.Fatalf("the seeded destroy settled %+v", failed.Blocks)
	}
	var prompted []string
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &destroyPromptingCapability{&abandoningTestCapability{testCapability: h.capability}, func(p Probe) error {
			prompted = append(prompted, p.Block.ID)
			return nil
		}}}
	})
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result.Receipt.State != "done" {
		t.Fatalf("the resumed destroy = %+v (%v)", result, err)
	}
	if len(prompted) != 1 || prompted[0] == done[0] {
		t.Fatalf("the resumed destroy prompted %v after %v was done", prompted, done)
	}
}

type destroyCheckingCapability struct {
	*abandoningTestCapability
	checked []string
	refuse  func(Probe) error
}

func (c *destroyCheckingCapability) CheckStart(_ context.Context, p Probe) error {
	c.checked = append(c.checked, p.Block.ID)
	return c.refuse(p)
}

func (*destroyCheckingCapability) StartAccount(_ context.Context, block reconciliation.Block) string {
	if block.ID != "enrollment" {
		return ""
	}
	return "the invoking operator's account (operator)"
}

func onNode(definition reconciliation.BlockDefinition) reconciliation.BlockDefinition {
	definition.Object = "node"
	return definition
}

// accessHarness applies a provider, the enrollment that depends on it and an
// independent service on the same Machine, then checks start access on each.
func accessHarness(t *testing.T) (*harness, *destroyCheckingCapability) {
	t.Helper()
	h := scheduled(t, 1, definition("provider"), onNode(dependent("enrollment", "provider")), onNode(definition("service")))
	completeApply(t, h)
	checking := &destroyCheckingCapability{
		abandoningTestCapability: &abandoningTestCapability{testCapability: h.capability, abandonable: map[string]bool{"enrollment": true}},
		refuse: func(p Probe) error {
			if p.Block.ID == "enrollment" {
				return machine.EnrollmentRefused("Machine/node could not prove remote sudo", "use an administrator")
			}
			return nil
		},
	}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: checking} })
	return h, checking
}

func TestADestroyStartRefusalStartsNoRemoval(t *testing.T) {
	t.Parallel()
	h, checking := accessHarness(t)
	source := currentOperation(t, h)
	progress := &testProgress{}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	result, err := destroy(h)
	reported := diagnostics.Of(err)
	refused := slices.IndexFunc(reported, func(d diagnostics.Diagnostic) bool { return d.Code == "destroy.access-unproved" })
	if result != nil || refused < 0 || len(h.capability.destroys) != 0 || progress.location != "" || currentOperation(t, h) != source {
		t.Fatalf("refused destroy = %+v (%v), destroys %v, log %q", result, reported, h.capability.destroys, progress.location)
	}
	if !slices.Contains(checking.checked, "enrollment") {
		t.Fatalf("checked %v", checking.checked)
	}
	if got, want := reported[refused].Message, "Machine/node could not prove first access as the invoking operator's account (operator), so this destroy started no removal"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
	if got, want := reported[refused].Remediation, "run bootwright destroy --context lab as an operator who administers Machine/node; or, to leave what they left in place unmanaged, "+
		"review bootwright destroy --dry-run --context lab --authorize abandon=node and run bootwright destroy --context lab --authorize abandon=node"; got != want {
		t.Fatalf("remediation = %q\nwant         %q", got, want)
	}
	checking.checked = nil
	gone, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Relaxations: abandoning("node")}})
	if err != nil || gone == nil || gone.Receipt.State != "done" || slices.Contains(checking.checked, "enrollment") {
		t.Fatalf("the abandon exit = %+v (%v), checked %v", gone, diagnostics.Of(err), checking.checked)
	}
}

func TestADestroyAsAnAdministratorPassesItsStartCheck(t *testing.T) {
	t.Parallel()
	h, checking := accessHarness(t)
	if _, err := destroy(h); firstCode(err) == "" {
		t.Fatal("the refused start check admitted the destroy")
	}
	checking.refuse = func(Probe) error { return nil }
	result, err := destroy(h)
	if err != nil || result == nil || result.Receipt.State != "done" || len(h.capability.destroys) != 3 {
		t.Fatalf("administrator destroy = %+v (%v), destroys %v", result, diagnostics.Of(err), h.capability.destroys)
	}
}

func TestKeepGoingDefersOnlyTheRefusedStartAndWhatRemovalOrdersAfterIt(t *testing.T) {
	t.Parallel()
	h, checking := accessHarness(t)
	request := DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true}
	partial, err := h.service.Destroy(t.Context(), request)
	if partial == nil || !slices.ContainsFunc(diagnostics.Of(err), func(d diagnostics.Diagnostic) bool { return d.Code == "destroy.access-unproved" }) ||
		!slices.Equal(h.capability.destroys, []string{"service"}) {
		t.Fatalf("keep-going destroy = %+v (%v), destroys %v", partial, diagnostics.Of(err), h.capability.destroys)
	}
	states := map[string]string{}
	for _, block := range partial.Blocks {
		states[block.ID] = block.State
	}
	if states["service"] != "done" || states["enrollment"] != "pending" || states["provider"] != "pending" {
		t.Fatalf("blocks = %+v", partial.Blocks)
	}
	record, _ := durableOperation(t, h)
	if record.Verb != reconciliation.Destroy || len(record.DeferredSourceProofs) != 0 {
		t.Fatalf("the destroy recorded %+v", record)
	}
	checking.refuse = func(Probe) error { return nil }
	finished, err := h.service.Destroy(t.Context(), request)
	if err != nil || finished == nil || finished.Receipt.State != "done" || finished.Receipt.Operation != partial.Receipt.Operation ||
		!slices.Equal(h.capability.destroys, []string{"service", "enrollment", "provider"}) {
		t.Fatalf("resumed destroy = %+v (%v), destroys %v", finished, diagnostics.Of(err), h.capability.destroys)
	}
}

func TestTheDestroyPreviewNamesTheRunTimeAccount(t *testing.T) {
	t.Parallel()
	h, _ := accessHarness(t)
	preview, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if err != nil {
		t.Fatal(err)
	}
	var named []string
	for _, step := range preview.Steps {
		if strings.Contains(step.Description, "connecting as") {
			named = append(named, step.ID+": "+step.Description)
		}
	}
	if len(named) != 1 || !strings.HasPrefix(named[0], "enrollment: ") || !strings.HasSuffix(named[0], ", connecting as the invoking operator's account (operator)") {
		t.Fatalf("preview names %v", named)
	}
}

func TestAContinuedDestroyRefusedAtItsStartSaysItStartedNoFurtherRemoval(t *testing.T) {
	t.Parallel()
	h, _ := accessHarness(t)
	partial, _ := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Command: Command{KeepGoing: true}, SkipConfirmation: true})
	if partial == nil || !slices.Equal(h.capability.destroys, []string{"service"}) {
		t.Fatalf("keep-going destroy = %+v, destroys %v", partial, h.capability.destroys)
	}
	_, err := destroy(h)
	reported := diagnostics.Of(err)
	refused := slices.IndexFunc(reported, func(d diagnostics.Diagnostic) bool { return d.Code == "destroy.access-unproved" })
	if refused < 0 || !slices.Equal(h.capability.destroys, []string{"service"}) {
		t.Fatalf("continued destroy = %v, destroys %v", reported, h.capability.destroys)
	}
	if got, want := reported[refused].Message, "Machine/node could not prove first access as the invoking operator's account (operator), so this run started no further removal"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}
