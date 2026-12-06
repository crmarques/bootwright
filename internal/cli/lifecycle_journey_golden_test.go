package cli

import (
	"bytes"
	"context"
	"errors"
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
