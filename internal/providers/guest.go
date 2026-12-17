package providers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/anaconda"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type allocatedVM interface {
	engine.Driver
	machinePort
	Remove(context.Context, plan.Step, engine.Record) error
}

// allocation is the driver of the VM that the allocation step created.
func (d osInstall) allocation() allocatedVM {
	if d.domain != nil {
		return d.domain
	}
	return d.guest
}

// observeGuest reads the allocated VM and reports whether it is running, and
// whether only what an interrupted removal left of it remains.
func (d osInstall) observeGuest(ctx context.Context, vm plan.Step, alloc engine.Record) (engine.Observation, bool, bool, error) {
	if d.domain != nil {
		seen, state, err := d.domain.observe(ctx, vm, alloc)
		if err == nil && seen.State == "present" && !slices.Equal(seen.Receipts, alloc.Receipts) {
			return engine.Observation{State: "foreign"}, false, false, nil
		}
		return seen, state == "running", state == domainUndefined, err
	}
	seen, power, err := d.guest.observe(ctx, vm, alloc)
	return seen, power == "poweredOn", false, err
}

// Allocation and enrollment have separate durable records. The latter has
// no API for creating a VM or choosing a different backing after approval.
func (d osInstall) guestTarget(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, inspectedDisk, powerPort, error) {
	var empty engine.Observation
	var root inspectedDisk
	var port powerPort
	state, err := d.active.Records()
	if err != nil {
		return empty, root, port, err
	}
	step := d.steps[s.ID+"/allocate"]
	rec := state.Records[step.ID]
	if rec.Outcome == "" && r.Creator == "" {
		return empty, root, port, engine.AwaitingInput
	}
	if step.Action != "allocate" || rec.Outcome != "done" || rec.Profile == nil || rec.Request != step.Request || rec.Identity == "" || rec.Creator == "" {
		return empty, root, port, installUnverified
	}
	if r.Creator == "" {
		step.Action = "provision"
	}
	vm := d.allocation()
	observed, err := vm.Observe(ctx, step, rec)
	if err != nil || !observed.Verified || observed.Identity != rec.Identity {
		return empty, root, port, installUnverified
	}
	if d.domain != nil {
		disks, _ := d.domain.guest["disks"].([]object)
		if len(disks) == 0 {
			return empty, root, port, installUnverified
		}
		root.WWN = textField(disks[0], "wwn")
	} else {
		pin, err := d.guest.vmPin(rec)
		if err != nil {
			return empty, root, port, err
		}
		disks, _ := pin["disks"].([]sphereDisk)
		if root.WWN, err = sphereRootWWN(disks); err != nil {
			return empty, root, port, err
		}
	}
	root.Size = int64(rec.Profile.DiskGiB) << 30
	control := Control{record: rec, driver: vm}
	port, err = control.access(ctx, false)
	if err != nil {
		return empty, root, port, err
	}
	observed.Pin = rec.Identity
	return observed, root, port, nil
}

