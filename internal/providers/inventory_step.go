package providers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// inventoryStep is the plan's RAM-only inventory boot of one bare-metal
// Machine (MACHINES-33). It decides at each observation whether a boot is
// needed, and boots only as the accepted step.
type inventoryStep struct {
	rt    *runtime
	name  string
	spec  *api.MachineSpec
	host  *physical
	local runner.LocalRunner

	prepare func(string, *api.MachineSpec, *Control, *physical, *engine.State) (Inventory, *InventoryBoot, error)

	mu     sync.Mutex
	boot   *InventoryBoot
	result Inventory
	err    error
	// stopped: this run's boot ended with its play, which left no worker.
	stopped bool
}

func (rt *runtime) inventoryStep(name string, spec *api.MachineSpec, host *api.BareMetalHostSpec, local runner.LocalRunner) (engine.Driver, error) {
	hw := spec.Hardware
	if host.BMC.TLS != nil && host.BMC.TLS.Verification == "unverified" {
		return unbound{errors.New("machines.discovery-unavailable: verified BMC TLS is required for the inventory boot")}, nil
	}
	d := newPhysical(rt.store, rt.active.ID, api.Machine.ID(name), hw, host, local, credentials(rt.active, rt.op.SecretVersions))
	d.active, d.hardware, d.commit = rt.active, hw, rt.op.Commit
	d.discovery, d.readDisks = true, true
	return &inventoryStep{rt: rt, name: name, spec: spec, host: d, local: local, prepare: rt.planInventory}, nil
}

func (j *inventoryStep) ExclusiveResource() string { return j.host.ExclusiveResource() }

// Result is the inventory the last observation proved, for machine discover.
func (j *inventoryStep) Result() (Inventory, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.result, j.err
}

func (j *inventoryStep) keep(result Inventory, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.result, j.err = result, err
}

// installStarted reports MACHINES-35: the installation of the Machine, or a step
// that needs the Machine, has started.
func installStarted(state *engine.State, name string) bool {
	id := api.Machine.ID(name)
	if r := state.Records[id]; r.Action != "claim" && (r.Creator != "" || r.Attempt != 0 || r.Outcome != "") {
		return true
	}
	for step, r := range state.Records {
		if step != plan.InventoryID(name) && slices.Contains(r.Needs, id) && (r.Creator != "" || r.Outcome != "") {
			return true
		}
	}
	return false
}

// ObservesRemoteWork: the inventory image reports to the controller, and
// Observe reads its recorded boot and report.
func (*inventoryStep) ObservesRemoteWork() {}

func (j *inventoryStep) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	j.mu.Lock()
	j.boot = nil
	j.mu.Unlock()
	state, err := j.rt.active.Records()
	if err != nil {
		return engine.Observation{}, err
	}
	machine := state.Records[api.Machine.ID(j.name)]
	if installStarted(state, j.name) {
		identity := r.Identity
		if identity == "" {
			identity = machine.Identity
		}
		if identity == "" {
			identity = "installed"
		}
		j.keep(Inventory{Machine: j.name, Source: "installed"}, nil)
		return engine.Observation{State: "present", Identity: identity, Pin: identity, Verified: true, Refresh: true, Claimed: true, Note: "the Machine is installed; no inventory boot"}, nil
	}
	check := s
	check.Action = "check"
	d := j.host
	if _, err := d.Observe(ctx, check, engine.Record{Identity: machine.Identity}); err != nil {
		j.keep(Inventory{}, err)
		return engine.Observation{Note: j.note(err)}, remedy(err)
	}
	claim := d.proof.Identity()
	hw := j.spec.Hardware
	control := &Control{local: j.local, driver: d, step: s, record: machine, owner: j.rt.active.ID, name: j.name, bare: d}
	if !d.needsLinux(hw) || !hw.OverwritesRoot() {
		if result, err := control.inventory(d, hw); err == nil || !d.needsLinux(hw) {
			j.keep(result, err)
			if err != nil {
				return engine.Observation{Note: j.note(err)}, err
			}
			return engine.Observation{State: "present", Identity: claim, Pin: claim, Verified: true, Refresh: true, Claimed: true, Note: "Redfish proved the disks; no inventory boot"}, nil
		}
	}
	result, boot, err := j.prepare(j.name, j.spec, control, d, state)
	if err != nil {
		if !errors.Is(err, engine.AwaitingInput) {
			err = fmt.Errorf("%w. %s", err, d.inventoryProblem())
		}
		j.keep(Inventory{}, err)
		return engine.Observation{Note: j.note(err)}, remedy(err)
	}
	if boot == nil {
		j.keep(result, nil)
		return engine.Observation{State: "present", Identity: claim, Pin: claim, Verified: true, Refresh: true, Claimed: true, Note: "a fresh Linux inventory proves the disks"}, nil
	}
	j.mu.Lock()
	j.boot = boot
	stopped := j.stopped
	j.mu.Unlock()
	note := "boot the RAM-only inventory image, power the Machine off and eject the inventory media"
	// A play that ended after a failed boot left no worker; with the Machine
	// off, the attempt failed and a retry resumes the same boot (PLAN-73).
	if stopped && d.power == "Off" {
		return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Pin: claim, Note: "the inventory boot stopped and left the Machine powered off; a retry resumes it"}, nil
	}
	j.keep(result, nil)
	if boot.resume {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: claim, Note: "resume the interrupted inventory boot"}, nil
	}
	return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Pin: claim, Note: note}, nil
}

// note is the fixed description a blocked inventory step shows, the cause
// first and the Redfish reason after it.
func (j *inventoryStep) note(err error) string {
	var stop *InventoryStop
	switch {
	case errors.Is(err, diagnostics.ErrMachineOn):
		return fmt.Sprintf("Machine/%s is powered on. Power it off with bootwright machine power stop --context %s --name %s; a powered-off inventory is confirmed by a RAM-only Linux boot. %s", j.name, j.rt.active.Name, j.name, j.host.inventoryProblem())
	case errors.As(err, &stop):
		return stop.cause + ". " + j.host.inventoryProblem()
	}
	return inspectionNote(err)
}

func (j *inventoryStep) Act(ctx context.Context, _ plan.Step, _ engine.Record) error {
	j.mu.Lock()
	boot := j.boot
	j.mu.Unlock()
	if boot == nil {
		return errors.New("machines.discovery-unavailable: the inventory boot was not prepared by the observation")
	}
	if err := j.rt.store.ReserveHardware([]workspace.MachineClaim{boot.Claim()}); err != nil {
		return err
	}
	step, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	result, err := boot.Run(step)
	var play *runner.PlayError
	if err == nil {
		j.rt.booted.Store(j.name, boot.binding.Operation)
	}
	j.mu.Lock()
	j.stopped = err != nil && errors.As(err, &play)
	j.mu.Unlock()
	j.keep(result, err)
	return remedy(err)
}
