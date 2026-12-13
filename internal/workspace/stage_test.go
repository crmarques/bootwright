package workspace

import (
	"bytes"
	"maps"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestStageLayerCommits(t *testing.T) {
	ctx := t.Context()
	src, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(ctx, src.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	c, err := (Store{Root: t.TempDir(), Account: "operator"}).Init(ctx, "lab", src.Files)
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state, err := c.Records()
	if err != nil {
		t.Fatal(err)
	}
	branches := map[string]string{}
	for _, o := range b.Objects {
		if repo, ok := o.Spec.(*api.GitRepositorySpec); ok {
			branches[o.Metadata.Name] = repo.Branch
		}
	}
	stage := func() (*LayerStage, map[string]string) {
		t.Helper()
		pins, err := c.Pins(ctx, b.Objects, p, head)
		if err != nil {
			t.Fatal(err)
		}
		_, result, err := c.StageLayers(ctx, b, p, pins, state)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(result.Close)
		return result, pins
	}
	first, withoutTrust := stage()
	first.Pending = []string{"waiting"}
	if first.Install(ctx, c) == nil {
		t.Fatal("published with a pending delivery input")
	}
	if _, err = c.Generate(b.Objects, []string{"internal-ca-bundle"}, false, false); err != nil {
		t.Fatal(err)
	}
	_, withTrust := stage()
	if !maps.Equal(withoutTrust, withTrust) {
		t.Fatal("keyring contents changed Git seeds")
	}
	existing, ok, err := c.Layer(ctx, "management", branches["management"])
	if err != nil || ok {
		t.Fatal("preview advanced branch", err)
	}
	marker := desiredstate.NewSourceFile("README.md", []byte("preserve me"))
	if _, err = existing.InitLayer(ctx, branches["management"], []desiredstate.SourceFile{marker}, "operator"); err != nil {
		t.Fatal(err)
	}
	next, proposed := stage()
	repeat, pins := stage()
	if len(next.Files) != 5 || !maps.Equal(proposed, pins) || len(repeat.Pending) != 0 {
		t.Fatalf("unstable proposal %v %v %d %v", proposed, pins, len(next.Files), repeat.Pending)
	}
	if err = next.Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err = repeat.Install(ctx, c); err == nil {
		t.Fatal("accepted a stale proposal")
	}
	current, heads := stage()
	if len(current.Files) != 0 || !maps.Equal(proposed, heads) {
		t.Fatal("reseeded or changed content")
	}
	files, err := existing.Files(ctx, heads["management"])
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Path() == marker.Path() && bytes.Equal(file.Bytes(), marker.Bytes()) {
			return
		}
	}
	t.Fatal("operator content lost")
}
