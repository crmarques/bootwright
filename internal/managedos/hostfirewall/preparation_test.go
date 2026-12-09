package hostfirewall

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/providedledger"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	preparationOwnership = "ctx-0123456789abcdef0123456789abcdef"
	preparationDestroy   = "op-fedcba9876543210fedcba9876543210"
)

func remotePreparation(t *testing.T) reconciliation.Block {
	t.Helper()
	block := preparationFirewallBlock(t)
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		t.Fatal(err)
	}
	request.Placement = machineref.Placement{Connection: machineref.ConnectionSSH, Machine: request.Identity.Object, Address: "192.0.2.20", Port: 22, User: "root", PrivateKeyRef: "fleet-key", KnownHostsRef: "rhel-known-hosts"}
	if block.Request, err = request.Canonical(); err != nil {
		t.Fatal(err)
	}
	return block
}

func preparationExecution(block reconciliation.Block, previous string) lifecycle.Execution {
	return lifecycle.Execution{Context: testContext, OwnershipID: preparationOwnership, Operation: preparationDestroy, ApplyOperation: firewallApplyOp,
		Block: block, PreviousEvidence: json.RawMessage(previous)}
}

func releasedEvidence(t *testing.T, block reconciliation.Block, ledger string) []byte {
	t.Helper()
	settings := []providedledger.Reported{}
	if ledger == "released" {
		settings = append(settings, providedledger.Reported{Key: "firewalld.enabled", Class: providedledger.ClassUnit, Prior: json.RawMessage(`false`), Current: json.RawMessage(`true`)})
	}
	return mustJSON(t, FirewallEvidence{Absent: true, Postcondition: true, Request: block.RequestDigest, Services: []FirewallServiceEvidence{},
		Version: FirewallEvidenceVersion, Ledger: ledger, Settings: settings})
}

func TestAPreparationRemovalReleasesItsProvidedHostRecordAndChangesNoSetting(t *testing.T) {
	block := remotePreparation(t)
	removal, err := New(nil).Removal(context.Background(), block)
	if err != nil || removal.TakesNoAction || !removal.Reads || len(removal.Effects) != len(preparationSettings)+1 {
		t.Fatalf("the preparation's removal declares %+v, %v", removal, err)
	}
	for _, effect := range removal.Effects {
		if effect.Disposition.Kind != reconciliation.DispositionRetained || effect.Disposition.Reason != reconciliation.RetainedOperatorHost {
			t.Fatalf("the preparation's removal declares %s", effect.Line())
		}
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: releasedEvidence(t, block, "released")}}
	result, err := New(runner).Destroy(context.Background(), preparationExecution(block, `{"recorded":true}`))
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || len(runner.requests) != 1 {
		t.Fatalf("destroy = %+v, %v", result, diagnostics.Of(err))
	}
	values := runner.requests[0].MaterialValues
	if runner.requests[0].Operation != "destroy" || values["ledgerRelease"] != "release" || values["ledgerDestroy"] != preparationDestroy || values["ledgerOwnership"] != preparationOwnership {
		t.Fatalf("the release asked %q with %v", runner.requests[0].Operation, values)
	}
	if err := New(nil).ValidateEvidence(block, reconciliation.Destroy, result.Evidence); err != nil {
		t.Fatalf("the release evidence is refused: %v", diagnostics.Of(err))
	}
	observed, err := New(&fakeRunner{result: lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: releasedEvidence(t, block, "released")}}).ObserveRemoval(context.Background(), preparationExecution(block, ""))
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("the removal observation = %+v, %v", observed, diagnostics.Of(err))
	}
}

func TestAPreparationDestroyAcceptsAnAbsentRecordOnlyWhenItsApplyWroteNone(t *testing.T) {
	block := remotePreparation(t)
	for previous, refused := range map[string]bool{`{"recorded":false}`: false, ``: false, `{"recorded":true}`: true} {
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: releasedEvidence(t, block, "absent")}}
		execution := preparationExecution(block, previous)
		result, err := New(runner).Destroy(context.Background(), execution)
		if (err != nil) != refused || !refused && result.Outcome != reconciliation.OutcomeChanged {
			t.Fatalf("destroy after %q = %+v, %v", previous, result, diagnostics.Of(err))
		}
		if refused {
			reported := diagnostics.Of(err)
			path := providedledger.Directory + "/" + providedledger.RecordName(firewallApplyOp, block.ID)
			if len(reported) != 1 || reported[0].Code != firewallRecordRefused.Code || !strings.Contains(reported[0].Message, path) || !strings.Contains(reported[0].Remediation, "abandon=") {
				t.Fatalf("the refusal = %+v", reported)
			}
		}
	}
}

func TestAPreparationRecordAdoptsAndAbandonsOnItsMachine(t *testing.T) {
	block := remotePreparation(t)
	machine := block.Object
	if adopts := New(nil).Adopts(block); len(adopts) != 1 || adopts[0] != machine {
		t.Fatalf("the preparation adopts %v", adopts)
	}
	if adopts := New(nil).Adopts(directFirewallBlock(t, firewallBlock(t))); len(adopts) != 0 {
		t.Fatalf("a grant block adopts %v", adopts)
	}
	if loci := New(nil).Loci(block); len(loci) != 1 || loci[0].Machine != machine {
		t.Fatalf("a remote preparation offers %+v", loci)
	}
	removal, err := New(nil).Relax(context.Background(), block, lifecycle.Abandon, machine)
	if err != nil || len(removal.Impacts) != 1 || !strings.Contains(removal.Impacts[0], "rollback="+machine) {
		t.Fatalf("the abandoned preparation = %+v, %v", removal, diagnostics.Of(err))
	}
	refusals := firewallRefusals(testContext, mustRequest(t, block), false)
	for _, reason := range []string{"firewall-record-foreign", "firewall-record-busy", "firewall-record-unknown"} {
		if refusals[reason] == nil {
			t.Errorf("the preparation names no refusal %s", reason)
		}
	}
}

func mustRequest(t *testing.T, block reconciliation.Block) FirewallRequest {
	t.Helper()
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
