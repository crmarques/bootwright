package renderer

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: PACKAGES-31, PACKAGES-49, PACKAGES-50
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
	source.Files = append(source.Files, desiredstate.NewSourceFile("addon-bindings/edge.yaml", data))
	other := bytes.Replace(data, []byte("name: edge"), []byte("name: other"), 1)
	withSecond := func(input []byte) []desiredstate.SourceFile {
		return append(source.Files, desiredstate.NewSourceFile("addon-bindings/other.yaml", input))
	}
	var failure *diagnostics.Failure
	if _, err := blueprint.Resolve(t.Context(), withSecond(other), catalog); !errors.As(err, &failure) || len(failure.Diagnostics) != 1 || !strings.Contains(failure.Diagnostics[0].Message, "already reserved") {
		t.Fatalf("expected conflicting static reservations, got %+v", failure)
	}
	other = bytes.ReplaceAll(other, []byte("192.0.2."), []byte("203.0.113."))
	other = bytes.ReplaceAll(other, []byte("bridge: br-"), []byte("bridge: br-other-"))
	source.Files = withSecond(other)
	b, err := blueprint.Resolve(t.Context(), source.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = plan.Build(b, &api.TargetSet{Kind: api.AddonBinding, Names: []string{"edge", "other"}}, false); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, binding := range b.Bindings {
		if binding.BindingRef != "edge" && binding.BindingRef != "other" {
			continue
		}
		run := b.Runs[binding.ID()]
		candidate, err := delivery.Prepare(b, binding, run.Package.Flow[0])
		if err != nil {
			t.Fatal(err)
		}
		if candidate.Path != "global-load-balancer-"+binding.BindingRef+"/clusters/"+binding.TargetName+"/proxy" {
			t.Fatal(candidate.Path)
		}
		admin := true
		manifests, err := Render(t.Context(), candidate, Profile{Access: api.ProjectAccess{Admin: &admin}, Helm: "/usr/bin/helm", Release: "global-load-balancer-" + binding.BindingRef + "-proxy", Version: "1.35.0", APIs: []string{"v1"}})
		if err != nil {
			t.Fatal(err)
		}
		ds := 0
		for _, m := range manifests {
			if m["kind"] == "DaemonSet" {
				metadata := m["metadata"].(map[string]any)
				if !strings.HasPrefix(metadata["namespace"].(string), "glb-"+binding.BindingRef+"--") {
					t.Fatal(metadata)
				}
				ds++
			}
		}
		if ds != 2 {
			t.Fatalf("got %d networks on %s", ds, binding.TargetName)
		}
		count++
	}
	if count != 4 {
		t.Fatalf("got %d targets", count)
	}
}
