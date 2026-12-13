package v1alpha1

import (
	"errors"
	"testing"
)

func TestIndependentGraphCycles(t *testing.T) {
	const run = "AddonBinding/host on OpenShiftCluster/site"
	graph := bindingGraph{edges: map[string][]string{
		run: {"MachineProvider/guests"}, "MachineProvider/guests": {run},
		"Machine/build": {"MachineProvider/host"}, "MachineProvider/host": {"Machine/build"},
		"Machine/independent": nil,
	}}
	b := ResolvedBlueprint{files: map[string]string{"AddonBinding/host": "run.yaml", "Machine/build": "machine.yaml"}}
	problems, ok := b.Locate(graph.checkOrder()).(interface{ Unwrap() []error })
	if !ok || len(problems.Unwrap()) != 2 || len(graph.order) != 0 {
		t.Fatal("expected two cycles and no usable order")
	}
	for i, problem := range problems.Unwrap() {
		var issue *InputIssue
		if !errors.As(problem, &issue) || issue.Code != "plan.cycle" || issue.File != []string{"run.yaml", "machine.yaml"}[i] {
			t.Fatal(problem)
		}
	}
}
