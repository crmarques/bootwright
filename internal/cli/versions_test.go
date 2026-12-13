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
	for _, test := range []struct{ method, code string }{{"", "versions.rebuild-way-required"}, {"replay", "versions.release-not-accepted"}, {"direct", "compatibility.source-unknown"}} {
		buf.Reset()
		args := []string{"apply", "--context", "lab", "--kind", "OpenShiftCluster", "--name", "ocp-east", "--dry-run", "-o", "json"}
		if test.method != "" {
			args = append(args, "--release-rebuild", test.method)
		}
		code := app.Run(ctx, args)
		var doc document
		if code != 3 || json.Unmarshal(buf.Bytes(), &doc) != nil || len(doc.Diagnostics) == 0 || doc.Diagnostics[0].Code != test.code {
			t.Fatalf("method %q exit %d: %.600s", test.method, code, buf.String())
		}
		if test.method == "" {
			for _, value := range []string{"--release-rebuild direct", "--release-rebuild replay", "--kind 'OpenShiftCluster'", "4.22.27", "git repo log"} {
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
