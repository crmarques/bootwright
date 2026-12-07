package instance

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type verbEvidence struct {
	verb     reconciliation.Verb
	evidence json.RawMessage
}

func TestTheAddonInstanceValidatesItsOwnEvidence(t *testing.T) {
	request := fixtureRequest(t)
	execution := fixtureExecution(t, request)
	block := execution.Block
	base := fixtureEvidence(t, request, block.RequestDigest)
	runner := &scriptedRunner{}
	capability := New(runner, fixtureRegistry(t), nil)
	written := map[string]verbEvidence{}
	runner.result.Outcome, runner.result.Evidence = "changed", encoded(t, base)
	applied, err := capability.Apply(context.Background(), execution)
	if err != nil || !applied.Outcome.Settled() {
		t.Fatalf("%+v %v", applied, err)
	}
	written["apply"] = verbEvidence{reconciliation.Apply, applied.Evidence}
	for name, change := range map[string]func(*Evidence){
		"observed completed": func(*Evidence) {},
		"observed partial":   func(e *Evidence) { e.Checks[0].Satisfied, e.Postcondition = false, false },
		"observed absent": func(e *Evidence) {
			e.Receipts = nil
			for i := range e.Observations {
				e.Observations[i].Ownership, e.Observations[i].Equal = co.Absent, false
			}
			e.OLM[0].InstalledCSV, e.Postcondition = "", false
		},
	} {
		e := fixtureEvidence(t, request, block.RequestDigest)
		change(&e)
		runner.result.Outcome, runner.result.Evidence = "unchanged", encoded(t, e)
		observed, err := capability.Observe(context.Background(), execution)
		if err != nil || observed.Effect == reconciliation.EffectUnknown {
			t.Fatalf("%s: %+v %v", name, observed, err)
		}
		written[name] = verbEvidence{reconciliation.Apply, observed.Evidence}
	}
	destroyed, err := capability.Destroy(context.Background(), execution)
	if err != nil || !destroyed.Outcome.Settled() {
		t.Fatalf("%+v %v", destroyed, err)
	}
	removed, err := capability.ObserveRemoval(context.Background(), execution)
	if err != nil || removed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("%+v %v", removed, err)
	}
	written["destroy"] = verbEvidence{reconciliation.Destroy, destroyed.Evidence}
	written["observed removal"] = verbEvidence{reconciliation.Destroy, removed.Evidence}
	for name, test := range written {
		if err := capability.ValidateEvidence(block, test.verb, test.evidence); err != nil {
			t.Fatalf("%s evidence refused: %v", name, err)
		}
	}
	unknown := strings.Replace(string(applied.Evidence), "{", `{"extra":true,`, 1)
	otherVersion := base
	otherVersion.Version = "other"
	otherRequest := base
	otherRequest.Request = strings.Repeat("b", 64)
	retiredApply := base
	retiredApply.Retired = true
	for name, test := range map[string]verbEvidence{
		"undecodable":                   {reconciliation.Apply, json.RawMessage("[")},
		"unknown member":                {reconciliation.Apply, json.RawMessage(unknown)},
		"another request":               {reconciliation.Apply, encoded(t, otherRequest)},
		"another version":               {reconciliation.Apply, encoded(t, otherVersion)},
		"retired under apply":           {reconciliation.Apply, encoded(t, retiredApply)},
		"apply evidence under destroy":  {reconciliation.Destroy, applied.Evidence},
		"nil under apply":               {reconciliation.Apply, nil},
		"nil under destroy":             {reconciliation.Destroy, nil},
		"retirement of another request": {reconciliation.Destroy, mustRetire(t, strings.Repeat("b", 64))},
	} {
		if err := capability.ValidateEvidence(block, test.verb, test.evidence); err == nil {
			t.Fatalf("%s evidence was accepted", name)
		}
	}
}

func TestOwnedClusterObjectsProjectsOnlyProvedCompletion(t *testing.T) {
	request := fixtureRequest(t)
	block := fixtureBlock(t, request)
	capability := Capability{}
	base := fixtureEvidence(t, request, block.RequestDigest)
	objects := capability.OwnedClusterObjects(block, encoded(t, base))
	if len(objects) != len(base.Receipts) {
		t.Fatalf("the projection returned %d identities for %d receipts", len(objects), len(base.Receipts))
	}
	for _, expected := range []lifecycle.AddonClusterObject{
		{Kind: "Namespace", Name: "fixture-operator", UID: "uid-fixture-operator"},
		{Group: "example.test", Kind: "Fixture", Namespace: "fixture-operator", Name: "fixture", UID: "uid-fixture"},
	} {
		if !slices.Contains(objects, expected) {
			t.Fatalf("missing %+v in %+v", expected, objects)
		}
	}
	for _, test := range []struct {
		name   string
		change func(*Evidence)
	}{
		{"foreign observation", func(e *Evidence) { e.Observations[0].Ownership = co.Foreign }},
		{"noncompletion", func(e *Evidence) { e.Postcondition = false }},
		{"retirement", func(e *Evidence) { e.Retired = true }},
		{"other request", func(e *Evidence) { e.Request = strings.Repeat("b", 64) }},
		{"changed receipt", func(e *Evidence) { e.Receipts[0].DesiredDigest = strings.Repeat("e", 64) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := fixtureEvidence(t, request, block.RequestDigest)
			test.change(&e)
			if objects := capability.OwnedClusterObjects(block, encoded(t, e)); len(objects) != 0 {
				t.Fatalf("unproved completion projects %+v", objects)
			}
		})
	}
	block.Request = json.RawMessage(`{}`)
	if objects := capability.OwnedClusterObjects(block, encoded(t, base)); len(objects) != 0 {
		t.Fatalf("an unreadable frozen request projects %+v", objects)
	}
}

func mustRetire(t *testing.T, digest string) json.RawMessage {
	t.Helper()
	data, err := retirement(digest)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
