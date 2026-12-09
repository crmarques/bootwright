package libvirt

import (
	"context"
	"encoding/json"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

// HostCapability realizes libvirt provider hosts: the hypervisor closure, the
// networks their segments declare and their virtual-media pool.
type HostCapability struct {
	runner            Runner
	hostPrerequisites func(api.Catalog, machineref.Placement) []reconciliation.ObjectRef
	prerequisiteNeeds []reconciliation.NeedClass
}

// MachineCapability realizes one virtual machine together with its own
// management controller, so a machine and the controller that manages it appear
// and disappear together.
type MachineCapability struct{ runner Runner }

func NewHost(runner Runner) HostCapability { return HostCapability{runner: runner} }

func NewMachine(runner Runner) MachineCapability { return MachineCapability{runner: runner} }

func (c HostCapability) WithHostPrerequisites(requirements func(api.Catalog, machineref.Placement) []reconciliation.ObjectRef, classes ...reconciliation.NeedClass) HostCapability {
	c.hostPrerequisites, c.prerequisiteNeeds = requirements, classes
	return c
}

const (
	hostVariable    = "bootwright_substrate_host"
	machineVariable = "bootwright_substrate_machine"
)

// Plan derives one block per libvirt provider. It reads no host, endpoint or
// Secret material and performs no effect.
func (c HostCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, libvirtRequestInvalid.Fail("lifecycle planning requires compiled desired state", "")
	}
	identity := substrate.LibvirtIdentity{Context: input.Context.Name, OwnershipID: input.Context.OwnershipID}
	requests, err := hostRequests(input.State.Effective(), input.Controller, identity)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	digest := HostContentDigest()
	for _, request := range requests {
		canonical, err := request.Canonical()
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
			ID:             request.Identity.Block,
			Description:    hostDescription(input.Verb, request),
			Stage:          reconciliation.StageSubstrates,
			Requires:       append(hardwareRequirements(input.State.Effective(), request.Placement), c.hostRequirements(input.State.Effective(), request.Placement)...),
			Exclusive:      []string{reconciliation.HostConfigKey(request.Placement.Machine)},
			Impacts:        hostImpacts(input.Verb, request),
			Groups:         hostGroups(input.Verb, request),
			Kind:           HostKind,
			Object:         request.Identity.Object,
			Implementation: HostImplementation,
			ContentDigest:  digest,
			Request:        canonical,
		})
		plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
		claims := []infrastructureservices.HostReservation{{
			Context: input.Context.Name, Kind: "substrate-host", Service: request.Identity.Object, Keys: request.ReservationKeys(),
		}}
		if use := request.BridgeUseKeys(); len(use) != 0 {
			claims = append(claims, infrastructureservices.HostReservation{
				Context: input.Context.Name, Kind: "substrate-host-use", Service: request.Identity.Object, Keys: use, Shared: true,
			})
		}
		if request.Placement.Local() {
			plan.Reservations = append(plan.Reservations, claims...)
			continue
		}
		for _, claim := range claims {
			plan.SSHReservations = append(plan.SSHReservations, lifecycle.SSHReservation{
				Machine: request.Placement.Machine, Address: request.Placement.Address, Port: request.Placement.Port,
				KnownHostsRef: request.Placement.KnownHostsRef, Reservation: claim,
			})
		}
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (c HostCapability) hostRequirements(catalog api.Catalog, placement machineref.Placement) []reconciliation.ObjectRef {
	if c.hostPrerequisites == nil {
		return nil
	}
	return c.hostPrerequisites(catalog, placement)
}

func hardwareRequirements(catalog api.Catalog, placement machineref.Placement) []reconciliation.ObjectRef {
	if !machineref.ProvesHardware(catalog, placement) {
		return nil
	}
	return []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: placement.Machine, Family: machineref.HardwareFamily}}
}

