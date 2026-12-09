package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/trust"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// BeginInvocation gives concurrent adapters one live execution scope. Its release
// runs only after every adapter has settled; the scope never enters durable intent.
type BeginInvocation func(context.Context) (context.Context, func())

// ContextIdentity names the context a lifecycle read resolved. Mode is the
// context record's mode, which a lifecycle read admits only while it is ready;
// status reports it and no capability reads it.
type ContextIdentity struct {
	Name        string
	OwnershipID string
	Revision    string
	Mode        string
	Incarnation string
}

type InputCapacity struct {
	Selections, SelectionLimit int
	Revisions, RevisionLimit   int
}

// View reads operation facts under the store's shared lock.
type View interface {
	Identity() ContextIdentity
	// MutationLease samples the exclusive lease without waiting and returns verified holders when recorded.
	MutationLease(context.Context) (bool, []contexts.Holder, error)
	Inputs() desiredstate.Sources
	Revision(context.Context, string) (desiredstate.Sources, error)
	Controller() prerequisites.StorageView
	Evidence() []byte
	InputCapacity(context.Context) (InputCapacity, error)
	Operations() operationstore.Area
	// Logs is the context's operation log area, outside the store: written
	// only inside a transaction, and read by every view.
	Logs() operationstore.Area
}

// RunView is what a bounded operation outside the lifecycle reads. It adds
// exactly two things an inspection has no use for: the controller's
// tool areas, which the adapter call runs against, and a writable area
// holding what that adapter printed, in run files it opens itself.
// Neither is desired state, ownership or a continuation cursor, so a bounded
// run still registers no operation.
type RunView interface {
	View
	Runs() operationstore.Area
	// OpenRun makes room among the newest runs, removing the oldest no live run holds, then creates the
	// next run's file exclusively, numbered past the highest, and hands its lock to hold. It returns that
	// file's path in the area. A failure leaves no file it created.
	OpenRun(ctx context.Context, hold *RunHold) (string, error)
}

// Transaction adds the publications an operation performs. The context lease
// lasts for the callback; shared reservations and controller publications take
// short root locks and revalidate the operation's admitted snapshot.
type Transaction interface {
	View
	PublishEvidence(context.Context, []byte) error
	// Bind records this context's controller relationship on the prepared host.
	// A first apply establishes it; every later one revalidates exactly it.
	Bind(context.Context, string, evidence.InstalledHostIdentity) error
	Reserve(context.Context, []infrastructureservices.HostReservation) error
	Claim(context.Context, infrastructureservices.HostReservation) error
	ReleaseReservations(context.Context) error
	ReproveReservations(ctx context.Context, check func([]infrastructureservices.HostReservation) error, releasing func(infrastructureservices.HostReservation) bool) error
	// ClientArea opens the shared host area one exact client closure a context
	// selects is published into, creating and attributing it under a durable
	// reservation. A sealed area reopens read-only.
	ClientArea(context.Context, string) (prerequisites.BundleArea, error)
	// SealClientArea makes that closure immutable after its complete tree is
	// verified and durable, and records it on this context's binding.
	SealClientArea(context.Context, string) error
	// RetireToolAreas ends a successful controller stage: this context's
	// binding names the area it proved, or none, and every sealed area no
	// binding names is retired.
	RetireToolAreas(context.Context, string) error
	// RetainDependencies records the tool sources a controller stage froze,
	// before it installs them.
	RetainDependencies(context.Context, []prerequisites.DependencySource) error
	// Secrets lends this context's secret area to one caller at a time, under
	// the lock and lease the transaction already holds, so produced material
	// is published and withdrawn inside the transaction that records it. The
	// area expires when the callback returns; only Secrets interprets it.
	Secrets(context.Context, func(secretstore.Context, secretstore.Area) error) error
}

type Workspace interface {
	ReadHistory(context.Context, string, string, func(ContextIdentity, contexts.SelectionHistory, operationstore.Area, JournalRead) error) error
	ReadLifecycle(context.Context, string, func(View) error) error
	RunLifecycle(context.Context, string, func(RunView) error) error
	MutateLifecycle(context.Context, string, func(Transaction) error) error
	AwaitLifecycle(context.Context, string, func(Transaction) error) error
}

type Compiler interface {
	Compile(context.Context, desiredstate.Sources) (*compilation.State, *compilation.Report, error)
}

