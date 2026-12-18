package providers

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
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

func (d osInstall) recordRefusal(s plan.Step, r engine.Record, err error) error {
	play, reason, ok := preEffectRefusal(err)
	if !ok {
		return err
	}
	if saved := d.active.SaveOutputs(s.ID+"/refusal", attempt(r), map[string][]byte{"reason": []byte(reason)}); saved != nil {
		return errors.Join(err, saved)
	}
	return installRefusal{play}
}

func (d osInstall) refusedBefore(s plan.Step, r engine.Record) (bool, error) {
	parts, err := d.active.Outputs(s.ID+"/refusal", attempt(r))
	return err == nil && slices.Contains(preEffectRefusals, string(parts["reason"])), err
}

// admitsAttempt returns the record a new attempt prepares from: none for the
// first, the previous one only when that one refused before any effect.
func (d osInstall) admitsAttempt(s plan.Step, r engine.Record) (engine.Record, bool, error) {
	if r.Attempt == 1 {
		return engine.Record{}, true, nil
	}
	prior := r
	prior.Attempt--
	if prior.Attempt < 1 {
		return prior, false, nil
	}
	refused, err := d.refusedBefore(s, prior)
	return prior, refused, err
}

// DEC-141: the recorded refusal alone never answers; a fresh observation must
// find nothing of the attempt.
func (d osInstall) refusedAttempt(ctx context.Context, s plan.Step, r engine.Record, j osJob) (engine.Observation, bool, error) {
	if r.Outcome == "done" {
		return engine.Observation{}, false, nil
	}
	refused, err := d.refusedBefore(s, r)
	if err != nil || !refused {
		return engine.Observation{}, false, err
	}
	keys, err := d.active.Outputs(s.ID+"/installation", attempt(r))
	if err != nil {
		return engine.Observation{}, true, err
	}
	e, err := j.observed(ctx, d.run, keys)
	if err != nil {
		return engine.Observation{}, true, err
	}
	if !untouched(e, j) {
		o, err := unfinishedInstall(d.name, r, installUnverified)
		return o, true, err
	}
	return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Pin: j.pin, Note: "the install refused before it published or booted anything; apply installs it in a new attempt"}, true, nil
}

func untouched(e object, j osJob) bool {
	return e["request"] == j.hash && e["power"] == "Off" && e["marker"] == "" && e["hostKey"] == "" && e["media"] == "" && e["image"] == false && e["private"] == false && e["work"] == false
}

func (j osJob) observed(ctx context.Context, run preparingRunner, keys map[string][]byte) (object, error) {
	key, err := trust.ParseAuthorizedKey(string(keys["ssh-publickey"]))
	if err != nil {
		return nil, installUnverified
	}
	values := maps.Clone(j.values)
	values["hostKey"], values["hostKeyType"] = key.Type+" "+key.PublicKey, key.Type
	paths, cleanup, err := runner.Lend(j.parts)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	book, err := runner.BookFor("managedos/install_observe.yml")
	if err != nil {
		return nil, err
	}
	const prefix = "bootwright_os_install_"
	data, err := run.Local(ctx, book, object{prefix + "request": j.request, prefix + "values": values, prefix + "material": paths, prefix + "digest": j.hash})
	if err != nil {
		return nil, err
	}
	var result struct{ Evidence object }
	if json.Unmarshal(data, &result) != nil || result.Evidence == nil {
		return nil, installUnverified
	}
	return result.Evidence, nil
}
