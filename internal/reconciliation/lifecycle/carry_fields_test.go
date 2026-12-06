package lifecycle

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func everyFieldSet(t *testing.T, what string, value any) {
	t.Helper()
	fields := reflect.ValueOf(value)
	for i := range fields.NumField() {
		if fields.Field(i).IsZero() {
			t.Errorf("%s leaves the %s field %s zero", what, fields.Type().Name(), fields.Type().Field(i).Name)
		}
	}
}

func TestCarryingCopiesEveryDeciderField(t *testing.T) {
	asked := command{keepGoing: true, floor: stagedFloor{stage: reconciliation.StageClusters}}
	given := decider{preparation: &reconciliation.PreparationScope{}, sources: &compilations{}, operations: func(_, _ operationstore.Area) OperationStore { return nil },
		capabilities: lendResolver{}, preparations: []PreparationDefinition{{}}, planner: engine{}, proofs: engine{},
		changeRemedy: func(View) string { return "" }, command: asked, selection: reconciliation.Selection{Machines: []string{"node-a"}}}
	everyFieldSet(t, "the test's decider", given)
	everyFieldSet(t, "decider.carrying", given.carrying(operationPlan{}))
}