// SecretBinder freezes confidential material before registration. A binding an
// operation names is released only after a completed destroy no longer needs
// it; one a registration that provably did not happen created is released at
// once, and one no operation names is released after the context's next
// registration or by its next destroy. Bindings lists identities only, so the
// engine can tell those bindings apart without reading any material.
//
// ReadCurrent serves a bounded run or consumer instead: it reads the current
// versions in one keyring session and binds nothing, so a bounded call leaves
// no binding or identity reservation behind and nothing for a collection to
// release.
//
// Produce and Withdraw work only through the area a transaction lends, so what
// a block produced enters custody before that block is recorded done, and a
// completed removal withdraws all of it inside the transaction that records it.
type SecretBinder interface {
	Bind(context.Context, custody.BindRequest) (secretstore.Binding, error)
	Reopen(context.Context, custody.BindingRequest) ([]secretstore.BoundMaterial, error)
	ReadCurrent(context.Context, custody.ReadCurrentRequest) ([]secretstore.BoundMaterial, error)
	Release(context.Context, custody.BindingRequest) (bool, error)
	Bindings(context.Context, custody.BindingsRequest) ([]string, error)
	Produce(context.Context, secretstore.Context, secretstore.Area, custody.ProduceRequest) ([]secretstore.Produced, error)
	Holds(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (bool, error)
	HeldProduced(context.Context, custody.ReadProducedRequest) ([]secretstore.Produced, error)
	HeldProducedInArea(context.Context, secretstore.Context, secretstore.Area) ([]secretstore.Produced, error)
	WithdrawBlocks(context.Context, secretstore.Context, secretstore.Area, []string) (bool, error)
	ReadProducedInArea(context.Context, secretstore.Context, secretstore.Area, string, string) (secretstore.ProducedMaterial, bool, error)
	ReadProduced(context.Context, custody.ReadProducedRequest) (secretstore.ProducedMaterial, bool, error)
	Rebind(context.Context, custody.RebindRequest) (secretstore.Binding, error)
	Pins(context.Context, custody.PinsRequest) (custody.Pins, error)
	PinsInArea(context.Context, secretstore.Context, secretstore.Area) (custody.Pins, error)
}

type SecretLeafUpdater interface {
	SecretLeaves(reconciliation.Block) ([]string, error)
	Update(context.Context, Execution) (Result, error)
	ObserveUpdate(context.Context, Execution) (Observation, error)
	RemovalLeaves(reconciliation.Block) ([]string, error)
}

type SecretUpdateReader interface {
	UpdateReads(block reconciliation.Block, effect bool) (map[string][]secrets.Part, error)
}

type SecretClassifier interface {
	SecretClasses(reconciliation.Block) (secrets.Classes, error)
}

type SecretReferencer interface {
	SecretReferences(reconciliation.Block) ([]string, error)
}

type HostIdentity interface {
	Identity(context.Context) (evidence.InstalledHostIdentity, error)
}

type ControllerHostKeys interface {
	SSHHostKeys(context.Context) ([]trust.HostKey, error)
}

// AutomationIdentity is the content identity of the embedded automation and
// dependency catalog this executable would run. Attempts record it; execution
// support is proved independently against the saved implementation contracts.
type AutomationIdentity interface {
	CatalogDigest() string
}

// ExecutionGuard reports an unpublished runtime as ErrRuntimeUnavailable.
type ExecutionGuard interface {
	WithPython(context.Context, prerequisites.Runtime, func(prerequisites.PythonLaunch) error) error
}

// RuntimePresence lets an operation refuse an unpublished runtime before it
// registers rather than at its first launch.
type RuntimePresence interface {
	Published(context.Context, prerequisites.Runtime) (bool, error)
}

// RuntimeRebuilder republishes a missing runtime from the wheel cache alone;
// ErrRuntimeUnavailable means only setup can prepare it.
type RuntimeRebuilder interface {
	Rebuild(context.Context, prerequisites.Runtime) error
}

// SetupReader reads the controller setup record without writing anything.
type SetupReader interface {
	ReadSetup(context.Context) (prerequisites.SetupView, error)
}

// RuntimeLock identifies the runtime lock this build embeds.
type RuntimeLock struct {
	Digest      string
	AnsibleCore string
}

// Capability is one domain's lifecycle implementation. It plans its own blocks
// and owns what their completion, readiness, quiescence and absence mean; it
// never schedules another domain's work or writes lifecycle state.
type Bounded interface {
	RunBound(reconciliation.BlockDefinition) (Bound, error)
}

type Capability interface {
	Plan(context.Context, PlanInput) (CapabilityPlan, error)
	// Claimed lists, independently of planning, the identities of the selected
	// objects it realizes, by its blocks or by a rule that needs none.
	Claimed(api.Catalog) []string
	// Removal reads one frozen block as the removal of what it created. It is
	// part of the port rather than an optional extra, because a block left out
	// would be removed under the authorization its apply acknowledged instead
	// of the authorization removing it needs.
	Removal(context.Context, reconciliation.Block) (Removal, error)
	// Facts reads one frozen block's host links and removal phase; a destroy freezes what it derives from them.
	Facts(reconciliation.Block) (Facts, error)
	Apply(context.Context, Execution) (Result, error)
	// Observe reads a frozen apply block without effects. Completed means an
	// answering read proved the frozen request present. Readiness is separate.
	Observe(context.Context, Execution) (Observation, error)
	// Quiescent reports whether what this block owns is still in use. It is
	// part of the port rather than an optional extra, so a capability cannot be
	// silently left out of the gate that protects a live environment.
	Quiescent(context.Context, Probe) (Quiescence, error)
	Destroy(context.Context, Execution) (Result, error)
	// ObserveRemoval reads a frozen block of a destroy, read-only, and reports
	// the state of the removal: completed when the removal's own postcondition
	// holds, no-effect when the target still shows everything the removal
	// takes back, partial when part of that remains and is this context's own,
	// and unknown otherwise. It is separate from Observe because a target the
	// apply realized is the removal's absence of effect, and what a removal
	// keeps by design proves nothing against it. A successful read that cannot
	// tell the removal's postcondition from a target it could not read reports
	// inconclusive, never completed or no-effect; a failed read stays unknown.
	ObserveRemoval(context.Context, Execution) (Observation, error)
	ValidateEvidence(reconciliation.Block, reconciliation.Verb, json.RawMessage) error
	// FieldCoverage names the authored fields this binding observes, proves or leaves unread.
	FieldCoverage() []FieldCoverage
	// Unresolved says, with its closed cause and subject, why an observation of
	// a frozen block proved nothing, from only the evidence it recorded, for the
	// verb the operation froze. owned lists the lineage's blocks for a block of
	// an unfinished additive apply and is nil otherwise. It reports false for
	// evidence it cannot explain, and always for a capability that records none
	// that can stay unknown; it is on the port so no capability is silently
	// left on the engine's general reason.
	Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []OwnedBlock) (Unresolved, bool)
	// Contract declares the binding's role, constants and faces; the
	// composition guard refuses one that disagrees with its methods.
	Contract() capability.Contract
}

// AddonObjectInventory reports owned objects from completion records without live reads.
type AddonObjectInventory interface {
	OwnedClusterObjects(reconciliation.Block, json.RawMessage) []AddonClusterObject
}

// Keeper preserves another block's produced material before removal deletes
// the copy it left, such as a kubeconfig in an installer's work area. Keeps
// names the entry and Keep reads the copy. The engine stores it as unproved
// before removal when custody has no entry (D124).
type Keeper interface {
	Keeps(reconciliation.Block) (KeptEntry, bool, error)
	Keep(context.Context, Execution) (KeptCopy, error)
}

type KeptState string

const (
	KeptAbsent      KeptState = "absent"
	KeptOffered     KeptState = "offered"
	KeptUnofferable KeptState = "unofferable"
)

type KeptCopy struct {
	State        KeptState
	Produced     []Produced
	Path, Reason string
}

type ProvingClaimer interface {
	ProvedClaim(contextName string, block reconciliation.Block, evidence json.RawMessage) (infrastructureservices.HostReservation, bool, error)
}

// KeptEntry is the custody entry a kept copy enters: the block that captures
// it when its effect is proved, and the output's name.
type KeptEntry struct {
	Block string
	Name  string
}

// MachineStartPower observes an exact substrate target without changing the machine,
// its provider or the workspace. Only positive off or native absence admits it.
type MachineStartPower interface {
	StartPowerSecrets(reconciliation.Block) ([]string, error)
	StartPower(context.Context, Probe) (Quiescence, error)
}

