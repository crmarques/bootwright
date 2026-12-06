package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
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

func TestExecutedStepStatesMatchTheirBlockStates(t *testing.T) {
	for _, name := range []string{"cli-apply-done-journey", "cli-apply-failed-journey", "cli-destroy-done-journey"} {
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
