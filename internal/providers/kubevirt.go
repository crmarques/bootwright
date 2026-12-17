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
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

var hostNotReady = diagnostics.ErrHostNotReady

const virtctlClient = "virtctl"

// The build's default pair is used only after checking the host.
func virtctlChoice(policy toolPolicy, provider string) (approvedClient, error) {
	pair, ok := policy.Virtualization[provider]
	if !ok {
		version, sum := workspace.ClientDefault(virtctlClient)
		pair = approvedClient{Version: version, ServerVersion: "v" + version, SHA256: sum}
	}
	if pair.ServerVersion == "" || pair.SHA256 == "" {
		return approvedClient{}, unavailableTool
	}
	return pair, nil
}

func (p *runtime) kubevirtToolKeys(keys map[string]bool, spec *api.OpenShiftClusterSpec) {
	for _, node := range spec.Nodes {
		m, ok := p.index["Machine/"+node.MachineRef].Spec.(*api.MachineSpec)
		if !ok || m.Hardware == nil {
			continue
		}
		provider := m.Hardware.ProviderRef
		if host, ok := p.index["MachineProvider/"+provider].Spec.(*api.MachineProviderSpec); ok && host.KubeVirt != nil {
			keys[virtctlClient+"/"+provider] = true
		}
	}
}

// A host is observed once per preview and again at its execution boundary.
// Its descendants receive the verified pins only after that graph edge.
type virtHost struct {
	runtime              *runtime
	machines             map[string]*api.MachineSpec
	spread               map[string]string
	required             map[string]bool
	minNodes             int
	grantPins            []engine.Receipt
	local                runner.LocalRunner
	read                 services.Credentials
	context, owner, name string
	provider             *api.MachineProviderSpec
	request              map[string]any
	pin                  virtPin
}
type virtPin struct {
	ServiceAccount string           `json:"serviceAccount,omitempty"`
	AccountUID     string           `json:"accountUID,omitempty"`
	Cluster        string           `json:"kubeSystemUID"`
	Namespace      string           `json:"namespaceUID"`
	Storage        string           `json:"storageClass"`
	Receipts       []engine.Receipt `json:"receipts"`
}

func (p virtPin) identity() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{p.Cluster, p.Namespace, p.Storage}, "\x00"))))
}

func (h *virtHost) identity(name, kind string) map[string]string {
	return map[string]string{"ownershipId": h.owner, "context": h.context, "block": kind + "/" + name, "object": name}
}

func (h *virtHost) mac(machine, nic string) string {
	sum := sha256.Sum256([]byte(h.owner + "\x00" + machine + "\x00" + nic))
	return "02:" + strings.ReplaceAll(fmt.Sprintf("% x", sum[:5]), " ", ":")
}

func newVirtHost(local runner.LocalRunner, read services.Credentials, contextName, owner, name string, p *api.MachineProviderSpec, objects []api.Object) *virtHost {
	h := &virtHost{local: local, read: read, context: contextName, owner: owner, name: name, provider: p}
	h.machines = map[string]*api.MachineSpec{}
	for _, o := range objects {
		if m, ok := o.Spec.(*api.MachineSpec); ok {
			h.machines[o.Metadata.Name] = m
		}
	}
	h.placement(objects)
	k := p.KubeVirt
	networks := []map[string]string{}
	for _, s := range p.KubeVirt.NetworkAttachments {
		n := s.HostNetwork
		item := map[string]string{"attachment": s.Name, "name": n.Name, "namespace": cmp.Or(n.Namespace, k.Namespace)}
		if n.Kind != "NetworkAttachmentDefinition" {
			item["derived"] = n.Name
		}
		networks = append(networks, item)
	}
	addresses := []string{}
	for _, o := range objects {
		if m, ok := o.Spec.(*api.MachineSpec); ok && m.Hardware != nil && m.Hardware.ProviderRef == name {
			for _, n := range m.Hardware.NICs {
				addresses = append(addresses, h.mac(o.Metadata.Name, n.Name))
			}
		}
	}
	slices.Sort(addresses)
	access := []map[string]string{}
	for _, rule := range []struct{ group, resource, verbs string }{
		{"kubevirt.io", "virtualmachines", "get list create delete"},
		{"kubevirt.io", "virtualmachineinstances", "get list"},
		{"", "pods", "list"},
		{"cdi.kubevirt.io", "datavolumes", "get"},
		{"", "persistentvolumeclaims", "get list"},
	} {
		for _, verb := range strings.Fields(rule.verbs) {
			access = append(access, map[string]string{"group": rule.group, "resource": rule.resource, "verb": verb})
		}
	}
	h.request = map[string]any{
		"version":       "substrate-host-kubevirt-v1",
		"identity":      h.identity(name, "MachineProvider"),
		"placement":     map[string]string{"connection": "local"},
		"kubeconfigRef": k.KubeconfigRef, "namespace": k.Namespace,
		"access": access, "macAddresses": addresses,
		"networks": networks, "storageClass": k.StorageClassName,
	}
	return h
}

