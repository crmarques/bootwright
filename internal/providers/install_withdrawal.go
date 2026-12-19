package providers

import (
	"context"
	"errors"
	"fmt"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

var finishBeforeRemoval = errors.New("safety.unknown-state: Bootwright verified this install complete; run apply to finish it before destroy")

type nodeSwitch interface {
	Check(context.Context, string) (MachineState, error)
	Change(context.Context, string, bool, MachineState) (MachineState, error)
	ExclusiveResource() string
}

// The install's own plays prove each absence: the eject before the media
// removal, which deletes the insert marks the eject reads.
type installWithdrawal struct {
	job   installJob
	run   preparingRunner
	nodes []nodeSwitch
	// No boot intent names a node, so the work folder's own boot evidence
	// must prove that no node was handed the image.
	unbooted bool
}

// An install that recorded no cluster has no workload to review. Take back
// only what this attempt booted and published.
func (d clusterInstall) removeUnfinished(ctx context.Context, s plan.Step, r engine.Record, write bool) (engine.Observation, error) {
	var none engine.Observation
	anchor := installAttempt(r)
	if anchor == "" || r.Outcome == "done" || r.Identity != "" || r.ApprovedPin == "" || r.Request != s.Request || len(d.spec.Nodes) == 0 {
		return none, retirementBlocked
	}
	verified, err := readVerifiedProof(d.active, s.ID, anchor)
	if err != nil {
		return none, err
	}
	if verified.stored {
		return none, finishBeforeRemoval
	}
	build := d.withdrawal
	if d.unfinished != nil {
		build = d.unfinished
	}
	w, err := build(ctx, s, r, write)
	if err != nil {
		return none, err
	}
	if w.job.identity != r.ApprovedPin {
		return none, retirementBlocked
	}
	return w.take(ctx, r, write)
}

func (d clusterInstall) withdrawal(ctx context.Context, s plan.Step, r engine.Record, write bool) (installWithdrawal, error) {
	var w installWithdrawal
	anchor := installAttempt(r)
	proof, err := readBootIntent(d.active, s.ID, anchor)
	if err != nil {
		return w, err
	}
	// The boot intent is saved before any node can receive the image.
	if !proof.recorded() {
		j, err := d.unbootedJob(r)
		return installWithdrawal{job: j, run: d.run, unbooted: true}, err
	}
	state, err := d.active.Records()
	if err != nil {
		return w, err
	}
	d.bootProof = &proof
	j, err := d.prepare(ctx, write)
	if err != nil {
		return w, err
	}
	j.installValues["mediaAttempt"] = digest([]string{d.active.ID, s.ID, anchor})
	j.installValues["observes"] = "removal"
	w = installWithdrawal{job: j, run: d.run}
	run := engine.Execution{State: state, Drivers: d.drivers, Operation: d.op}
	for _, node := range d.spec.Nodes {
		id := "Machine/" + node.MachineRef
		machine, ok := d.index[id].Spec.(*api.MachineSpec)
		if !ok || proof.machines[id] == "" || proof.machines[id] != state.Records[id].Identity {
			return w, retirementBlocked
		}
		control, err := MachineControl(d.active.ID, node.MachineRef, machine, d.run, run)
		if err != nil {
			return w, err
		}
		w.nodes = append(w.nodes, control)
	}
	return w, nil
}

func (w installWithdrawal) take(ctx context.Context, r engine.Record, write bool) (engine.Observation, error) {
	var none engine.Observation
	media, err := w.job.send(ctx, w.run, "media", "observe", nil)
	if err != nil {
		return none, err
	}
	if err = builtFrom(media, w.job.identity, r.Object); err != nil {
		return none, err
	}
	if w.unbooted {
		if err = handedNoNode(media, r.Object); err != nil {
			return none, err
		}
	}
	seen := make([]MachineState, len(w.nodes))
	tasks := make([]parallel.Task, len(w.nodes))
	for i, node := range w.nodes {
		tasks[i].Exclude(node.ExclusiveResource())
	}
	err = parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
		before, err := w.nodes[i].Check(ctx, "stop")
		if err != nil {
			return err
		}
		if before.Media != "none" && before.Media != "present" || before.Power != "on" && before.Power != "off" {
			return retirementBlocked
		}
		seen[i] = before
		return nil
	})
	if err != nil {
		return none, err
	}
	stopped, inserted := true, false
	for _, before := range seen {
		stopped = stopped && before.Power == "off"
		inserted = inserted || before.Media == "present"
	}
	if stopped && !inserted && emptyMedia(media) {
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	// The approved install inputs are this attempt's only identity.
	present := engine.Observation{State: "present", Verified: true, Identity: w.job.identity, Pin: digest([]any{media, seen})}
	if !write {
		return present, nil
	}
	if r.RetirementPin != "" && r.RetirementPin != present.Pin {
		return none, retirementBlocked
	}
	err = parallel.Run(ctx, tasks, parallel.StopOnError, func(ctx context.Context, i int) error {
		if seen[i].Power == "off" {
			return nil
		}
		after, err := w.nodes[i].Change(ctx, "stop", false, seen[i])
		if err != nil {
			return err
		}
		if after.Power != "off" {
			return retirementBlocked
		}
		return nil
	})
	if err != nil {
		return none, err
	}
	if inserted {
		if err = w.eject(ctx); err != nil {
			return none, err
		}
	}
	if !emptyMedia(media) {
		if err = w.deleteImage(ctx); err != nil {
			return none, err
		}
	}
	return present, nil
}