// PowerContainment names the cluster whose node Machines contain a Machine's power, or none.
type PowerContainment interface {
	PowerContainer(reconciliation.Block) (reconciliation.ObjectRef, error)
}

type Locus struct {
	Machine      string
	Methods      []string
	GuardsOthers bool
	Whole        bool
}

// RemovalLoci opts in only a part whose effect lives on the Machine its locus
// names or on its host, and whose next apply refuses, never adopts, what a
// relaxed part leaves there.
type RemovalLoci interface {
	Loci(reconciliation.Block) []Locus
	Relax(ctx context.Context, block reconciliation.Block, method, machine string) (Removal, error)
}

// HostedAbandonment names a guest's provider host, or none for the controller;
// a guest is abandoned only beside that host.
type HostedAbandonment interface {
	AbandonHost(reconciliation.Block) (host string, guest bool, err error)
}

func offeredRelaxations(capability Capability, block reconciliation.Block) (bool, bool) {
	loci, has := capability.(RemovalLoci)
	if !has {
		return false, false
	}
	relaxes, abandons := false, false
	for _, locus := range loci.Loci(block) {
		relaxes = relaxes || slices.Contains(locus.Methods, EraseMetadataClear) || slices.Contains(locus.Methods, EraseRetain)
		abandons = abandons || slices.Contains(locus.Methods, Abandon)
	}
	return relaxes, abandons
}

func OffersRelaxation(capability Capability, block reconciliation.Block, machine, method string) bool {
	loci, has := capability.(RemovalLoci)
	return has && slices.ContainsFunc(loci.Loci(block), func(locus Locus) bool {
		return locus.Machine == machine && slices.Contains(locus.Methods, method)
	})
}

type RecordedRemoval interface {
	RecordedShape(reconciliation.Block, RemovalRecords) (reconciliation.Recorded, error)
	ShapedRemoval(context.Context, reconciliation.Block, reconciliation.Recorded) (Removal, error)
}

type RemovalRecords struct {
	State           reconciliation.BlockState
	Completed       bool
	Previous        json.RawMessage
	Dependents      []BlockEvidence
	Preparations    []json.RawMessage
	RemovalAttempts []RemovalAttempt
}

type RemovalAttempt struct {
	Code     string
	Prepared bool
}

type HostFate string

const (
	HostsKept     HostFate = "kept"
	HostsBlanked  HostFate = "blanked"
	HostsReleased HostFate = "released"
)

type KeptVerdict string

const (
	KeptAdmitted KeptVerdict = "admitted"
	KeptRefused  KeptVerdict = "refused"
)

type KeptHostAnswer struct {
	Verdict KeptVerdict
	Reason  string
}

func AdmittedOnKeptHosts() KeptHostAnswer { return KeptHostAnswer{Verdict: KeptAdmitted} }

func RefusedOnKeptHosts(reason string) KeptHostAnswer {
	if reason == "" {
		return AdmittedOnKeptHosts()
	}
	return KeptHostAnswer{Verdict: KeptRefused, Reason: reason}
}

func (a KeptHostAnswer) Refusal() string {
	switch {
	case a.Verdict == KeptAdmitted && a.Reason == "":
		return ""
	case a.Verdict == KeptRefused && a.Reason != "":
		return a.Reason
	}
	return "its capability gave no closed answer for its kept hosts"
}

type KeptHostAnswerer interface {
	KeptHostsRefusal(block reconciliation.Block, records RemovalRecords, fate HostFate) KeptHostAnswer
}

type KeptHostRemoval interface {
	KeptHostAnswerer
	KeptHostsRemoval(context.Context, reconciliation.Block) (Removal, error)
}

type RootDiskReset interface {
	RootResetSecrets(reconciliation.Block) ([]string, error)
	RootResetRefusal(reconciliation.Block) string
	ResetRootDisk(context.Context, RootReset) (reconciliation.Outcome, reconciliation.EffectState, error)
	ObserveRootDisk(context.Context, RootReset) (reconciliation.EffectState, error)
}

type RootReset struct {
	Execution
	Removal  string
	Step     string
	Recorded json.RawMessage
	Record   func(context.Context, json.RawMessage) error
}

type RemovalUnregisterer interface {
	Unregistered(context.Context, reconciliation.Block) (Removal, bool, error)
}

type Hosts interface {
	Hosts(reconciliation.Block) ([]capability.HostUse, error)
}

type SurvivorCleanup interface {
	CleansSurvivors(reconciliation.Block) ([]string, error)
}

type RetainedRootRelease interface {
	ReleasesRetainedRoots(reconciliation.Block) (bool, error)
}

type HostCoverage interface {
	Coverage(reconciliation.Block) string
}

// HostRetirement proves a plan contains a terminal release for an installed
// host whose substrate and disks remain. The terminal block still must verify
// its own receipts before releasing any claims.
type HostRetirement interface {
	RetiresHost(terminal, dependent reconciliation.Block, machine string) bool
}

type RemovalPrerequisites interface {
	RemovalPrerequisites(reconciliation.Block) ([]Unremovable, error)
}

type Unremovable struct {
	Kind, Object, Field string
	Reason, Remedy      string
}

type MachineDeletion interface {
	DeletesMachine(reconciliation.Block) bool
}

type MachineRelease interface {
	ReleasesMachine(reconciliation.Block) bool
}

type DiskRereading interface {
	RereadRefusal(reconciliation.Block, RemovalRecords) string
}

// SharedClaimer names the shared host reservations one frozen block plans.
type SharedClaimer interface {
	SharedClaims(reconciliation.Block) ([]infrastructureservices.HostReservation, error)
}

type HostedConsumer interface {
	HostObject(reconciliation.Block) (reconciliation.ObjectRef, error)
}

type HostRelation = machine.HostRelation

const (
	Realizes = machine.Realizes
	Claims   = machine.Claims
	Prepares = machine.Prepares
	RunsOn   = machine.RunsOn
	NodeOf   = machine.NodeOf
)

type HostLink struct {
	Machine  string
	Relation HostRelation
}

// Facts is what one frozen block declares about its hosts and the phase of its
// removal (state-reconciliation.md "Capability contract"). Bound says its
// effect leaves with its runs-on Machines and stays on its other hosts;
// PreStopRemoval only for an inverse no other block's inverse or retirement reads.
type Facts struct {
	Hosts            []HostLink
	Bound            bool
	OnlineRemoval    bool
	PreStopRemoval   bool
	OnlineRetirement []string
	KeptOnline       bool
	OnlineKept       []string
	OnKept           KeptDeclaration
	Outputs          []ProducedOutput
}

