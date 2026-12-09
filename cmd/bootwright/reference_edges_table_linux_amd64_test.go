package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	machineEdgeHeading = "### Machine and service edges"
	clusterEdgeHeading = "### Cluster and add-on edges"
	storageEdgeHeading = "### Storage edges"
)

type declaredReferenceEdge struct {
	edgeRow
	rules []string
}

func declaredReferenceEdges(t *testing.T) []declaredReferenceEdge {
	t.Helper()
	edges := map[string]declaredReferenceEdge{}
	for _, binding := range buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}) {
		declarer, declared := binding.capability.(lifecycle.NeedDeclarer)
		if !declared {
			t.Fatalf("%s declares no need classes", binding.implementation)
		}
		for _, class := range declarer.NeedClasses() {
			for _, kind := range class.Kinds {
				row := edgeRow{family: binding.family, kind: kind, target: class.Target, targetFamily: class.Provision}
				key := row.key()
				edge, found := edges[key]
				if !found {
					edge.edgeRow = row
				}
				edge.paths = append(edge.paths, class.Fields...)
				if class.Rule != "" {
					edge.rules = append(edge.rules, class.Rule)
				}
				edges[key] = edge
			}
		}
	}
	keys := make([]string, 0, len(edges))
	for key := range edges {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	out := make([]declaredReferenceEdge, 0, len(keys))
	for _, key := range keys {
		edge := edges[key]
		slices.Sort(edge.paths)
		slices.Sort(edge.rules)
		edge.paths = slices.Compact(edge.paths)
		edge.rules = slices.Compact(edge.rules)
		if len(edge.paths) == 0 && len(edge.rules) == 0 {
			t.Errorf("%s declares neither a reference field nor a rule", key)
		}
		out = append(out, edge)
	}
	return out
}

func referenceEdgeHeading(family string) string {
	switch {
	case strings.HasPrefix(family, "storage-"):
		return storageEdgeHeading
	case strings.HasPrefix(family, "cluster-"), family == "addon-instance", family == "substrate-host":
		return clusterEdgeHeading
	default:
		return machineEdgeHeading
	}
}

func referenceEdgeTable(edges []declaredReferenceEdge, heading string) []string {
	type row struct {
		family, requires, namedBy string
	}
	var order []row
	kinds := map[row][]string{}
	for _, edge := range edges {
		if referenceEdgeHeading(edge.family) != heading {
			continue
		}
		fields := make([]string, 0, len(edge.paths)+1)
		for _, path := range edge.paths {
			fields = append(fields, "`"+path+"`")
		}
		if len(edge.rules) != 0 {
			fields = append(fields, strings.Join(edge.rules, " or "))
		}
		key := row{edge.family, "`" + edge.target + "` from `" + edge.targetFamily + "`", strings.Join(fields, ", ")}
		if _, found := kinds[key]; !found {
			order = append(order, key)
		}
		kinds[key] = append(kinds[key], "`"+edge.kind+"`")
	}
	lines := []string{"| Block | Requires | Named by |", "| --- | --- | --- |"}
	for _, key := range order {
		lines = append(lines, "| `"+key.family+"` "+strings.Join(kinds[key], ", ")+" | "+key.requires+" | "+key.namedBy+" |")
	}
	return lines
}

func TestTheReferenceEdgesTablesAreGeneratedFromTheDeclarations(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(reconciliationSpec)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	edges := declaredReferenceEdges(t)
	changed := false
	for _, heading := range []string{machineEdgeHeading, clusterEdgeHeading, storageEdgeHeading} {
		start := slices.Index(lines, heading)
		if start < 0 || slices.Contains(lines[start+1:], heading) {
			t.Fatalf("%s must hold exactly one %q heading", reconciliationSpec, heading)
		}
		first := start + 2
		if first >= len(lines) || !strings.HasPrefix(lines[first], "|") {
			t.Fatalf("%s: %q holds no table", reconciliationSpec, heading)
		}
		end := first
		for end < len(lines) && strings.HasPrefix(lines[end], "|") {
			end++
		}
		want := referenceEdgeTable(edges, heading)
		if got := lines[first:end]; !slices.Equal(got, want) {
			if *update {
				lines = slices.Concat(lines[:first], want, lines[end:])
				changed = true
				continue
			}
			t.Errorf("%s: %q differs from the need classes the build declares; rerun with -update:\n%s", reconciliationSpec, heading, lineDiff(strings.Join(got, "\n")+"\n", strings.Join(want, "\n")+"\n"))
		}
	}
	if changed {
		if err := os.WriteFile(reconciliationSpec, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
