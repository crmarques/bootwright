package reconciliation

import (
	"slices"
	"testing"
)

func TestConsumedByIsTheOneDataLossCriterion(t *testing.T) {
	t.Parallel()
	left := func(class, kind string) LocatedEffect {
		effect := LeftEffect(class, "service/ceph/c", "an object")
		effect.Disposition.Kind = kind
		if kind == DispositionLeavesWith || kind == DispositionTakenBackBy {
			effect.Disposition.Blocks = []string{"other"}
		}
		return effect
	}
	for name, tc := range map[string]struct {
		effects []LocatedEffect
		want    bool
	}{
		"removed data":                   {[]LocatedEffect{left(EffectData, DispositionRemoved)}, true},
		"removed disk overwrite":         {[]LocatedEffect{left(EffectDiskOverwrite, DispositionRemoved)}, true},
		"handed-out credential leaving":  {[]LocatedEffect{left(EffectHandedOut, DispositionLeavesWith)}, true},
		"handed-out credential taken":    {[]LocatedEffect{left(EffectHandedOut, DispositionTakenBackBy)}, true},
		"handed-out credential removed":  {[]LocatedEffect{left(EffectHandedOut, DispositionRemoved)}, true},
		"data leaving with its host":     {[]LocatedEffect{left(EffectData, DispositionLeavesWith)}, false},
		"waived data":                    {[]LocatedEffect{RetainedEffect(EffectData, RootOf("m"), "disks", RetainedOperatorWaiver)}, false},
		"retained handed-out credential": {[]LocatedEffect{RetainedEffect(EffectHandedOut, RootOf("m"), "key", RetainedAbandonment)}, false},
		"absent data":                    {[]LocatedEffect{left(EffectData, DispositionAbsent)}, false},
		"removed configuration":          {[]LocatedEffect{left(EffectConfiguration, DispositionRemoved)}, false},
		"removed own credential":         {[]LocatedEffect{left(EffectCredential, DispositionRemoved)}, false},
		"removed regenerable content":    {[]LocatedEffect{left(EffectRegenerable, DispositionRemoved)}, false},
		"nothing":                        {nil, false},
		"one loss among kept effects":    {[]LocatedEffect{left(EffectConfiguration, DispositionRemoved), left(EffectData, DispositionRemoved)}, true},
	} {
		got := ConsumedBy(tc.effects)
		if want := []string{}; tc.want {
			want = []string{AuthorizationDataLoss}
			if !slices.Equal(got, want) {
				t.Errorf("%s consumes %v, want %v", name, got, want)
			}
		} else if got == nil || len(got) != 0 {
			t.Errorf("%s consumes %#v, want an empty set", name, got)
		}
	}
}

func TestAFrozenDestroyWhoseConsumesDisagreesWithItsEffectsIsInvalid(t *testing.T) {
	t.Parallel()
	removed := &Inverse{Effects: []LocatedEffect{RemovedEffect(EffectData, LocationController, "the pushed images of alpha")}}
	waived := &Inverse{Effects: []LocatedEffect{RetainedEffect(EffectData, LocationController, "the pushed images of alpha", RetainedOperatorWaiver)}}
	for name, tc := range map[string]struct {
		inverse  *Inverse
		consumes []string
		valid    bool
	}{
		"a loss that consumes":           {removed, []string{AuthorizationDataLoss}, true},
		"a loss that consumes nothing":   {removed, nil, false},
		"a waiver that consumes":         {waived, []string{AuthorizationDataLoss}, false},
		"a waiver that consumes nothing": {waived, nil, true},
		"no inverse that consumes":       {nil, []string{AuthorizationDataLoss}, false},
		"no inverse that consumes none":  {nil, nil, true},
	} {
		block := definition("alpha")
		block.Inverse, block.Consumes = tc.inverse, tc.consumes
		_, err := NewPlan(Destroy, []BlockDefinition{block})
		if (err == nil) != tc.valid {
			t.Errorf("%s: NewPlan = %v, want valid %v", name, err, tc.valid)
		}
	}
	applied := definition("alpha")
	applied.Consumes = []string{AuthorizationDataLoss}
	plan, err := NewPlan(Apply, []BlockDefinition{applied})
	if err != nil {
		t.Fatal(err)
	}
	if inverse, err := plan.Inverse(); err != nil || len(inverse.Blocks[0].Consumes) != 0 {
		t.Fatalf("the inverse of an apply that consumes = %+v, %v; a removal consumes only what its own effects decide", inverse, err)
	}
}
