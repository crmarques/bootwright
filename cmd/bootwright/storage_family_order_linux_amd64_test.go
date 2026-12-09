package main

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

func storageOrderClass(t *testing.T, block reconciliation.Block, family string) string {
	t.Helper()
	if !strings.HasPrefix(family, "storage-") {
		return ""
	}
	if family != ceph.CoreFamily {
		return strings.TrimPrefix(family, "storage-")
	}
	request, err := ceph.DecodeRequest(block.Request)
	if err != nil {
		t.Fatalf("%s: %v", block.ID, err)
	}
	if request.Service != nil {
		return request.Service.Type + " unit"
	}
	if request.Action == "pool" && block.Kind == "CephObjectGateway" {
		return "gateway zone pool"
	}
	return request.Action
}

func storageOrderRows(t *testing.T) map[string]string {
	t.Helper()
	// The base corpus has fronted NFS and monitoring on separate clusters.
	// Join them in one plan to witness the NFS unit's override prerequisite.
	const fronted = "libvirt-6-nodes-ceph-services"
	sources := editedExample(t, fronted, exampleEdit{
		"storage/cluster.yaml", "  services:\n",
		"  services:\n    - service_type: prometheus\n\n      placement:\n        count: 1\n\n",
	}, exampleEdit{
		"storage/cluster.yaml", "  images:\n",
		"  images:\n    prometheus:\n      base: cp.icr.io/cp/synthetic/prometheus\n      version: qualification-placeholder\n\n",
	})
	state, _ := compileAcceptance(t, sources)
	plan, err := planOffline(t, state, fronted+"-monitored")
	if err != nil {
		t.Fatalf("the monitored NFS plan refuses: %v", diagnostics.Of(err))
	}
	corpus := append(plannedCorpus(t), plannedInput(fronted+"-monitored", state, plan))
	order := map[string]map[string]bool{}
	for _, input := range corpus {
		families := corpusFamilies(input)
		classes := map[string]string{}
		for _, block := range input.plan.Plan.Blocks {
			classes[block.ID] = storageOrderClass(t, block, families[block.ID])
		}
		for _, block := range input.plan.Plan.Blocks {
			class := classes[block.ID]
			if class == "" {
				continue
			}
			if order[class] == nil {
				order[class] = map[string]bool{}
			}
			for _, dependency := range block.Dependencies {
				if prerequisite := classes[dependency]; prerequisite != "" {
					order[class][prerequisite] = true
				}
			}
		}
	}
	rows := map[string]string{}
	for block, waits := range order {
		cells := []string{}
		for _, prerequisite := range slices.Sorted(maps.Keys(waits)) {
			cells = append(cells, "`"+prerequisite+"`")
		}
		value := strings.Join(cells, ", ")
		if value == "" {
			value = "none"
		}
		rows["`"+block+"`"] = value
	}
	return rows
}

func TestTheStorageFamilyOrderTableMatchesTheFrozenGraphBothWays(t *testing.T) {
	t.Parallel()
	got := storageOrderRows(t)
	rows := markdownTable(t, "../../specs/ceph.md", "## Storage family order", []string{"Block", "Waits for", "Why", "Condition"})
	seen := map[string]bool{}
	for _, row := range rows {
		block := row["Block"]
		if seen[block] {
			t.Errorf("the storage family order repeats %s", block)
		}
		seen[block] = true
		if waits, planned := got[block]; !planned || waits != row["Waits for"] {
			t.Errorf("%s lists %s, the frozen graphs hold %s", block, row["Waits for"], waits)
		}
		if row["Why"] == "" || row["Condition"] == "" {
			t.Errorf("%s lacks an ordering reason or condition", block)
		}
	}
	for _, block := range slices.Sorted(maps.Keys(got)) {
		if !seen[block] {
			t.Errorf("%s waits for %s, which the storage family order omits", block, got[block])
		}
	}
}