type virtEvidence struct {
	Request, KubeSystemUID, NamespaceUID, StorageClass string
	Absent                                             *bool
	Postcondition, ReadWriteMany                       bool
	RootAccessModes                                    []string
	SchedulableNodes                                   int
	Failures                                           []json.RawMessage
	Networks                                           []struct {
		Attachment string
		Present    bool
	}
	Owned, Foreign, Answered bool
	VirtualMachine, Instance string
	Receipts, Volumes        []struct {
		Kind, Name, UID string
		Present         bool
	}
}

func (h *virtHost) invoke(ctx context.Context, s plan.Step, subject, verb string, request map[string]any, values map[string]string) (virtEvidence, error) {
	var result struct{ Evidence virtEvidence }
	var parts map[string][]byte
	var err error
	if h.provider.KubeVirt.HostClusterRef != "" {
		var config []byte
		config, err = h.managedConfig(ctx, subject == "machine" && verb != "observe")
		parts = map[string][]byte{"kubeconfig": config}
	} else {
		parts, _, err = h.read(h.provider.KubeVirt.KubeconfigRef, "")
	}
	if err != nil {
		return result.Evidence, err
	}
	if len(parts["kubeconfig"]) == 0 {
		return result.Evidence, diagnostics.ErrUnfitValue
	}
	paths, release, err := runner.Lend(map[string][]byte{"kubeconfig": parts["kubeconfig"]})
	if err != nil {
		return result.Evidence, err
	}
	defer release()
	prefix := "bootwright_substrate_kubevirt_" + subject + "_"
	book, err := runner.BookFor("substrate/kubevirt_" + subject + "_" + verb + ".yml")
	if err != nil {
		return result.Evidence, err
	}
	raw, err := h.local.Local(ctx, book, map[string]any{
		"bootwright_run_scratch": filepath.Dir(paths["kubeconfig"]), prefix + "request": request,
		prefix + "material": paths, prefix + "values": values, prefix + "digest": s.Request,
	})
	if err != nil {
		return result.Evidence, err
	}
	if json.Unmarshal(raw, &result) != nil || result.Evidence.Request != s.Request || result.Evidence.Absent == nil {
		return virtEvidence{}, errors.New("safety.unknown-state")
	}
	return result.Evidence, nil
}

func (h *virtHost) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	h.pin = virtPin{}
	if h.provider.KubeVirt.HostClusterRef != "" {
		return h.prepare(ctx, s, r)
	}
	return h.prove(ctx, s, r)
}
func (h *virtHost) prove(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	e, err := h.invoke(ctx, s, "host", "observe", h.request, nil)
	if err != nil {
		return engine.Observation{}, err
	}
	if *e.Absent || !e.Postcondition || len(e.Failures) > 0 || e.KubeSystemUID == "" || e.NamespaceUID == "" || e.SchedulableNodes < max(1, h.minNodes) || e.StorageClass == "" || !e.ReadWriteMany || !slices.Contains(e.RootAccessModes, "ReadWriteMany") {
		return engine.Observation{}, hostNotReady
	}
	if want := h.provider.KubeVirt.StorageClassName; want != "" && e.StorageClass != want {
		return engine.Observation{}, hostNotReady
	}
	present := map[string]bool{}
	for _, n := range e.Networks {
		present[n.Attachment] = n.Present
	}
	for _, n := range h.provider.KubeVirt.NetworkAttachments {
		if !present[n.Name] {
			return engine.Observation{}, hostNotReady
		}
	}
	pin := virtPin{Cluster: e.KubeSystemUID, Namespace: e.NamespaceUID, Storage: e.StorageClass, Receipts: []engine.Receipt{}}
	id := pin.identity()
	if r.Identity != "" && r.Identity != id {
		return engine.Observation{}, diagnostics.ErrIdentityMismatch
	}
	h.pin = pin
	return engine.Observation{State: "present", Identity: id, Pin: id, Verified: true, Refresh: true}, nil
}
func (h *virtHost) Act(ctx context.Context, _ plan.Step, _ engine.Record) error {
	if name := h.provider.KubeVirt.HostClusterRef; name != "" {
		c, err := h.runtime.access(ctx, name)
		if err != nil {
			return err
		}
		_, err = h.grants(ctx, c, true)
		return err
	}
	return errors.New("external KubeVirt host is read-only")
}

