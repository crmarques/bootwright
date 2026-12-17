package providers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

const imagesRoot = "/var/lib/libvirt/images/bootwright"

type hypervisor struct {
	*runtime
	spec         *api.LibvirtProvider
	name         string
	run          runner.LocalRunner
	request      object
	profiles     map[string]api.MachineProfile
	managed      map[string]object
	attachments  []api.LibvirtAttachment
	allocated    map[string]*domain
	memory, disk int
}
type domain struct {
	*hypervisor
	guest object
}

func libvirtID(owner, kind, name string) string {
	hash := sha256.Sum256([]byte(owner + "\x00" + kind + "\x00" + name))
	hash[6] = hash[6]&15 | 128
	hash[8] = hash[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", hash[:4], hash[4:6], hash[6:8], hash[8:10], hash[10:16])
}
func (h *hypervisor) identity(kind, name string) object {
	return object{"context": h.active.Name, "object": name, "ownershipId": h.active.ID, "block": kind + "/" + name}
}
func (h *hypervisor) ExclusiveResource() string { return "libvirt/" + h.spec.MachineRef }

func (p *runtime) libvirt(local runner.LocalRunner, name string, spec *api.LibvirtProvider) (*hypervisor, error) {
	h := &hypervisor{runtime: p, spec: spec, name: name, run: local, profiles: map[string]api.MachineProfile{}, allocated: map[string]*domain{}}
	m, ok := p.index["Machine/"+spec.MachineRef].Spec.(*api.MachineSpec)
	if !ok {
		return nil, hostNotReady
	}
	connection := "local"
	if m.OS.Install != nil {
		rr, ok := local.(remoteRunner)
		if !ok {
			return nil, hostNotReady
		}
		h.run = placement{rr, p, spec.MachineRef}
		connection = "ssh"
	} else if m.Access == nil || m.Access.Local == nil {
		return nil, hostNotReady
	}
	for _, profile := range spec.MachineProfiles {
		h.profiles[profile.Name] = profile
	}
	if reserve := spec.CapacityReserve; reserve != nil {
		h.memory = orDefault(reserve.MemoryMiB, 0)
		h.disk = orDefault(reserve.DiskGiB, 0)
	}
	for id, o := range p.index {
		machine, ok := o.Spec.(*api.MachineSpec)
		if !ok || machine.Hardware == nil || machine.Hardware.ProviderRef != name {
			continue
		}
		profile, ok := h.profiles[machine.Hardware.ProfileRef]
		if !ok {
			return nil, hostNotReady
		}
		profile = p.allocation(strings.TrimPrefix(id, "Machine/"), profile)
		h.memory += profile.MemoryMiB
		h.disk += profile.DiskGiB
		for _, data := range profile.DataDisks {
			h.disk += data.SizeGiB
		}
	}
	networks := []object{}
	for _, a := range spec.NetworkAttachments {
		networks = append(networks, object{"name": a.Name, "managed": false, "bridge": a.Bridge})
	}
	base := "bootwright-" + p.active.Name + "-" + name
	h.request = object{
		"identity": h.identity("MachineProvider", name), "version": "substrate-host-libvirt-v1",
		"placement": object{"connection": connection, "machine": spec.MachineRef},
		"uri":       "qemu:///system", "provisioned": true, "networks": networks,
		"packages": []string{"libvirt-client", "libvirt-daemon", "libvirt-daemon-driver-network", "libvirt-daemon-driver-qemu", "libvirt-daemon-driver-storage-core", "qemu-img", "qemu-kvm-core", "swtpm", "swtpm-tools"},
		"services": []string{"virtqemud.service", "virtnetworkd.service", "virtstoraged.service"},
		"poolPath": filepath.Join(imagesRoot, p.active.Name, "providers", name, "vmedia"), "poolName": base + "-vmedia", "poolUUID": libvirtID(p.active.ID, "pool", name),
		"routingUnit": base + "-routing.service", "firewallReadyUnit": base + "-firewalld-ready.service", "vlanRefusalUnit": base + "-vlan-refusal.service",
	}
	if err := h.networkLayout(); err != nil {
		return nil, err
	}
	return h, nil
}

// MACHINES-74: an installed guest is allocated by its own step, which
// precedes the install step; the install step drives the allocated domain.
func (h *hypervisor) guest(s plan.Step, name string, m *api.MachineSpec, profile *api.MachineInstallProfileSpec) (engine.Driver, error) {
	if m.OS.Install == nil {
		if m.OS.Uninstalled == nil && m.OS.ClusterInstalled == nil {
			return nil, nil
		}
		return h.machine(name, m.Hardware)
	}
	if s.Action != "allocate" {
		run, ok := h.run.(preparingRunner)
		if vm, found := h.allocated[s.ID+"/allocate"]; found && ok {
			return osInstall{runtime: h.runtime, domain: vm, run: run, name: name, m: m, profile: profile}, nil
		}
		return nil, nil
	}
	vm, err := h.machine(name, m.Hardware)
	if err != nil {
		return nil, err
	}
	h.installRoot(vm, name)
	h.allocated[s.ID] = vm
	return vm, nil
}

// MACHINES-73: the installer selects its root disk by WWN, which only a SCSI
// disk presents, so an installed Machine's root is the first SCSI target.
func (h *hypervisor) installRoot(d *domain, name string) {
	disks := d.guest["disks"].([]object)
	root := disks[0]
	root["bus"], root["target"], root["media"], root["rotationRate"] = "scsi", "sda", "ssd", 1
	root["wwn"] = "0x5" + digest([]string{h.active.ID, name, "root"})[:15]
	for _, disk := range disks[1:] {
		if disk["bus"] == "scsi" {
			disk["target"] = "sd" + string(textField(disk, "target")[2]+1)
		}
	}
}

// PROVIDERS-59
func libvirtDiskSerial(owner, machine, disk string) string {
	return "bw" + digest([]string{owner, machine, disk})[:18]
}

func (h *hypervisor) hostNetwork(name string) engine.Driver {
	if h.managed[name] == nil {
		return nil
	}
	return libvirtNetwork{h, h.managed[name]}
}

func (h *hypervisor) machine(name string, hw *api.MachineHardware) (*domain, error) {
	profile, ok := h.profiles[hw.ProfileRef]
	if !ok || hw.Firmware != nil {
		return nil, hostNotReady
	}
	profile = h.allocation(name, profile)
	mac := func(nic api.MachineNIC) string { return derivedGuestMAC(h.active.ID, name, nic) }
	if err := excludeGuest(hw.NICs, mac); err != nil {
		return nil, err
	}
	interfaces := []object{}
	for _, nic := range hw.NICs {
		attachments := h.attachments
		i := slices.IndexFunc(attachments, func(a api.LibvirtAttachment) bool {
			return a.Name == nic.AttachmentRef || nic.AttachmentRef == "" && len(attachments) == 1
		})
		if i < 0 {
			return nil, hostNotReady
		}
		a := attachments[i]
		mtu := 0
		for _, ref := range append([]string{a.UntaggedNetworkRef}, a.TaggedNetworkRefs...) {
			if ref == "" {
				continue
			}
			n, ok := h.index["Network/"+ref].Spec.(*api.NetworkSpec)
			if !ok {
				return nil, hostNotReady
			}
			mtu = max(mtu, orDefault(n.MTU, 1500))
		}
		interfaces = append(interfaces, object{"name": nic.Name, "network": textField(h.managed[a.Name], "name"), "bridge": a.Bridge, "macAddress": mac(nic), "mtu": mtu})
	}
	directory := filepath.Join(imagesRoot, h.active.Name, "machines", name)
	disks := []object{{"name": "root", "sizeGiB": profile.DiskGiB, "target": "vda", "path": filepath.Join(directory, "root.qcow2")}}
	virtio, scsi := 'b', 'a'
	for _, data := range profile.DataDisks {
		d := object{"name": data.Name, "sizeGiB": data.SizeGiB, "path": filepath.Join(directory, data.Name+".qcow2"), "serial": libvirtDiskSerial(h.active.ID, name, data.Name)}
		if data.Media != "" {
			rate := 1
			if data.Media == "hdd" {
				rate = 7200
			}
			d["bus"], d["target"], d["media"], d["rotationRate"] = "scsi", "sd"+string(scsi), data.Media, rate
			scsi++
		} else {
			d["target"] = "vd" + string(virtio)
			virtio++
		}
		disks = append(disks, d)
	}
	return &domain{h, object{"identity": h.identity("Machine", name), "version": "machine-libvirt-v1", "placement": h.request["placement"],
		"domain": "bootwright-" + h.active.Name + "-" + name, "uuid": libvirtID(h.active.ID, "domain", name), "uri": h.request["uri"],
		"poolName": h.request["poolName"], "poolPath": h.request["poolPath"], "directory": directory, "disks": disks, "interfaces": interfaces,
		"vcpu": profile.CPU, "memoryMiB": profile.MemoryMiB, "tpm": profile.TPM != nil}}, nil
}

type libvirtEvidence struct {
	Routing struct {
		Answered, Present, Loaded, Owned, Enabled, Forwarding bool
		State, Name                                           string
	}
	Connections []struct {
		Name                      string
		Owned, Definition, Active bool
	}
	Absent, Answered, Owned, Postcondition, Hypervisor, URI, PoolAnswered, PoolOwned, Directory, Held, Untouched bool
	System, State, Request, Domain, Pool, MarkedCreator                                                          string
	MemoryMiB, DiskGiB, Media                                                                                    int
}

func (h *hypervisor) call(ctx context.Context, kind, verb string, req object, r engine.Record) (libvirtEvidence, error) {
	return h.callWith(ctx, kind, verb, req, r, nil)
}

func (h *hypervisor) callWith(ctx context.Context, kind, verb string, req object, r engine.Record, extra object) (libvirtEvidence, error) {
	var result struct{ Evidence libvirtEvidence }
	prefix := "bootwright_substrate_" + kind + "_"
	hash := digest(req)
	values := object{"creator": cmp.Or(r.Creator, h.op.ID)}
	maps.Copy(values, extra)
	if verb == "control" {
		values["command"] = req["command"]
		req = req["domainRequest"].(object)
	}
	variables := object{prefix + "request": req, prefix + "values": values, prefix + "material": object{}, prefix + "digest": hash}
	book := "substrate/libvirt_" + kind + "_" + verb + ".yml"
	if kind == "network" {
		book = "substrate/libvirt_network.yml"
		values["operation"] = verb
	}
	play, err := runner.BookFor(book)
	if err != nil {
		return libvirtEvidence{}, err
	}
	data, err := h.run.Local(ctx, play, variables)
	if err != nil {
		return libvirtEvidence{}, err
	}
	if json.Unmarshal(data, &result) != nil || result.Evidence.Request != hash {
		return libvirtEvidence{}, hostNotReady
	}
	return result.Evidence, nil
}
func (h *hypervisor) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	e, err := h.call(ctx, "host", "observe", h.request, r)
	if err != nil {
		return engine.Observation{}, err
	}
	id := textField(h.request, "poolUUID")
	if e.Absent && e.Postcondition && e.URI && e.PoolAnswered && !e.Directory && e.Pool == "" {
		return engine.Observation{State: "absent", Stopped: true, Pin: id}, nil
	}
	if !e.URI && !e.Directory && !e.Hypervisor && r.Creator == "" && s.Action != "destroy" {
		if e.Untouched && id != "" && r.Identity == "" && r.Outcome == "" {
			return engine.Observation{State: "absent", Stopped: true, Pin: id, Note: "Install hypervisor packages and check native ownership before creating the media pool"}, nil
		}
		return engine.Observation{State: "unknown", Note: "The hypervisor does not answer and some trace of the provider is on the host"}, nil
	}
	if !e.Postcondition || !e.PoolOwned || !e.PoolAnswered || e.Pool != "active" || !e.Directory || !e.URI || r.Creator == "" {
		return engine.Observation{}, hostNotReady
	}
	receipts := h.receipts()
	if len(e.Connections)+1 != len(receipts) || r.Identity != "" && !slices.Equal(receipts, r.Receipts) {
		return engine.Observation{}, hostNotReady
	}
	if routing, ok := h.request["routing"].(object); ok {
		table := e.Routing
		if !table.Answered || !table.Present || !table.Loaded || !table.Owned || !table.Enabled || table.State != "active" || table.Name != h.request["routingUnit"] || routing["forwarding"] == true && !table.Forwarding {
			return engine.Observation{}, hostNotReady
		}
	}
	for _, r := range receipts[1:] {
		if !slices.ContainsFunc(e.Connections, func(c struct {
			Name                      string
			Owned, Definition, Active bool
		}) bool {
			return c.Name == r.Name && c.Owned && c.Active && c.Definition
		}) {
			return engine.Observation{}, hostNotReady
		}
	}
	return engine.Observation{State: "present", Identity: id, Pin: id, Verified: true, Receipts: receipts}, nil
}
func (h *hypervisor) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	return h.effect(ctx, s, r, "host", h.request, "apply")
}
func (h *hypervisor) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	return h.effect(ctx, s, r, "host", h.request, "destroy")
}

