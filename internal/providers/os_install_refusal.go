package providers

import (
	"errors"
	"slices"
	"strings"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

// OS-73: the role names these only before its first publication or boot.
var preEffectRefusals = []string{"ssh-policy-unavailable", "ssh-policy-host-excluded", "ssh-policy-fleet-excluded", "tooling-not-installed", "media-changed-boot"}

type installRefusal struct{ play *runner.PlayError }

func (e installRefusal) Error() string {
	return string(diagnostics.ErrInstallRefused) + ": " + e.play.Error()
}
func (e installRefusal) ActionCause() string { return e.play.ActionCause() }
func (e installRefusal) Unwrap() []error     { return []error{diagnostics.ErrInstallRefused, e.play} }

// The runner returns a named ending only after it reaped the adapter.
func preEffectRefusal(err error) (*runner.PlayError, string, bool) {
	var play *runner.PlayError
	if !errors.As(err, &play) || play.Ending != protocol.Named {
		return nil, "", false
	}
	reason, kept := play.Reason.Text()
	return play, reason, kept && slices.Contains(preEffectRefusals, reason)
}

func refusalKey(s plan.Step, r engine.Record) string { return s.ID + "@" + attempt(r) }

func failureKey(s plan.Step, r engine.Record) string { return "failed:" + refusalKey(s, r) }

// Only this run's own effect names its refusal: a later observation, after
// a lost command or on a failed record, continues under OS-70.
func (d osInstall) recordRefusal(s plan.Step, r engine.Record, err error) error {
	if play, settled, ok := failedInstaller(err); ok {
		d.refused.Store(failureKey(s, r), true)
		return engine.Remedy{Err: installFailure{play: play, context: d.active.Name, settled: settled}, Next: "bootwright logs --context " + d.active.Name + " --operation " + d.operationID() + " --raw --step " + s.ID}
	}
	play, _, ok := preEffectRefusal(err)
	if !ok {
		return err
	}
	d.refused.Store(refusalKey(s, r), true)
	return installRefusal{play}
}

// OS-77: the role names a failed installer only after it recorded the failure
// in the work area, printed the report and asked for the power-off and the
// eject; settled is that the controller then read the machine off and
// completed the eject. The cause is the installer's own report, which an
// impostor endpoint could have written, so it is labelled as that.
type installFailure struct {
	play    *runner.PlayError
	context string
	settled bool
}

const installerStopped = "the installer stopped: "

func (e installFailure) Error() string {
	return string(diagnostics.ErrInstallFailed) + ": " + e.play.Error()
}

func (e installFailure) ActionCause() string {
	cause, named := strings.CutPrefix(e.play.StopMessage(), installerStopped)
	if named && cause != "" {
		cause = "the installer stopped, and its report says: " + cause
	} else {
		cause = "the installer stopped without a cause Bootwright could read"
	}
	effect := "asked the controller to power the machine off and eject its media"
	if e.settled {
		effect = "had the machine powered off and its media ejected"
	}
	return cause + ". Bootwright kept the installer's report in this step's output and " + effect + "; fix the cause, then run bootwright apply --context " + e.context + ", which installs again from the start under a new acceptance"
}

func (e installFailure) Unwrap() []error { return []error{diagnostics.ErrInstallFailed, e.play} }

func failedInstaller(err error) (*runner.PlayError, bool, bool) {
	var play *runner.PlayError
	if !errors.As(err, &play) || play.Ending != protocol.Named {
		return nil, false, false
	}
	reason, kept := play.Reason.Text()
	return play, kept && reason == "installer-failed-off", kept && (reason == "installer-failed" || reason == "installer-failed-off")
}

// OS-77: the observation right after this run's failed installer fails the
// step only when it finds the failure recorded and the machine off, the state
// the next apply retries from; a machine still on stays blocked (OS-70).
func (d osInstall) failedAttempt(s plan.Step, r engine.Record, j osJob, seen object, err error) (engine.Observation, bool, error) {
	if seen == nil || !errors.Is(err, installUnverified) || r.Outcome != "unknown" || !d.resumable(j) {
		return engine.Observation{}, false, nil
	}
	if _, failed := d.refused.Load(failureKey(s, r)); !failed {
		return engine.Observation{}, false, nil
	}
	saved, rerr := d.journal().Outputs(s.ID+"/marker", installAttempt(r))
	if rerr != nil {
		return engine.Observation{}, false, rerr
	}
	marker := textField(j.values, "marker")
	if mode, _ := installResume(seen, j, len(saved["marker"]) > 0 && string(saved["marker"]) == marker); mode != "retry" {
		return engine.Observation{}, false, nil
	}
	return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Pin: j.pin, Note: "the installer failed and the machine is off; the next apply installs again (retry)"}, true, nil
}

// DEC-141: the refusal alone never answers. The observation right after it
// fails the step only when it finds nothing of the attempt (OS-73): a fresh
// install or a retry that saved no owner mark, of an installer install.
func (d osInstall) refusedAttempt(s plan.Step, r engine.Record, j osJob, seen object, err error) (engine.Observation, bool, error) {
	if seen == nil || !errors.Is(err, installUnverified) || r.Outcome != "unknown" || r.Continuation != "" && r.Continuation != "retry" || !d.resumable(j) {
		return engine.Observation{}, false, nil
	}
	if _, refused := d.refused.Load(refusalKey(s, r)); !refused {
		return engine.Observation{}, false, nil
	}
	saved, rerr := d.journal().Outputs(s.ID+"/marker", installAttempt(r))
	if rerr != nil || len(saved) > 0 || !untouched(seen, j) {
		return engine.Observation{}, false, rerr
	}
	return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Pin: j.pin, Note: "the install refused before it published or booted anything"}, true, nil
}

// Nothing of the attempt: the machine off, no mark, key, media or
// publication, and no hand-off, start or power-on record (OS-69).
func untouched(e object, j osJob) bool {
	if e["request"] != j.hash || e["address"] != j.request["address"] || e["power"] != "Off" || e["marker"] != "" || e["hostKey"] != "" || e["media"] != "" || e["image"] != false || e["private"] != false || e["work"] != false {
		return false
	}
	resume, _ := e["resume"].(map[string]any)
	return resume != nil && resume["handoff"] == false && resume["started"] == false && resume["poweredOn"] == false && resume["media"] == "none"
}