type virtMachine struct {
	host       *virtHost
	name, root string
	request    map[string]any
}

func (h *virtHost) vmName(name string) string {
	return strings.TrimRight(name[:min(len(name), 38)], "-") + fmt.Sprintf("-%x", sha256.Sum256([]byte("bootwright.substrate.kubevirt.name-v1\x00"+h.context+"\x00"+name)))[:9]
}
func (h *virtHost) machine(name string, hardware *api.MachineHardware) (*virtMachine, error) {
	k := h.provider.KubeVirt
	if err := excludeGuest(hardware.NICs, func(nic api.MachineNIC) string { return h.mac(name, nic.Name) }); err != nil {
		return nil, err
	}
	vm := h.vmName(name)
	d := &virtMachine{host: h, name: vm, root: vm + "-root"}
	interfaces := []map[string]string{}
	for _, nic := range hardware.NICs {
		attachments := h.provider.KubeVirt.NetworkAttachments
		index := slices.IndexFunc(attachments, func(seg api.KubeVirtAttachment) bool {
			return seg.Name == nic.AttachmentRef || nic.AttachmentRef == "" && len(attachments) == 1
		})
		if index < 0 {
			return nil, hostNotReady
		}
		n := attachments[index].HostNetwork
		network := n.Name
		if n.Namespace != "" && n.Namespace != k.Namespace {
			network = n.Namespace + "/" + n.Name
		}
		interfaces = append(interfaces, map[string]string{"name": nic.Name, "network": network, "macAddress": h.mac(name, nic.Name)})
	}
	for _, p := range k.MachineProfiles {
		if p.Name != hardware.ProfileRef {
			continue
		}
		p = h.runtime.allocation(name, p)
		d.request = map[string]any{
			"placement":     map[string]string{"connection": "local"},
			"kubeconfigRef": k.KubeconfigRef, "version": "machine-kubevirt-v1",
			"name": vm, "namespace": k.Namespace, "identity": h.identity(name, "Machine"),
			"interfaces": interfaces, "provider": h.name, "cpu": p.CPU, "memoryMiB": p.MemoryMiB, "diskGiB": p.DiskGiB, "storageClass": k.StorageClassName,
			"blankAllocation": true, "rootVolume": d.root, "mediaVolume": vm + "-media"}
		if label := h.spread[name]; label != "" {
			d.request["spread"] = label
			d.request["requiredSpread"] = h.required[name]
		}
		if p.TPM != nil {
			d.request["tpm"] = map[string]bool{"persistent": p.TPM.Persistent == nil || *p.TPM.Persistent}
		}
		return d, nil
	}
	return nil, hostNotReady
}

func (d *virtMachine) invoke(ctx context.Context, s plan.Step, r engine.Record, verb string) (virtEvidence, error) {
	if d.host.pin.Cluster == "" {
		return virtEvidence{}, hostNotReady
	}
	pin := d.host.pin
	if verb != "observe" && d.host.provider.KubeVirt.HostClusterRef != "" {
		if len(d.host.grantPins) != len(d.host.grantObjects()) {
			return virtEvidence{}, hostNotReady
		}
		pin.ServiceAccount = d.host.account()
		pin.AccountUID = d.host.grantPins[1].UID
	}
	if len(r.Receipts) > 0 {
		pin.Receipts = r.Receipts
	}
	data, err := json.Marshal(pin)
	if err != nil {
		return virtEvidence{}, err
	}
	request := d.request
	if verb == "observe" && (s.Action == "check" || d.installed(s, r)) {
		request = maps.Clone(request)
		request["blankAllocation"] = false
	}
	return d.host.invoke(ctx, s, "machine", verb, request, map[string]string{
		"pinned": string(data), "operation": r.Creator, "block": s.ID, "registered": r.Registered.UTC().Format(time.RFC3339Nano),
	})
}

