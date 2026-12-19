package v1alpha1

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// SelectionReport describes a blueprint selector, independently of plan scope.
// Destinations maps a declared target to the cluster that receives its content.
type SelectionReport struct {
	Source               string            `json:"source"`
	Field                string            `json:"field"`
	Targets              []string          `json:"targets"`
	Destinations         map[string]string `json:"destinations,omitempty"`
	ActiveHub            string            `json:"activeHub,omitempty"`
	Access               *ProjectAccess    `json:"access,omitempty"`
	Added                []string          `json:"added,omitempty"`
	Removed              []string          `json:"removed,omitempty"`
	PreviousHub          string            `json:"previousHub,omitempty"`
	PreviousDestinations map[string]string `json:"previousDestinations,omitempty"`
	PreviousAccess       *ProjectAccess    `json:"previousAccess,omitempty"`
}

func (r SelectionReport) key() string { return r.Source + " " + r.Field }

func sortReports(rows []SelectionReport) {
	slices.SortFunc(rows, func(a, b SelectionReport) int { return strings.Compare(a.key(), b.key()) })
}

// Selections reads admitted runs and routes. Include selectors with no runs.
func (d *Dependencies) Selections(objects []Object) []SelectionReport {
	rows := []SelectionReport{}
	for _, o := range objects {
		row := SelectionReport{Source: o.Identity(), Targets: []string{}}
		switch s := o.Spec.(type) {
		case *AddonBindingSpec:
			row.Field = "spec.targets"
			if s.Direct != nil {
				row.Access = &s.Direct.Access
			}
			for _, binding := range d.Bindings {
				if binding.BindingRef == o.Metadata.Name {
					row.Targets = append(row.Targets, binding.TargetKind.ID(binding.TargetName))
				}
			}
			for i, override := range s.Overrides {
				sub := SelectionReport{Source: row.Source, Field: fmt.Sprintf("spec.overrides[%d].targets", i), Targets: []string{}}
				set := TargetSet{s.Targets.Kind, override.Targets.Names, override.Targets.Selector}
				for _, target := range objects {
					if set.Matches(target) && slices.Contains(row.Targets, target.Identity()) {
						sub.Targets = append(sub.Targets, target.Identity())
					}
				}
				slices.Sort(sub.Targets)
				rows = append(rows, sub)
			}
		case *GitOpsBindingSpec:
			row.Field = "spec.destination"
			row.Access = &s.Access
			row.Destinations = map[string]string{}
			for dest := range d.Destinations(o.Identity()) {
				row.Targets = append(row.Targets, dest.TargetID)
				row.Destinations[dest.TargetID] = dest.ClusterID
			}
		case *FleetSpec:
			row.Field = "spec.members"
			row.ActiveHub = OpenShiftCluster.ID(s.Hubs.ActiveClusterRef)
			for _, name := range s.MemberNames(objects) {
				row.Targets = append(row.Targets, OpenShiftCluster.ID(name))
			}
		default:
			continue
		}
		slices.Sort(row.Targets)
		rows = append(rows, row)
	}
	sortReports(rows)
	return rows
}

// CompareSelections retains withdrawn declarations so a vanished target set
// cannot look like an unchanged one.
func CompareSelections(before, after []SelectionReport) []SelectionReport {
	old := map[string]SelectionReport{}
	for _, r := range before {
		old[r.key()] = r
	}
	out := slices.Clone(after)
	for i := range out {
		row := &out[i]
		prev := old[row.key()]
		delete(old, row.key())
		for _, target := range row.Targets {
			if !slices.Contains(prev.Targets, target) {
				row.Added = append(row.Added, target)
			}
		}
		for _, target := range prev.Targets {
			if !slices.Contains(row.Targets, target) {
				row.Removed = append(row.Removed, target)
			}
		}
		if prev.ActiveHub != row.ActiveHub {
			row.PreviousHub = prev.ActiveHub
		}
		if !maps.Equal(prev.Destinations, row.Destinations) {
			row.PreviousDestinations = prev.Destinations
		}
		if !reflect.DeepEqual(prev.Access, row.Access) {
			row.PreviousAccess = prev.Access
		}
	}
	for _, prev := range old {
		out = append(out, SelectionReport{Source: prev.Source, Field: prev.Field, Targets: []string{}, Removed: prev.Targets, PreviousHub: prev.ActiveHub, PreviousDestinations: prev.Destinations, PreviousAccess: prev.Access})
	}
	sortReports(out)
	return out
}
