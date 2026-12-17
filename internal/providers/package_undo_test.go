package providers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type undoRunner struct {
	jobs []runner.PackageJob
}

func (u *undoRunner) Package(_ context.Context, j runner.PackageJob) (map[string][]byte, error) {
	if j.Observe {
		return map[string][]byte{"observation": []byte("present")}, nil
	}
	u.jobs = append(u.jobs, j)
	return nil, nil
}

// Proves: PACKAGES-25, PACKAGES-56
func TestPackageUndoWaitsForTheRevertedStep(t *testing.T) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "lab", trackedExample(t, "cloud-platform"))
	if err != nil {
		t.Fatal(err)
	}
	head, err := active.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now, err := (&runtime{active: active, store: store}).historical(ctx, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	var recipe plan.Step
	for _, s := range now.steps {
		if s.FlowStep == "policies" {
			recipe = s
			break
		}
	}
	if recipe.Reverts == "" {
		t.Fatal("the example has no node network policies step")
	}
	pkg, err := now.packageStep(recipe)
	if err != nil || pkg.step.Ansible.Undo != "ansible/undo.yaml" {
		t.Fatal("not the shipped policies step", err)
	}
	run := &undoRunner{}
	play := &playStep{packageStep: pkg, runner: run}
	play.jobs = func(_ context.Context, _ plan.Step, _ engine.Record, observe bool, recorded map[string][]byte) (runner.PackageJob, error) {
		return runner.PackageJob{Book: "ansible/record.yaml", Observe: observe, Recorded: recorded, Outputs: []string{"policies"}, Kubeconfig: []byte("synthetic-kubeconfig")}, nil
	}
	s := plan.Step{ID: recipe.ID, Object: recipe.Object, Action: "remove", Request: recipe.Request, PackageDigest: recipe.PackageDigest}
	r := engine.Record{Action: "ansible", Object: recipe.Object, Recipe: &recipe, Request: recipe.Request, Commit: head, Creator: "install", Attempt: 1, Identity: play.runID() + "/policies", Outcome: "retiring", Disposition: "remove"}
	if err = active.SaveOutputs(recipe.ID, attempt(r), map[string][]byte{"policies": []byte(`[{"name":"storage"}]`)}); err != nil {
		t.Fatal(err)
	}
	review := retirementReview{Context: "context", Step: s.ID, ClusterID: "cluster", Request: s.Request, Disposition: "remove", Checked: time.Now(), Expires: time.Now().Add(time.Minute), Exclusive: true, ConsumersStopped: true}
	d := packageUndo{
		directRetirement: directRetirement{owner: "context", review: func() (retirementReview, error) { return review, nil }, access: func(context.Context) (cluster, error) { return cluster{&testCluster{}, "cluster"}, nil }},
		play:             play,
	}
	var undoer engine.Undoer = d
	if undoer.Undo() != "ansible/undo.yaml" {
		t.Fatal("the removal lists no undo", undoer.Undo())
	}

	bridges := recipe
	bridges.ID, bridges.FlowStep, bridges.Reverts = recipe.Reverts, "bridges", ""
	withdrawn := engine.Record{Object: recipe.Object, Recipe: &bridges, Request: bridges.Request, Commit: head, Creator: "install", Disposition: "remove", Outcome: "removed"}
	state, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	state.Last = &engine.Operation{ID: "op-" + strings.Repeat("d", 32), Plan: &plan.Plan{}}
	state.Records = map[string]engine.Record{recipe.ID: r, recipe.Reverts: {Object: recipe.Object, Recipe: &bridges, Commit: head, Creator: "install", Outcome: "retiring"}}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	if err = d.Remove(ctx, s, r); !errors.Is(err, retirementBlocked) || len(run.jobs) != 0 {
		t.Fatal("ran the undo while the policies were still delivered", err, run.jobs)
	}

	delete(state.Records, recipe.Reverts)
	state.Retired = map[string][]engine.Record{recipe.Reverts: {withdrawn}}
	stale := withdrawn
	stale.Commit = "other"
	for _, prior := range []engine.Record{stale, {Recipe: &bridges, Commit: head, Disposition: "detach", Outcome: "removed"}} {
		state.Retired[recipe.Reverts] = []engine.Record{prior}
		if err = active.Save(state); err != nil {
			t.Fatal(err)
		}
		if err = d.Remove(ctx, s, r); !errors.Is(err, retirementBlocked) || len(run.jobs) != 0 {
			t.Fatal("ran the undo after another withdrawal", prior, err)
		}
	}

	state.Retired[recipe.Reverts] = []engine.Record{withdrawn}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	if err = d.Remove(ctx, s, r); err != nil {
		t.Fatal(err)
	}
	if len(run.jobs) != 1 {
		t.Fatal("undo runs", len(run.jobs))
	}
	j := run.jobs[0]
	if j.Book != "ansible/undo.yaml" || j.Observe || j.Outputs != nil || string(j.Kubeconfig) != "synthetic-kubeconfig" || string(j.Recorded["policies"]) != `[{"name":"storage"}]` {
		t.Fatalf("undo job %+v", j)
	}
}
