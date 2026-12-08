package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	hostuse "github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

// NewJourneyWorkspace is the journey double workspacecontract.Verify holds:
// its one ready context, with empty operation and run areas, on host, whose
// completed setup binds no context and retains no tool source.
func NewJourneyWorkspace(host evidence.InstalledHostIdentity) (Workspace, string, error) {
	pristine, err := reconciliation.InitialMutationRecord().Bytes()
	if err != nil {
		return nil, "", err
	}
	return &testWorkspace{
		area: newArea(), logArea: newArea(), runArea: newArea(), evidence: pristine, revision: testRevision,
		controller: prerequisites.StorageView{Exists: true, Initialized: true, Prepared: true, State: prerequisites.HostState{Host: host}},
	}, testContextName, nil
}

// JourneyContext is the one context every journey double holds.
const JourneyContext = testContextName
const JourneyOwnershipID = "ctx-cccccccccccccccccccccccccccccccc"

// CapabilityJourney is the engine over the journey double's one context,
// planning exactly plan through one production capability, so a journey can
// drive that capability through its own adapter double.
type CapabilityJourney struct {
	Service Service
	harness *harness
}

// WithContextOwnership uses the same synthetic incarnation as the journey's
// operation store when the tested provider requires an explicit ownership ID.
func (j *CapabilityJourney) WithContextOwnership() *CapabilityJourney {
	j.harness.workspace.ownershipID = JourneyOwnershipID
	return j
}

func NewCapabilityJourney(t *testing.T, capability Capability, binding CapabilityBinding, plan CapabilityPlan) *CapabilityJourney {
	t.Helper()
	return NewCapabilitiesJourney(t, capability, []CapabilityBinding{binding}, plan)
}

// NewCapabilitiesJourney is NewCapabilityJourney over one capability that
// answers for every binding named, as a router over several production
// capabilities does.
func NewCapabilitiesJourney(t *testing.T, capability Capability, bindings []CapabilityBinding, plan CapabilityPlan) *CapabilityJourney {
	t.Helper()
	bound := make([]BoundCapability, 0, len(bindings))
	for _, binding := range bindings {
		bound = append(bound, BoundCapability{Binding: binding, Capability: capability})
	}
	return NewBoundJourney(t, bound, plan)
}

type BoundCapability struct {
	Binding    CapabilityBinding
	Capability Capability
}

// NewBoundJourney binds each capability to the plan the journey freezes and
// pins one version of every Secret the plan references. The pin is not opt-in:
// every apply and destroy begins with the entry power proof, which reopens
// the access of each machine binding through those Secrets, and a destroy's
// reopen of the original apply's copy refuses a Secret with no pinned version,
// so a journey over a Machine that names a Secret cannot run without it.
func NewBoundJourney(t *testing.T, bound []BoundCapability, plan CapabilityPlan) *CapabilityJourney {
	t.Helper()
	h := newPlannedHarness(t, plan.Definitions)
	h.reconfigure(func(c *TestConfig) { c.Capabilities = sharedResolver{bound: bound, plan: plan} })
	h.binder.versions = map[string]string{}
	for _, name := range plan.Secrets {
		h.binder.versions[name] = name + "-v1"
	}
	return &CapabilityJourney{Service: h.service, harness: h}
}

// NewPortedJourney is NewBoundJourney over capabilities that plan for
// themselves, each resolved as it is, so every optional port it offers reaches
// the engine; the store also admits the named root disk reset contracts, and
// each binding pins a version of every Secret, so a reopen hands its own copy.
func NewPortedJourney(t *testing.T, bound []BoundCapability, plan CapabilityPlan, resets ...string) *CapabilityJourney {
	t.Helper()
	h := newPlannedHarness(t, plan.Definitions)
	h.reconfigure(func(c *TestConfig) { c.Capabilities = portedResolver(bound) })
	h.binder.versions = map[string]string{}
	for _, name := range plan.Secrets {
		h.binder.versions[name] = name + "-v1"
	}
	operations := h.service.options.Operations
	h.reconfigure(func(c *TestConfig) {
		c.Options.Operations = func(records, logs operationstore.Area) OperationStore {
			return operations(records, logs).(*operationstore.Store).KeptContracts(operationstore.BlanksRoots, resets...)
		}
	})
	return &CapabilityJourney{Service: h.service, harness: h}
}

type portedResolver []BoundCapability

func (portedResolver) Agree() error { return nil }

func (r portedResolver) Bindings() []CapabilityBinding {
	return sharedResolver{bound: r}.Bindings()
}

