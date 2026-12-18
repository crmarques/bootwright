package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

const installerRefusal = "Bootwright: refused the installation: the root disk serial SYN-001 is not among the whole disks"

// failingRunner is an installer that the role read as stopped: it recorded
// the failure, powered the machine off and ejected the media when powerOff
// holds, then named installer-failed-off, or installer-failed when the
// machine stayed on, with the stop message the filter wrote.
type failingRunner struct {
	resumeRunner
	failures *int
	message  string
	powerOff bool
}

func (f failingRunner) Prepared(ctx context.Context, bk runner.Book, vars any, record func([]byte) error) ([]byte, error) {
	if *f.failures == 0 {
		return f.resumeRunner.Prepared(ctx, bk, vars, record)
	}
	*f.failures--
	f.resumes = append(f.resumes, "")
	f.handoff, f.started, f.poweredOn, f.failed, f.power, f.media = true, true, true, true, "On", "own"
	if f.powerOff {
		f.power, f.media = "Off", "none"
		return nil, installerStoppedAs("installer-failed-off", f.message)
	}
	return nil, installerStoppedPlay(f.message)
}

func installerStoppedPlay(message string) error {
	return installerStoppedAs("installer-failed", message)
}

func installerStoppedAs(reason, message string) error {
	stop := &protocol.Stop{Task: "Stop at the failed installer", Role: "managedos_install_anaconda", Host: "localhost", Kind: "failed", Message: message}
	return fmt.Errorf("install: %w", &runner.PlayError{Ending: protocol.Named, Exit: "exit status 2", Reason: protocol.NewText(reason), Stop: stop})
}

const reportSays = "the installer stopped, and its report says: "

func failingInstall(t *testing.T, message string, powerOff bool) (osInstall, *installBMC, plan.Step, *int) {
	t.Helper()
	d, bmc, _, s := resumeFixture(t)
	failures := 1
	d.run = failingRunner{resumeRunner{bmc, d.run.(resumeRunner).job}, &failures, message, powerOff}
	return d, bmc, s, &failures
}

func noStopProof(plan.Step, engine.Record) error {
	return errors.New("safety.unknown-state: no stop proof")
}

func installApply(d osInstall, s plan.Step, state *engine.State, id, from string) engine.Execution {
	op := &engine.Operation{ID: id, Command: "apply", Scope: "all", Commit: "base", Plan: &plan.Plan{Steps: []plan.Step{s}}, ReplannedFrom: from}
	return engine.Execution{State: state, CheckStopped: noStopProof, Operation: op, Drivers: map[string]engine.Driver{s.ID: d}, Save: func(*engine.State) error { return nil }}
}

// Proves: OS-S24, OS-77, OS-70
func TestAFailedInstallerFailsTheStepAndTheNextApplyRetries(t *testing.T) {
	for _, c := range []struct{ name, message, cause string }{
		{"refused in the pre", installerStopped + installerRefusal, installerRefusal},
		{"stopped with a traceback", installerStopped + "Anaconda stopped with a traceback: blivet.errors.StorageError: sdz", "Anaconda stopped with a traceback: blivet.errors.StorageError: sdz"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := t.Context()
			d, bmc, s, failures := failingInstall(t, c.message, true)
			state := &engine.State{}
			apply := installApply(d, s, state, "op-install", "")
			err := apply.Execute(ctx, apply.Preview(ctx, true))
			var stalled *engine.CheckProgress
			if !errors.As(err, &stalled) || stalled.Code != string(diagnostics.ErrInstallFailed) || !strings.HasPrefix(stalled.Cause, reportSays+c.cause+". ") ||
				!strings.Contains(stalled.Cause, "output and had the machine powered off and its media ejected;") {
				t.Fatalf("the failed installer did not name itself: %v", err)
			}
			if stalled.Next != "bootwright logs --context lab --operation op-resume --raw --step Machine/guest" {
				t.Fatalf("the failure does not point at its report: %q", stalled.Next)
			}
			if rec := state.Records[s.ID]; rec.Outcome != "failed" || rec.StopRequired || *failures != 0 {
				t.Fatalf("a failed installer that was powered off did not fail the step: %+v", rec)
			}
			retry := installApply(d, s, state, "op-retry", "op-install")
			decisions := retry.Preview(ctx, true)
			if decisions[0].Decision != "create" || decisions[0].Continuation != "retry" {
				t.Fatalf("the next apply does not install again: %+v", decisions[0])
			}
			if err := retry.Execute(ctx, decisions); err != nil {
				t.Fatal(err)
			}
			if rec := state.Records[s.ID]; rec.Outcome != "done" || rec.Attempt != 2 || len(bmc.resumes) != 2 || bmc.resumes[1] != "retry" {
				t.Fatalf("the retry did not install from the start: %+v %v", rec, bmc.resumes)
			}
		})
	}
}

