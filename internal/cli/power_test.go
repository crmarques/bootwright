package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

type powerFixture struct {
	reading        providers.MachineState
	checkErr       error
	checks, writes int
	changeAt       int
	fail           bool
}

func (f *powerFixture) Check(context.Context, string) (providers.MachineState, error) {
	f.checks++
	if f.changeAt == f.checks {
		f.reading.Identity = "replaced"
	}
	return f.reading, f.checkErr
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

// Proves: MACHINES-41, MACHINES-58, MACHINES-63, MACHINES-64
func TestPowerFreshContext(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Local: offlineRunner{}, Out: &out, Err: &out}
	if code := app.Run(t.Context(), []string{"context", "init", "--default", "--yes", "--name", "trial", "--from-dir", "../../examples/cloud-platform/input-files"}); code != 0 {
		t.Fatal(out.String())
	}
	for _, s := range []string{"power stop --hard", "media eject", "bmc restart", "power start", "power restart", "check", "bmc info", "discover --yes"} {
		out.Reset()
		names := "ceph-dc2-03,ocp-west-01"
		args := append(strings.Fields("machine "+s), "--name", names)
		if code := app.Run(t.Context(), args); code == 0 || !strings.Contains(out.String(), "secrets.value-missing") || !strings.Contains(out.String(), "Machine/"+strings.Split(names, ",")[0]) {
			t.Fatal(s, code, out.String())
		}
		if (s == "check" || s == "bmc info" || s == "discover --yes") && !strings.Contains(out.String(), "Machine/ocp-west-01") {
			t.Fatal("skipped second machine", out.String())
		}
	}
}

// Proves: MACHINES-44, MACHINES-63, OUTPUT-13
func TestCheckBatch(t *testing.T) {
	var out, stderr bytes.Buffer
	c := command{App: App{Out: &out, Err: &stderr}, path: "machine check", options: options{output: "json"}}
	bad := &powerFixture{checkErr: errors.New("untrusted native message")}
	good := &powerFixture{reading: providers.MachineState{Name: "second", Power: "off", Media: "none"}}
	err := c.checkMachines(t.Context(), []string{"first", "second"}, func(name string) (machineControl, error) {
		if name == "first" {
			return bad, nil
		}
		return good, nil
	})
	if c.report(err) != 1 || bad.checks != 1 || good.checks != 1 || bad.writes+good.writes != 0 || stderr.Len() != 0 || !strings.Contains(out.String(), "Machine/first") || !strings.Contains(out.String(), `"machine":"second"`) || strings.Contains(out.String(), "untrusted") {
		t.Fatal(out.String(), stderr.String())
	}
	out.Reset()
	c.output = "text"
	c.code = 0
	err = c.checkMachines(t.Context(), []string{"first", "second"}, func(name string) (machineControl, error) {
		return &powerFixture{reading: providers.MachineState{Name: name, Power: "off", Media: "none"}}, nil
	})
	if c.report(err) != 0 || !strings.Contains(out.String(), "POWER") || !strings.Contains(out.String(), "second") {
		t.Fatal(out.String(), stderr.String())
	}
}

// Proves: MACHINES-58, OUTPUT-13.
func TestDiscoveryBatch(t *testing.T) {
	for _, format := range []string{"text", "json", "yaml"} {
		var out bytes.Buffer
		c := command{App: App{Out: &out, Err: &out}, path: "machine discover", options: options{output: format, context: "trial"}}
		err := c.discoverMachines(t.Context(), "trial", "head", []string{"first", "second", "third", "fourth"}, func(_ context.Context, name string) (providers.Inventory, error) {
			switch name {
			case "first":
				return providers.Inventory{}, errors.New("machines.discovery-unavailable: Redfish storage incomplete")
			case "third":
				return providers.Inventory{}, errors.New("private provider error")
			}
			return providers.Inventory{Machine: name, Source: "Redfish", RequiresBlankInspection: name == "fourth"}, nil
		})
		if c.report(err) == 0 || !strings.Contains(out.String(), "Machine/first") || !strings.Contains(out.String(), "Machine/third") || !strings.Contains(out.String(), "bootwright machine bmc info --context trial --name first") || !strings.Contains(out.String(), "Redfish storage incomplete") || strings.Contains(out.String(), "private provider") || !strings.Contains(out.String(), "second") || !strings.Contains(out.String(), "fourth") {
			t.Fatal(format, out.String())
		}
		result := c.result.(map[string]any)
		rows := result["machines"].([]providers.Inventory)
		if len(rows) != 2 || rows[0].Machine != "second" || rows[1].Machine != "fourth" || result["requiresBlankInspection"] != true || result["source"] != "Redfish" {
			t.Fatal(result)
		}
	}
}

