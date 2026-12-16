package providers

import (
	"context"
	"path/filepath"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

type clusterClearance struct {
	Context          string    `json:"context"`
	Step             string    `json:"step"`
	Request          string    `json:"request"`
	Identity         string    `json:"identity"`
	Inventory        string    `json:"inventory"`
	Checked          time.Time `json:"checked"`
	Expires          time.Time `json:"expires"`
	WritersHeld      bool      `json:"writersHeld"`
	ConsumersStopped bool      `json:"consumersStopped"`
	RecoveryVerified bool      `json:"recoveryVerified"`
	Exclusive        bool      `json:"exclusive"`
}

func (p clusterClearance) valid(now time.Time, owner string, s plan.Step, r engine.Record) bool {
	return p.Context == owner && p.Step == s.ID && p.Identity == r.Identity && r.Identity != "" && p.Request == r.Request && r.Request == s.Request && p.Inventory == digest(r.Receipts) && len(r.Receipts) > 0 && r.Creator != "" && (r.Outcome == "done" || r.Outcome == "retiring" && r.RetirementID != "") && !p.Checked.After(now) && now.Before(p.Expires) && p.Expires.Sub(p.Checked) <= 30*time.Minute && p.Exclusive && p.ConsumersStopped && p.WritersHeld && p.RecoveryVerified
}
func clearance(owner string, s plan.Step, r engine.Record) (string, error) {
	var p clusterClearance
	if protectedDocument(filepath.Join("/etc/bootwright/retirements", owner, digest(s.ID)+".json"), &p) != nil || !p.valid(time.Now(), owner, s, r) {
		return "", retirementBlocked
	}
	return digest(p), nil
}

// The Agent installer has no running-cluster uninstall operation. Shut down
// only the recorded Machines, without passing any disk operation to them.
func (d clusterInstall) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Outcome != "retiring" || s.Action != "destroy" {
		return retirementBlocked
	}
	_, err := d.stopCluster(ctx, s, r, true)
	return err
}

func (d clusterInstall) stopCluster(ctx context.Context, s plan.Step, r engine.Record, write bool) (engine.Observation, error) {
	var none engine.Observation
	pin, err := clearance(d.active.ID, s, r)
	if err != nil {
		return none, err
	}
	key := installAttempt(r)
	clean, err := d.active.Outputs(s.ID+"/clean", key)
	if err != nil || !matchesCheckpoint(engine.Observation{Verified: true, Identity: r.Identity, Receipts: r.Receipts}, clean, r.ApprovedPin) {
		return none, retirementBlocked
	}
	proof, err := d.active.Outputs(s.ID+"/boot", key)
	if err != nil || len(proof["identity"]) != 64 || len(d.spec.Nodes) == 0 {
		return none, retirementBlocked
	}
	state, err := d.active.Records()
	if err != nil {
		return none, err
	}
	if r.Outcome == "done" {
		c, err := d.clusterClient(ctx, d.name)
		if err != nil {
			return none, err
		}
		live, err := d.verify(ctx, c, r)
		if err != nil || !matchesCheckpoint(live, clean, r.ApprovedPin) || live.Advanced {
			return none, retirementBlocked
		}
	}
	d.bootProof = proof
	job, err := d.prepare(ctx, false)
	if err != nil || job.identity != r.ApprovedPin {
		return none, retirementBlocked
	}
	media, err := job.send(ctx, d.run, "media", "observe", nil)
	if err != nil || !emptyMedia(media) {
		return none, retirementBlocked
	}
	run := engine.Execution{State: state, Drivers: d.drivers, Operation: d.op}
	var controls []*Control
	seen := make([]MachineState, len(d.spec.Nodes))
	tasks := make([]parallel.Task, len(seen))
	for _, node := range d.spec.Nodes {
		id := "Machine/" + node.MachineRef
		machine, ok := d.index[id].Spec.(*api.MachineSpec)
		if !ok || len(proof[id]) == 0 || string(proof[id]) != state.Records[id].Identity {
			return none, retirementBlocked
		}
		control, err := MachineControl(d.active.ID, node.MachineRef, machine, d.run, run)
		if err != nil {
			return none, err
		}
		tasks[len(controls)].Exclude(control.ExclusiveResource())
		controls = append(controls, control)
	}
	err = parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
		before, err := controls[i].Check(ctx, "stop")
		if err != nil || before.Media != "none" {
			return retirementBlocked
		}
		seen[i] = before
		return nil
	})
	if err != nil {
		return none, err
	}
	stopped := true
	for _, before := range seen {
		stopped = stopped && before.Power == "off"
	}
	if stopped && r.Outcome == "retiring" {
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	if write {
		err = parallel.Run(ctx, tasks, parallel.StopOnError, func(ctx context.Context, i int) error {
			m := controls[i]
			if seen[i].Power == "off" {
				return nil
			}
			if current, e := clearance(d.active.ID, s, r); e != nil || current != pin {
				return retirementBlocked
			}
			after, e := m.Change(ctx, "stop", false, seen[i])
			if e != nil || after.Power != "off" {
				return retirementBlocked
			}
			return nil
		})
		if err != nil {
			return none, err
		}
	}
	return engine.Observation{State: "present", Identity: r.Identity, Verified: true, Pin: digest([]any{pin, seen})}, nil
}
