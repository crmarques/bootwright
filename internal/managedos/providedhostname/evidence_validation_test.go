package providedhostname

import (
	"encoding/json"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func withMember(t *testing.T, data json.RawMessage, name string, value any) json.RawMessage {
	t.Helper()
	var members map[string]any
	if err := json.Unmarshal(data, &members); err != nil {
		t.Fatal(err)
	}
	members[name] = value
	changed, err := json.Marshal(members)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func TestHostnameValidatesItsOwnEvidence(t *testing.T) {
	execution := hostnameExecution(t)
	block := execution.Block
	written := Evidence{Hostname: "witness.example.test", State: "complete", Postcondition: true, Changed: true, Version: EvidenceVersion}
	result, err := answering(t, written, reconciliation.OutcomeChanged).Apply(t.Context(), execution)
	if err != nil {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	observation, err := answering(t, written, reconciliation.OutcomeUnchanged).Observe(t.Context(), execution)
	if err != nil || observation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v, %v", observation, err)
	}
	absent, err := answering(t, Evidence{Hostname: "witness.example.test", State: "absent", Version: EvidenceVersion}, reconciliation.OutcomeUnchanged).Observe(t.Context(), execution)
	if err != nil || absent.Effect != reconciliation.EffectNoEffect {
		t.Fatalf("absent observation = %+v, %v", absent, err)
	}
	capability := New(nil)
	for name, data := range map[string]json.RawMessage{"apply": result.Evidence, "completed observation": observation.Evidence} {
		if err := capability.ValidateEvidence(block, reconciliation.Apply, data); err != nil {
			t.Fatalf("%s evidence refused: %v", name, err)
		}
	}
	if err := capability.ValidateEvidence(block, reconciliation.Destroy, nil); err != nil {
		t.Fatalf("declared removal evidence refused: %v", err)
	}
	for _, test := range []struct {
		name string
		verb reconciliation.Verb
		data json.RawMessage
	}{
		{"undecodable", reconciliation.Apply, json.RawMessage("[")},
		{"unknown member", reconciliation.Apply, withMember(t, result.Evidence, "extra", true)},
		{"another request", reconciliation.Apply, withMember(t, result.Evidence, "request", "sha256:0000")},
		{"another state", reconciliation.Apply, withMember(t, result.Evidence, "state", "partial")},
		{"another hostname", reconciliation.Apply, withMember(t, result.Evidence, "hostname", "other.example.test")},
		{"another version", reconciliation.Apply, withMember(t, result.Evidence, "version", "other")},
		{"no apply evidence", reconciliation.Apply, nil},
		{"removal evidence", reconciliation.Destroy, result.Evidence},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := diagnostics.Of(capability.ValidateEvidence(block, test.verb, test.data))
			if len(got) != 1 || got[0].Code != hostnameUnproved.Code {
				t.Fatalf("validation = %+v, want %s", got, hostnameUnproved.Code)
			}
		})
	}
}

func TestTheHostnameValidatorRefusesWhatNoSettledApplyWrites(t *testing.T) {
	execution := hostnameExecution(t)
	block := execution.Block
	written := Evidence{Hostname: "witness.example.test", State: "complete", Postcondition: true, Changed: true, Version: EvidenceVersion}
	result, err := answering(t, written, reconciliation.OutcomeChanged).Apply(t.Context(), execution)
	if err != nil {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	capability := New(nil)
	unchanged := withMember(t, result.Evidence, "changed", false)
	if err := capability.ValidateEvidence(block, reconciliation.Apply, unchanged); err != nil {
		t.Errorf("an unchanged proved apply refused: %v", err)
	}
	absent := withMember(t, withMember(t, result.Evidence, "state", "absent"), "postcondition", false)
	unproved := withMember(t, result.Evidence, "postcondition", false)
	for name, data := range map[string]json.RawMessage{"an absent hostname": withMember(t, absent, "changed", false), "a complete hostname without its postcondition": unproved} {
		if got := diagnostics.Of(capability.ValidateEvidence(block, reconciliation.Apply, data)); len(got) != 1 || got[0].Code != hostnameUnproved.Code {
			t.Errorf("%s: validation = %+v, want %s", name, got, hostnameUnproved.Code)
		}
	}
}