type resolvedBy struct{ next string }

func (r resolvedBy) Error() string {
	return "machines.discovery-unavailable: RAM inventory stopped: disk discovery stopped during private HTTPS media delivery (phase media-delivery)"
}
func (r resolvedBy) Next() string { return r.next }

// Proves: MACHINES-58.
func TestADiscoveryStopNamesTheCommandOfItsPhase(t *testing.T) {
	var out bytes.Buffer
	c := command{App: App{Out: &out, Err: &out}, path: "machine discover", options: options{output: "text", context: "trial"}}
	err := c.discoverMachines(t.Context(), "trial", "head", []string{"first"}, func(context.Context, string) (providers.Inventory, error) {
		return providers.Inventory{}, resolvedBy{"bootwright apply --context trial --kind ArtifactServer --name artifact-server"}
	})
	if c.report(err) == 0 || !strings.Contains(out.String(), "Machine/first — RAM inventory stopped") ||
		!strings.Contains(out.String(), "bootwright apply --context trial --kind ArtifactServer --name artifact-server") || strings.Contains(out.String(), "bmc info") {
		t.Fatal(out.String())
	}
}

// Proves: OUTPUT-7, OUTPUT-32, MACHINES-61.
func TestMachineProgress(t *testing.T) {
	for _, tt := range []struct{ path, verb, label string }{
		{"machine power start", "start", "Start"},
		{"machine power stop", "stop", "Stop"},
		{"machine power restart", "restart", "Restart"},
		{"machine media eject", "eject-media", "Eject media"},
		{"machine bmc restart", "restart-bmc", "Restart BMC"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			var out bytes.Buffer
			c := command{App: App{Out: &out, Err: &out}, path: tt.path, options: options{output: "text", yes: true}}
			power := "on"
			if tt.verb == "start" {
				power = "off"
			}
			first := &powerFixture{reading: providers.MachineState{Name: "a", Power: power, Media: "present"}}
			second := &powerFixture{reading: providers.MachineState{Name: "b", Power: power, Media: "present"}, fail: true}
			err := c.controlMachines(t.Context(), workspace.Context{}, "", &engine.State{}, []string{"a", "b"}, []machineControl{first, second}, tt.verb)
			if err == nil || first.writes != 1 || second.writes != 1 {
				t.Fatal(err, out.String())
			}
			for _, want := range []string{"  Progress", "[RUNNING]", "[1/2] Recheck Machine/a", "[2/2] Recheck Machine/b", "[1/2] " + tt.label + " Machine/a", "[DONE]", "[2/2] " + tt.label + " Machine/b", "[STOPPED]"} {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("missing %s in %s", want, out.String())
				}
			}
			if strings.Contains(out.String(), "\x1b") || strings.Count(out.String(), "  Progress") != 1 {
				t.Fatal(out.String())
			}
		})
	}
}

type slowBMC struct{ powerFixture }

func (b *slowBMC) Check(ctx context.Context, verb string) (providers.MachineState, error) {
	time.Sleep(time.Second)
	return b.powerFixture.Check(ctx, verb)
}

// Proves: MACHINES-63, MACHINES-64, OUTPUT-32.
func TestBoundedBMCRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := command{path: "machine bmc restart", options: options{output: "json", yes: true}}
		names := []string{"one", "two", "three", "four", "five"}
		var all []machineControl
		for _, n := range names {
			all = append(all, &slowBMC{powerFixture{reading: providers.MachineState{Name: n, Power: "off", Media: "none"}}})
		}
		all[4].(*slowBMC).changeAt = 2
		start := time.Now()
		err := c.controlMachines(parallel.WithLimit(t.Context(), 4), workspace.Context{}, "", &engine.State{}, names, all, "restart-bmc")
		if err == nil || !strings.Contains(err.Error(), "five") || time.Since(start) != 4*time.Second {
			t.Fatal(err, time.Since(start))
		}
		for _, ctrl := range all {
			if ctrl.(*slowBMC).writes != 0 {
				t.Fatal("reset before full recheck")
			}
		}
	})
}