// hostDescription names what the planned verb does to this provider. A removal
// names the networks and pool alone, because the hypervisor closure an apply
// installed is shared host software this context never uninstalls.
func hostDescription(verb reconciliation.Verb, request HostRequest) string {
	if verb == reconciliation.Destroy {
		return "remove the networks and virtual-media pool of " + request.Identity.Object + " from " + request.Placement.Machine
	}
	if len(request.Legs) != 0 {
		return "realize the libvirt host of " + request.Identity.Object + " on " + request.Placement.Machine +
			", redefining in place a VLAN leg whose live VLAN or trunk drifted, which drops any address held on its old device"
	}
	return "realize the libvirt host of " + request.Identity.Object + " on " + request.Placement.Machine
}

func hostImpacts(verb reconciliation.Verb, request HostRequest) []string {
	path, pool, network, bridge, link, table := "create-path", "create-libvirt-pool", "create-libvirt-network", "create-bridge", "create-vlan-link", "create-nft-table"
	if verb == reconciliation.Destroy {
		path, pool, network, bridge, link, table = "remove-path", "remove-libvirt-pool", "remove-libvirt-network", "remove-bridge", "remove-vlan-link", "remove-nft-table"
	}
	impacts := []string{path + " " + request.PoolPath, pool + " " + request.PoolName}
	if verb != reconciliation.Destroy {
		impacts = append(impacts, hostSettingImpacts(request)...)
	}
	for _, declared := range request.Networks {
		if declared.Managed {
			impacts = append(impacts, network+" "+declared.Name, bridge+" "+declared.Bridge)
		}
	}
	if request.Routing != nil {
		impacts = append(impacts, table+" inet "+RoutingTable(request.RoutingUnit))
	}
	for _, trunk := range request.Trunks {
		impacts = append(impacts, bridge+" "+trunk.Bridge)
	}
	for _, leg := range request.Legs {
		impacts = append(impacts, link+" "+leg.Device)
	}
	slices.Sort(impacts)
	return slices.Compact(impacts)
}

func hostGroups(verb reconciliation.Verb, request HostRequest) []reconciliation.Group {
	machines := []string{request.Placement.Machine}
	steps := [][2]string{
		{"install-hypervisor", "prove the hypervisor closure is present and active"},
		{"define-networks", "define every network the provider declares"},
		{"define-pool", "define the virtual-media pool"},
	}
	if verb == reconciliation.Destroy {
		steps = [][2]string{
			{"remove-networks", "destroy and undefine every owned network"},
			{"remove-pool", "destroy and undefine the virtual-media pool"},
			{"verify-absence", "verify every owned resource is gone"},
		}
	}
	return lifecycle.StepGroups(steps, machines)
}