// Proves: OS-77, OS-70, SAFETY-62
func TestAFailedInstallerStillOnStaysBlocked(t *testing.T) {
	ctx := t.Context()
	d, _, s, _ := failingInstall(t, installerStopped+installerRefusal, false)
	state := &engine.State{}
	apply := installApply(d, s, state, "op-install", "")
	if err := apply.Execute(ctx, apply.Preview(ctx, true)); err == nil {
		t.Fatal("a failed installer the controller left on passed")
	}
	if rec := state.Records[s.ID]; rec.Outcome != "unknown" {
		t.Fatalf("a machine still on after its installer failed was recorded as failed: %+v", rec)
	}
	o, err := d.Observe(ctx, s, state.Records[s.ID])
	var remedy engine.Remedy
	if !errors.As(err, &remedy) || !strings.Contains(o.Note, "its installer failed") || o.Continuation != "" {
		t.Fatalf("a machine on after a recorded installer failure must stay blocked: %+v %v", o, err)
	}
}

// Proves: OS-77
func TestOnlyTheRolesInstallerFailureIsTypedAsOne(t *testing.T) {
	d, s, r, _ := refusalInstall(t)
	err := d.recordRefusal(s, r, installerStoppedPlay(installerStopped+installerRefusal))
	var cause interface{ ActionCause() string }
	if !errors.Is(err, diagnostics.ErrInstallFailed) || !errors.As(err, &cause) || !strings.HasPrefix(cause.ActionCause(), reportSays+installerRefusal+". ") {
		t.Fatalf("the failure lost its code or cause: %v", err)
	}
	if text := cause.ActionCause(); !strings.Contains(text, "output and asked the controller to power the machine off and eject its media;") || strings.Contains(text, "had the machine powered off") {
		t.Fatalf("a power-off the role did not see complete is told as done: %s", text)
	}
	settled := d.recordRefusal(s, r, installerStoppedAs("installer-failed-off", installerStopped+installerRefusal))
	if !errors.As(settled, &cause) || !strings.Contains(cause.ActionCause(), "output and had the machine powered off and its media ejected;") {
		t.Fatalf("a power-off and eject the role saw complete is not told as done: %v", settled)
	}
	if _, failed := d.refused.Load(failureKey(s, r)); !failed {
		t.Fatal("this run's failure was not kept for its attempt")
	}
	if !strings.Contains(installFailure{play: &runner.PlayError{}, context: "lab"}.ActionCause(), "the installer stopped without a cause Bootwright could read") {
		t.Fatal("a failure without the filter's message names no cause")
	}
	for _, other := range []error{refusedPlay("installer-unfinished"), refusedPlay("ssh-policy-host-excluded"), errors.New("installer-failed"),
		&runner.PlayError{Ending: protocol.FailedExit, Reason: protocol.NewText("installer-failed")}} {
		if _, _, ok := failedInstaller(other); ok {
			t.Fatalf("%v was taken for a failed installer", other)
		}
	}
}