type ProducedOutput struct {
	Name     string
	Location string
}

type KeptDeclaration struct {
	Mode   string
	Reason string
}

const NoKeptRemoval = "it states no removal of its own on a Machine that stays"

func KeptAs(mode string) KeptDeclaration { return KeptDeclaration{Mode: mode} }

func RefusedWhileKept(reason string) KeptDeclaration {
	return KeptDeclaration{Mode: reconciliation.OnKeptRefuses, Reason: reason}
}

func (f Facts) Of(relation HostRelation, machine string) Facts {
	f.Hosts = append([]HostLink{{Machine: machine, Relation: relation}}, f.Hosts...)
	return f
}

func LinkHosts(relation HostRelation, machines []string) []HostLink {
	links := make([]HostLink, 0, len(machines))
	for _, machine := range machines {
		links = append(links, HostLink{Machine: machine, Relation: relation})
	}
	return links
}

func (f Facts) Machines(relation HostRelation) []string {
	var machines []string
	for _, link := range f.Hosts {
		if link.Relation == relation {
			machines = append(machines, link.Machine)
		}
	}
	return machines
}

type SurvivingConsumer struct {
	Consumer reconciliation.ObjectRef
	Provider reconciliation.ObjectRef
	Machine  string
}

// Removal describes inverse effects and authorization, deliberately excluding
// identity, request and digests so planning cannot change what is removed.
type Removal struct {
	Description   string
	Impacts       []string
	Groups        []reconciliation.Group
	ReplaySafe    bool
	Effects       []reconciliation.LocatedEffect
	TakesNoAction bool
	Recorded      *reconciliation.Recorded
	Reads         bool
}

// Probe reads quiescence without mutation, attempt, log or before-state hooks.
type Probe struct {
	Admission        bool
	PreviousEvidence json.RawMessage
	// ApplyOperation remains stable across context renames and replacement removals.
	ApplyOperation string
	// ApplyProved follows Execution.ApplyProved; probes never refresh that identity.
	ApplyProved []BlockEvidence
	// ApplyPreparations follows Execution.ApplyPreparations, so a probe reads
	// an effect the original apply prepared and may still have in flight.
	ApplyPreparations []json.RawMessage
	// Context names the removal's current context for stop commands and adapter jobs.
	Context          string
	Block            reconciliation.Block
	Launch           prerequisites.PythonLaunch
	Material         map[string]secrets.Material
	RetiredWithHosts bool
	LendProduced     func(context.Context, ProducedInput) (secrets.Material, error)
	Relaxations      map[string][]string
	Consumers        []SurvivingConsumer
	Machines         []string
}

// Execution presents a read-only adapter call without effect-attempt hooks.
func (p Probe) Execution() Execution {
	return Execution{Admission: p.Admission, PreviousEvidence: p.PreviousEvidence, ApplyOperation: p.ApplyOperation, ApplyProved: p.ApplyProved, ApplyPreparations: clonedPreparations(p.ApplyPreparations), Context: p.Context, Block: p.Block, Launch: p.Launch, Material: p.Material, RetiredWithHosts: p.RetiredWithHosts, LendProduced: p.LendProduced, Relaxations: p.Relaxations}
}

// QuiescenceState is what a probe proved about one block's targets.
const (
	// Quiescent means nothing this block owns is in use, so removing it
	// interrupts nothing.
	Quiescent = "quiescent"
	// Live means something it owns is in use.
	Live = "live"
	// Unproved means the probe could not tell. It is treated as live, because
	// an environment that cannot prove it is idle is never assumed to be.
	Unproved = "unproved"
)

// Quiescence is one block's answer. Reason says what is in use, Stop is the
// command that ends it, and Refusal is the catalog stop of a refusal by design,
// reported when every finding of the gate names it.
type Quiescence struct {
	State   string
	Reason  string
	Stop    string
	Remedy  string
	Refused bool
	Repeats bool
	Refusal diagnostics.Stop
	// Unanswered marks an unproved reading whose host did not complete it, so a later reading may prove it.
	Unanswered bool
}

// Settled reports the one state that admits removal.
func (q Quiescence) Settled() bool { return q.State == Quiescent }

// CapabilityBinding is one implementation this executable offers for one API
// kind. Several capabilities may realize the same kind through different
// implementations, so a binding, not a kind alone, identifies one of them.
// Bindings of one Family, empty meaning the kind, are alternatives.
type CapabilityBinding struct {
	Kind           string
	Implementation string
	Family         string
}

// NeedDeclarer names every class of need the capability's blocks emit; every
// production capability is one (TestEveryProductionCapabilityDeclaresItsNeedClasses).
type NeedDeclarer interface {
	NeedClasses() []reconciliation.NeedClass
}

// CapabilityResolver is the immutable set of capabilities this executable
// offers, in canonical API-kind order. Bindings names what it can realize so
// the engine neither hard-codes a kind nor discovers one at runtime.
type CapabilityResolver interface {
	Bindings() []CapabilityBinding
	Resolve(kind, implementation string) (Capability, bool)
	// Agree refuses a binding whose declared contract disagrees with its role, faces and methods.
	Agree() error
}

// UnsupportedReporter lets a capability refuse what it cannot realize without
// planning it, naming each object, why and what the operator changes. A
// capability that realizes everything it is given omits it.
type UnsupportedReporter interface {
	Unsupported(*compilation.State) []Refusal
}

type CoverageClass string

const (
	CoverageObserved   CoverageClass = "observed"
	CoverageProved     CoverageClass = "proved"
	CoverageUnobserved CoverageClass = "unobserved"
)

type FieldCoverage struct {
	Kind   api.Kind
	Path   string
	Class  CoverageClass
	Reason string
	Check  string
	// SelectedBy names the reference that selects the proved entry of a named list.
	SelectedBy string
	// WholeSet proves the set of values without associating values with entry names.
	WholeSet bool
	// EveryEntry proves the named field separately for each declared entry.
	EveryEntry bool
	// ExplicitAddress requires a non-wildcard address before a probe can prove that field.
	ExplicitAddress bool
}

type ProjectionHolder struct {
	Kind  api.Kind
	Name  string
	Field string
}

