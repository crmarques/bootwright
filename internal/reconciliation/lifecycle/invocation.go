package lifecycle

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

// MaterialFile names one operation-scoped file a bound Secret part is written
// to. Anything not listed never leaves bounded memory, and is not lent to the
// run at all.
type MaterialFile struct {
	Name     string
	Part     secrets.Part
	Secret   string
	Variable string
}

// OutputFile names one file a run on the controller may leave for the runner
// to read back into RunResult.Produced. Variable is the key the adapter finds
// that file's path under; the file never outlives the run.
type OutputFile struct {
	Name     string
	Variable string
}

// Produced is one output a run left, read back as bounded memory the caller
// owns and clears. It is material, never evidence.
type Produced struct {
	Name     string
	Material secrets.Material
	Identity string
}

// ClearProduced clears every output's material.
func ClearProduced(produced []Produced) {
	for _, output := range produced {
		output.Material.Clear()
	}
}

// RunRequest is one authorized adapter invocation, in terms every capability
// shares. Implementation selects the automation, so two implementations of one
// kind never run each other's playbook. Material is bounded memory owned by the
// caller, lent as exactly the parts Materials names; the adapter writes it only
// to operation-scoped files it removes, and never to arguments, environment,
// evidence or logs.
type RunRequest struct {
	// Context, Block and Description name the run for the runner's job record
	// and its refusals alone: none of them reaches the adapter, its variables
	// or any digest.
	Context string
	// Repeat is the exact command that repeats this run's operation, bound to
	// its context and carrying every token it needs, so a refusal of the
	// runner's own names it; empty when the next command depends on what the
	// whole run settles. Like Context it reaches no adapter, variable or
	// digest.
	Repeat         string
	Block          string
	Description    string
	Implementation string
	Operation      string
	Variable       string
	Digest         string
	Canonical      []byte
	Placement      machineref.Placement
	// NodeCount creates controller-local inventory aliases for bounded per-node phases.
	NodeCount   int
	Parallelism int
	Materials   []MaterialFile
	// MaterialValues are non-secret values the adapter needs beside the
	// material paths, such as a certificate fingerprint a probe compares.
	MaterialValues map[string]string
	PublicFiles    map[string]string
	Outputs        []OutputFile
	Launch         prerequisites.PythonLaunch
	Material       map[string]secrets.Material
	Log            func(context.Context, operationstore.LogRecord) error
	Progress       func(context.Context, string, string, ByteProgress)
	Warn           func(context.Context, []operationstore.Warning)
	// Output receives the adapter process's own standard output and error.
	Output prerequisites.RunOutput
	// OutputRemediation is what a failure that output explains tells an
	// operator to read. Only the caller knows where the output is named, and a
	// run that names none offers none.
	OutputRemediation string
	// Refusals are the adapter refusals this run's caller remedies by name. An
	// adapter that names one of these reasons before it fails fails the run
	// with the caller's diagnostic for it, which says what the refusal is about
	// and what to change; a reason not listed here breaks the protocol.
	Refusals map[string]error
	// TransportRefusals opts named refusal sites into the runner's closed
	// fault detail. RefusalAdapterTransport has no capability diagnosis.
	TransportRefusals []string
	NativeErrors      bool
	Groups            []string
	GroupNote         func(group, detail string) (string, bool)
	GroupLog          func(group, detail string) (string, bool)
	GroupToolProgress func(group, detail string) (string, bool)
	// Deadline bounds the run: the capability derives it from the waits its
	// frozen request budgets, and the runner honors it as stated. Zero keeps
	// the runner's default.
	Deadline        time.Duration
	Grace           time.Duration
	Admission       bool
	ReadOnly        bool
	Projecting      bool
	Unrecorded      bool
	Prepare         func(context.Context, json.RawMessage) error
	PrepareRequired bool
}

// RefusalAdapterTransport names a classified failure with no capability diagnosis.
const RefusalAdapterTransport = "adapter-transport"

const OutputRedactedWarning = "adapter.output-redacted"

const ObserveOperation = "observe"

const LendOperation = "lend"

// RevokeOperation ends a lend: it removes the object the lent credential is
// bound to, so the credential stops authenticating before it expires.
const RevokeOperation = "revoke"

