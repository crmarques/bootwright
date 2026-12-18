package providers

import (
	"errors"
	"slices"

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

// Only this run's own effect names its refusal: a later observation, after
// a lost command or on a failed record, continues under OS-70.
func (d osInstall) recordRefusal(s plan.Step, r engine.Record, err error) error {
	play, _, ok := preEffectRefusal(err)
	if !ok {
		return err
	}
	d.refused.Store(refusalKey(s, r), true)
	return installRefusal{play}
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
