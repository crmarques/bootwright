package physicalerase

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type eraseFixture struct {
	request   EraseRequest
	block     reconciliation.Block
	receipt   EraseReceipt
	execution lifecycle.Execution
}

func newEraseFixture(t *testing.T) eraseFixture {
	t.Helper()
	machine := eraseMachine()
	install := requestOf(t, labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue())))), machine.Name())
	request, err := eraseRequest(machine, install)
	if err != nil {
		t.Fatal(err)
	}
	canonical, _ := request.Canonical()
	receipt := eraseFixtureReceipt(request)
	receipt.MACs, receipt.Targets = eraseMACs(request), nil
	for _, target := range request.Targets {
		covered := EraseCoverageBytes(target)
		receipt.Targets = append(receipt.Targets, EraseCoverage{EraseTarget: target, Written: covered, Verified: covered})
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: EraseBlockID(machine.Name()), Request: canonical}, RequestDigest: receipt.Request}
	execution := lifecycle.Execution{Operation: "remove-1", ApplyOperation: "apply-1", Attempt: 1, Material: fleetMaterial(), Block: block}
	originalInstall, _ := originalPhysicalErase(t)
	originalInstall.State = reconciliation.BlockDone
	execution.OriginalRemovalDependents = []lifecycle.BlockEvidence{originalInstall}
	return eraseFixture{request: request, block: block, receipt: receipt, execution: execution}
}

func (f eraseFixture) evidence(change func(*EraseEvidence)) json.RawMessage {
	receipt := f.receipt
	receipt.Targets, receipt.MACs = slices.Clone(receipt.Targets), slices.Clone(receipt.MACs)
	evidence := EraseEvidence{Version: EraseImplementation, Request: f.receipt.Request, Prepared: true, Removed: true, Receipt: &receipt}
	if change != nil {
		change(&evidence)
	}
	data, _ := json.Marshal(evidence)
	return data
}