func (d *virtMachine) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if d.host.pin.Cluster == "" && d.host.provider.KubeVirt.HostClusterRef != "" {
		return engine.Observation{}, engine.AwaitingInput
	}
	e, err := d.invoke(ctx, s, r, "observe")
	if err != nil {
		return engine.Observation{}, err
	}
	if !e.Answered || e.Absent == nil || e.KubeSystemUID != d.host.pin.Cluster {
		return engine.Observation{}, errors.New("safety.unknown-state")
	}
	if e.Foreign {
		return engine.Observation{State: "foreign"}, nil
	}
	if e.Instance != "" && !(e.Instance == "Running" && (s.Action == "check" || d.installed(s, r))) || !e.Postcondition {
		return engine.Observation{State: "partial"}, nil
	}
	pin := d.host.pin.identity()
	if *e.Absent && !e.Owned {
		for _, v := range e.Volumes {
			if v.Present {
				return engine.Observation{State: "partial"}, nil
			}
		}
		if r.Identity != "" && s.Action != "destroy" {
			return engine.Observation{}, diagnostics.ErrIdentityMismatch
		}
		return absentAllocation(s, r, pin), nil
	}
	if *e.Absent || !e.Owned || e.VirtualMachine != d.name || r.Creator == "" {
		return engine.Observation{State: "foreign"}, nil
	}
	var vm, disk, claim, recordedClaim string
	for _, v := range e.Receipts {
		if v.UID == "" {
			return engine.Observation{}, hostNotReady
		}
		switch {
		case v.Kind == "VirtualMachine" && v.Name == d.name && vm == "":
			vm = v.UID
		case v.Kind == "PersistentVolumeClaim" && v.Name == d.root && recordedClaim == "":
			recordedClaim = v.UID
		case v.Kind == "DataVolume" && v.Name == d.root && disk == "":
			disk = v.UID
		default:
			return engine.Observation{State: "partial"}, nil
		}
	}
	var root bool
	for _, v := range e.Volumes {
		if !v.Present {
			continue
		}
		switch {
		case v.Name == d.root && v.Kind == "DataVolume" && !root && (v.UID == "" || v.UID == disk):
			root = true
		case v.Name == d.root && v.Kind == "PersistentVolumeClaim" && v.UID != "" && claim == "":
			claim = v.UID
		default:
			return engine.Observation{State: "partial"}, nil
		}
	}
	if !root || vm == "" || disk == "" || claim == "" || recordedClaim != "" && recordedClaim != claim || vm == disk || vm == claim || disk == claim ||
		r.Request == "" || r.Request != s.Request || r.ApprovedPin != pin {
		return engine.Observation{State: "partial"}, nil
	}
	receipts := []engine.Receipt{
		{Kind: "VirtualMachine", Name: d.name, UID: vm, Basis: "uid-matched"},
		{Kind: "DataVolume", Name: d.root, UID: disk, Basis: "uid-matched"},
		{Kind: "PersistentVolumeClaim", Name: d.root, UID: claim, Basis: "uid-matched"},
	}
	if len(r.Receipts) > 0 && !slices.Equal(r.Receipts, receipts) {
		return engine.Observation{State: "foreign"}, nil
	}
	identity := allocationIdentity(r, receipts)
	return engine.Observation{State: "present", Identity: identity, Receipts: receipts, Pin: pin, Verified: true}, nil
}

func (d *virtMachine) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	_, err := d.invoke(ctx, s, r, "apply")
	return err
}

func (d *virtMachine) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if len(r.Receipts) != 3 || r.Creator == "" || r.Identity == "" {
		return errors.New("safety.unknown-state")
	}
	_, err := d.invoke(ctx, s, r, "destroy")
	return err
}

