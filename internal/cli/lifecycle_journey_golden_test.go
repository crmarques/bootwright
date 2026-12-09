package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
)

const stoppedJourney = "cli-destroy-paused-for-stop-journey"

func renderJourney(t *testing.T, name string, result any) []byte {
	t.Helper()
	var out bytes.Buffer
	var err error
	switch result := result.(type) {
	case *lifecycle.OperationResult:
		err = writeLifecycleOperationAs(&out, result, name == stoppedJourney)
	case *lifecycle.PlanResult:
		err = writeLifecyclePlan(&out, result)
	case *lifecycle.StatusResult:
		err = writeLifecycleStatus(&out, result, false)
	default:
		t.Fatalf("%s: no renderer for %T", name, result)
	}
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out.Bytes()
}

func TestLifecycleJourneyGoldens(t *testing.T) {
	for name, run := range lifecycleJourneys() {
		t.Run(name, func(t *testing.T) {
			matchesTextGolden(t, name, renderJourney(t, name, run()))
		})
	}
}

func askedConfirmation(t *testing.T, asked confirm.Question) []byte {
	t.Helper()
	var out bytes.Buffer
	answer := strings.NewReader("y\n")
	read := func(_ context.Context, buffer []byte) (int, error) { return answer.Read(buffer) }
	if err := NewConfirmation(read, &out, func() (bool, error) { return true, nil }).Confirm(context.Background(), asked); err != nil {
		t.Fatal(err)
	}
	return append(bytes.TrimRight(out.Bytes(), " "), '\n')
}

func TestLifecycleConfirmationGoldens(t *testing.T) {
	for name, build := range lifecycleQuestions() {
		t.Run(name, func(t *testing.T) {
			matchesTextGolden(t, name, askedConfirmation(t, build()))
		})
	}
}

func TestRemainsWithdrawsNothingFromAPartialResult(t *testing.T) {
	f := journeyFixture(lifecycletest.Retaining(journeyArtifact, "the artifact cache"))
	journeyApply(f, journeyContext())
	f.Fail(journeyCluster, errors.New("the cluster removal was refused"))
	result := journeyDestroy(f, lifecycle.DestroyRequest{Command: lifecycle.Command{KeepGoing: true}})
	if result.Receipt.State == "done" || len(result.Remains) != 0 {
		t.Fatalf("the partial destroy is %s and names the Remains %+v", result.Receipt.State, result.Remains)
	}
	rendered := string(renderJourney(t, "cli-destroy-keep-going-journey", result))
	if !strings.Contains(rendered, "Remaining cleanup") || strings.Contains(rendered, remainsTitle) {
		t.Fatalf("the partial result renders:\n%s", rendered)
	}
}

var executedStepJourneys = []string{"cli-apply-done-journey", "cli-apply-failed-journey", "cli-destroy-done-journey"}

func TestExecutedStepStatesMatchTheirBlockStates(t *testing.T) {
	for _, name := range executedStepJourneys {
		t.Run(name, func(t *testing.T) {
			result := journeyOperation(name)
			if len(result.Steps) == 0 || len(result.Steps) != len(result.Blocks) {
				t.Fatalf("journey steps = %v, blocks = %v", result.Steps, result.Blocks)
			}
			for index, block := range result.Blocks {
				step := result.Steps[index]
				if step.ID != block.ID || step.State != block.State || step.Selection != "" || len(step.WaitsOn) != 0 {
					t.Errorf("step %s has state %s and selection %s, block %s has state %s", step.ID, step.State, step.Selection, block.ID, block.State)
				}
			}
			var out bytes.Buffer
			exit := 1
			if result.Receipt.State == "done" {
				exit = 0
			}
			if err := writeStructuredOperation(&out, result.Verb, result, nil, exit); err != nil {
				t.Fatal(err)
			}
			matchesGolden(t, name+"-json", out.Bytes(), true)
		})
	}
}