// Plan derives one block per realized Machine. Each requires its provider host
// block by API object, so this capability never learns another's block grammar.
func (c MachineCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, libvirtRequestInvalid.Fail("lifecycle planning requires compiled desired state", "")
	}
	catalog := input.State.Effective()
	identity := substrate.LibvirtIdentity{Context: input.Context.Name, OwnershipID: input.Context.OwnershipID}
	requests, err := machineRequests(catalog, input.Controller, identity)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	digest := MachineContentDigest()
	for _, request := range requests {
		canonical, err := request.Canonical()
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		machine, _ := catalog.Find(api.Machine, request.Identity.Object)
		definition := reconciliation.BlockDefinition{
			ID:             request.Identity.Block,
			Description:    machineDescription(input.Verb, request),
			Stage:          reconciliation.StageMachines,
			Requires:       machineRequires(catalog, api.MachineProviderRef(machine), request),
			Impacts:        machineImpacts(input.Verb, request),
			Groups:         machineGroups(input.Verb, request),
			Kind:           MachineKind,
			Object:         request.Identity.Object,
			Family:         substrate.MachineFamily,
			Implementation: MachineImplementation,
			ContentDigest:  digest,
			Request:        canonical,
		}
		plan.Definitions = append(plan.Definitions, definition)
		plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
		claims := []infrastructureservices.HostReservation{{
			Context: input.Context.Name, Kind: "substrate-machine", Service: request.Identity.Object, Keys: request.ReservationKeys(),
		}}
		if use := request.BridgeUseKeys(); len(use) != 0 {
			claims = append(claims, infrastructureservices.HostReservation{
				Context: input.Context.Name, Kind: "substrate-machine-use", Service: request.Identity.Object, Keys: use, Shared: true,
			})
		}
		bmc := infrastructureservices.HostReservation{
			Context: input.Context.Name, Kind: "substrate-machine-bmc", Service: request.Identity.Object,
			Keys: request.SharedReservationKeys(), Shared: true,
		}
		if request.Placement.Local() {
			plan.Reservations = append(plan.Reservations, claims[0], bmc)
			plan.Reservations = append(plan.Reservations, claims[1:]...)
			continue
		}
		for _, claim := range claims {
			plan.SSHReservations = append(plan.SSHReservations, lifecycle.SSHReservation{
				Machine: request.Placement.Machine, Address: request.Placement.Address, Port: request.Placement.Port,
				KnownHostsRef: request.Placement.KnownHostsRef, Reservation: claim,
			})
		}
		plan.Reservations = append(plan.Reservations, bmc)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

// machineRequires names the Machine's own provider, and each other provider on
// the same host whose managed bridge carries the emulated BMC's bind address,
// because that listener cannot open before the bridge exists.
func machineRequires(catalog api.Catalog, provider string, request MachineRequest) []reconciliation.ObjectRef {
	requires := append([]reconciliation.ObjectRef{{Kind: HostKind, Object: provider, Family: substrate.HostFamily}}, managedservice.MirrorRequirements(catalog, request.Controller.ImageSource)...)
	if machineref.ManagesFirewall(catalog, request.Placement.Machine) && machineref.FirewallGrantAddress(request.Controller.Address) {
		requires = append(requires, reconciliation.ObjectRef{Kind: MachineKind, Object: request.Placement.Machine,
			Family: machineref.FirewallPortGrantPrefix + request.Identity.Block})
	}
	for _, bridged := range substrate.BridgeProviders(catalog, request.Placement.Machine, request.Controller.Address) {
		if bridged != provider {
			requires = append(requires, reconciliation.ObjectRef{Kind: HostKind, Object: bridged, Family: substrate.HostFamily})
		}
	}
	return requires
}

func machineDescription(verb reconciliation.Verb, request MachineRequest) string {
	if verb == reconciliation.Destroy {
		return "remove the virtual machine " + request.Identity.Object + " and its emulated BMC"
	}
	return "realize the virtual machine " + request.Identity.Object + " and its emulated BMC"
}

func machineImpacts(verb reconciliation.Verb, request MachineRequest) []string {
	domain, unit, path, listener, disk :=
		"create-libvirt-domain", "create-container-unit", "create-path", "open-listener", "create-disk"
	if verb == reconciliation.Destroy {
		domain, unit, path, listener, disk =
			"remove-libvirt-domain", "remove-container-unit", "remove-path", "close-listener", "remove-disk"
	}
	impacts := []string{
		domain + " " + request.Domain,
		unit + " " + request.Controller.Unit,
		path + " " + request.Directory,
		listener + " " + substrate.ControllerSocket(request.Controller.Address, request.Controller.Port),
	}
	for _, declared := range request.Disks {
		impacts = append(impacts, disk+" "+declared.Path)
	}
	slices.Sort(impacts)
	return slices.Compact(impacts)
}

func machineGroups(verb reconciliation.Verb, request MachineRequest) []reconciliation.Group {
	machines := []string{request.Identity.Object}
	steps := [][2]string{
		{"create-disks", "create every disk the profile declares"},
		{"define-domain", "define the virtual machine"},
		{"start-controller", "start the machine's management controller"},
		{"verify-controller", "verify the controller answers for this machine"},
	}
	if verb == reconciliation.Destroy {
		steps = [][2]string{
			{"stop-controller", "stop and remove the management controller"},
			{"remove-domain", "undefine the stopped machine"},
			{"remove-disks", "delete every owned disk"},
			{"verify-absence", "verify every owned resource is gone"},
		}
	}
	return lifecycle.StepGroups(steps, machines)
}

// Removal reads a frozen provider-host block as the removal of what it
// realized. The host runs shared software this block never installed away, so
// removing it consumes nothing.
func (c HostCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{
		Description: hostDescription(reconciliation.Destroy, request),
		Impacts:     hostImpacts(reconciliation.Destroy, request),
		Groups:      hostGroups(reconciliation.Destroy, request),
		Effects:     hostEffects(request),
		Reads:       true,
	}, nil
}

func hostSettingImpacts(request HostRequest) []string {
	var impacts []string
	if request.Provisioned {
		for _, name := range request.Packages {
			impacts = append(impacts, reconciliation.ImpactInstallPackage+" "+name)
		}
	}
	for _, name := range request.Services {
		impacts = append(impacts, reconciliation.ImpactEnableService+" "+name)
	}
	if request.Routing != nil && request.Routing.Forwarding {
		impacts = append(impacts, reconciliation.ImpactSetSysctl+" "+ForwardingSysctl)
	}
	for _, unit := range request.wantedUnits() {
		impacts = append(impacts, reconciliation.ImpactWriteUnit+" "+unit)
	}
	return impacts
}

func (r HostRequest) wantedUnits() []string {
	var units []string
	if r.firewallReadyWanted() {
		units = append(units, r.FirewallReadyUnit)
	}
	if len(r.RefusedPrefixes) != 0 {
		units = append(units, r.VLANRefusalUnit)
	}
	if r.Routing != nil {
		units = append(units, r.RoutingUnit)
	}
	return units
}

const ForwardingSysctl = "net.ipv4.ip_forward"

func hostEffects(request HostRequest) []reconciliation.LocatedEffect {
	location := request.Placement.Location()
	effects := []reconciliation.LocatedEffect{reconciliation.RemovedEffect(reconciliation.EffectConfiguration, location, "the libvirt networks, bridges and media pool of "+request.Identity.Object)}
	if request.Provisioned && len(request.Packages) != 0 {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectConfiguration, location, "the virtualization packages "+request.Identity.Object+" added", reconciliation.RetainedSharedSoftware))
	}
	if len(request.Services) != 0 {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectHostSetting, location, "the libvirt driver daemons "+request.Identity.Object+" enabled", reconciliation.RetainedSharedSoftware))
	}
	if request.Routing != nil && request.Routing.Forwarding {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectHostSetting, location, ForwardingSysctl+" set by "+request.Identity.Object+", with the value it held before", reconciliation.RetainedSetOnly))
	}
	for _, unit := range request.wantedUnits() {
		effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectConfiguration, location, "the owned systemd unit "+unit))
	}
	return effects
}