type Projection struct {
	Kind     api.Kind
	Name     string
	Observed api.Value
	Notes    []string
	Holder   *ProjectionHolder
}

type Projector interface {
	Project(applied api.Catalog, block reconciliation.Block, evidence, projected json.RawMessage) ([]Projection, error)
}

type Discoverer interface {
	Discovers() []api.Kind
}

type Carrier interface {
	Carries(api.Catalog) map[string][]string
}

type NothingLive interface {
	RecordProves(BlockEvidence) bool
}

type ClientToolConsumer interface {
	ClientTools(reconciliation.Block) []string
}

// ToolLocator is the controller stage capability's answer to every other block
// of its plan: where the closure its frozen block proved published one
// executable on this host. The engine hands it what that block proved in the
// apply whose effects the asking operation runs over, unread, because only
// that capability knows what its evidence names, so a block reaches its own
// context's closure through the stage block the plan froze and through
// nothing else.
type ToolLocator interface {
	LocateTool(context.Context, prerequisites.StorageView, reconciliation.Block, BlockEvidence, evidence.InstalledTool) (string, error)
}

type ProvedClientReader interface {
	ProvedClients(reconciliation.Block, BlockEvidence) []ProvedClient
}

// DeltaAdmitter admits a block an additive apply adds beside its lineage.
type DeltaAdmitter interface {
	AdmitAdded(lineage reconciliation.Plan, added reconciliation.Block) error
}

type AddedObject struct {
	Kind, Name string
	Paths      [][]string
}

type AdditionAnswer struct {
	Never   bool
	Objects []AddedObject
}

type AdditionAnswerer interface {
	Addition(reconciliation.Block) AdditionAnswer
}

type ApplyOnlyMaterial interface {
	ReadsMaterialOnlyInApply(reconciliation.Block) bool
}

type OwnedBlock struct {
	Operation string
	Block     reconciliation.Block
}

// Unresolved is why one effect's outcome stayed unknown, in the operator's
// terms: the foreign object, named, the target that could not be read, with
// its host or endpoint, or the listener with nothing of the target behind it.
// Remedy is what the operator does before repeating the verb, which then
// observes the effect again. Cause is the closed kind of unknown and Subject
// the target it names, with its host.
type Unresolved struct {
	Cause   UnknownKind
	Subject string
	Reason  string
	Remedy  string
}

// OperationStore is the durable record set one operation publishes through.
// Composition binds it to the Workspace-held area for each invocation.
type OperationStore interface {
	RegisteredRevisions(context.Context) ([]string, error)
	CapacityUsage(context.Context) (operationstore.Capacity, error)
	RoomFor(context.Context, reconciliation.Verb) (bool, error)
	AdmitApplyCapacity(context.Context, operationstore.Operation, reconciliation.Plan, bool) error
	Index(context.Context) (operationstore.Index, error)
	// ClaimAdding creates a fresh apply's operation directory, empty, before it
	// binds anything, once the area admits the plan it will register and the
	// lineage of the predecessor named last; Register then fills it.
	ClaimAdding(context.Context, string, reconciliation.Plan, string, string) error
	// Claimed names every operation directory. Only a reclaim removes one,
	// so a directory added since a listing was taken proves a newer claim.
	Claimed(context.Context) ([]string, error)
	// Reclaim removes every operation directory that holds nothing, which a
	// claim that never registered leaves, and names those it removed.
	Reclaim(context.Context) ([]string, error)
	// Idle names the directories a reclaim would remove now, removing none.
	Idle(context.Context) ([]string, error)
	// Started reports whether an operation directory lists a block record.
	Started(context.Context, string) (bool, error)
	Register(context.Context, operationstore.Operation, reconciliation.Plan) (operationstore.Operation, error)
	RegisterUpdate(context.Context, operationstore.Operation, reconciliation.Plan) error
	ReadOperation(context.Context, string) (operationstore.Operation, error)
	ReadIndexedOperation(context.Context, []byte) (operationstore.Operation, error)
	ReadPlan(context.Context, string) (reconciliation.Plan, error)
	Compact(context.Context, operationstore.Compaction) (bool, error)
	Summary(context.Context) (operationstore.HistorySummary, bool, error)
	UpdateOperation(context.Context, operationstore.Operation) error
	AdmitStatusUpdate(context.Context, string) error
	BlockStates(context.Context, string, reconciliation.Plan) (reconciliation.BlockStates, error)
	Block(context.Context, string, string) (operationstore.BlockRecord, error)
	LostBlockRecords(context.Context, string, reconciliation.Plan) ([]string, error)
	Attempt(context.Context, string, string, int) (operationstore.Attempt, error)
	AttemptHistory(context.Context, string, string) (operationstore.BlockHistory, error)
	AdmitAttempt(context.Context, operationstore.Operation, reconciliation.Plan, string, bool) (func(), error)
	StartAttempt(context.Context, string, string, operationstore.Build) (int, error)
	RecordPreparation(context.Context, string, string, int, json.RawMessage) error
	CompleteAttempt(context.Context, string, string, int, reconciliation.Outcome, reconciliation.EffectState, reconciliation.BlockState, json.RawMessage, ...operationstore.Warning) error
	CompleteAttemptWithFailure(context.Context, string, string, int, reconciliation.Outcome, reconciliation.EffectState, reconciliation.BlockState, json.RawMessage, *operationstore.ObservationFailure) error
	LastAttempt(context.Context, string, string) (int, error)
	StartResolution(context.Context, string, string, int, operationstore.Build, bool) (int, error)
	LastResolution(context.Context, string, string, int) (operationstore.Attempt, bool, error)
	RootResets(context.Context, string, string) ([]operationstore.RootReset, error)
	RecordRootReset(context.Context, string, string, string, string, json.RawMessage) error
	CompleteResolution(context.Context, string, string, int, int, reconciliation.Outcome, reconciliation.EffectState, reconciliation.BlockState, json.RawMessage, *operationstore.ObservationFailure) error
	RollForward(context.Context, string, string) (reconciliation.BlockState, bool, error)
	RenewProofWindow(context.Context, string, string, int, []string) (bool, error)
	OpenLog(context.Context, string) (*operationstore.Log, error)
	OpenAdapterOutput(context.Context, string) *operationstore.AdapterOutput
	LogPaths(context.Context, string, reconciliation.Plan) ([]string, error)
	LogDirectory(string) string
	AttemptActivity(ctx context.Context, id, block string, attempt int) (operationstore.AttemptActivity, error)
	ReadPowerIntents(context.Context) (operationstore.PowerIntents, error)
	PublishPowerIntents(context.Context, operationstore.PowerIntents) error
}

