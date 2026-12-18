package providers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
	"github.com/crmarques/bootwright/internal/workspace"
)

const resumeMarker = `{"context":"lab","machine":"guest"}`

// installBMC stands for the machine, its controller and the work area an
// interrupted attempt left: what the observation reads and what a
// continuation changes.
type installBMC struct {
	power, media                        string
	handoff, started, poweredOn, failed bool
	marker, request                     string
	done, lost                          bool
	resumes, observes                   []string
	host                                trust.HostKey
}

func (b *installBMC) evidence(j osJob) object {
	request := j.hash
	if b.request != "" {
		request = b.request
	}
	e := object{"request": request, "address": j.request["address"], "marker": b.marker, "power": b.power, "media": "", "private": true, "image": false, "postcondition": false,
		"resume": map[string]any{"handoff": b.handoff, "started": b.started, "poweredOn": b.poweredOn, "failed": b.failed, "media": b.media}}
	if b.done {
		e["hostKey"], e["power"], e["private"], e["postcondition"] = b.host.Type+" "+b.host.PublicKey, "On", false, true
		delete(e, "resume")
	}
	return e
}

type resumeRunner struct {
	*installBMC
	job osJob
}

func (f resumeRunner) Local(_ context.Context, bk runner.Book, _ any) ([]byte, error) {
	f.observes = append(f.observes, bk.Path)
	return json.Marshal(object{"evidence": f.evidence(f.job)})
}

func (f resumeRunner) Prepared(_ context.Context, _ runner.Book, vars any, record func([]byte) error) ([]byte, error) {
	values := vars.(object)["bootwright_os_install_values"].(object)
	mode, _ := values["resume"].(string)
	f.resumes = append(f.resumes, mode)
	if f.lost {
		f.handoff, f.started, f.poweredOn, f.power, f.media, f.lost = true, true, true, "On", "own", false
		return nil, errors.New("the command that ran the install died")
	}
	key, err := trust.ParseAuthorizedKey(values["hostKey"].(string))
	if err != nil {
		return nil, err
	}
	f.host, f.marker, f.done = key, resumeMarker, true
	if err = record([]byte(`{"marker":` + jsonString(resumeMarker) + `}`)); err != nil {
		return nil, err
	}
	return json.Marshal(object{"evidence": f.evidence(f.job)})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func resumeFixture(t *testing.T) (osInstall, *installBMC, journalMap, plan.Step) {
	t.Helper()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	job := osJob{pin: "pin", hash: strings.Repeat("b", 64), values: object{"marker": resumeMarker, "creator": ""}, parts: map[string][]byte{"fleetIdentity": []byte("fleet")}}
	job.request = object{"identity": object{"object": "guest"}, "address": "192.0.2.10"}
	bmc := &installBMC{power: "Off", media: "none"}
	journal := journalMap{}
	rt := &runtime{active: active, op: &engine.Operation{ID: "op-resume"}}
	d := osInstall{runtime: rt, name: "guest", domain: &domain{}, run: resumeRunner{bmc, job}, outputs: journal,
		m: &api.MachineSpec{Hardware: &api.MachineHardware{}}, profile: &api.MachineInstallProfileSpec{Installer: &api.OSInstaller{}},
		job: func(context.Context, plan.Step, engine.Record) (osJob, error) {
			j := job
			j.values = object{"marker": resumeMarker, "creator": ""}
			return j, nil
		}}
	s := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "provision", Request: "req"}
	return d, bmc, journal, s
}

func lostRecord() engine.Record {
	return engine.Record{Object: "Machine/guest", Action: "provision", Request: "req", Creator: "op-install", Operation: "op-install", Attempt: 1, Outcome: "unknown", ApprovedPin: "pin"}
}

func saveInstallKeys(t *testing.T, journal journalMap, s plan.Step, r engine.Record) {
	t.Helper()
	keys, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	keys["root"] = []byte("{}")
	journal[s.ID+"/installation@"+installAttempt(r)] = keys
}