func (HostCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts := lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}
	request, err := DecodeHostRequest(block.Request)
	if err != nil || request.Placement.Local() {
		return facts, err
	}
	facts.OnlineRemoval = true
	return facts.Of(lifecycle.RunsOn, request.Placement.Machine), nil
}

func (c HostCapability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("apply", false), execution, "apply")
}

func (c HostCapability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("destroy", false), execution, "destroy")
}

func (c HostCapability) mutation(operation string, removalObservation bool) lifecycle.Mutation[HostRequest] {
	return lifecycle.Mutation[HostRequest]{
		Prepare: c.prepare, Run: func(ctx context.Context, execution lifecycle.Execution, _ string, request HostRequest) (lifecycle.RunResult, error) {
			return c.run(ctx, execution, operation, request, removalObservation)
		}, Reading: hostReading,
		Unusable: libvirtOutcomeUnusable.Fail("the provider host adapter reported no usable outcome", ""),
	}
}

// Observe is read-only against the frozen request. Live state matching it in
// full is positive completion, nothing present through a URI and drivers that
// answered is positive no effect, this context's own networks, pool or pool
// directory part way realized is positive partial, and a foreign or
// contradictory observation stays unknown. A connection or a network or
// storage driver that does not answer reports no network and no pool, so it
// proves nothing: silence with nothing else of this context's is unknown.
func (c HostCapability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.ObserveBlock(ctx, c.mutation("observe", false), execution, reconciliation.Apply)
}

