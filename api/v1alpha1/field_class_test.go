package v1alpha1

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryFieldOfAKindWithAnUpdateRuleIsClassified(t *testing.T) {
	ruled := map[Kind]bool{}
	for _, classified := range ClassifiedFields() {
		if classified.Class == FieldInert {
			ruled[classified.Kind] = true
		}
	}
	if !ruled[Network] || !ruled[Environment] {
		t.Fatalf("the kinds with an update rule are %v, want Network and Environment among them", ruled)
	}
	for kind := range ruled {
		walkFields(Schema(kind), []string{"spec"}, "", "", func(f Field, path []string, _ string, class FieldClass) {
			if class == "" {
				t.Errorf("%s declares an update rule, but its field %s has no class", kind, strings.Join(path, "."))
			}
		})
	}
}

func TestEveryInertFieldNamesItsRuleAndNoOtherClassDoes(t *testing.T) {
	ids := map[string]bool{}
	for _, classified := range ClassifiedFields() {
		switch {
		case classified.Class == FieldInert && (classified.Rule.ID == "" || classified.Rule.Revision < 1):
			t.Errorf("the inert field %s names no rule and revision", classified)
		case classified.Class != FieldInert && classified.Rule != (FieldRule{}):
			t.Errorf("the %s field %s names the rule %v", classified.Class, classified, classified.Rule)
		case classified.Class == FieldInert && ids[classified.Rule.ID]:
			t.Errorf("the rule %s is declared twice", classified.Rule.ID)
		}
		ids[classified.Rule.ID] = true
		if !slices.Contains([]FieldClass{FieldIdentity, FieldAttribute, FieldInert}, classified.Class) {
			t.Errorf("the field %s declares the unknown class %q", classified, classified.Class)
		}
	}
}
