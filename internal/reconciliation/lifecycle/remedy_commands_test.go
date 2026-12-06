package lifecycle

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A bounded run is never planned, so its refusal of a reserved key ends with
// the command that carries the run again, while a plan's refusal keeps its
// own text, which ends with the plan.
func TestABoundedRefusalNamesAReservedKeyAndItsRetry(t *testing.T) {
	t.Parallel()
	definitions := []reconciliation.BlockDefinition{{Kind: "Machine", Object: "metal", Request: []byte(`{"a":{"__ansible_unsafe":1}}`)}}
	const retry = "bootwright machine stop --context lab --name metal"
	reported := diagnostics.Of(RefuseBoundedTemplateDelimiters("lab", retry, definitions))
	if len(reported) != 1 || reported[0].Code != "plan.template-value" || reported[0].Object == nil || reported[0].Object.Name != "metal" ||
		reported[0].Message != `the request planned for Machine/metal holds the ansible-core reserved key "__ansible_unsafe" in a` ||
		!strings.HasSuffix(reported[0].Remediation, ", then run "+retry) {
		t.Fatalf("the bounded refusal reported %+v", reported)
	}
	planned := diagnostics.Of(RefuseTemplateDelimiters("lab", definitions))
	want := `remove every key named "__ansible_type", "__ansible_unsafe" or "__ansible_vault" from the desired-state values Machine/metal is planned from, ` +
		"import them with bootwright context update --name lab --input-dir <dir>, then run bootwright apply --dry-run --context lab"
	if len(planned) != 1 || planned[0].Message != `the composed request for Machine/metal holds the ansible-core reserved key "__ansible_unsafe" in a` || planned[0].Remediation != want {
		t.Fatalf("the plan's refusal reported %+v, want remediation %q", planned, want)
	}
}

// authorizedApply applies the harness's plan with the data-loss token.
func authorizedApply(h *harness) error {
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", Authorizations: []string{"data-loss"}, SkipConfirmation: true})
	return err
}

// An unknown block no resolution has observed is observed by the next apply,
// so status's remedy names that exact apply, with its context and the tokens
// its frozen plan consumes.
func TestAnUnobservedBlockNamesTheCommandThatObservesIt(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{destructive("alpha")})
	shown := shownBinding(t, h, "lab")
	h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeUnknown}}
	if err := authorizedApply(h); err == nil {
		t.Fatal("an apply whose block is unknown completed")
	}
	want := "run bootwright apply --context lab --authorize " + shown + ", which observes it before anything else starts"
	if got := blockUnresolved(t, h, "alpha"); got.Remedy != want {
		t.Fatalf("status names %+v, want remedy %q", got, want)
	}
}

// A resolution that leaves an apply's block unknown names the exact apply that
// observes it again.
func TestAnUnresolvedBlockNamesItsExactRetry(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{destructive("alpha")})
	shown := shownBinding(t, h, "lab")
	h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeUnknown}}
	if err := authorizedApply(h); err == nil {
		t.Fatal("an apply whose block is unknown completed")
	}
	h.capability.outcomeFor = nil
	reported := diagnostics.Of(authorizedApply(h))
	if len(reported) == 0 || !unprovedCode(reported[0].Code) ||
		!strings.HasSuffix(reported[0].Remediation, ", then repeat bootwright apply --context lab --authorize "+shown+" to observe it again") {
		t.Fatalf("the resolution reported %+v", reported)
	}
	// A removal resolves the apply's block by its own check, so the command
	// that observes it again is that removal, with its own plan's tokens.
	h.capability.consumes = map[string][]string{"alpha": {"data-loss"}}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", Authorizations: []string{"data-loss"}, SkipConfirmation: true})
	reported = diagnostics.Of(err)
	if len(reported) == 0 || !unprovedCode(reported[0].Code) ||
		!strings.HasSuffix(reported[0].Remediation, ", then repeat bootwright destroy --context lab --authorize "+unfixed+" to observe it again") {
		t.Fatalf("the removal reported %+v", reported)
	}
}

// Only an apply's own attempt carries the command that continues it: a stage
// block's carries the apply and every token its frozen plan consumes, and a
// resolution and a destroy attempt carry none.
func TestAStageAttemptCarriesItsContinuation(t *testing.T) {
	t.Parallel()
	stage := destructive("clients")
	stage.Stage = reconciliation.StageController
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{stage})
	shown := shownBinding(t, h, "lab")
	h.capability.outcomeFor = map[string]Result{"clients": {Outcome: reconciliation.OutcomeUnknown}}
	if err := authorizedApply(h); err == nil {
		t.Fatal("an apply whose block is unknown completed")
	}
	h.capability.outcomeFor = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Outcome: reconciliation.OutcomeChanged}}
	if err := authorizedApply(h); err != nil {
		t.Fatalf("the resolving apply = %v", err)
	}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("destroy = %+v", diagnostics.Of(err))
	}
	var continuations []string
	for _, execution := range h.capability.executions {
		continuations = append(continuations, execution.Continuation)
	}
	want := []string{"bootwright apply --context lab --authorize " + shown, "", ""}
	if strings.Join(continuations, "|") != strings.Join(want, "|") {
		t.Fatalf("the attempts carried %q, want %q", continuations, want)
	}
}

