package cli

import (
	"context"

	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-47
func TestDestroyUsesPinnedRemovalPolicy(t *testing.T) {
	ctx := t.Context()
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: offlineRunner{}}, path: "destroy", options: options{kind: "Machine", name: "ceph-dc1-01"}}
	data, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	active, err := c.Store.Init(ctx, "test", data.Files)
	if err != nil {
		t.Fatal(err)
	}
	head, err := active.Head(ctx)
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
	p, err := plan.Build(b, &api.TargetSet{Kind: api.Machine, Names: []string{c.name}}, false)
	if err != nil {
		t.Fatal(err)
	}
	last := p.Steps[len(p.Steps)-1]
	pins := map[string]string{}
	for _, s := range p.Steps {
		if name, ok := strings.CutPrefix(s.Object, "Secret/"); ok {
			// Only the version identifiers are needed to construct an offline driver.
			pins[name], err = active.Set(name, &api.SecretSpec{Type: "token"}, "", "", []byte("fixture"), "", false)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	rec := engine.Record{Object: last.Object, Request: last.Request, Needs: last.Needs, Action: last.Action, Commit: head, Identity: "fixture", Creator: "apply", Outcome: "done", Pins: pins}
	st := &engine.State{Records: map[string]engine.Record{last.ID: rec}}
	for i, f := range data.Files {
		if strings.HasSuffix(f.Path(), "ceph-stretch/machine-01.yaml") {
			data.Files[i] = desiredstate.NewSourceFile(f.Path(), []byte(strings.ReplaceAll(string(f.Bytes()), "onRemoval: metadataClear", "onRemoval: retain")))
		}
	}
	next, err := active.Update(ctx, head, data.Files, "test policy")
	if err != nil || next == head {
		t.Fatal(err)
	}
	b, err = blueprint.Resolve(ctx, data.Files, pkgs)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range b.Objects {
		if o.Identity() == last.ID {
			t.Log("current disk policy", o.Spec.(*api.MachineSpec).Hardware.DataDisks[0].OnRemoval)
		}
	}
	// Isolate driver binding from consumer discovery. No driver action or observation is run.
	run := &engine.Retirement{State: st, Drivers: map[string]engine.Driver{}, Check: map[string]func(context.Context, engine.Record) error{}}
	var effects []map[string]any
	var moved []engine.Rebind
	if err = c.removal(ctx, active, rec, plan.Step{ID: last.ID, Object: last.Object, Action: "destroy", Request: rec.Request}, run, &moved, b, &effects); err != nil {
		t.Fatal(err)
	}
	d := reflect.ValueOf(run.Drivers[last.ID])
	got := d.FieldByName("m").Elem().FieldByName("Hardware").Elem().FieldByName("DataDisks").Index(0).FieldByName("OnRemoval").String()
	if len(effects) < 2 || effects[1]["action"] != "retain" {
		t.Fatal(effects)
	}
	if got != "retain" {
		t.Errorf("removal driver still carries %s", got)
	}
}

// Proves: MACHINES-47
func TestRemovalMatchesDiskIdentities(t *testing.T) {
	h := &api.MachineHardware{RootDisk: &api.RootDisk{}, DataDisks: []api.DataDisk{{SerialNumber: "a"}, {SerialNumber: "b", OnRemoval: "metadataClear"}}}
	n := &api.MachineHardware{RootDisk: &api.RootDisk{}, DataDisks: []api.DataDisk{{SerialNumber: "b"}, {SerialNumber: "a", OnRemoval: "logicalOverwrite"}}}
	if matchPolicies(h, n) != nil || h.DataDisks[0].OnRemoval != "logicalOverwrite" || h.DataDisks[1].OnRemoval != "" {
		t.Fatal(h)
	}
	n.DataDisks[0].SerialNumber = "replacement"
	if matchPolicies(h, n) == nil {
		t.Fatal("accepted changed disks")
	}
}
