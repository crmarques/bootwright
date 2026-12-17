package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestRebuildChoice(t *testing.T) {
	var buf bytes.Buffer
	app := App{Local: offlineRunner{}, Store: workspace.Store{Root: t.TempDir(), Account: "test"}, Out: &buf, Err: &buf}
	ctx := t.Context()
	src, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	active, err := app.Store.Init(ctx, "lab", src.Files)
	if err != nil {
		t.Fatal(err)
	}
	c := command{App: app, path: "apply"}
	c.context = active.Name
	b, _, err := c.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		if run.Binding.Addon.Name != "openshift-release" || run.Target.Metadata.Name != "ocp-east" {
			continue
		}
		first, err := delivery.Prepare(b, binding, run.Package.Flow[0])
		if err != nil {
			t.Fatal(err)
		}
		var files []desiredstate.SourceFile
		for path, data := range first.Files {
			if strings.HasSuffix(path, "/inputs.yaml") {
				data = bytes.ReplaceAll(data, []byte(run.Target.Spec.(*api.OpenShiftClusterSpec).Release.Version), []byte("4.22.27"))
			}
			files = append(files, desiredstate.NewSourceFile(path, data))
		}
		layer, _, err := active.Layer(ctx, binding.RepositoryRef, "main")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = layer.InitLayer(ctx, "main", files, "reviewed release"); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		method, code string
		exit         int
	}{{"", "versions.rebuild-way-required", 3}, {"replay", "versions.release-not-accepted", 1}, {"direct", "compatibility.source-unknown", 1}} {
		buf.Reset()
		args := []string{"apply", "--context", "lab", "--kind", "OpenShiftCluster", "--name", "ocp-east", "--dry-run", "-o", "json"}
		if test.method != "" {
			args = append(args, "--release-rebuild", test.method)
		}
		code := app.Run(ctx, args)
		var doc document
		if code != test.exit || json.Unmarshal(buf.Bytes(), &doc) != nil || len(doc.Diagnostics) == 0 || doc.Diagnostics[0].Code != test.code {
			t.Fatalf("method %q exit %d: %.600s", test.method, code, buf.String())
		}
		if test.method == "" {
			for _, value := range []string{"--release-rebuild direct", "--release-rebuild replay", "--kind 'OpenShiftCluster'", "4.22.27", "git log"} {
				if !strings.Contains(buf.String(), value) {
					t.Fatalf("missing %s in %s", value, buf.String())
				}
			}
		}
	}
	state, err := active.Records()
	if err != nil || state.Last != nil || len(state.Records) != 0 {
		t.Fatal("command changed operation state", err)
	}
}

func TestCandidateUsesCurrentCapabilities(t *testing.T) {
	ctx := t.Context()
	var buf bytes.Buffer
	app := App{Local: offlineRunner{}, Store: workspace.Store{Root: t.TempDir(), Account: "test"}, Out: &buf, Err: &buf}
	src, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	active, err := app.Store.Init(ctx, "lab", src.Files)
	if err != nil {
		t.Fatal(err)
	}
	c := command{App: app, path: "apply"}
	c.context = active.Name
	b, head, err := c.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"governance", "cluster-base", "management", "infra-basic", "platform"} {
		files, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/gitops-repos/"+repo)
		if err != nil {
			t.Fatal(err)
		}
		layer, _, err := active.Layer(ctx, repo, "main")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = layer.InitLayer(ctx, "main", files.Files, "layer"); err != nil {
			t.Fatal(err)
		}
	}
	graph, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	commits, err := active.Pins(ctx, b.Objects, graph, head)
	if err != nil {
		t.Fatal(err)
	}
	records := map[string]engine.Record{}
	for _, obj := range b.Objects {
		if spec, ok := obj.Spec.(*api.OpenShiftClusterSpec); ok {
			id := obj.Identity()
			records[id] = engine.Record{Outcome: "done", Identity: id, Receipts: []engine.Receipt{{Kind: "OpenShiftRelease", Basis: id, Name: spec.Release.Version, UID: "image"}, {Kind: "KubernetesAPI", Basis: id, Name: "v1", UID: "v1.35.0"}}}
		}
	}
	st := &engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("a", 32), Command: "apply", Complete: true, Plan: graph, Commit: head, Commits: commits}, Records: records}
	if err = active.Save(st); err != nil {
		t.Fatal(err)
	}
	repo := "cluster-base"
	files, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/gitops-repos/"+repo)
	if err != nil {
		t.Fatal(err)
	}
	var edited []desiredstate.SourceFile
	changed := false
	for _, f := range files.Files {
		data := f.Bytes()
		if strings.HasSuffix(f.Path(), "/ocp-east/release/inputs.yaml") {
			original := data
			data = bytes.ReplaceAll(data, []byte("4.22.22"), []byte("4.22.27"))
			changed = !bytes.Equal(original, data)
		}
		edited = append(edited, desiredstate.NewSourceFile(f.Path(), data))
	}
	layer, _, err := active.Layer(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	commits[repo], err = layer.Update(ctx, commits[repo], edited, "new target")
	if err != nil {
		t.Fatal(err)
	}

	if !changed {
		t.Fatal("expected a future release in the example")
	}
	var cr copyCheck
	err = checkCopies(ctx, app.Store, active, map[string]string{api.Blueprint: head, repo: commits[repo]}, repo, "", &cr)
	if err == nil || len(cr.Checks.Failures) == 0 {
		t.Fatal("candidate supplied its own live evidence")
	}
	for _, failure := range cr.Checks.Failures {
		if failure.Level != "plan" {
			t.Fatal("future target invalidated current rendering", failure)
		}
	}
	if len(cr.Checks.Renders) == 0 || cr.Checks.Tools["helm"].SHA256 == "" || cr.Checks.Tools["kustomize"].SHA256 == "" {
		t.Fatal("missing controller render evidence")
	}
	for _, step := range cr.plan.Steps {
		if (step.Action == "adopt" || step.Action == "reconcile") && cr.Checks.Renders[step.ID].Resources == "" {
			t.Fatal("missing handover evidence", step.ID)
		}
	}
}