// An unprepared controller runtime refuses a controller stage block on entry,
// before the stage capability runs, so only the lifecycle can name the stage
// command that settles it, with the context.
func TestAStageBlockRefusedOnEntryNamesTheStageCommand(t *testing.T) {
	t.Parallel()
	failure := &prerequisites.ScopedFailure{Code: "controller.state", Message: "the controller runtime for this build (lock 0123456789ab, Python cp312) is not prepared", Correction: "Run bootwright install", Command: "repeat this command"}
	for _, test := range []struct {
		name  string
		stage reconciliation.Stage
		want  string
	}{
		{"controller stage", reconciliation.StageController, "Run bootwright install, then run bootwright apply --stage controller --context lab."},
		{"another stage", reconciliation.StageMachines, "Run bootwright install, then repeat this command."},
	} {
		block := destructive("clients")
		block.Stage = test.stage
		h := newPlannedHarness(t, []reconciliation.BlockDefinition{block})
		h.reconfigure(func(c *TestConfig) { c.Guard = refusingGuard{failure} })
		reported := diagnostics.Of(authorizedApply(h))
		if len(reported) == 0 || reported[0].Code != "controller.state" || reported[0].Remediation != test.want {
			t.Errorf("%s: reported %+v, want remediation %q", test.name, reported, test.want)
		}
	}
}

// The same refusal can meet the entry of the resolution that observes an
// apply's unknown controller stage block, and that refusal names the stage
// command too, because the observation it refused is the apply's own.
func TestAStageResolutionRefusedOnEntryNamesTheStageCommand(t *testing.T) {
	t.Parallel()
	failure := &prerequisites.ScopedFailure{Code: "controller.state", Message: "the controller runtime for this build (lock 0123456789ab, Python cp312) is not prepared", Correction: "Run bootwright install", Command: "repeat this command"}
	block := destructive("clients")
	block.Stage = reconciliation.StageController
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{block})
	h.capability.outcomeFor = map[string]Result{"clients": {Outcome: reconciliation.OutcomeUnknown}}
	if err := authorizedApply(h); err == nil {
		t.Fatal("an apply whose stage block is unknown completed")
	}
	h.capability.outcomeFor = nil
	h.reconfigure(func(c *TestConfig) { c.Guard = refusingGuard{failure} })
	reported := diagnostics.Of(authorizedApply(h))
	want := "Run bootwright install, then run bootwright apply --stage controller --context lab."
	if len(reported) == 0 || reported[0].Code != "controller.state" || reported[0].Remediation != want {
		t.Fatalf("the resolution reported %+v, want remediation %q", reported, want)
	}
}

// A destroy that meets that refusal on a controller stage block's
// entry keeps the failure's own remedy: an incomplete destroy refuses the
// stage apply, so naming it would name a command that cannot run.
func TestADestroyRefusedOnAStageBlockEntryKeepsItsOwnRemedy(t *testing.T) {
	t.Parallel()
	failure := &prerequisites.ScopedFailure{Code: "controller.state", Message: "the controller runtime for this build (lock 0123456789ab, Python cp312) is not prepared", Correction: "Run bootwright install", Command: "repeat this command"}
	block := destructive("clients")
	block.Stage = reconciliation.StageController
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{block})
	if err := authorizedApply(h); err != nil {
		t.Fatalf("the stage apply = %+v", diagnostics.Of(err))
	}
	guard := &admittingThenRefusingGuard{admit: 1, err: failure}
	h.reconfigure(func(c *TestConfig) { c.Guard = guard })
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	want := "Run bootwright install, then repeat this command."
	if guard.refused == 0 || len(reported) == 0 || reported[0].Code != "controller.state" || reported[0].Remediation != want {
		t.Fatalf("the destroy reported %+v after %d refusals, want remediation %q", reported, guard.refused, want)
	}
}

type admittingThenRefusingGuard struct {
	admit   int
	refused int
	err     error
}

func (g *admittingThenRefusingGuard) WithPython(_ context.Context, _ prerequisites.Runtime, use func(prerequisites.PythonLaunch) error) error {
	if g.admit > 0 {
		g.admit--
		return use(prerequisites.PythonLaunch{Program: "/runtime/bin/python"})
	}
	g.refused++
	return g.err
}

// A changed input over a completed apply names the removal, the apply after it
// and the comparison, each built by contextCommand; cmd/bootwright parses each
// against the catalog (TestAnUpdateOverACompletedApplyWarnsAndTheNextApplyRefuses).
func TestANamedChangeRemedyNamesOnlyContextCommands(t *testing.T) {
	t.Parallel()
	f := appliedOver(t, diffState(pool("a", "3")))
	f.publish("rev-2", "kind: Environment\n# edited\n", diffState(pool("a", "2")))
	_, err := f.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 {
		t.Fatalf("the apply reported %+v (%v)", reported, err)
	}
	named := regexp.MustCompile(`bootwright [a-z]+(?: --[a-z]+ [^ ,;]+)*`).FindAllString(reported[0].Remediation, -1)
	want := []string{contextCommand("lab", "destroy"), contextCommand("lab", "apply"), contextCommand("lab", "diff")}
	if !slices.Equal(named, want) {
		t.Fatalf("the remedy %q names %q, want %q", reported[0].Remediation, named, want)
	}
}
