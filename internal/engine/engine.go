// Package engine decides and records work. A driver provides evidence for
// one step and never chooses its scope, prerequisites or retry policy.
package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/plan"
)

// Receipt is the native identifier of one owned resource. Never store
// provider responses or credentials in a receipt.
type Receipt struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	UID   string `json:"uid"`
	Basis string `json:"basis"`
}

// Access is one fact an operator needs to reach an owned object. It never
// holds a secret value: Secret names the object that holds the login.
type Access struct {
	Name        string `json:"name"`
	Value       string `json:"value"`
	Detail      string `json:"detail,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Secret      string `json:"secret,omitempty"`
}

// AwaitingInput is returned only for material produced by a planned predecessor.
// It does not imply absence. The executor must observe again after that edge.
var AwaitingInput = errors.New("waiting for a planned input")

// Remedy carries the command that repairs a refused observation. Its text
// replaces the generic next step and may hold <context>.
type Remedy struct {
	Err  error
	Next string
}

func (r Remedy) Error() string { return r.Err.Error() }
func (r Remedy) Unwrap() error { return r.Err }

type Observation struct {
	Continuation string
	Advanced     bool
	RetrySafe    bool
	Receipts     []Receipt
	Access       []Access
	// Pin binds consent to the native identity, even before the first record.
	Pin        string
	Refresh    bool
	State      string
	Identity   string
	Verified   bool
	LiveDrift  bool
	Supersedes string
	Note       string
	Stopped    bool
	// Claimed: the proof is this context's claim in the shared area
	// (SAFETY-13), not a record or a mark.
	Claimed bool
	// TakeBack is the owner mark of this context and the creation it names,
	// found on a thing that has no record (SAFETY-9).
	TakeBack *TakeBack
}

// TakeBack names what a take back records first (SAFETY-11): the native
// id, the owner mark it carries and the operation that created it.
type TakeBack struct {
	Identity string `json:"identity"`
	Mark     string `json:"mark"`
	Creator  string `json:"creator"`
}

type Driver interface {
	Observe(context.Context, plan.Step, Record) (Observation, error)
	Act(context.Context, plan.Step, Record) error
}

// Keeper is optional. It takes a ledger entry outside the context records
// right before the observation is recorded, never during a preview.
type Keeper interface {
	Keep(context.Context, plan.Step, Observation) error
}

// RemoteObserved is optional. Its Observe shows whether remote work of an
// interrupted attempt still runs, so a stopped controller-local worker admits
// the stop without a stop proof file (SAFETY-61).
type RemoteObserved interface{ ObservesRemoteWork() }

// Worker identifies the controller-local worker of the last dispatched attempt
// (SAFETY-60).
type Worker struct {
	Boot   string `json:"boot"`
	PID    int    `json:"pid"`
	Start  uint64 `json:"start"`
	UID    int    `json:"uid"`
	Marker string `json:"marker"`
}

// Dispatcher records the worker of an attempt right before its dispatch and
// returns the context that marks every process started for it.
type Dispatcher func(context.Context) (context.Context, *Worker, error)

func (d Dispatcher) start(ctx context.Context) (context.Context, *Worker, error) {
	if d == nil {
		return ctx, nil, nil
	}
	return d(ctx)
}

type Record struct {
	// An upgraded binding may still read outputs addressed by its old step
	// and request. A new attempt publishes under the durable run key.
	PreviousProducer  string              `json:"previousProducer,omitempty"`
	PreviousRequest   string              `json:"previousRequest,omitempty"`
	PreviousAttempt   int                 `json:"previousAttempt,omitempty"`
	ImmutableMembers  map[string]string   `json:"immutableMembers,omitempty"`
	Worker            *Worker             `json:"worker,omitempty"`
	RetirementAttempt int                 `json:"retirementAttempt,omitempty"`
	RetirementPin     string              `json:"retirementPin,omitempty"`
	StopRequired      bool                `json:"stopRequired,omitempty"`
	RetirementID      string              `json:"retirementID,omitempty"`
	InstallRequest    string              `json:"installRequest,omitempty"`
	Withdrawal        string              `json:"withdrawal,omitempty"`
	Continuation      string              `json:"continuation,omitempty"`
	CreationCommit    string              `json:"creationCommit,omitempty"`
	Initial           string              `json:"initial,omitempty"`
	Profile           *api.MachineProfile `json:"profile,omitempty"`
	ServiceTag        string              `json:"serviceTag,omitempty"`
	ServiceImage      string              `json:"serviceImage,omitempty"`
	Recipe            *plan.Step          `json:"recipe,omitempty"`
	Sources           map[string]string   `json:"sources,omitempty"`
	Receiver          string              `json:"receiver,omitempty"`
	Disposition       string              `json:"disposition,omitempty"`

	// The last done attempt that an unfinished update supersedes. Its
	// outputs stay the evidence until the update is verified (PACKAGES-55).
	PriorAttempt int    `json:"priorAttempt,omitempty"`
	PriorRequest string `json:"priorRequest,omitempty"`

	ApprovedPin string            `json:"approvedPin,omitempty"`
	Immutable   string            `json:"immutable,omitempty"`
	Action      string            `json:"action"`
	Receipts    []Receipt         `json:"receipts,omitempty"`
	Access      []Access          `json:"access,omitempty"`
	Needs       []string          `json:"needs,omitempty"`
	Pins        map[string]string `json:"pins,omitempty"`
	Object      string            `json:"object"`
	ObservedAt  time.Time         `json:"observedAt"`
	Registered  time.Time         `json:"registered,omitzero"`
	Creator     string            `json:"creator,omitempty"`
	Request     string            `json:"request"`
	Identity    string            `json:"identity,omitempty"`
	Commit      string            `json:"commit"`
	Operation   string            `json:"operation"`
	Attempt     int               `json:"attempt"`
	Outcome     string            `json:"outcome"`
	// Output is the context path of the last effect attempt's retained
	// output (OUTPUT-34). Nothing decides by it (STATE-33).
	Output string `json:"output,omitempty"`
}

type ReleaseTarget struct {
	Cluster    string `json:"cluster"`
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Input      string `json:"input"`
	Version    string `json:"version"`
	Channel    string `json:"channel"`
	Image      string `json:"image,omitempty"`
}
type ReleaseHop struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Channel string `json:"channel"`
	Image   string `json:"image"`
}
type Rebuild struct {
	Version   string            `json:"version"`
	Image     string            `json:"image"`
	Artifacts map[string]string `json:"artifacts"`
	Steps     []ReleaseHop      `json:"steps,omitempty"`
}
type TrustTransition struct {
	Phase     string            `json:"phase"`
	Previous  string            `json:"previous"`
	Next      string            `json:"next"`
	Consumers map[string]string `json:"consumers"`
	Approval  string            `json:"approval,omitempty"`
}

// ToolPin identifies admitted bytes, never a controller-specific path.
type ToolPin struct {
	Format         string `json:"format,omitempty"`
	Member         string `json:"member,omitempty"`
	KubectlMember  string `json:"kubectlMember,omitempty"`
	KubectlSHA256  string `json:"kubectlSHA256,omitempty"`
	Version        string `json:"version"`
	Source         string `json:"source"`
	SHA256         string `json:"sha256,omitempty"`
	Artifact       string `json:"artifact,omitempty"`
	ArtifactSHA256 string `json:"artifactSHA256,omitempty"`
	ApprovedSHA256 string `json:"approvedSHA256,omitempty"`
	ServerVersion  string `json:"serverVersion,omitempty"`
}

type Operation struct {
	PendingEnrollment []string `json:"pendingEnrollment,omitempty"`

	Credentials    map[string]TrustTransition `json:"credentials,omitempty"`
	Tools          map[string]ToolPin         `json:"tools,omitempty"`
	Trust          map[string]TrustTransition `json:"trust,omitempty"`
	Rebuilds       map[string]Rebuild         `json:"rebuilds,omitempty"`
	ReleaseRebuild map[string]string          `json:"releaseRebuild,omitempty"`
	ReleaseTargets []ReleaseTarget            `json:"releaseTargets,omitempty"`
	ContinuedFrom  string                     `json:"continuedFrom,omitempty"`
	ReplannedFrom  string                     `json:"replannedFrom,omitempty"`
	Supersedes     string                     `json:"supersedes,omitempty"`
	Command        string                     `json:"command"`
	Account        string                     `json:"account"`
	Started        time.Time                  `json:"started"`
	Ended          time.Time                  `json:"ended,omitzero"`
	SecretVersions map[string]string          `json:"secretVersions,omitempty"`
	Rebound        []Rebind                   `json:"rebound,omitempty"`
	Commits        map[string]string          `json:"commits"`
	ID             string                     `json:"id"`
	Commit         string                     `json:"commit"`
	Scope          string                     `json:"scope"`
	Plan           *plan.Plan                 `json:"plan"`
	Complete       bool                       `json:"complete"`
	// Stops explains each step that stopped in this operation (STATE-90).
	// Nothing decides by it (STATE-33).
	Stops map[string]Stop `json:"stops,omitempty"`
}

// Stop holds only fixed descriptions and a failed effect's bounded cause.
type Stop struct {
	Outcome string `json:"outcome"`
	Code    string `json:"code"`
	Check   string `json:"check,omitempty"`
	Last    string `json:"lastObservation,omitempty"`
	Cause   string `json:"cause,omitempty"`
	Next    string `json:"next,omitempty"`
	Output  string `json:"output,omitempty"`
}

// Rebind is an accepted access login version (APPLY-26, SECRETS-71). Step
// names the reconstructed step of a removal; a continuation leaves it empty.
type Rebind struct {
	Secret   string `json:"secret"`
	Step     string `json:"step,omitempty"`
	Previous string `json:"previous"`
	Next     string `json:"next"`
}

type GrantRotation struct {
	Retired     map[string]int64 `json:"retired,omitempty"`
	Server      string           `json:"server"`
	Previous    string           `json:"previous"`
	Next        string           `json:"next"`
	OldIDs      map[string]int64 `json:"oldIDs"`
	NewIDs      map[string]int64 `json:"newIDs,omitempty"`
	NamespaceID int64            `json:"namespaceID"`
	Consumers   []string         `json:"consumers"`
}

type Replacement struct {
	SourceIdentity    string    `json:"sourceIdentity"`
	SuccessorIdentity string    `json:"successorIdentity"`
	PrepareProof      string    `json:"prepareProof,omitempty"`
	ID                string    `json:"id"`
	Cluster           string    `json:"cluster"`
	From              string    `json:"from"`
	To                string    `json:"to"`
	Disk              string    `json:"disk,omitempty"`
	NewDisk           string    `json:"newDisk,omitempty"`
	Role              string    `json:"role"`
	Before            string    `json:"before"`
	After             string    `json:"after"`
	Generation        string    `json:"generation"`
	Version           string    `json:"version"`
	Image             string    `json:"image"`
	Previous          []Receipt `json:"previous"`
	Prepared          time.Time `json:"prepared,omitzero"`
	Verified          time.Time `json:"verified,omitzero"`
	Proof             string    `json:"proof,omitempty"`
}
type State struct {
	Replacement           *Replacement  `json:"replacement,omitempty"`
	Replacements          []Replacement `json:"replacements,omitempty"`
	CancelledReplacements []Replacement `json:"cancelledReplacements,omitempty"`
	// The most recent full observation survives scoped work. Coverage is
	// checked against current receipts before a backup can use it.
	Checkpoint         *Operation `json:"checkpoint,omitempty"`
	CheckpointEvidence string     `json:"checkpointEvidence,omitempty"`

	// Revision binds a writer to the last snapshot it read or published.
	// It is local to this process and never travels in a backup.
	Revision    [32]byte            `json:"-"`
	Rotation    *GrantRotation      `json:"rotation,omitempty"`
	Generations map[string][]Record `json:"generations,omitempty"`
	Retired     map[string][]Record `json:"retired,omitempty"`
	Last        *Operation          `json:"last,omitempty"`
	Records     map[string]Record   `json:"records"`
}

// Intents are the durable commitments that must finish before a context may
// change. A gate asks this view, so a new kind of intent cannot be forgotten.
type Intents struct {
	replacement *Replacement
	rotation    *GrantRotation
}

func (s *State) OpenIntents() Intents {
	return Intents{replacement: s.Replacement, rotation: s.Rotation}
}

func (i Intents) Replacement() *Replacement { return i.replacement }

func (i Intents) HasReplacement() bool { return i.replacement != nil }

func (i Intents) HasRotation() bool { return i.rotation != nil }

func (i Intents) Any() bool { return i.HasReplacement() || i.HasRotation() }

type Decision struct {
	Progress     CheckProgress `json:"progress,omitzero"`
	TakeBack     *TakeBack     `json:"takeBack,omitempty"`
	Continuation string        `json:"continuation,omitempty"`
	Pin          string        `json:"pin,omitempty"`
	Step         string        `json:"step"`
	Decision     string        `json:"decision"`
	Reason       string        `json:"reason,omitempty"`
	Note         string        `json:"note,omitempty"`
	Next         string        `json:"next,omitempty"`
}

// StepTracker observes bounded steps without changing the durable operation.
// The returned context can carry a per-step observer for provider activity.
// Concurrent steps may finish in any order.
type StepTracker func(context.Context, int, string, bool) (context.Context, func(bool))

func (track StepTracker) start(ctx context.Context, index int, id string, checking bool) (context.Context, func(bool)) {
	if track == nil {
		return ctx, func(bool) {}
	}
	return track(ctx, index, id, checking)
}

// OutputOpener opens the retained output of one execution of a step: its
// observation and effect attempt. It returns the context they run under and
// a finish that ends the output and names the path it kept, or "". Only the
// first finish counts; finish(false) discards the output. A fault keeps none
// and never stops the step.
type OutputOpener func(context.Context, string) (context.Context, func(bool) string)

func (open OutputOpener) start(ctx context.Context, step string) (context.Context, func(bool) string) {
	if open == nil {
		return ctx, func(bool) string { return "" }
	}
	return open(ctx, step)
}

type Execution struct {
	Output   OutputOpener
	Track    StepTracker
	Dispatch Dispatcher
	// CheckStopped admits the stop of the recorded attempt's worker (SAFETY-56,
	// SAFETY-61); its refusal names what is missing.
	CheckStopped func(plan.Step, Record) error
	State        *State
	Operation    *Operation
	Drivers      map[string]Driver
	Save         func(*State) error
}

// One budget covers re-observation, action and confirmation. Built-ins
// also bound their own calls, within the operation's step deadline.
func deadline(s plan.Step) time.Duration {
	if s.Timeout == "" {
		return 30 * time.Minute
	}
	limit, err := time.ParseDuration(s.Timeout)
	if err != nil || limit <= 0 {
		return 0
	}
	return limit
}

func (e Execution) record(id string, r Record) error {
	// The journal lock makes archiving and replacing one durable write.
	if old := e.State.Records[id]; old.Outcome == "done" && r.Outcome == "unknown" && r.Creator == e.Operation.ID && r.PriorAttempt == 0 {
		if e.State.Generations == nil {
			e.State.Generations = map[string][]Record{}
		}
		e.State.Generations[id] = append(e.State.Generations[id], old)
	}
	r.ObservedAt = time.Now().UTC()
	e.State.Records[id] = r
	return e.Save(e.State)
}

// Execute validates coverage before the first effect and rechecks each
// target at its execution boundary. An interrupted intent stays unknown.
func (e Execution) Execute(ctx context.Context, approved []Decision) error {
	steps := e.Operation.Plan.Steps
	if len(approved) != len(steps) {
		return errors.New("incomplete preview")
	}
	seen := map[string]bool{}
	for i, s := range steps {
		if deadline(s) == 0 {
			return errors.New("invalid step timeout")
		}
		if seen[s.ID] || s.ID == "" || slices.ContainsFunc(s.Needs, func(n string) bool { return !seen[n] }) {
			return errors.New("plan.cycle: invalid step order")
		}
		seen[s.ID] = true
		switch approved[i].Decision {
		case "unchanged", "record", "create", "update", "prepare":
		default:
			return fmt.Errorf("step %s has no executable decision", s.ID)
		}
		if approved[i].Step != s.ID || e.Drivers[s.ID] == nil {
			return fmt.Errorf("no verified driver for %s", s.ID)
		}
	}
	if err := e.State.checkPlan(e.Operation); err != nil {
		return err
	}
	e.State.Last = e.Operation
	if e.State.Records == nil {
		e.State.Records = map[string]Record{}
	}
	if err := e.Save(e.State); err != nil {
		return err
	}
	if err := e.schedule(ctx, approved); err != nil {
		return err
	}
	e.Operation.Ended = time.Now().UTC()
	e.Operation.Complete = true
	return e.Save(e.State)
}

func sameTakeBack(a, b *TakeBack) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (e Execution) executeStep(ctx context.Context, s plan.Step, rec Record, approved Decision, save func(string, Record) error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	ctx, finish := e.Output.start(ctx, s.ID)
	defer finish(false)
	d, o := e.inspect(ctx, s, rec)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Deferred inputs never authorize adopting a foreign resource or changing
	// an existing one. A previously recorded identity cannot use this path.
	if approved.Decision == "prepare" && rec.Outcome == "" && len(s.Needs) > 0 && d.TakeBack == nil && (d.Decision == "create" || d.Decision == "unchanged" || d.Decision == "record") {
		approved = d
	}
	if approved.Decision == "prepare" && deferred(s, rec) && len(s.Needs) > 0 && o.Verified && rec.Identity == o.Identity && (d.Decision == "unchanged" || d.Decision == "record") {
		approved = d
	}
	if d.Decision == "prepare" || d.Decision == "blocked" || d.Decision != approved.Decision || d.Pin != approved.Pin || d.Continuation != approved.Continuation || !sameTakeBack(d.TakeBack, approved.TakeBack) {
		reportBlocked(ctx, d)
		reportOutput(ctx, finish(true))
		return false, nil
	}
	if s.OptionalSecret && o.State == "absent" && !o.Stopped && d.Decision == "unchanged" {
		// An invocation login is never a durable credential receipt.
		return true, nil
	}
	if d.TakeBack != nil {
		rec.Creator = d.TakeBack.Creator
	}
	recipeCommit := rec.Commit
	if rec.Outcome == "done" && d.Decision == "create" && o.State == "absent" && o.Stopped {
		// A verified loss starts a new installation. Preserve only the
		// operator's disposition and a monotonically increasing attempt number.
		rec = Record{Disposition: rec.Disposition, Attempt: rec.Attempt, CreationCommit: e.Operation.Commit, Initial: s.Initial, Profile: s.Profile}
	}
	if rec.Initial == "" {
		rec.Initial = s.Initial
		if s.Initial != "" {
			rec.CreationCommit = e.Operation.Commit
		}
	}
	if rec.Profile == nil {
		rec.Profile = s.Profile
	}
	rec.ServiceTag, rec.ServiceImage = s.ServiceTag, s.ServiceImage
	rec.ApprovedPin = approved.Pin
	rec.Continuation = approved.Continuation
	rec.Action = s.Action
	if s.Binding != nil {
		rec.Recipe = &s
		rec.Sources = e.Operation.Commits
	}
	rec.Immutable = s.Immutable
	if len(s.ImmutableMembers) > 0 {
		members := maps.Clone(s.ImmutableMembers)
		maps.Copy(members, rec.ImmutableMembers)
		rec.ImmutableMembers = members
	}
	rec.Object = s.Object
	rec.Needs = slices.Clone(s.Needs)
	rec.Pins = e.Operation.SecretVersions
	rec.Commit = e.Operation.Commit
	if s.Binding != nil && rec.Disposition == "retain" {
		// The binding no longer appears in the current blueprint. Keep its
		// source while advancing the selected Git content independently.
		rec.Commit = recipeCommit
		rec.Sources = maps.Clone(e.Operation.Commits)
		rec.Sources[api.Blueprint] = recipeCommit
	}
	if d.Decision == "update" && rec.Outcome == "done" {
		rec.PriorAttempt, rec.PriorRequest = rec.Attempt, rec.Request
	}
	rec.Request = s.Request
	rec.Operation = e.Operation.ID
	if d.Decision == "create" || d.Decision == "update" {
		if rec.Creator == "" {
			rec.Creator = e.Operation.ID
			rec.Registered = e.Operation.Started
		}
		rec.Attempt++
		rec.Outcome = "unknown"
		rec.StopRequired = e.CheckStopped != nil && s.Action != "generate" && s.Action != "require"
		rec.Worker = nil
		if rec.StopRequired {
			var err error
			if ctx, rec.Worker, err = e.Dispatch.start(ctx); err != nil {
				return false, err
			}
		}
		if err := save(s.ID, rec); err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		driver := e.Drivers[s.ID]
		actionErr := driver.Act(ctx, s, rec)
		reportCause(ctx, actionErr, noteOutput(ctx, "the effect failed", actionErr))
		var observed Observation
		var err error
		if ctx.Err() == nil {
			observed, err = driver.Observe(ctx, s, rec)
			noteOutput(ctx, "the observation after the effect failed", err)
		}
		if kept := finish(true); kept != "" {
			reportOutput(ctx, kept)
			rec.Output = kept
			if err := save(s.ID, rec); err != nil {
				return false, err
			}
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if actionErr != nil {
			if err == nil && observed.State == "absent" && observed.Stopped {
				rec.Outcome = "failed"
				rec.StopRequired = false
				if err = save(s.ID, rec); err != nil {
					return false, err
				}
				return false, nil
			}
			// A crashed controller cannot clear the pre-dispatch marker, and
			// a transport error alone cannot prove the worker stopped.
			if rec.StopRequired {
				return false, errStopUnproved
			}
		}
		if err != nil || observed.State != "present" || !observed.Verified || observed.Identity == "" || observed.Pin != approved.Pin || d.Decision == "update" && observed.Identity != rec.Identity {
			return false, nil
		}
		o = observed
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if keeper, ok := e.Drivers[s.ID].(Keeper); ok {
		if err := keeper.Keep(ctx, s, o); err != nil {
			return false, err
		}
	}
	rec.Receipts = slices.Clone(o.Receipts)
	rec.Access = slices.Clone(o.Access)
	rec.Identity = o.Identity
	rec.Outcome = "done"
	rec.StopRequired = false
	rec.PriorAttempt, rec.PriorRequest = 0, ""
	if err := save(s.ID, rec); err != nil {
		return false, err
	}

	return true, nil
}
