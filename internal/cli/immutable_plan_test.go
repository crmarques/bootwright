package cli

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: OBJECTS-28, PLAN-27
func TestPlatformImmutableDigests(t *testing.T) {
	ctx := t.Context()
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: offlineRunner{}}}
	data, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := c.Store.PackagesContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(ctx, data.Files, pkgs)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, s := range p.Steps {
		kind, _, _ := strings.Cut(s.Object, "/")
		if s.Immutable == "" && (kind == "CephPool" || kind == "NTPServer" || kind == "DNSServer" || kind == "CephRBDImage" || kind == "ArtifactServer" || kind == "Proxy" || kind == "CephFilesystem") {
			seen[kind]++
		}
	}
	if len(seen) > 0 {
		t.Errorf("blank immutable digest counts %v", seen)
	}
}