func (h *hypervisor) effect(ctx context.Context, s plan.Step, r engine.Record, kind string, req object, verb string) error {
	id := textField(req, "poolUUID")
	if kind == "machine" {
		id = textField(req, "uuid")
	}
	if kind == "network" {
		id = textField(req, "network.uuid")
	}
	valid := len(r.Receipts) == 1 && r.Receipts[0].UID == id && r.Receipts[0].Basis == digest(req)
	if kind == "host" {
		valid = slices.Equal(r.Receipts, h.receipts())
	}
	if r.Creator == "" || verb == "apply" && (r.ApprovedPin != id || r.Identity != "") || verb == "destroy" && (r.Identity != id || !valid) {
		return hostNotReady
	}
	e, err := h.call(ctx, kind, verb, req, r)
	if err != nil {
		return err
	}
	if !e.Postcondition || e.Absent != (verb == "destroy") {
		return hostNotReady
	}
	return nil
}
func (d *domain) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	o, _, err := d.observe(ctx, s, r)
	return o, err
}

const domainUndefined = "undefined"

// observe also returns the state that libvirt reported for a present domain.
func (d *domain) observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, string, error) {
	var none engine.Observation
	if err := d.ready(); err != nil {
		return none, "", err
	}
	var extra object
	if s.Action == "destroy" {
		extra = object{"retiring": true}
	}
	e, err := d.callWith(ctx, "machine", "observe", d.guest, r, extra)
	if err != nil {
		return none, "", err
	}
	if !e.Answered {
		return none, "", errors.New("safety.unknown-state")
	}
	id := textField(d.guest, "uuid")
	receipt := engine.Receipt{Kind: "LibvirtDomain", Name: textField(d.guest, "domain"), UID: id, Basis: digest(d.guest)}
	if s.Action == "destroy" && e.Domain == "" && (e.Held || e.Media > 0) && r.Creator != "" && r.Identity == id && slices.Equal(r.Receipts, []engine.Receipt{receipt}) {
		// MACHINES-75: an interrupted removal left this domain's own storage or media.
		return engine.Observation{State: "present", Identity: id, Pin: id, Verified: true, Receipts: []engine.Receipt{receipt}}, domainUndefined, nil
	}
	if e.Absent && e.Postcondition && e.Domain == "" {
		if s.Action != "destroy" {
			if e.MemoryMiB <= 0 || e.DiskGiB <= 0 {
				return none, "", errors.New("safety.unknown-state")
			}
			if e.MemoryMiB < d.memory || e.DiskGiB < d.disk {
				return none, "", diagnostics.ErrCapacityExceeded
			}
		}
		return absentAllocation(s, r, id), "", nil
	}
	var takeBack *engine.TakeBack
	if !e.Owned && e.MarkedCreator != "" && r.Creator == "" && r.Identity == "" && r.Outcome == "" && s.Action != "destroy" && e.System == id && e.Domain == d.guest["domain"] {
		// SAFETY-9: the whole mark, disks included, must hold again under
		// the creation it names before it proposes a take back.
		marked := e.MarkedCreator
		if e, err = d.call(ctx, "machine", "observe", d.guest, engine.Record{Creator: marked}); err != nil {
			return none, "", err
		}
		if !e.Answered {
			return none, "", errors.New("safety.unknown-state")
		}
		takeBack = &engine.TakeBack{Mark: d.active.ID, Creator: marked}
		r.Creator = marked
	}
	if !e.Owned || e.System != id || e.Domain != d.guest["domain"] || r.Creator == "" || !e.Postcondition {
		return engine.Observation{State: "foreign"}, "", nil
	}
	if e.State != "shut off" && !(e.State == "running" && d.mayRun(s, r)) {
		return none, "", diagnostics.ErrMachineOn
	}
	return engine.Observation{State: "present", Identity: id, Pin: id, Verified: true, Receipts: []engine.Receipt{receipt}, TakeBack: takeBack}, e.State, nil
}