func (r portedResolver) Resolve(kind, implementation string) (Capability, bool) {
	for _, bound := range r {
		if bound.Binding.Kind == kind && bound.Binding.Implementation == implementation {
			return bound.Capability, true
		}
	}
	return nil, false
}

// NewScriptedJourney is the engine over the journey double's one context,
// planning exactly definitions and answering each block's apply with its
// scripted result, so a journey reads back evidence a capability recorded.
func NewScriptedJourney(t *testing.T, definitions []reconciliation.BlockDefinition, results map[string]Result) *CapabilityJourney {
	t.Helper()
	h := newPlannedHarness(t, definitions)
	h.capability.outcomeFor = results
	var bound []BoundCapability
	for _, definition := range definitions {
		binding := CapabilityBinding{Kind: definition.Kind, Implementation: definition.Implementation}
		if !slices.ContainsFunc(bound, func(held BoundCapability) bool { return held.Binding == binding }) {
			bound = append(bound, BoundCapability{Binding: binding, Capability: h.capability})
		}
	}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = sharedResolver{bound: bound, plan: CapabilityPlan{Definitions: definitions}}
	})
	return &CapabilityJourney{Service: h.service, harness: h}
}

// sharedResolver resolves each binding to its capability, the first binding's
// alone contributing the fixed plan, so no block is planned twice.
type sharedResolver struct {
	bound []BoundCapability
	plan  CapabilityPlan
}

func (sharedResolver) Agree() error { return nil }

func (r sharedResolver) Bindings() []CapabilityBinding {
	bindings := make([]CapabilityBinding, 0, len(r.bound))
	for _, bound := range r.bound {
		bindings = append(bindings, bound.Binding)
	}
	return bindings
}

func (r sharedResolver) Resolve(kind, implementation string) (Capability, bool) {
	position := slices.IndexFunc(r.bound, func(bound BoundCapability) bool {
		return bound.Binding.Kind == kind && bound.Binding.Implementation == implementation
	})
	if position < 0 {
		return nil, false
	}
	p := plannedCapability{Capability: r.bound[position].Capability, plan: CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}}
	if position == 0 {
		p.plan, p.peers = r.plan, r.bound
	}
	reader, reads := p.Capability.(MachineStartPower)
	recorded, records := p.Capability.(RecordedRemoval)
	p.nodes = !reads && !records
	switch {
	case !reads && !records:
		if inventory, ok := p.Capability.(AddonObjectInventory); ok {
			return struct {
				plannedCapability
				AddonObjectInventory
			}{p, inventory}, true
		}
	case reads && records:
		return struct {
			plannedCapability
			MachineStartPower
			RecordedRemoval
		}{p, reader, recorded}, true
	case reads:
		return struct {
			plannedCapability
			MachineStartPower
		}{p, reader}, true
	case records:
		return struct {
			plannedCapability
			RecordedRemoval
		}{p, recorded}, true
	}
	return p, true
}

// Replan makes the next invocation another build that plans these definitions.
func (j *CapabilityJourney) Replan(plan CapabilityPlan) {
	resolver := j.Service.capabilities.(sharedResolver)
	resolver.plan = plan
	j.Service = j.Service.reconfigured(func(c *TestConfig) {
		c.Capabilities = resolver
		c.Automation = testAutomation{digest: "9999999999999999999999999999999999999999999999999999999999999999"}
	})
}

// Holding gives the journey's bound Secrets one more declaration's material.
func (j *CapabilityJourney) Holding(name string, material secrets.Material) {
	if j.harness.binder.material == nil {
		j.harness.binder.material = map[string]secrets.Material{}
	}
	j.harness.binder.material[name] = material
}

// Reservations are the host keys the context holds now.
func (j *CapabilityJourney) Reservations() []infrastructureservices.HostReservation {
	return slices.Clone(j.harness.workspace.reservations)
}

// plannedCapability plans a fixed contribution and otherwise is the capability
// it wraps, its explanation of an unresolved observation included.
type plannedCapability struct {
	Capability
	plan  CapabilityPlan
	peers []BoundCapability
	nodes bool
}

func (p plannedCapability) Plan(context.Context, PlanInput) (CapabilityPlan, error) {
	return p.plan, nil
}

func (p plannedCapability) SecretReferences(block reconciliation.Block) ([]string, error) {
	capability := p.Capability
	for _, peer := range p.peers {
		if peer.Binding.Kind == block.Kind && peer.Binding.Implementation == block.Implementation {
			capability = peer.Capability
		}
	}
	if referencer, ok := capability.(SecretReferencer); ok {
		return referencer.SecretReferences(block)
	}
	return nil, nil
}