type recordReader interface {
	Index(context.Context) (operationstore.Index, error)
	ReadOperation(context.Context, string) (operationstore.Operation, error)
	ReadPlan(context.Context, string) (reconciliation.Plan, error)
	BlockStates(context.Context, string, reconciliation.Plan) (reconciliation.BlockStates, error)
	Block(context.Context, string, string) (operationstore.BlockRecord, error)
	Attempt(context.Context, string, string, int) (operationstore.Attempt, error)
	LastResolution(context.Context, string, string, int) (operationstore.Attempt, bool, error)
	RootResets(context.Context, string, string) ([]operationstore.RootReset, error)
}

type decisionRecords interface {
	recordReader
	Claimed(context.Context) ([]string, error)
	Idle(context.Context) ([]string, error)
	Started(context.Context, string) (bool, error)
	LostBlockRecords(context.Context, string, reconciliation.Plan) ([]string, error)
}

type decisionPlanner interface {
	planSelected(context.Context, View, *compilation.State, ownersOf) (reconciliation.Plan, error)
	planFrom(context.Context, View, *compilation.State, *reconciliation.PreparationScope, []string) (reconciliation.Plan, capabilityBinding, error)
	planFromEvidence(context.Context, View, *compilation.State, *reconciliation.PreparationScope, ownersOf, []string) (reconciliation.Plan, capabilityBinding, error)
	pendable(context.Context, View, *compilation.State, reconciliation.Selection, bool, []reconciliation.BlockDefinition) ([]string, error)
	planInput(View, *compilation.State, string, *reconciliation.PreparationScope) PlanInput
	refuseUnsupported(*compilation.State, *reconciliation.PreparationScope) error
	refuseUnremovable(reconciliation.Plan) error
	refuseUnfitRemoval(context.Context, reconciliation.Plan) error
	freshDestroy(context.Context, string, operationstore.Executable, string, removalScope, bool) (operationPlan, error)
	computePhases(reconciliation.Plan) removalPhases
	proveEffects(context.Context, reconciliation.Plan, removalPhases, operationstore.Operation) error
	entryTargets(context.Context, View, operationPlan) ([]reconciliation.Block, error)
	takeBackScope(context.Context, string, stagedFloor, liveState) ([]string, keptAnswer, error)
	exitFrom(context.Context, string, stagedFloor, liveState, error) error
	keptChanges(string, reconciliation.Plan, []reconciliation.BlockChange) (string, reconciliation.Stage)
	refuseKeptReads(string, string, lineage, reconciliation.Plan, []string) error
	addedSecrets(reconciliation.Plan, capabilityBinding) (capabilityBinding, error)
	automaticScope(context.Context, View, reconciliation.Selection) (*reconciliation.PreparationScope, []string, error)
	admitPreparation(reconciliation.PreparationScope) (*reconciliation.PreparationScope, error)
	preparationRetry(string, string, ...string) string
}

type decisionProofs interface {
	proveLineageContracts(lineage) error
	proveExecution(context.Context, View, operationstore.Operation, reconciliation.Plan, reconciliation.BlockStates) executionProof
	verifyRemovalHost(context.Context, View) error
	verifyContinuation(context.Context, View, operationstore.Operation, executionProof, *approved) error
	proveKeptContracts(context.Context, recordReader, reconciliation.Plan, operationstore.Operation) error
	custodyProved(context.Context, View, lineage, reconciliation.Plan) error
	restoreProved(context.Context, View, lineage, reconciliation.Plan, reconciliation.Plan) error
}

type adminExecution interface {
	approvedRuntime(context.Context) (approved, error)
	withPython(context.Context, approved, func(prerequisites.PythonLaunch) error) error
	objectEvidenceAt(context.Context, View, string, string, ownersOf) ([]BlockEvidence, error)
	applyDependencies(context.Context, recordReader, string, string) ([]BlockEvidence, error)
	locateTool(context.Context, recordReader, prerequisites.StorageView, string, operationstore.Operation, reconciliation.Plan, evidence.InstalledTool) (string, error)
	publishProduced(context.Context, Transaction, reconciliation.Block, []Produced, bool) error
}

// OperationStoreFactory opens the record set over one held records area and
// the log area beside it, once per invocation.
type OperationStoreFactory func(records, logs operationstore.Area) OperationStore

type PlanPresenter interface {
	PresentLifecyclePlan(context.Context, PlanResult) error
}

type ProgressReporter interface {
	ReportProgress(context.Context, ProgressEvent)
	// ReportLogLocation names where this operation writes, before its first
	// effect, so an operator can follow the work as it happens.
	ReportLogLocation(context.Context, LogLocation)
}

// LogLocation is an invocation's host path, context, and operation or run.
type LogLocation struct {
	Path      string
	Context   string
	Operation string
	Run       string
}

// ContextPaths names where a context keeps content, warning on a path it cannot stat.
type ContextPaths interface {
	Paths(ctx context.Context, name string) ([]ContextPath, []diagnostics.Diagnostic, error)
}

type Clock interface {
	Now() time.Time
}

// PlanInput is the pure input a capability plans from. It carries no host
// credential material or live endpoint observations, so planning stays read-only.
type PlanInput struct {
	// AppliedEvidence reads the locked view's opaque lineage for its owner's validation.
	AppliedEvidence func(context.Context, string, string) ([]BlockEvidence, error)
	Preparation     *reconciliation.PreparationScope
	Verb            reconciliation.Verb
	Context         ContextIdentity
	State           *compilation.State
	Controller      string
	Derived         *Derivations
	Pendable        []string
}

// CapabilityPlan is what one capability contributes to an operation: its
// blocks, the exclusive host resources they claim and the Secret declarations
// their execution needs bound. Reservations are its blocks' claims on the
// controller, which the operation publishes; SSHReservations are its blocks'
// claims on SSH hosts, which planning compares within this context alone.
// Warnings are preview rows a fresh plan shows and never stores.
type CapabilityPlan struct {
	Definitions     []reconciliation.BlockDefinition
	Reservations    []infrastructureservices.HostReservation
	SSHReservations []SSHReservation
	Secrets         []string
	Warnings        []diagnostics.Diagnostic
	Pending         []reconciliation.BlockDefinition
}

