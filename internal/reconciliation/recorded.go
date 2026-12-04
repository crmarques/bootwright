package reconciliation

import (
	"slices"
)

type Recorded struct {
	Answer      string   `json:"answer,omitempty"`
	WaitSeconds int      `json:"waitSeconds,omitempty"`
	Absent      []string `json:"absent,omitempty"`
}

const (
	RecordedNoAction   = "no-action"
	RecordedGuest      = "guest"
	RecordedProbe      = "probe"
	RecordedSkip       = "skip"
	DispositionAbsent  = "absent"
	MinimumProbeWait   = 60
	MaximumProbeWait   = 3600
	maxRecordedAbsents = MaxImpacts
)

func KnownRecordedAnswer(answer string) bool {
	return slices.Contains([]string{RecordedNoAction, RecordedGuest, RecordedProbe, RecordedSkip}, answer)
}

func (r *Recorded) Empty() bool {
	return r == nil || r.Answer == "" && r.WaitSeconds == 0 && len(r.Absent) == 0
}

func (r *Recorded) Clone() *Recorded {
	if r == nil {
		return nil
	}
	cloned := *r
	cloned.Absent = slices.Clone(r.Absent)
	return &cloned
}

func (r *Recorded) SameAnswer(other *Recorded) bool {
	if r.Empty() || other.Empty() {
		return r.Empty() == other.Empty()
	}
	return r.Answer == other.Answer && slices.Equal(r.Absent, other.Absent)
}

func (e LocatedEffect) Key() string {
	return e.Class + " " + e.Location + " \"" + e.Object + "\""
}

func validRecorded(definition BlockDefinition) error {
	inverse := definition.Inverse
	recorded := inverse.Recorded
	absent := map[string]bool{}
	if recorded != nil {
		if recorded.Empty() || !KnownRecordedAnswer(recorded.Answer) {
			return planError("lifecycle block recorded answer is outside the closed set")
		}
		if recorded.Answer == RecordedProbe && (recorded.WaitSeconds < MinimumProbeWait || recorded.WaitSeconds > MaximumProbeWait) || recorded.Answer != RecordedProbe && recorded.WaitSeconds != 0 {
			return planError("lifecycle block recorded probe wait must lie within its bounds, and only a probe holds one")
		}
		if len(recorded.Absent) > maxRecordedAbsents || !uniqueSorted(recorded.Absent) {
			return planError("lifecycle block recorded absent effects must be bounded, unique and ordered")
		}
		for _, key := range recorded.Absent {
			absent[key] = true
		}
	}
	for _, effect := range inverse.Effects {
		if (effect.Disposition.Kind == DispositionAbsent) != absent[effect.Key()] {
			return planError("lifecycle block effect is absent exactly when its recorded answer names it")
		}
		delete(absent, effect.Key())
	}
	if len(absent) != 0 {
		return planError("lifecycle block recorded answer names an absent effect the block does not declare")
	}
	return nil
}