// A domain runs once an installation owns it: the RHEL install that its
// allocation step precedes, or the cluster that lists it as a node.
func (d *domain) mayRun(s plan.Step, r engine.Record) bool {
	if s.Action == "check" {
		return true
	}
	if s.Action == "destroy" {
		// MACHINES-68: the retiring install step stops its guest before deletion.
		return s.ID == s.Object+"/allocate" && r.Outcome == "done" && len(r.Receipts) > 0
	}
	if r.Outcome != "done" {
		return false
	}
	if s.Action == "allocate" {
		state, err := d.active.Records()
		return err == nil && state.Records[s.Object].Creator != ""
	}
	return d.clusterOwnsGuest(strings.TrimPrefix(s.Object, "Machine/"))
}

func (d *domain) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	return d.effect(ctx, s, r, "machine", d.guest, "apply")
}
func (d *domain) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	return d.effect(ctx, s, r, "machine", d.guest, "destroy")
}

// MACHINES-72: the port is the hypervisor on the controller. The serial slot
// carries the frozen domain request and its creator, so each native port call
// proves the owner mark, UUID, disks and CD-ROM before any effect.
func (d *domain) pin(r engine.Record) (portPin, error) {
	placement, _ := d.guest["placement"].(object)
	id := textField(d.guest, "uuid")
	if placement["connection"] != "local" || r.Outcome != "done" || r.Creator == "" || r.Identity != id || len(r.Receipts) != 1 ||
		r.Receipts[0].UID != id || r.Receipts[0].Basis != digest(d.guest) {
		return portPin{}, hostNotReady
	}
	serial, err := json.Marshal(object{"request": d.guest, "creator": r.Creator})
	if err != nil {
		return portPin{}, err
	}
	return portPin{Arm: "libvirt", ControllerKind: "libvirt", Endpoint: "libvirt:" + textField(d.guest, "domain"), UUID: id, Serial: string(serial),
		MediaVolume: textField(d.guest, "poolPath"), LoginOnly: true, TPM: d.guest["tpm"]}, nil
}

