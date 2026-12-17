package providers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type sphereHost struct {
	*runtime
	run       preparingRunner
	name      string
	spec      *api.VSphereProvider
	allocated map[string]*sphereVM
}

// An installed guest is allocated by its own step, which precedes the install
// step in the plan; the template clone is part of that allocation request.
func (h *sphereHost) guest(s plan.Step, name string, m *api.MachineSpec, profile *api.MachineInstallProfileSpec) (engine.Driver, error) {
	if m.OS.Install == nil {
		return h.machine(name, m.Hardware)
	}
	if s.Action != "allocate" {
		if vm, ok := h.allocated[s.ID+"/allocate"]; ok {
			return osInstall{runtime: h.runtime, guest: vm, run: h.run, name: name, m: m, profile: profile}, nil
		}
		return nil, nil
	}
	vm, err := h.machine(name, m.Hardware)
	if err != nil {
		return nil, err
	}
	vm.request["identity"].(object)["block"] = s.ID
	if clone := profile.VSphereClone; clone != nil {
		vm.request["template"] = clone.Template
	}
	h.allocated[s.ID] = vm
	return vm, nil
}

func (h *sphereHost) hostNetwork(string) engine.Driver { return nil }

type sphereVM struct {
	*sphereHost
	center  api.VCenter
	request object
	disks   []string
}

type sphereDisk struct {
	Name      string `json:"name"`
	Key       int    `json:"key"`
	Backing   string `json:"backing"`
	UUID      string `json:"uuid"`
	Datastore string `json:"datastore"`
}

type sphereEvidence struct {
	SourcePin, BIOSUUID                                                                  string
	Request, VCenterUUID, InstanceUUID, MoRef, Owner, Power, VMHome, StagingDatastoreRef string
	Answered, Absent, Owned, Foreign, InFlight, Retiring, Postcondition                  bool
	Disks                                                                                []sphereDisk
}

func centerURL(c api.VCenter) string {
	return "https://" + net.JoinHostPort(c.Server, strconv.Itoa(orDefault(c.Port, 443)))
}

// A new route or login cannot inherit proof of the old session's rights.
func (h *sphereHost) sessionBasis(vc api.VCenter) string {
	return digest([]string{centerURL(vc), vc.CredentialsRef, h.op.SecretVersions[vc.CredentialsRef], vc.TrustBundleRef, h.op.SecretVersions[vc.TrustBundleRef]})
}

func placementFields(p api.VSpherePlacement) object {
	return object{"datacenter": p.Datacenter, "computeCluster": p.ComputeCluster, "resourcePool": p.ResourcePool, "datastore": p.Datastore, "folder": p.Folder}
}

func (h *sphereHost) call(ctx context.Context, center api.VCenter, book string, request object, values map[string]string, save func([]byte) error) (sphereEvidence, error) {
	var none sphereEvidence
	secret, err := h.secret(center.CredentialsRef)
	if err != nil {
		return none, err
	}
	parts := map[string][]byte{"controllerUser": secret["username"], "controllerPassword": secret["password"]}
	if center.TrustBundleRef != "" {
		cert, err := h.secret(center.TrustBundleRef)
		if err != nil {
			return none, err
		}
		parts["controllerCA"] = cert["ca.crt"]
	}
	for _, part := range parts {
		if len(part) == 0 {
			return none, hostNotReady
		}
	}
	material, cleanup, err := runner.Lend(parts)
	if err != nil {
		return none, err
	}
	defer cleanup()
	const prefix = "bootwright_substrate_vsphere_"
	hash := digest(request)
	vars := object{prefix + "request": request, prefix + "digest": hash, prefix + "material": material}
	if values != nil {
		vars[prefix+"values"] = values
	}
	path := "substrate/vsphere_" + book + ".yml"
	play, err := runner.BookFor(path)
	if err != nil {
		return none, err
	}
	var raw []byte
	if save != nil {
		raw, err = h.run.Prepared(ctx, play, vars, save)
	} else {
		raw, err = h.run.Local(ctx, play, vars)
	}
	if err != nil {
		return none, err
	}
	var result struct{ Evidence sphereEvidence }
	if json.Unmarshal(raw, &result) != nil || result.Evidence.Request != hash {
		return none, hostNotReady
	}
	e := result.Evidence
	if e.Foreign {
		return none, diagnostics.ErrIdentityMismatch
	}
	if !e.Answered || !e.Postcondition || e.VCenterUUID == "" || e.InFlight || e.Retiring {
		return none, hostNotReady
	}
	return e, nil
}

