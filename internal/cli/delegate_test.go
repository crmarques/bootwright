package cli

import (
	"bytes"
	"context"
	"os/user"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Exercise admission up to the credential boundary with real context IDs,
// policy storage, Git commits and applied records. No keyring or SSH server.
func TestDelegatedAdmission(t *testing.T) {
	ctx := t.Context()
	src, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "lab", src.Files)
	if err != nil {
		t.Fatal(err)
	}
	c := command{App: App{Store: store}, options: options{context: active.Name}, path: "machine exec"}
	b, head, err := c.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	state := &engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("a", 32), Plan: graph, Complete: true}, Records: map[string]engine.Record{}}
	for _, s := range graph.Steps {
		if !slices.Contains([]string{"Machine/ocp-east-01", "Machine/ocp-east-02", "OpenShiftCluster/ocp-east"}, s.ID) {
			continue
		}
		state.Records[s.ID] = engine.Record{Object: s.Object, Action: s.Action, Commit: head, Outcome: "done", Identity: s.ID, Request: s.Request, Immutable: s.Immutable}
	}
	for _, o := range b.Objects {
		if o.Identity() != "OpenShiftCluster/ocp-east" {
			continue
		}
		r := state.Records[o.Identity()]
		for _, n := range o.Spec.(*api.OpenShiftClusterSpec).Nodes {
			r.Receipts = append(r.Receipts, engine.Receipt{Kind: "Node", Name: n.FQDN, UID: n.Name, Basis: r.Identity})
		}
		state.Records[o.Identity()] = r
	}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	docs, err := api.Decode([]byte(`apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata:
  name: support

spec:
  grants:
    - name: diagnostics
      subjects:
        - user: root
      targets:
        - kind: Machine
          names:
            - ocp-east-01
        - kind: Machine
          selector:
            matchLabels:
              support: allowed
      remoteUser: core
      exec:
        commands:
          - - /usr/bin/uptime
`))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ReplacePolicy(active, &docs[0]); err != nil {
		t.Fatal(err)
	}
	if u, e := user.Lookup("nobody"); e == nil && u.Uid != "0" {
		spec := docs[0].Spec.(*api.SessionAccessPolicySpec)
		spec.Grants[0].Subjects[0].User = u.Username
		if err = store.ReplacePolicy(active, &docs[0]); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		app := App{Store: store, Out: &out, Err: &out}
		args := strings.Fields("access check --context lab --user nobody --kind Machine --name ocp-east-01 --action exec -o json -- /usr/bin/uptime")
		if code := app.Run(ctx, args); code != 0 || !strings.Contains(out.String(), "diagnostics") || strings.Contains(out.String(), "uptime") {
			t.Fatalf("check: %d %s", code, out.String())
		}
		out.Reset()
		if code := app.Run(ctx, append(args, "--help")); code != 3 || strings.Contains(out.String(), "uptime") {
			t.Fatalf("mismatch: %d %s", code, out.String())
		}
		spec.Grants[0].Subjects[0].User = "root"
		if err = store.ReplacePolicy(active, &docs[0]); err != nil {
			t.Fatal(err)
		}
	}
	check := func(a workspace.Context, allowed bool, names []string, args ...string) {
		t.Helper()
		var logged []string
		c.delegate = &delegation{account: privilege.Account{Name: "root"}, audit: func(_ context.Context, path, machine, grant, outcome string) error {
			if path != c.path || grant != "diagnostics" || outcome != "admitted" {
				t.Fatal("unexpected audit")
			}
			logged = append(logged, machine)
			return nil
		}}
		err := c.admit(ctx, a, b, names, args)
		if allowed && (err != nil || !c.delegate.admitted || !slices.Equal(logged, names)) || !allowed && (err != denied || c.delegate.admitted || len(logged) > 0) {
			t.Fatalf("admission %v %v: %v, logged %v", names, args, err, logged)
		}
	}
	const cmd = "/usr/bin/uptime"
	one := []string{"ocp-east-01"}
	both := []string{"ocp-east-01", "ocp-east-02"}
	check(active, true, one, cmd)
	check(active, false, one, cmd, "-p")
	check(active, false, one)
	check(active, false, both, cmd)
	if c.deniedTarget != both[1] {
		t.Fatal("wrong denied machine")
	}
	other := active
	other.ID = "ctx-" + strings.Repeat("f", 32)
	check(other, false, one, cmd)
	for i, f := range src.Files {
		if f.Path() == "infra/machines/ocp-east/machine-02.yaml" {
			src.Files[i] = desiredstate.NewSourceFile(f.Path(), bytes.Replace(f.Bytes(), []byte("\nspec:"), []byte("  labels:\n    support: allowed\n\nspec:"), 1))
		}
	}
	next, err := active.Update(ctx, head, src.Files, "Add support label")
	if err != nil || next == head {
		t.Fatal("missing draft", err)
	}
	b, _, err = c.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	check(active, false, both, cmd)
	check(active, true, one, cmd)
	// A later verified apply records the new selection.
	graph, err = plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range graph.Steps {
		if s.ID == "Machine/ocp-east-02" {
			r := state.Records[s.ID]
			r.Commit, r.Request, r.Immutable = next, s.Request, s.Immutable
			state.Records[s.ID] = r
		}
	}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	check(active, true, both, cmd)
	const cluster = "OpenShiftCluster/ocp-east"
	r := state.Records[cluster]
	r.Receipts = nil
	state.Records[cluster] = r
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	check(active, false, one, cmd)
}
