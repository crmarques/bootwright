package hostfirewall

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type writtenEvidence struct {
	name  string
	block reconciliation.Block
	verb  reconciliation.Verb
	data  json.RawMessage
}

func TestTheFirewallValidatesItsOwnEvidence(t *testing.T) {
	ctx := context.Background()
	block := firewallBlock(t)
	var written []writtenEvidence
	keep := func(name string, block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) {
		written = append(written, writtenEvidence{name, block, verb, slices.Clone(data)})
	}

	applied := firewallServiceEvidence(t, block, "complete")
	applied.Postcondition = true
	result, err := New(&fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mustJSON(t, applied)}}).Apply(ctx, firewallExecution(t, block))
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("apply = %+v, %v", result, diagnostics.Of(err))
	}
	keep("apply", block, reconciliation.Apply, result.Evidence)
	completeObservation := firewallServiceEvidence(t, block, "complete")
	completeObservation.Postcondition = true
	observed, err := New(&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mustJSON(t, completeObservation)}}).Observe(ctx, firewallExecution(t, block))
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("complete observation = %+v, %v", observed, err)
	}
	keep("observe complete", block, reconciliation.Apply, observed.Evidence)

	removing := firewallExecution(t, block)
	removing.PrepareRemoval = func(context.Context, json.RawMessage) error { return nil }
	removed, err := New(&fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: removedEvidence(t, block, "absent")}}).Destroy(ctx, removing)
	if err != nil || removed.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("destroy = %+v, %v", removed, diagnostics.Of(err))
	}
	keep("destroy", block, reconciliation.Destroy, removed.Evidence)
	removing.RemovalPreparations = []json.RawMessage{removed.Evidence}
	receipt, err := New(&fakeRunner{}).Destroy(ctx, removing)
	if err != nil || receipt.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("destroy from a receipt = %+v, %v", receipt, diagnostics.Of(err))
	}
	keep("destroy from a receipt", block, reconciliation.Destroy, receipt.Evidence)
	stored, err := New(&fakeRunner{}).ObserveRemoval(ctx, removing)
	if err != nil || stored.Effect != reconciliation.EffectPartial {
		t.Fatalf("receipt observation = %+v, %v", stored, err)
	}
	keep("receipt observation", block, reconciliation.Destroy, stored.Evidence)
	stopping := firewallExecution(t, block)
	stopping.MachineStopped = func(context.Context, string) (bool, error) { return true, nil }
	stopped, err := New(&fakeRunner{}).ObserveRemoval(ctx, stopping)
	if err != nil || stopped.Effect != reconciliation.EffectPartial {
		t.Fatalf("stopped observation = %+v, %v", stopped, err)
	}

	retiring := firewallExecution(t, block)
	retiring.RetiredWithHosts = true
	retired, err := New(&fakeRunner{}).Destroy(ctx, retiring)
	if err != nil {
		t.Fatalf("retire = %+v, %v", retired, err)
	}
	keep("retire", block, reconciliation.Destroy, retired.Evidence)
	retiredObservation, err := New(&fakeRunner{}).ObserveRemoval(ctx, retiring)
	if err != nil || retiredObservation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("retired observation = %+v, %v", retiredObservation, err)
	}
	keep("retired observation", block, reconciliation.Destroy, retiredObservation.Evidence)

	direct := directFirewallBlock(t, block)
	directExecution := firewallExecution(t, direct)
	directRemoved, err := New(&fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: removedEvidence(t, direct, "absent")}}).Destroy(ctx, directExecution)
	if err != nil || directRemoved.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("direct destroy = %+v, %v", directRemoved, diagnostics.Of(err))
	}
	keep("direct destroy", direct, reconciliation.Destroy, directRemoved.Evidence)
	directObserved, err := New(&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: removedEvidence(t, direct, "absent")}}).ObserveRemoval(ctx, directExecution)
	if err != nil || directObserved.Effect != reconciliation.EffectCompleted {
		t.Fatalf("direct removal observation = %+v, %v", directObserved, err)
	}
	keep("direct removal observation", direct, reconciliation.Destroy, directObserved.Evidence)

	preparation := preparationFirewallBlock(t)
	prepared := FirewallEvidence{Ready: true, Request: preparation.RequestDigest, Version: FirewallEvidenceVersion, Postcondition: true,
		Services: []FirewallServiceEvidence{}, Packages: provedPackages()}
	preparationExecution := lifecycle.Execution{Context: testContext, OwnershipID: preparationOwnership, ApplyOperation: firewallApplyOp, Block: preparation}
	preparedResult, err := New(&fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mustJSON(t, prepared)}}).Apply(ctx, preparationExecution)
	if err != nil {
		t.Fatalf("preparation apply = %+v, %v", preparedResult, diagnostics.Of(err))
	}
	keep("preparation apply", preparation, reconciliation.Apply, preparedResult.Evidence)
	keep("preparation record release", preparation, reconciliation.Destroy, releasedEvidence(t, preparation, "released"))

	for _, record := range written {
		if err := New(nil).ValidateEvidence(record.block, record.verb, record.data); err != nil {
			t.Errorf("%s evidence refused: %v", record.name, diagnostics.Of(err))
		}
	}

	edited := func(base FirewallEvidence, edit func(*FirewallEvidence)) json.RawMessage {
		edit(&base)
		return mustJSON(t, base)
	}
	applyData := result.Evidence
	for _, test := range []writtenEvidence{
		{"undecodable", block, reconciliation.Apply, json.RawMessage("[")},
		{"unknown member", block, reconciliation.Apply, append(json.RawMessage(`{"extra":true,`), applyData[1:]...)},
		{"another request", block, reconciliation.Apply, edited(applied, func(e *FirewallEvidence) { e.Request = strings.Repeat("9", 64) })},
		{"another version", block, reconciliation.Apply, edited(applied, func(e *FirewallEvidence) { e.Version = "other" })},
		{"another service state", block, reconciliation.Apply, edited(applied, func(e *FirewallEvidence) { e.Services[0].State = "kept" })},
		{"another SSH policy", block, reconciliation.Apply, edited(applied, func(e *FirewallEvidence) { e.SSHPolicy = "open" })},
		{"a retirement for apply", block, reconciliation.Apply, retired.Evidence},
		{"a stopped machine for apply", block, reconciliation.Apply, stopped.Evidence},
		{"a stopped machine of another request", block, reconciliation.Destroy, mustJSON(t, stoppedRemoval{firewallMachine, strings.Repeat("9", 64), true})},
		{"a stopped machine of a direct firewall", direct, reconciliation.Destroy, mustJSON(t, stoppedRemoval{firewallMachine, direct.RequestDigest, true})},
		{"no apply evidence", block, reconciliation.Apply, nil},
		{"no removal evidence", block, reconciliation.Destroy, nil},
		{"preparation removal evidence", preparation, reconciliation.Destroy, preparedResult.Evidence},
		{"no preparation release evidence", preparation, reconciliation.Destroy, nil},
	} {
		if got := diagnostics.Of(New(nil).ValidateEvidence(test.block, test.verb, test.data)); len(got) != 1 || got[0].Code != firewallEvidenceMismatch.Code {
			t.Errorf("%s: validation = %+v, want %s", test.name, got, firewallEvidenceMismatch.Code)
		}
	}
}

