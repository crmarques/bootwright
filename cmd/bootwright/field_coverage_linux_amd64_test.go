//go:build linux && amd64

package main

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/dnsserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/infrastructureservices/ntpserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/proxy"
	"github.com/crmarques/bootwright/internal/infrastructureservices/registry"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
)

func realizedCoverageKinds(t *testing.T, resolver capabilityResolver) map[string]map[api.Kind]bool {
	t.Helper()
	kinds := map[string]map[api.Kind]bool{}
	for _, bound := range resolver {
		kinds[bound.kind+"/"+bound.implementation] = map[api.Kind]bool{api.Kind(bound.kind): true}
	}
	for _, name := range slices.Sorted(maps.Keys(exampleDirectories(t))) {
		if name == refusedExample {
			continue
		}
		state, _ := compileAcceptance(t, exampleDirectory(t, name))
		for _, bound := range resolver {
			for _, identity := range bound.capability.Claimed(state.Effective()) {
				kind, _, _ := strings.Cut(identity, "/")
				kinds[bound.kind+"/"+bound.implementation][api.Kind(kind)] = true
			}
		}
	}
	return kinds
}

var inertCoveragePaths = sync.OnceValue(func() map[api.Kind][]string {
	paths := map[api.Kind][]string{}
	for _, field := range api.ClassifiedFields() {
		if field.Class == api.FieldInert {
			path := strings.ReplaceAll(strings.Join(field.Path, "."), ".[]", "[]")
			paths[field.Kind] = append(paths[field.Kind], path)
		}
	}
	return paths
})

type authoredPaths struct {
	fields          map[string]bool
	leaves          map[string]bool
	localReferences map[string]string
	namedKeys       map[string]bool
	namedLists      map[string]bool
}

func schemaCoveragePaths(kind api.Kind) authoredPaths {
	paths := authoredPaths{
		fields: map[string]bool{}, leaves: map[string]bool{},
		localReferences: map[string]string{}, namedKeys: map[string]bool{}, namedLists: map[string]bool{},
	}
	schema := api.Schema(kind)
	if schema == nil {
		return paths
	}
	paths.fields["metadata.labels"], paths.leaves["metadata.labels"] = true, true
	addCoveragePaths(paths, "spec", schema)
	delete(paths.fields, "spec")
	delete(paths.leaves, "spec")
	return paths
}

func addCoveragePaths(paths authoredPaths, path string, shape *api.Shape) {
	paths.fields[path] = true
	if shape != nil && shape.Scope != nil && len(shape.Scope.Owner) == 0 && len(shape.Scope.Entries) != 0 {
		paths.localReferences[path] = "spec." + strings.Join(shape.Scope.Entries, ".")
	}
	switch {
	case shape != nil && shape.Type == api.Mapping && !shape.Open && len(shape.Fields) != 0:
		for _, field := range shape.Fields {
			addCoveragePaths(paths, path+"."+field.Name, field.Shape)
		}
	case shape != nil && shape.Type == api.Sequence && shape.NameKey != "" && shape.Element != nil:
		if !strings.Contains(path, "[]") {
			paths.namedLists[path] = true
			paths.namedKeys[path+"[]."+shape.NameKey] = true
		}
		addCoveragePaths(paths, path+"[]", shape.Element)
	default:
		paths.leaves[path] = true
	}
}

func coversAuthoredPath(row, leaf string) bool {
	return row == leaf || strings.HasPrefix(leaf, row+".") || strings.HasPrefix(leaf, row+"[]")
}

func TestEveryRealizedFieldHasOneCoverageClass(t *testing.T) {
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	kinds := realizedCoverageKinds(t, resolver)
	proved := map[string]lifecycle.FieldCoverage{
		baremetal.Implementation:    {Path: "spec.hardware.nics[].macAddress", WholeSet: true},
		installation.Implementation: {Path: "spec.network.addresses[].address", SelectedBy: "spec.network.installAddressRef"},
	}
	for _, bound := range resolver {
		binding := bound.kind + "/" + bound.implementation
		t.Run(binding, func(t *testing.T) {
			fields := bound.capability.FieldCoverage()
			if proof := proved[bound.implementation]; proof.Path != "" && !slices.ContainsFunc(fields, func(row lifecycle.FieldCoverage) bool {
				return row.Kind == api.Machine && row.Path == proof.Path && row.Class == lifecycle.CoverageProved && row.SelectedBy == proof.SelectedBy && row.WholeSet == proof.WholeSet
			}) {
				t.Errorf("Machine %s needs its proved coverage row", proof.Path)
			}
			byKind := map[api.Kind][]lifecycle.FieldCoverage{}
			for _, row := range fields {
				byKind[row.Kind] = append(byKind[row.Kind], row)
				kinds[binding][row.Kind] = true
			}
			for _, kind := range slices.Sorted(maps.Keys(kinds[binding])) {
				checkFieldCoverage(t, kind, schemaCoveragePaths(kind), byKind[kind])
			}
		})
	}
}

