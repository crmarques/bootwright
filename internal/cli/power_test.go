package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

type powerFixture struct {
	reading        providers.MachineState
	checks, writes int
	changeAt       int
	fail           bool
}

func (f *powerFixture) Check(context.Context, string) (providers.MachineState, error) {
	f.checks++
	if f.changeAt == f.checks {
		f.reading.Identity = "replaced"
	}
	return f.reading, nil
}
func (f *powerFixture) Reservation() (workspace.MachineClaim, bool) {
	return workspace.MachineClaim{}, false
}
func (f *powerFixture) Change(_ context.Context, _ string, _ bool, seen providers.MachineState) (providers.MachineState, error) {
	f.writes++
	if f.fail {
		return seen, errors.New("safety.unknown-state")
	}
	seen.Power = "off"
	return seen, nil
}

// Proves: MACHINES-61, MACHINES-64, SAFETY-4, SAFETY-19, SAFETY-22, SAFETY-47
func TestPowerApproval(t *testing.T) {
	for _, cluster := range []string{"CephCluster/test", "OpenShiftCluster/test"} {
		for _, verb := range []string{"stop", "restart"} {
			state := &engine.State{Records: map[string]engine.Record{cluster: {Object: cluster, Identity: "uid", Needs: []string{"Machine/b"}}}}
			if verb == "restart" {
				state.Records[cluster+"/join/b"] = engine.Record{Object: cluster, Action: "join", Needs: []string{"Machine/b"}}
				state.Records[cluster] = engine.Record{Object: cluster, Identity: "uid"}
			}
			m := []providers.MachineState{{Name: "a", Power: "on", Identity: "first"}, {Name: "b", Power: "on", Identity: "second"}}
			c := command{path: "machine power " + verb, options: options{hard: true, yes: true, dry: true, output: "json"}, takesAccept: true}
			run := func() error { return c.reviewPower("owner", "head", state, m, map[string]any{}) }
			if err := run(); err != nil {
				t.Fatal(err)
			}
			effects := c.result.(map[string]any)["effects"].([]map[string]any)
			if len(effects) != 1 || effects[0]["cluster"] != cluster || effects[0]["object"] != "Machine/b" || effects[0]["class"] != "data-loss" {
				t.Fatal(effects)
			}
			id := c.operationInfo.AcceptanceID
			c.dry = false
			if err := run(); err == nil || !strings.Contains(err.Error(), "safety.acceptance-required") {
				t.Fatal("yes accepted", err)
			}
			c.accept = id
			if err := run(); err != nil {
				t.Fatal(err)
			}
			m[0].Identity = "swapped"
			if run() == nil {
				t.Fatal("changed ordinary target accepted")
			}
			c.hard = false
			if run() == nil {
				t.Fatal("changed force accepted")
			}
			c.accept = ""
			if err := run(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Proves: MACHINES-45, SAFETY-4, SAFETY-20
func TestPowerMediaAcceptance(t *testing.T) {
	c := command{path: "machine media eject", takesAccept: true, options: options{yes: true, dry: true, output: "json"}}
	m := []providers.MachineState{{Name: "node", Identity: "id", Media: "present", Unrecorded: true, MediaDigest: strings.Repeat("a", 64)}}
	run := func() error { return c.reviewPower("owner", "head", &engine.State{}, m, map[string]any{}) }
	if err := run(); err != nil {
		t.Fatal(err)
	}
	id := c.operationInfo.AcceptanceID
	c.dry = false
	if run() == nil {
		t.Fatal("yes ejected unrecorded image")
	}
	c.accept = id
	if err := run(); err != nil {
		t.Fatal(err)
	}
	m[0].MediaDigest = strings.Repeat("b", 64)
	if run() == nil {
		t.Fatal("reused acceptance after media swap")
	}
	m[0].Unrecorded = false
	c.accept = ""
	if err := run(); err != nil {
		t.Fatal(err)
	}
}

// Proves: MACHINES-42, MACHINES-63, MACHINES-64
func TestPowerRecheckBatch(t *testing.T) {
	c := command{path: "machine power stop", options: options{yes: true, output: "json"}}
	names := []string{"first", "second"}
	a := &powerFixture{reading: providers.MachineState{Name: names[0], Power: "on", Identity: "a"}}
	b := &powerFixture{reading: providers.MachineState{Name: names[1], Power: "on", Identity: "b"}, changeAt: 2}
	run := func() error {
		return c.controlMachines(t.Context(), workspace.Context{}, "head", &engine.State{}, names, []machineControl{a, b}, "stop")
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "second") || a.writes+b.writes != 0 {
		t.Fatal(err, a, b)
	}
	b.fail = true
	if err := run(); err == nil || !c.finished || a.writes != 1 || b.writes != 1 {
		t.Fatal(err, a, b)
	}
	if c.result.(map[string]any)["machines"].([]providers.MachineState)[0].Power != "off" {
		t.Fatal("lost earlier result")
	}
}

// Proves: MACHINES-41, MACHINES-63, MACHINES-64
func TestPowerFreshContext(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Local: offlineRunner{}, Out: &out, Err: &out}
	if code := app.Run(t.Context(), []string{"context", "init", "--default", "--yes", "--name", "trial", "--from-dir", "../../examples/cloud-platform/input-files"}); code != 0 {
		t.Fatal(out.String())
	}
	for _, s := range []string{"power stop --hard", "media eject", "bmc restart", "power start", "power restart", "check"} {
		out.Reset()
		names := "ceph-dc2-03,ocp-west-01"
		if s == "check" {
			names = "ocp-west-01"
		}
		args := append(strings.Fields("machine "+s), "--name", names)
		if code := app.Run(t.Context(), args); code == 0 || !strings.Contains(out.String(), "secrets.missing") || !strings.Contains(out.String(), "Machine/"+strings.Split(names, ",")[0]) {
			t.Fatal(s, code, out.String())
		}
	}
}
