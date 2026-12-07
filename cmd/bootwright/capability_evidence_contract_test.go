//go:build linux && amd64

package main

import (
	"encoding/json"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Every capability validates the evidence its own fixtures say it writes:
// its presence evidence for apply, its absence evidence for destroy when its
// removal runs, and refuses the same evidence with its request member
// renamed (specs/state-reconciliation.md, Capability contract).
func TestEveryCapabilityValidatesItsOwnFixtures(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	resolver = append(resolver, boundCapability{kind: string(api.Machine), implementation: contractDoubleImplementation, family: "contract-double", capability: contractDouble{adapter: runner.Run}})
	examples := map[string]contractExample{}
	for _, row := range append(append(contractRows(), contractRowVariants()...), contractDoubleRow()) {
		if contractPlanningOnly(row) || !contractRunsAny(row) || row.presence == nil {
			continue
		}
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		capability, _ := resolver.Resolve(row.kind, row.implementation)
		for _, block := range example.frozen(row.binding()) {
			execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
			checks := map[reconciliation.Verb]json.RawMessage{reconciliation.Apply: contractPresence(t, row, execution, block.RequestDigest)}
			if row.declared == "" && !row.retirementOnly {
				checks[reconciliation.Destroy] = contractAbsence(t, row, execution, block.RequestDigest)
			}
			for verb, evidence := range checks {
				if verb == reconciliation.Destroy {
					runner.leave(t, row, execution)
					runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: evidence}, nil)
					result, _, _ := contractCall(capability, "destroy", execution)
					if !result.Outcome.Settled() {
						t.Logf("%s %s: its destroy does not settle on the absence fixture (%s)", row.implementation, block.ID, result.Outcome)
						continue
					}
					evidence = result.Evidence
				}
				if err := capability.ValidateEvidence(block, verb, evidence); err != nil {
					t.Errorf("%s %s refuses its own %s fixture: %v", row.implementation, block.ID, verb, err)
				}
				renamed := map[string]any{}
				if err := json.Unmarshal(evidence, &renamed); err != nil {
					t.Fatal(err)
				}
				renamed["requested"] = renamed["request"]
				delete(renamed, "request")
				data, err := json.Marshal(renamed)
				if err != nil {
					t.Fatal(err)
				}
				if err := capability.ValidateEvidence(block, verb, data); err == nil {
					t.Errorf("%s %s accepts its %s fixture with its request member renamed", row.implementation, block.ID, verb)
				}
			}
		}
	}
}