func (h *sphereHost) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var receipts []engine.Receipt
	seen := map[string]bool{}
	for _, vc := range h.spec.VCenters {
		placements := []object{}
		for _, p := range h.spec.Placements {
			if p.VCenterRef == vc.Name {
				placements = append(placements, placementFields(p))
			}
		}
		request := object{"server": centerURL(vc), "tlsVerify": true, "placements": placements}
		evidence, err := h.call(ctx, vc, "host_observe", request, nil, nil)
		if err != nil {
			return engine.Observation{}, err
		}
		if seen[evidence.VCenterUUID] {
			return engine.Observation{}, hostNotReady
		}
		seen[evidence.VCenterUUID] = true
		receipts = append(receipts, engine.Receipt{Kind: "VCenter", Name: vc.Name, UID: evidence.VCenterUUID, Basis: h.sessionBasis(vc)})
	}
	slices.SortFunc(receipts, func(a, b engine.Receipt) int { return strings.Compare(a.Name, b.Name) })
	if len(receipts) == 0 {
		return engine.Observation{}, hostNotReady
	}
	if len(r.Receipts) > 0 && !slices.Equal(receipts, r.Receipts) {
		return engine.Observation{State: "foreign"}, nil
	}
	id := digest(receipts)
	return engine.Observation{State: "present", Identity: id, Verified: true, Pin: id, Receipts: receipts}, nil
}

func (h *sphereHost) Act(context.Context, plan.Step, engine.Record) error { return hostNotReady }

func sphereMAC(owner, machine string, nic api.MachineNIC) string {
	if nic.MACAddress != "" {
		return nic.MACAddress
	}
	sum := sha256.Sum256([]byte(owner + "\x00" + machine + "\x00" + nic.Name))
	return fmt.Sprintf("00:50:56:%02x:%02x:%02x", sum[0]&63, sum[1], sum[2])
}

func (h *sphereHost) machine(name string, hw *api.MachineHardware) (*sphereVM, error) {
	p := h.spec
	if err := excludeGuest(hw.NICs, func(nic api.MachineNIC) string { return sphereMAC(h.active.ID, name, nic) }); err != nil {
		return nil, err
	}
	var profile api.MachineProfile
	for _, item := range p.MachineProfiles {
		if item.Name == hw.ProfileRef {
			profile = h.allocation(name, item)
		}
	}
	var place api.VSpherePlacement
	for _, item := range p.Placements {
		if item.Name == profile.PlacementRef {
			place = item
		}
	}
	var vc api.VCenter
	for _, item := range p.VCenters {
		if item.Name == place.VCenterRef {
			vc = item
		}
	}
	if vc.Name == "" || hw.Firmware != nil {
		return nil, hostNotReady
	}
	interfaces := []object{}
	for _, nic := range hw.NICs {
		idx := slices.IndexFunc(p.NetworkAttachments, func(a api.VSphereAttachment) bool {
			return nic.AttachmentRef == a.Name || nic.AttachmentRef == "" && len(p.NetworkAttachments) == 1
		})
		if idx < 0 {
			return nil, hostNotReady
		}
		a := p.NetworkAttachments[idx]
		tags := []int{}
		mtu := 0
		for _, ref := range append([]string{a.UntaggedNetworkRef}, a.TaggedNetworkRefs...) {
			nw, ok := h.index["Network/"+ref].Spec.(*api.NetworkSpec)
			if !ok {
				return nil, hostNotReady
			}
			mtu = max(mtu, orDefault(nw.MTU, 1500))
			if ref != a.UntaggedNetworkRef {
				if nw.VLAN == nil {
					return nil, hostNotReady
				}
				tags = append(tags, *nw.VLAN)
			}
		}
		slices.Sort(tags)
		interfaces = append(interfaces, object{"name": nic.Name, "macAddress": sphereMAC(h.active.ID, name, nic), "portgroup": a.Portgroup, "mtu": mtu, "taggedVLANs": tags})
	}
	staging := api.ISOStaging{}
	if place.ISOStaging != nil {
		staging = *place.ISOStaging
	}
	id := object{"block": "Machine/" + name, "object": name, "context": h.active.Name, "ownershipId": h.active.ID}
	owner := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{"bootwright.substrate.vsphere.incarnation-v1", h.active.Name, name, h.active.ID}, "\x00"))))
	disks := []object{}
	names := []string{"root"}
	for _, disk := range profile.DataDisks {
		disks = append(disks, object{"name": disk.Name, "sizeGiB": disk.SizeGiB})
		names = append(names, disk.Name)
	}
	req := object{
		"version": "machine-vsphere-v1", "name": name, "owner": owner, "identity": id, "provider": h.name,
		"server": centerURL(vc), "credentialsRef": vc.CredentialsRef, "tlsVerify": true,
		"cpu": profile.CPU, "memoryMiB": profile.MemoryMiB, "diskGiB": profile.DiskGiB,
		"tpm": profile.TPM != nil, "interfaces": interfaces, "dataDisks": disks,
		"stagingDatastore": cmp.Or(staging.Datastore, place.Datastore), "stagingFolder": cmp.Or(staging.Folder, "bootwright-vmedia"),
		"placement": object{"connection": "local"}, "budgets": object{"cancelSeconds": 60, "createSeconds": 600, "overheadSeconds": 60, "taskSeconds": 120, "tasks": 4},
		"termination": object{"graceSeconds": 90},
	}
	if vc.TrustBundleRef != "" {
		req["trustBundleRef"] = vc.TrustBundleRef
	}
	maps.Copy(req, placementFields(place))
	return &sphereVM{h, vc, req, names}, nil
}