func TestAFailedResultNamesTheStepAndWhy(t *testing.T) {
	for _, state := range []string{"failed", "unknown"} {
		t.Run(state, func(t *testing.T) {
			name := "cli-apply-" + state + "-journey"
			result := journeyOperation(name)
			text := string(renderJourney(t, name, result))
			for index, block := range result.Blocks {
				if block.State != state {
					continue
				}
				headline := fmt.Sprintf("Apply %s at step %d of %d:", state, index+1, len(result.Blocks))
				if !strings.Contains(text, headline) || !strings.Contains(text, "done ·") || strings.Contains(text, "(pending)") {
					t.Errorf("missing the failure location or tally in %q", text)
				}
				var reason string
				if block.Failure != nil {
					reason = block.Failure.Message
				}
				if block.Unresolved != nil {
					reason = block.Unresolved.Reason
				}
				reflowed := strings.Join(strings.Fields(text), " ")
				if reason == "" || !strings.Contains(reflowed, reason) {
					t.Errorf("missing reason %q in %q", reason, text)
				}
				return
			}
			t.Fatalf("fixture has no step in state %s", state)
		})
	}
}

func TestStatusBlocksCarryTheirOutcome(t *testing.T) {
	result := journeyStatus(journeyApplied())
	shown := displayStatus(result)
	if shown.Lifecycle == nil || len(shown.Lifecycle.Blocks) == 0 {
		t.Fatal("status is missing the applied steps")
	}
	for index, block := range result.Lifecycle.Blocks {
		if got := shown.Lifecycle.Blocks[index].Outcome; got == "" || got != block.Outcome {
			t.Errorf("status step %s reports %q, want %q", block.ID, got, block.Outcome)
		}
	}
}

func TestHumanLifecycleTextNamesStepsNotBlockIDs(t *testing.T) {
	for name, run := range lifecycleJourneys() {
		t.Run(name, func(t *testing.T) {
			result := run()
			ids := map[string]bool{}
			switch value := result.(type) {
			case *lifecycle.PlanResult:
				for _, step := range value.Steps {
					ids[step.ID] = true
				}
			case *lifecycle.OperationResult:
				for _, step := range value.Blocks {
					ids[step.ID] = true
				}
			case *lifecycle.StatusResult:
				if value.Lifecycle != nil {
					for _, step := range value.Lifecycle.Blocks {
						ids[step.ID] = true
					}
				}
			}
			handoff := false
			for _, line := range strings.Split(string(renderJourney(t, name, result)), "\n") {
				if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "    ") {
					handoff = strings.HasPrefix(strings.TrimSpace(line), "Handoff")
				}
				first, _, _ := strings.Cut(strings.TrimSpace(line), " ")
				if handoff || first == "Logs" || first == "Follow" || first == "Next" || strings.Contains(line, "--step") {
					continue
				}
				for _, word := range strings.Fields(line) {
					if ids[strings.Trim(word, ".,:;()[]")] {
						t.Errorf("the step's frozen ID is visible in %q", line)
					}
				}
			}
		})
	}
}

