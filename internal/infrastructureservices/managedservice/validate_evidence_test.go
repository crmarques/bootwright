package managedservice

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheServiceValidatesItsOwnEvidence(t *testing.T) {
	catalog := catalogOf(controller(), service(api.Proxy, "lab-proxy"))
	plan, err := NewCapability(testDefinition(), nil).Plan(context.Background(), lifecycle.PlanInput{
		Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: testContext, OwnershipID: testOwner},
		State: compilation.NewState(catalog, catalog, nil), Controller: "controller",
	})
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := reconciliation.NewPlan(reconciliation.Apply, plan.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	call := lifecycle.Execution{ApplyOperation: testCreator, Operation: "op-1", Attempt: 1, Block: frozen.Blocks[0]}
	request, err := DecodeRequest(call.Block.Request, testDefinition().Version)
	if err != nil {
		t.Fatal(err)
	}
	digest := call.Block.RequestDigest
	present := encode(t, Evidence{
		Answers:   []Answer{{Address: adapterprotocol.NewAddressText("192.0.2.1"), Answer: adapterprotocol.NewValueText("HTTP/1.1 400 Bad Request"), Port: request.Port}},
		Container: adapterprotocol.NewImageText(request.Image), ContentRoot: true, Postcondition: true, Request: adapterprotocol.Digest(digest), StartedAfterFiles: true, Unit: "active",
	})
	absent := encode(t, Evidence{Absent: true, Answers: []Answer{}, Postcondition: true, Request: adapterprotocol.Digest(digest)})
	runner := func(evidence []byte) *scriptedRunner {
		return &scriptedRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: evidence}}
	}
	applied, err := NewCapability(testDefinition(), runner(present)).Apply(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := NewCapability(testDefinition(), runner(present)).Observe(context.Background(), call)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v (%v)", observed, err)
	}
	destroyed, err := NewCapability(testDefinition(), runner(absent)).Destroy(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := NewCapability(testDefinition(), runner(absent)).ObserveRemoval(context.Background(), call)
	if err != nil || removed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("removal observation = %+v (%v)", removed, err)
	}
	claim := encode(t, Evidence{ClaimHeld: true, Answers: []Answer{}, Request: adapterprotocol.Digest(digest)})
	claimOnly := NewCapability(testDefinition(), runner(claim))
	for name, observe := range map[string]func(context.Context, lifecycle.Execution) (lifecycle.Observation, error){
		"apply": claimOnly.Observe, "destroy": claimOnly.ObserveRemoval,
	} {
		if result, err := observe(context.Background(), call); err != nil || result.Effect != reconciliation.EffectPartial {
			t.Errorf("a claim-only %s observed %+v (%v), want partial", name, result, err)
		}
	}
	capability := NewCapability(testDefinition(), nil)
	for name, written := range map[string]struct {
		verb     reconciliation.Verb
		evidence json.RawMessage
	}{
		"an apply":              {reconciliation.Apply, applied.Evidence},
		"an observation":        {reconciliation.Apply, observed.Evidence},
		"a destroy":             {reconciliation.Destroy, destroyed.Evidence},
		"a removal observation": {reconciliation.Destroy, removed.Evidence},
	} {
		t.Run(name, func(t *testing.T) {
			if err := capability.ValidateEvidence(call.Block, written.verb, written.evidence); err != nil {
				t.Fatalf("the service refused evidence it writes: %v", err)
			}
		})
	}
	other := call.Block
	other.RequestDigest = strings.Repeat("e", 64)
	stopped := strings.Replace(string(present), `"unit":"active"`, `"unit":"failed"`, 1)
	for name, refused := range map[string]struct {
		block    reconciliation.Block
		verb     reconciliation.Verb
		evidence json.RawMessage
	}{
		"undecodable":             {call.Block, reconciliation.Apply, json.RawMessage(`[`)},
		"an unknown member":       {call.Block, reconciliation.Apply, json.RawMessage(strings.Replace(string(present), "{", `{"extra":true,`, 1))},
		"another request":         {other, reconciliation.Apply, present},
		"another removal request": {other, reconciliation.Destroy, absent},
		"another unit state":      {call.Block, reconciliation.Apply, json.RawMessage(stopped)},
		"an absence applied":      {call.Block, reconciliation.Apply, absent},
		"a presence removed":      {call.Block, reconciliation.Destroy, present},
		"no apply evidence":       {call.Block, reconciliation.Apply, nil},
		"no destroy evidence":     {call.Block, reconciliation.Destroy, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if err := capability.ValidateEvidence(refused.block, refused.verb, refused.evidence); err == nil {
				t.Fatal("evidence the service never writes was accepted")
			}
		})
	}
}
