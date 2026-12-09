package lifecycle

import (
	"strconv"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type PlanRequest struct {
	Verb        reconciliation.Verb
	Readiness   bool
	Command     Command
	ContextName string
	Stages      []string
	Clusters    []string
	Machines    []string
	Until       string
}

type StatusRequest struct {
	ContextName string
	// Paths asks status to also name where the context keeps its content.
	Paths            bool
	History          bool
	HistoryCursor    string
	HistoryOperation string
	HistoryFailed    bool
}

type DiffRequest struct {
	ContextName  string
	Observe      bool
	UpdatePolicy bool
}

type DiffResult struct {
	Context         ContextIdentity
	Operation       DiffOperation
	Input           string
	Adds            bool
	Inert           bool
	Plan            DiffPlan
	Observed        bool
	Blocks          DiffBlocks
	Objects         []ObjectDiff
	Summary         DiffSummary
	OutdatedClients []OutdatedClient
	Warnings        []diagnostics.Diagnostic
	UpdatePolicy    *UpdatePolicy
}

type DiffOperation struct{ ID, Verb, State, Apply, ApplyState, Revision, Applied string }

type DiffPlan struct {
	State                   string
	Reason                  string
	Changed, Added, Removed int
	Rebuilt                 []string
}

type DiffBlocks struct{ Observed, Unknown, Unprojected int }

type ObjectDiff struct {
	Kind        api.Kind
	Name        string
	Plan        string
	Blocks      []string
	Realization RealizationStatus
	Path        string
	Difference  Difference
	Desired     *api.Object
	Real        RealSide
}

type RealSide struct {
	Source      string
	State       string
	Path        string
	Discovered  bool
	Object      *api.Object
	NotCompared []NotComparedField
	Drift       []string
	Notes       []string
	Reason      string
	Remedy      string
}

const CoverageInert = CoverageClass(api.FieldInert)

type NotComparedField struct {
	Path   string
	Class  CoverageClass
	Reason string
}

type ApplyRequest struct {
	Command          Command
	ContextName      string
	Stages           []string
	Clusters         []string
	Machines         []string
	Until            string
	Authorizations   []string
	SkipConfirmation bool
	Unattended       bool
	SSH              machine.SSHOptions
}

type DestroyRequest struct {
	Command          Command
	ContextName      string
	Authorizations   []string
	SkipConfirmation bool
	Unattended       bool
	SSH              machine.SSHOptions
}

// Receipt is the stable machine-readable tail of every resolved lifecycle
// result. `preview` and `refused` are presentation markers with no operation;
// every other state is the durable value.
type Receipt struct {
	Operation string
	Verb      string
	State     string
	Next      string
	Stop      string
}

// PlanStep is one frozen block as a preview presents it. Selection is empty
// when no stage selection is active, and otherwise says whether this
// invocation would start the block or why it would not.
type ProofRenewal struct {
	Before string
	Times  int
}

type PlanStep struct {
	Phase          string
	ID             string
	Description    string
	Implementation string
	Kind           string
	Object         string
	Site           string
	Stage          string
	DeclaredStage  string
	Impacts        []string
	State          string
	Selection      string
	WaitsOn        string
	// After names the steps this one waits for, by their place in the plan, so
	// an operator reads what orders the work from the list itself. A step that
	// waits for nothing names none.
	After           []int
	PreviousFailure *BlockFailure
	// Wave is the earliest round this step can start in, counted from one.
	Wave int
	// Consumes names the authorizations this step's consequence needs, which
	// the invocation acknowledges if it can attempt that effect.
	Consumes   []string
	Retains    []string
	LeavesWith []string
	Nothing    string
	Renewal    *ProofRenewal
	Basis      string
	Survivors  []Survivor
}

type Survivor = reconciliation.Survivor

// A stage selection's marker for one step. StepResolve marks the unproved
// blocks the next apply works first, whatever else is ready, and StepRetry the
// failed blocks it retries beside every step it marks StepStart.
const (
	StepStart       = "start"
	StepResolve     = "resolve"
	StepRetry       = "retry"
	StepWaiting     = "waiting"
	StepNotSelected = "not-selected"
	StepBlocked     = "blocked"
)

// AnotherBuild names the build that registered a continuation and the plan positions this build runs.
type AnotherBuild struct {
	RegisteredBy string
	Steps        []int
}

type PlanCheck struct{ ID, Status, Summary, Remedy string }

// PlanResult previews the next legal operation or the exact continuation point
// of an incomplete one. It allocates no identity and creates no log.
type PlanResult struct {
	KeepGoing bool
	Checks    []PlanCheck
	Context   ContextIdentity
	Verb      string
	Steps     []PlanStep
	Stages    []string
	Clusters  []string
	Machines  []string
	Until     string
	// Waves is how many rounds the plan's own shape needs, and Widest is how
	// many steps of the fullest one its claims and throttles start together:
	// how much of the work the plan lets run at once, which an operator reads
	// to know whether a long plan is a long queue or a wide one.
	Waves  int
	Widest int
	// Bound is how many blocks this executable starts at once, whatever the
	// plan's width permits.
	Bound        int
	Startable    int
	Deferred     int
	Later        int
	Blocked      int
	Excluded     int
	Continuation bool
	Settled      bool
	AddsTo       string
	Restores     string
	Releases     []string
	TakesBack    []string
	PowersOn     []string
	Updates      []PlannedUpdate
	Scope        *StagedScope
	Widens       *Widening
	// Plan is the digest of the plan presented, printed last and named by its confirmation.
	Plan string
	// InputDigest identifies the selected input bytes the dry run read.
	InputDigest string
	// ReviewDigest binds the presented work to one context and decision.
	ReviewDigest string
	// Finalizes marks a preview whose verb only completes the operation's
	// interrupted finalization and then settles, running no block.
	Finalizes bool
	// AnotherBuild is set on a continuation proved against current execution contracts.
	AnotherBuild *AnotherBuild
	// PowerOff names, in plan order, the Machines a fresh destroy proves stopped before it registers, so
	// the plan says what to stop before it is confirmed.
	PowerOff []string
	// PowerOffAfterOnline names the Machines the session starts for an unfinished step's on row, then
	// a continuation's adopted intents, and returns off; StartsKeptOn those a staged destroy leaves on.
	PowerOffAfterOnline []string
	StartsKeptOn        []string
	Authorizations      []string
	AuthorizationSteps  []int
	External            []string
	Warnings            []diagnostics.Diagnostic
	Receipt             Receipt
	Remains             reconciliation.Remains
}

type MachineOutcome struct {
	Machine string
	Status  string
}

type GroupResult struct {
	BlockID     string
	GroupID     string
	Description string
	Status      string
	Machines    int
	Counts      GroupCounts
	Exceptions  []MachineOutcome
	Log         string
}

// GroupCounts always reports all seven members so a consumer never has to
// distinguish absent from zero.
type GroupCounts struct {
	Changed     int
	Unchanged   int
	Skipped     int
	Failed      int
	Unreachable int
	Canceled    int
	Unknown     int
}

type BlockResult struct {
	Position    int
	ID          string
	Description string
	Stage       string
	State       string
	Outcome     string
	Attempts    int
	Groups      []GroupResult
	// Unresolved is why an unproved block's outcome is still unknown and what
	// the operator does about it. Status reports it for each unknown or
	// running block, and it is nil for every other.
	Unresolved *Unresolved
	Failure    *BlockFailure
	WaitsFor   []string
}

type BlockFailure struct {
	Code    string
	Message string
	Remedy  string
}

type OperationResult struct {
	KeepGoing bool
	// UnstartedBranches names independent pending roots after a confined
	// failure stops default apply admission.
	UnstartedBranches []string
	RetiringWithHosts []string
	Context           ContextIdentity
	Verb              string
	Steps             []PlanStep
	Blocks            []BlockResult
	Logs              []string
	// LogLocation is where this operation's logs are on the host, for an
	// operator to open. It is human presentation only and is absent from every
	// structured result, which keeps naming paths relative to the state root.
	LogLocation string
	// Settled marks a result that performed no work because durable state
	// already proves it. Its blocks are what an earlier operation completed,
	// never what this invocation did.
	Settled bool
	// Recovered names the only thing a settled invocation did before it
	// settled: RecoveredFinalization or RecoveredRelease, or empty when it did
	// nothing at all. It is never set on a result that performed work.
	Recovered string
	// NextCommand is the exact command an operator runs for an operation that
	// is paused, failed, unknown or running, or to review a fresh start following recovered finalization.
	NextCommand string
	Remaining   *RemainingSteps
	Warnings    []diagnostics.Diagnostic
	Receipt     Receipt
	Scope       *StagedScope
	Remains     reconciliation.Remains
}

type RemainingSteps struct {
	Count  int
	Stages []string
}

// What a settled invocation may have done before it settled. Either performs
// no effect: a finalization records what the block records already prove, and
// a release returns what an interrupted registration left unowned.
const (
	RecoveredBeforeStart  = "finalization-before-start"
	RecoveredFinalization = "finalization"
	RecoveredRelease      = "release"
)

// Progress phases distinguish read-only preconditions from authorized effects.
// A check is not a frozen effect block; the online-removal Machine check runs
// between effects, while initial checks precede registration. The zero value
// is an effect, because that is what a block reports.
const (
	EffectPhase = ""
	CheckPhase  = "check"
)

// ProgressEvent is one row of an operation's progress. Block identifies the
// step the row belongs to and Description names it: a frozen block during
// EffectPhase, the check itself during CheckPhase. Detail names the group or
// observation in flight within it.
type ProgressEvent struct {
	Phase       string
	Block       string
	Group       string
	Description string
	Detail      string
	Status      string
	Position    int
	Total       int
	// Completed of Declared are the block's presentation groups that have
	// reported a terminal outcome, out of the groups its frozen plan declares.
	// A check counts the blocks it has probed out of the blocks it must probe.
	Completed int
	Declared  int
	Bytes     ByteProgress
}

type SetupCheck struct {
	ID     string
	Status string
}

type DesiredSummary struct {
	Revision    string
	Environment string
	Files       int
	Objects     int
}

// RealizationStatus is what status reports a selected cluster or shared
// service to be. A value outside these constants proves nothing.
type RealizationStatus string

const (
	// RealizationUnsupported is an object this executable does not realize: no
	// capability claims its kind, or its capability refuses it.
	RealizationUnsupported RealizationStatus = "unsupported"
	// RealizationPending is an object this context has not realized: nothing
	// names it, its blocks have not started, or a removal took it back or
	// released it.
	RealizationPending RealizationStatus = "pending"
	// RealizationRetained is an effect its recorded inverse leaves in place.
	RealizationRetained RealizationStatus = "retained"
	// RealizationDone is an object an apply proved every block of.
	RealizationDone RealizationStatus = "done"
	// RealizationFailed is an object a block of which failed, under either verb.
	RealizationFailed RealizationStatus = "failed"
	// RealizationUnknown is an object a block of which is running or unknown,
	// or one no record proves what a removal did to: an object a replacing
	// removal has not started, or one of a completed removal whose block
	// record does not read done.
	RealizationUnknown RealizationStatus = "unknown"
)

type ClusterSummary struct {
	Name       string
	Kind       string
	Status     RealizationStatus
	Resources  []ResourceSummary
	Undeclared bool
}

type ResourceSummary struct {
	Kind   string
	Name   string
	Status RealizationStatus
}

type StorageResourcesResult struct {
	Clusters []ClusterSummary
	Frozen   []reconciliation.Block
	SignOns  map[string]string
}

type ServiceSummary struct {
	Kind    string
	Name    string
	Machine string
	Status  RealizationStatus
}

// SecretSummary counts the Secret objects the selected input declares and the
// Secret bindings the current operation's record holds, one per operation
// however many Secrets it covers, which is 0 once a completed removal
// finalized.
type SecretSummary struct {
	Declared int
	Bindings int
}

type LineageEntry struct {
	Operation string
	Verb      string
	State     string
}

type LifecycleSummary struct {
	Operation string
	Verb      string
	State     string
	Next      string
	Blocks    []BlockResult
	Logs      []string
	Lineage   []LineageEntry
	// Live lists each block the records hold running, in plan order; it is read
	// from records and the log area alone and proves no process.
	Live []LiveBlock
	// Executable is the identity of the build that registered this operation.
	// A removal is planned from what that build froze, so an operator reads the
	// remedy for a request this one cannot read before meeting the refusal.
	Executable   string
	AnotherBuild bool
	Floor        string
	Clusters     []string
	Objects      []string
	TakenBack    []string
	Finalization string
	Restore      *RestoreVerdict
}

const FinalizationOwed = "owed"

const (
	RegistrationInterrupted = "interrupted"
	RegistrationRegistering = "registering"
)

type RegistrationSummary struct {
	State        string
	Reservations int
}

// LiveBlock is a running block and its newest attempt's output, named relative
// to the log root; one not yet written names its file and is not Present.
type LiveBlock struct {
	Block      string
	Attempt    int
	Resolution int
	Output     string
	Present    bool
	Bytes      int64
	LastUpdate time.Time
}

// ContextPath is a place a context keeps content, of a Kind such as store.
type ContextPath struct {
	Kind    string
	Path    string
	Present bool
}

type OwnedObjectSummary struct {
	Kind, Name            string
	Life                  reconciliation.Life
	Declared              bool
	DeclarationUnreadable bool
}

type AddonClusterObject struct {
	Group, Kind, Namespace, Name, UID string
}

type AddonObjectSummary struct {
	Instance string
	Step     string
	AddonClusterObject
}

type MachineSummary struct {
	Name                  string
	Site                  string
	Declared              bool
	DeclarationUnreadable bool
	Lifecycle             string
	Blocking              []string
}

// PowerIntentSummary is one open power intent: a Machine an operation started from off and did not return off.
type PowerIntentSummary struct {
	Machine   string
	Operation string
	Step      string
	Found     string
}

type StatusResult struct {
	ReadAt          time.Time
	Context         ContextIdentity
	MutationActive  bool
	Holders         []contexts.Holder
	History         *History
	SetupChecks     []SetupCheck
	Desired         DesiredSummary
	Clusters        []ClusterSummary
	StorageClusters []ClusterSummary
	Machines        []MachineSummary
	Shared          []ServiceSummary
	Owned           []OwnedObjectSummary
	AddonObjects    []AddonObjectSummary
	Secrets         SecretSummary
	Readiness       []ReadinessGap
	NextSteps       []string
	PowerIntents    []PowerIntentSummary
	Lifecycle       *LifecycleSummary
	Registration    *RegistrationSummary
	Handoff         HandoffSummary
	// Contradictions names what the context's records contradict, in the
	// words a refusal that points at status names each of them.
	Contradictions  []string
	Damaged         []contexts.Damage
	OutdatedClients []OutdatedClient
	Capacity        *Capacity
	// Paths is set only when asked: store, logs, hosted, libvirt-images.
	Paths []ContextPath
	// LogLocation is the host path of the reported operation's logs, presented
	// to a human and absent from the structured result.
	LogLocation string
	Warnings    []diagnostics.Diagnostic
}

func RenewalLine(renewal ProofRenewal) string {
	return "may run again up to " + strconv.Itoa(renewal.Times) + " times, repeating the effects above, if its proof expires before " + renewal.Before + " uses it"
}