func (p plannedCapability) Keeps(block reconciliation.Block) (KeptEntry, bool, error) {
	if keeper, ok := p.Capability.(Keeper); ok {
		return keeper.Keeps(block)
	}
	return KeptEntry{}, false, nil
}

func (p plannedCapability) Keep(ctx context.Context, execution Execution) ([]Produced, error) {
	if keeper, ok := p.Capability.(Keeper); ok {
		return keeper.Keep(ctx, execution)
	}
	return nil, nil
}

// Facts answers the wrapped capability's facts as a block bound to its hosts
// that names no node or kept-online host, as the wrapper has always answered,
// keeping the Machine the block realizes, claims or prepares.
func (p plannedCapability) Facts(block reconciliation.Block) (Facts, error) {
	facts, err := p.Capability.Facts(block)
	var hosts []HostLink
	for _, link := range facts.Hosts {
		if link.Relation.Own() {
			hosts = append(hosts, link)
		}
	}
	if err != nil {
		facts = Facts{OnKept: RefusedWhileKept(NoKeptRemoval)}
	}
	facts.Bound, facts.KeptOnline, facts.OnlineKept = true, false, nil
	hosts = append(hosts, LinkHosts(RunsOn, facts.Machines(RunsOn))...)
	if p.nodes {
		hosts = append(hosts, LinkHosts(NodeOf, facts.Machines(NodeOf))...)
	}
	facts.Hosts = hosts
	return facts, err
}

func (p plannedCapability) hostMachines(block reconciliation.Block) ([]string, error) {
	facts, err := p.Facts(block)
	return facts.Machines(RunsOn), err
}

func (p plannedCapability) Hosts(block reconciliation.Block) ([]hostuse.HostUse, error) {
	if answering, ok := p.Capability.(Hosts); ok {
		return answering.Hosts(block)
	}
	return placedOn(p.hostMachines(block))
}

func (p plannedCapability) CleansSurvivors(block reconciliation.Block) ([]string, error) {
	if cleaner, ok := p.Capability.(SurvivorCleanup); ok {
		return cleaner.CleansSurvivors(block)
	}
	return nil, nil
}

func (p plannedCapability) Coverage(block reconciliation.Block) string {
	if covering, ok := p.Capability.(HostCoverage); ok {
		return covering.Coverage(block)
	}
	return ""
}

func (p plannedCapability) ReleasesRetainedRoots(block reconciliation.Block) (bool, error) {
	if retained, ok := p.Capability.(RetainedRootRelease); ok {
		return retained.ReleasesRetainedRoots(block)
	}
	return true, nil
}

func (p plannedCapability) PowerContainer(block reconciliation.Block) (reconciliation.ObjectRef, error) {
	if contained, ok := p.Capability.(PowerContainment); ok {
		return contained.PowerContainer(block)
	}
	return reconciliation.ObjectRef{}, nil
}

func (p plannedCapability) Project(applied api.Catalog, block reconciliation.Block, evidence, projected json.RawMessage) ([]Projection, error) {
	if projector, ok := p.Capability.(Projector); ok {
		return projector.Project(applied, block, evidence, projected)
	}
	return nil, nil
}

// FailPublication makes every later publication into custody fail with err,
// or succeed again when err is nil.
func (j *CapabilityJourney) FailPublication(err error) { j.harness.binder.produceErr = err }

// Kept is what custody holds now, one block/name=value entry per produced
// output.
func (j *CapabilityJourney) Kept() []string { return j.harness.binder.producedEntries() }

// HoldingProduced has custody hold value as block's produced output name,
// recorded as presenting identity.
func (j *CapabilityJourney) HoldingProduced(block, name, value, identity string) {
	if j.harness.binder.produced == nil {
		j.harness.binder.produced = map[string]string{}
	}
	if j.harness.binder.identities == nil {
		j.harness.binder.identities = map[string]string{}
	}
	j.harness.binder.produced[block+"/"+name], j.harness.binder.identities[block+"/"+name] = value, identity
}

// Observing makes a scripted journey's capability answer its next
// observations with these, in order.
func (j *CapabilityJourney) Observing(observations ...Observation) {
	j.harness.capability.mutex.Lock()
	defer j.harness.capability.mutex.Unlock()
	j.harness.capability.observations = observations
}

// CustodyJournal is every publication and withdrawal custody committed, in
// order.
func (j *CapabilityJourney) CustodyJournal() []string { return slices.Clone(j.harness.binder.journal) }

