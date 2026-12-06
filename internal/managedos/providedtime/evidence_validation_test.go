package providedtime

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

func TestTimeValidatesItsOwnEvidence(t *testing.T) {
	execution := timeExecution(t)
	block := execution.Block
	written := map[string]json.RawMessage{}
	result, err := answering(t, Evidence{Servers: servers, State: "complete", Postcondition: true, Changed: true, Version: EvidenceVersion}, reconciliation.OutcomeChanged).Apply(t.Context(), execution)
	if err != nil {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	written["apply"] = result.Evidence
	for _, test := range []struct {
		evidence Evidence
		want     reconciliation.EffectState
	}{
		{Evidence{Servers: servers, State: "complete", Postcondition: true, Version: EvidenceVersion}, reconciliation.EffectCompleted},
		{Evidence{Servers: servers, State: "partial", Version: EvidenceVersion}, reconciliation.EffectPartial},
		{Evidence{Servers: servers, State: "absent", Version: EvidenceVersion}, reconciliation.EffectNoEffect},
	} {
		observation, err := answering(t, test.evidence, reconciliation.OutcomeUnchanged).Observe(t.Context(), execution)
		if err != nil || observation.Effect != test.want {
			t.Fatalf("%s observation = %+v, %v", test.evidence.State, observation, err)
		}
		if observation.Effect == reconciliation.EffectCompleted {
			written["observe "+test.evidence.State] = observation.Evidence
		}
	}
	capability := New(nil)
	for name, data := range written {
		if err := capability.ValidateEvidence(block, reconciliation.Apply, data); err != nil {
			t.Fatalf("%s evidence refused: %v", name, err)
		}
	}
	if err := capability.ValidateEvidence(block, reconciliation.Destroy, nil); err != nil {
		t.Fatalf("declared removal evidence refused: %v", err)
	}
	applied := written["apply"]
	for _, test := range []struct {
		name string
		verb reconciliation.Verb
		data json.RawMessage
	}{
		{"undecodable", reconciliation.Apply, json.RawMessage("[")},
		{"unknown member", reconciliation.Apply, withMember(t, applied, "extra", true)},
		{"another request", reconciliation.Apply, withMember(t, applied, "request", "sha256:0000")},
		{"another state", reconciliation.Apply, withMember(t, applied, "state", "synchronized")},
		{"other servers", reconciliation.Apply, withMember(t, applied, "servers", []string{"192.0.2.9"})},
		{"another version", reconciliation.Apply, withMember(t, applied, "version", "other")},
		{"no apply evidence", reconciliation.Apply, nil},
		{"removal evidence", reconciliation.Destroy, applied},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := diagnostics.Of(capability.ValidateEvidence(block, test.verb, test.data))
			if len(got) != 1 || got[0].Code != timeUnproved.Code {
				t.Fatalf("validation = %+v, want %s", got, timeUnproved.Code)
			}
		})
	}
}

func TestTheTimeValidatorRefusesWhatNoSettledApplyWrites(t *testing.T) {
	execution := timeExecution(t)
	block := execution.Block
	result, err := answering(t, Evidence{Servers: servers, State: "complete", Postcondition: true, Changed: true, Version: EvidenceVersion}, reconciliation.OutcomeChanged).Apply(t.Context(), execution)
	if err != nil {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	capability := New(nil)
	if err := capability.ValidateEvidence(block, reconciliation.Apply, withMember(t, result.Evidence, "changed", false)); err != nil {
		t.Errorf("an unchanged proved apply refused: %v", err)
	}
	for name, data := range map[string]json.RawMessage{
		"an absent clock":                    withMember(t, withMember(t, withMember(t, result.Evidence, "state", "absent"), "postcondition", false), "changed", false),
		"a partial clock":                    withMember(t, withMember(t, withMember(t, result.Evidence, "state", "partial"), "postcondition", false), "changed", false),
		"a complete clock without its proof": withMember(t, result.Evidence, "postcondition", false),
	} {
		if got := diagnostics.Of(capability.ValidateEvidence(block, reconciliation.Apply, data)); len(got) != 1 || got[0].Code != timeUnproved.Code {
			t.Errorf("%s: validation = %+v, want %s", name, got, timeUnproved.Code)
		}
	}
}
