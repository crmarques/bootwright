package lifecycle_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation/capability"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/material"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

const (
	nestedHost        = "host"
	nestedHostInstall = "stub-host-install-v1"
	nestedHostAddon   = "stub-host-addon-v1"
	nestedHostNetwork = "stub-host-network-v1"
	nestedTokenCanary = "minted-token-canary-"
)

// nestedClusterCatalog is lab-kubevirt-nested's child: the three KubeVirt
// Machines of kubevirtClusterCatalog on a provider a cluster of this context
// hosts, attached to that host's secondary network.
func nestedClusterCatalog() api.Catalog {
	f, s := kubevirtJourneyField, kubevirtJourneyText
	var objects []api.Object
	for _, object := range kubevirtClusterCatalog().Objects() {
		if object.Kind() == api.InfraProvider {
			object = api.NewObject(api.InfraProvider, object.Name(), api.Value{}, api.MapValue(
				f("kubevirt", object.Spec().Get("kubevirt").Without("kubeconfigRef").With("hostClusterRef", api.StringValue(nestedHost))),
				f("segments", api.ListValue(api.MapValue(s("name", "lab-guests"), f("kubevirt", api.MapValue(f("networkRef", api.MapValue(
					s("apiGroup", "k8s.ovn.org"), s("kind", "ClusterUserDefinedNetwork"), s("name", "guest-l2"))))))))))
		}
		objects = append(objects, object)
	}
	return api.NewCatalog(objects)
}

// nestedHostBlocks stands for what makes the host a KubeVirt host: its
// installation, which proves the administrator kubeconfig, its kubevirt
// instance and its cluster network block. Each records when it ran on the
// shared host.
type nestedHostBlocks struct{ host *kubevirtHost }

func (nestedHostBlocks) Plan(context.Context, lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	return lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}, nil
}

func (nestedHostBlocks) Claimed(api.Catalog) []string { return nil }

func (nestedHostBlocks) nodeMachines(block reconciliation.Block) ([]string, error) {
	if block.Implementation != nestedHostInstall {
		return nil, nil
	}
	return slices.Clone(nestedHostMachines), nil
}

func (nestedHostBlocks) Removal(_ context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return lifecycle.Removal{Description: "retire " + block.Object, Effects: []reconciliation.LocatedEffect{reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationController, "the host cluster "+block.Object, reconciliation.RetainedOutlivesContext)}}, nil
}

func (c nestedHostBlocks) record(block reconciliation.Block, verb string) {
	c.host.mutex.Lock()
	defer c.host.mutex.Unlock()
	c.host.calls = append(c.host.calls, block.Implementation+" "+verb)
}

func (c nestedHostBlocks) produced(block reconciliation.Block) []lifecycle.Produced {
	if block.Implementation != nestedHostInstall {
		return nil
	}
	produced := adminKubeconfig()
	produced[0].Identity = "the nested host installation " + block.Object
	return produced
}

func (c nestedHostBlocks) Apply(_ context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	c.record(execution.Block, "apply")
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"done":true}`), Produced: c.produced(execution.Block)}, nil
}

func (c nestedHostBlocks) Observe(_ context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Outcome: reconciliation.OutcomeUnchanged, Evidence: json.RawMessage(`{"done":true}`), Produced: c.produced(execution.Block)}, nil
}

func (nestedHostBlocks) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent}, nil
}

func (c nestedHostBlocks) Destroy(_ context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	c.record(execution.Block, "destroy")
	c.host.mutex.Lock()
	if execution.Block.Object == childAddon {
		c.host.running[kubevirtNodes[0]] = true
	}
	fail := c.host.failAt == execution.Block.Implementation+" destroy"
	if fail {
		c.host.failAt = ""
	}
	c.host.mutex.Unlock()
	if fail {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, errors.New("the host block failed its removal")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"absent":true}`)}, nil
}

func (nestedHostBlocks) Contract() capability.Contract {
	return capability.Contract{Outputs: []capability.Output{{Name: agentinstall.KubeconfigOutput, Identity: capability.IdentityMaterial, Borrowable: true}}}
}

func (nestedHostBlocks) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	return lifecycle.Unresolved{}, false
}

