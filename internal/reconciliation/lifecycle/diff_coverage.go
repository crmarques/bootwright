package lifecycle

import (
	"net/netip"
	"slices"
	"strings"
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

var inertFieldPaths = sync.OnceValue(func() map[api.Kind][]string {
	paths := map[api.Kind][]string{}
	for _, field := range api.ClassifiedFields() {
		if field.Class == api.FieldInert {
			path := strings.ReplaceAll(strings.Join(field.Path, "."), ".[]", "[]")
			paths[field.Kind] = append(paths[field.Kind], path)
		}
	}
	return paths
})

func retainedProofPaths(rows []FieldCoverage, block reconciliation.Block, frozen, applied api.Catalog) map[string]bool {
	kind := api.Kind(block.Kind)
	original, found := frozen.Find(kind, block.Object)
	current, retained := applied.Find(kind, block.Object)
	if !found || !retained {
		return nil
	}
	shape := api.Schema(kind)
	paths := map[string]bool{}
	for _, row := range rows {
		if row.Kind != kind || row.Class != CoverageProved || row.WholeSet {
			continue
		}
		if list, key, field := namedListField(row.Path, shape); key != "" && (field == key || row.EveryEntry) {
			appliedList := current.Spec().Get(list...)
			fieldPath := strings.Split(field, ".")
			for _, item := range original.Spec().Get(list...).Items() {
				name := item.Get(key).Text()
				actual, kept := appliedList.Named(key, name)
				if kept && name != "" && (!row.EveryEntry || item.Equal(actual)) &&
					item.Get(fieldPath...).Present() && item.Get(fieldPath...).Equal(actual.Get(fieldPath...)) {
					paths[itemPath("spec."+strings.Join(list, "."), name)+"."+field] = true
				}
			}
			continue
		}
		if row.SelectedBy == "" {
			proved, present := valueAt(original.Spec(), shape, "spec", row.Path)
			appliedValue, retained := valueAt(current.Spec(), shape, "spec", row.Path)
			if !present || !retained || !proved.Equal(appliedValue) {
				continue
			}
			if row.ExplicitAddress {
				address, err := netip.ParseAddr(proved.Text())
				if err != nil || address.IsUnspecified() {
					continue
				}
			}
			paths[row.Path] = true
			continue
		}
		selection := original.Spec().Get(strings.Split(strings.TrimPrefix(row.SelectedBy, "spec."), ".")...).Text()
		list, suffix, indexed := strings.Cut(row.Path, "[]")
		if !indexed || selection == "" {
			continue
		}
		listFields := strings.Split(strings.TrimPrefix(list, "spec."), ".")
		listShape := shape
		for _, part := range listFields {
			listShape = childShape(listShape, part)
		}
		key := nameKey(listShape)
		if key == "" {
			continue
		}
		frozenItem, present := original.Spec().Get(listFields...).Named(key, selection)
		appliedItem, retained := current.Spec().Get(listFields...).Named(key, selection)
		if !present || !retained {
			continue
		}
		leaf := strings.Split(strings.TrimPrefix(suffix, "."), ".")
		proved, appliedValue := frozenItem.Get(leaf...), appliedItem.Get(leaf...)
		if proved.Present() && proved.Equal(appliedValue) {
			paths[itemPath(list, selection)+suffix] = true
		}
	}
	return paths
}

func comparisonReadings(ids []string, fragments []fragment, readings map[string]blockReading) []blockReading {
	coverage := make([]blockReading, 0, len(ids))
	for _, id := range ids {
		if len(readings[id].coverage) != 0 {
			coverage = append(coverage, readings[id])
		}
	}
	for _, id := range fragmentBlocks(fragments) {
		if !slices.Contains(ids, id) && len(readings[id].coverage) != 0 {
			coverage = append(coverage, readings[id])
		}
	}
	return coverage
}

func uncomparedAppliedFields(applied api.Object, coverage []blockReading, patches []holderPatch) []NotComparedField {
	var paths []string
	if spec := applied.Spec(); spec.Len() != 0 {
		paths = leaves(spec, api.Schema(applied.Kind()), "spec", "")
	}
	paths = slices.DeleteFunc(paths, func(path string) bool {
		return slices.ContainsFunc(patches, func(patch holderPatch) bool { return patch.field == path })
	})
	if applied.Labels().Len() != 0 {
		paths = append([]string{"metadata.labels"}, paths...)
	}
	return uncomparedFields(applied, paths, coverage)
}

func uncomparedFields(applied api.Object, paths []string, readings []blockReading) []NotComparedField {
	kind := applied.Kind()
	patterns := map[string]string{}
	collectCoveragePatterns(applied.Spec(), api.Schema(kind), "spec", "spec", patterns)
	slices.SortStableFunc(paths, func(first, second string) int { return pathDepth(first) - pathDepth(second) })
	var fields []NotComparedField
	for _, path := range paths {
		pattern := patterns[path]
		if pattern == "" {
			pattern = path
		}
		field, compared := comparisonField(applied.Identity(), kind, path, pattern, readings)
		if !compared {
			fields = append(fields, field)
		}
	}
	return fields
}

func collectCoveragePatterns(value api.Value, shape *api.Shape, path, pattern string, patterns map[string]string) {
	patterns[path] = pattern
	switch {
	case value.Type() == api.Mapping && structured(shape):
		for _, field := range value.Fields() {
			collectCoveragePatterns(field.Value, childShape(shape, field.Name), joinPath(path, field.Name), joinPath(pattern, field.Name), patterns)
		}
	case value.Type() == api.Sequence && nameKey(shape) != "":
		for _, item := range value.Items() {
			collectCoveragePatterns(item, shape.Element, itemPath(path, item.Get(nameKey(shape)).Text()), pattern+"[]", patterns)
		}
	}
}

func comparisonField(identity string, kind api.Kind, path, pattern string, readings []blockReading) (NotComparedField, bool) {
	field := NotComparedField{Path: path, Class: CoverageUnobserved, Reason: "projector not built"}
	if slices.ContainsFunc(inertFieldPaths()[kind], func(inert string) bool { return within(pattern, inert) }) {
		field.Class, field.Reason = CoverageInert, "the API declares this field inert"
		return field, false
	}

	observationMissing := false
	for _, reading := range readings {
		if reading.state != sidePresent && reading.state != sidePartial {
			continue
		}
		for _, row := range reading.coverage {
			if row.Kind != kind || !within(pattern, row.Path) {
				continue
			}
			switch row.Class {
			case CoverageObserved:
				observationMissing = true
			case CoverageProved:
				if reading.identity != identity {
					continue
				}
				switch {
				case reading.state != sidePresent || reading.owner == "":
					field.Reason = "the observation did not prove this field"
				case row.WholeSet:
					field.Reason = "the presence check compares the set without matching individual entries"
				case reading.provedPaths[path]:
					return field, true
				case row.SelectedBy != "":
					field.Reason = "the presence check covers only the frozen selection"
				case row.ExplicitAddress:
					field.Reason = "the presence check proves a reached explicit address and cannot prove a wildcard bind"
				default:
					field.Reason = "the observation did not prove this field"
				}
			case CoverageUnobserved:
				if field.Reason == "projector not built" && row.Reason != "" {
					field.Reason = row.Reason
				}
			}
		}
	}
	if observationMissing {
		field.Reason = "the observation did not return this field"
	}
	return field, false
}