// ObserveRemoval reads the same observation for what a removal takes back, not
// for readiness: none of the owned networks, the pool and its directory
// present, through a URI and drivers that answered, is its completion; every
// owned network and the pool active and the directory present is positive no
// effect, whatever the driver daemons, the closure or a network's definition
// show; and some of them, or one of them stopped, is a positive partial removal
// the next attempt converges, whatever the apply's postcondition says. A
// connection or driver that does not answer proves none of them absent, so it
// stays unknown.
func (c HostCapability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.ObserveBlock(ctx, c.mutation("observe", true), execution, reconciliation.Destroy)
}

// hostReading reads a provider host observation for the verb the block was
// frozen for.
func hostReading(request HostRequest, digest string) lifecycle.EffectReading {
	return lifecycle.EffectReading{
		Presence:   func(evidence []byte) error { return ValidateHostPresence(evidence, request, digest) },
		Absence:    func(evidence []byte) error { return ValidateHostAbsence(evidence, digest) },
		Partial:    func(evidence []byte) error { return ValidateHostPartial(evidence, digest) },
		Unremoved:  func(evidence []byte) error { return ValidateHostUnremoved(evidence, request, digest) },
		Unfinished: func(evidence []byte) error { return ValidateHostRemovalUnfinished(evidence, request, digest) },
	}
}

func (HostCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return err
	}
	return settled(hostReading(request, block.RequestDigest), verb, evidence)
}

func settled(reading lifecycle.EffectReading, verb reconciliation.Verb, evidence []byte) error {
	if verb == reconciliation.Destroy {
		return reading.Absence(evidence)
	}
	return reading.Presence(evidence)
}

func (c HostCapability) prepare(ctx context.Context, execution lifecycle.Execution) (HostRequest, error) {
	if err := ctx.Err(); err != nil {
		return HostRequest{}, err
	}
	if c.runner == nil {
		return HostRequest{}, libvirtUnconfigured.Fail("the provider host adapter is not configured", "")
	}
	return DecodeHostRequest(execution.Block.Request)
}

func (c HostCapability) run(ctx context.Context, execution lifecycle.Execution, operation string, request HostRequest, removalObservation bool) (lifecycle.RunResult, error) {
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	invocation := lifecycle.Invocation{
		Implementation: HostImplementation, Operation: operation, Variable: hostVariable,
		Canonical: canonical, Placement: request.Placement, Refusals: hostRefusals(execution, request, operation),
		Values: map[string]string{"creator": execution.ApplyOperation},
	}
	if removalObservation {
		invocation.Values["removalObservation"] = "true"
	}
	return c.runner.Run(ctx, lifecycle.RunFor(execution, invocation))
}

// Removal reads a frozen machine block as the removal of what it realized. The
// disks it deletes may hold an installed operating system, so removing it is
// acknowledged exactly as its own plan acknowledged it.
func (c MachineCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{
		Description: machineDescription(reconciliation.Destroy, request),
		Impacts:     machineImpacts(reconciliation.Destroy, request),
		Groups:      machineGroups(reconciliation.Destroy, request),
		Effects: []reconciliation.LocatedEffect{
			reconciliation.RemovedEffect(reconciliation.EffectData, reconciliation.RootOf(request.Identity.Object), "the virtual machine "+request.Identity.Object+" and its disks"),
			reconciliation.RemovedEffect(reconciliation.EffectConfiguration, request.Placement.Location(), "the libvirt domain, disk directory and virtual BMC of "+request.Identity.Object),
			reconciliation.RetainedEffect(reconciliation.EffectRegenerable, request.Placement.Location(), managedservice.PulledImage(request.Controller.Image, "the virtual BMC of "+request.Identity.Object), reconciliation.RetainedSharedSoftware),
		},
		Reads: true,
	}, nil
}

