package diskdiscovery

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

const unresolvedMachine = "node-one"

func unresolvedBlock(t *testing.T, agent bool) reconciliation.Block {
	t.Helper()
	request := DiscoveryRequest{BootMedia: installation.Media{SHA256: strings.Repeat("b", 64)}, Identity: installation.Identity{Context: testContext, Object: unresolvedMachine, Block: DiscoveryBlockID(unresolvedMachine)},
		MachinePort: substrate.MachinePort{UserVariable: "user", PasswordVariable: "password"}, Inventory: InventoryBoot, Version: DiscoveryVersion, Interfaces: []installation.Interface{{MACAddress: "52:54:00:9a:1b:01", Name: "eno1"}}}
	if agent {
		request.Agent = &AgentPreflight{Cluster: "edge"}
	}
	wire, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: DiscoveryBlockID(unresolvedMachine), Kind: installation.Kind, Object: unresolvedMachine, Implementation: DiscoveryImplementation, ContentDigest: DiscoveryContentDigest(), Request: wire}, RequestDigest: strings.Repeat("c", 64)}
}

func unresolvedEvidence(t *testing.T, block reconciliation.Block, change func(*DiscoveryEvidence, *diskselection.Report)) json.RawMessage {
	t.Helper()
	binding := diskselection.Binding{Context: testContext, Incarnation: "example-incarnation", Machine: unresolvedMachine, Operation: "op-" + strings.Repeat("a", 32), Attempt: "attempt-000001",
		Nonce: strings.Repeat("a", 64), RequestDigest: block.RequestDigest, MediaSHA256: strings.Repeat("b", 64), ToolDigest: DiscoveryContentDigest(),
		UUID: "11111111-2222-3333-4444-555555555555", MACs: []string{"52:54:00:9a:1b:01"}}
	report := diskselection.Report{Version: diskselection.Version, Source: diskselection.SourceLinux, Binding: binding, Disks: []diskselection.Disk{inventoryDisk("EXAMPLE-OS", "0x5000000000000001", 1<<30)}}
	evidence := DiscoveryEvidence{Version: DiscoveryVersion, Request: block.RequestDigest, Completed: true, Cleaned: true, BootStartedAt: 100}
	if change != nil {
		change(&evidence, &report)
	}
	if len(evidence.Report) == 0 {
		wire, err := report.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		evidence.Report = wire
	}
	wire, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestDiscoveryExplainsEachEvidenceItsObservationRefuses(t *testing.T) {
	block, agent := unresolvedBlock(t, false), unresolvedBlock(t, true)
	subject := "the disk inventory on Machine " + unresolvedMachine
	for _, tc := range []struct {
		name     string
		block    reconciliation.Block
		evidence json.RawMessage
		cause    lifecycle.UnknownKind
		explains bool
	}{
		{name: "nothing answered", block: block, cause: lifecycle.UnknownUnanswered, explains: true},
		{name: "malformed", block: block, evidence: json.RawMessage(`{`), cause: lifecycle.UnknownUndecodable, explains: true},
		{name: "unreadable report", block: block, cause: lifecycle.UnknownUndecodable, explains: true,
			evidence: unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Report = json.RawMessage(`{"version":"x"}`) })},
		{name: "another contract", block: block, cause: lifecycle.UnknownForeign, explains: true,
			evidence: unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Version = "os-disk-discovery-foreign" })},
		{name: "another request", block: block, cause: lifecycle.UnknownForeign, explains: true,
			evidence: unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Request = strings.Repeat("d", 64) })},
		{name: "another machine", block: block, cause: lifecycle.UnknownForeign, explains: true,
			evidence: unresolvedEvidence(t, block, func(_ *DiscoveryEvidence, r *diskselection.Report) { r.Binding.Machine = "node-two" })},
		{name: "another media", block: block, cause: lifecycle.UnknownForeign, explains: true,
			evidence: unresolvedEvidence(t, block, func(_ *DiscoveryEvidence, r *diskselection.Report) { r.Binding.MediaSHA256 = strings.Repeat("e", 64) })},
		{name: "completed without cleanup", block: block, cause: lifecycle.UnknownContradictory, explains: true,
			evidence: unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Cleaned = false })},
		{name: "completed without a report", block: block, cause: lifecycle.UnknownContradictory, explains: true,
			evidence: json.RawMessage(`{"cleaned":true,"completed":true,"request":"` + block.RequestDigest + `","version":"` + DiscoveryVersion + `"}`)},
		{name: "agent without a boot", block: agent, cause: lifecycle.UnknownContradictory, explains: true,
			evidence: unresolvedEvidence(t, agent, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.BootStartedAt = 0 })},
		{name: "agent report from the BMC", block: agent, cause: lifecycle.UnknownContradictory, explains: true,
			evidence: unresolvedEvidence(t, agent, func(_ *DiscoveryEvidence, r *diskselection.Report) { r.Source = diskselection.SourceBMC })},
		{name: "proved", block: block, evidence: unresolvedEvidence(t, block, nil)},
		{name: "unfinished", block: block, evidence: unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Completed, e.Cleaned = false, false })},
		{name: "undecodable request", block: reconciliation.Block{}, evidence: json.RawMessage(`{}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
				got, explains := (Capability{}).Unresolved(verb, tc.block, tc.evidence, nil)
				if explains != tc.explains || got.Cause != tc.cause {
					t.Fatalf("%s: %+v explains=%v, want %s explains=%v", verb, got, explains, tc.cause, tc.explains)
				}
				want := subject
				if tc.block.Object != "" && strings.Contains(tc.name, "agent") {
					want = "the Linux root proof on Machine " + unresolvedMachine
				}
				if explains && (got.Subject != want || got.Reason == "" || got.Remedy == "" || !strings.Contains(got.Reason, want)) {
					t.Fatalf("%s: unexplained subject or reason: %+v", verb, got)
				}
			}
		})
	}
	reasons := map[string]bool{}
	for _, evidence := range []json.RawMessage{nil, json.RawMessage(`{`),
		unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Version = "os-disk-discovery-foreign" }),
		unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Cleaned = false })} {
		got, _ := (Capability{}).Unresolved(reconciliation.Apply, block, evidence, nil)
		reasons[got.Reason] = true
	}
	if len(reasons) != 4 {
		t.Fatalf("reasons collapse: %v", reasons)
	}
}

type refusedRunner struct{ evidence json.RawMessage }

func (r refusedRunner) Run(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error) {
	return lifecycle.RunResult{Outcome: "unchanged", Evidence: r.evidence}, nil
}

func TestDiscoveryObservationsHandRefusedEvidenceToTheEngine(t *testing.T) {
	block := unresolvedBlock(t, false)
	op := "op-" + strings.Repeat("a", 32)
	for _, tc := range []struct {
		name     string
		evidence json.RawMessage
		cause    bool
	}{
		{name: "another contract", evidence: unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Version = "os-disk-discovery-foreign" })},
		{name: "malformed", evidence: json.RawMessage(`{`), cause: true},
		{name: "completed without cleanup", evidence: unresolvedEvidence(t, block, func(e *DiscoveryEvidence, _ *diskselection.Report) { e.Cleaned = false })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := New(refusedRunner{evidence: tc.evidence}).WithIdentities(volumePins{machine.HardwareIdentity{UUID: "11111111-2222-3333-4444-555555555555"}})
			prepared := diskselection.Binding{Context: testContext, Incarnation: "example-incarnation", Machine: unresolvedMachine, Operation: op, Attempt: "attempt-000001", Nonce: strings.Repeat("a", 64),
				RequestDigest: block.RequestDigest, MediaSHA256: strings.Repeat("b", 64), ToolDigest: DiscoveryContentDigest(), UUID: "11111111-2222-3333-4444-555555555555", MACs: []string{"52:54:00:9a:1b:01"}}
			raw, err := json.Marshal(prepared)
			if err != nil {
				t.Fatal(err)
			}
			execution := lifecycle.Execution{Context: testContext, Incarnation: "example-incarnation", Operation: op, ApplyOperation: op, Attempt: 1, Block: block,
				ApplyPreparations: []json.RawMessage{raw}}
			for name, observe := range map[string]func(context.Context, lifecycle.Execution) (lifecycle.Observation, error){"Observe": owner.Observe, "ObserveRemoval": owner.ObserveRemoval} {
				got, err := observe(context.Background(), execution)
				if err != nil || got.Effect != reconciliation.EffectUnknown || string(got.Evidence) != string(tc.evidence) || (got.Unknown != nil) != tc.cause {
					t.Fatalf("%s: %+v %v %v", name, got, err, diagnostics.Of(err))
				}
			}
		})
	}
}

type countingRunner struct {
	refusedRunner
	runs *int
}

func (r countingRunner) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	*r.runs++
	return r.refusedRunner.Run(ctx, request)
}

// Evidence the observation refuses never proves the removal done: a destroy
// handed a completed report bound to another Machine, media, tool or MAC set
// runs the cleanup, and its removal observation reads the target again.
func TestRefusedPreviousEvidenceProvesNoRemoval(t *testing.T) {
	block := unresolvedBlock(t, false)
	op := "op-" + strings.Repeat("a", 32)
	prepared := diskselection.Binding{Context: testContext, Incarnation: "example-incarnation", Machine: unresolvedMachine, Operation: op, Attempt: "attempt-000001", Nonce: strings.Repeat("a", 64),
		RequestDigest: block.RequestDigest, MediaSHA256: strings.Repeat("b", 64), ToolDigest: DiscoveryContentDigest(), UUID: "11111111-2222-3333-4444-555555555555", MACs: []string{"52:54:00:9a:1b:01"}}
	raw, err := json.Marshal(prepared)
	if err != nil {
		t.Fatal(err)
	}
	for name, refused := range map[string]json.RawMessage{
		"another machine": unresolvedEvidence(t, block, func(_ *DiscoveryEvidence, r *diskselection.Report) { r.Binding.Machine = "node-two" }),
		"another media":   unresolvedEvidence(t, block, func(_ *DiscoveryEvidence, r *diskselection.Report) { r.Binding.MediaSHA256 = strings.Repeat("e", 64) }),
		"another tool":    unresolvedEvidence(t, block, func(_ *DiscoveryEvidence, r *diskselection.Report) { r.Binding.ToolDigest = strings.Repeat("f", 64) }),
		"another MAC set": unresolvedEvidence(t, block, func(_ *DiscoveryEvidence, r *diskselection.Report) { r.Binding.MACs = []string{"52:54:00:9a:1b:02"} }),
	} {
		t.Run(name, func(t *testing.T) {
			if completedDiscovery(block, refused) {
				t.Fatal("refused evidence reads as a completed discovery")
			}
			runs := 0
			owner := New(countingRunner{refusedRunner{evidence: refused}, &runs}).WithIdentities(volumePins{machine.HardwareIdentity{UUID: "11111111-2222-3333-4444-555555555555"}})
			execution := lifecycle.Execution{Context: testContext, Incarnation: "example-incarnation", Operation: op, ApplyOperation: op, Attempt: 1, Block: block,
				ApplyPreparations: []json.RawMessage{raw}, PreviousEvidence: refused}
			observed, err := owner.ObserveRemoval(context.Background(), execution)
			if err != nil || observed.Effect != reconciliation.EffectUnknown || runs != 1 {
				t.Fatalf("the removal observation = %+v (%v) after %d runs", observed, err, runs)
			}
			if _, err := owner.Destroy(context.Background(), execution); runs != 2 {
				t.Fatalf("the destroy ran no cleanup (%v)", err)
			}
		})
	}
	if !completedDiscovery(block, unresolvedEvidence(t, block, nil)) {
		t.Fatal("this block's own completed discovery no longer proves itself")
	}
}
