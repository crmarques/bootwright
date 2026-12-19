package v1alpha1

import (
	"slices"
	"testing"
)

// Proves: INPUT-17, INPUT-28
func TestSelectionReport(t *testing.T) {
	objects, packages := exampleDocuments(t)
	d, err := ResolveDependencies(objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	rows := d.Selections(objects)
	count := 0
	var fleet bool
	for _, row := range rows {
		count += len(row.Destinations)
		if row.Source == "Fleet/cloud-platform" {
			fleet = row.ActiveHub == "OpenShiftCluster/hub-east" && len(row.Targets) == 2
		}
	}
	if !fleet || count != 16 {
		t.Fatal(fleet, count)
	}
	old := []SelectionReport{{Source: "Fleet/demo", Field: "spec.members", Targets: []string{"a", "b"}}, {Source: "AddonBinding/old", Field: "spec.targets", Targets: []string{"a"}}}
	next := []SelectionReport{{Source: "Fleet/demo", Field: "spec.members", Targets: []string{"b", "c"}}}
	delta := CompareSelections(old, next)
	if len(delta) != 2 || !slices.Equal(delta[0].Removed, []string{"a"}) || !slices.Equal(delta[1].Removed, []string{"a"}) || !slices.Equal(delta[1].Added, []string{"c"}) {
		t.Fatal(delta)
	}
}