const UnrecordedMaterialRefusal = "an invocation no operation records may take over no material, so this observation cannot run outside an operation"

func Recorded(e Execution) bool { return e.Attempt != 0 || e.Resolution != 0 }

// ReadOnlyRun reports whether a run of the execution may change only what its
// own operation creates: an observation, a quiescence probe, a comparison or a
// resolution.
func ReadOnlyRun(e Execution) bool { return e.ReadOnly || e.Attempt == 0 || e.Resolution != 0 }

// MaxDeadline is the longest deadline the families that hold their own budgets
// to it may derive: add-on instances, cluster networking and Ceph refuse a
// request past it. The runner honors whatever deadline a request states and
// clamps none to this, so a cluster or managed-OS installation, whose deadline
// grows with its nodes or its physical steps, is bounded by its own derivation
// alone. A budget held here that needs more is one to shorten, not a reason to
// raise this.
const MaxDeadline = 6 * time.Hour

type Termination struct {
	GraceSeconds int `json:"graceSeconds"`
}

func (t *Termination) Grace() time.Duration {
	if t == nil {
		return 0
	}
	return time.Duration(t.GraceSeconds) * time.Second
}

type RunResult struct {
	Outcome  reconciliation.Outcome
	Evidence json.RawMessage
	// Projected is an optional reading from an unrecorded observation.
	Projected json.RawMessage
	Produced  []Produced
	// NotStarted reports a run the runner refused before it launched any job,
	// so nothing it would do reached a host; false leaves that unknown.
	NotStarted bool
}

// Invocation is what a capability supplies to turn one authorized attempt into
// one adapter run: the automation it selects, the frozen bytes it crosses with,
// where that work runs, and the extra material and values its own automation
// needs. Everything else the engine already owns.
type Invocation struct {
	Implementation string
	Operation      string
	Variable       string
	Canonical      []byte
	Placement      machineref.Placement
	NodeCount      int
	Parallelism    int
	Materials      []MaterialFile
	Values         map[string]string
	PublicFiles    map[string]string
	Outputs        []OutputFile
	// Refusals are the adapter refusals the capability remedies by name, each
	// with the diagnostic it reports in place of the adapter's failure.
	Refusals          map[string]error
	TransportRefusals []string
	NativeErrors      bool
	Groups            []string
	GroupNote         func(group, detail string) (string, bool)
	GroupLog          func(group, detail string) (string, bool)
	GroupToolProgress func(group, detail string) (string, bool)
	// Deadline is the run's own deadline, derived from the budgets the frozen
	// request carries; zero keeps the runner's default.
	Deadline           time.Duration
	Grace              time.Duration
	Preparation        func(json.RawMessage) error
	RemovalPreparation func(json.RawMessage) error
}

// RunFor builds the adapter request one attempt authorizes. A capability never
// assembles one itself, so none can widen what crosses the boundary or
// substitute an identity the attempt did not freeze.
func RunFor(execution Execution, invocation Invocation) RunRequest {
	materials := append(slices.Clone(invocation.Materials), Materials(invocation.Placement)...)
	readOnly := ReadOnlyRun(execution)
	var prepare func(context.Context, json.RawMessage) error
	required := false
	if execution.Prepare != nil && invocation.Preparation != nil && !readOnly {
		required = len(execution.ApplyPreparations) == 0
		prepare = func(ctx context.Context, preparation json.RawMessage) error {
			if err := invocation.Preparation(preparation); err != nil {
				return err
			}
			return execution.Prepare(ctx, preparation)
		}
	}
	if execution.PrepareRemoval != nil && invocation.RemovalPreparation != nil && !readOnly {
		required = false
		prepare = func(ctx context.Context, preparation json.RawMessage) error {
			if err := invocation.RemovalPreparation(preparation); err != nil {
				return err
			}
			return execution.PrepareRemoval(ctx, preparation)
		}
	}
	return RunRequest{
		Context:        execution.Context,
		Repeat:         execution.Continuation,
		Block:          execution.Block.ID,
		Description:    execution.Block.Description,
		Implementation: invocation.Implementation,
		Operation:      invocation.Operation,
		Variable:       invocation.Variable,
		Digest:         execution.Block.RequestDigest,
		Canonical:      invocation.Canonical,
		Placement:      invocation.Placement,
		NodeCount:      invocation.NodeCount, Parallelism: invocation.Parallelism,
		Materials:         materials,
		MaterialValues:    invocation.Values,
		PublicFiles:       maps.Clone(invocation.PublicFiles),
		Outputs:           slices.Clone(invocation.Outputs),
		Launch:            execution.Launch,
		Material:          lend(execution.Material, materials),
		Log:               execution.Log,
		Progress:          execution.Progress,
		Warn:              execution.Warn,
		Output:            execution.Output,
		OutputRemediation: attemptOutputRemediation(execution),
		Refusals:          maps.Clone(invocation.Refusals),
		TransportRefusals: slices.Clone(invocation.TransportRefusals),
		NativeErrors:      invocation.NativeErrors,
		Groups:            slices.Clone(invocation.Groups),
		GroupNote:         invocation.GroupNote,
		GroupLog:          invocation.GroupLog,
		GroupToolProgress: invocation.GroupToolProgress,
		Deadline:          invocation.Deadline,
		Grace:             invocation.Grace,
		Admission:         execution.Admission,
		ReadOnly:          readOnly,
		Projecting:        execution.Projecting,
		Unrecorded:        !Recorded(execution),
		Prepare:           prepare,
		PrepareRequired:   required,
	}
}