// Proves: OS-70, OS-77, OS-48, SAFETY-57
func TestAnInterruptedInstallChoosesHowItContinues(t *testing.T) {
	for _, c := range []struct {
		name, power, media, marker, request  string
		handoff, started, on, proved, failed bool
		mode, why                            string
	}{
		{name: "installer still running", power: "On", media: "own", handoff: true, started: true, on: true, mode: "await"},
		{name: "installer powered off with media", power: "Off", media: "own", handoff: true, started: true, on: true, mode: "await"},
		{name: "media already ejected", power: "Off", media: "none", handoff: true, started: true, on: true, mode: "await"},
		{name: "root disk booted", power: "On", media: "none", handoff: true, started: true, on: true, mode: "answer"},
		{name: "handed but never powered on", power: "Off", media: "own", handoff: true, mode: "retry"},
		{name: "started but the power-on was never acknowledged", power: "Off", media: "own", handoff: true, started: true, mode: "retry"},
		{name: "on although the power-on was never acknowledged", power: "On", media: "own", handoff: true, started: true, why: "never acknowledged"},
		{name: "nothing handed", power: "Off", media: "none", mode: "retry"},
		{name: "installed system answers", power: "On", media: "none", handoff: true, started: true, on: true, marker: resumeMarker, mode: "installed"},
		{name: "proved and off", power: "Off", media: "none", proved: true, mode: "proved"},
		{name: "proved but on", power: "On", media: "none", proved: true, why: "not powered off"},
		{name: "foreign media", power: "On", media: "foreign", handoff: true, started: true, on: true, why: "did not insert"},
		{name: "unread media", power: "On", media: "unknown", handoff: true, started: true, on: true, why: "inserted media"},
		{name: "unread power", power: "", media: "own", handoff: true, started: true, on: true, why: "power state"},
		{name: "on before any start", power: "On", media: "own", handoff: true, why: "never started"},
		{name: "media without a hand-off", power: "Off", media: "own", why: "no hand-off"},
		{name: "another installation", power: "On", media: "none", handoff: true, started: true, on: true, marker: `{"context":"other"}`, why: "another installation"},
		{name: "installer failed and powered off with media", power: "Off", media: "own", handoff: true, started: true, on: true, failed: true, mode: "retry"},
		{name: "installer failed and media ejected", power: "Off", media: "none", handoff: true, started: true, on: true, failed: true, mode: "retry"},
		{name: "on after a recorded installer failure", power: "On", media: "none", handoff: true, started: true, on: true, failed: true, why: "its installer failed"},
		{name: "evidence of another request", power: "Off", media: "own", handoff: true, started: true, on: true, request: strings.Repeat("c", 64), why: "another installation request"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, bmc, journal, s := resumeFixture(t)
			r := lostRecord()
			saveInstallKeys(t, journal, s, r)
			if c.proved {
				journal[s.ID+"/marker@"+installAttempt(r)] = map[string][]byte{"marker": []byte(resumeMarker)}
			}
			bmc.power, bmc.media, bmc.marker, bmc.handoff, bmc.started, bmc.poweredOn, bmc.failed, bmc.request = c.power, c.media, c.marker, c.handoff, c.started, c.on, c.failed, c.request
			o, err := d.Observe(t.Context(), s, r)
			if c.mode != "" {
				if err != nil || o.State != "partial" || !o.Stopped || !o.RetrySafe || o.Continuation != c.mode || o.Pin != "pin" {
					t.Fatal("expected continuation", c.mode, o, err)
				}
				return
			}
			var remedy engine.Remedy
			if !errors.As(err, &remedy) || remedy.Next != "bootwright operation resume --context <context> --id op-resume" || !strings.Contains(o.Note, c.why) || o.State != "" {
				t.Fatal("an unprovable state must stay blocked and name what it found", o, err)
			}
		})
	}
}

// Proves: OS-70
func TestAnInstallThatSavedNoHostKeyRetriesFromTheStart(t *testing.T) {
	d, bmc, journal, s := resumeFixture(t)
	r := lostRecord()
	o, err := d.Observe(t.Context(), s, r)
	if err != nil || o.State != "partial" || o.Continuation != "retry" || o.Pin != "pin" || len(bmc.observes) != 0 {
		t.Fatal("an attempt that saved no host key published nothing and retries", o, err, bmc.observes)
	}
	r.Attempt, r.Continuation = 2, "retry"
	if err = d.Act(t.Context(), s, r); err != nil {
		t.Fatal(err)
	}
	if len(journal[s.ID+"/installation@"+installAttempt(r)]) == 0 || string(journal[s.ID+"/marker@"+installAttempt(r)]["marker"]) != resumeMarker || len(bmc.resumes) != 1 || bmc.resumes[0] != "retry" {
		t.Fatal("the retry must install under the first attempt's anchor", bmc.resumes, journal)
	}
}

