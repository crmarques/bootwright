package main

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestArtifactPublishersWaitForTheirServerWithoutItsMirrorFill(t *testing.T) {
	t.Parallel()
	cases := map[string][]string{
		"lab-baremetal+erase":          {"os-install-metal-01", "os-package-tree-rhel-9-8", "physical-erase-metal-erase"},
		"lab-physical+agent-preflight": {"cluster-media-physical", "os-disk-discovery-physical-01"},
	}
	for fixture, publishers := range cases {
		t.Run(fixture, func(t *testing.T) {
			need := reconciliation.BlockDefinition{Kind: string(api.ArtifactServer), Object: "lab-artifacts", Family: infrastructureservices.MirrorFillFamily}
			requireExactMirrorWaits(t, fixture, need, publishers, "artifact-server-lab-artifacts")
		})
	}
}

func TestMirrorReadersWaitForOnlyTheServerAndFillTheyRead(t *testing.T) {
	t.Parallel()
	t.Run("controller clients", func(t *testing.T) {
		need := reconciliation.BlockDefinition{Kind: string(api.ArtifactServer), Object: "mirror-artifacts", Family: "unrelated-artifact-work"}
		requireExactMirrorWaits(t, "lab-sno-mirror-host", need, []string{"controller-mirrored-clients"}, "artifact-server-mirror-artifacts", "mirror-files-lab-sno-mirror-host")
	})
	t.Run("container image pullers", func(t *testing.T) {
		need := reconciliation.BlockDefinition{Kind: string(api.Registry), Object: "mirror-registry", Family: "unrelated-registry-work"}
		requireExactMirrorWaits(t, "lab-rhel-mirror-host", need, []string{"dns-lab-dns", "machine-rhel-01"}, "registry-mirror-registry", "mirror-images-lab-rhel-mirror-host")
	})
}

func requireExactMirrorWaits(t *testing.T, fixture string, extra reconciliation.BlockDefinition, consumers []string, prerequisites ...string) {
	t.Helper()
	state, _ := compileAcceptance(t, corpusSources(t, fixture))
	definitions := productionDefinitions(t, state, strings.ReplaceAll(fixture, "+", "-"))
	extra.ID = "unrelated-mirror-operation"
	resolved, err := reconciliation.ResolveRequirements(append(definitions, extra))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for _, consumer := range consumers {
		index := slices.IndexFunc(resolved, func(block reconciliation.BlockDefinition) bool { return block.ID == consumer })
		if index < 0 {
			t.Errorf("the plan has no %s", consumer)
			continue
		}
		waits := resolved[index].Dependencies
		if slices.Contains(waits, extra.ID) {
			t.Errorf("%s waits for unrelated work on %s/%s: %v", consumer, extra.Kind, extra.Object, waits)
		}
		for _, prerequisite := range prerequisites {
			if !slices.Contains(waits, prerequisite) {
				t.Errorf("%s does not wait for %s: %v", consumer, prerequisite, waits)
			}
		}
	}
}
