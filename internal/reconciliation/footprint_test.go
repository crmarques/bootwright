package reconciliation

import "testing"

func TestAFootprintRowDisposesOnlyAnEffectOfItsExactObject(t *testing.T) {
	row := FootprintRow{Class: EffectConfiguration, Disposition: DispositionRemoved, Object: "the owned systemd unit %s"}
	for object, want := range map[string]bool{
		"the owned systemd unit lab-routing.service":                 true,
		"the owned systemd unit ":                                    false,
		"the owned systemd unit lab-routing.service and its drop-in": false,
		"the owned systemd unit lab-routing.service, kept":           false,
	} {
		effect := LocatedEffect{Class: EffectConfiguration, Disposition: Disposition{Kind: DispositionRemoved}, Object: object}
		if got := row.Disposes(effect); got != want {
			t.Errorf("Disposes(%q) = %v, want %v", object, got, want)
		}
	}
}