func (d *sphereVM) ExclusiveResource() string { return "vcenter/" + centerURL(d.center) }

// The port pins the vCenter, VM, backing and staging datastore of the
// recorded allocation on every operation.
func (d *sphereVM) pin(r engine.Record) (portPin, error) {
	native, err := d.vmPin(r)
	if err != nil {
		return portPin{}, err
	}
	raw, err := json.Marshal(native)
	if err != nil {
		return portPin{}, err
	}
	volume, err := d.mediaVolume()
	if err != nil {
		return portPin{}, err
	}
	return portPin{Arm: "vsphere", ControllerKind: "vsphere", Endpoint: centerURL(d.center), Login: d.center.CredentialsRef, Bundle: d.center.TrustBundleRef,
		UUID: textField(native, "vcenterUUID"), Serial: string(raw), MediaVolume: volume, TPM: d.request["tpm"]}, nil
}

// Every purpose lends the same vCenter login.
func (d *sphereVM) credentials(context.Context, portPurpose, bool) (portSecret, error) {
	auth, bundle, err := d.read(d.center.CredentialsRef, d.center.TrustBundleRef)
	if err != nil {
		return portSecret{}, err
	}
	s := portSecret{User: auth["username"], Password: auth["password"]}
	if d.center.TrustBundleRef != "" {
		s.CA = bundle["ca.crt"]
	}
	return s, nil
}

func (d *sphereVM) mediaVolume() (string, error) {
	raw, err := json.Marshal(object{"name": d.request["name"], "owner": d.request["owner"], "datacenter": d.request["datacenter"], "datastore": d.request["stagingDatastore"], "folder": d.request["stagingFolder"]})
	return string(raw), err
}

