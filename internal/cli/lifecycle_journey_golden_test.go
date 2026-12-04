package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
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