// The receipt of the work folder names the inputs its build froze. Only a
// build cut before it wrote one leaves none.
func builtFrom(media object, pin, id string) error {
	inputs, ok := media["inputs"].(string)
	switch {
	case ok && media["receipt"] == "none" && inputs == "":
		return nil
	case ok && media["receipt"] == "read" && inputs == pin:
		return nil
	case ok && media["receipt"] == "read":
		return fmt.Errorf("%w: the installer's work folder of %s names other install inputs than the approved ones", diagnostics.ErrIdentityMismatch, id)
	}
	return unknownWorkFolder(id, "holds a receipt that cannot be read whole, so the install inputs it was built from are unknown")
}

// OPENSHIFT-67, OPENSHIFT-68: the installation marks the work folder and
// records each insert only after the boot intent is saved.
func handedNoNode(media object, id string) error {
	booted, ok := media["booted"].(bool)
	inserted, valid := media["inserted"].(bool)
	if ok && valid && !booted && !inserted {
		return nil
	}
	return unknownWorkFolder(id, "holds a boot mark or an insert record, but the attempt saved no boot intent, so a node may hold its image")
}

func unknownWorkFolder(id, problem string) error {
	text := "the installer's work folder of " + id + " " + problem + ". Bootwright changes nothing: power off the cluster's node Machines and eject their virtual media, then review the forget of the cluster"
	return engine.Remedy{Err: diagnostics.Unknown(errors.New(text)), Next: "bootwright forget --context <context> --name " + id + " --dry-run"}
}

func unprovedRemoval(part string) error {
	return diagnostics.Unknown(fmt.Errorf("safety.unknown-state: the removal did not prove %s; read the play's output, then run the same command again", part))
}

func (w installWithdrawal) eject(ctx context.Context) error {
	gone, err := w.job.send(ctx, w.run, "install", "destroy", nil)
	if err != nil {
		return err
	}
	if gone["absent"] != true || gone["postcondition"] != true {
		return unprovedRemoval("the eject of the node media")
	}
	return nil
}

func (w installWithdrawal) deleteImage(ctx context.Context) error {
	gone, err := w.job.send(ctx, w.run, "media", "destroy", nil)
	if err != nil {
		return err
	}
	if gone["absent"] != true || gone["postcondition"] != true {
		return unprovedRemoval("the deletion of the published image and the installer's work folder")
	}
	return nil
}

// Only a host the installer reports in error ends the install. Any other
// failure keeps the image for the resume of OPENSHIFT-30 and OPENSHIFT-31.
func installerFailed(err error) bool {
	var failed *runner.PlayError
	return errors.As(err, &failed) && failed.Reason.Equal("wait-host-error")
}
