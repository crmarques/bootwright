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
	complaints = append(complaints, contractCheckReads(t, row, example, capability, contractRemovalFace{name: "Removal", removal: removal, block: block}, runner)...)
	for _, face := range contractRemovalFaces(t, capability, block) {
		complaints = append(complaints, contractCheckReads(t, row, example, capability, face, runner)...)
	}
	return complaints
}

type contractRemovalFace struct {
	name    string
	removal lifecycle.Removal
	block   reconciliation.Block
	kept    bool
}

func contractRemovalFaces(t *testing.T, capability lifecycle.Capability, block reconciliation.Block) []contractRemovalFace {
	t.Helper()
	var faces []contractRemovalFace
	add := func(name string, removal lifecycle.Removal, err error, faced reconciliation.Block) {
		if err != nil {
			t.Errorf("%s %s: %v", block.ID, name, err)
			return
		}
		faces = append(faces, contractRemovalFace{name: name, removal: removal, block: faced, kept: faced.Inverse != nil && len(faced.Inverse.KeptHosts) != 0})
	}
	if kept, ok := capability.(lifecycle.KeptHostRemoval); ok {
		removal, err := kept.KeptHostsRemoval(context.Background(), block)
		faced := block
		faced.Inverse = &reconciliation.Inverse{KeptHosts: []string{block.Object}}
		add("KeptHostsRemoval", removal, err, faced)
	}
	if loci, ok := capability.(lifecycle.RemovalLoci); ok {
		declared := loci.Loci(block)
		for _, locus := range declared {
			for _, method := range locus.Methods {
				removal, err := loci.Relax(context.Background(), block, method, locus.Machine)
				faced := block
				if len(declared) == 1 && locus.Machine == block.Object {
					faced.Relaxation = method
				} else {
					faced.Inverse = &reconciliation.Inverse{Relaxed: []reconciliation.RelaxedLocus{{Machine: locus.Machine, Method: method}}}
				}
				if method == lifecycle.Abandon {
					add("Abandon", removal, err, faced)
				} else if err == nil {
					add("Relax "+method, removal, nil, faced)
				}
			}
		}
	}
	if recorded, ok := capability.(lifecycle.RecordedRemoval); ok {
		for _, shape := range []reconciliation.Recorded{{Answer: reconciliation.RecordedNoAction}, {Answer: reconciliation.RecordedGuest},
			{Answer: reconciliation.RecordedProbe, WaitSeconds: reconciliation.MinimumProbeWait}, {Answer: reconciliation.RecordedSkip}} {
			removal, err := recorded.ShapedRemoval(context.Background(), block, shape)
			if err != nil {
				continue
			}
			faced := block
			faced.Inverse = &reconciliation.Inverse{Recorded: shape.Clone()}
			add("ShapedRemoval "+shape.Answer, removal, nil, faced)
		}
	}
	if unregisterer, ok := capability.(lifecycle.RemovalUnregisterer); ok {
		removal, released, err := unregisterer.Unregistered(context.Background(), block)
		if released || err != nil {
			faced := block
			faced.Relaxation = lifecycle.Unregistered
			add("Unregistered", removal, err, faced)
		}
	}
	return faces
}

func contractCheckReads(t *testing.T, row contractRow, example contractExample, capability lifecycle.Capability, faced contractRemovalFace, runner *contractRunner) []string {
	t.Helper()
	face, removal, block := faced.name, faced.removal, faced.block
	execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
	if faced.kept {
		execution.RetiredWithHosts = false
	}
	runner.leave(t, row, execution)
	runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{}`)}, nil)
	_, _, _ = contractCall(capability, "observe-removal", execution)
	sent := runner.sent()
	controllerRead := contractControllerReads[row.implementation] != ""
	leavesWith := execution.RetiredWithHosts
	var complaints []string
	switch {
	case !removal.Reads && len(sent) != 0:
		complaints = append(complaints, fmt.Sprintf("%s %s declares its check reads nothing, and the check sent %d runner requests", block.ID, face, len(sent)))
	case removal.Reads && len(sent) == 0 && !controllerRead && !leavesWith:
		complaints = append(complaints, block.ID+" "+face+" declares its check reads its target, and the check reached no runner, names no controller read and leaves with no host")
	case removal.Reads && len(sent) > 1:
		complaints = append(complaints, fmt.Sprintf("%s %s declares its check reads its target, and the check sent %d runner requests", block.ID, face, len(sent)))
	case len(sent) == 1 && sent[0].Operation != "observe":
		complaints = append(complaints, block.ID+" "+face+" reads its target with the "+sent[0].Operation+" operation")
	}
	return complaints
}
