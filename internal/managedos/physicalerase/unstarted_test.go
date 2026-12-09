package physicalerase

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func originalPhysicalErase(t *testing.T) (lifecycle.BlockEvidence, lifecycle.BlockEvidence) {
	t.Helper()
	machine := eraseMachine()
	install := requestOf(t, labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue())))), machine.Name())
	erase, err := eraseRequest(machine, install)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := install.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	eraseCanonical, err := erase.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	proof := func(implementation, id string, data []byte) lifecycle.BlockEvidence {
		definition := reconciliation.BlockDefinition{ID: id, Kind: installation.Kind, Object: machine.Name(), Implementation: implementation, ContentDigest: installation.ContentDigest(), Request: data}
		if implementation == EraseImplementation {
			definition.ContentDigest = EraseContentDigest()
		}
		digest, err := reconciliation.RequestDigest(definition)
		if err != nil {
			t.Fatal(err)
		}
		return lifecycle.BlockEvidence{Kind: installation.Kind, Implementation: implementation, Object: machine.Name(), Verb: reconciliation.Apply, State: reconciliation.BlockPending,
			Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}
	}
	return proof(installation.Implementation, installation.BlockID(machine.Name()), canonical), proof(EraseImplementation, EraseBlockID(machine.Name()), eraseCanonical)
}

