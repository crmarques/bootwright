//go:build linux && amd64

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// contractApplyOperation is the original apply every contract execution names.
const contractApplyOperation = "op-0123456789abcdef0123456789abcdef"

// contractSeed is the evidence a binding's dependencies left, composed by the
// engine's own ProvedEvidence and ApplyEvidence over the example's frozen
// plan. Each dependency answers the presence fixture of its own row at its
// real request digest, built over the evidence its own dependencies left, so
// the binding is handed the sets production hands it; a dropped block answers
// as a block with no attempt, which carries no evidence.
type contractSeed struct {
	rows    map[lifecycle.CapabilityBinding]contractRow
	example contractExample
	dropped map[string]bool
	applied map[string][]lifecycle.BlockEvidence
}

func newContractSeed(example contractExample) contractSeed {
	rows := map[lifecycle.CapabilityBinding]contractRow{}
	for _, row := range append(contractRows(), contractDoubleRow()) {
		rows[row.binding()] = row
	}
	applied := example.applied
	if applied == nil {
		applied = map[string][]lifecycle.BlockEvidence{}
	}
	return contractSeed{rows: rows, example: example, dropped: map[string]bool{}, applied: applied}
}

// without is the seed with one block's evidence missing.
func (s contractSeed) without(ids ...string) contractSeed {
	dropped := map[string]bool{}
	for _, id := range ids {
		dropped[id] = true
	}
	s.dropped = dropped
	return s
}

func (s contractSeed) fixture(t *testing.T, dependency reconciliation.Block) lifecycle.BlockEvidence {
	t.Helper()
	record := lifecycle.BlockEvidence{
		Operation: contractApplyOperation, Block: dependency, Kind: dependency.Kind, Object: dependency.Object,
		Implementation: dependency.Implementation, Verb: reconciliation.Apply, State: reconciliation.BlockPending,
	}
	if s.dropped[dependency.ID] {
		return record
	}
	row, found := s.rows[contractIdentity(lifecycle.CapabilityBinding{Kind: dependency.Kind, Implementation: dependency.Implementation})]
	if !found || row.presence == nil {
		t.Fatalf("a block relies on %s, whose %s/%s row builds no presence evidence to seed it with", dependency.ID, dependency.Kind, dependency.Implementation)
	}
	record.Attempts, record.State = 1, reconciliation.BlockDone
	execution := lifecycle.Execution{ApplyOperation: contractApplyOperation, Block: dependency, Material: contractMaterial(t, s.example, s.example.plans[row.binding()].Secrets)}
	execution.ApplyProved = s.appliedOver(t, dependency)
	record.Evidence = contractPresence(t, row, execution, dependency.RequestDigest)
	return record
}

// appliedOver is the apply evidence a dependency's own apply was handed, with
// nothing dropped: what its presence fixture is built over, whatever this seed
// drops.
func (s contractSeed) appliedOver(t *testing.T, dependency reconciliation.Block) []lifecycle.BlockEvidence {
	t.Helper()
	if proved, built := s.applied[dependency.ID]; built {
		return proved
	}
	whole := s
	whole.dropped = map[string]bool{}
	_, proved := whole.evidence(t, dependency)
	s.applied[dependency.ID] = proved
	return proved
}

// evidence composes both sets for one block of the example's plan.
func (s contractSeed) evidence(t *testing.T, block reconciliation.Block) (proved, applyProved []lifecycle.BlockEvidence) {
	t.Helper()
	var err error
	proved, err = lifecycle.ProvedEvidence(reconciliation.Apply, s.example.plan, block, lifecycle.EvidenceLookup{
		Dependency: func(dependency reconciliation.Block) (lifecycle.BlockEvidence, error) {
			return s.fixture(t, dependency), nil
		},
		Prerequisite: func(id string) (lifecycle.BlockEvidence, error) {
			for _, candidate := range s.example.plan.Blocks {
				if candidate.ID == id {
					return s.fixture(t, candidate), nil
				}
			}
			t.Fatalf("%s names the prerequisite %s, which its plan does not freeze", block.ID, id)
			return lifecycle.BlockEvidence{}, nil
		},
	})
	if err != nil {
		t.Fatalf("%s: its prerequisites are not in its plan: %v", block.ID, diagnostics.Of(err)[0].Message)
	}
	applyProved, err = lifecycle.ApplyEvidence(s.example.plan, block.ID, func(dependency reconciliation.Block) (lifecycle.BlockEvidence, error) {
		return s.fixture(t, dependency), nil
	})
	if err != nil {
		t.Fatalf("%s: its dependency chain is not in its plan: %v", block.ID, diagnostics.Of(err)[0].Message)
	}
	return proved, applyProved
}

// contractClientsPresence is the evidence a controller client stage left.
func contractClientsPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := clients.DecodeRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(clients.Evidence{Area: adapterprotocol.Digest(strings.Repeat("a", 64)), Libvirt: request.LibvirtClient, Packages: []clients.PackageRecord{}, Tools: []clients.ToolRecord{}})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}