// Reconstruct only the identity and backing fields used by the native guard.
func (d *sphereVM) vmPin(r engine.Record) (object, error) {
	if len(r.Receipts) == 0 {
		if r.Identity != "" {
			return nil, hostNotReady
		}
		return object{}, nil
	}
	a := r.Receipts
	if len(a) != 3+2*len(d.disks) || a[2].Kind != "BIOS" || a[2].Basis != a[0].UID || !systemUUID.MatchString(a[2].UID) || a[0].Kind != "VSphereVM" || a[1].Kind != "VMHome" || a[1].Basis != a[0].UID || digest(a) != r.Identity {
		return nil, hostNotReady
	}
	disks := []sphereDisk{}
	for i, name := range d.disks {
		disk, file := a[3+2*i], a[4+2*i]
		key, err := strconv.Atoi(file.Basis)
		if err != nil || key <= 0 || disk.Kind != "VMDK" || file.Kind != "VMDKBacking" || disk.Name != name || disk.UID != file.UID {
			return nil, hostNotReady
		}
		disks = append(disks, sphereDisk{name, key, file.Name, disk.UID, disk.Basis})
	}
	return object{"vcenterUUID": a[0].Basis, "instanceUUID": a[0].UID, "biosUUID": a[2].UID, "moRef": a[0].Name, "vmHome": a[1].Name, "stagingDatastoreRef": a[1].UID,
		"owner": d.request["owner"].(string) + ":" + r.Creator, "disks": disks, "postcondition": true}, nil
}

func (d *sphereVM) invoke(ctx context.Context, s plan.Step, r engine.Record, verb string) (sphereEvidence, error) {
	var none sphereEvidence
	pin, err := d.vmPin(r)
	if err != nil {
		return none, err
	}
	state, err := d.active.Records()
	if err != nil {
		return none, err
	}
	host := state.Records["MachineProvider/"+d.name]
	if host.Outcome != "" {
		if host.Outcome != "done" {
			return none, hostNotReady
		}
		found := false
		for _, ref := range host.Receipts {
			if ref.Kind == "VCenter" && ref.Name == d.center.Name && ref.Basis == d.sessionBasis(d.center) && ref.UID != "" {
				if id := textField(pin, "vcenterUUID"); id != "" && id != ref.UID {
					return none, hostNotReady
				}
				pin["vcenterUUID"] = ref.UID
				found = true
			}
		}
		if !found {
			return none, hostNotReady
		}
	}
	source := "create"
	if r.ApprovedPin != "" {
		vc := r.ApprovedPin
		if d.request["template"] != nil {
			var revision string
			vc, source, revision, err = templatePin(r.ApprovedPin)
			if err != nil {
				return none, err
			}
			pin["sourcePin"] = source + "/" + revision
		}
		if id := textField(pin, "vcenterUUID"); id != "" && id != vc {
			return none, hostNotReady
		}
		pin["vcenterUUID"] = vc
	}
	if verb != "observe" && textField(pin, "vcenterUUID") == "" {
		return none, hostNotReady
	}
	serialized, err := json.Marshal(pin)
	if err != nil {
		return none, err
	}
	operation := cmp.Or(r.Creator, d.op.ID)
	values := map[string]string{"operation": operation, "block": s.ID, "registered": r.Registered.UTC().Format(time.RFC3339Nano), "pinned": string(serialized), "intents": "[]"}
	owner := d.request["owner"].(string) + ":" + operation
	key := s.ID + "/creation"
	var save func([]byte) error
	if verb == "apply" {
		save = func(data []byte) error {
			var proof object
			if json.Unmarshal(data, &proof) != nil || proof["name"] != d.request["name"] || proof["owner"] != owner || proof["block"] != s.ID || proof["source"] != source || proof["vcenterUUID"] != pin["vcenterUUID"] || textField(proof, "eventSince.time") == "" {
				return hostNotReady
			}
			return d.active.SaveOutputs(key, attempt(r), map[string][]byte{"intent": data})
		}
	} else if r.Creator != "" && len(r.Receipts) == 0 {
		parts, err := d.active.Outputs(key, attempt(r))
		if err != nil || !json.Valid(parts["intent"]) {
			return none, hostNotReady
		}
		values["intents"] = "[" + string(parts["intent"]) + "]"
	}
	e, err := d.call(ctx, d.center, "machine_"+verb, d.request, values, save)
	if err != nil {
		return none, err
	}
	// MACHINES-68: the retiring install step stops its guest before deletion.
	retiring := s.Action == "destroy" && s.ID == s.Object+"/allocate"
	running := verb == "observe" && r.Outcome == "done" && len(r.Receipts) > 0 && e.Power == "poweredOn" && (retiring || s.Action != "destroy" && (s.Action == "check" || s.Action == "allocate" && state.Records[s.Object].Creator != "" || d.clusterOwnsGuest(strings.TrimPrefix(s.Object, "Machine/"))))
	if id := textField(pin, "vcenterUUID"); id != "" && id != e.VCenterUUID || e.Owned == e.Absent || e.Owned && (e.Owner != owner || e.Power != "poweredOff" && !running) {
		return none, hostNotReady
	}
	return e, nil
}