func (MachineCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}.Of(lifecycle.Realizes, block.Object), nil
}

func (c MachineCapability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("apply", false), execution, "apply")
}

func (c MachineCapability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("destroy", false), execution, "destroy")
}

func (c MachineCapability) mutation(operation string, inspectDefinition bool) lifecycle.Mutation[MachineRequest] {
	return lifecycle.Mutation[MachineRequest]{
		Prepare: c.prepare, Run: func(ctx context.Context, execution lifecycle.Execution, _ string, request MachineRequest) (lifecycle.RunResult, error) {
			return c.runMachine(ctx, execution, operation, request, inspectDefinition)
		}, Reading: machineReading,
		Unusable: libvirtOutcomeUnusable.Fail("the machine adapter reported no usable outcome", ""),
	}
}

// Observe is read-only. Nothing present with no recorded before-state is
// positive no effect; this context's own domain, controller or disks part way
// realized is positive partial; a foreign domain stays unknown.
func (c MachineCapability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.ObserveBlock(ctx, c.mutation("observe", true), execution, reconciliation.Apply)
}

// ObserveRemoval reads the same observation for what a removal takes back, not
// for readiness: none of the domain, its controller unit, its disks and a
// listener on its socket present is its completion; the owned domain, its
// unit active with its container and every disk present, through a hypervisor
// that answered, is positive no effect, whatever image the controller runs,
// whether its ComputerSystem answers or what size a disk is; and part of it,
// or the unit not active, is a positive partial removal the next attempt
// converges, whatever the apply's postcondition says. A listener alone is not
// proved to be this Machine's, so it stays unknown.
func (c MachineCapability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.ObserveBlock(ctx, c.mutation("observe", false), execution, reconciliation.Destroy)
}

// machineReading reads a machine observation for the verb the block was frozen
// for.
func machineReading(request MachineRequest, digest string) lifecycle.EffectReading {
	return lifecycle.EffectReading{
		Presence:   func(evidence []byte) error { return ValidateMachinePresence(evidence, request, digest) },
		Absence:    func(evidence []byte) error { return ValidateMachineAbsence(evidence, digest) },
		Partial:    func(evidence []byte) error { return ValidateMachinePartial(evidence, request, digest) },
		Unremoved:  func(evidence []byte) error { return ValidateMachineUnremoved(evidence, request, digest) },
		Unfinished: func(evidence []byte) error { return ValidateMachineRemovalUnfinished(evidence, request, digest) },
	}
}

func (MachineCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return err
	}
	return settled(machineReading(request, block.RequestDigest), verb, evidence)
}

func (c MachineCapability) prepare(ctx context.Context, execution lifecycle.Execution) (MachineRequest, error) {
	if err := ctx.Err(); err != nil {
		return MachineRequest{}, err
	}
	if c.runner == nil {
		return MachineRequest{}, libvirtUnconfigured.Fail("the machine adapter is not configured", "")
	}
	return DecodeMachineRequest(execution.Block.Request)
}

func (c MachineCapability) runMachine(ctx context.Context, execution lifecycle.Execution, operation string, request MachineRequest, inspectDefinition bool) (lifecycle.RunResult, error) {
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	materials := []lifecycle.MaterialFile{
		{Name: "bmc-user", Part: secrets.UsernamePart, Secret: request.Controller.CredentialsRef, Variable: "controllerUser"},
		{Name: "bmc-password", Part: secrets.PasswordPart, Secret: request.Controller.CredentialsRef, Variable: "controllerPassword"},
		{Name: "bmc-certificate", Part: secrets.CertificatePart, Secret: request.Controller.CertificateRef, Variable: "controllerCertificate"},
	}
	if operation == "apply" {
		materials = append(materials, lifecycle.MaterialFile{Name: "bmc-private-key", Part: secrets.PrivateKeyPart, Secret: request.Controller.CertificateRef, Variable: "controllerPrivateKey"})
		materials = append(materials, request.Controller.ImageSource.Materials()...)
	}
	invocation := lifecycle.Invocation{
		Implementation: MachineImplementation, Operation: operation, Variable: machineVariable,
		Canonical: canonical, Placement: request.Placement, Materials: materials, Refusals: machineRefusals(execution, request, operation),
		Values: map[string]string{"creator": execution.ApplyOperation},
	}
	if inspectDefinition {
		invocation.Values["inspectDefinition"] = "true"
	}
	return c.runner.Run(ctx, lifecycle.RunFor(execution, invocation))
}