func (nestedHostBlocks) ObserveRemoval(context.Context, lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"absent":true}`)}, nil
}

// lend is the host's TokenRequest: it is handed the host installation's
// administrator kubeconfig, which no other run is, and answers one kubeconfig
// carrying a token minted for this run alone.
func (h *kubevirtHost) lend(run lifecycle.RunRequest) (lifecycle.RunResult, error) {
	var request kubevirt.LendRequest
	if err := json.Unmarshal(run.Canonical, &request); err != nil {
		return lifecycle.RunResult{}, err
	}
	if h.unreachable || h.silentLends > 0 {
		h.silentLends = max(h.silentLends-1, 0)
		return lifecycle.RunResult{}, errors.New("the host cluster did not answer the token request")
	}
	if !lentHolds(run, adminAccess) || request.Cluster != nestedHost || request.ServiceAccount != "bootwright-kubevirt" || request.ExpirationSeconds < 600 {
		return lifecycle.RunResult{}, fmt.Errorf("the lend was not handed the host's administrator kubeconfig for its account: %+v", request)
	}
	h.minted++
	token := fmt.Sprintf("%s%d", nestedTokenCanary, h.minted)
	h.tokens = append(h.tokens, token)
	if h.bound == nil {
		h.bound = map[string]bool{}
	}
	h.bound[request.Secret] = true
	data, err := json.Marshal(kubevirt.LendEvidence{ExpirationSeconds: request.ExpirationSeconds, Postcondition: true, Request: run.Digest,
		Secret: request.Secret, Server: "https://api.host.example.test:6443", Version: "substrate-access-kubevirt-evidence-v1"})
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	return lifecycle.RunResult{Outcome: "unchanged", Evidence: data, Produced: []lifecycle.Produced{{Name: "kubeconfig",
		Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("users: [{user: {token: " + token + "}}]")})}}}, nil
}

// revoke deletes the per-lend Secret a lend bound its token to, through the
// host's administrator kubeconfig alone.
func (h *kubevirtHost) revoke(run lifecycle.RunRequest) (lifecycle.RunResult, error) {
	var request kubevirt.LendRequest
	if err := json.Unmarshal(run.Canonical, &request); err != nil {
		return lifecycle.RunResult{}, err
	}
	if !lentHolds(run, adminAccess) || len(run.Outputs) != 0 {
		return lifecycle.RunResult{}, fmt.Errorf("the revoke was not handed the host's administrator kubeconfig alone: %+v", request)
	}
	delete(h.bound, request.Secret)
	h.revoked++
	data, err := json.Marshal(kubevirt.LendEvidence{Postcondition: true, Request: run.Digest, Secret: request.Secret,
		Server: "https://api.host.example.test:6443", Version: "substrate-access-kubevirt-evidence-v1"})
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	return lifecycle.RunResult{Outcome: "unchanged", Evidence: data}, nil
}

func lentHolds(run lifecycle.RunRequest, text string) bool {
	for _, held := range run.Material {
		value, ok := held.Part(secrets.ValuePart)
		found := ok && strings.Contains(string(value), text)
		clear(value)
		if found {
			return true
		}
	}
	return false
}

// minted reports whether a run on the host was lent the last token minted,
// and never the administrator kubeconfig.
func (h *kubevirtHost) mintedFor(run lifecycle.RunRequest) error {
	if lentHolds(run, adminAccess) {
		return errors.New(run.Implementation + " " + run.Operation + " was lent the host's administrator kubeconfig")
	}
	if len(h.tokens) == 0 || !lentHolds(run, h.tokens[len(h.tokens)-1]) {
		return errors.New(run.Implementation + " " + run.Operation + " was lent no freshly minted token")
	}
	return nil
}

// hostDomains is the hypervisor the host cluster's libvirt Machines run on.
// A running domain refuses its removal, as the adapter's revalidation does,
// and the host's API answers only while some domain of it runs. Bare-metal
// host Machines are the operator's: their removal releases the claim alone
// and leaves them, and the host, running.
type hostDomains struct {
	mutex   sync.Mutex
	host    *kubevirtHost
	running map[string]bool
	defined map[string]bool
	stuck   map[string]bool
	refuse  string
	calls   []string
}

var nestedHostMachines = []string{"host-01", "host-02", "host-03"}

func nestedHostRequest(machine string, index int) libvirt.MachineRequest {
	request := lostMachineRequest()
	suffix := fmt.Sprintf("%02d", index+1)
	uuid := "5c1d3a52-0b3e-4f6a-9d2c-7e8f9a0b1c" + suffix
	request.Identity = libvirt.Identity{Block: "machine-" + machine, Context: lifecycle.JourneyContext, Object: machine}
	request.Controller.Endpoint = "http://192.0.2.1:80" + suffix + "/redfish/v1/Systems/" + uuid
	request.Controller.Port, request.Controller.Unit = 8000+index+1, "bootwright-bmc-lab-"+machine
	request.Directory = "/var/lib/bootwright/machines/lab/" + machine
	request.Disks = []libvirt.Disk{{Name: "root", Path: request.Directory + "/root.qcow2", SizeGiB: 60, Target: "vda"}}
	request.Domain, request.UUID = "bootwright-lab-"+machine, uuid
	return request
}

func nestedPhysicalRequest(machine string, index int) baremetal.Request {
	placement := lostMachineRequest().Placement
	return baremetal.Request{
		Controller: baremetal.Controller{CredentialsRef: "lab-bmc-credentials", Endpoint: fmt.Sprintf("https://192.0.2.%d/redfish/v1/Systems/1", 31+index), TLSVerify: true},
		Hardware:   []baremetal.Interface{{MACAddress: fmt.Sprintf("52:54:00:00:31:%02x", index+1), Name: "eno1"}},
		Identity:   baremetal.Identity{Block: "machine-" + machine, Context: lifecycle.JourneyContext, Object: machine},
		Placement:  placement, Provider: "lab-metal", Version: "machine-baremetal-v1",
	}
}

func (h *hostDomains) physical(run lifecycle.RunRequest) (lifecycle.RunResult, error) {
	request, err := baremetal.DecodeRequest(run.Canonical)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.calls = append(h.calls, request.Identity.Object+" "+run.Operation)
	h.host.mutex.Lock()
	h.host.calls = append(h.host.calls, baremetal.Implementation+" "+run.Operation)
	h.host.mutex.Unlock()
	if run.Operation == "destroy" {
		data, err := json.Marshal(baremetal.Evidence{Absent: true, Addresses: []string{}, Postcondition: true, Request: run.Digest})
		return lifecycle.RunResult{Outcome: "changed", Evidence: data}, err
	}
	if run.Operation == "apply" {
		h.running[request.Identity.Object] = true
	}
	power := "Off"
	if h.running[request.Identity.Object] {
		power = "On"
	}
	data, err := json.Marshal(baremetal.Evidence{Addresses: request.Addresses(), Postcondition: true, Power: power, Request: run.Digest,
		UUID: "4c4c4544-0000-4000-8000-00000000" + strings.ReplaceAll(request.Hardware[0].MACAddress[12:], ":", "")})
	return lifecycle.RunResult{Outcome: "unchanged", Evidence: data}, err
}

func (h *hostDomains) Run(_ context.Context, run lifecycle.RunRequest) (lifecycle.RunResult, error) {
	if run.Implementation == baremetal.Implementation {
		return h.physical(run)
	}
	request, err := libvirt.DecodeMachineRequest(run.Canonical)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	name := request.Identity.Object
	h.calls = append(h.calls, name+" "+run.Operation)
	h.host.mutex.Lock()
	h.host.calls = append(h.host.calls, libvirt.MachineImplementation+" "+run.Operation)
	h.host.mutex.Unlock()
	switch run.Operation {
	case "apply":
		h.defined[name], h.running[name] = true, true
	case "destroy":
		if h.running[name] {
			return lifecycle.RunResult{}, errors.New("the domain of " + name + " is running")
		}
		delete(h.defined, name)
	}
	outcome := reconciliation.OutcomeUnchanged
	if run.Operation != "observe" {
		outcome = reconciliation.OutcomeChanged
	}
	if !h.defined[name] {
		return lifecycle.RunResult{Outcome: outcome, Evidence: evidenceOf(libvirt.MachineEvidence{Absent: true, Answered: true,
			Disks: []libvirt.DiskEvidence{{Name: "root"}}, Listener: held(false), Postcondition: true, Request: run.Digest})}, nil
	}
	state, power := "running", "On"
	if !h.running[name] {
		state, power = "shut off", "Off"
	}
	return lifecycle.RunResult{Outcome: outcome, Evidence: evidenceOf(libvirt.MachineEvidence{
		Answered: true, Controller: request.Controller.Image, Disks: []libvirt.DiskEvidence{{Name: "root", Present: true, SizeGiB: 60}},
		Definition: lifecycletest.LibvirtDefinition(request),
		Domain:     request.Domain, Listener: held(true), Owned: true, Postcondition: true, Power: power, Request: run.Digest,
		State: state, System: request.UUID, Unit: "active",
	})}, nil
}

// stop shuts every host domain off, as bootwright machine stop leaves it, so
// the host's API no longer answers.
func (h *hostDomains) stop() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	clear(h.running)
	h.host.mutex.Lock()
	h.host.unreachable = true
	h.host.mutex.Unlock()
}

func (h *hostDomains) on() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	var names []string
	for name, running := range h.running {
		if running && slices.Contains(nestedHostMachines, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (h *hostDomains) left() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	var names []string
	for name := range h.defined {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func nestedHostRequirements(api.Catalog, string) ([]reconciliation.ObjectRef, bool) {
	return []reconciliation.ObjectRef{{Kind: "ClusterAddonBinding", Object: nestedHost + ".kubevirt", Family: reconciliation.EveryBlock}, {Kind: "OpenShiftClusterNetwork", Object: nestedHost, Family: reconciliation.EveryBlock}}, true
}

func nestedClusterJourney(t *testing.T, physical bool, extra ...reconciliation.BlockDefinition) (*lifecycle.CapabilityJourney, *kubevirtHost, *hostDomains) {
	t.Helper()
	catalog := nestedClusterCatalog()
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: lifecycle.JourneyContext, OwnershipID: lifecycle.JourneyOwnershipID}}
	host := newKubevirtHost()
	host.nested = true
	stub := nestedHostBlocks{host: host}
	domains := &hostDomains{host: host, running: map[string]bool{}, defined: map[string]bool{}, stuck: map[string]bool{}}
	bound := []lifecycle.BoundCapability{
		{Binding: lifecycle.CapabilityBinding{Kind: kubevirt.HostKind, Implementation: kubevirt.HostImplementation}, Capability: kubevirt.NewHost(host, nestedHostRequirements)},
		{Binding: lifecycle.CapabilityBinding{Kind: kubevirt.MachineKind, Implementation: kubevirt.MachineImplementation, Family: reconciliation.ManagedMachineFamily}, Capability: kubevirt.NewMachine(host)},
		{Binding: lifecycle.CapabilityBinding{Kind: agentinstall.Kind, Implementation: agentinstall.MediaImplementation}, Capability: locatedMedia{agentinstall.NewMedia(host, material.AuthorizedKey)}},
		{Binding: lifecycle.CapabilityBinding{Kind: agentinstall.Kind, Implementation: agentinstall.InstallImplementation},
			Capability: locatedInstaller{agentinstall.NewInstall(host).WithIdentities(recordedPins{}).WithHostAccess(kubevirt.NewLender(host))}},
		{Binding: lifecycle.CapabilityBinding{Kind: "OpenShiftCluster", Implementation: nestedHostInstall}, Capability: stub},
		{Binding: lifecycle.CapabilityBinding{Kind: "ClusterAddonBinding", Implementation: nestedHostAddon}, Capability: stub},
		{Binding: lifecycle.CapabilityBinding{Kind: "OpenShiftClusterNetwork", Implementation: nestedHostNetwork}, Capability: stub},
		{Binding: lifecycle.CapabilityBinding{Kind: libvirt.MachineKind, Implementation: libvirt.MachineImplementation, Family: reconciliation.ManagedMachineFamily}, Capability: libvirt.NewMachine(domains)},
		{Binding: lifecycle.CapabilityBinding{Kind: baremetal.Kind, Implementation: baremetal.Implementation, Family: reconciliation.ManagedMachineFamily}, Capability: baremetal.NewMachine(domains)},
	}
	var hostNodes []reconciliation.ObjectRef
	plan := lifecycle.CapabilityPlan{}
	for index, machine := range nestedHostMachines {
		var canonical []byte
		var err error
		implementation, keys, references := libvirt.MachineImplementation, []string(nil), []string(nil)
		if physical {
			request := nestedPhysicalRequest(machine, index)
			canonical, err = request.Canonical()
			implementation, keys, references = baremetal.Implementation, request.ReservationKeys(), request.SecretReferences()
		} else {
			request := nestedHostRequest(machine, index)
			canonical, err = request.Canonical()
			keys, references = request.ReservationKeys(), request.SecretReferences()
		}
		if err != nil {
			t.Fatal(err)
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
			ID: "machine-" + machine, Description: "realize the host machine " + machine, Stage: reconciliation.StageMachines,
			Kind: libvirt.MachineKind, Object: machine, Implementation: implementation,
			ContentDigest: strings.Repeat("d", 64), Request: canonical,
			Groups: []reconciliation.Group{{ID: "realize-machine", Description: "realize the machine", Machines: []string{machine}}},
		})
		plan.Reservations = append(plan.Reservations, infrastructureservices.HostReservation{Context: lifecycle.JourneyContext, Kind: "substrate-machine", Service: machine, Keys: keys})
		plan.Secrets = append(plan.Secrets, references...)
		hostNodes = append(hostNodes, reconciliation.ObjectRef{Kind: libvirt.MachineKind, Object: machine, Family: reconciliation.EveryBlock})
	}
	plan.Definitions = append(plan.Definitions, []reconciliation.BlockDefinition{
		{ID: "cluster-install-" + nestedHost, Description: "install the host", Stage: reconciliation.StageClusters, Kind: "OpenShiftCluster", Object: nestedHost,
			Requires: hostNodes, Implementation: nestedHostInstall, ContentDigest: strings.Repeat("1", 64), Request: json.RawMessage(`{"cluster":"host"}`)},
		{ID: "addon-kubevirt-" + nestedHost, Description: "install kubevirt on the host", Stage: reconciliation.StageAddOns, Kind: "ClusterAddonBinding", Object: nestedHost + ".kubevirt",
			Requires:       []reconciliation.ObjectRef{{Kind: "OpenShiftCluster", Object: nestedHost, Family: reconciliation.EveryBlock}},
			Implementation: nestedHostAddon, ContentDigest: strings.Repeat("2", 64), Request: json.RawMessage(`{"package":"kubevirt"}`)},
		{ID: "cluster-network-" + nestedHost, Description: "configure the host's networks", Stage: reconciliation.StageAddOns, Kind: "OpenShiftClusterNetwork", Object: nestedHost,
			Requires:       []reconciliation.ObjectRef{{Kind: "OpenShiftCluster", Object: nestedHost, Family: reconciliation.EveryBlock}},
			Implementation: nestedHostNetwork, ContentDigest: strings.Repeat("3", 64), Request: json.RawMessage(`{"cluster":"host"}`)},
	}...)
	plan.Definitions = append(plan.Definitions, extra...)
	for _, capability := range bound[:4] {
		planned, err := capability.Capability.Plan(context.Background(), input)
		if err != nil {
			t.Fatalf("planning %s: %v", capability.Binding.Implementation, diagnostics.Of(err))
		}
		for _, definition := range planned.Definitions {
			definition.Family = ""
			definition.Requires = journeyNeeds(definition.Requires)
			plan.Definitions = append(plan.Definitions, definition)
		}
		plan.Secrets = append(plan.Secrets, planned.Secrets...)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	journey := lifecycle.NewBoundJourney(t, bound, plan).WithContextOwnership()
	journey.WithMachineDriver(func(_ context.Context, execution lifecycle.Execution, proof lifecycle.BlockEvidence, on bool) error {
		if slices.Contains(kubevirtNodes, proof.Object) {
			return domains.stopHosted(execution, proof.Object, on)
		}
		return domains.power(proof.Object, on)
	})
	return journey, host, domains
}

// power is the registered machine power path: a started host Machine runs
// its domain, and the host's API answers while any of them runs.
func (h *hostDomains) power(name string, on bool) error {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if !slices.Contains(nestedHostMachines, name) {
		return errors.New("the registered power path was asked to drive Machine/" + name)
	}
	verb := "stop"
	if on {
		verb = "start"
	}
	if h.refuse == name+" "+verb {
		h.refuse = ""
		return errors.New("the hypervisor refused to " + verb + " Machine/" + name)
	}
	h.calls = append(h.calls, name+" "+verb)
	h.running[name] = on
	h.host.mutex.Lock()
	h.host.calls = append(h.host.calls, "power "+verb)
	h.host.unreachable = !slices.ContainsFunc(nestedHostMachines, func(machine string) bool { return h.running[machine] })
	h.host.mutex.Unlock()
	return nil
}

// stopHosted is the registered stop of a hosted VirtualMachine: it reaches
// the host only through the access the engine lends that Machine's run, and a
// stuck VirtualMachine keeps running.
func (h *hostDomains) stopHosted(execution lifecycle.Execution, name string, on bool) error {
	if on || execution.LendProduced == nil || execution.Block.Object != name {
		return errors.New("the registered power path was asked to drive hosted Machine/" + name + " without its own lent access")
	}
	h.mutex.Lock()
	stuck := h.stuck[name]
	h.mutex.Unlock()
	h.host.mutex.Lock()
	defer h.host.mutex.Unlock()
	h.host.calls = append(h.host.calls, "vm stop "+name)
	if h.host.unreachable {
		return errors.New("the host cluster does not answer")
	}
	h.host.running[name] = h.host.running[name] && stuck
	return nil
}

func holdNestedSecrets(journey *lifecycle.CapabilityJourney) {
	for _, name := range []string{"lab-bmc-credentials", "host-key", "hypervisor-key"} {
		journey.Holding(name, secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(name)}))
	}
	journey.Holding("openshift-pull-secret", secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(`{"auths":{}}`)}))
	journey.Holding("kubevirt-cluster-admin-ssh-key", secrets.NewMaterial(map[secrets.Part][]byte{
		secrets.PrivateKeyPart: []byte("cluster-private"), secrets.PublicKeyPart: append(fleetHostKey(), []byte(" cluster")...)}))
}

func positionOf(t *testing.T, calls []string, call string) int {
	t.Helper()
	position := slices.Index(calls, call)
	if position < 0 {
		t.Fatalf("%s never ran: %v", call, calls)
	}
	return position
}

// The nested journey (lab-kubevirt-nested on virtual hosts), with every
// Machine bound to the managed-machine family: the child's provider waits for
// the host's installation, its kubevirt instance and its network block; every
// run on the host is lent a token minted for it from the host's custodied
// kubeconfig, never that kubeconfig, and no record or custody entry holds
// either. A destroy proves every host Machine off at entry and settles the
// hosted VirtualMachines by containment, minting nothing; once registered,
// the engine starts the host Machines, reads each VirtualMachine through the
// lend before its removal, and the stop group stops the host Machines again
// before their own removal, so the destroy completes with no manual power step.
func TestANestedClusterIsAppliedOnAHostThisContextBuildsAndDestroyedFirst(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, false)
	host.failAt = "boot"
	apply := lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}
	holdNestedSecrets(journey)
	if _, err := journey.Service.Apply(context.Background(), apply); err == nil {
		t.Fatal("an interrupted installation was recorded done")
	}
	interrupted := host.minted
	holdNestedSecrets(journey)
	continued, err := journey.Service.Apply(context.Background(), apply)
	if err != nil {
		t.Fatalf("continuation: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	if slices.ContainsFunc(continued.Warnings, func(warning diagnostics.Diagnostic) bool { return warning.Code == kubevirt.AccessUnrevoked }) || host.revoked != host.minted {
		t.Fatalf("a revoke was not proved: %d of %d minted, warnings %+v", host.revoked, host.minted, continued.Warnings)
	}
	if host.failAt != "" || host.minted <= interrupted || len(host.lendRefused) != 0 {
		t.Fatalf("the continuation did not mint again, or a run was lent other access: minted %d then %d, refused %v", interrupted, host.minted, host.lendRefused)
	}
	if len(host.bound) != 0 {
		t.Fatalf("a lent token outlived its run, interrupted or completed: %v", host.bound)
	}
	calls := host.calls
	if positionOf(t, calls, libvirt.MachineImplementation+" apply") > positionOf(t, calls, nestedHostInstall+" apply") {
		t.Fatalf("the host installed before its Machines: %v", calls)
	}
	proof := positionOf(t, calls, kubevirt.HostImplementation+" apply")
	for _, prior := range []string{nestedHostInstall + " apply", nestedHostAddon + " apply", nestedHostNetwork + " apply"} {
		if positionOf(t, calls, prior) > proof {
			t.Fatalf("%s did not precede the provider's proof: %v", prior, calls)
		}
	}
	if positionOf(t, calls, kubevirt.HostImplementation+" lend") > proof || positionOf(t, calls, kubevirt.MachineImplementation+" apply") < proof {
		t.Fatalf("the proof was not lent its access first, or a Machine preceded it: %v", calls)
	}
	for _, kept := range journey.Kept() {
		if strings.Contains(kept, nestedTokenCanary) {
			t.Fatalf("custody kept a minted token: %s", kept)
		}
	}
	for _, block := range []string{kubevirt.HostBlockID("lab-kubevirt"), kubevirt.MachineBlockID(kubevirtNodes[0]), agentinstall.InstallBlockID("kubevirt")} {
		for _, record := range journey.Records(t, block) {
			if data, _ := json.Marshal(record); strings.Contains(string(data), nestedTokenCanary) || strings.Contains(string(data), "admin-canary") {
				t.Fatalf("block %s recorded lent material: %s", block, data)
			}
		}
	}
	destroy := lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true}
	holdNestedSecrets(journey)
	running := host.minted
	_, err = journey.Service.Destroy(context.Background(), destroy)
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "lifecycle.start-power" || !strings.Contains(reported[0].Message, "Machine/host-01 (") ||
		host.minted != running ||
		slices.ContainsFunc(host.calls, func(call string) bool { return strings.HasSuffix(call, " destroy") }) {
		t.Fatalf("a destroy over running hosts was not refused at entry, or reached the host: %+v (minted %d then %d, calls %v)", reported, running, host.minted, host.calls)
	}
	domains.stop()
	for _, name := range kubevirtNodes {
		host.mutex.Lock()
		host.running[name], host.claims[name] = false, false
		host.mutex.Unlock()
	}
	entry := len(host.calls)
	holdNestedSecrets(journey)
	if _, err := journey.Service.Destroy(context.Background(), destroy); err != nil {
		t.Fatalf("destroy with the host Machines off: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	if left := domains.left(); len(left) != 0 || len(host.machines) != 0 || len(host.bound) != 0 || len(host.lendRefused) != 0 {
		t.Fatalf("the removal left domains %v, VirtualMachines %v, lent Secrets %v, or was lent other access %v", left, host.machines, host.bound, host.lendRefused)
	}
	removal := slices.DeleteFunc(slices.Clone(host.calls[entry:]), func(call string) bool { return call == libvirt.MachineImplementation+" observe" })
	if removal[0] != "power start" {
		t.Fatalf("the destroy reached the host before the engine started its Machines: %v", removal)
	}
	for _, verb := range []string{"start", "stop"} {
		for _, machine := range nestedHostMachines {
			if count := slices.Index(domains.calls, machine+" "+verb); count < 0 || slices.Index(domains.calls[count+1:], machine+" "+verb) >= 0 {
				t.Fatalf("Machine/%s was not driven to %s exactly once: %v", machine, verb, domains.calls)
			}
		}
	}
	read, removed := positionOf(t, removal, kubevirt.MachineImplementation+" observe"), positionOf(t, removal, kubevirt.MachineImplementation+" destroy")
	stopped := slices.Index(removal, "power stop")
	if read > removed || stopped < removed || stopped > positionOf(t, removal, libvirt.MachineImplementation+" destroy") {
		t.Fatalf("the VirtualMachines were not read before their removal, or the host stopped out of order: %v", removal)
	}
	if released := positionOf(t, removal, kubevirt.HostImplementation+" destroy"); removal[released-1] == kubevirt.HostImplementation+" lend" {
		t.Fatalf("the proof's removal minted a token: %v", removal)
	}
	for _, child := range []string{kubevirt.MachineImplementation + " destroy", kubevirt.HostImplementation + " destroy"} {
		for _, parent := range []string{nestedHostInstall + " destroy", nestedHostAddon + " destroy", nestedHostNetwork + " destroy"} {
			if positionOf(t, removal, child) > positionOf(t, removal, parent) {
				t.Fatalf("%s ran after %s: %v", child, parent, removal)
			}
		}
	}
}

// A hosted VirtualMachine still running on a node no input declares passes
// the entry check by containment; once the engine starts the declared host
// Machines, the removal reads it through its own lent access and stops it
// before any inverse, the installation's that follows it included.
func TestANestedVirtualMachineRunningOnAnUndeclaredNodeIsStoppedBeforeAnyRemoval(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, false)
	appliedNestedWithRunning(t, journey, host, domains, kubevirtNodes[0])
	entry := len(host.calls)
	holdNestedSecrets(journey)
	if _, err := journey.Service.Destroy(context.Background(), nestedDestroy); err != nil {
		t.Fatalf("destroy: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	removal := host.calls[entry:]
	stopped, first := slices.Index(removal, "vm stop "+kubevirtNodes[0]), firstInverse(removal)
	if stopped < 0 || first < stopped || slices.Contains(removal, "vm stop "+kubevirtNodes[1]) {
		t.Fatalf("the running VirtualMachine was not stopped before the first inverse, or a stopped one was driven: %v", removal)
	}
	if left := domains.left(); len(left) != 0 || len(host.machines) != 0 || len(host.bound) != 0 {
		t.Fatalf("the removal left domains %v, VirtualMachines %v, lent Secrets %v", left, host.machines, host.bound)
	}
}

// A hosted VirtualMachine that keeps running after its stop refuses
// destroy.in-use before any inverse, naming its stop and the repeat, and the
// power session returns the host Machines it started off. The
// repeat continues the registered removal with no entry proof, so a hosted
// VirtualMachine started in between is read and stopped there too.
func TestANestedVirtualMachineThatKeepsRunningRefusesBeforeAnyRemoval(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, false)
	appliedNestedWithRunning(t, journey, host, domains, kubevirtNodes[0])
	domains.stuck[kubevirtNodes[0]] = true
	entry := len(host.calls)
	holdNestedSecrets(journey)
	_, err := journey.Service.Destroy(context.Background(), nestedDestroy)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "destroy.in-use" || !strings.Contains(reported[0].Message, "Machine/"+kubevirtNodes[0]) {
		t.Fatalf("a running hosted VirtualMachine was not refused: %+v (calls %v)", reported, host.calls)
	}
	for _, exit := range []string{"bootwright machine stop --context lab --name " + kubevirtNodes[0], "then repeat bootwright destroy --context lab"} {
		if !strings.Contains(reported[0].Remediation, exit) {
			t.Fatalf("the refusal does not name %q: %s", exit, reported[0].Remediation)
		}
	}
	if strings.Contains(reported[0].Remediation, "machine start") || len(domains.on()) != 0 || len(journey.PowerIntents(t)) != 0 {
		t.Fatalf("the refused run left host Machines %v on with intents %v: %s", domains.on(), journey.PowerIntents(t), reported[0].Remediation)
	}
	if removal := host.calls[entry:]; firstInverse(removal) < len(removal) || len(domains.left()) != len(nestedHostMachines) {
		t.Fatalf("an inverse ran before the refusal: %v (domains %v)", removal, domains.left())
	}
	domains.stuck[kubevirtNodes[0]] = false
	host.mutex.Lock()
	host.running[kubevirtNodes[1]] = true
	host.mutex.Unlock()
	entry = len(host.calls)
	holdNestedSecrets(journey)
	if _, err := journey.Service.Destroy(context.Background(), nestedDestroy); err != nil {
		t.Fatalf("the named exit: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	removal := host.calls[entry:]
	for _, name := range kubevirtNodes[:2] {
		if stopped := slices.Index(removal, "vm stop "+name); stopped < 0 || firstInverse(removal) < stopped {
			t.Fatalf("the continuation did not stop Machine/%s before its first inverse: %v", name, removal)
		}
	}
	if left := domains.left(); len(left) != 0 || len(host.machines) != 0 || len(host.bound) != 0 {
		t.Fatalf("the repeated removal left domains %v, VirtualMachines %v, lent Secrets %v", left, host.machines, host.bound)
	}
}

// B1622, OD55: a run that fails after the power session started the host
// Machines returns them off at its exit and closes their intents, so the
// repeat completes the removal with no manual stop.
func TestAFailedNestedRemovalReturnsTheHostMachinesOff(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, false)
	appliedNestedWithRunning(t, journey, host, domains, "")
	host.failAt = nestedHostAddon + " destroy"
	holdNestedSecrets(journey)
	_, err := journey.Service.Destroy(context.Background(), nestedDestroy)
	reported := diagnostics.Of(err)
	if host.failAt != "" || len(reported) == 0 {
		t.Fatalf("the planted failure did not fire: %v", reported)
	}
	if on, intents := domains.on(), journey.PowerIntents(t); len(on) != 0 || len(intents) != 0 || strings.Contains(reported[0].Remediation, "left them running") {
		t.Fatalf("the failed run left host Machines %v on and intents %v open: %s", on, intents, reported[0].Remediation)
	}
	holdNestedSecrets(journey)
	if _, err := journey.Service.Destroy(context.Background(), nestedDestroy); err != nil {
		t.Fatalf("the repeat with the host Machines stopped: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	if left := domains.left(); len(left) != 0 || len(host.machines) != 0 || len(host.bound) != 0 {
		t.Fatalf("the repeated removal left domains %v, VirtualMachines %v, lent Secrets %v", left, host.machines, host.bound)
	}
}

// A host Machine whose start failed refuses lifecycle.start-power, and the
// session returns every host it did start off and leaves no intent open.
func TestANestedHostStartThatFailedLeavesNoOpenIntent(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, false)
	appliedNestedWithRunning(t, journey, host, domains, "")
	domains.refuse = "host-02 start"
	holdNestedSecrets(journey)
	_, err := journey.Service.Destroy(context.Background(), nestedDestroy)
	reported := diagnostics.Of(err)
	if domains.refuse != "" || len(reported) == 0 {
		t.Fatalf("the planted refusal did not fire: %v", reported)
	}
	if !slices.ContainsFunc(reported, func(d diagnostics.Diagnostic) bool {
		return d.Code == "lifecycle.start-power" && strings.Contains(d.Message, "host-02")
	}) {
		t.Fatalf("the failed start was not refused naming its Machine: %+v", reported)
	}
	if on, intents := domains.on(), journey.PowerIntents(t); len(on) != 0 || len(intents) != 0 {
		t.Fatalf("the refused run left host Machines %v on and intents %v open", on, intents)
	}
}

// B2228: a host cluster the removal itself started answers only once it has
// booted, so the hosted VirtualMachine is read again while the host leaves
// its reading unanswered, and the removal completes once it answers.
func TestANestedRemovalWaitsForTheHostItStartedToAnswer(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, false)
	appliedNestedWithRunning(t, journey, host, domains, "")
	var pauses []time.Duration
	journey.WithPause(func(_ context.Context, wait time.Duration) error {
		pauses = append(pauses, wait)
		return nil
	})
	host.silentLends = 3
	holdNestedSecrets(journey)
	if _, err := journey.Service.Destroy(context.Background(), nestedDestroy); err != nil {
		t.Fatalf("destroy over a starting host: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	if host.silentLends != 0 || len(pauses) != 3 || slices.ContainsFunc(pauses, func(wait time.Duration) bool { return wait != 30*time.Second }) {
		t.Fatalf("the removal did not read the hosted Machine again after each unanswered reading: %d silent lends left, pauses %v", host.silentLends, pauses)
	}
	if left := domains.left(); len(left) != 0 || len(host.machines) != 0 || len(host.bound) != 0 {
		t.Fatalf("the removal left domains %v, VirtualMachines %v, lent Secrets %v", left, host.machines, host.bound)
	}
}

// B2228: a started host that never answers within the bound refuses
// destroy.in-use naming why the reading failed, and asks for the host's
// answer and the repeat, never a stop that needs the same host.
func TestANestedRemovalWhoseStartedHostNeverAnswersNamesWhy(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, false)
	appliedNestedWithRunning(t, journey, host, domains, "")
	pauses := 0
	journey.WithPause(func(context.Context, time.Duration) error {
		pauses++
		return nil
	})
	host.silentLends = 1000
	holdNestedSecrets(journey)
	_, err := journey.Service.Destroy(context.Background(), nestedDestroy)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "destroy.in-use" ||
		!strings.Contains(reported[0].Message, "could not be read through its host cluster "+nestedHost+": the host cluster did not answer the token request") {
		t.Fatalf("an unanswering host was not refused with its reason: %+v (calls %v)", reported, host.calls)
	}
	if pauses != 90 {
		t.Fatalf("the removal read the hosted Machine %d more times, not for the whole bound", pauses)
	}
	if text := reported[0].Remediation; !strings.Contains(text, "wait until its host cluster answers, then repeat bootwright destroy --context lab") ||
		strings.Contains(text, "--name "+kubevirtNodes[0]) {
		t.Fatalf("the refusal does not ask for the host's answer, or names a stop that needs the same host: %s", text)
	}
}

const childAddon = "kubevirt.extra"

// B1622: a hosted VirtualMachine is read directly before each inverse that
// acts on or follows it, never from an earlier reading: one its run strategy
// starts after the child's add-on is removed is stopped again before the
// child's installation removal ejects its media.
func TestANestedVirtualMachineIsReadAgainBeforeEachInverseThatFollowsIt(t *testing.T) {
	t.Parallel()
	addon := reconciliation.BlockDefinition{ID: "addon-child", Description: "install an add-on on the child", Stage: reconciliation.StageAddOns,
		Kind: "ClusterAddonBinding", Object: childAddon, Requires: []reconciliation.ObjectRef{{Kind: "OpenShiftCluster", Object: "kubevirt", Family: reconciliation.EveryBlock}},
		Implementation: nestedHostAddon, ContentDigest: strings.Repeat("4", 64), Request: json.RawMessage(`{"package":"extra"}`)}
	journey, host, domains := nestedClusterJourney(t, false, addon)
	appliedNestedWithRunning(t, journey, host, domains, "")
	entry := len(host.calls)
	holdNestedSecrets(journey)
	if _, err := journey.Service.Destroy(context.Background(), nestedDestroy); err != nil {
		t.Fatalf("destroy: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	removal := host.calls[entry:]
	removed, stopped := positionOf(t, removal, nestedHostAddon+" destroy"), slices.Index(removal, "vm stop "+kubevirtNodes[0])
	if stopped < removed || stopped > positionOf(t, removal, agentinstall.InstallImplementation+" destroy") {
		t.Fatalf("the VirtualMachine started after the add-on's removal was not stopped before the installation's removal: %v", removal)
	}
}

var nestedDestroy = lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, Authorizations: []string{reconciliation.AuthorizationDataLoss}, SkipConfirmation: true}

func TestAFailedHostedStopNamesItsMachineAndTheAttemptThatLoggedIt(t *testing.T) {
	t.Parallel()
	addon := reconciliation.BlockDefinition{ID: "addon-child", Description: "install an add-on on the child", Stage: reconciliation.StageAddOns,
		Kind: "ClusterAddonBinding", Object: childAddon, Requires: []reconciliation.ObjectRef{{Kind: "OpenShiftCluster", Object: "kubevirt", Family: reconciliation.EveryBlock}},
		Implementation: nestedHostAddon, ContentDigest: strings.Repeat("4", 64), Request: json.RawMessage(`{"package":"extra"}`)}
	journey, host, domains := nestedClusterJourney(t, false, addon)
	machine := kubevirtNodes[0]
	appliedNestedWithRunning(t, journey, host, domains, machine)
	journey.WithMachineDriver(func(_ context.Context, execution lifecycle.Execution, proof lifecycle.BlockEvidence, on bool) error {
		if proof.Object == machine && !on {
			request := lifecycle.RunFor(execution, lifecycle.Invocation{})
			return diagnostics.NewFailureWithRemediation("runner.task-failed", "the stop endpoint answered HTTP 503", "", "restore the host API, then "+request.OutputRemediation)
		}
		return domains.power(proof.Object, on)
	})
	entry := len(host.calls)
	holdNestedSecrets(journey)
	_, err := journey.Service.Destroy(context.Background(), nestedDestroy)
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "runner.task-failed" || reported[0].Object == nil ||
		reported[0].Object.Kind != "Machine" || reported[0].Object.Name != machine ||
		!strings.Contains(reported[0].Remediation, "restore the host API, then run bootwright logs") ||
		!strings.Contains(reported[0].Remediation, "--step addon-child --raw --attempt 1") {
		t.Fatalf("the stop failure did not name its Machine and the add-on's attempt: %+v", reported)
	}
	if removal := host.calls[entry:]; firstInverse(removal) < len(removal) {
		t.Fatalf("an inverse ran after the failed stop: %v", removal)
	}
}

func TestAHostedStopWhoseKeyringReadIsRefusedRecordsFailure(t *testing.T) {
	t.Parallel()
	addon := reconciliation.BlockDefinition{ID: "addon-child", Description: "install an add-on on the child", Stage: reconciliation.StageAddOns,
		Kind: "ClusterAddonBinding", Object: childAddon, Requires: []reconciliation.ObjectRef{{Kind: "OpenShiftCluster", Object: "kubevirt", Family: reconciliation.EveryBlock}},
		Implementation: nestedHostAddon, ContentDigest: strings.Repeat("4", 64), Request: json.RawMessage(`{"package":"extra"}`)}
	journey, host, domains := nestedClusterJourney(t, false, addon)
	machine := kubevirtNodes[0]
	appliedNestedWithRunning(t, journey, host, domains, machine)
	refusal := secretstore.Failure("store.conflict", "secret context changed before the keyring read")
	journey.WithMachineDriver(func(_ context.Context, _ lifecycle.Execution, proof lifecycle.BlockEvidence, on bool) error {
		if proof.Object == machine && !on {
			return refusal
		}
		return domains.power(proof.Object, on)
	})
	entry := len(host.calls)
	holdNestedSecrets(journey)
	result, err := journey.Service.Destroy(t.Context(), nestedDestroy)
	if reported := diagnostics.Of(err); result == nil || result.Receipt.State != "failed" ||
		len(reported) == 0 || reported[0].Code != "secret.store.conflict" || reported[0].Certainty != diagnostics.CertaintyNone {
		t.Fatalf("the stop refusal = %+v, diagnostics = %+v", result, reported)
	}
	if removal := host.calls[entry:]; firstInverse(removal) < len(removal) {
		t.Fatalf("an inverse ran after the refused keyring read: %v", removal)
	}
}

func appliedNestedWithRunning(t *testing.T, journey *lifecycle.CapabilityJourney, host *kubevirtHost, domains *hostDomains, running string) {
	t.Helper()
	holdNestedSecrets(journey)
	if _, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err != nil {
		t.Fatalf("apply: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	domains.stop()
	host.mutex.Lock()
	defer host.mutex.Unlock()
	for _, name := range kubevirtNodes {
		host.running[name], host.claims[name] = name == running, false
	}
}

func firstInverse(calls []string) int {
	if index := slices.IndexFunc(calls, func(call string) bool { return strings.HasSuffix(call, " destroy") }); index >= 0 {
		return index
	}
	return len(calls)
}

// A host the lend cannot reach leaves the child's proof unknown, never
// absent, and no Machine is touched.
func TestAnUnreachableHostLeavesTheNestedProviderUnknown(t *testing.T) {
	t.Parallel()
	journey, host, _ := nestedClusterJourney(t, false)
	host.unreachable = true
	holdNestedSecrets(journey)
	if _, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err == nil {
		t.Fatal("an unreachable host was proved")
	}
	if slices.Contains(host.calls, kubevirt.MachineImplementation+" apply") || slices.Contains(host.calls, kubevirt.HostImplementation+" apply") {
		t.Fatalf("a run reached the host without its access: %v", host.calls)
	}
	records := journey.Records(t, kubevirt.HostBlockID("lab-kubevirt"))
	if len(records) == 0 || records[len(records)-1].Outcome == reconciliation.OutcomeChanged || records[len(records)-1].Outcome == reconciliation.OutcomeUnchanged {
		t.Fatalf("the unreachable host's proof was recorded %+v", records)
	}
}

// A bare-metal host's Machines are proved off at entry like any managed
// Machine; the power session starts them for the hosted removals and returns
// them off, and the removal of the stopped child, the proof and the host's
// claims completes in one invocation.
func TestANestedClusterOnABareMetalHostIsDestroyedInOneRemoval(t *testing.T) {
	t.Parallel()
	journey, host, domains := nestedClusterJourney(t, true)
	holdNestedSecrets(journey)
	if _, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err != nil {
		t.Fatalf("apply: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	domains.stop()
	for _, name := range kubevirtNodes {
		host.mutex.Lock()
		host.running[name], host.claims[name] = false, false
		host.mutex.Unlock()
	}
	holdNestedSecrets(journey)
	result, err := journey.Service.Destroy(context.Background(), nestedDestroy)
	if err != nil {
		t.Fatalf("destroy: %v (calls %v)", diagnostics.Of(err), host.calls)
	}
	if on, intents := domains.on(), journey.PowerIntents(t); len(on) != 0 || len(intents) != 0 || slices.ContainsFunc(result.Warnings, func(warning diagnostics.Diagnostic) bool {
		return strings.Contains(warning.Message, "left running")
	}) {
		t.Fatalf("the released host Machines the session started were left on %v with intents %v: %+v", on, intents, result.Warnings)
	}
	if len(host.machines) != 0 || len(host.lendRefused) != 0 || len(host.bound) != 0 {
		t.Fatalf("the removal left %v, a lent Secret %v, or was refused access %v", host.machines, host.bound, host.lendRefused)
	}
	frozen := journey.FrozenPlan(t)
	for _, machine := range nestedHostMachines {
		if slices.Contains(domains.calls, machine+" destroy") || slices.Contains(host.calls, baremetal.Implementation+" destroy") {
			t.Fatalf("the declared release of %s ran its adapter: %v %v", machine, domains.calls, host.calls)
		}
		block, _ := frozen.Block(baremetal.BlockID(machine))
		attempts := journey.Records(t, block.ID)
		if block.Inverse == nil || block.Inverse.Basis != reconciliation.BasisDeclared || len(attempts) != 1 || attempts[0].Effect != reconciliation.EffectCompleted {
			t.Fatalf("the claim of %s was not settled by declaration: %+v %+v", machine, block.Inverse, attempts)
		}
	}
	positionOf(t, host.calls, kubevirt.MachineImplementation+" destroy")
}

func (c nestedHostBlocks) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	nodes, err := c.nodeMachines(block)
	facts := lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), Hosts: lifecycle.LinkHosts(lifecycle.NodeOf, nodes)}
	if block.Implementation == nestedHostInstall {
		facts.Outputs = []lifecycle.ProducedOutput{{Name: agentinstall.KubeconfigOutput, Location: reconciliation.LocationCluster + "/" + block.Object}}
	}
	return facts, err
}

func (nestedHostBlocks) ValidateEvidence(reconciliation.Block, reconciliation.Verb, json.RawMessage) error {
	return nil
}

func (nestedHostBlocks) FieldCoverage() []lifecycle.FieldCoverage { return nil }
