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

// Each attempt keeps its own refusal; a retry continues under the first
// attempt's anchor (OS-71) and may refuse again for another reason.
func (d osInstall) recordRefusal(s plan.Step, r engine.Record, err error) error {
	play, reason, ok := preEffectRefusal(err)
	if !ok {
		return err
	}
	if saved := d.journal().SaveOutputs(s.ID+"/refusal", attempt(r), map[string][]byte{"reason": []byte(reason)}); saved != nil {
		return errors.Join(err, saved)
	}
	return installRefusal{play}
}

// DEC-141: the recorded refusal alone never answers. Only the observation
// right after the refused attempt, on a record not yet failed, finds it
// untouched; a failed record continues with retry (OS-70).
func (d osInstall) refusedAttempt(s plan.Step, r engine.Record, j osJob, seen object, err error) (engine.Observation, bool, error) {
	if seen == nil || !errors.Is(err, installUnverified) || r.Outcome == "done" || r.Outcome == "failed" {
		return engine.Observation{}, false, nil
	}
	parts, rerr := d.journal().Outputs(s.ID+"/refusal", attempt(r))
	if rerr != nil {
		return engine.Observation{}, false, rerr
	}
	if !slices.Contains(preEffectRefusals, string(parts["reason"])) || !untouched(seen, j, d.resumable(j)) {
		return engine.Observation{}, false, nil
	}
	return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Pin: j.pin, Note: "the install refused before it published or booted anything"}, true, nil
}

// Nothing of the attempt: the machine off, no mark, key, media or
// publication, and no hand-off, start or power-on record (OS-69).
func untouched(e object, j osJob, installer bool) bool {
	if e["request"] != j.hash || e["address"] != j.request["address"] || e["power"] != "Off" || e["marker"] != "" || e["hostKey"] != "" || e["media"] != "" || e["image"] != false || e["private"] != false || e["work"] != false {
		return false
	}
	resume, _ := e["resume"].(map[string]any)
	if resume == nil {
		return !installer
	}
	return resume["handoff"] == false && resume["started"] == false && resume["poweredOn"] == false && resume["media"] == "none"
}