// Unsupported refuses every selected object neither capability can realize,
// with its reason and remedy, so the operation refuses before registration
// instead of part way through.
func (HostCapability) Unsupported(state *compilation.State) []lifecycle.Refusal {
	if state == nil {
		return nil
	}
	return Refusals(state.Effective())
}

func (MachineCapability) Coverage(reconciliation.Block) string { return reconciliation.CoverageDeleted }

func (MachineCapability) DeletesMachine(reconciliation.Block) bool { return true }

// Quiescent proves this machine is not running. Only a domain the hypervisor
// reports shut off is idle: paused, suspended and crashed domains still hold
// the memory and disks the removal would delete. A hypervisor that will not
// answer leaves the management controller's power state as the second opinion,
// and when neither answers the machine is treated as live. Silence is never
// read as a domain that is not defined, so without an answer the domain fields
// are not consulted at all.
func (c MachineCapability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	execution := probe.Execution()
	request, err := c.prepare(ctx, execution)
	if err != nil {
		return lifecycle.Quiescence{}, err
	}
	stop := "bootwright machine stop --context " + execution.Context + " --name " + request.Identity.Object
	result, err := c.runMachine(ctx, execution, "observe", request, false)
	if err != nil {
		if ctx.Err() != nil {
			return lifecycle.Quiescence{}, ctx.Err()
		}
		return unprovedStop("its power state could not be read", stop), nil
	}
	evidence, err := decodeMachineEvidence(result.Evidence, execution.Block.RequestDigest)
	if err != nil {
		return unprovedStop("its power state could not be read", stop), nil
	}
	if !evidence.Answered && evidence.State == "" {
		return silentHypervisor(evidence.Power, stop), nil
	}
	switch {
	case evidence.State == domainOff:
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its domain is shut off"}, nil
	case evidence.State != "":
		return lifecycle.Quiescence{State: lifecycle.Live, Reason: "its domain is " + evidence.State, Stop: stop}, nil
	case evidence.Domain == "":
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its domain is not defined"}, nil
	case evidence.Power == "Off":
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its controller reports it off"}, nil
	case evidence.Power == "On":
		return lifecycle.Quiescence{State: lifecycle.Live, Reason: "its controller reports it on", Stop: stop}, nil
	}
	return unprovedStop("its power state could not be read", stop), nil
}

// silentHypervisor decides a machine whose hypervisor did not answer from the
// management controller's power state alone.
func silentHypervisor(power, stop string) lifecycle.Quiescence {
	switch power {
	case "Off":
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its hypervisor did not answer and its emulated BMC reports it off"}
	case "On":
		return lifecycle.Quiescence{State: lifecycle.Live, Reason: "its hypervisor did not answer and its emulated BMC reports it on", Stop: stop}
	}
	quiescence := unprovedStop("neither its hypervisor nor systemd and podman for its controller answered", stop)
	quiescence.Remedy = "restore libvirt, systemd and podman on the provider host"
	return quiescence
}

func unprovedStop(reason, stop string) lifecycle.Quiescence {
	return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: reason, Stop: stop}
}

func (HostCapability) Hosts(reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{}, nil
}

func (MachineCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Boot}}, nil
}

func (HostCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (MachineCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