// lend is the bound material one run is lent: of each Secret its material
// files name, exactly the parts they name, and nothing of any other Secret. An
// operation binds whole versions, so without it a Secret one block needs whole,
// such as an artifact server's serving certificate and key, would reach every
// consumer that verifies a listener against its certificate alone.
func lend(bound map[string]secrets.Material, files []MaterialFile) map[string]secrets.Material {
	named := map[string][]secrets.Part{}
	for _, file := range files {
		named[file.Secret] = append(named[file.Secret], file.Part)
	}
	lent := make(map[string]secrets.Material, len(named))
	for name, parts := range named {
		if material, ok := bound[name]; ok {
			lent[name] = material.Lend(parts...)
		}
	}
	return lent
}

// attemptOutputRemediation names the retained output for the attempt or its resolution.
func attemptOutputRemediation(execution Execution) string {
	ref := operationstore.OutputRef{Kind: operationstore.OutputAttempt, Operation: execution.Operation,
		Block: execution.Block.ID, Attempt: execution.Attempt, Resolution: execution.Resolution}
	if command := logview.Command(ref, execution.Context); command != "" {
		return "run " + command + " for why block " + execution.Block.ID + " failed"
	}
	return "read the adapter output retained beside this attempt's log"
}

// Materials lists exactly which bound parts a placement needs on disk. A local
// placement needs none; the SSH arm needs its identity and host key.
func Materials(placement machineref.Placement) []MaterialFile {
	if placement.Local() {
		return nil
	}
	var files []MaterialFile
	if placement.PrivateKeyRef != "" {
		files = append(files, MaterialFile{Name: "id", Part: secrets.PrivateKeyPart, Secret: placement.PrivateKeyRef, Variable: "identity"})
	}
	if placement.KnownHostsRef != "" {
		files = append(files, MaterialFile{Name: "known_hosts", Part: secrets.ValuePart, Secret: placement.KnownHostsRef, Variable: "knownHosts"})
	}
	return files
}

// AttemptOutcome maps an adapter failure to the outcome it justifies. The
// runner separates a failure it diagnosed — the adapter exited within its
// authorized boundary and said why, so a repeat is the capability's own
// idempotent path — from one it cannot account for, such as a cancellation or
// a lost result. Only a diagnosed failure that is not itself flagged unknown
// leaves the block failed; anything else stays unknown, because a repeat could
// race an effect still in flight.
//
// The distinction matters because nothing retries, destroys or deletes past an
// unknown block: reporting every adapter failure that way strands the context
// with no path forward.
func AttemptOutcome(err error) reconciliation.Outcome {
	if len(diagnostics.Of(err)) == 0 || diagnostics.Unproved(err) {
		return reconciliation.OutcomeUnknown
	}
	return reconciliation.OutcomeFailed
}