func TestPhysicalEraseUnstartedRequiresPositiveOriginalAndPairedRetention(t *testing.T) {
	install, policy := originalPhysicalErase(t)
	original := []lifecycle.BlockEvidence{install, policy}
	if ok, err := PhysicalEraseUnstarted(original, nil, install.Object); err != nil || !ok {
		t.Fatalf("pending policy: %t %v", ok, err)
	}
	policy.State = reconciliation.BlockDone
	policy.Evidence, _ = json.Marshal(EraseEvidence{Version: EraseImplementation, Request: policy.Block.RequestDigest, Prepared: true})
	original[1] = policy
	removed := policy
	removed.Verb, removed.State = reconciliation.Destroy, reconciliation.BlockDone
	removed.Evidence, _ = json.Marshal(EraseEvidence{Version: EraseImplementation, Request: policy.Block.RequestDigest, Prepared: true, Removed: true, Retained: true})
	pairs := []lifecycle.RemovalEvidence{{Applied: policy, Removed: removed}}
	if ok, err := PhysicalEraseUnstarted(original, pairs, install.Object); err != nil || !ok {
		t.Fatalf("retained policy: %t %v", ok, err)
	}
	for name, mutate := range map[string]func([]lifecycle.BlockEvidence, []lifecycle.RemovalEvidence){
		"missing original":   func(records []lifecycle.BlockEvidence, _ []lifecycle.RemovalEvidence) { records[0].Object = "another" },
		"duplicate original": func(records []lifecycle.BlockEvidence, _ []lifecycle.RemovalEvidence) { records[1] = records[0] },
		"started install": func(records []lifecycle.BlockEvidence, _ []lifecycle.RemovalEvidence) {
			records[0].State = reconciliation.BlockRunning
		},
		"pending evidence": func(records []lifecycle.BlockEvidence, _ []lifecycle.RemovalEvidence) {
			records[0].Evidence = json.RawMessage(`{}`)
		},
		"foreign paired apply": func(_ []lifecycle.BlockEvidence, pairs []lifecycle.RemovalEvidence) {
			pairs[0].Applied.Object = "another"
		},
		"foreign paired inverse": func(_ []lifecycle.BlockEvidence, pairs []lifecycle.RemovalEvidence) {
			pairs[0].Removed.Block.ID = "another"
		},
		"partial inverse": func(_ []lifecycle.BlockEvidence, pairs []lifecycle.RemovalEvidence) {
			pairs[0].Removed.State = reconciliation.BlockUnknown
		},
		"erase claimed instead": func(_ []lifecycle.BlockEvidence, pairs []lifecycle.RemovalEvidence) {
			pairs[0].Removed.Evidence = json.RawMessage(`{"version":"physical-erase-v1","request":"wrong","prepared":true,"removed":true}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			records := append([]lifecycle.BlockEvidence(nil), original...)
			proofs := append([]lifecycle.RemovalEvidence(nil), pairs...)
			mutate(records, proofs)
			if ok, _ := PhysicalEraseUnstarted(records, proofs, install.Object); ok {
				t.Fatal("unproved retention accepted")
			}
		})
	}
	if ok, _ := PhysicalEraseUnstarted(original, nil, install.Object); ok {
		t.Fatal("missing inverse accepted")
	}
	if ok, _ := PhysicalEraseUnstarted(original, append(pairs, pairs[0]), install.Object); ok {
		t.Fatal("ambiguous inverse accepted")
	}
}

func TestPhysicalEraseUnstartedCanRetainAnUnstartedNonErasingInstall(t *testing.T) {
	install, policy := originalPhysicalErase(t)
	request, err := installation.DecodeRequest(install.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	request.EraseOnRemoval = false
	install.Block.Request, _ = request.Canonical()
	install.Block.RequestDigest, err = reconciliation.RequestDigest(install.Block.BlockDefinition)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := PhysicalEraseUnstarted([]lifecycle.BlockEvidence{install}, nil, install.Object); err != nil || !ok {
		t.Fatalf("retention omitted: %t %v", ok, err)
	}
	if ok, _ := PhysicalEraseUnstarted([]lifecycle.BlockEvidence{install, policy}, nil, install.Object); ok {
		t.Fatal("unexpected destructive policy accepted")
	}
}

// refusedInstall is the original installation of the erase fixture after one
// failed attempt per code, each recording that code.
func refusedInstall(t *testing.T, codes ...string) lifecycle.BlockEvidence {
	t.Helper()
	install, _ := originalPhysicalErase(t)
	install.State, install.Attempts, install.FailureCodes = reconciliation.BlockFailed, len(codes), codes
	return install
}

func TestAnInstallRefusedAsForeignPlansNoErase(t *testing.T) {
	for _, code := range []string{"install.foreign-installation", "install.source-changed", "preboot.hardware-mismatch", "preboot.identity-mismatch",
		"preboot.machine-running", "preboot.tpm-absent", "preboot.firmware-mismatch", "preboot.firmware-not-applied"} {
		t.Run(code, func(t *testing.T) {
			_, execution := eraseDestroyExecution(t)
			install := refusedInstall(t, code, code)
			runner := &fakeRunner{}
			capability := New(runner)
			block := execution.Block
			if !recordsNoAction(capability, block, lifecycle.RemovalRecords{State: reconciliation.BlockFailed, Dependents: []lifecycle.BlockEvidence{install}}) {
				t.Fatal("an installation refused before its installer booted froze an erase")
			}
			removal, err := capability.ShapedRemoval(context.Background(), block, reconciliation.Recorded{Answer: reconciliation.RecordedNoAction})
			if err != nil || !strings.Contains(removal.Description, "never booted its installer") || len(removal.Impacts) != 0 || len(reconciliation.ConsumedBy(removal.Effects)) != 0 || len(removal.Groups) != 0 {
				t.Fatalf("the frozen removal = %+v (%v), want nothing to erase without data-loss", removal, err)
			}
			block.Inverse = &reconciliation.Inverse{Recorded: &reconciliation.Recorded{Answer: reconciliation.RecordedNoAction}}
			execution.Block, execution.OriginalRemovalDependents = block, []lifecycle.BlockEvidence{install}
			result, err := capability.Destroy(context.Background(), execution)
			if err != nil || result.Outcome != reconciliation.OutcomeUnchanged || len(runner.requests) != 0 {
				t.Fatalf("the removal = %+v (%v) after %d runner requests, want nothing erased", result, err, len(runner.requests))
			}
			if observed, err := capability.ObserveRemoval(context.Background(), execution); err != nil || observed.Effect != reconciliation.EffectCompleted || len(runner.requests) != 0 {
				t.Fatalf("the observation = %+v (%v) after %d runner requests", observed, err, len(runner.requests))
			}
		})
	}
}

func TestAnInstallThatBootedInAnEarlierAttemptStillCountsAsStarted(t *testing.T) {
	_, execution := eraseDestroyExecution(t)
	install := refusedInstall(t, "install.no-outcome", "install.foreign-installation")
	runner := &fakeRunner{}
	capability := New(runner).WithIdentities(&pinReader{pinned: true, identity: machineref.HardwareIdentity{UUID: "example-system"}})
	if recordsNoAction(capability, execution.Block, lifecycle.RemovalRecords{State: reconciliation.BlockFailed, Dependents: []lifecycle.BlockEvidence{install}}) {
		t.Fatal("an installation whose earlier attempt may have booted its installer froze no erase")
	}
	execution.OriginalRemovalDependents = []lifecycle.BlockEvidence{install}
	_, err := capability.Destroy(context.Background(), execution)
	if len(runner.requests) != 1 || runner.requests[0].Operation != "destroy" {
		t.Fatalf("the frozen erase made %d runner requests (%v), want the erase run", len(runner.requests), err)
	}
}

func TestAnUncodedFailedInstallStillCountsAsStarted(t *testing.T) {
	_, execution := eraseDestroyExecution(t)
	capability := New(&fakeRunner{})
	unknown := refusedInstall(t, "install.foreign-installation")
	unknown.State = reconciliation.BlockUnknown
	missing := refusedInstall(t, "install.foreign-installation", "install.foreign-installation")
	missing.FailureCodes = missing.FailureCodes[:1]
	for name, install := range map[string]lifecycle.BlockEvidence{
		"no code":                 refusedInstall(t, ""),
		"a registration refusal":  refusedInstall(t, "install.registration-rejected"),
		"an update refusal":       refusedInstall(t, "install.update-refused"),
		"a FIPS refusal":          refusedInstall(t, "install.guest-policy-unmet"),
		"an unanswered target":    refusedInstall(t, "preboot.target-unanswered"),
		"an unknown block":        unknown,
		"an attempt without code": missing,
	} {
		if recordsNoAction(capability, execution.Block, lifecycle.RemovalRecords{Dependents: []lifecycle.BlockEvidence{install}}) {
			t.Fatalf("%s read as an installation that never booted its installer", name)
		}
	}
}

func TestAFrozenEraseOverAnUnbootedInstallRefusesWithTheReplacementExit(t *testing.T) {
	request, execution := eraseDestroyExecution(t)
	machine := request.Source.Identity.Object
	execution.OriginalRemovalDependents = []lifecycle.BlockEvidence{refusedInstall(t, "install.foreign-installation")}
	runner := &fakeRunner{}
	capability := New(runner).WithIdentities(&pinReader{pinned: true, identity: machineref.HardwareIdentity{UUID: "example-system"}})
	if !capability.Contract().DecidedAtRun {
		t.Fatal("a frozen erase whose records now prove nothing to erase is refused by the engine before the capability names its exit")
	}
	result, err := capability.Destroy(context.Background(), execution)
	found := diagnostics.Of(err)
	if len(found) != 1 || found[0].Code != "erase.install-unbooted" || result.Outcome != reconciliation.OutcomeFailed || len(runner.requests) != 0 {
		t.Fatalf("the frozen erase = %+v, %+v after %d runner requests, want erase.install-unbooted before any effect", result, found, len(runner.requests))
	}
	text := found[0].Message + " " + found[0].Remediation
	for _, part := range []string{"Machine/" + machine, "never booted its installer", "bootwright destroy --context lab again", "erases nothing"} {
		if !strings.Contains(text, part) {
			t.Fatalf("the refusal = %q, want %q", text, part)
		}
	}
	runner.result = lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{"version":"physical-erase-v1","request":"` + execution.Block.RequestDigest + `","prepared":true,"removed":true,"retained":true}`)}
	if observed, err := capability.ObserveRemoval(context.Background(), execution); err != nil || len(runner.requests) != 1 || runner.requests[0].Operation != "observe" {
		t.Fatalf("the observation of a frozen erase = %+v (%v), want the erase observed as frozen", observed, err)
	}
	execution.Block.Relaxation = lifecycle.EraseRetain
	if result, err := capability.Destroy(context.Background(), execution); err != nil || result.Outcome != reconciliation.OutcomeChanged || len(runner.requests) != 2 {
		t.Fatalf("a frozen erase waived to retain = %+v (%v), want its custody withdrawn", result, err)
	}
}

func TestAnEraseAnEarlierRemovalAttemptedIsStillPlannedAndRun(t *testing.T) {
	_, execution := eraseDestroyExecution(t)
	install := refusedInstall(t, "install.foreign-installation")
	capability := New(&fakeRunner{})
	refused := func(code string) lifecycle.RemovalAttempt { return lifecycle.RemovalAttempt{Code: code} }
	for name, test := range map[string]struct {
		attempts []lifecycle.RemovalAttempt
		nothing  bool
	}{
		"no earlier attempt":                         {nil, true},
		"only the refusal of an unbooted one":        {[]lifecycle.RemovalAttempt{refused("erase.install-unbooted")}, true},
		"a running machine the erase never booted":   {[]lifecycle.RemovalAttempt{refused("erase.machine-running"), refused("erase.image-build-failed")}, true},
		"an attempt that may have written":           {[]lifecycle.RemovalAttempt{refused("erase.install-unbooted"), refused("")}, false},
		"a refused erase run":                        {[]lifecycle.RemovalAttempt{refused("erase.controller-deadline")}, false},
		"a target proof after the recorded receipt":  {[]lifecycle.RemovalAttempt{{Code: "erase.target-mismatch", Prepared: true}}, false},
		"an unanswered controller after the receipt": {[]lifecycle.RemovalAttempt{{Code: "erase.controller-unanswered", Prepared: true}}, false},
	} {
		records := lifecycle.RemovalRecords{State: reconciliation.BlockFailed, Dependents: []lifecycle.BlockEvidence{install}, RemovalAttempts: test.attempts}
		if got := recordsNoAction(capability, execution.Block, records); got != test.nothing {
			t.Fatalf("%s: nothing to erase = %t, want %t", name, got, test.nothing)
		}
	}
	runner := &fakeRunner{}
	capability = New(runner).WithIdentities(&pinReader{pinned: true, identity: machineref.HardwareIdentity{UUID: "example-system"}})
	execution.OriginalRemovalDependents, execution.EarlierRemovalAttempts = []lifecycle.BlockEvidence{install}, []lifecycle.RemovalAttempt{refused("")}
	_, err := capability.Destroy(context.Background(), execution)
	if len(runner.requests) != 1 || runner.requests[0].Operation != "destroy" {
		t.Fatalf("the erase a replaced removal attempted made %d runner requests (%v), want it run again", len(runner.requests), diagnostics.Of(err))
	}
	for _, earlier := range [][]lifecycle.RemovalAttempt{{refused("erase.install-unbooted")}, {refused("erase.machine-running")}} {
		execution.EarlierRemovalAttempts = earlier
		if _, err := capability.Destroy(context.Background(), execution); len(diagnostics.Of(err)) == 0 || diagnostics.Of(err)[0].Code != "erase.install-unbooted" || len(runner.requests) != 1 {
			t.Fatalf("an erase only ever refused before it booted (%v) = %v after %d runner requests", earlier, diagnostics.Of(err), len(runner.requests))
		}
	}
}

func TestEveryRefusalBeforeEraseIsAnEraseStopRaisedBeforeItsWorkerBoots(t *testing.T) {
	codes := map[string]bool{}
	for _, stop := range Stops() {
		codes[stop.Code] = true
	}
	for _, code := range refusedBeforeErase {
		if !codes[code] {
			t.Fatalf("%s is no physical erase stop", code)
		}
	}
	for _, code := range []string{"erase.controller-refused", "erase.controller-deadline", "erase.poweroff-unproved", "erase.worker-failed", "erase.worker-unreachable",
		"erase.foreign-worker", "erase.receipt-timeout", "erase.custody-mismatch", "erase.receipt-incomplete", "erase.evidence-mismatch", ""} {
		if RefusedBeforeErase(code) {
			t.Fatalf("%q reads as a refusal before the erase worker booted", code)
		}
	}
}
