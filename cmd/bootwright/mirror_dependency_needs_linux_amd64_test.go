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
			need := reconciliation.ObjectRef{Kind: string(api.ArtifactServer), Object: "lab-artifacts", Family: infrastructureservices.MirrorFillFamily}
			requireExactMirrorWaits(t, fixture, need, publishers, "artifact-server-lab-artifacts")
		})
	}
}

func TestMirrorReadersWaitForOnlyTheServerAndFillTheyRead(t *testing.T) {
	t.Parallel()
	t.Run("controller clients", func(t *testing.T) {
		need := reconciliation.ObjectRef{Kind: string(api.ArtifactServer), Object: "mirror-artifacts", Family: "unrelated-artifact-work"}
		requireExactMirrorWaits(t, "lab-sno-mirror-host", need, []string{"controller-mirrored-clients"}, "artifact-server-mirror-artifacts", "mirror-files-lab-sno-mirror-host")
	})
	t.Run("container image pullers", func(t *testing.T) {
		need := reconciliation.ObjectRef{Kind: string(api.Registry), Object: "mirror-registry", Family: "unrelated-registry-work"}
		requireExactMirrorWaits(t, "lab-rhel-mirror-host", need, []string{"dns-lab-dns", "machine-rhel-01"}, "registry-mirror-registry", "mirror-images-lab-rhel-mirror-host")
	})
}

func requireExactMirrorWaits(t *testing.T, fixture string, extra reconciliation.ObjectRef, consumers []string, prerequisites ...string) {
	t.Helper()
	state, _ := compileAcceptance(t, corpusSources(t, fixture))
	planned, err := planOffline(t, state, strings.ReplaceAll(fixture, "+", "-"))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for _, consumer := range consumers {
		block, found := planned.Plan.Block(consumer)
		if !found {
			t.Errorf("the plan has no %s", consumer)
			continue
		}
		for _, definition := range planned.Definitions {
			if definition.ID != consumer {
				continue
			}
			for _, need := range definition.Requires {
				if need.Kind == extra.Kind && need.Object == extra.Object &&
					(need.Family == "" || need.Family == reconciliation.EveryBlock || need.Family == extra.Family) {
					t.Errorf("%s waits for unrelated work on %s/%s through %+v", consumer, extra.Kind, extra.Object, need)
				}
			}
		}
		waits := block.Dependencies
		for _, prerequisite := range prerequisites {
			if !slices.Contains(waits, prerequisite) {
				t.Errorf("%s does not wait for %s: %v", consumer, prerequisite, waits)
			}
		}
	}
}
