package providedupdate

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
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

func answeringUpdate(evidence Evidence, outcome reconciliation.Outcome) Capability {
	return New(runnerFunc(func(_ context.Context, r lifecycle.RunRequest) (lifecycle.RunResult, error) {
		evidence.Request = r.Digest
		data, err := json.Marshal(evidence)
		return lifecycle.RunResult{Outcome: outcome, Evidence: data}, err
	}))
}

func TestUpdateValidatesItsOwnEvidence(t *testing.T) {
	execution := updateExecution(t)
	block := execution.Block
	written := map[string]json.RawMessage{}
	result, err := answeringUpdate(Evidence{Packages: 3, Postcondition: true, Rebooted: true, Release: "9.8", State: "complete", Version: EvidenceVersion}, reconciliation.OutcomeChanged).Apply(t.Context(), execution)
	if err != nil {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	written["apply"] = result.Evidence
	for _, test := range []struct {
		evidence Evidence
		want     reconciliation.EffectState
	}{
		{Evidence{Postcondition: true, Release: "9.8", State: "complete", Version: EvidenceVersion}, reconciliation.EffectCompleted},
		{Evidence{Release: "9.8", State: "pending", Version: EvidenceVersion}, reconciliation.EffectPartial},
		{Evidence{Packages: 2, Release: "9.8", State: "upgraded", Version: EvidenceVersion}, reconciliation.EffectPartial},
		{Evidence{Release: "9.8", State: "absent", Version: EvidenceVersion}, reconciliation.EffectNoEffect},
	} {
		observation, err := answeringUpdate(test.evidence, reconciliation.OutcomeUnchanged).Observe(t.Context(), execution)
		if err != nil || observation.Effect != test.want {
			t.Fatalf("%s observation = %+v, %v", test.evidence.State, observation, err)
		}
		written["observe "+test.evidence.State] = observation.Evidence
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
		{"another state", reconciliation.Apply, withMember(t, applied, "state", "rebooted")},
		{"another release", reconciliation.Apply, withMember(t, applied, "release", "9.6")},
		{"an unrequested pin", reconciliation.Apply, withMember(t, applied, "pinnedRelease", "9.8")},
		{"negative packages", reconciliation.Apply, withMember(t, applied, "packages", -1)},
		{"another version", reconciliation.Apply, withMember(t, applied, "version", "other")},
		{"no apply evidence", reconciliation.Apply, nil},
		{"removal evidence", reconciliation.Destroy, applied},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := diagnostics.Of(capability.ValidateEvidence(block, test.verb, test.data))
			if len(got) != 1 || got[0].Code != updateUnproved.Code {
				t.Fatalf("validation = %+v, want %s", got, updateUnproved.Code)
			}
		})
	}
}