// Proves: OS-71, OS-S6
func TestAContinuationActsOnlyOnTheStateItWasChosenFor(t *testing.T) {
	d, bmc, journal, s := resumeFixture(t)
	r := lostRecord()
	saveInstallKeys(t, journal, s, r)
	bmc.power, bmc.media, bmc.handoff, bmc.started, bmc.poweredOn = "On", "none", true, true, true
	r.Attempt, r.Continuation = 2, "await"
	if err := d.Act(t.Context(), s, r); !errors.Is(err, installUnverified) || len(bmc.resumes) != 0 {
		t.Fatal("a machine that moved on since the observation must not be acted on", err, bmc.resumes)
	}
	r.Continuation = "boot"
	if err := d.Act(t.Context(), s, r); !errors.Is(err, installUnverified) {
		t.Fatal("an unknown continuation must refuse", err)
	}
	r.Continuation = "answer"
	if err := d.Act(t.Context(), s, r); err != nil || len(bmc.resumes) != 1 || bmc.resumes[0] != "answer" {
		t.Fatal(err, bmc.resumes)
	}
	r.Attempt, r.Continuation = 1, ""
	if err := d.Act(t.Context(), s, r); !errors.Is(err, installUnverified) {
		t.Fatal("a first attempt never reuses saved keys", err)
	}
}

// Proves: OS-69, OS-70, OS-71
func TestAStartWithoutAPowerOnNeverBootsTheRootDisk(t *testing.T) {
	d, bmc, journal, s := resumeFixture(t)
	r := lostRecord()
	saveInstallKeys(t, journal, s, r)
	bmc.power, bmc.media, bmc.handoff, bmc.started = "Off", "own", true, true
	r.Attempt = 2
	for _, mode := range []string{"await", "answer", "proved", "installed"} {
		r.Continuation = mode
		if err := d.Act(t.Context(), s, r); !errors.Is(err, installUnverified) || len(bmc.resumes) != 0 {
			t.Fatal("a start the controller never acknowledged must not eject the media and boot the root disk", mode, err, bmc.resumes)
		}
	}
	r.Continuation = "retry"
	if err := d.Act(t.Context(), s, r); err != nil || len(bmc.resumes) != 1 || bmc.resumes[0] != "retry" {
		t.Fatal("it installs again from the start", err, bmc.resumes)
	}
}

// physicalResume is resumeFixture on a physical Machine whose root disk
// Bootwright overwrites, proved by a Linux inventory.
func physicalResume(t *testing.T, recorded Drive) (osInstall, *installBMC, journalMap, plan.Step) {
	t.Helper()
	d, bmc, journal, s := resumeFixture(t)
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: volumeWWN, SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	proof := workspace.MachineClaim{Context: d.active.ID, Machine: "Machine/guest", UUID: "11111111-1111-1111-1111-111111111111"}
	d.domain, d.m = nil, &api.MachineSpec{Hardware: hw}
	d.hardware = &physical{hardware: hw, power: "Off", linuxProof: "proof", proof: proof, claim: workspace.MachineClaim{Machine: "Machine/guest"},
		disks: []Drive{{Serial: volumeSerial, WWN: volumeWWN, Size: size}}}
	root := inspectedDisk{LinuxProof: "proof", Serial: recorded.Serial, WWN: recorded.WWN, Size: recorded.Size}
	frozen := d.job
	d.job = func(ctx context.Context, s plan.Step, r engine.Record) (osJob, error) {
		j, err := frozen(ctx, s, r)
		j.root = root
		return j, err
	}
	bmc.power, bmc.media, bmc.handoff = "Off", "own", true
	return d, bmc, journal, s
}

