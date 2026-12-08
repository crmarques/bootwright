//go:build linux && amd64

package main

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

const blockFileExample = "libvirt-3-nodes-ceph-block-file"

// TestExampleBlockFilePlansAllBlocks plans the block and file example through
// the production capabilities: no capability refuses it, the core Ceph
// capability plans exactly its cluster, policy, three pools, RBD image,
// filesystem, subvolume and client blocks, and each resource block requires
// the object it builds on.
func TestExampleBlockFilePlansAllBlocks(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, blockFileExample))
	if refused := productionUnsupported(t, state); len(refused) != 0 {
		t.Fatalf("the capabilities refuse %+v", refused)
	}
	definitions := productionDefinitions(t, state, blockFileExample)
	if _, err := reconciliation.NewPlan(reconciliation.Apply, definitions); err != nil {
		t.Fatal(err)
	}
	core := map[string]reconciliation.BlockDefinition{}
	var ids []string
	for _, definition := range definitions {
		if definition.Implementation == ceph.Implementation {
			core[definition.ID] = definition
			ids = append(ids, definition.ID)
		}
	}
	slices.Sort(ids)
	want := []string{
		"ceph-client-rbd-canary", "ceph-cluster-ceph-lab", "ceph-filesystem-files", "ceph-policy-ssd-hosts",
		"ceph-pool-cephfs-data", "ceph-pool-cephfs-metadata", "ceph-pool-rbd-data", "ceph-rbd-rbd-disk", "ceph-service-ceph-lab-crash", "ceph-subvolume-docs",
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("the core Ceph capability plans %q, want %q", ids, want)
	}
	requires := map[string][]reconciliation.ObjectRef{
		"ceph-pool-rbd-data":    {{Kind: string(api.CephPlacementPolicy), Object: "ssd-hosts", Family: "storage-core"}},
		"ceph-rbd-rbd-disk":     {{Kind: string(api.CephPool), Object: "rbd-data", Family: "storage-core"}},
		"ceph-filesystem-files": {{Kind: string(api.CephPool), Object: "cephfs-metadata", Family: "storage-core"}, {Kind: string(api.CephPool), Object: "cephfs-data", Family: "storage-core"}},
		"ceph-subvolume-docs":   {{Kind: string(api.CephFilesystem), Object: "files", Family: "storage-core"}},
	}
	for id, refs := range requires {
		for _, ref := range refs {
			if !slices.Contains(core[id].Requires, ref) {
				t.Errorf("%s requires %v, want it to include %v", id, core[id].Requires, ref)
			}
		}
	}
}

// productionDefinitions plans state whole through the engine's one planning
// entry and returns the blocks the capabilities planned, before requirements
// resolve; a refusal fails the test.
func productionDefinitions(t *testing.T, state *compilation.State, name string) []reconciliation.BlockDefinition {
	t.Helper()
	planned, err := planOffline(t, state, name)
	if err != nil {
		t.Fatalf("%s: %+v", name, diagnostics.Of(err))
	}
	return planned.Definitions
}

func productionPlan(t *testing.T, state *compilation.State, name string) (reconciliation.Plan, error) {
	t.Helper()
	planned, err := planOffline(t, state, name)
	return planned.Plan, err
}