func TestHumanAndJSONResultsHoldTheSameFacts(t *testing.T) {
	step := lifecycle.PlanStep{
		ID: "parity-step-id", Description: "remove parity-step-description",
		Stage: "machines", State: "pending", Impacts: []string{"touch parity-step-impact"},
	}
	failure := &lifecycle.BlockFailure{Code: "parity-stop-code", Message: "could not prove parity-failure-reason"}
	block := lifecycle.BlockResult{
		Position: 1, ID: step.ID, Description: step.Description, Stage: step.Stage,
		State: "failed", Outcome: "failed", Failure: failure,
	}
	context := lifecycle.ContextIdentity{Name: "parity-context-name", Mode: "parity-context-mode"}
	plan := &lifecycle.PlanResult{
		Context: context, Verb: "destroy", Steps: []lifecycle.PlanStep{step},
		Machines: []string{"parity-selected-machine"}, PowerOff: []string{"parity-entry-power"},
		PowerOffAfterOnline: []string{"parity-online-power"},
		InputDigest:         strings.Repeat("0123456789abcdef", 4),
		Receipt:             lifecycle.Receipt{Operation: "parity-plan-record", Verb: "plan", State: "preview", Next: "destroy"},
	}
	if shown := displayPlan(plan); shown.InputDigest != plan.InputDigest ||
		!strings.Contains(string(renderJourney(t, "plan", plan)), ShownDigest(plan.InputDigest)) {
		t.Fatalf("preview did not show the selected input digest %q in both formats", plan.InputDigest)
	}
	operation := &lifecycle.OperationResult{
		Context: context, Verb: "destroy", Blocks: []lifecycle.BlockResult{block},
		Steps:       []lifecycle.PlanStep{{ID: step.ID, Description: step.Description, Stage: step.Stage, State: "failed"}},
		NextCommand: "bootwright destroy --context parity-next-context",
		Logs:        []string{"contexts/lab/operations/parity-relative-log"},
		LogLocation: "/private/state/operations/parity-host-log",
		Receipt:     lifecycle.Receipt{Operation: "parity-run-record", Verb: "destroy", State: "failed", Stop: failure.Code},
	}
	status := &lifecycle.StatusResult{
		Context: context,
		Lifecycle: &lifecycle.LifecycleSummary{
			Operation: operation.Receipt.Operation, Verb: operation.Verb, State: operation.Receipt.State,
			Blocks: []lifecycle.BlockResult{block},
		},
		NextSteps: []string{"bootwright destroy --context parity-status-remedy"},
	}
	exemptions := map[string]string{
		"plan/parity-context-name":      "the invocation selects the context and the plan headline names the verb",
		"plan/parity-context-mode":      "context mode is metadata for structured preview consumers",
		"plan/parity-step-id":           "the preview numbers steps",
		"operation/parity-context-name": "the invocation and next command address the context",
		"operation/parity-context-mode": "the operation headline names its recorded state",
		"operation/parity-step-id":      "the operation result numbers steps",
		"operation/parity-relative-log": "structured paths are relative to the log root",
		"operation/parity-host-log":     "human output opens the host log directory",
		"status/parity-step-id":         "status numbers steps",
		"status/parity-stop-code":       "the status step gives the reason, and the diagnostic carries its code",
	}
	token := regexp.MustCompile(`parity-[a-z-]+`)
	for _, test := range []struct {
		name       string
		result     any
		structured jsonResult
	}{
		{"plan", plan, displayPlan(plan)},
		{"operation", operation, displayOperation(operation)},
		{"status", status, displayStatus(status)},
	} {
		t.Run(test.name, func(t *testing.T) {
			human := string(renderJourney(t, test.name, test.result))
			var encoded bytes.Buffer
			if err := writeEnvelope(&encoded, newEnvelope("destroy", 0, test.structured, nil, nil)); err != nil {
				t.Fatal(err)
			}
			var envelope struct{ Result any }
			if err := json.Unmarshal(encoded.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			fields := map[string]string{}
			collectJSONStrings("", envelope.Result, fields)
			structured := map[string]bool{}
			for path, value := range fields {
				for _, fact := range token.FindAllString(value, -1) {
					structured[fact] = true
					if !strings.Contains(human, fact) && exemptions[test.name+"/"+fact] == "" {
						t.Errorf("human output is missing %s from %s", fact, path)
					}
				}
			}
			for _, fact := range token.FindAllString(human, -1) {
				if !structured[fact] && exemptions[test.name+"/"+fact] == "" {
					t.Errorf("structured output is missing %s", fact)
				}
			}
		})
	}
}

func TestOwnershipStatusAndInventoryAgreeOverGeneratedLineages(t *testing.T) {
	tests := []struct {
		name    string
		prepare func() *lifecycletest.Fixture
		life    reconciliation.Life
		status  lifecycle.RealizationStatus
	}{
		{"applied", journeyApplied, reconciliation.LifeRealized, lifecycle.RealizationDone},
		{"staged", journeyStaged, reconciliation.LifeAbsent, lifecycle.RealizationPending},
		{"restored", func() *lifecycletest.Fixture {
			f := journeyStaged()
			journeyApply(f, journeyContext())
			return f
		}, reconciliation.LifeRealized, lifecycle.RealizationDone},
		{"widened", func() *lifecycletest.Fixture {
			f := journeyUnfinishedStaged()
			journeyDestroy(f, lifecycle.DestroyRequest{Command: lifecycle.Command{Floor: string(reconciliation.StageSubstrates)}})
			return f
		}, reconciliation.LifeAbsent, lifecycle.RealizationPending},
		{"replaced", func() *lifecycletest.Fixture {
			f := journeyApplied()
			f.Fail(journeyCluster, errors.New("synthetic removal refusal"))
			journeyDestroy(f, lifecycle.DestroyRequest{})
			f.Reset()
			journeyDestroy(f, lifecycle.DestroyRequest{})
			return f
		}, reconciliation.LifeAbsent, lifecycle.RealizationPending},
		{"retained", func() *lifecycletest.Fixture {
			f := journeyFixture(lifecycletest.Retaining(journeyCluster, "the installed cluster"))
			journeyApply(f, journeyContext())
			journeyDestroy(f, lifecycle.DestroyRequest{})
			return f
		}, reconciliation.LifeRetained, lifecycle.RealizationRetained},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := test.prepare()
			const kind, name = "OpenShiftCluster", "ocp-01"
			f.Declare(api.NewObject(api.OpenShiftCluster, name, api.Value{}, api.MapValue()))
			ctx := t.Context()
			owned, err := f.Service.Ownership(ctx, lifecycletest.ContextName)
			if err != nil || owned[kind+"/"+name].Life != string(test.life) {
				t.Fatalf("ownership = %+v (%v), want %s", owned[kind+"/"+name], err, test.life)
			}
			status := journeyStatus(f)
			row := slices.IndexFunc(status.Clusters, func(row lifecycle.ClusterSummary) bool { return row.Kind == kind && row.Name == name })
			if row < 0 || status.Clusters[row].Status != test.status {
				t.Fatalf("status clusters = %+v, want %s", status.Clusters, test.status)
			}
			diff, err := f.Service.Diff(ctx, lifecycle.DiffRequest{ContextName: lifecycletest.ContextName})
			if err != nil {
				t.Fatal(err)
			}
			row = slices.IndexFunc(diff.Objects, func(row lifecycle.ObjectDiff) bool { return row.Kind == kind && row.Name == name })
			if row < 0 || diff.Objects[row].Realization != test.status {
				t.Fatalf("diff objects = %+v, want %s", diff.Objects, test.status)
			}
		})
	}
}

