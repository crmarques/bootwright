package lifecycle

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
)

func TestUpdateRulesAreTheInertDeclarations(t *testing.T) {
	want := []UpdateRule{{
		ID: "environment.site-description", Revision: 1, Kind: api.Environment,
		Path:   []string{"spec", "sites", desiredstate.NamedMemberSegment, "description"},
		Action: "replace", Scope: "completed-apply", memberKey: "name",
	}, {
		ID: NetworkDescriptionRule, Revision: 1, Kind: api.Network,
		Path: []string{"spec", "description"}, Action: "replace", Scope: "completed-apply",
	}}
	rules := updateRules()
	if !slices.EqualFunc(rules, want, func(a, b UpdateRule) bool {
		return a.ID == b.ID && a.Revision == b.Revision && a.Kind == b.Kind && slices.Equal(a.Path, b.Path) &&
			a.Action == b.Action && a.Scope == b.Scope && a.memberKey == b.memberKey
	}) {
		t.Fatalf("the update rules are %+v, want %+v", rules, want)
	}
	var inert []string
	for _, declared := range api.ClassifiedFields() {
		if declared.Class == api.FieldInert {
			inert = append(inert, declared.Rule.ID)
		}
	}
	var ids []string
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	if slices.Sort(inert); !slices.Equal(ids, inert) {
		t.Fatalf("the update rules %v are not the inert declarations %v", ids, inert)
	}
}