// Rebuild makes the journey's engine another build: one whose executable
// embeds automation and stamps executable, over the same context.
func (j *CapabilityJourney) Rebuild(automation string, executable Executable) {
	j.harness.reconfigure(func(c *TestConfig) {
		c.Automation = testAutomation{digest: automation}
		c.Options.Executable = executable
	})
	j.Service = j.Service.reconfigured(func(c *TestConfig) {
		c.Automation = j.harness.service.automation
		c.Options.Executable = executable
	})
}

// Operation is the context's current operation record as the store holds it.
func (j *CapabilityJourney) Operation(t *testing.T) operationstore.Operation {
	t.Helper()
	operation, _ := durableOperation(t, j.harness)
	return operation
}

// PowerIntents names the Machine of each open power intent, in record order.
func (j *CapabilityJourney) PowerIntents(t *testing.T) []string {
	t.Helper()
	recorded, err := j.harness.service.store(j.harness.workspace.view()).ReadPowerIntents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var machines []string
	for _, intent := range recorded.Intents {
		machines = append(machines, intent.Machine)
	}
	return machines
}

// FrozenPlan is the plan the context's current operation froze.
func (j *CapabilityJourney) FrozenPlan(t *testing.T) reconciliation.Plan {
	t.Helper()
	return frozenPlan(t, j.harness, j.Operation(t).ID)
}

// Records are one block's attempts of the current operation in order, each
// followed by its last resolution when it has one.
func (j *CapabilityJourney) Records(t *testing.T, block string) []operationstore.Attempt {
	t.Helper()
	ctx := context.Background()
	operation, store := j.Operation(t), recordsOf(j.harness)
	record, err := store.Block(ctx, operation.ID, block)
	if err != nil {
		t.Fatal(err)
	}
	records := []operationstore.Attempt{}
	for number := 1; number <= record.Attempts; number++ {
		attempt, err := store.Attempt(ctx, operation.ID, block, number)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, attempt)
		resolution, found, err := store.LastResolution(ctx, operation.ID, block, number)
		if err != nil {
			t.Fatal(err)
		}
		if found {
			records = append(records, resolution)
		}
	}
	return records
}

func (j *CapabilityJourney) Declaring(objects ...api.Object) {
	j.Service = j.Service.reconfigured(func(c *TestConfig) { c.Compiler = testCompiler{state: diffState(objects...)} })
}

func (p plannedCapability) ProducedInputs(block reconciliation.Block) ([]ProducedInput, error) {
	if consumer, ok := p.Capability.(ProducedInputConsumer); ok {
		return consumer.ProducedInputs(block)
	}
	return nil, nil
}
func (p plannedCapability) ProducedOutputs(block reconciliation.Block) ([]string, error) {
	if producer, ok := p.Capability.(ProducedOutputProvider); ok {
		return producer.ProducedOutputs(block)
	}
	return nil, nil
}
func (p plannedCapability) StageTail(block reconciliation.BlockDefinition) (reconciliation.ObjectRef, bool, error) {
	if tail, ok := p.Capability.(StageTailConsumer); ok {
		return tail.StageTail(block)
	}
	return reconciliation.ObjectRef{}, false, nil
}

func (j *CapabilityJourney) WithMachineDriver(drive func(context.Context, Execution, BlockEvidence, bool) error) {
	j.Service = j.Service.reconfigured(func(c *TestConfig) { c.Options.DriveMachine = drive })
}

func (j *CapabilityJourney) WithPause(pause func(context.Context, time.Duration) error) {
	j.Service = j.Service.reconfigured(func(c *TestConfig) { c.Options.Pause = pause })
}

func OwnFacts(double any, block reconciliation.Block) Facts { return ownFacts(double, block) }

// Prepared plants a before-state into a block's first attempt of an operation,
// as an apply that published it would hold.
func (j *CapabilityJourney) Prepared(t *testing.T, operation, block string, preparation json.RawMessage) {
	t.Helper()
	name, err := reconciliation.FormatNumber(1)
	if err != nil {
		t.Fatal(err)
	}
	target := operation + "/blocks/" + block + "/attempt-" + name + ".json"
	republish(t, j.harness, target, target, func(attempt *operationstore.Attempt) { attempt.Preparation = preparation })
}

// Settled rewrites a block's record of an operation as an apply that
// completed would hold it: the block done.
func (j *CapabilityJourney) Settled(t *testing.T, operation, block string) {
	t.Helper()
	target := operation + "/blocks/" + block + "/state.json"
	republish(t, j.harness, target, target, func(record *operationstore.BlockRecord) { record.State = reconciliation.BlockDone })
}