func directFirewallBlock(t *testing.T, block reconciliation.Block) reconciliation.Block {
	t.Helper()
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		t.Fatal(err)
	}
	request.Direct = true
	request.Address, request.User, request.FleetKeyRef = "", "", ""
	request.Placement = machineref.Placement{Connection: machineref.ConnectionSSH, Machine: request.Identity.Object, Address: "192.0.2.20", Port: 22, User: "root", PrivateKeyRef: "fleet-key", KnownHostsRef: "rhel-known-hosts"}
	if block.Request, err = request.Canonical(); err != nil {
		t.Fatal(err)
	}
	return block
}

func preparationFirewallBlock(t *testing.T) reconciliation.Block {
	t.Helper()
	objects := labCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "controller" {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue("managed"), "firewall", "management"))
		}
	}
	plan := firewallPlan(t, api.NewCatalog(objects), staticPorts())
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %+v", plan.Definitions)
	}
	return reconciliation.Block{BlockDefinition: plan.Definitions[0], RequestDigest: strings.Repeat("1", 64)}
}

func TestTheFirewallValidatorRefusesFormsNoSettledOutcomeWrites(t *testing.T) {
	block := firewallBlock(t)
	direct := directFirewallBlock(t, block)
	sourced := block
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		t.Fatal(err)
	}
	request.SSHSources = []string{"192.0.2.0/24"}
	if sourced.Request, err = request.Canonical(); err != nil {
		t.Fatal(err)
	}
	proved := func(base reconciliation.Block, state string, edit func(*FirewallEvidence)) json.RawMessage {
		evidence := firewallServiceEvidence(t, base, state)
		evidence.Postcondition = true
		if edit != nil {
			edit(&evidence)
		}
		return mustJSON(t, evidence)
	}
	policy := func(value string) func(*FirewallEvidence) {
		return func(e *FirewallEvidence) { e.SSHPolicy = value }
	}
	removed := func(base reconciliation.Block, edit func(*FirewallEvidence)) json.RawMessage {
		evidence := firewallServiceEvidence(t, base, "absent")
		evidence.Absent, evidence.Postcondition = true, true
		if edit != nil {
			edit(&evidence)
		}
		return mustJSON(t, evidence)
	}
	capability := New(nil)
	for _, test := range []writtenEvidence{
		{"an apply with its services absent", block, reconciliation.Apply, proved(block, "absent", nil)},
		{"an apply with its services written but not held", block, reconciliation.Apply, proved(block, "written", nil)},
		{"an apply with a foreign service", block, reconciliation.Apply, proved(block, "foreign", nil)},
		{"an apply that proved no postcondition", block, reconciliation.Apply, proved(block, "complete", func(e *FirewallEvidence) { e.Postcondition = false })},
		{"an apply that is not ready", block, reconciliation.Apply, proved(block, "complete", func(e *FirewallEvidence) { e.Ready = false })},
		{"an apply that reports itself removed", block, reconciliation.Apply, proved(block, "complete", func(e *FirewallEvidence) { e.Absent = true })},
		{"an apply that answers for no service", block, reconciliation.Apply, proved(block, "complete", func(e *FirewallEvidence) { e.Services = []FirewallServiceEvidence{} })},
		{"an apply with an SSH policy it froze none of", block, reconciliation.Apply, proved(block, "complete", policy("ready"))},
		{"an apply with a drifted SSH policy", sourced, reconciliation.Apply, proved(sourced, "complete", policy("drifted"))},
		{"an apply with an absent SSH policy", sourced, reconciliation.Apply, proved(sourced, "complete", policy("absent"))},
		{"an apply with a foreign SSH policy", sourced, reconciliation.Apply, proved(sourced, "complete", policy("foreign"))},
		{"an apply with no SSH policy it froze", sourced, reconciliation.Apply, proved(sourced, "complete", nil)},
		{"a removal that left its services owned", direct, reconciliation.Destroy, proved(direct, "complete", func(e *FirewallEvidence) { e.Absent = true })},
		{"a removal that left a SSH policy ready", sourced, reconciliation.Destroy, removed(sourced, policy("ready"))},
		{"a receipt that never proved its removal", block, reconciliation.Destroy, removed(block, func(e *FirewallEvidence) { e.Postcondition = false })},
		{"a receipt of an apply", block, reconciliation.Destroy, proved(block, "complete", nil)},
		{"a stopped machine of a managed firewall", block, reconciliation.Destroy, mustJSON(t, stoppedRemoval{firewallMachine, block.RequestDigest, true})},
	} {
		if got := diagnostics.Of(capability.ValidateEvidence(test.block, test.verb, test.data)); len(got) != 1 || got[0].Code != firewallEvidenceMismatch.Code {
			t.Errorf("%s: validation = %+v, want %s", test.name, got, firewallEvidenceMismatch.Code)
		}
	}
	for _, test := range []writtenEvidence{
		{"a proved apply", block, reconciliation.Apply, proved(block, "complete", nil)},
		{"a proved apply with its SSH policy", sourced, reconciliation.Apply, proved(sourced, "complete", policy("ready"))},
		{"a removal receipt", block, reconciliation.Destroy, removed(block, nil)},
		{"a removal with its SSH policy absent", sourced, reconciliation.Destroy, removed(sourced, policy("absent"))},
		{"a direct removal observation", direct, reconciliation.Destroy, removed(direct, func(e *FirewallEvidence) { e.Absent, e.Postcondition = false, false })},
	} {
		if err := capability.ValidateEvidence(test.block, test.verb, test.data); err != nil {
			t.Errorf("%s refused: %v", test.name, diagnostics.Of(err))
		}
	}
}