func (d *domain) credentials(context.Context, portPurpose, bool) (portSecret, error) {
	return portSecret{User: []byte(textField(d.guest, "uri"))}, nil
}

func (d *domain) power(ctx context.Context, r engine.Record, verb string, hard bool, out MachineState) (MachineState, error) {
	if len(r.Receipts) != 1 || r.Receipts[0].Basis != digest(d.guest) || r.Identity != d.guest["uuid"] {
		return out, powerRefused
	}
	command := map[string]string{"check": "observe", "start": "start", "stop": "shutdown", "restart": "reboot"}[verb]
	if hard {
		command = map[string]string{"stop": "destroy", "restart": "reset"}[verb]
	}
	if command == "" {
		return out, powerRefused
	}
	book, request := "observe", d.guest
	if command != "observe" {
		book, request = "control", object{"command": command, "domainRequest": d.guest}
	}
	e, err := d.call(ctx, "machine", book, request, r)
	if err != nil {
		return out, err
	}
	if !e.Answered || !e.Owned || !e.Postcondition || e.System != r.Identity || e.Domain != d.guest["domain"] {
		return out, unknownPower
	}
	switch e.State {
	case "running":
		if verb == "stop" {
			return out, unknownPower
		}
		out.Power = "on"
	case "shut off":
		if verb != "check" && verb != "stop" {
			return out, unknownPower
		}
		out.Power = "off"
	default:
		return out, unknownPower
	}
	out.Media = "none"
	return out, nil
}
