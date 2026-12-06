package networking

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/addons"
	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type verbEvidence struct {
	verb     reconciliation.Verb
	evidence json.RawMessage
}

func completedNetworkEvidence(t *testing.T, program co.Program, digest string) driver.Evidence {
	t.Helper()
	e := driver.Evidence{Version: EvidenceVersion, Request: digest, Postcondition: true, Evidence: co.Evidence{Receipts: []co.Receipt{}, Observations: []co.ObjectObservation{}, Checks: []co.CheckResult{}, OLM: []co.OLMFacts{}, Dependents: []co.DependentFacts{}}}
	checks := len(program.Checks)
	for _, step := range program.Steps {
		checks += len(step.Wait)
		if step.Create != nil {
			e.Receipts = append(e.Receipts, co.Receipt{Ref: step.Create.Ref, UID: "uid-" + step.Create.Name, DesiredDigest: step.Create.DesiredDigest, Disposition: "created", Basis: co.Created})
			e.Observations = append(e.Observations, co.ObjectObservation{Ref: step.Create.Ref, Ownership: co.Own, Equal: true})
		}
	}
	for index := range checks {
		e.Checks = append(e.Checks, co.CheckResult{Index: index, Satisfied: true})
	}
	return e
}

func canonical(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := co.Canonical(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestTheClusterNetworkValidatesItsOwnEvidence(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	program, err := request.Objects()
	if err != nil {
		t.Fatal(err)
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: BlockID(request.Cluster), Request: data}, RequestDigest: strings.Repeat("a", 64)}
	execution := lifecycle.Execution{Block: block, ApplyOperation: "operation", ApplyRegistered: "2026-01-01T00:00:00Z", LendProduced: func(context.Context, lifecycle.ProducedInput) (secrets.Material, error) {
		return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("private")}), nil
	}, LocateTool: func(context.Context, evidence.InstalledTool) (string, error) { return "/qualified/oc", nil }}
	completed := completedNetworkEvidence(t, program, block.RequestDigest)
	capability := New(networkRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: canonical(t, completed)}}, addons.Registry{})
	applied, err := capability.Apply(context.Background(), execution)
	if err != nil || !applied.Outcome.Settled() {
		t.Fatalf("%+v %v", applied, err)
	}
	observed, err := capability.Observe(context.Background(), execution)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("%+v %v", observed, err)
	}
	partial := completedNetworkEvidence(t, program, block.RequestDigest)
	partial.Postcondition = false
	partialObserved, err := New(networkRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: canonical(t, partial)}}, addons.Registry{}).Observe(context.Background(), execution)
	if err != nil || partialObserved.Effect != reconciliation.EffectPartial {
		t.Fatalf("%+v %v", partialObserved, err)
	}
	destroyed, err := capability.Destroy(context.Background(), execution)
	if err != nil || !destroyed.Outcome.Settled() {
		t.Fatalf("%+v %v", destroyed, err)
	}
	removed, err := capability.ObserveRemoval(context.Background(), execution)
	if err != nil || removed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("%+v %v", removed, err)
	}
	for name, test := range map[string]verbEvidence{
		"apply":            {reconciliation.Apply, applied.Evidence},
		"observed":         {reconciliation.Apply, observed.Evidence},
		"observed partial": {reconciliation.Apply, partialObserved.Evidence},
		"destroy":          {reconciliation.Destroy, destroyed.Evidence},
		"observed removal": {reconciliation.Destroy, removed.Evidence},
	} {
		if err := capability.ValidateEvidence(block, test.verb, test.evidence); err != nil {
			t.Fatalf("%s evidence refused: %v", name, err)
		}
	}
	otherRequest, otherVersion, retired := completed, completed, completed
	otherRequest.Request, otherVersion.Version, retired.Retired = strings.Repeat("b", 64), "other", true
	retirement, err := driver.Retirement(strings.Repeat("b", 64), EvidenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]verbEvidence{
		"undecodable":                   {reconciliation.Apply, json.RawMessage("[")},
		"unknown member":                {reconciliation.Apply, json.RawMessage(strings.Replace(string(applied.Evidence), "{", `{"extra":true,`, 1))},
		"another request":               {reconciliation.Apply, canonical(t, otherRequest)},
		"another version":               {reconciliation.Apply, canonical(t, otherVersion)},
		"retired under apply":           {reconciliation.Apply, canonical(t, retired)},
		"apply evidence under destroy":  {reconciliation.Destroy, applied.Evidence},
		"retirement of another request": {reconciliation.Destroy, retirement},
		"nil under apply":               {reconciliation.Apply, nil},
		"nil under destroy":             {reconciliation.Destroy, nil},
	} {
		if err := capability.ValidateEvidence(block, test.verb, test.evidence); err == nil {
			t.Fatalf("%s evidence was accepted", name)
		}
	}
}
