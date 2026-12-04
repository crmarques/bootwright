package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/machine/account"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var contractControllerReads = map[string]string{
	account.Implementation: "specs/cli.md, Managed Machine enrollment: the check reads the owned login over the controller's own SSH session",
}

const contractFillSettled = "specs/infrastructure-services.md, Mirror host: the Registry's own removal takes the fill back, so the engine settles the fill's step and runs no adapter"

func contractRemovalReads(capability lifecycle.Capability, block reconciliation.Block) bool {
	removal, err := capability.Removal(context.Background(), block)
	return err == nil && removal.Reads
}

func TestEveryRemovalDeclaresWhetherItsCheckReads(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	examples := map[string]contractExample{}
	for _, row := range append(contractRows(), contractRowVariants()...) {
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		capability, ok := resolver.Resolve(row.kind, row.implementation)
		if !ok {
			t.Fatalf("%s/%s does not resolve", row.kind, row.implementation)
		}
		for _, block := range example.frozen(row.binding()) {
			for _, complaint := range contractReadsDeclared(t, row, example, capability, block, runner) {
				t.Errorf("%s on %s: %s", row.implementation, row.example, complaint)
			}
		}
	}
}

func contractReadsDeclared(t *testing.T, row contractRow, example contractExample, capability lifecycle.Capability, block reconciliation.Block, runner *contractRunner) []string {
	t.Helper()
	removal, err := capability.Removal(context.Background(), block)
	if err != nil {
		return []string{block.ID + ": " + err.Error()}
	}
	var complaints []string
	if len(removal.Impacts) != 0 && removal.TakesNoAction {
		complaints = append(complaints, fmt.Sprintf("%s performs %q while it declares no action of its own", block.ID, removal.Impacts))
	}
	if removal.TakesNoAction != (row.declared != "") {
		complaints = append(complaints, fmt.Sprintf("%s declares no action of its own %t, and its row names the engine settling it %t", block.ID, removal.TakesNoAction, row.declared != ""))
	}
	for _, effect := range removal.Effects {
		if effect.Disposition.Kind != reconciliation.DispositionTakenBackBy {
			continue
		}
		location, _ := reconciliation.ParseLocation(effect.Location)
		if !slices.ContainsFunc(example.plan.Blocks, func(taker reconciliation.Block) bool {
			return taker.ID != block.ID && taker.Kind == location.Service && taker.Object == location.Name
		}) {
			complaints = append(complaints, block.ID+" is taken back by "+effect.Location+", which names no other block of "+row.example)
		}
	}
	if removal.TakesNoAction {
		execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
		runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: json.RawMessage(`{}`)}, nil)
		_, _, _ = contractCall(capability, "destroy", execution)
		if sent := runner.sent(); len(sent) != 0 {
			complaints = append(complaints, fmt.Sprintf("%s declares no action of its own, and its destroy sent %d runner requests", block.ID, len(sent)))
		}
	}
	execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
	runner.leave(t, row, execution)
	runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{}`)}, nil)
	_, _, _ = contractCall(capability, "observe-removal", execution)
	sent := runner.sent()
	_, controllerRead := row.runnerFree["observe-removal"]
	controllerRead = controllerRead || contractControllerReads[row.implementation] != ""
	switch {
	case !removal.Reads && len(sent) != 0:
		complaints = append(complaints, fmt.Sprintf("%s declares its check reads nothing, and the check sent %d runner requests", block.ID, len(sent)))
	case removal.Reads && len(sent) == 0 && !controllerRead:
		complaints = append(complaints, block.ID+" declares its check reads its target, and the check reached no runner and names no controller read")
	case removal.Reads && len(sent) > 1:
		complaints = append(complaints, fmt.Sprintf("%s declares its check reads its target, and the check sent %d runner requests", block.ID, len(sent)))
	case len(sent) == 1 && sent[0].Operation != "observe":
		complaints = append(complaints, block.ID+" reads its target with the "+sent[0].Operation+" operation")
	}
	return complaints
}
