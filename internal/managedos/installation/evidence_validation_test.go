package installation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type writtenEvidence struct {
	name string
	verb reconciliation.Verb
	data json.RawMessage
}

func TestTheInstallationValidatesItsOwnEvidence(t *testing.T) {
	ctx := context.Background()
	call, request := execution(t, fixtureDigest)
	marker, _ := MarkerFor(request, fixtureDigest)
	other, _ := MarkerFor(request, "another")
	encoded := func(evidence Evidence) json.RawMessage { return encode(t, evidence) }
	answering := func(outcome reconciliation.Outcome, evidence json.RawMessage) Capability {
		return New(&fakeRunner{result: lifecycle.RunResult{Outcome: outcome, Evidence: evidence}})
	}
	var written []writtenEvidence

	applied, err := answering(reconciliation.OutcomeChanged, completeEvidence(request, fixtureDigest, string(marker))).Apply(ctx, call)
	if err != nil {
		t.Fatalf("apply = %+v, %v", applied, diagnostics.Of(err))
	}
	written = append(written, writtenEvidence{"apply", reconciliation.Apply, applied.Evidence})
	for name, test := range map[string]struct {
		evidence json.RawMessage
		want     reconciliation.EffectState
	}{
		"complete": {completeEvidence(request, fixtureDigest, string(marker)), reconciliation.EffectCompleted},
		"fresh":    {encoded(Evidence{Power: "Off", Request: fixtureDigest}), reconciliation.EffectNoEffect},
		"partial":  {mutate(request, fixtureDigest, string(marker), func(e *Evidence) { e.Postcondition = false }), reconciliation.EffectPartial},
	} {
		observation, err := answering(reconciliation.OutcomeUnchanged, test.evidence).Observe(ctx, call)
		if err != nil || observation.Effect != test.want {
			t.Fatalf("%s observation = %+v, %v", name, observation, err)
		}
		written = append(written, writtenEvidence{"observe " + name, reconciliation.Apply, observation.Evidence})
	}

	removed, err := answering(reconciliation.OutcomeChanged, encoded(Evidence{Absent: true, Postcondition: true, Request: fixtureDigest})).Destroy(ctx, call)
	if err != nil {
		t.Fatalf("destroy = %+v, %v", removed, diagnostics.Of(err))
	}
	written = append(written, writtenEvidence{"destroy", reconciliation.Destroy, removed.Evidence})
	for name, test := range map[string]struct {
		evidence json.RawMessage
		want     reconciliation.EffectState
	}{
		"absent":               {encoded(Evidence{Absent: true, Postcondition: true, Request: fixtureDigest}), reconciliation.EffectCompleted},
		"another installation": {encoded(Evidence{Marker: NewGuestText(string(other)), Power: "On", Request: fixtureDigest}), reconciliation.EffectCompleted},
		"complete":             {completeEvidence(request, fixtureDigest, string(marker)), reconciliation.EffectNoEffect},
		"work area left":       {encoded(Evidence{Power: "Off", Request: fixtureDigest, Work: true}), reconciliation.EffectPartial},
	} {
		observation, err := answering(reconciliation.OutcomeUnchanged, test.evidence).ObserveRemoval(ctx, call)
		if err != nil || observation.Effect != test.want {
			t.Fatalf("%s removal observation = %+v, %v", name, observation, err)
		}
		written = append(written, writtenEvidence{"removal observation " + name, reconciliation.Destroy, observation.Evidence})
	}

	for _, record := range written {
		if err := New(nil).ValidateEvidence(call.Block, record.verb, record.data); err != nil {
			t.Errorf("%s evidence refused: %v", record.name, diagnostics.Of(err))
		}
	}
	for _, test := range []writtenEvidence{
		{"undecodable", reconciliation.Apply, json.RawMessage("[")},
		{"unknown member", reconciliation.Apply, append(json.RawMessage(`{"extra":true,`), applied.Evidence[1:]...)},
		{"another request", reconciliation.Apply, encoded(Evidence{Power: "Off", Request: "another"})},
		{"another marker", reconciliation.Apply, mutate(request, fixtureDigest, string(other), func(*Evidence) {})},
		{"another registration state", reconciliation.Apply, mutate(request, fixtureDigest, string(marker), func(e *Evidence) { e.Registration.State = "borrowed" })},
		{"another removal request", reconciliation.Destroy, encoded(Evidence{Absent: true, Postcondition: true, Request: "another"})},
		{"no apply evidence", reconciliation.Apply, nil},
		{"no removal evidence", reconciliation.Destroy, nil},
	} {
		if got := diagnostics.Of(New(nil).ValidateEvidence(call.Block, test.verb, test.data)); len(got) != 1 || got[0].Code != installEvidenceInvalid.Code {
			t.Errorf("%s: validation = %+v, want %s", test.name, got, installEvidenceInvalid.Code)
		}
	}
}

