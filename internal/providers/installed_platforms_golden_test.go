package providers

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

// The bare-metal and KubeVirt clusters of the example keep the plan digests
// and installer inputs that the build before the vSphere platform recorded, so
// a done record of that build plans unchanged and a resume rebuilds the same
// inputs. Rewrite: ./scripts/go test ./internal/providers -run TestInstalledPlatformsGolden -update
//
// Proves: OPENSHIFT-60, OPENSHIFT-21
func TestInstalledPlatformsGolden(t *testing.T) {
	rt := platformRuntime(t)
	var names []string
	for _, o := range rt.b.Objects {
		if o.Kind == api.OpenShiftCluster {
			names = append(names, o.Metadata.Name)
		}
	}
	slices.Sort(names)
	var out bytes.Buffer
	for _, name := range names {
		spec := rt.index["OpenShiftCluster/"+name].Spec.(*api.OpenShiftClusterSpec)
		if spec.EffectivePlatform(spec.AllVSphereNodes(rt.index)) == api.PlatformVSphere {
			continue
		}
		s := rt.steps["OpenShiftCluster/"+name]
		record := engine.Record{Outcome: "done", Request: s.Request, Immutable: s.Immutable, Initial: s.Initial}
		docs, err := rt.documents(name)
		if err != nil {
			t.Fatal(name, err)
		}
		raw, err := json.Marshal(object{"request": record.Request, "immutable": record.Immutable, "initial": record.Initial, "inputs": digest([]any{docs.install, docs.agent, docs.manifests})})
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString(name + " " + string(raw) + "\n")
	}
	if !strings.Contains(out.String(), "ocp-east") || !strings.Contains(out.String(), "hub-east") {
		t.Fatalf("the example lost its bare-metal or KubeVirt cluster:\n%s", out.String())
	}
	path := filepath.Join("testdata", "install-config", "installed-platforms.golden")
	if *update {
		if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if !bytes.Equal(want, out.Bytes()) {
		t.Errorf("an installed cluster would plan or rebuild differently\n--- golden\n%s\n--- got\n%s", want, out.String())
	}
}
