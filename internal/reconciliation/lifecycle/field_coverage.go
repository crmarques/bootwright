package lifecycle

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// AuthoredFieldCoverage supplies unobserved defaults for paths without a capability override.
func AuthoredFieldCoverage(kind api.Kind, classified ...FieldCoverage) []FieldCoverage {
	fields := slices.Clone(classified)
	paths, authored := api.AuthoredComparisonPaths(kind)
	if !authored {
		return fields
	}
	fields = append(fields, FieldCoverage{
		Kind: kind, Path: "metadata.labels", Class: CoverageUnobserved,
		Reason: "labels come from desired state",
	})
	for _, suffix := range paths {
		path := "spec." + suffix
		if !slices.ContainsFunc(classified, func(field FieldCoverage) bool { return field.Kind == kind && field.Path == path }) {
			fields = append(fields, FieldCoverage{Kind: kind, Path: path, Class: CoverageUnobserved, Reason: "projector not built"})
		}
	}
	return fields
}