func TestThePackageTreeValidatesItsOwnEvidence(t *testing.T) {
	ctx := context.Background()
	execution, request := treeFixture(t)
	encoded := func(evidence TreeEvidence) json.RawMessage {
		evidence.Version, evidence.Request = TreeEvidenceVersion, execution.Block.RequestDigest
		data, err := json.Marshal(evidence)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	answering := func(outcome reconciliation.Outcome, evidence json.RawMessage) TreeCapability {
		return NewTree(&fakeRunner{result: lifecycle.RunResult{Outcome: outcome, Evidence: evidence}})
	}
	complete := TreeEvidence{Tree: true, Content: true, Identity: request.Media.SHA256, Postcondition: true}
	var written []writtenEvidence

	applied, err := answering(reconciliation.OutcomeChanged, encoded(complete)).Apply(ctx, execution)
	if err != nil {
		t.Fatalf("apply = %+v, %v", applied, diagnostics.Of(err))
	}
	written = append(written, writtenEvidence{"apply", reconciliation.Apply, applied.Evidence})
	removed, err := answering(reconciliation.OutcomeChanged, encoded(TreeEvidence{Absent: true, Postcondition: true})).Destroy(ctx, execution)
	if err != nil {
		t.Fatalf("destroy = %+v, %v", removed, diagnostics.Of(err))
	}
	written = append(written, writtenEvidence{"destroy", reconciliation.Destroy, removed.Evidence})
	for name, evidence := range map[string]TreeEvidence{"complete": complete, "nothing": {}, "staging": {Staging: true}} {
		observation, err := answering(reconciliation.OutcomeUnchanged, encoded(evidence)).Observe(ctx, execution)
		if err != nil || observation.Effect == reconciliation.EffectUnknown {
			t.Fatalf("%s observation = %+v, %v", name, observation, err)
		}
		written = append(written, writtenEvidence{"observe " + name, reconciliation.Apply, observation.Evidence})
	}
	for name, evidence := range map[string]TreeEvidence{"nothing": {}, "complete": complete, "another source": {Content: true, Identity: strings.Repeat("a", 64)}} {
		observation, err := answering(reconciliation.OutcomeUnchanged, encoded(evidence)).ObserveRemoval(ctx, execution)
		if err != nil || observation.Effect == reconciliation.EffectUnknown {
			t.Fatalf("%s removal observation = %+v, %v", name, observation, err)
		}
		written = append(written, writtenEvidence{"removal observation " + name, reconciliation.Destroy, observation.Evidence})
	}

	for _, record := range written {
		if err := (TreeCapability{}).ValidateEvidence(execution.Block, record.verb, record.data); err != nil {
			t.Errorf("%s evidence refused: %v", record.name, diagnostics.Of(err))
		}
	}
	for _, test := range []writtenEvidence{
		{"undecodable", reconciliation.Apply, json.RawMessage("[")},
		{"unknown member", reconciliation.Apply, append(json.RawMessage(`{"extra":true,`), applied.Evidence[1:]...)},
		{"another request", reconciliation.Apply, mustTreeJSON(t, TreeEvidence{Version: TreeEvidenceVersion, Request: "another"})},
		{"another version", reconciliation.Destroy, mustTreeJSON(t, TreeEvidence{Version: "other", Request: execution.Block.RequestDigest, Absent: true, Postcondition: true})},
		{"another source for apply", reconciliation.Apply, removalOf(t, written, "removal observation another source")},
		{"absent with content left", reconciliation.Destroy, encoded(TreeEvidence{Absent: true, Content: true})},
		{"no apply evidence", reconciliation.Apply, nil},
		{"no removal evidence", reconciliation.Destroy, nil},
	} {
		if got := diagnostics.Of((TreeCapability{}).ValidateEvidence(execution.Block, test.verb, test.data)); len(got) != 1 || got[0].Code != installEvidenceInvalid.Code {
			t.Errorf("%s: validation = %+v, want %s", test.name, got, installEvidenceInvalid.Code)
		}
	}
}

func mustTreeJSON(t *testing.T, evidence TreeEvidence) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func removalOf(t *testing.T, written []writtenEvidence, name string) json.RawMessage {
	t.Helper()
	for _, record := range written {
		if record.name == name {
			return record.data
		}
	}
	t.Fatalf("no evidence named %s", name)
	return nil
}
