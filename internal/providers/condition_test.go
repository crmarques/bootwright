package providers

import "testing"

// Proves: PACKAGES-9, PACKAGES-S13.
func TestConditionGeneration(t *testing.T) {
	deployment := func(generation any, status, cond object) object {
		cond["type"], cond["status"] = "Available", "True"
		status["conditions"] = []any{cond}
		return object{"metadata": object{"generation": generation}, "status": status}
	}
	for name, tc := range map[string]struct {
		o    object
		want bool
	}{
		"object generation seen":    {deployment(float64(4), object{"observedGeneration": float64(4)}, object{}), true},
		"object generation stale":   {deployment(float64(4), object{"observedGeneration": float64(3)}, object{}), false},
		"condition generation seen": {deployment(float64(4), object{}, object{"observedGeneration": float64(4)}), true},
		"condition stale":           {deployment(float64(4), object{}, object{"observedGeneration": float64(3)}), false},
		"object seen, cond stale":   {deployment(float64(4), object{"observedGeneration": float64(4)}, object{"observedGeneration": float64(2)}), false},
		"no generation reported":    {deployment(float64(4), object{}, object{}), true},
		"no metadata generation":    {deployment(nil, object{"observedGeneration": float64(3)}, object{}), true},
	} {
		if got := condition(tc.o, "Available", "True", ""); got != tc.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
