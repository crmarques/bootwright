package providedregistration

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

func TestRegistrationValidatesItsOwnEvidence(t *testing.T) {
	execution := registrationExecution(t)
	block := execution.Block
	written := map[string]json.RawMessage{}
	for _, test := range []struct {
		state   string
		outcome reconciliation.Outcome
	}{{"converged", reconciliation.OutcomeChanged}, {"unchanged", reconciliation.OutcomeUnchanged}} {
		result, err := answering(test.state, consumer, true, test.outcome).Apply(t.Context(), execution)
		if err != nil {
			t.Fatalf("%s apply = %+v, %v", test.state, result, err)
		}
		written["apply "+test.state] = result.Evidence
	}
	for _, test := range []struct {
		state         string
		consumer      string
		postcondition bool
		want          reconciliation.EffectState
	}{
		{"converged", consumer, true, reconciliation.EffectCompleted},
		{"diverged", consumer, false, reconciliation.EffectPartial},
		{"absent", "", false, reconciliation.EffectNoEffect},
	} {
		observation, err := answering(test.state, test.consumer, test.postcondition, reconciliation.OutcomeUnchanged).Observe(t.Context(), execution)
		if err != nil || observation.Effect != test.want {
			t.Fatalf("%s observation = %+v, %v", test.state, observation, err)
		}
		if observation.Effect == reconciliation.EffectCompleted {
			written["observe "+test.state] = observation.Evidence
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
	applied := written["apply converged"]
	for _, test := range []struct {
		name string
		verb reconciliation.Verb
		data json.RawMessage
	}{
		{"undecodable", reconciliation.Apply, json.RawMessage("[")},
		{"unknown member", reconciliation.Apply, withMember(t, applied, "extra", true)},
		{"another request", reconciliation.Apply, withMember(t, applied, "request", "sha256:0000")},
		{"another state", reconciliation.Apply, withMember(t, applied, "state", "registered")},
		{"another version", reconciliation.Apply, withMember(t, applied, "version", "other")},
		{"no apply evidence", reconciliation.Apply, nil},
		{"removal evidence", reconciliation.Destroy, applied},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := diagnostics.Of(capability.ValidateEvidence(block, test.verb, test.data))
			if len(got) != 1 || got[0].Code != registrationUnproved.Code {
				t.Fatalf("validation = %+v, want %s", got, registrationUnproved.Code)
			}
		})
	}
}

func TestTheRegistrationValidatorRefusesWhatNoSettledApplyWrites(t *testing.T) {
	execution := registrationExecution(t)
	block := execution.Block
	result, err := answering("converged", consumer, true, reconciliation.OutcomeChanged).Apply(t.Context(), execution)
	if err != nil {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	capability := New(nil)
	for name, data := range map[string]json.RawMessage{
		"an absent registration":                    withMember(t, withMember(t, withMember(t, result.Evidence, "state", "absent"), "postcondition", false), "consumer", ""),
		"a diverged registration":                   withMember(t, withMember(t, result.Evidence, "state", "diverged"), "postcondition", false),
		"a converged registration without a proof":  withMember(t, result.Evidence, "postcondition", false),
		"a converged registration without consumer": withMember(t, result.Evidence, "consumer", ""),
	} {
		if got := diagnostics.Of(capability.ValidateEvidence(block, reconciliation.Apply, data)); len(got) != 1 || got[0].Code != registrationUnproved.Code {
			t.Errorf("%s: validation = %+v, want %s", name, got, registrationUnproved.Code)
		}
	}
}