func (d *sphereVM) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	o, _, err := d.observe(ctx, s, r)
	return o, err
}

// observe also returns the power state that vCenter reported.
func (d *sphereVM) observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, string, error) {
	var none engine.Observation
	e, err := d.invoke(ctx, s, r, "observe")
	if err != nil {
		return none, "", err
	}
	if e.Absent {
		if e.StagingDatastoreRef == "" {
			return none, "", hostNotReady
		}
		approved := e.VCenterUUID
		if d.request["template"] != nil && s.Action != "destroy" {
			approved += "/" + e.SourcePin
			if _, _, _, err = templatePin(approved); err != nil {
				return none, "", err
			}
		}
		if r.Creator != "" && s.Action != "destroy" && !retryAllocation(s, r, approved) {
			return none, "", hostNotReady
		}
		return absentAllocation(s, r, approved), "", nil
	}
	if r.Creator == "" || !systemUUID.MatchString(e.BIOSUUID) || e.InstanceUUID == "" || e.MoRef == "" || e.VMHome == "" || e.StagingDatastoreRef == "" || len(e.Disks) != len(d.disks) {
		return none, "", hostNotReady
	}
	receipts := []engine.Receipt{{Kind: "VSphereVM", Name: e.MoRef, UID: e.InstanceUUID, Basis: e.VCenterUUID}, {Kind: "VMHome", Name: e.VMHome, UID: e.StagingDatastoreRef, Basis: e.InstanceUUID}, {Kind: "BIOS", Name: e.MoRef, UID: e.BIOSUUID, Basis: e.InstanceUUID}}
	seen := map[string]bool{}
	for i, item := range e.Disks {
		if item.Name != d.disks[i] || item.Key <= 0 || item.UUID == "" || item.Backing == "" || item.Datastore == "" || seen[item.UUID] {
			return none, "", hostNotReady
		}
		seen[item.UUID] = true
		receipts = append(receipts, engine.Receipt{Kind: "VMDK", Name: item.Name, UID: item.UUID, Basis: item.Datastore}, engine.Receipt{Kind: "VMDKBacking", Name: item.Backing, UID: item.UUID, Basis: strconv.Itoa(item.Key)})
	}
	if len(r.Receipts) > 0 && !slices.Equal(receipts, r.Receipts) {
		return engine.Observation{State: "foreign"}, "", nil
	}
	pin := e.VCenterUUID
	if d.request["template"] != nil {
		vc, _, _, err := templatePin(r.ApprovedPin)
		if err != nil || vc != pin {
			return none, "", hostNotReady
		}
		pin = r.ApprovedPin
	}
	return engine.Observation{State: "present", Verified: true, Identity: digest(receipts), Pin: pin, Receipts: receipts}, e.Power, nil
}

func (d *sphereVM) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	if (r.Attempt != 1 && (r.Continuation != "retry-allocation" || !r.StopRequired)) || r.Creator == "" || r.ApprovedPin == "" || r.Identity != "" {
		return hostNotReady
	}
	e, err := d.invoke(ctx, s, r, "apply")
	if err != nil {
		return err
	}
	if !e.Owned {
		return hostNotReady
	}
	return nil
}

func (d *sphereVM) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Identity == "" || r.Creator == "" || len(r.Receipts) == 0 {
		return hostNotReady
	}
	e, err := d.invoke(ctx, s, r, "destroy")
	if err != nil {
		return err
	}
	if !e.Absent {
		return hostNotReady
	}
	return nil
}

var sourceTicket = regexp.MustCompile(`^([^/]+)/(vm-[0-9]+)/([0-9a-f]{64})$`)

func templatePin(pin string) (string, string, string, error) {
	fields := sourceTicket.FindStringSubmatch(pin)
	if len(fields) != 4 {
		return "", "", "", hostNotReady
	}
	return fields[1], fields[2], fields[3], nil
}
