package providers

import (
	"context"
	"fmt"
	"strings"

	"github.com/crmarques/bootwright/internal/anaconda"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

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
	observed, err := d.guest.Observe(ctx, step, rec)
	if err != nil || !observed.Verified || observed.Identity != rec.Identity {
		return empty, root, port, installUnverified
	}
	pin, err := d.guest.vmPin(rec)
	if err != nil {
		return empty, root, port, err
	}
	disks, _ := pin["disks"].([]sphereDisk)
	root.WWN, err = sphereRootWWN(disks)
	if err != nil {
		return empty, root, port, err
	}
	root.Size = int64(rec.Profile.DiskGiB) << 30
	control := Control{record: rec, driver: d.guest}
	port, err = control.access(ctx, false)
	if err != nil {
		return empty, root, port, err
	}
	observed.Pin = rec.Identity
	return observed, root, port, nil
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