// Proves: OS-71, OS-60, SAFETY-57
func TestAPhysicalRetryWritesTheDiskOnlyAfterItsReview(t *testing.T) {
	size := int64(8192)
	same := Drive{Serial: volumeSerial, WWN: volumeWWN, Size: size}
	retry := engine.Decision{Step: "Machine/guest", Decision: "create", Continuation: "retry"}

	d, bmc, journal, s := physicalResume(t, same)
	r := lostRecord()
	saveInstallKeys(t, journal, s, r)
	r.Attempt, r.Continuation = 2, "retry"
	if err := d.Act(t.Context(), s, r); !errors.Is(err, diskUnproved) || len(bmc.resumes) != 0 {
		t.Fatal("a retry whose run reviewed no root disk must refuse before it installs", err, bmc.resumes)
	}

	op := &engine.Operation{ID: "op-resume", Plan: &plan.Plan{Steps: []plan.Step{s}}}
	run := engine.Execution{State: &engine.State{Records: map[string]engine.Record{s.ID: r}}, Operation: op, Drivers: map[string]engine.Driver{s.ID: d}}
	effects, err := ReviewEffects(run, []engine.Decision{retry})
	if err != nil || len(effects) == 0 || effects[0]["class"] != "data-loss" || effects[0]["action"] != "overwrite-root" || effects[0]["wwn"] != volumeWWN {
		t.Fatal("a retry must show the data-loss effect of its root disk again, for the acceptance gate", effects, err)
	}
	// A blank-root retry clears no other disk, so the disk-clear review has
	// nothing to spend: the data-loss effect above is the gate.
	if err = d.consumeClearReview(s.ID); err != nil {
		t.Fatal("no clear targets need no clear review", err)
	}
	if err = d.Act(t.Context(), s, r); err != nil || len(bmc.resumes) != 1 || bmc.resumes[0] != "retry" {
		t.Fatal("a reviewed retry of the same root disk installs again", err, bmc.resumes)
	}

	d, bmc, journal, s = physicalResume(t, Drive{Serial: "02000000000000000000000000000060", WWN: "0x60000000000000000000000000000002", Size: size})
	saveInstallKeys(t, journal, s, r)
	if _, err = d.diskEffects(diskReview{records: map[string]engine.Record{s.ID: r}}, retry); err != nil {
		t.Fatal(err)
	}
	if err = d.Act(t.Context(), s, r); !errors.Is(err, diskUnproved) || len(bmc.resumes) != 0 {
		t.Fatal("a retry must refuse a root disk other than its first attempt's", err, bmc.resumes)
	}
}

// Proves: OS-S6, OS-69, OS-70, OS-71, SAFETY-57
func TestAnInstallWhoseCommandDiedContinuesOnResume(t *testing.T) {
	ctx := t.Context()
	d, bmc, journal, s := resumeFixture(t)
	bmc.lost = true
	stopped := func(plan.Step, engine.Record) error { return nil }
	state := &engine.State{}
	op := &engine.Operation{ID: "op-install", Command: "apply", Scope: "all", Commit: "base", Plan: &plan.Plan{Steps: []plan.Step{s}}}
	apply := engine.Execution{State: state, CheckStopped: stopped, Operation: op, Drivers: map[string]engine.Driver{s.ID: d}, Save: func(*engine.State) error { return nil }}
	if apply.Execute(ctx, apply.Preview(ctx, true)) == nil || state.Records[s.ID].Outcome != "unknown" {
		t.Fatal("the install whose command died must stay unknown", state.Records[s.ID])
	}
	if bmc.resumes[0] != "" || !bmc.started || len(journal[s.ID+"/installation@"+installAttempt(state.Records[s.ID])]) == 0 {
		t.Fatal("the lost attempt must have saved its host key and started the installer", bmc)
	}
	resume := engine.Execution{State: state, CheckStopped: stopped, Operation: op, Drivers: map[string]engine.Driver{s.ID: d}, Save: func(*engine.State) error { return nil }}
	decisions := resume.Preview(ctx, true)
	if decisions[0].Decision != "create" || decisions[0].Continuation != "await" {
		t.Fatal("resume must continue the running installer", decisions)
	}
	if err := resume.Execute(ctx, decisions); err != nil {
		t.Fatal(err)
	}
	rec := state.Records[s.ID]
	if rec.Outcome != "done" || rec.Attempt != 2 || rec.Identity != "pin" || len(bmc.resumes) != 2 || bmc.resumes[1] != "await" {
		t.Fatal("resume must finish the install without a new installer boot", rec, bmc.resumes)
	}
	hosts, err := d.active.Hosts()
	if err != nil {
		t.Fatal(err)
	}
	if pin, ok := hosts.Find("guest"); !ok || pin.HostKey() != bmc.host {
		t.Fatal("the installed host key must be pinned", pin, ok)
	}
}
