package cli

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: DESTROY-20, BINDINGS-6, APPLY-17
func TestLifecycleAcceptedRetention(t *testing.T) {
	g := newGoldenRun(t)
	g.setup()
	ctx := t.Context()
	g.do(0, "apply", "--yes")
	active, err := g.app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	head, files, err := active.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding := []byte("apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: profile\n\nspec:\n  addon:\n    name: tuned-profile\n    version: 0.1.0\n\n  targets:\n    kind: Machine\n    names:\n      - controller\n\n  inputs:\n    values:\n      profile: throughput-performance\n")
	with := append(files, desiredstate.NewSourceFile("profile.yaml", binding))
	pkgs, err := g.app.Store.PackagesContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(ctx, with, pkgs)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, &api.TargetSet{Kind: api.AddonBinding, Names: []string{"profile"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	step := p.Steps[len(p.Steps)-1]
	if step.Binding == nil {
		t.Fatal(step.ID)
	}
	next, err := active.Update(ctx, head, with, "declare")
	if err != nil {
		t.Fatal(err)
	}
	s.Records[step.ID] = engine.Record{Object: step.Object, Request: step.Request, Action: step.Action, Needs: step.Needs, Identity: step.ID, Creator: "apply", Outcome: "done", Recipe: &step, Commit: next, Sources: map[string]string{"blueprint": next}}
	if err = active.Save(s); err != nil {
		t.Fatal(err)
	}
	if _, err = active.Update(ctx, next, files, "deselect"); err != nil {
		t.Fatal(err)
	}
	g.do(0, "destroy", "--undeclared", "--kind", "AddonBinding", "--name", "profile", "--disposition", "retain", "--yes")
	s, err = active.Records()
	if err != nil || s.Records[step.ID].Disposition != "retain" {
		t.Fatal(err)
	}
	g.fixture.writes = 0
	g.fixture.creator = ""
	g.do(0, "apply", "--dry-run")
	if !strings.Contains(g.out.String(), step.ID) {
		t.Error("accepted retained run missing from rebuild plan")
	}
	if !strings.Contains(g.out.String(), `"decision":"create"`) {
		t.Fatal("missing rebuild")
	}
	s.Records[step.ID].Recipe.PackageDigest = "changed"
	if err = active.Save(s); err != nil {
		t.Fatal(err)
	}
	g.out.Reset()
	if code := g.app.Run(ctx, []string{"apply", "--yes"}); code == 0 || g.fixture.writes != 0 {
		t.Fatal("changed retained recipe allowed an effect", code)
	}
}
