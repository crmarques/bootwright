package cli

import (
	"bytes"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func kindSelection(t *testing.T, kind, names string, state *engine.State) (map[string]plan.Step, error) {
	t.Helper()
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, path: "destroy", options: options{kind: kind, name: names}}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}}
	if err := c.checkRetirement(); err != nil {
		return nil, err
	}
	p, err := c.retirementSelection(b, state)
	if err != nil {
		return nil, err
	}
	steps := map[string]plan.Step{}
	for _, s := range p.Steps {
		steps[s.ID] = s
	}
	return steps, nil
}

// Proves: DESTROY-57, DESTROY-S14
func TestDestroyKindQualifiedNamesSelectAcrossKinds(t *testing.T) {
	failed := func(object, action string, needs ...string) engine.Record {
		return engine.Record{Object: object, Action: action, Needs: needs, Creator: "apply", Request: action, Attempt: 1, Outcome: "failed"}
	}
	state := &engine.State{Records: map[string]engine.Record{
		"Machine/node-1":         failed("Machine/node-1", "provision"),
		"Machine/node-2":         failed("Machine/node-2", "provision"),
		"Machine/spare":          failed("Machine/spare", "provision"),
		"OpenShiftCluster/ocp-a": failed("OpenShiftCluster/ocp-a", "install", "Machine/node-1", "Machine/node-2"),
	}}
	mixed, err := kindSelection(t, "", "Machine/spare,OpenShiftCluster/ocp-a", state)
	if err != nil {
		t.Fatal(err)
	}
	machines, err := kindSelection(t, "Machine", "spare", state)
	if err != nil {
		t.Fatal(err)
	}
	clusters, err := kindSelection(t, "OpenShiftCluster", "ocp-a", state)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(machines, clusters)
	if !reflect.DeepEqual(mixed, machines) {
		t.Fatal("qualified names planned other steps than one kind at a time", mixed, machines)
	}
	if _, err = kindSelection(t, "Machine", "node-1,node-2", state); err == nil || !strings.HasPrefix(err.Error(), "destroy.in-use") {
		t.Fatal("members were removed under their cluster", err)
	}
	together, err := kindSelection(t, "", "Machine/node-1,OpenShiftCluster/ocp-a,Machine/node-2", state)
	if err != nil || !slices.Equal(slices.Sorted(maps.Keys(together)), []string{"Machine/node-1", "Machine/node-2", "OpenShiftCluster/ocp-a"}) {
		t.Fatal("a cluster and its members were not selected together", together, err)
	}
	if _, err = kindSelection(t, "", "Machine/absent", state); err == nil || !strings.HasPrefix(err.Error(), "cli.unknown-object") {
		t.Fatal("an unknown qualified name was accepted", err)
	}
}

// Proves: DESTROY-57
func TestDestroyKindQualifiedNamesUsage(t *testing.T) {
	for _, o := range []options{
		{kind: "Machine", name: "OpenShiftCluster/ocp-a"},
		{kind: "Machine", name: "node-1,Machine/node-2"},
		{name: "ocp-a"},
		{name: "Machine/node-1,ocp-a"},
		{name: "Machine/"},
		{name: "/node-1"},
		{name: "Machine/node-1/inventory"},
		{name: "Unknown/node-1"},
		{name: "Machine/node-1", all: true},
		{selector: "role=worker"},
		{name: "Machine/node-1", disposition: "remove"},
		{name: "Machine/node-1,AddonBinding/tools", target: "ocp-a", disposition: "remove"},
	} {
		c := &command{path: "destroy", options: o}
		if err := errors.Join(c.checkRetirement(), c.checkDisposition()); !errors.Is(err, usage) {
			t.Fatalf("%+v: %v", o, err)
		}
	}
	for _, o := range []options{
		{name: "Machine/node-1,OpenShiftCluster/ocp-a"},
		{name: "Machine/node-1", undeclared: true},
		{name: "AddonBinding/tools,Machine/node-1", disposition: "remove"},
		{name: "AddonBinding/tools", target: "ocp-a", disposition: "remove"},
		{kind: "Machine", name: "node-1,node-2"},
	} {
		for _, path := range []string{"destroy", "forget"} {
			if path == "forget" && o.disposition != "" {
				continue
			}
			c := &command{path: path, options: o}
			if err := errors.Join(c.checkRetirement(), c.checkDisposition()); err != nil {
				t.Fatalf("%s %+v: %v", path, o, err)
			}
		}
	}
}

