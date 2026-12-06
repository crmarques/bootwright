package physicalerase

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type writtenErase struct {
	name  string
	block reconciliation.Block
	verb  reconciliation.Verb
	data  json.RawMessage
}

func TestThePhysicalEraseValidatesItsOwnEvidence(t *testing.T) {
	ctx := context.Background()
	request, block, original := relaxableErase(t, relaxableMachine(EraseLogicalOverwrite, EraseMetadataClear))
	identities := &pinReader{pinned: true, identity: machineref.HardwareIdentity{UUID: "example-system"}}
	var written []writtenErase

	applying := relaxedExecution(block, "", original)
	applied, err := New(nil).WithIdentities(identities).Apply(ctx, applying)
	if err != nil {
		t.Fatalf("apply = %+v, %v", applied, diagnostics.Of(err))
	}
	written = append(written, writtenErase{"apply", applying.Block, reconciliation.Apply, applied.Evidence})
	observed, err := New(nil).WithIdentities(identities).Observe(ctx, applying)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v, %v", observed, diagnostics.Of(err))
	}
	written = append(written, writtenErase{"observe", applying.Block, reconciliation.Apply, observed.Evidence})

	for relaxation, targets := range map[string][]EraseTarget{"": request.Targets, lifecycle.EraseMetadataClear: effectiveTargets(request, lifecycle.EraseMetadataClear)} {
		execution := relaxedExecution(block, relaxation, original)
		execution.PrepareRemoval = func(context.Context, json.RawMessage) error { return nil }
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: receiptEvidence(coverageReceipt(targets, block.RequestDigest))}}
		removed, err := New(runner).WithIdentities(identities).Destroy(ctx, execution)
		if err != nil || removed.Outcome != reconciliation.OutcomeChanged {
			t.Fatalf("destroy relaxed to %q = %+v, %v", relaxation, removed, diagnostics.Of(err))
		}
		written = append(written, writtenErase{"destroy " + relaxation, execution.Block, reconciliation.Destroy, removed.Evidence})
		observation, err := New(runner).WithIdentities(identities).ObserveRemoval(ctx, execution)
		if err != nil || observation.Effect != reconciliation.EffectCompleted {
			t.Fatalf("removal observation relaxed to %q = %+v, %v", relaxation, observation, diagnostics.Of(err))
		}
		written = append(written, writtenErase{"removal observation " + relaxation, execution.Block, reconciliation.Destroy, observation.Evidence})
	}

	waiving := relaxedExecution(block, lifecycle.EraseRetain, original)
	waiver := &fakeRunner{result: lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: waivedEvidence(block.RequestDigest)}}
	waived, err := New(waiver).Destroy(ctx, waiving)
	if err != nil || waived.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("waived destroy = %+v, %v", waived, diagnostics.Of(err))
	}
	written = append(written, writtenErase{"waived destroy", waiving.Block, reconciliation.Destroy, waived.Evidence})
	waivedObservation, err := New(waiver).ObserveRemoval(ctx, waiving)
	if err != nil || waivedObservation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("waived removal observation = %+v, %v", waivedObservation, diagnostics.Of(err))
	}
	written = append(written, writtenErase{"waived removal observation", waiving.Block, reconciliation.Destroy, waivedObservation.Evidence})

	unstarted := original
	unstarted.State = reconciliation.BlockPending
	nothing := relaxedExecution(block, "", unstarted)
	nothing.Block.Inverse = &reconciliation.Inverse{Recorded: &reconciliation.Recorded{Answer: reconciliation.RecordedNoAction}}
	kept, err := New(&fakeRunner{}).Destroy(ctx, nothing)
	if err != nil || kept.Outcome != reconciliation.OutcomeUnchanged {
		t.Fatalf("destroy of a frozen nothing = %+v, %v", kept, diagnostics.Of(err))
	}
	written = append(written, writtenErase{"frozen nothing destroy", nothing.Block, reconciliation.Destroy, kept.Evidence})
	keptObservation, err := New(&fakeRunner{}).ObserveRemoval(ctx, nothing)
	if err != nil || keptObservation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("removal observation of a frozen nothing = %+v, %v", keptObservation, diagnostics.Of(err))
	}
	written = append(written, writtenErase{"frozen nothing removal observation", nothing.Block, reconciliation.Destroy, keptObservation.Evidence})

	for _, record := range written {
		if err := New(nil).ValidateEvidence(record.block, record.verb, record.data); err != nil {
			t.Errorf("%s evidence refused: %v", record.name, diagnostics.Of(err))
		}
	}

	declared := coverageReceipt(request.Targets, block.RequestDigest)
	relaxed := block
	relaxed.Relaxation = lifecycle.EraseMetadataClear
	other := block
	other.Relaxation = "shred"
	shortened := declared
	shortened.Targets = append([]EraseCoverage{}, declared.Targets...)
	shortened.Targets[0].Verified--
	foreign := declared
	foreign.MACs = []string{"52:54:00:00:00:99"}
	for _, test := range []writtenErase{
		{"undecodable", block, reconciliation.Apply, json.RawMessage("[")},
		{"unknown member", block, reconciliation.Apply, append(json.RawMessage(`{"extra":true,`), applied.Evidence[1:]...)},
		{"another request", block, reconciliation.Apply, mustMarshal(EraseEvidence{Version: EraseImplementation, Request: strings.Repeat("9", 64), Prepared: true})},
		{"another version", block, reconciliation.Apply, mustMarshal(EraseEvidence{Version: "other", Request: block.RequestDigest, Prepared: true})},
		{"an unprepared policy", block, reconciliation.Apply, mustMarshal(EraseEvidence{Version: EraseImplementation, Request: block.RequestDigest})},
		{"a removal for apply", block, reconciliation.Apply, receiptEvidence(declared)},
		{"a policy for destroy", block, reconciliation.Destroy, applied.Evidence},
		{"a receipt of another request", block, reconciliation.Destroy, receiptEvidence(coverageReceipt(request.Targets, strings.Repeat("9", 64)))},
		{"an incomplete receipt", block, reconciliation.Destroy, receiptEvidence(shortened)},
		{"a receipt of another MAC set", block, reconciliation.Destroy, receiptEvidence(foreign)},
		{"a waived retention for a block that waives nothing", block, reconciliation.Destroy, waivedEvidence(block.RequestDigest)},
		{"a waived retention for another relaxation", relaxed, reconciliation.Destroy, waivedEvidence(block.RequestDigest)},
		{"a declared receipt for a relaxed erase", relaxed, reconciliation.Destroy, receiptEvidence(declared)},
		{"an unperformed relaxation", other, reconciliation.Destroy, receiptEvidence(declared)},
		{"no apply evidence", block, reconciliation.Apply, nil},
		{"no removal evidence", block, reconciliation.Destroy, nil},
	} {
		if got := diagnostics.Of(New(nil).ValidateEvidence(test.block, test.verb, test.data)); len(got) != 1 || got[0].Code != stopEvidenceMismatch.Code {
			t.Errorf("%s: validation = %+v, want %s", test.name, got, stopEvidenceMismatch.Code)
		}
	}
}

func TestThePhysicalEraseValidatorAdmitsAWaivedRetentionOnlyWhereItIsWaivedOrRecorded(t *testing.T) {
	_, block, _ := relaxableErase(t, relaxableMachine(EraseLogicalOverwrite, EraseMetadataClear))
	waiving, nothing := block, block
	waiving.Relaxation = lifecycle.EraseRetain
	nothing.Inverse = &reconciliation.Inverse{Recorded: &reconciliation.Recorded{Answer: reconciliation.RecordedNoAction}}
	evidence := waivedEvidence(block.RequestDigest)
	capability := New(nil)
	for name, accepted := range map[string]reconciliation.Block{"a waived erase": waiving, "a recorded nothing": nothing} {
		if err := capability.ValidateEvidence(accepted, reconciliation.Destroy, evidence); err != nil {
			t.Errorf("%s refused its retention evidence: %v", name, diagnostics.Of(err))
		}
	}
	if err := capability.ValidateEvidence(block, reconciliation.Destroy, evidence); err == nil {
		t.Error("a block that neither waives nor records nothing validated a waived retention")
	}
}