func checkFieldCoverage(t *testing.T, kind api.Kind, paths authoredPaths, rows []lifecycle.FieldCoverage) {
	t.Helper()
	covered := map[string]int{}
	seen := map[string]bool{}
	inert := inertCoveragePaths()[kind]
	for _, row := range rows {
		if !paths.fields[row.Path] {
			t.Errorf("%s %s is outside the authored schema", kind, row.Path)
		}
		if seen[row.Path] {
			t.Errorf("%s %s is classified more than once", kind, row.Path)
		}
		seen[row.Path] = true
		for _, path := range inert {
			if coversAuthoredPath(row.Path, path) || coversAuthoredPath(path, row.Path) {
				t.Errorf("%s %s restates the schema's inert field %s", kind, row.Path, path)
			}
		}
		if row.SelectedBy != "" {
			list := paths.localReferences[row.SelectedBy]
			if row.Class != lifecycle.CoverageProved || row.WholeSet || row.EveryEntry || list == "" ||
				strings.Count(row.Path, "[]") != 1 || !strings.HasPrefix(row.Path, list+"[].") {
				t.Errorf("%s %s selects its proved list entry through invalid reference %q", kind, row.Path, row.SelectedBy)
			}
		}
		if row.WholeSet && (row.Class != lifecycle.CoverageProved || row.EveryEntry || strings.Count(row.Path, "[]") != 1) {
			t.Errorf("%s %s declares set proof outside a proved list field", kind, row.Path)
		}
		if row.ExplicitAddress && (row.Class != lifecycle.CoverageProved || row.Path != "spec.bindAddress") {
			t.Errorf("%s %s declares an explicit-address proof outside a proved bind address", kind, row.Path)
		}
		if row.EveryEntry {
			list, _, named := strings.Cut(row.Path, "[].")
			if row.Class != lifecycle.CoverageProved || !named || !paths.namedLists[list] || strings.Count(row.Path, "[]") != 1 {
				t.Errorf("%s %s declares a per-entry proof outside a proved named-list field", kind, row.Path)
			}
		}
		if row.Class == lifecycle.CoverageProved && strings.Contains(row.Path, "[]") && row.SelectedBy == "" && !row.WholeSet && !row.EveryEntry && !paths.namedKeys[row.Path] {
			t.Errorf("%s %s needs a selected-entry or set proof", kind, row.Path)
		}

		switch row.Class {
		case lifecycle.CoverageObserved:
			if !paths.leaves[row.Path] || row.Check != "" || row.Reason != "" {
				t.Errorf("%s %s must be one observed leaf without a check or reason", kind, row.Path)
			}
		case lifecycle.CoverageProved:
			if !paths.leaves[row.Path] || row.Check == "" {
				t.Errorf("%s %s must be one proved leaf with a stop code", kind, row.Path)
			}
		case lifecycle.CoverageUnobserved:
			if row.Reason == "" || row.Check != "" {
				t.Errorf("%s %s needs an unobserved reason and no stop code", kind, row.Path)
			}
		default:
			t.Errorf("%s %s has an unknown coverage class %q", kind, row.Path, row.Class)
		}
		for leaf := range paths.leaves {
			if row.Path == leaf || row.Class == lifecycle.CoverageUnobserved && coversAuthoredPath(row.Path, leaf) {
				covered[leaf]++
			}
		}
	}
	for _, leaf := range slices.Sorted(maps.Keys(paths.leaves)) {
		if slices.ContainsFunc(inert, func(path string) bool { return coversAuthoredPath(path, leaf) }) {
			continue
		}
		if count := covered[leaf]; count != 1 {
			t.Errorf("%s %s has %d coverage classes, want one", kind, leaf, count)
		}
	}
}

func TestEveryProvedRowNamesAStopItsCheckRaises(t *testing.T) {
	catalogs := map[string][]diagnostics.Stop{
		artifactserver.Implementation:      artifactserver.Stops(),
		dnsserver.Implementation:           managedservice.Stops(),
		ntpserver.Implementation:           managedservice.Stops(),
		proxy.Implementation:               managedservice.Stops(),
		registry.Implementation:            managedservice.Stops(),
		agentinstall.InstallImplementation: agentinstall.Stops(),
		baremetal.Implementation:           baremetal.Stops(),
		installation.Implementation:        installation.Stops(),
	}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, bound := range resolver {
		for _, row := range bound.capability.FieldCoverage() {
			if row.Class == lifecycle.CoverageProved && !slices.ContainsFunc(catalogs[bound.implementation], func(stop diagnostics.Stop) bool {
				return stop.Code == row.Check
			}) {
				t.Errorf("%s/%s %s %s names %q outside the binding's stop catalog", bound.kind, bound.implementation, row.Kind, row.Path, row.Check)
			}
		}
	}
}

func TestTheFieldCoverageGoldenListsEveryRow(t *testing.T) {
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	kinds := realizedCoverageKinds(t, resolver)
	var lines []string
	for _, bound := range resolver {
		binding := bound.kind + "/" + bound.implementation
		for _, row := range bound.capability.FieldCoverage() {
			kinds[binding][row.Kind] = true
			line := fmt.Sprintf("%s %s %s %s", binding, row.Kind, row.Path, row.Class)
			if row.Check != "" {
				line += " " + row.Check
			}
			if row.SelectedBy != "" {
				line += " selected by " + row.SelectedBy
			}
			if row.WholeSet {
				line += " whole set"
			}
			if row.ExplicitAddress {
				line += " explicit address"
			}
			if row.EveryEntry {
				line += " every entry"
			}
			if row.Reason != "" {
				line += " " + row.Reason
			}
			lines = append(lines, line)
		}
		for kind := range kinds[binding] {
			for _, path := range inertCoveragePaths()[kind] {
				lines = append(lines, fmt.Sprintf("%s %s %s inert by API schema", binding, kind, path))
			}
		}
	}
	slices.Sort(lines)
	if *update {
		if err := os.MkdirAll("testdata/coverage", 0o755); err != nil {
			t.Fatal(err)
		}
	}
	matchesTextGolden(t, "coverage/fields", []byte(strings.Join(lines, "\n")+"\n"))
}