// Proves: OS-77, OS-70
func TestAFailureLostWithItsCommandRetriesOnlyOnceTheMachineIsOff(t *testing.T) {
	d, bmc, journal, s := resumeFixture(t)
	r := lostRecord()
	saveInstallKeys(t, journal, s, r)
	bmc.handoff, bmc.started, bmc.poweredOn, bmc.failed, bmc.power, bmc.media = true, true, true, true, "Off", "none"
	o, err := d.Observe(t.Context(), s, r)
	if err != nil || o.State != "partial" || o.Continuation != "retry" {
		t.Fatalf("a failure another run recorded does not retry: %+v %v", o, err)
	}
	d.refused.Store(failureKey(s, r), true)
	if o, err = d.Observe(t.Context(), s, r); err != nil || o.State != "absent" || !o.Stopped || !o.RetrySafe {
		t.Fatalf("this run's own failure did not fail the step: %+v %v", o, err)
	}
	r.Attempt, r.Continuation = 2, "await"
	if err = d.Act(t.Context(), s, r); !errors.Is(err, installUnverified) || len(bmc.resumes) != 0 {
		t.Fatal("a recorded installer failure must never be awaited and its root disk booted", err, bmc.resumes)
	}
}

// Proves: OS-75
func TestTheEvidenceEndpointAdmitsOnlyTheArtifactServer(t *testing.T) {
	rt := platformRuntime(t)
	const name = "ceph-dc1-01"
	m := rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	p := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	d := osInstall{runtime: rt, name: name, m: m, profile: p, hardware: &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}}}
	j, err := d.documents(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true})
	if err != nil {
		t.Fatal(err)
	}
	private, _ := j.request["private"].(object)
	server := collectorAddress(textField(private, "url"))
	ks := textField(j.request, "kickstart")
	if server == "" || !strings.Contains(ks, "restrict,from=\"%s\",command=") || !strings.Contains(ks, "printf 'restrict,from=\"%s\",command=\"%s\" %s\\n' "+server+" ") || !strings.Contains(ks, "\nAllowUsers root@"+server+"\n") {
		t.Fatalf("the endpoint does not admit the artifact server %q alone", server)
	}
	for _, base := range []string{"https://artifacts.example.com:8443", "https://[2001:db8::5]:8443", "::"} {
		if got := collectorAddress(base); got != "" {
			t.Fatalf("%q gave the endpoint source %q", base, got)
		}
	}
	if got := collectorAddress("https://192.0.2.5:8443"); got != "192.0.2.5" {
		t.Fatalf("the artifact server address was not the source: %q", got)
	}
}

// Proves: OS-71, OS-77, SAFETY-57
func TestAPhysicalRetryAfterAFailedInstallerShowsItsDataLossAgain(t *testing.T) {
	d, bmc, journal, s := physicalResume(t, Drive{Serial: volumeSerial, WWN: volumeWWN, Size: 8192})
	r := lostRecord()
	saveInstallKeys(t, journal, s, r)
	bmc.started, bmc.poweredOn, bmc.failed, bmc.power, bmc.media = true, true, true, "Off", "none"
	o, err := d.Observe(t.Context(), s, r)
	if err != nil || o.Continuation != "retry" {
		t.Fatalf("a bare-metal machine off after its installer failed does not retry: %+v %v", o, err)
	}
	r.Attempt, r.Continuation = 2, "retry"
	if err := d.Act(t.Context(), s, r); !errors.Is(err, diskUnproved) || len(bmc.resumes) != 0 {
		t.Fatal("a retry after a failed installer must refuse before it installs without a review", err, bmc.resumes)
	}
	retry := engine.Decision{Step: s.ID, Decision: "create", Continuation: "retry"}
	op := &engine.Operation{ID: "op-retry", Plan: &plan.Plan{Steps: []plan.Step{s}}}
	run := engine.Execution{State: &engine.State{Records: map[string]engine.Record{s.ID: r}}, Operation: op, Drivers: map[string]engine.Driver{s.ID: d}}
	effects, err := ReviewEffects(run, []engine.Decision{retry})
	if err != nil || len(effects) == 0 || effects[0]["class"] != "data-loss" || effects[0]["action"] != "overwrite-root" || effects[0]["wwn"] != volumeWWN {
		t.Fatal("the retry after a failed installer must show its root disk's data-loss effect again", effects, err)
	}
	if err = d.Act(t.Context(), s, r); err != nil || len(bmc.resumes) != 1 || bmc.resumes[0] != "retry" {
		t.Fatal("a reviewed retry after a failed installer installs again from the start", err, bmc.resumes)
	}
}