type delayedControl struct{ powerFixture }

func (d *delayedControl) Change(ctx context.Context, verb string, hard bool, approved providers.MachineState) (providers.MachineState, error) {
	time.Sleep(time.Second)
	return d.powerFixture.Change(ctx, verb, hard, approved)
}

// Proves: PLAN-23, MACHINES-64.
func TestPowerWriteLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, limit := range []int{1, 2, 3} {
			c := command{path: "machine power stop", options: options{yes: true, output: "json"}}
			names := []string{"one", "two", "three"}
			var controls []machineControl
			for _, name := range names {
				controls = append(controls, &delayedControl{powerFixture{reading: providers.MachineState{Name: name, Power: "on"}}})
			}
			start := time.Now()
			err := c.controlMachines(parallel.WithLimit(t.Context(), limit), workspace.Context{}, "", &engine.State{}, names, controls, "stop")
			if err != nil || time.Since(start) != time.Duration(4-limit)*time.Second {
				t.Fatal(limit, err, time.Since(start))
			}
			for i, r := range c.result.(map[string]any)["machines"].([]providers.MachineState) {
				if r.Name != names[i] || r.Power != "off" {
					t.Fatal("unordered result", r)
				}
			}
		}
	})
}

// Proves: MACHINES-44, MACHINES-S29, CLI-23
func TestBMCInfoDisplay(t *testing.T) {
	render := func(drives []providers.BMCDrive) string {
		t.Helper()
		var out bytes.Buffer
		c := command{App: App{Out: &out}, path: "machine bmc info"}
		rows := []providers.BMCInfo{{Machine: "node", Power: "off", Media: "unknown", Storage: "reported", Drives: drives}}
		text, err := c.render(map[string]any{"machines": rows})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	wide := render([]providers.BMCDrive{
		{Protocol: "SAS", Media: "SSD", Identity: "reported", HotspareType: "Dedicated", BMCStatus: providers.BMCStatus{State: "Disabled", Health: "Warning", Rollup: "missing"}},
		{Protocol: "unrecognized", Media: "empty", Identity: "placeholder", HotspareType: "missing", BMCStatus: providers.BMCStatus{State: "missing", Health: "OK", Rollup: "missing"}},
	})
	for _, want := range []string{"Machine identity unchecked", "node", "off", "Dedicated", "Disabled", "Warning", "missing"} {
		if !strings.Contains(wide, want) {
			t.Fatal(wide)
		}
	}
	// Too wide for the default width: each drive is stacked with labelled fields.
	var stacked []string
	for _, line := range strings.Split(wide, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && (fields[0] == "Protocol" || fields[0] == "Media" || fields[0] == "Identity") {
			stacked = append(stacked, fields[1])
		}
	}
	if strings.Join(stacked, " ") != "SAS SSD reported unrecognized empty placeholder" {
		t.Fatal(wide)
	}
	narrow := render([]providers.BMCDrive{
		{Protocol: "SAS", Media: "SSD", Identity: "reported", HotspareType: "None", BMCStatus: providers.BMCStatus{State: "Enabled", Health: "OK", Rollup: "OK"}},
		{Protocol: "OEM", Media: "empty", Identity: "missing", HotspareType: "missing", BMCStatus: providers.BMCStatus{State: "missing", Health: "OK", Rollup: "missing"}},
	})
	for _, want := range []string{"PROTOCOL", "MEDIA", "IDENTITY", "HOT SPARE"} {
		if !strings.Contains(narrow, want) {
			t.Fatal(narrow)
		}
	}
	found := 0
	for _, line := range strings.Split(narrow, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && fields[0] == "node" && (fields[1] == "1" || fields[1] == "2") {
			want := map[string][]string{"1": {"SAS", "SSD", "reported"}, "2": {"OEM", "empty", "missing"}}[fields[1]]
			if fields[2] != want[0] || fields[3] != want[1] || fields[4] != want[2] {
				t.Fatalf("drive row %q", line)
			}
			found++
		}
	}
	if found != 2 {
		t.Fatal(narrow)
	}
}
