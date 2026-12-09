package providedledger

import (
	"encoding/json"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type applyEvidence struct {
	State    string `json:"state"`
	Recorded *bool  `json:"recorded,omitempty"`
}

func (e applyEvidence) RecordedFlag() *bool { return e.Recorded }

func TestAnAbsentRecordReleasesOnlyWhenItsApplyRecordedNone(t *testing.T) {
	for _, test := range []struct {
		name     string
		previous string
		want     reconciliation.EffectState
	}{
		{"the apply recorded none", `{"recorded":false}`, reconciliation.EffectCompleted},
		{"no apply evidence", ``, reconciliation.EffectCompleted},
		{"the apply recorded one", `{"recorded":true}`, reconciliation.EffectUnknown},
		{"apply evidence that does not say", `{"state":"complete"}`, reconciliation.EffectUnknown},
		{"apply evidence of another shape", `{"other":true}`, reconciliation.EffectUnknown},
		{"unreadable apply evidence", `{`, reconciliation.EffectUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, ledger := range []string{ReleaseOperation, InspectOperation} {
				if effect, removal := Released(ledger, "absent", Recorded[applyEvidence](json.RawMessage(test.previous))); !removal || effect != test.want {
					t.Fatalf("%s of an absent record = %q, %v, want %q", ledger, effect, removal, test.want)
				}
			}
			if missing := Missing(ReleaseOperation, "absent", Recorded[applyEvidence](json.RawMessage(test.previous))); missing != (test.want == reconciliation.EffectUnknown) {
				t.Fatalf("a destroy names the record missing = %v", missing)
			}
		})
	}
	if effect, _ := Released(ReleaseOperation, "released", true); effect != reconciliation.EffectCompleted {
		t.Fatalf("a released record = %q", effect)
	}
}