// SSHReservation is one block's claim on the SSH host its placement names,
// qualified by that host's Machine and the SSH address and port the placement
// connects to, which name the host itself. It is never published, because two
// contexts targeting one SSH host are not coordinated.
type SSHReservation struct {
	Machine       string
	Address       string
	Port          int
	KnownHostsRef string
	Installed     bool
	Reservation   infrastructureservices.HostReservation
}

// Execution lends bounded material for one frozen attempt and clears it afterward.
type Execution struct {
	Admission      bool
	MachineStopped func(context.Context, string) (bool, error)
	// ReleaseHosts ends the step's own hold of its on Machines, returning them as found now.
	ReleaseHosts     func(context.Context, []string) error
	LendProduced     func(context.Context, ProducedInput) (secrets.Material, error)
	PreviousEvidence json.RawMessage
	ApplyRegistered  string
	Operation        string
	// ApplyOperation is the original persisted apply operation ID, including
	// during destruction and read-only resolution. A provider may derive a
	// stable native identity from it and its frozen object identity. Context
	// names and the current destroy operation are not identity inputs.
	ApplyOperation string
	// Context scopes diagnostics and adapter jobs to this operation's context; it is not frozen.
	Context     string
	OwnershipID string
	Incarnation string
	// Continuation is the exact command that continues this apply, bound to
	// its context and carrying every token its frozen plan consumes; empty
	// for a destroy, a resolution and a probe, whose next command depends on
	// what the whole run settles. It is never part of what the block froze,
	// and nothing persists it.
	Continuation string
	Attempt      int
	Resolution   int
	Block        reconciliation.Block
	Launch       prerequisites.PythonLaunch
	Material     map[string]secrets.Material
	Pinned       map[string]secrets.Material
	// Proved is what each block this apply attempt's block depends on durably
	// proved in this operation, read from the record that settled it, its
	// last attempt or that attempt's last resolution, and handed over unread.
	// A capability decodes it only through the owner of that evidence, which
	// composition wires. A destroy, a resolution and a probe receive none.
	Proved []BlockEvidence
	// ApplyProved carries the transitive dependencies of this block in the
	// original apply's frozen plan, in that plan's order. Every invocation,
	// including removal, resolution and quiescence, receives only those
	// dependencies' durable apply records; reversed removal dependencies and
	// fresh live observations never replace them. A pending or unproved record
	// is not identity proof. Consumers decode evidence through its owner and
	// require the state and identity that owner validates.
	ApplyProved       []BlockEvidence
	ApplyPreparations []json.RawMessage
	Prepare           func(context.Context, json.RawMessage) error
	// Completed inverse dependencies are paired with their original apply records.
	RemovalProved []RemovalEvidence
	// Original transitive descendants include positive Pending records, never siblings.
	OriginalRemovalDependents []BlockEvidence
	RemovalPreparations       []json.RawMessage
	EarlierRemovalAttempts    []RemovalAttempt
	// Only effectful destroy attempts receive this immutable receipt write port.
	PrepareRemoval func(context.Context, json.RawMessage) error
	// LocateTool answers where the controller stage installed one executable,
	// so a block runs the exact file that stage published for the release its
	// own graph selected. The engine asks the plan's controller stage block,
	// through its ToolLocator, with what that block proved in the apply this
	// operation runs over, and nothing else.
	LocateTool func(context.Context, evidence.InstalledTool) (string, error)
	// Stage is the controller stage's own publication boundary and is present
	// only on the block that extends this host's prerequisites. Every other
	// capability receives nil and cannot reach it.
	Stage    *ControllerStage
	Log      func(context.Context, operationstore.LogRecord) error
	Progress func(context.Context, string, string, ByteProgress)
	Warn     func(context.Context, []operationstore.Warning)
	// Output retains what the adapter prints on its own standard output and
	// error, for an operator to read when no structured event explains what a
	// run did. An adapter hands it the process's streams and writes nothing
	// itself; whoever opened it owns closing it.
	Output           prerequisites.RunOutput
	RetiredWithHosts bool
	Relaxations      map[string][]string
	ReadOnly         bool
	// Projecting selects the live comparison and allows a separate projection reading.
	Projecting bool
	Shared     *SharedReadings
	// Released: the operator stated on this destroy that what this block's pre-stop inverse removes from its Machine's guest was removed outside Bootwright.
	Released bool
	SignOn   string
	Rollback []string
}

// ReportWarning reports one warning through the execution's Warn, when it collects any.
func ReportWarning(ctx context.Context, execution Execution, code, message string) {
	if execution.Warn != nil {
		execution.Warn(ctx, []operationstore.Warning{{Code: code, Message: message}})
	}
}

// ReportObjectWarning reports one warning about a named object through the execution's Warn, when it collects any.
func ReportObjectWarning(ctx context.Context, execution Execution, code, message, kind, name string) {
	if execution.Warn != nil {
		execution.Warn(ctx, []operationstore.Warning{{Code: code, Message: message, Object: &operationstore.WarningObject{Kind: kind, Name: name}}})
	}
}

// ControllerStage is what extending the host's prerequisites needs and nothing
// else does: the evidence setup froze, the shared area a closure is published
// into with its sealing, the durable identities recorded before any
// acquisition and the before-state published ahead of any host change.
type ControllerStage struct {
	Setup              prerequisites.StorageView
	ClientArea         func(context.Context, string) (prerequisites.BundleArea, error)
	SealClientArea     func(context.Context, string) error
	RetireToolAreas    func(context.Context, string) error
	RetainDependencies func(context.Context, []prerequisites.DependencySource) error
	Prepare            func(context.Context, prerequisites.StagePreparation) error
}

// Result is what one attempt did. Produced is material the attempt's proved
// effect left, offered for custody; only the engine places it there, and never
// in a record, log or evidence.
type Result struct {
	Outcome  reconciliation.Outcome
	Evidence json.RawMessage
	Produced []Produced
}

// MaxProjectionReading bounds a capability's separate live reading.
const MaxProjectionReading = 64 << 10

// Observation is what a resolution proved. Outcome is what the completed
// effect's attempt did, changed or unchanged, and only a capability whose
// observation proves it states one: an observation the apply's own proof
// repeats does, and one that cannot tell whether a lost attempt changed its
// target leaves it empty and is recorded as changed.
//
// Produced is material a completed observation proves, offered for custody as
// an attempt's is.
type Observation struct {
	Effect   reconciliation.EffectState
	Outcome  reconciliation.Outcome
	Evidence json.RawMessage
	// Projected supplies a live projection without becoming proof evidence.
	Projected json.RawMessage
	Produced  []Produced
	Unknown   *UnknownCause
	// Shortfall describes the first failed presence check of a partial observation.
	Shortfall string
	// A reading supplied by a capability that held material we cannot screen.
	withheldProjection bool
}

