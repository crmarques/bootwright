package renderer

import (
	"bytes"
	"os"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: PACKAGES-49, PACKAGES-50
func TestGlobalLoadBalancerSeeds(t *testing.T) {
	source, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/global-load-balancer/binding.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The synthetic platform names its administrative repository infra-basic.
	data = bytes.Replace(data, []byte("repositoryRef: clusters-lifecycle"), []byte("repositoryRef: infra-basic"), 1)
	source.Files = append(source.Files, desiredstate.NewSourceFile("addon-bindings/global-load-balancer.yaml", data))
	b, err := blueprint.Resolve(t.Context(), source.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = plan.Build(b, &api.TargetSet{Kind: api.AddonBinding, Names: []string{"global-load-balancer"}}, false); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, binding := range b.Bindings {
		if binding.BindingRef != "global-load-balancer" {
			continue
		}
		run := b.Runs[binding.ID()]
		candidate, err := delivery.Prepare(b, binding, run.Package.Flow[0])
		if err != nil {
			t.Fatal(err)
		}
		admin := true
		manifests, err := Render(t.Context(), candidate, Profile{Access: api.ProjectAccess{Admin: &admin}, Helm: "/usr/bin/helm", Release: "edge", Version: "1.35.0", APIs: []string{"v1"}})
		if err != nil {
			t.Fatal(err)
		}
		ds := 0
		for _, m := range manifests {
			if m["kind"] == "DaemonSet" {
				ds++
			}
		}
		if ds != 2 {
			t.Fatalf("got %d networks on %s", ds, binding.TargetName)
		}
		count++
	}
	if count != 2 {
		t.Fatalf("got %d targets", count)
	}
}