// MACHINES-68: the install step retires the VM of its allocation record,
// which the destroy plan groups under it.
func (d osInstall) retireGuest(ctx context.Context, s plan.Step, r engine.Record, write bool) (engine.Observation, error) {
	var none engine.Observation
	state, err := d.active.Records()
	if err != nil {
		return none, err
	}
	vm := d.steps[s.ID+"/allocate"]
	alloc := state.Records[vm.ID]
	if vm.Action != "allocate" || alloc.Object != s.Object || alloc.Outcome != "done" || alloc.Identity == "" || alloc.Creator == "" || alloc.Request != vm.Request {
		return none, retirementBlocked
	}
	vm.Action = "destroy"
	seen, on, undefined, err := d.observeGuest(ctx, vm, alloc)
	if err != nil {
		return none, err
	}
	if seen.State == "absent" || undefined {
		for _, rc := range r.Receipts {
			if rc.Kind == ConsumerReceipt && (r.RetirementID == "" || !withdrawn(d.journal(), s, r)) {
				return none, fmt.Errorf("%w: the VM of %s is gone, so subscription consumer %s at %s is still registered", registrationUnreachable, s.Object, rc.UID, rc.Name)
			}
		}
	}
	if seen.State == "absent" {
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	if seen.State != "present" || !seen.Verified || seen.Identity != alloc.Identity {
		return none, diagnostics.ErrIdentityMismatch
	}
	if undefined {
		// MACHINES-75: no installed system is left to reach; the removal finishes alone.
		if !write {
			return engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: digest([]string{alloc.Identity, domainUndefined})}, nil
		}
		if err = d.allocation().Remove(ctx, vm, alloc); err != nil {
			return none, err
		}
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	j, err := d.prepare(ctx, s, r)
	if err != nil {
		return none, err
	}
	return d.removeGuest(ctx, s, r, j, vm, alloc, on, write)
}

// OS-50, PROVIDERS-7, PROVIDERS-8: unregister, stop hard, then delete.
// The libvirt removal reads the domain back absent before it reports.
func (d osInstall) removeGuest(ctx context.Context, s plan.Step, r engine.Record, j osJob, vm plan.Step, alloc engine.Record, on, write bool) (engine.Observation, error) {
	var none engine.Observation
	consumer, registered, err := recordedConsumer(j, r)
	if err != nil {
		return none, err
	}
	pending := engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: digest([]string{j.hash, alloc.Identity, consumer.UID, consumer.Name})}
	if !write {
		return pending, nil
	}
	check := vm
	check.Action = "check"
	vmDriver := d.allocation()
	control := Control{local: d.run, driver: vmDriver, step: check, record: alloc, owner: d.active.ID, name: d.name}
	if registered && !withdrawn(d.journal(), s, r) {
		if err = d.unregisterInstalled(ctx, s, r, j, consumer, control, on); err != nil {
			return none, err
		}
		on = false
	}
	if on {
		if state, err := control.invoke(ctx, "stop", true); err != nil || state.Power != "off" {
			return none, errors.Join(diagnostics.ErrMachineOn, err)
		}
	}
	if err = vmDriver.Remove(ctx, vm, alloc); err != nil {
		return none, err
	}
	return engine.Observation{State: "absent", Stopped: true}, nil
}

// Supply cloud-init only the network needed to enroll the clone. The
// ordinary NMState checkpoint then applies the complete declared network.
func cloneSeed(n nodeNetwork, i anaconda.Installation, size int64) (object, error) {
	links := object{}
	network := object{"version": 2, "ethernets": links}
	for _, nic := range n.Interfaces {
		name, mac := nic["name"], nic["macAddress"]
		if name == "" || mac == "" || links[name] != nil {
			return nil, layoutError
		}
		links[name] = object{"match": object{"macaddress": mac}, "set-name": name, "dhcp4": false, "dhcp6": false}
	}
	base := i.Interface
	if i.VLANBase != "" {
		base = i.VLANBase
	}
	target, _ := links[base].(object)
	if len(i.BondPorts) > 0 {
		params := object{}
		for _, option := range i.BondOptions {
			k, v, ok := strings.Cut(option, "=")
			if !ok || k == "" || v == "" {
				return nil, layoutError
			}
			params[k] = v
		}
		for _, name := range i.BondPorts {
			if links[name] == nil {
				return nil, layoutError
			}
		}
		target = object{"interfaces": i.BondPorts, "parameters": params}
		network["bonds"] = object{base: target}
	}
	if target == nil || i.Address == "" || size <= 0 {
		return nil, layoutError
	}
	if i.VLANBase != "" {
		target = object{"id": i.VLANID, "link": base}
		network["vlans"] = object{i.Interface: target}
	}
	target["addresses"] = []string{fmt.Sprintf("%s/%d", i.Address, i.Prefix)}
	if i.Gateway != "" {
		target["routes"] = []object{{"to": "0.0.0.0/0", "via": i.Gateway}}
	}
	if len(i.Nameservers) > 0 {
		target["nameservers"] = object{"addresses": i.Nameservers}
	}
	data := object{"ssh_deletekeys": true, "disable_root": true, "ssh_pwauth": false, "write_files": []object{}}
	if len(i.NTPServers) > 0 {
		data["ntp"] = object{"enabled": true, "servers": i.NTPServers}
	}
	return object{"keyType": "ecdsa", "network": network, "userData": data, "growRootFilesystem": false, "rootDiskBytes": size}, nil
}