type statusOwnedObjectJourney struct {
	name               string
	prepare            func() *lifecycletest.Fixture
	kind, nameOfObject string
	life               reconciliation.Life
	declared           bool
}

func statusOwnedObjectJourneys() []statusOwnedObjectJourney {
	return []statusOwnedObjectJourney{
		{"cli-status-trimmed-journey", func() *lifecycletest.Fixture {
			return journeyDeclaredInventory(journeyStaged())
		}, "ArtifactServer", "lab-artifacts", reconciliation.LifeRealized, true},
		{"cli-status-retained-journey", func() *lifecycletest.Fixture {
			f := journeyFixture(lifecycletest.Retaining(journeyMachine, "the installed system"))
			journeyApply(f, journeyContext())
			journeyDestroy(f, lifecycle.DestroyRequest{})
			return journeyDeclaredInventory(f)
		}, "Machine", "rhel-01", reconciliation.LifeRetained, true},
		{"cli-status-abandoned-journey", func() *lifecycletest.Fixture {
			f := journeyAbandoned()
			journeyAsked(f, lifecycle.DestroyRequest{Command: lifecycle.Command{Relaxations: map[string]string{"rhel-01": lifecycle.Abandon}}})
			return journeyDeclaredInventory(f)
		}, "Machine", "rhel-01", reconciliation.LifeAbandoned, true},
		{"cli-status-undeclared-journey", func() *lifecycletest.Fixture {
			f := journeyDeclaredInventory(journeyFixture())
			journeyApply(f, journeyContext())
			f.Declare()
			return f
		}, "OpenShiftCluster", "ocp-01", reconciliation.LifeRealized, false},
	}
}

func TestStatusOwnedObjectJourneys(t *testing.T) {
	for _, test := range statusOwnedObjectJourneys() {
		t.Run(test.name, func(t *testing.T) {
			status := journeyStatus(test.prepare())
			object := lifecycle.OwnedObjectSummary{Kind: test.kind, Name: test.nameOfObject, Life: test.life, Declared: test.declared}
			if !slices.Contains(status.Owned, object) {
				t.Fatalf("owned objects = %+v, want %+v", status.Owned, object)
			}
			if !test.declared && !slices.ContainsFunc(status.Clusters, func(row lifecycle.ClusterSummary) bool {
				return row.Kind == test.kind && row.Name == test.nameOfObject && row.Undeclared && row.Status == lifecycle.RealizationDone
			}) {
				t.Fatalf("no longer declared cluster missing from %+v", status.Clusters)
			}
			if test.name != "cli-status-trimmed-journey" {
				matchesTextGolden(t, test.name, renderJourney(t, test.name, status))
			}
			var encoded bytes.Buffer
			if err := writeLifecycleStatus(&encoded, status, true); err != nil {
				t.Fatal(err)
			}
			matchesGolden(t, test.name+"-json", encoded.Bytes(), true)
		})
	}
}
