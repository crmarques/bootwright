package engine

import "testing"

func TestOpenIntents(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		state                State
		replacement, rotated bool
	}{
		{"none", State{}, false, false},
		{"replacement", State{Replacement: &Replacement{ID: "r"}}, true, false},
		{"rotation", State{Rotation: &GrantRotation{Server: "s"}}, false, true},
		{"both", State{Replacement: &Replacement{ID: "r"}, Rotation: &GrantRotation{}}, true, true},
		{"finished replacements are not open", State{Replacements: []Replacement{{ID: "done"}}, CancelledReplacements: []Replacement{{ID: "gone"}}}, false, false},
	} {
		got := tc.state.OpenIntents()
		if got.HasReplacement() != tc.replacement || got.HasRotation() != tc.rotated || got.Any() != (tc.replacement || tc.rotated) {
			t.Errorf("%s: %+v", tc.name, got)
		}
		if tc.replacement && got.Replacement().ID != "r" || !tc.replacement && got.Replacement() != nil {
			t.Errorf("%s: replacement %+v", tc.name, got.Replacement())
		}
	}
}
