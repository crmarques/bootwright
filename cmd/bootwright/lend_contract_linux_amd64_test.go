package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

// lendOperations are the attempt operations the lend contract drives.
var lendOperations = []string{"apply", "observe", "observe-removal", "destroy"}

// TestEveryBlockReadsOnlyWhatItsCapabilityDeclares runs every binding's blocks
// of the planning corpus twice, once handed every Secret its plan binds and
// once only what its capability declares for that consumer
// (specs/security.md, Lent material). Each attempt operation, binding proof
// and quiescence probe answers alike under both, sends the same requests, and
// every run file it names is a part it was lent.
func TestEveryBlockReadsOnlyWhatItsCapabilityDeclares(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	for _, problem := range lendContractProblems(t, resolver, runner, nil) {
		t.Error(problem)
	}
}

// A capability whose Go code and runs read Secrets its blocks do not declare
// fails the lend contract.
func TestTheLendContractRefusesAPlantedUndeclaredRunFile(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	planted := func(row contractRow) bool { return row.implementation == "artifact-server-nginx-v1" }
	problems := lendContractProblems(t, resolver, runner, planted)
	if len(problems) == 0 {
		t.Fatal("a binding reading Secrets its blocks do not declare passed the lend contract")
	}
}

func lendContractProblems(t *testing.T, resolver capabilityResolver, runner *contractRunner, plant func(contractRow) bool) []string {
	t.Helper()
	examples := map[string]contractExample{}
	var problems []string
	for _, row := range contractRows() {
		if plant != nil && !plant(row) {
			continue
		}
		if row.completedFrom != "" || contractPlanningOnly(row) || !contractRunsAny(row) {
			continue
		}
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		capability, _ := resolver.Resolve(row.kind, row.implementation)
		if plant != nil {
			capability = undeclaring{capability}
		}
		for _, block := range example.frozen(row.binding()) {
			whole := contractExecutionOf(t, row, example, block, newContractSeed(example))
			problems = append(problems, lendAttemptProblems(row, block, capability, whole, runner)...)
			problems = append(problems, lendProbeProblems(row, block, capability, whole)...)
		}
	}
	return problems
}

func narrowed(capability lifecycle.Capability, block reconciliation.Block, consumer lifecycle.MaterialConsumer, whole map[string]secrets.Material) (map[string]secrets.Material, error) {
	return lifecycle.LentMaterial(capability, block, consumer, whole)
}

func lendAttemptProblems(row contractRow, block reconciliation.Block, capability lifecycle.Capability, whole lifecycle.Execution, runner *contractRunner) []string {
	var problems []string
	lent, err := narrowed(capability, block, lifecycle.ConsumeAttempt, whole.Material)
	if err != nil {
		return []string{fmt.Sprintf("%s %s: %v", row.implementation, block.ID, diagnostics.Of(err))}
	}
	for _, operation := range lendOperations {
		if !contractRuns(row, operation) && operation != "observe-removal" {
			continue
		}
		runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: json.RawMessage(`{}`)}, nil)
		_, _, wholeErr := contractCall(capability, operation, whole)
		wholeSent := runner.sent()
		execution := whole
		execution.Material = maps.Clone(lent)
		runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: json.RawMessage(`{}`)}, nil)
		_, _, lentErr := contractCall(capability, operation, execution)
		lentSent := runner.sent()
		if codes(wholeErr) != codes(lentErr) {
			problems = append(problems, fmt.Sprintf("%s %s %s answers %s with every bound Secret and %s with its declared lend", row.implementation, block.ID, operation, codes(wholeErr), codes(lentErr)))
		}
		if len(wholeSent) != len(lentSent) {
			problems = append(problems, fmt.Sprintf("%s %s %s sends %d requests with every bound Secret and %d with its declared lend", row.implementation, block.ID, operation, len(wholeSent), len(lentSent)))
			continue
		}
		for index, request := range lentSent {
			if !reflect.DeepEqual(request.Materials, wholeSent[index].Materials) {
				problems = append(problems, fmt.Sprintf("%s %s %s names other run files with its declared lend", row.implementation, block.ID, operation))
			}
			for _, file := range request.Materials {
				if value, held := request.Material[file.Secret].Part(file.Part); !held || len(value) == 0 {
					problems = append(problems, fmt.Sprintf("%s %s %s writes the %s part of Secret %s, which its block does not declare", row.implementation, block.ID, operation, file.Part, file.Secret))
				}
			}
		}
	}
	return problems
}

func lendProbeProblems(row contractRow, block reconciliation.Block, capability lifecycle.Capability, whole lifecycle.Execution) []string {
	var problems []string
	type prover interface {
		ProveBinding(context.Context, string, reconciliation.Block, map[string]secrets.Material) error
	}
	if proving, proves := capability.(prover); proves {
		lent, err := narrowed(capability, block, lifecycle.ConsumeBindingProof, whole.Material)
		if err == nil {
			err = proving.ProveBinding(context.Background(), "lab", block, lent)
		}
		if wholeErr := proving.ProveBinding(context.Background(), "lab", block, whole.Material); codes(wholeErr) != codes(err) {
			problems = append(problems, fmt.Sprintf("%s %s binding proof answers %s with every bound Secret and %s with its declared lend", row.implementation, block.ID, codes(wholeErr), codes(err)))
		}
	}
	lent, err := narrowed(capability, block, lifecycle.ConsumeQuiescence, whole.Material)
	if err != nil {
		return append(problems, fmt.Sprintf("%s %s: %v", row.implementation, block.ID, diagnostics.Of(err)))
	}
	probe := lifecycle.Probe{Block: block, Launch: whole.Launch, Material: whole.Material, LendProduced: whole.LendProduced}
	_, wholeErr := capability.Quiescent(context.Background(), probe)
	probe.Material = lent
	if _, lentErr := capability.Quiescent(context.Background(), probe); codes(wholeErr) != codes(lentErr) {
		problems = append(problems, fmt.Sprintf("%s %s quiescence probe answers %s with every bound Secret and %s with its declared lend", row.implementation, block.ID, codes(wholeErr), codes(lentErr)))
	}
	return problems
}

func codes(err error) string {
	if err == nil {
		return "success"
	}
	var held []string
	for _, reported := range diagnostics.Of(err) {
		held = append(held, reported.Code)
	}
	return fmt.Sprint(held)
}

// undeclaring is a capability that declares no Secret its runs read.
type undeclaring struct{ lifecycle.Capability }

func (undeclaring) SecretReferences(reconciliation.Block) ([]string, error) { return nil, nil }