// Only the cluster owning this recorded allocation can explain a running
// guest. A destructive operation still requires a stopped, unused disk.
func (d *virtMachine) installed(s plan.Step, r engine.Record) bool {
	if s.Action == "destroy" || r.Outcome != "done" || len(r.Receipts) != 3 || d.host.runtime == nil {
		return false
	}
	name := strings.TrimPrefix(s.Object, "Machine/")
	if d.host.spread[name] == "" {
		return false
	}
	return d.host.runtime.clusterOwnsGuest(name)
}

func (p *runtime) clusterOwnsGuest(name string) bool {
	state, err := p.active.Records()
	if err != nil {
		return false
	}
	for id, o := range p.index {
		if spec, ok := o.Spec.(*api.OpenShiftClusterSpec); ok {
			r := state.Records[id]
			for _, n := range spec.Nodes {
				if n.MachineRef == name {
					if r.Outcome == "done" {
						return true
					}
					if r.Outcome != "unknown" || r.Request != p.steps[id].Request {
						return false
					}
					boot, err := readBootIntent(p.active, id, installAttempt(r))
					key := "Machine/" + name
					return err == nil && boot.recorded() && boot.machines[key] != "" && boot.machines[key] == state.Records[key].Identity
				}
			}
		}
	}
	return false
}

// Bind the allocation to the approved provider, creation request and
// creator. A same-named replacement cannot inherit the installation.
func allocationIdentity(r engine.Record, receipts []engine.Receipt) string {
	return digest([]any{r.ApprovedPin, r.Object, r.Creator, r.Request, receipts})
}

// The UUID slot pins the cluster. The serial slot carries the complete
// allocation so each native port call can recheck both backing objects.
func (d *virtMachine) pin(r engine.Record) (portPin, error) {
	cluster, allocation, err := d.portIdentities(r)
	if err != nil {
		return portPin{}, err
	}
	k := d.host.provider.KubeVirt
	login := cmp.Or(k.HostClusterRef, k.KubeconfigRef)
	return portPin{Arm: "kubevirt", ControllerKind: "kubevirt", Endpoint: "kubevirt:" + k.Namespace + "/" + d.name, Login: login, UUID: cluster, Serial: allocation,
		MediaVolume: d.name + "-media", HostCluster: k.HostClusterRef, Kubeconfig: true}, nil
}

// A host cluster mints a kubeconfig for the purpose; an external cluster
// lends the declared kubeconfig.
func (d *virtMachine) credentials(ctx context.Context, purpose portPurpose, write bool) (portSecret, error) {
	k := d.host.provider.KubeVirt
	var config []byte
	var err error
	switch {
	case k.HostClusterRef != "" && purpose == installPurpose:
		config, err = d.host.issueConfig(ctx, write, "4h")
	case k.HostClusterRef != "":
		config, err = d.host.managedConfig(ctx, write)
	case purpose == installPurpose:
		var parts map[string][]byte
		parts, err = d.host.runtime.secret(k.KubeconfigRef)
		config = parts["kubeconfig"]
	default:
		var parts map[string][]byte
		parts, _, err = d.host.read(k.KubeconfigRef, "")
		config = parts["kubeconfig"]
	}
	return portSecret{User: config}, err
}

func (d *virtMachine) portIdentities(r engine.Record) (string, string, error) {
	if d.host.pin.Cluster == "" || r.ApprovedPin != d.host.pin.identity() || r.Outcome != "done" || r.Creator == "" || r.Request == "" ||
		len(r.Receipts) != 3 || r.Identity != allocationIdentity(r, r.Receipts) {
		return "", "", hostNotReady
	}
	vm, volume, claim := r.Receipts[0], r.Receipts[1], r.Receipts[2]
	if vm.Kind != "VirtualMachine" || vm.Name != d.name || vm.UID == "" ||
		volume.Kind != "DataVolume" || volume.Name != d.root || volume.UID == "" ||
		claim.Kind != "PersistentVolumeClaim" || claim.Name != d.root || claim.UID == "" {
		return "", "", hostNotReady
	}
	data, err := json.Marshal(map[string]string{"vm": vm.UID, "rootVolume": volume.UID, "rootClaim": claim.UID, "owner": d.host.owner})
	return d.host.pin.Cluster, string(data), err
}
