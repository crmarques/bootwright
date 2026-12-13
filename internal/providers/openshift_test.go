package providers

import (
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func platformRuntime(t *testing.T) *runtime {
	t.Helper()
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return newRuntime(workspace.Context{Name: "test", ID: "test-id"}, b, &engine.Operation{Plan: p})
}

func TestInstallerDocuments(t *testing.T) {
	rt := platformRuntime(t)
	before := digest(rt.b.Objects)
	clusters := 0
	for _, o := range rt.b.Objects {
		switch spec := o.Spec.(type) {
		case *api.OpenShiftClusterSpec:
			clusters++
			name := o.Metadata.Name
			docs, err := rt.documents(name)
			if err != nil {
				t.Fatal(name, err)
			}
			if docs.rendezvous == "" || len(docs.nodes) != len(spec.Nodes) || docs.install["pullSecret"] != "" || len(docs.manifests) == 0 {
				t.Fatal("incomplete projection", name)
			}
			for _, node := range docs.nodes {
				if len(node.net.Interfaces) == 0 || node.net.Install == "" || pathValue(node.net.State, "dns-resolver.config.server") == nil {
					t.Fatal("incomplete network", node.host)
				}
			}
			if agent := spec.Install.Agent; agent != nil && agent.RedfishVirtualMedia != nil {
				if _, _, _, err := rt.mediaServer(agent.RedfishVirtualMedia.ArtifactServer); err != nil {
					t.Fatal(err)
				}
			}
		case *api.MachineSpec:
			if spec.OS.Install != nil {
				if _, err := rt.network(o.Metadata.Name); err != nil {
					t.Fatal(o.Metadata.Name, err)
				}
			}
		}
	}
	if clusters != 4 || before != digest(rt.b.Objects) {
		t.Fatal("missing cluster or mutated shared input")
	}
}