func TestErasePhysicalExplainsEachEvidenceItsObservationReadsUnknown(t *testing.T) {
	f := newEraseFixture(t)
	waived := f.block
	waived.Relaxation = lifecycle.EraseRetain
	host := "Machine " + f.request.Install.Identity.Object
	for _, tc := range []struct {
		name     string
		verb     reconciliation.Verb
		block    reconciliation.Block
		evidence json.RawMessage
		cause    lifecycle.UnknownKind
		explains bool
	}{
		{name: "apply: no record", verb: reconciliation.Apply, block: f.block, cause: lifecycle.UnknownUnanswered, explains: true},
		{name: "apply: undecodable", verb: reconciliation.Apply, block: f.block, evidence: json.RawMessage(`"undecodable"`), cause: lifecycle.UnknownUndecodable, explains: true},
		{name: "apply: another contract", verb: reconciliation.Apply, block: f.block, cause: lifecycle.UnknownForeign, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Version = "physical-erase-v0" })},
		{name: "apply: another request", verb: reconciliation.Apply, block: f.block, cause: lifecycle.UnknownForeign, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Request = strings.Repeat("b", 64) })},
		{name: "apply: policy not prepared", verb: reconciliation.Apply, block: f.block, cause: lifecycle.UnknownDriftedFrozen, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Prepared, e.Removed, e.Receipt = false, false, nil })},
		{name: "apply: prepared", verb: reconciliation.Apply, block: f.block, evidence: f.evidence(func(e *EraseEvidence) { e.Removed, e.Receipt = false, nil })},
		{name: "removal: no evidence", verb: reconciliation.Destroy, block: f.block, cause: lifecycle.UnknownUnanswered, explains: true},
		{name: "removal: undecodable", verb: reconciliation.Destroy, block: f.block, evidence: json.RawMessage(`{"version":`), cause: lifecycle.UnknownUndecodable, explains: true},
		{name: "removal: another request", verb: reconciliation.Destroy, block: f.block, cause: lifecycle.UnknownForeign, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Request = strings.Repeat("b", 64) })},
		{name: "removal: removed without a receipt", verb: reconciliation.Destroy, block: f.block, cause: lifecycle.UnknownDriftedFrozen, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Receipt = nil })},
		{name: "removal: incomplete receipt", verb: reconciliation.Destroy, block: f.block, cause: lifecycle.UnknownDriftedFrozen, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Receipt.Targets[0].Verified = 0 })},
		{name: "removal: another machine's MACs", verb: reconciliation.Destroy, block: f.block, cause: lifecycle.UnknownForeign, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Receipt.MACs = []string{"52:54:00:00:00:99"} })},
		{name: "removal: removed without a prepared policy", verb: reconciliation.Destroy, block: f.block, cause: lifecycle.UnknownDriftedFrozen, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Prepared = false })},
		{name: "removal: an unauthorized waiver", verb: reconciliation.Destroy, block: f.block, cause: lifecycle.UnknownDriftedFrozen, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Retained, e.Receipt = true, nil })},
		{name: "removal: complete", verb: reconciliation.Destroy, block: f.block, evidence: f.evidence(nil)},
		{name: "removal: unfinished custody", verb: reconciliation.Destroy, block: f.block, evidence: f.evidence(func(e *EraseEvidence) { e.Removed, e.Receipt = false, nil })},
		{name: "waiver: an erase receipt", verb: reconciliation.Destroy, block: waived, cause: lifecycle.UnknownDriftedFrozen, explains: true, evidence: f.evidence(func(e *EraseEvidence) { e.Retained = true })},
		{name: "waiver: an erase", verb: reconciliation.Destroy, block: waived, cause: lifecycle.UnknownDriftedFrozen, explains: true, evidence: f.evidence(nil)},
		{name: "waiver: withdrawn", verb: reconciliation.Destroy, block: waived, evidence: f.evidence(func(e *EraseEvidence) { e.Retained, e.Receipt = true, nil })},
		{name: "undecodable request", verb: reconciliation.Destroy, block: reconciliation.Block{}, evidence: json.RawMessage(`{}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, explains := (Capability{}).Unresolved(tc.verb, tc.block, tc.evidence, nil)
			if explains != tc.explains || got.Cause != tc.cause {
				t.Fatalf("%+v explains=%v, want %s explains=%v", got, explains, tc.cause, tc.explains)
			}
			if explains && (!strings.HasSuffix(got.Subject, " on "+host) || !strings.Contains(got.Reason, got.Subject) || got.Remedy == "") {
				t.Fatalf("subject, reason or remedy: %+v", got)
			}
		})
	}
	reasons := map[string]bool{}
	for _, evidence := range []json.RawMessage{nil, json.RawMessage(`{`), f.evidence(func(e *EraseEvidence) { e.Request = strings.Repeat("b", 64) }), f.evidence(func(e *EraseEvidence) { e.Receipt = nil }), f.evidence(func(e *EraseEvidence) { e.Receipt.Targets[0].Verified = 0 }), f.evidence(func(e *EraseEvidence) { e.Retained, e.Receipt = true, nil })} {
		got, _ := (Capability{}).Unresolved(reconciliation.Destroy, f.block, evidence, nil)
		reasons[got.Reason] = true
	}
	if len(reasons) != 6 {
		t.Fatalf("reasons collapse: %v", reasons)
	}
}

func TestEraseRemovalObservationHandsRefusedEvidenceToTheEngine(t *testing.T) {
	f := newEraseFixture(t)
	for _, tc := range []struct {
		name     string
		evidence json.RawMessage
		undecode bool
	}{
		{name: "empty", evidence: nil},
		{name: "malformed", evidence: json.RawMessage(`{"version":`), undecode: true},
		{name: "another request", evidence: f.evidence(func(e *EraseEvidence) { e.Request = strings.Repeat("b", 64) })},
		{name: "removed without a receipt", evidence: f.evidence(func(e *EraseEvidence) { e.Receipt = nil })},
		{name: "incomplete receipt", evidence: f.evidence(func(e *EraseEvidence) { e.Receipt.Targets[0].Verified = 0 })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: tc.evidence}}
			capability := New(runner).WithIdentities(&pinReader{pinned: true, identity: machineref.HardwareIdentity{UUID: f.receipt.UUID}})
			observation, err := capability.ObserveRemoval(context.Background(), f.execution)
			if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(tc.evidence) || (observation.Unknown != nil) != tc.undecode || len(runner.requests) != 1 {
				t.Fatalf("%+v %v", observation, err)
			}
		})
	}
	t.Run("a receipt of another claim stays a failure", func(t *testing.T) {
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: f.evidence(nil)}}
		capability := New(runner).WithIdentities(&pinReader{pinned: true, identity: machineref.HardwareIdentity{UUID: "another-system"}})
		if _, err := capability.ObserveRemoval(context.Background(), f.execution); err == nil {
			t.Fatal("a receipt bound to another claim UUID was accepted")
		}
	})
	t.Run("a waiver's withdrawal reads as the waiver", func(t *testing.T) {
		waived := f.execution
		waived.Block.Relaxation = lifecycle.EraseRetain
		for name, evidence := range map[string]json.RawMessage{"malformed": json.RawMessage(`{`), "an erase": f.evidence(nil)} {
			runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: evidence}}
			observation, err := New(runner).ObserveRemoval(context.Background(), waived)
			if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(evidence) || (observation.Unknown != nil) != (name == "malformed") {
				t.Errorf("%s: %+v %v", name, observation, err)
			}
		}
	})
}