type UnknownKind string

const (
	UnknownUnanswered    UnknownKind = "unanswered"
	UnknownUndecodable   UnknownKind = "undecodable"
	UnknownForeign       UnknownKind = "foreign"
	UnknownContradictory UnknownKind = "contradictory"
	UnknownDriftedFrozen UnknownKind = "drifted-frozen"
	UnknownInFlight      UnknownKind = "in-flight"
)

type UnknownCause struct {
	Kind                   UnknownKind
	Subject, Host, Sibling string
	Detail                 string
}

var unknownReasons = map[UnknownKind]Unresolved{
	UnknownUnanswered:    {Reason: "nothing answered its read of %s", Remedy: "restore the target it ran against so an observation can read it"},
	UnknownUndecodable:   {Reason: "its evidence of %s could not be read", Remedy: "repeat the operation, which observes it again before anything else starts"},
	UnknownForeign:       {Reason: "%s is held by an owner other than this block", Remedy: "remove or correct the object outside Bootwright, then repeat the operation"},
	UnknownContradictory: {Reason: "its evidence of %s contradicts every reading of the frozen request", Remedy: "restore the target it ran against so an observation can read it"},
	UnknownDriftedFrozen: {Reason: "a proved field of %s no longer holds the value the block froze", Remedy: "restore the field outside Bootwright, then repeat the operation"},
	UnknownInFlight:      {Reason: "an effect on %s was still in flight", Remedy: "wait until the effect ends, then repeat the operation"},
}

func UnknownKinds() []UnknownKind {
	return []UnknownKind{UnknownUnanswered, UnknownUndecodable, UnknownForeign, UnknownContradictory, UnknownDriftedFrozen, UnknownInFlight}
}

func (c UnknownCause) Unresolved() Unresolved {
	known, ok := unknownReasons[c.Kind]
	if !ok {
		return unexplained
	}
	subject := c.Subject
	if subject == "" {
		subject = "its target"
	}
	if c.Host != "" {
		subject += " on " + c.Host
	}
	if c.Sibling != "" {
		subject += " (held by " + c.Sibling + ")"
	}
	reason := strings.Replace(known.Reason, "%s", subject, 1)
	if c.Detail != "" {
		reason += ": " + c.Detail
	}
	return Unresolved{Cause: c.Kind, Subject: subject, Reason: reason, Remedy: known.Remedy}
}

func Undecodable(subject string, err error) *UnknownCause {
	cause := &UnknownCause{Kind: UnknownUndecodable, Subject: subject}
	if found := diagnostics.Of(err); len(found) != 0 {
		cause.Detail = found[0].Message
	}
	return cause
}

type SignOnSuspender interface {
	SignOnCluster(reconciliation.Block) (string, error)
	PrepareSignOnSuspension(context.Context, Execution) (json.RawMessage, error)
	SuspendSignOn(context.Context, Execution, json.RawMessage) (SignOnProof, error)
	ResumeSignOn(context.Context, Execution) (SignOnProof, error)
}

type ProducedInputConsumer interface {
	ProducedInputs(reconciliation.Block) ([]ProducedInput, error)
}

type ServiceConsumer interface {
	UsedServiceKinds(reconciliation.Block) ([]string, error)
}

type StageTailConsumer interface {
	StageTail(reconciliation.BlockDefinition) (reconciliation.ObjectRef, bool, error)
}

type ControllerPackageConsumer interface {
	NeedsControllerPackages(reconciliation.Block) bool
}

type RemoteLeaseHolder interface {
	RemoteLeases(reconciliation.Block) bool
}

type ControllerPrecursor interface {
	PrecedesController(reconciliation.BlockDefinition) bool
}

// AdmissionCheck returns the rows of one Options.Admissions entry; an error or a failed or unknown row refuses.
type AdmissionCheck interface {
	Admit(context.Context, AdmissionRequest) ([]PlanCheck, error)
}

type AdminCredentialRunner interface {
	Run(context.Context, RunRequest) (RunResult, error)
}

type AdminCustody string

const (
	AdminProducedPassword AdminCustody = "producedPassword"
	AdminProducedLogin    AdminCustody = "producedLogin"
	AdminBoundSecret      AdminCustody = "boundSecret"
)

type AdminLogin struct {
	Name, User, Output, Seed, Secret string
	Custody                          AdminCustody
}

const pendingSuffix = "-update"

func pendingEntry(l AdminLogin) string {
	if l.Custody == AdminProducedPassword {
		return l.Output + pendingSuffix
	}
	return l.Name + pendingSuffix
}

var AdminLoginNames = []string{"console", "dashboard", "prometheus", "alertmanager", "grafana"}

type AdminCredentialUpdater interface {
	AdminLogins(reconciliation.Block) ([]AdminLogin, error)
	AdminCredentialIdentity(context.Context, Execution, AdminLogin) (string, error)
	AdminCredentialMayBeMissing(AdminLogin) bool
	GenerateAdminCredential(context.Context, AdminLogin, reconciliation.Entropy) (secrets.Material, error)
	PrepareAdminCredential(context.Context, Execution, AdminLogin) (secrets.Material, error)
	UpdateAdminCredential(context.Context, Execution, AdminLogin, secrets.Material) error
}

type CredentialVersionBinder interface {
	GenerateCredential(ctx context.Context, contextName, secret string) (secrets.Material, error)
	PrepareCredentialVersion(context.Context, custody.RebindRequest) (custody.ScopedCredentialVersion, error)
	ReleaseInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area, binding string) (bool, error)
	DiscardProduced(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (bool, error)
}

type KeyRoleReferencer interface {
	KeyRoles(reconciliation.Block) ([]secrets.KeyReference, error)
}

type ProofExpired struct {
	Objects []string
	Refusal error
}

func (e ProofExpired) Error() string { return e.Refusal.Error() }

func (e ProofExpired) Unwrap() error { return e.Refusal }

type HistoryHold interface {
	HoldsHistory(context.Context, Transaction) (bool, error)
}

type Adopter interface {
	Adopts(block reconciliation.Block) []string
}
