package hostfirewall

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func sshBlock(t *testing.T, block reconciliation.Block) reconciliation.Block {
	t.Helper()
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		t.Fatal(err)
	}
	request.SSHSources = []string{"192.0.2.0/24"}
	block.Request, err = request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return block
}

func TestTheFirewallExplainsEachEvidenceItsObservationReadsUnknown(t *testing.T) {
	block := firewallBlock(t)
	ssh := sshBlock(t, block)
	with := func(state string, change func(*FirewallEvidence)) json.RawMessage {
		evidence := firewallServiceEvidence(t, block, state)
		if change != nil {
			change(&evidence)
		}
		return mustJSON(t, evidence)
	}
	subject := "the host firewall on Machine " + firewallMachine
	for _, tc := range []struct {
		name     string
		block    reconciliation.Block
		evidence json.RawMessage
		cause    lifecycle.UnknownKind
		explains bool
	}{
		{name: "nothing answered", block: block, cause: lifecycle.UnknownUnanswered, explains: true},
		{name: "malformed", block: block, evidence: json.RawMessage(`{`), cause: lifecycle.UnknownUndecodable, explains: true},
		{name: "another request", block: block, cause: lifecycle.UnknownForeign, explains: true, evidence: with("complete", func(e *FirewallEvidence) { e.Request = strings.Repeat("9", 64) })},
		{name: "another version", block: block, cause: lifecycle.UnknownForeign, explains: true, evidence: with("complete", func(e *FirewallEvidence) { e.Version = "foreign" })},
		{name: "a retirement receipt", block: block, cause: lifecycle.UnknownContradictory, explains: true, evidence: with("absent", func(e *FirewallEvidence) { e.Retired = true })},
		{name: "not ready", block: block, cause: lifecycle.UnknownUnanswered, explains: true, evidence: with("complete", func(e *FirewallEvidence) { e.Ready = false })},
		{name: "services not answered", block: block, cause: lifecycle.UnknownUnanswered, explains: true, evidence: with("complete", func(e *FirewallEvidence) { e.Services = nil })},
		{name: "a foreign service", block: block, cause: lifecycle.UnknownForeign, explains: true, evidence: with("foreign", nil)},
		{name: "orphaned memberships", block: block, cause: lifecycle.UnknownContradictory, explains: true, evidence: with("orphaned", nil)},
		{name: "an unknown service state", block: block, cause: lifecycle.UnknownContradictory, explains: true, evidence: with("complete", func(e *FirewallEvidence) { e.Services[0].State = "mystery" })},
		{name: "a foreign ssh policy", block: ssh, cause: lifecycle.UnknownForeign, explains: true, evidence: with("complete", func(e *FirewallEvidence) { e.SSHPolicy = "foreign" })},
		{name: "no ssh policy", block: ssh, cause: lifecycle.UnknownUnanswered, explains: true, evidence: with("complete", nil)},
		{name: "an ssh policy nothing froze", block: block, cause: lifecycle.UnknownContradictory, explains: true, evidence: with("complete", func(e *FirewallEvidence) { e.SSHPolicy = "ready" })},
		{name: "complete", block: block, evidence: with("complete", nil)},
		{name: "absent", block: block, evidence: with("absent", nil)},
		{name: "written", block: block, evidence: with("written", nil)},
		{name: "undecodable request", block: reconciliation.Block{}, evidence: json.RawMessage(`{}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
				got, explains := (Capability{}).Unresolved(verb, tc.block, tc.evidence, nil)
				if tc.name == "not ready" && verb == reconciliation.Destroy {
					if explains {
						t.Fatalf("a removal explained readiness: %+v", got)
					}
					continue
				}
				if explains != tc.explains || got.Cause != tc.cause {
					t.Fatalf("%s: %+v explains=%v, want %s explains=%v", verb, got, explains, tc.cause, tc.explains)
				}
				if explains && (got.Subject != subject || !strings.Contains(got.Reason, subject) || got.Remedy == "") {
					t.Fatalf("%s: %+v", verb, got)
				}
			}
		})
	}
	reasons := map[string]bool{}
	for _, evidence := range []json.RawMessage{nil, json.RawMessage(`{`), with("foreign", nil), with("orphaned", nil), with("complete", func(e *FirewallEvidence) { e.Services = nil })} {
		got, _ := (Capability{}).Unresolved(reconciliation.Apply, block, evidence, nil)
		reasons[got.Reason] = true
	}
	if len(reasons) != 5 {
		t.Fatalf("reasons collapse: %v", reasons)
	}
}

func TestAFirewallObservationHandsUndecodableEvidenceToTheEngine(t *testing.T) {
	block := firewallBlock(t)
	for name, evidence := range map[string]json.RawMessage{"malformed": json.RawMessage(`{`), "another request": mustJSON(t, FirewallEvidence{Request: strings.Repeat("9", 64), Version: FirewallEvidenceVersion})} {
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: evidence}}
		observation, err := New(runner).Observe(context.Background(), firewallExecution(t, block))
		if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(evidence) || (observation.Unknown != nil) != (name == "malformed") {
			t.Errorf("%s: %+v %v", name, observation, err)
		}
	}
}