// Proves: DESTROY-58
func TestReplanRefusalNamesRetainedContent(t *testing.T) {
	c := &command{path: "destroy", options: options{kind: "Machine", name: "node-1"}}
	c.context = "lab"
	missed := &engine.Uncovered{Operation: "op-52", Steps: []string{"Machine/node-2/inventory", "OpenShiftCluster/ocp-a"}, Objects: []string{"Machine/node-2", "OpenShiftCluster/ocp-a"}}
	p := &plan.Plan{Steps: []plan.Step{{ID: "Machine/node-1", Object: "Machine/node-1"}}}
	var remedy engine.Remedy
	if err := c.coverMissed(missed, p); !errors.As(err, &remedy) || remedy.Next != "bootwright destroy --context lab --name Machine/node-1,Machine/node-2,OpenShiftCluster/ocp-a --dry-run" || !strings.HasPrefix(err.Error(), "apply.replan-required: ") {
		t.Fatal(err, remedy.Next)
	}
	missed.Objects = append(missed.Objects, "Secret/login")
	if err := c.coverMissed(missed, p); !errors.As(err, &remedy) || remedy.Next != "bootwright operation resume --context lab --id op-52 --dry-run" || !strings.Contains(err.Error(), "no removal selects Secret/login") {
		t.Fatal(err, remedy.Next)
	}
}

// Proves: DESTROY-58, DESTROY-57, DESTROY-55
func TestReplanRefusalNamesTheRemovalOfBothKinds(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: &timeFixture{t: t}, Out: &out, Err: &out}
	run := func(args ...string) int {
		t.Helper()
		out.Reset()
		return app.Run(t.Context(), append(args, "-o", "json"))
	}
	if run("context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes") != 0 || run("context", "use", "--name", "test") != 0 || run("apply", "--yes") != 0 {
		t.Fatal(out.String())
	}
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"Machine/controller", "NTPServer/time"} {
		rec, ok := state.Records[id]
		if !ok {
			t.Fatal("no record", id, state.Records)
		}
		rec.Outcome = "failed"
		state.Records[id] = rec
	}
	state.Last.Complete = false
	unfinished := state.Last.ID
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"destroy", "forget"} {
		next := "bootwright " + verb + " --context test --name Machine/controller,NTPServer/time --dry-run"
		if run(verb, "--kind", "NTPServer", "--name", "time", "--dry-run") == 0 || !strings.Contains(out.String(), "apply.replan-required") || !strings.Contains(out.String(), `"next":["`+next+`"]`) {
			t.Fatal("the refusal does not name the removal of both kinds", verb, out.String())
		}
	}
	out.Reset()
	if app.Run(t.Context(), []string{"destroy", "--kind", "NTPServer", "--name", "time", "--dry-run"}) == 0 || !strings.Contains(out.String(), "bootwright destroy --context test --name Machine/controller,NTPServer/time --dry-run") {
		t.Fatal("the text refusal does not name the removal", out.String())
	}
	if code := run("destroy", "--name", "NTPServer/time,Machine/controller", "--dry-run"); code != 0 || !strings.Contains(out.String(), unfinished) {
		t.Fatal("a selection of both kinds did not supersede the unfinished apply", code, out.String())
	}
	if code := run("destroy", "--kind", "Machine", "--name", "NTPServer/time", "--dry-run"); code == 0 || !strings.Contains(out.String(), "cli.usage") {
		t.Fatal("a qualified name with --kind was accepted", out.String())
	}
}
