package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

// Each bound is the fewest invocations of a journey's retry verb the spec
// permits to converge a store killed at its worst write, so a journey that
// needs one more has a defect and one that never needs its whole bound fails
// the harness.
const (
	// killBoundFreshApply is one apply. A kill after a block's running
	// record lands and before its outcome does leaves the block running, which
	// the next invocation observes before it starts anything
	// (specs/state-reconciliation.md, Block transitions and its running-block
	// rule). A kill before the effect ran makes that observation prove no
	// effect, so the block is failed; a resolution is not an attempt, so the
	// same invocation retries it and starts what waits on it (scheduler.go's
	// observed and worked rules). One block runs at a time, so no kill leaves
	// two.
	killBoundFreshApply = 1
	// killBoundDestroy is one destroy, for the same reason: a kill before a
	// removal's effect leaves its block running with the target present, which
	// the next destroy observes, finds not removed and leaves failed, and
	// retries in the same invocation.
	killBoundDestroy = 1
	// killBoundContinuation is one apply: the continuation's own retry of the
	// failed block is killed exactly as a fresh attempt is, and is observed and
	// retried the same way.
	killBoundContinuation = 1
	// killBoundSupersede is one destroy. A fresh destroy over an incomplete
	// apply observes every unproved block before it registers (Resolution
	// outcomes) and then removes every block the apply started, failed or done
	// alike (Continuation and removal), all in one invocation, and a destroy
	// over no operation releases what an interrupted registration left, or
	// reclaims the claim an apply killed before its running evidence left, in
	// the same invocation (Lifecycle unit): no rule leaves anything for a
	// second one.
	killBoundSupersede = 1
	// killBoundSettled is one apply. Over a completed apply no block is
	// unproved, failed or pending, so an apply of unchanged input is the verb
	// with nothing left to do: no block transition (Block transitions) and no
	// continuation (Continuation and removal) asks for a second invocation.
	killBoundSettled = 1
	// killBoundReclaim is one destroy. It removes an apply that started beside
	// an earlier apply's claim, wherever that apply was killed, exactly as
	// killBoundSupersede's destroy does. Its registration, or its release of
	// what an interrupted registration left, and its pristine publication each
	// reclaim every claim that holds nothing (Context mutation evidence), and a
	// reclaim removes a claim's children before the claim, so a claim whose
	// reclaim was killed part way still holds nothing and goes with the
	// destroy's.
	killBoundReclaim = 1
	// killBoundLagging is one apply. An apply over a failed apply whose blocks
	// are all done only finalizes it (Lifecycle unit): it records the
	// operation done and then publishes its implied evidence, and an apply over what
	// a kill before either write left finalizes the rest before it settles.
	killBoundLagging = 1
	// killBoundReplacement is one destroy, as killBoundDestroy is. A destroy
	// over that failed apply replaces it with a removal of its whole frozen
	// plan (Continuation and removal), so a kill before one of that removal's
	// effects leaves the block running with the target present, which the
	// next destroy observes, finds not removed and leaves failed, and retries
	// in the same invocation.
	killBoundReplacement = 1
	// killBoundPartial is one destroy, as killBoundDestroy is. A fresh
	// destroy over an apply whose lost attempt left its target part way
	// realized resolves that block to failed before it registers (Resolution
	// outcomes) and then removes it with every other block the apply started,
	// so a kill before or inside that resolution leaves it for the next
	// destroy to observe again. A kill before the removal's effect on it
	// leaves it running with the target still part way there, which the next
	// destroy observes, finds not removed and leaves failed, and retries in
	// the same invocation.
	killBoundPartial = 1
	// killBoundUnraised is one destroy. An apply killed after its claim and
	// before its running evidence landed leaves that claim under pristine
	// evidence, and a destroy that settles beside it reclaims it in a
	// transaction of its own (Lifecycle unit, Context mutation evidence). A
	// reclaim killed part way leaves a claim that still holds nothing, which
	// the next settling destroy reclaims.
	killBoundUnraised = 1
	// killBoundKeepGoing is two destroys. Its host refuses one removal once, on
	// that removal's own host, so a keep-going destroy killed before the
	// refusal reached the host meets it on the first retry, which removes
	// every independent block and fails, and the second removes the rest. One
	// killed after the refusal needs only one.
	killBoundKeepGoing = 2
	// killBoundLostOnce is two applies, for the same reason: its host loses
	// one apply's result once, after realizing it part way, so an apply killed
	// before that effect reached the host loses it on the first retry, which
	// records the attempt unknown, and the second observes it partial and
	// converges it. One killed after the loss needs only one.
	killBoundLostOnce = 2
	// killBoundStagedThenWhole is two destroys. A whole destroy over a
	// trimmed staged destroy raises its evidence before it registers, so one
	// killed before its index lands leaves that staged destroy current and due
	// its finalization: the first retry completes it at the floor it froze and
	// settles, taking back nothing more, and only the second is whole. One
	// killed after its index landed needs only one.
	killBoundStagedThenWhole = 2
	// killBoundPowerTargets is two destroys. A destroy killed after it raised
	// its evidence and before its index landed leaves the apply due its
	// finalization, and over Machines whose power entry reads, the first retry
	// only finalizes it and settles before it reads them; the second removes.
	killBoundPowerTargets = 2
)

// killLedger names every kill point whose store fails the harness today, by
// "<journey>/<operation> <target>#<occurrence>" with the operation identity
// elided, prefixed by "<mode> " in every mode but a kill, and the backlog
// item (B<n>) that repairs it. It is exact: a failing point missing from it,
// an entry naming a point no journey reaches, and an entry whose point now
// passes all fail, so it only shrinks.
func killLedger() map[string]string {
	return map[string]string{
		// A rebind continuation stopped after its custody issued the new
		// binding and before its resume transaction recorded it leaves that
		// binding named by no operation; a continuation releases only what a
		// fresh transition issued, so the retry issues another and the orphan
		// stays until the next fresh transition collects it.
		"rebind-continuation/append <op>/operation.jsonl#1":        "B2046",
		"rebind-continuation/publish evidence#1":                   "B2046",
		"rebind-continuation/replace <op>/status.json#1":           "B2046",
		"cancel rebind-continuation/append <op>/operation.jsonl#1": "B2046",
		"cancel rebind-continuation/publish evidence#1":            "B2046",
		"cancel rebind-continuation/replace <op>/status.json#1":    "B2046",
		"fault rebind-continuation/append <op>/operation.jsonl#1":  "B2046",
		"fault rebind-continuation/publish evidence#1":             "B2046",
		"fault rebind-continuation/replace <op>/status.json#1":     "B2046",
	}
}

// killHost is the host every block of a journey acts on. Blocks run on their
// own goroutines, so what it records is guarded, and it never holds its lock
// across a log write, because a kill snapshots it from inside that write.
type killHost struct {
	mutex       sync.Mutex
	workspace   *testWorkspace
	definitions []reconciliation.BlockDefinition
	realized    map[string]bool
	// rejected names each block whose evidence its validator refuses.
	rejected map[string]bool
	// effects counts every apply and destroy the host received, by verb and
	// block, whatever it did.
	effects map[string]int
	// attempts names the exact durable starts proved when the host was called.
	attempts map[killEffectAttempt]string
	// failures is how many more applies of a block fail with a typed failure.
	failures map[string]int
	// lost is how many more applies of a block lose their result after
	// realizing it part way, as an adapter whose process died does.
	lost map[string]int
	// partial holds each block realized part way and this context's own,
	// foreign each block whose target a foreign object of the same identity
	// holds, and silent each block whose host does not answer an observation.
	partial, foreign, silent map[string]bool
	// online names the services of the online-removal journey. Its Machines
	// are already stopped by the operator, so every durable boundary on both
	// sides of the deferred stop proof can be killed in one invocation.
	online map[string]bool
	// runsOn names the Machines each online service runs on.
	runsOn map[string][]string
	// preStop names the steps of the stop-gate journey removed before their
	// Machines stop.
	preStop map[string]bool
	// claims names the artifact servers beside a that each plan claims, so a
	// journey can hold the claim of an object a staged destroy takes back.
	claims []string
	// marks names, per kept node, the removal and step its root disk's reset
	// names.
	marks map[string]string
	// keptOnline names, by block, the Machines whose removal on them runs while
	// they stay powered on, so a staged destroy keeps them running.
	keptOnline map[string][]string
	// local makes each refused removal a failure on its own host, which a
	// keep-going destroy continues past.
	local bool
	// abandonable names the blocks whose removal an operator may abandon,
	// leaving what the host holds of them in place.
	abandonable map[string]bool
	// hostedOn names, by block, the Machine that hosts it, whose abandonment
	// abandons it too.
	hostedOn map[string]string
	// declared names the blocks whose removal declares no action of its own,
	// so the engine settles it and leaves the host's state in place.
	declared map[string]bool
	// expiries is how many more applies of a block find the proofs of its
	// proof-window group expired and unused, before any effect.
	expiries map[string]int
	// powered holds the power of each Machine of the power-session journey,
	// whose engine session starts and returns it.
	powered map[string]bool
}

type killEffectAttempt struct {
	operation, block string
	number           int
}

func newKillHost(definitions []reconciliation.BlockDefinition, workspace *testWorkspace) *killHost {
	return &killHost{
		workspace: workspace, definitions: definitions,
		realized: map[string]bool{}, effects: map[string]int{}, attempts: map[killEffectAttempt]string{}, failures: map[string]int{},
		lost: map[string]int{}, partial: map[string]bool{}, foreign: map[string]bool{}, silent: map[string]bool{}, marks: map[string]string{}, expiries: map[string]int{},
	}
}

func (h *killHost) clone(workspace *testWorkspace) *killHost {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return &killHost{
		workspace: workspace, definitions: h.definitions,
		realized: maps.Clone(h.realized), rejected: maps.Clone(h.rejected),
		effects: maps.Clone(h.effects), attempts: maps.Clone(h.attempts), failures: maps.Clone(h.failures),
		lost: maps.Clone(h.lost), partial: maps.Clone(h.partial), foreign: maps.Clone(h.foreign), silent: maps.Clone(h.silent), online: maps.Clone(h.online), runsOn: h.runsOn, preStop: maps.Clone(h.preStop),
		claims: h.claims, marks: maps.Clone(h.marks), keptOnline: h.keptOnline, local: h.local, abandonable: h.abandonable, hostedOn: h.hostedOn, declared: h.declared, powered: maps.Clone(h.powered),
		expiries: maps.Clone(h.expiries),
	}
}

func (h *killHost) requiresOnlineRemoval(block reconciliation.Block) bool {
	return h.online[block.ID]
}

func (h *killHost) runsOnMachines(block reconciliation.Block) []string {
	return h.runsOn[block.ID]
}

func (h *killHost) requiresPreStopRemoval(block reconciliation.Block) bool {
	return h.preStop[block.ID]
}

func (*killHost) Contract() capability.Contract {
	return capability.Contract{ProbesQuiescence: true, Outputs: []capability.Output{{Name: "kubeconfig", Identity: capability.IdentityMaterial}}}
}

func (*killHost) declaredOutputs(block reconciliation.Block) []ProducedOutput {
	if block.ID != killProducer {
		return nil
	}
	return []ProducedOutput{{Name: "kubeconfig", Location: ownAccess(block.ID)}}
}

func (h *killHost) Claimed(catalog api.Catalog) []string {
	return plannedKinds(h.definitions, catalog)
}

func (h *killHost) Plan(_ context.Context, input PlanInput) (CapabilityPlan, error) {
	definitions := slices.DeleteFunc(slices.Clone(h.definitions), func(d reconciliation.BlockDefinition) bool { return d.Kind == "Machine" })
	if input.Preparation != nil {
		definitions = slices.DeleteFunc(definitions, func(d reconciliation.BlockDefinition) bool { return d.ID == "installation" })
	}
	reservations := []infrastructureservices.HostReservation{{
		Context: testContextName, Kind: "artifact-server", Service: "a", Keys: []string{"socket:192.0.2.1:8443"},
	}}
	for index, service := range h.claims {
		reservations = append(reservations, infrastructureservices.HostReservation{
			Context: testContextName, Kind: "artifact-server", Service: service, Keys: []string{fmt.Sprintf("socket:192.0.2.%d:8443", index+2)},
		})
	}
	return CapabilityPlan{Definitions: definitions, Reservations: reservations, Secrets: []string{"artifact-server-tls"}}, nil
}

func (*killHost) SecretReferences(reconciliation.Block) ([]string, error) {
	return []string{"artifact-server-tls"}, nil
}

func (h *killHost) Removal(_ context.Context, block reconciliation.Block) (Removal, error) {
	removal := Removal{
		Description: "remove the host state of " + block.Object,
		Impacts:     []string{"remove-host-state " + block.Object},
		Groups:      []reconciliation.Group{{ID: "remove", Description: "remove it", Machines: []string{block.Object}}},
	}
	if block.ID == killProducer {
		removal.Effects = []reconciliation.LocatedEffect{reconciliation.RemovedEffect(reconciliation.EffectConfiguration, ownAccess(block.ID), "what "+block.Object+" opens")}
	}
	return removal, nil
}

func (h *killHost) Quiescent(context.Context, Probe) (Quiescence, error) {
	return Quiescence{State: Quiescent, Reason: "nothing it owns is in use"}, nil
}

func (h *killHost) Apply(ctx context.Context, execution Execution) (Result, error) {
	return h.effect(ctx, execution, reconciliation.Apply)
}

func (h *killHost) Destroy(ctx context.Context, execution Execution) (Result, error) {
	return h.effect(ctx, execution, reconciliation.Destroy)
}

// effect realizes or clears one block between two log records, so a kill can
// fall on either side of it.
func (h *killHost) effect(ctx context.Context, execution Execution, verb reconciliation.Verb) (Result, error) {
	block := execution.Block.ID
	if expired := h.expired(verb, block); len(expired) != 0 {
		return Result{Outcome: reconciliation.OutcomeFailed}, ProofExpired{Objects: expired, Refusal: failure("lifecycle.state", "the proofs of "+block+" expired", "")}
	}
	if verb == reconciliation.Apply && block == killPreparer && execution.Prepare != nil {
		// The before-state lands before any effect, so a kill on either side
		// of its write leaves the host untouched.
		if err := execution.Prepare(ctx, json.RawMessage(`{"block":"`+block+`"}`)); err != nil {
			return Result{Outcome: reconciliation.OutcomeFailed}, err
		}
	}
	killLog(ctx, execution, "converging")
	attempt := killEffectAttempt{operation: execution.Operation, block: block, number: execution.Attempt}
	recorded := h.provesAttempt(recordingContext(ctx), attempt, verb)
	h.mutex.Lock()
	effect := string(verb) + " " + block
	h.effects[effect]++
	if recorded {
		h.attempts[attempt] = effect
	}
	failing := block
	if verb == reconciliation.Destroy {
		failing = "destroy " + block
	}
	refused := h.failures[failing] > 0
	lost := verb == reconciliation.Apply && !refused && h.lost[block] > 0
	switch {
	case refused:
		h.failures[failing]--
	case lost:
		h.lost[block]--
		h.partial[block] = true
	default:
		h.realized[block] = verb == reconciliation.Apply
		delete(h.partial, block)
		if verb == reconciliation.Destroy {
			// A deleted Machine is a deleted VM, whose root disk and the mark
			// a reset left on it go with it.
			delete(h.marks, execution.Block.Object)
		}
	}
	h.mutex.Unlock()
	if refused && h.local && verb == reconciliation.Destroy {
		return Result{Outcome: reconciliation.OutcomeFailed}, targetLocalRemoval.Fail("the host refused the removal of "+block, "restore the host's removal of "+block)
	}
	if refused {
		return Result{Outcome: reconciliation.OutcomeFailed}, failure("lifecycle.state", "the host refused "+block, "")
	}
	if lost {
		return Result{Outcome: reconciliation.OutcomeUnknown}, nil
	}
	killLog(ctx, execution, "converged")
	return Result{Outcome: reconciliation.OutcomeChanged, Evidence: killEvidence(block, verb == reconciliation.Apply), Produced: killProduced(block, true)}, nil
}

// expired names the objects whose proofs one apply of block finds expired.
func (h *killHost) expired(verb reconciliation.Verb, block string) []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if verb != reconciliation.Apply || h.expiries[block] < 1 {
		return nil
	}
	h.expiries[block]--
	var objects []string
	for _, definition := range h.definitions {
		if definition.ProofWindow != nil && definition.ProofWindow.Dependent == block {
			objects = append(objects, definition.Object)
		}
	}
	return objects
}

// killProducer is the block whose proved completion leaves material the
// engine keeps in custody, as an installation leaves its administrator
// access. It offers that material on its removal too, which the engine must
// discard.
const killProducer = "a"

// killPreparer is the block whose apply records its before-state through the
// attempt's prepared record before it acts, as a vSphere creation records its
// intent.
const killPreparer = "b"

func killProduced(block string, realized bool) []Produced {
	if block != killProducer || !realized {
		return nil
	}
	return []Produced{{Name: "kubeconfig", Identity: "the cluster of " + block, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("kubeconfig of " + block)})}}
}

// Observe answers an apply's resolution from the host alone: a realized block
// is the apply's completion, one realized part way is a partial realization
// and one not realized is its absence of effect. A host that does not answer,
// and a foreign object at the block's target, prove none of them.
func (h *killHost) Observe(_ context.Context, execution Execution) (Observation, error) {
	block := execution.Block.ID
	if observation, unproved := h.unproved(block); unproved {
		return observation, nil
	}
	h.mutex.Lock()
	realized, partial := h.realized[block], h.partial[block]
	h.mutex.Unlock()
	switch {
	case realized:
		return Observation{Effect: reconciliation.EffectCompleted, Evidence: killEvidence(block, true), Produced: killProduced(block, true)}, nil
	case partial:
		return Observation{Effect: reconciliation.EffectPartial, Evidence: killEvidence(block, false)}, nil
	}
	return Observation{Effect: reconciliation.EffectNoEffect, Evidence: killEvidence(block, false)}, nil
}

// ObserveRemoval answers a destroy's resolution from the host alone, as a
// production capability's removal observation does: a block no longer
// realized is the removal's completion, one realized part way is a partial
// removal and one still realized is its absence of effect.
func (h *killHost) ObserveRemoval(_ context.Context, execution Execution) (Observation, error) {
	block := execution.Block.ID
	if observation, unproved := h.unproved(block); unproved {
		return observation, nil
	}
	h.mutex.Lock()
	realized, partial := h.realized[block], h.partial[block]
	h.mutex.Unlock()
	switch {
	case realized:
		return Observation{Effect: reconciliation.EffectNoEffect, Evidence: killEvidence(block, true)}, nil
	case partial:
		return Observation{Effect: reconciliation.EffectPartial, Evidence: killEvidence(block, false)}, nil
	}
	return Observation{Effect: reconciliation.EffectCompleted, Evidence: killEvidence(block, false)}, nil
}

// unproved is an observation of a host that does not answer, which returns no
// evidence, or of a foreign object at the block's target, which it names.
func (h *killHost) unproved(block string) (Observation, bool) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	switch {
	case h.silent[block]:
		return Observation{Effect: reconciliation.EffectUnknown}, true
	case h.foreign[block]:
		return Observation{Effect: reconciliation.EffectUnknown, Evidence: json.RawMessage(fmt.Sprintf(`{"block":%q,"foreign":true}`, block))}, true
	}
	return Observation{}, false
}

// Unresolved explains the two observations the host proves nothing from.
func (h *killHost) Unresolved(_ reconciliation.Verb, block reconciliation.Block, evidence json.RawMessage, _ []OwnedBlock) (Unresolved, bool) {
	if len(evidence) == 0 {
		return killSilent(block.ID), true
	}
	if bytes.Contains(evidence, []byte(`"foreign":true`)) {
		return killForeign(block.ID), true
	}
	return Unresolved{}, false
}

func killSilent(block string) Unresolved {
	return Unresolved{Reason: "the host of " + block + " did not answer", Remedy: "restore the host of " + block}
}

func killForeign(block string) Unresolved {
	return Unresolved{Reason: "a foreign object holds the target of " + block, Remedy: "remove the foreign object at the target of " + block}
}

// realizedBlocks names every block the host holds, and each it holds part
// way as partly.
func (h *killHost) realizedBlocks() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	var out []string
	for block, realized := range h.realized {
		if realized {
			out = append(out, block)
		}
	}
	for block := range h.partial {
		out = append(out, block+" (partly)")
	}
	for machine := range h.marks {
		out = append(out, machine+" (blank)")
	}
	slices.Sort(out)
	return out
}

// heldBlocks is realizedBlocks without the blocks an operator may abandon,
// whose host state a completed removal leaves in place by design.
func (h *killHost) heldBlocks() []string {
	return slices.DeleteFunc(h.realizedBlocks(), func(held string) bool {
		block, _, _ := strings.Cut(held, " ")
		return h.abandonable[block] || h.declared[block]
	})
}

func (h *killHost) provesAttempt(ctx context.Context, attempt killEffectAttempt, verb reconciliation.Verb) bool {
	store := testOperationStore(h.workspace.area, h.workspace.logArea, killClock)
	operation, err := store.ReadOperation(ctx, attempt.operation)
	if err != nil || operation.Verb != verb {
		return false
	}
	block, err := store.Block(ctx, attempt.operation, attempt.block)
	if err != nil || block.State != reconciliation.BlockRunning || block.Attempts != attempt.number {
		return false
	}
	record, err := store.Attempt(ctx, attempt.operation, attempt.block, attempt.number)
	return err == nil && record.Phase == "running" && record.Resolution == 0
}

func (h *killHost) effectCount(verb reconciliation.Verb, block string) int {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return h.effects[string(verb)+" "+block]
}

func killLog(ctx context.Context, execution Execution, event string) {
	if execution.Log != nil {
		_ = execution.Log(ctx, operationstore.LogRecord{Event: event, Block: execution.Block.ID})
	}
}

func killEvidence(block string, realized bool) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"block":%q,"realized":%t}`, block, realized))
}

// killDefinitions is the journeys' plan: a, then b, and c beside them.
func killDefinitions() []reconciliation.BlockDefinition {
	a, b, c := definition("a"), definition("b"), definition("c")
	b.Dependencies = []string{"a"}
	return []reconciliation.BlockDefinition{a, b, c}
}

// killRig is one journey's harness and the host it acts on, through a node
// Machine and an installation on it when nodes is set.
type killRig struct {
	harness *harness
	host    *killHost
	nodes   bool
	// wrap is the capability a journey acts through instead of the host
	// itself, built again over every host a kill snapshots.
	wrap func(*killHost) Capability
}

// killNodes is the host acting as a virtual node Machine and an installation
// that booted it, whose removal keeps the node and blanks its root disk.
type killNodes struct {
	*killHost
	machine bool
}

func (n killNodes) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	if n.machine {
		return CapabilityPlan{Definitions: slices.DeleteFunc(slices.Clone(n.definitions), func(d reconciliation.BlockDefinition) bool { return d.Kind != "Machine" })}, nil
	}
	return n.killHost.Plan(ctx, input)
}

func (n killNodes) DeletesMachine(block reconciliation.Block) bool { return block.Kind == "Machine" }

func (n killNodes) nodeMachines(block reconciliation.Block) ([]string, error) {
	if block.Kind == "Machine" {
		return nil, nil
	}
	return []string{"node"}, nil
}

func (n killNodes) KeptHostsRefusal(_ reconciliation.Block, _ RemovalRecords, fate HostFate) KeptHostAnswer {
	if fate == HostsBlanked {
		return AdmittedOnKeptHosts()
	}
	return RefusedOnKeptHosts("its installation recorded a boot")
}

func (n killNodes) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (Removal, error) {
	return n.Removal(ctx, block)
}

// killNodeMachines is the node Machine binding, the only one that reads power.
type killNodeMachines struct{ killNodes }

func (killNodeMachines) StartPowerSecrets(reconciliation.Block) ([]string, error) { return nil, nil }

func (killNodeMachines) StartPower(context.Context, Probe) (Quiescence, error) {
	return Quiescence{State: Quiescent, Reason: "its domain is shut off"}, nil
}

const killResetContract = "machine-kill-root-reset-v1"

func (n killNodes) Contract() capability.Contract {
	contract := n.killHost.Contract()
	contract.RootReset = capability.Identity{Implementation: killResetContract, ContentDigest: "kill-root-reset"}
	return contract
}

func (n killNodes) RootResetSecrets(reconciliation.Block) ([]string, error) { return nil, nil }

func (n killNodes) RootResetRefusal(reconciliation.Block) string { return "" }

func (n killNodes) ResetRootDisk(_ context.Context, reset RootReset) (reconciliation.Outcome, reconciliation.EffectState, error) {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	n.marks[reset.Block.Object] = reset.Removal + "/" + reset.Step
	return reconciliation.OutcomeChanged, reconciliation.EffectCompleted, nil
}

func (n killNodes) ObserveRootDisk(_ context.Context, reset RootReset) (reconciliation.EffectState, error) {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	if n.marks[reset.Block.Object] == reset.Removal+"/"+reset.Step {
		return reconciliation.EffectCompleted, nil
	}
	return reconciliation.EffectNoEffect, nil
}

func (r *killRig) resolver(host *killHost) CapabilityResolver {
	if r.wrap != nil {
		return testResolver{capability: r.wrap(host)}
	}
	if !r.nodes {
		return killResolverOf(host)
	}
	return keptResolver{
		{Kind: "Machine", Implementation: "node-machine-v1", Family: reconciliation.ManagedMachineFamily}: killNodeMachines{killNodes{host, true}},
		{Kind: "OpenShiftCluster", Implementation: "install-v1"}:                                          killNodes{host, false},
	}
}

func newKillRig(t *testing.T) *killRig {
	t.Helper()
	h := newPlannedHarness(t, killDefinitions())
	host := newKillHost(killDefinitions(), h.workspace)
	h.reconfigure(func(c *TestConfig) { c.Capabilities = killResolverOf(host) })
	return &killRig{harness: h, host: host}
}

// adopt makes what a kill left the rig's own, so a journey can start from an
// invocation killed at one of its writes.
func (r *killRig) adopt(snapshot *killSnapshot) {
	r.harness.service = r.over(snapshot)
	r.harness.workspace, r.harness.binder, r.host = snapshot.workspace, snapshot.binder, snapshot.host
}

// killSnapshot is everything durable at one kill point: the workspace, the
// Secret bindings the invocation had reached and the host.
type killSnapshot struct {
	workspace *testWorkspace
	binder    *testBinder
	host      *killHost
}

// capture copies the rig as it is at a kill point. A write about to land in
// live hands over that area's files, which are copied rather than read again
// because the write holds the area.
func (r *killRig) capture(live *memoryArea, files map[string][]byte) *killSnapshot {
	workspace := killCloneWorkspace(r.harness.workspace, live, files)
	return &killSnapshot{
		workspace: workspace,
		binder:    killCloneBinder(r.harness.binder),
		host:      r.host.clone(workspace),
	}
}

// over is the harness's own service acting on a snapshot instead.
func (r *killRig) over(snapshot *killSnapshot) Service {
	return r.harness.service.reconfigured(func(c *TestConfig) {
		c.Workspace = snapshot.workspace
		c.Binder = snapshot.binder
		c.Capabilities = r.resolver(snapshot.host)
		if snapshot.host.powered != nil {
			c.Options.DriveMachine = killDriver(snapshot.host)
		}
	})
}

// killDriver is the power plant of the power-session journey's Machines.
func killDriver(host *killHost) func(context.Context, Execution, BlockEvidence, bool) error {
	return func(_ context.Context, _ Execution, proof BlockEvidence, on bool) error {
		host.mutex.Lock()
		defer host.mutex.Unlock()
		host.powered[proof.Block.ID] = on
		return nil
	}
}

func killCloneJournal(area, live *memoryArea, files map[string][]byte) *memoryArea {
	if area == nil {
		return nil
	}
	return killCloneArea(area, live, files)
}

func killCloneArea(area, live *memoryArea, files map[string][]byte) *memoryArea {
	if area != live {
		return area.clone()
	}
	copied := newArea()
	for name, data := range files {
		copied.files[name] = slices.Clone(data)
	}
	// The write about to land holds the live area, so its directories are
	// read as they stand rather than through its lock.
	maps.Copy(copied.directories, live.directories)
	return copied
}

func killCloneReservations(reservations []infrastructureservices.HostReservation) []infrastructureservices.HostReservation {
	if reservations == nil {
		return nil
	}
	out := make([]infrastructureservices.HostReservation, 0, len(reservations))
	for _, reservation := range reservations {
		reservation.Keys = slices.Clone(reservation.Keys)
		out = append(out, reservation)
	}
	return out
}

func killCloneSources(sources desiredstate.Sources) desiredstate.Sources {
	sources.Roots = slices.Clone(sources.Roots)
	sources.Files = slices.Clone(sources.Files)
	sources.SkippedSecrets = slices.Clone(sources.SkippedSecrets)
	return sources
}

func killCloneFiles(files map[string][]byte) map[string][]byte {
	if files == nil {
		return nil
	}
	copied := make(map[string][]byte, len(files))
	for name, data := range files {
		copied[name] = slices.Clone(data)
	}
	return copied
}

func killCloneRevisions(revisions map[string]desiredstate.Sources) map[string]desiredstate.Sources {
	if revisions == nil {
		return nil
	}
	copied := make(map[string]desiredstate.Sources, len(revisions))
	for name, sources := range revisions {
		copied[name] = killCloneSources(sources)
	}
	return copied
}

func killCloneInput(input *InputCapacity) *InputCapacity {
	if input == nil {
		return nil
	}
	copied := *input
	return &copied
}

// killCloneWorkspace deep-copies a workspace, including its controller state
// and both areas.
func killCloneWorkspace(w *testWorkspace, live *memoryArea, files map[string][]byte) *testWorkspace {
	copied := &testWorkspace{
		area: killCloneArea(w.area, live, files), logArea: killCloneArea(w.logArea, live, files), runArea: killCloneArea(w.runArea, live, files),
		journal:  killCloneJournal(w.journal, live, files),
		evidence: slices.Clone(w.evidence), reservations: killCloneReservations(w.reservations),
		controller: w.controller, inputs: killCloneSources(w.inputs),
		mutations: w.mutations, runs: w.runs, binds: w.binds,
		areas: maps.Clone(w.areas), retained: slices.Clone(w.retained),
		failPublish: w.failPublish, revision: w.revision, ownershipID: w.ownershipID,
		foreign: killCloneReservations(w.foreign), input: killCloneInput(w.input),
		revisions: killCloneRevisions(w.revisions), clientFiles: killCloneFiles(w.clientFiles),
	}
	state := &copied.controller.State
	state.Bindings = slices.Clone(state.Bindings)
	state.ToolSources = slices.Clone(state.ToolSources)
	state.Reservations = killCloneReservations(state.Reservations)
	copied.controller.Sources = killCloneSources(copied.controller.Sources)
	return copied
}

func killCloneBinder(b *testBinder) *testBinder {
	material := make(map[string]secrets.Material, len(b.material))
	maps.Copy(material, b.material)
	var pins map[string]map[string]string
	if b.pins != nil {
		pins = make(map[string]map[string]string, len(b.pins))
		for binding, pinned := range b.pins {
			pins[binding] = maps.Clone(pinned)
		}
	}
	return &testBinder{
		bound: slices.Clone(b.bound), released: slices.Clone(b.released), issued: b.issued, material: material,
		bindErr: b.bindErr, releaseErr: b.releaseErr, bindingsErr: b.bindingsErr,
		produced: maps.Clone(b.produced), unproved: maps.Clone(b.unproved), identities: maps.Clone(b.identities), journal: slices.Clone(b.journal), produceErr: b.produceErr, withdrawErr: b.withdrawErr,
		versions: maps.Clone(b.versions), pins: pins, versionMaterial: b.versionMaterial, rebinds: slices.Clone(b.rebinds), declared: b.declared,
	}
}

var killError = errors.New("killed at a durable write")

// killMode is how an armed write interrupts its invocation.
type killMode string

const (
	// killModeKill is a process dying at the write: it and every write after it
	// fail, and what was durable just before it is judged.
	killModeKill killMode = "kill"
	// killModeExit is a kill whose recovery runs the exit status names instead
	// of the journey's retry verb.
	killModeExit killMode = "exit"
	// killModeCancel is a signal at the write: the invocation's context is
	// cancelled and the write fails with it, and every cleanup write production
	// makes under its recording context still lands, so the store the
	// invocation leaves when it returns is judged.
	killModeCancel killMode = "cancel"
	// killModeFault is one write that fails while the process continues: every
	// later write lands, so the store the invocation leaves is judged.
	killModeFault killMode = "fault"
)

// killModes is every mode the harness sweeps each journey in.
func killModes() []killMode {
	return []killMode{killModeKill, killModeExit, killModeCancel, killModeFault}
}

// dies reports whether every write after the armed one fails too.
func (m killMode) dies() bool { return m == killModeKill || m == killModeExit }

// live reports whether the store judged is the one the invocation leaves
// when it returns rather than a snapshot taken at the armed write.
func (m killMode) live() bool { return !m.dies() }

// killPoints names every durable write of one invocation in order and, when
// armed at one of them, by its ordinal or its key, interrupts the invocation
// there as its mode says: a kill snapshots the rig just before the write
// lands and fails it and every write after it.
type killPoints struct {
	mutex    sync.Mutex
	mode     killMode
	at       int
	key      string
	keys     []string
	counts   map[string]int
	fired    bool
	snapshot *killSnapshot
	// cancel cancels the invocation's context in the cancel mode.
	cancel context.CancelFunc
}

func (k *killPoints) next(point string) (fire, dead bool) {
	k.mutex.Lock()
	defer k.mutex.Unlock()
	if k.fired && (k.mode == "" || k.mode.dies()) {
		return false, true
	}
	k.counts[point]++
	key := point + "#" + strconv.Itoa(k.counts[point])
	k.keys = append(k.keys, key)
	if !k.fired && (len(k.keys) == k.at || key == k.key) {
		k.fired = true
		return true, false
	}
	return false, false
}

// interrupt is what the armed write returns: a kill keeps the rig as it is
// before the write, a cancellation cancels the invocation's context first.
func (k *killPoints) interrupt(capture func() *killSnapshot) error {
	switch k.mode {
	case killModeCancel:
		k.cancel()
		return context.Canceled
	case killModeFault:
		return killError
	}
	k.keep(capture())
	return killError
}

func (k *killPoints) keep(snapshot *killSnapshot) {
	k.mutex.Lock()
	defer k.mutex.Unlock()
	k.snapshot = snapshot
}

// arm names every durable write of the rig to points: each write to either
// operation area, each publication outside them, each Secret binding the
// custody store issues or releases, and each produced publication or
// withdrawal it performs.
func (r *killRig) arm(points *killPoints) {
	w := r.harness.workspace
	for _, area := range []*memoryArea{w.area, w.logArea, w.runArea, w.journal} {
		prefix := ""
		if area == w.journal {
			prefix = "journal/"
		}
		area.ensures = true
		area.landing = func(operation, target string, files map[string][]byte) error {
			fire, dead := points.next(operation + " " + prefix + killElide(target))
			if fire {
				return points.interrupt(func() *killSnapshot { return r.capture(area, files) })
			}
			if dead {
				return killError
			}
			return nil
		}
	}
	w.kill = func(point string) error {
		fire, dead := points.next(point)
		if fire {
			return points.interrupt(func() *killSnapshot { return r.capture(nil, nil) })
		}
		if dead {
			return killError
		}
		return nil
	}
	r.harness.binder.kill = w.kill
}

// disarm stops naming the rig's writes, so what an armed invocation left can
// be judged and retried.
func (r *killRig) disarm() {
	w := r.harness.workspace
	for _, area := range []*memoryArea{w.area, w.logArea, w.runArea, w.journal} {
		area.landing, area.ensures = nil, false
	}
	w.kill, r.harness.binder.kill = nil, nil
}

// live is what an invocation that returned left, judged in place.
func (r *killRig) live() *killSnapshot {
	return &killSnapshot{workspace: r.harness.workspace, binder: r.harness.binder, host: r.host}
}

// killElide replaces the operation identity a target starts with, or is, as a
// reclaim's last removal is, so a point's key names the same write in every
// run.
func killElide(target string) string {
	head, rest, nested := strings.Cut(target, "/")
	switch {
	case !reconciliation.ValidOperationID(head):
		return target
	case nested:
		return "<op>/" + rest
	}
	return "<op>"
}

func killInvoke(ctx context.Context, service Service, verb reconciliation.Verb) error {
	return killInvokeAt(ctx, service, verb, "")
}

func killInvokeAt(ctx context.Context, service Service, verb reconciliation.Verb, floor reconciliation.Stage) error {
	return killJourney{floor: floor}.invoke(ctx, service, verb)
}

// invoke runs verb as the journey's operator does: at its floor, keeping going
// past a removal that fails on its own host, and with its relaxations.
func (j killJourney) invoke(ctx context.Context, service Service, verb reconciliation.Verb) error {
	floor := j.floor
	if verb == reconciliation.Destroy {
		request := DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(floor), KeepGoing: j.keepGoing, Relaxations: maps.Clone(j.relaxations)}, Authorizations: slices.Clone(j.authorizations), SkipConfirmation: true}
		if resolver, kept := service.capabilities.(keptResolver); kept && slices.ContainsFunc(slices.Collect(maps.Values(resolver)), func(capability Capability) bool {
			_, nodes := capability.(killNodes)
			return nodes
		}) {
			request.Authorizations = []string{reconciliation.AuthorizationDataLoss}
		}
		_, err := service.Destroy(ctx, request)
		return err
	}
	request := ApplyRequest{ContextName: testContextName, SkipConfirmation: true}
	for _, secret := range j.rebinds {
		request.Authorizations = append(request.Authorizations, RebindAuthorization+secret)
	}
	_, err := service.Apply(ctx, request)
	if len(j.rebinds) != 0 && firstCode(err) == authorizeRebindInvalid.Code {
		// A rebind already recorded, or an apply that settles, refuses the
		// token before anything, and its remedy repeats the apply without it.
		request.Authorizations = nil
		_, err = service.Apply(ctx, request)
	}
	return err
}

func killClock() time.Time { return time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC) }

func killPristine(t *testing.T) []byte {
	t.Helper()
	data, err := reconciliation.InitialMutationRecord().Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// killState is what a journey leaves that an operator can observe: whether the
// context rests applied, removed or holds an incomplete operation, its
// evidence, its reservations and controller binding, how many Secret bindings
// the custody store still holds for it, the produced material it keeps, how
// many operation directories hold no record, and what the host holds. A
// converged apply keeps its producer's entry and a converged removal keeps
// none.
type killState struct {
	rest, evidence, reservations, bindings, realized, produced string
	// secretBindings is a count rather than the identities, because every run
	// issues its own.
	secretBindings int
	// idleClaims counts the directories a claim that never registered, or a
	// reclaim killed part way, leaves: every registration, pristine
	// publication and destroy that settles beside one reclaims them (Context
	// mutation evidence), so a retry that makes or settles beside one leaves
	// none.
	idleClaims int
}

func killStateOf(w *testWorkspace, binder *testBinder, host *killHost) killState {
	return killState{
		rest:           killRest(w),
		evidence:       killEvidenceState(w.evidence),
		reservations:   fmt.Sprintf("%v", w.reservations),
		bindings:       fmt.Sprintf("%v", w.controller.State.Bindings),
		realized:       fmt.Sprintf("%v", host.realizedBlocks()),
		produced:       fmt.Sprintf("%v", binder.producedEntries()),
		secretBindings: killUnreleased(binder),
		idleClaims:     killIdleClaims(w),
	}
}

// killIdleClaims counts the operation directories that hold no record, and is
// -1 when the area does not list, which no converged journey leaves.
func killIdleClaims(w *testWorkspace) int {
	entries, err := w.area.Entries(context.Background(), "")
	if err != nil {
		return -1
	}
	idle := 0
	for _, entry := range entries {
		if entry.Directory && !w.area.written(entry.Name) {
			idle++
		}
	}
	return idle
}

// killUnreleased counts the Secret bindings the binder issued and has not
// released, each once however often it was released.
func killUnreleased(binder *testBinder) int {
	unreleased := 0
	for issued := 1; issued <= binder.issued; issued++ {
		if !slices.Contains(binder.released, fmt.Sprintf("bind-%d", issued)) {
			unreleased++
		}
	}
	return unreleased
}

// killRest reads whether the context is at rest: applied, removed (no
// operation or a completed removal), or holding an incomplete operation.
func killRest(w *testWorkspace) string {
	ctx := context.Background()
	store := testOperationStore(w.area, w.logArea, killClock)
	index, err := store.Index(ctx)
	if err != nil {
		return "unreadable index"
	}
	if index.Current == "" {
		return "removed"
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil {
		return "unreadable operation"
	}
	switch {
	case operation.State != reconciliation.OperationDone:
		return "incomplete " + string(operation.Verb) + " " + string(operation.State)
	case trimmed(operation):
		return "trimmed from " + string(operation.Stage.Floor)
	case operation.Verb == reconciliation.Destroy:
		return "removed"
	}
	return "applied"
}

// killReadBack reads every record the context's current operation reaches,
// and the operation it replaced, as a later invocation would.
func killReadBack(w *testWorkspace) []string {
	ctx := context.Background()
	store := testOperationStore(w.area, w.logArea, killClock)
	index, err := store.Index(ctx)
	if err != nil {
		return []string{"the index does not read back: " + err.Error()}
	}
	var failures []string
	visited := map[string]bool{}
	for id := index.Current; id != "" && !visited[id]; {
		visited[id] = true
		operation, err := store.ReadOperation(ctx, id)
		if err != nil {
			return append(failures, "operation "+id+" does not read back: "+err.Error())
		}
		plan, err := store.ReadPlan(ctx, id)
		if err != nil {
			return append(failures, "the plan of "+id+" does not read back: "+err.Error())
		}
		for _, block := range plan.Blocks {
			record, err := store.Block(ctx, id, block.ID)
			if err != nil {
				failures = append(failures, "block "+block.ID+" does not read back: "+err.Error())
				continue
			}
			for number := 1; number <= record.Attempts; number++ {
				if _, err := store.Attempt(ctx, id, block.ID, number); err != nil {
					failures = append(failures, fmt.Sprintf("attempt %d of %s does not read back: %v", number, block.ID, err))
				}
			}
		}
		if _, err := store.LogPaths(ctx, id, plan); err != nil {
			failures = append(failures, "the logs of "+id+" do not list: "+err.Error())
		}
		id = operation.Source
	}
	return failures
}

// killPristineViolations names every block of the current operation that is
// past pending while the evidence is pristine. Only a completed removal leaves
// pristine evidence over blocks it ran. It reads the files directly, because a
// write about to land holds the area.
func killPristineViolations(files map[string][]byte, evidence, pristine []byte) []string {
	if !sameEvidence(evidence, pristine) {
		return nil
	}
	var index operationstore.Index
	if data, found := files["index.json"]; !found || json.Unmarshal(data, &index) != nil || index.Current == "" {
		return nil
	}
	var operation operationstore.Operation
	registration := files[index.Current+"/operation.json"]
	if json.Unmarshal(registration, &operation) != nil {
		return nil
	}
	var status struct {
		RegistrationDigest string
		State              reconciliation.OperationState
	}
	if err := json.Unmarshal(files[index.Current+"/status.json"], &status); err == nil && operation.Verb == reconciliation.Destroy {
		digest := sha256.Sum256(registration)
		if status.RegistrationDigest == hex.EncodeToString(digest[:]) && status.State == reconciliation.OperationDone {
			return nil
		}
	}
	var found []string
	for name, data := range files {
		if !strings.HasPrefix(name, index.Current+"/blocks/") || !strings.HasSuffix(name, "/state.json") {
			continue
		}
		var record operationstore.BlockRecord
		if json.Unmarshal(data, &record) == nil && record.State != reconciliation.BlockPending {
			found = append(found, "block "+record.Block+" is "+string(record.State)+" of a "+string(operation.Verb)+" while the evidence is pristine")
		}
	}
	slices.Sort(found)
	return found
}

// killInvariants are what every store a journey leaves must hold: nothing past
// pending under pristine evidence, nothing realized or kept in custody under
// it, and no effect the host received without an attempt recorded for it.
func killInvariants(snapshot *killSnapshot, pristine []byte) []string {
	w := snapshot.workspace
	failures := killPristineViolations(w.area.clone().files, w.evidence, pristine)
	if sameEvidence(w.evidence, pristine) {
		if realized := snapshot.host.heldBlocks(); len(realized) != 0 {
			failures = append(failures, fmt.Sprintf("the evidence is pristine while the host holds %v", realized))
		}
		if produced := snapshot.binder.producedEntries(); len(produced) != 0 {
			failures = append(failures, fmt.Sprintf("the evidence is pristine while custody keeps %v", produced))
		}
	}
	failures = append(failures, killTrimmedCustody(snapshot)...)
	return append(failures, killUnrecordedEffects(snapshot)...)
}

// killTrimmedCustody names the custody a trimmed context keeps for a producer
// its staged destroy took back.
func killTrimmedCustody(snapshot *killSnapshot) []string {
	ctx := context.Background()
	if evidence, readable := reconciliation.ReadEvidence(snapshot.workspace.evidence); !readable || evidence != (reconciliation.Evidence{Operation: reconciliation.MutationNone, Ownership: reconciliation.OwnershipRetained}) {
		return nil
	}
	store := testOperationStore(snapshot.workspace.area, snapshot.workspace.logArea, killClock)
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		return []string{"the evidence reads trimmed beside no operation"}
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil || operation.Stage == nil {
		return []string{"the evidence reads trimmed beside an operation that froze no stage"}
	}
	var failures []string
	for _, entry := range snapshot.binder.producedEntries() {
		if block, _, _ := strings.Cut(entry, "/"); slices.Contains(operation.Stage.TakenBack, block) {
			failures = append(failures, "the trimmed context keeps the custody "+entry+" of a step it took back")
		}
	}
	return failures
}

// A host visit needs its own recorded start, proved when the visit was made.
func killUnrecordedEffects(snapshot *killSnapshot) []string {
	host := snapshot.host
	host.mutex.Lock()
	defer host.mutex.Unlock()
	attempts := map[string]int{}
	for _, effect := range host.attempts {
		attempts[effect]++
	}
	var failures []string
	for _, effect := range slices.Sorted(maps.Keys(host.effects)) {
		if got, recorded := host.effects[effect], attempts[effect]; got > recorded {
			verb, block, _ := strings.Cut(effect, " ")
			failures = append(failures, fmt.Sprintf("%s of %s reached the host %d times under %d recorded attempts", verb, block, got, recorded))
		}
	}
	return failures
}

// killJourney is one lifecycle journey: the state it starts from, the one
// invocation killed at each of its durable writes, the verb an operator
// repeats afterwards and the invocation that completes its uninterrupted end
// state, when that is not the retry verb's own.
type killJourney struct {
	name   string
	bound  int
	start  func(context.Context, *testing.T, *killRig)
	run    reconciliation.Verb
	retry  reconciliation.Verb
	finish reconciliation.Verb
	// completed keeps only the points at which the apply is already recorded
	// completed, so its retry is the settled verb.
	completed bool
	// reaches names writes the uninterrupted invocation must make, so the
	// harness keeps killing inside them.
	reaches []string
	floor   reconciliation.Stage
	// keepGoing and relaxations are the destroy's --keep-going and its
	// --authorize abandon= and erase= relaxations, by Machine.
	keepGoing   bool
	relaxations map[string]string
	// continued is the relaxations its plan froze, which a retry names when
	// they differ from the run's, such as the guests a provider host expands to.
	continued map[string]string
	// authorizations are the destroy's other --authorize tokens, and rebinds
	// the Secrets each apply names with --authorize rebind=.
	authorizations []string
	rebinds        []string
	// fails is a run that stops on a refusal the host makes once, which its
	// finish then completes.
	fails bool
}

// killClaimed is the first write of a fresh apply after the transaction that
// claimed its operation directory and raised its running evidence, so an
// apply killed there leaves a claim that holds nothing.
const killClaimed = "publish secret binding#1"

// killUnraised is the running evidence a fresh apply publishes right after it
// claims its operation directory, in the same transaction, so an apply killed
// there leaves a claim that holds nothing under pristine evidence.
const killUnraised = "publish evidence#1"

// killRestoreReserved is the first write of a restore after it reserved the
// whole planned set, which clears the mark a gone object's claim held, and
// before its index names it.
const killRestoreReserved = "write <op>/plan.json#1"

// killReclaim is every write of a reclaim of one claim, children before the
// claim (specs/state-reconciliation.md, Context mutation evidence).
func killReclaim() []string {
	return []string{"remove <op>/blocks#1", "remove <op>#1"}
}

// killApplyAt makes what an apply killed at point left the rig's own.
func killApplyAt(ctx context.Context, t *testing.T, rig *killRig, point string) {
	t.Helper()
	killVerbAt(ctx, t, rig, reconciliation.Apply, "", point)
}

// killStagedRunning is the log record of b a staged destroy writes after its
// effect, so a destroy killed there leaves b running with its outcome lost.
const killStagedRunning = "append <op>/blocks/b/attempt-000001.jsonl#3"

func killVerbAt(ctx context.Context, t *testing.T, rig *killRig, verb reconciliation.Verb, floor reconciliation.Stage, point string) {
	t.Helper()
	points := &killPoints{counts: map[string]int{}, key: point}
	rig.arm(points)
	_ = killInvokeAt(ctx, rig.harness.service, verb, floor)
	if points.snapshot == nil {
		t.Fatalf("the %s a journey starts from was not killed at %s: %v", verb, point, points.keys)
	}
	rig.adopt(points.snapshot)
}

func killJourneys() []killJourney {
	applied := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply a removal starts from failed: %v", err)
		}
	}
	failedOnce := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.failures["b"] = 1
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err == nil || rig.host.failures["b"] != 0 {
			t.Fatal("the apply a continuation starts from did not fail b")
		}
	}
	rejectedOnce := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.mutex.Lock()
		rig.host.rejected = map[string]bool{"b": true}
		rig.host.mutex.Unlock()
		err := killInvoke(ctx, rig.harness.service, reconciliation.Apply)
		rig.host.mutex.Lock()
		rig.host.rejected = nil
		rig.host.mutex.Unlock()
		if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "engine.evidence-rejected" {
			t.Fatalf("the apply a continuation starts from did not reject b's receipt: %v", err)
		}
	}
	claimed := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		killApplyAt(ctx, t, rig, killClaimed)
	}
	unraised := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		applied(ctx, t, rig)
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Destroy); err != nil {
			t.Fatalf("the removal an unraised claim starts beside failed: %v", err)
		}
		killApplyAt(ctx, t, rig, killUnraised)
		if w := rig.harness.workspace; !sameEvidence(w.evidence, killPristine(t)) || killIdleClaims(w) != 1 || killRest(w) != "removed" {
			t.Fatalf("the killed apply left %d idle claims beside %s under evidence %s", killIdleClaims(w), killRest(w), w.evidence)
		}
	}
	lagging := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		applied(ctx, t, rig)
		leaveFailedWithEveryBlockDone(t, rig.harness)
	}
	lostPartly := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.lost["b"] = 1
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err == nil || rig.host.lost["b"] != 0 || !rig.host.partial["b"] {
			t.Fatal("the apply a partial resolution starts from did not lose b part way")
		}
	}
	online := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.definitions = []reconciliation.BlockDefinition{
			stagedDefinition("machine", reconciliation.StageMachines),
			stagedDefinition("storage", reconciliation.StageClusters, "machine"),
		}
		rig.host.online, rig.host.runsOn = map[string]bool{"storage": true}, map[string][]string{"storage": {"machine"}}
		applied(ctx, t, rig)
	}
	gated := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.definitions = []reconciliation.BlockDefinition{
			stagedDefinition("machine-a", reconciliation.StageMachines),
			stagedDefinition("machine-b", reconciliation.StageMachines),
			stagedDefinition("installation", reconciliation.StageClusters, "machine-a"),
			stagedDefinition("storage", reconciliation.StageClusters, "machine-b"),
		}
		rig.host.online, rig.host.preStop = map[string]bool{"storage": true}, map[string]bool{"installation": true}
		rig.host.runsOn = map[string][]string{"storage": {"machine-b"}}
		applied(ctx, t, rig)
	}
	prepared := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.harness.reconfigure(func(c *TestConfig) {
			c.Options.Preparations = []PreparationDefinition{{
				Kind: "example-inventory", Command: "machine discover", Bindings: rig.harness.service.capabilities.Bindings(),
				Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
				Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
				Advance:  func(context.Context, PreparationAdvance) error { return nil },
			}}
		})
		if _, err := rig.harness.service.Prepare(ctx, requestPreparation()); err != nil {
			t.Fatal(err)
		}
		rig.host.definitions = append(rig.host.definitions, definition("installation"))
	}
	automatic := func(_ context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.definitions = append(rig.host.definitions, definition("installation"))
		rig.harness.reconfigure(func(c *TestConfig) {
			c.Options.Preparations = []PreparationDefinition{{
				Kind: "example-inventory", Command: "machine discover", Bindings: rig.harness.service.capabilities.Bindings(),
				Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
				Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
				Advance:  func(context.Context, PreparationAdvance) error { return nil },
				Automatic: func(ctx context.Context, input PlanInput, _ reconciliation.Selection) ([]string, error) {
					for _, name := range []string{"a", "b", "c"} {
						records, err := input.AppliedEvidence(ctx, "ArtifactServer", name)
						if err != nil {
							return nil, err
						}
						if !slices.ContainsFunc(records, func(r BlockEvidence) bool { return r.State == reconciliation.BlockDone }) {
							return []string{"example-node"}, nil
						}
					}
					return nil, nil
				},
			}}
		})
	}
	stagedPlan := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.definitions = []reconciliation.BlockDefinition{
			stagedDefinition("a", reconciliation.StageInfrastructureServices),
			stagedDefinition("c", reconciliation.StageSubstrates),
			stagedDefinition("b", reconciliation.StageClusters, "a", "c"),
		}
		applied(ctx, t, rig)
	}
	trimmedAt := func(floor reconciliation.Stage) func(context.Context, *testing.T, *killRig) {
		return func(ctx context.Context, t *testing.T, rig *killRig) {
			t.Helper()
			stagedPlan(ctx, t, rig)
			if err := killInvokeAt(ctx, rig.harness.service, reconciliation.Destroy, floor); err != nil {
				t.Fatalf("the staged destroy a journey starts from failed: %v", err)
			}
		}
	}
	stagedFailed := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		stagedPlan(ctx, t, rig)
		rig.host.failures["destroy b"] = 1
		if err := killInvokeAt(ctx, rig.harness.service, reconciliation.Destroy, reconciliation.StageClusters); err == nil || rig.host.failures["destroy b"] != 0 {
			t.Fatal("the staged destroy a replacement starts from did not fail b")
		}
	}
	stagedKilled := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		stagedPlan(ctx, t, rig)
		killVerbAt(ctx, t, rig, reconciliation.Destroy, reconciliation.StageClusters, killStagedRunning)
	}
	claimedRestoreKilled := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.claims = []string{"b"}
		trimmedAt(reconciliation.StageClusters)(ctx, t, rig)
		killApplyAt(ctx, t, rig, killRestoreReserved)
	}
	booted := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		node := keptBlock("node", "Machine", "node-machine-v1", reconciliation.StageMachines)
		install := keptBlock("install", "OpenShiftCluster", "install-v1", reconciliation.StageClusters, "node")
		node.Object, install.Object = "node", "edge"
		rig.nodes, rig.host.definitions = true, []reconciliation.BlockDefinition{node, install}
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = rig.resolver(rig.host) })
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply a root-disk reset starts from failed: %+v", diagnostics.Of(err))
		}
	}
	keptOnline := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		node := stagedDefinition("node", reconciliation.StageMachines)
		node.Kind, node.Implementation = "Machine", killMachineImplementation
		rig.host.definitions = []reconciliation.BlockDefinition{node, stagedDefinition("b", reconciliation.StageClusters, "node")}
		rig.host.keptOnline = map[string][]string{"b": {"node"}}
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = killResolverOf(rig.host) })
		applied(ctx, t, rig)
	}
	settling := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		trimmedAt(reconciliation.StageClusters)(ctx, t, rig)
		rig.host.definitions = slices.DeleteFunc(rig.host.definitions, func(definition reconciliation.BlockDefinition) bool { return definition.ID == "b" })
		rig.harness.update("rev-2", diffSources("kind: Environment\n# dropped b\n"))
	}
	expiring := func(_ context.Context, _ *testing.T, rig *killRig) {
		a, b, c := definition("a"), keyed(dependent("b", "a"), "bmc-media:shared"), definition("c")
		a.ProofWindow = &reconciliation.ProofWindow{Dependent: "b", LifetimeSeconds: 3600}
		rig.host.definitions = []reconciliation.BlockDefinition{a, b, c}
		rig.host.expiries["b"] = 1
	}
	sessioned := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		node := stagedDefinition("node", reconciliation.StageMachines)
		node.Kind, node.Implementation = "Machine", killMachineImplementation
		rig.host.definitions = []reconciliation.BlockDefinition{node, stagedDefinition("b", reconciliation.StageClusters, "node")}
		rig.host.online, rig.host.runsOn, rig.host.powered = map[string]bool{"b": true}, map[string][]string{"b": {"node"}}, map[string]bool{}
		rig.harness.reconfigure(func(c *TestConfig) {
			c.Capabilities, c.Options.DriveMachine = killResolverOf(rig.host), killDriver(rig.host)
		})
		applied(ctx, t, rig)
	}
	restored := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		trimmedAt(reconciliation.StageClusters)(ctx, t, rig)
		applied(ctx, t, rig)
	}
	return append([]killJourney{
		{name: "restore", bound: killBoundFreshApply, start: trimmedAt(reconciliation.StageClusters), run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "zero-block-settle", bound: killBoundFreshApply, start: settling, run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "restore-then-whole", bound: killBoundDestroy, start: restored, run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "killed-restore-lower-floor", bound: killBoundDestroy, start: claimedRestoreKilled, run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageSubstrates},
		{name: "staged", bound: killBoundDestroy, start: stagedPlan, run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageClusters},
		{name: "staged-root-reset", bound: killBoundDestroy, start: booted, run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageClusters, reaches: killRootReset()},
		{name: "staged-replacement", bound: killBoundReplacement, start: stagedFailed, run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageClusters},
		{name: "staged-lower-floor", bound: killBoundDestroy, start: trimmedAt(reconciliation.StageClusters), run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageSubstrates},
		{name: "staged-failed-continued", bound: killBoundReplacement, start: stagedFailed, run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "staged-failed-lower-floor", bound: killBoundReplacement, start: stagedFailed, run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageSubstrates},
		{name: "staged-killed-continued", bound: killBoundPartial, start: stagedKilled, run: reconciliation.Destroy, retry: reconciliation.Destroy, reaches: killRemovalResolution()},
		{name: "staged-killed-lower-floor", bound: killBoundPartial, start: stagedKilled, run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageSubstrates, reaches: killRemovalResolution()},
		{name: "staged-then-whole", bound: killBoundStagedThenWhole, start: trimmedAt(reconciliation.StageClusters), run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "staged-kept-online", bound: killBoundDestroy, start: keptOnline, run: reconciliation.Destroy, retry: reconciliation.Destroy, floor: reconciliation.StageClusters},
		{name: "power-session-destroy", bound: killBoundPowerTargets, start: sessioned, run: reconciliation.Destroy, retry: reconciliation.Destroy, reaches: killPowerIntents()},
		{name: "a", bound: killBoundFreshApply, run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "proof-renewal", bound: killBoundFreshApply, start: expiring, run: reconciliation.Apply, retry: reconciliation.Apply, reaches: killProofRenewal()},
		{name: "b", bound: killBoundDestroy, start: applied, run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "c", bound: killBoundContinuation, start: failedOnce, run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "c-rejected-receipt", bound: killBoundContinuation, start: rejectedOnce, run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "d", bound: killBoundSupersede, run: reconciliation.Apply, retry: reconciliation.Destroy, finish: reconciliation.Destroy},
		{name: "e", bound: killBoundSettled, run: reconciliation.Apply, retry: reconciliation.Apply, completed: true},
		{name: "f", bound: killBoundReclaim, start: claimed, run: reconciliation.Apply, retry: reconciliation.Destroy, finish: reconciliation.Destroy, reaches: killReclaim()},
		{name: "g", bound: killBoundLagging, start: lagging, run: reconciliation.Apply, retry: reconciliation.Apply, reaches: killFinalization()},
		{name: "h", bound: killBoundReplacement, start: lagging, run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "i", bound: killBoundPartial, start: lostPartly, run: reconciliation.Destroy, retry: reconciliation.Destroy, reaches: killRemovalResolution()},
		{name: "j", bound: killBoundUnraised, start: unraised, run: reconciliation.Destroy, retry: reconciliation.Destroy, reaches: killReclaim()},
		{name: "k", bound: killBoundDestroy, start: online, run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "stop-gates", bound: killBoundDestroy, start: gated, run: reconciliation.Destroy, retry: reconciliation.Destroy},
		{name: "automatic-preparation-installation", bound: killBoundFreshApply, start: automatic, run: reconciliation.Apply, retry: reconciliation.Apply},
		{name: "automatic-preparation-removal", bound: killBoundSupersede, start: automatic, run: reconciliation.Apply, retry: reconciliation.Destroy, finish: reconciliation.Destroy},
		{name: "preparation-installation", bound: killBoundFreshApply, start: prepared, run: reconciliation.Apply, retry: reconciliation.Apply},
	}, slices.Concat(killFlowJourneys(), killEngineJourneys(), killUpdateJourneys())...)
}

// killProofRenewal covers the invocation journal and the writes the proof
// renewal commits: the dependent attempt, then the two pending block records.
func killProofRenewal() []string {
	return []string{
		"write journal/event-1.json#1",
		"replace journal/horizon.json#1",
		"replace <op>/blocks/b/attempt-000001.json#1",
		"replace <op>/blocks/a/state.json#4",
		"replace <op>/blocks/b/state.json#3",
		"write journal/event-2.json#1",
		"replace journal/horizon.json#2",
	}
}

// killPowerIntents is the power session's intent written before it starts a
// Machine and removed once it proves that Machine off again.
func killPowerIntents() []string {
	return []string{"replace power-intents.json#1", "unlink power-intents.json#1"}
}

// killRemovalResolution is every write of a removal's resolution of one
// unproved block before it registers, in order: the resolution record it
// allocates, its log, its outcome, the block it moves, and the replaced apply
// recorded in the state its blocks give it (specs/state-reconciliation.md,
// Attempts and unknown outcomes).
func killRemovalResolution() []string {
	return []string{
		"write <op>/blocks/b/attempt-000001-resolution-000001.json#1",
		"append <op>/blocks/b/attempt-000001-resolution-000001.jsonl#1",
		"replace <op>/blocks/b/attempt-000001-resolution-000001.json#1",
		"replace <op>/blocks/b/state.json#1",
		"replace <op>/status.json#1",
	}
}

// killRootReset is the record a removal that blanks a kept node's root disk
// appends before the reset, after the eject, and its outcome after the reset,
// so the harness kills on both sides of the disk's mark.
func killRootReset() []string {
	return []string{"append <op>/blocks/install/attempt-000001.jsonl#4", "append <op>/blocks/install/attempt-000001.jsonl#5"}
}

// killFinalization is every write of an apply's finalization, in order: the
// operation's completed record, then its implied evidence (specs/state-reconciliation.md,
// Lifecycle unit).
func killFinalization() []string {
	return []string{"replace <op>/status.json#1", "publish evidence#1"}
}

// begin builds a fresh rig at the journey's starting state.
func (j killJourney) begin(ctx context.Context, t *testing.T) *killRig {
	t.Helper()
	rig := newKillRig(t)
	if j.start != nil {
		j.start(ctx, t, rig)
	}
	return rig
}

// killOutcome is what one kill point proved: how many retries converged it,
// one past the bound when none did, and every rule it broke.
type killOutcome struct {
	key      string
	mode     killMode
	needed   int
	failures []string
}

// TestAJourneyKilledAtAnyWriteLeavesAUsableStoreAndConvergesOnRetry kills
// every lifecycle journey at each of its durable writes, as a process dying
// there would: the store and host are taken as they were just before that
// write landed. Status and a plan preview must still read the store, every
// record must read back, and repeating the journey's retry verb must reach the
// state the uninterrupted journey reaches within the spec's bound, with no
// block started under pristine evidence and no effect beyond its recorded
// attempts. What fails today is ledgered in killLedger and not fixed here.
func TestAJourneyKilledAtAnyWriteLeavesAUsableStoreAndConvergesOnRetry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pristine := killPristine(t)
	ledger := killLedger()
	named := regexp.MustCompile(`^B[0-9]+$`)
	for reference, reason := range ledger {
		if !named.MatchString(reason) {
			t.Errorf("ledger entry %s names %q, which is not a backlog item", reference, reason)
		}
	}
	journeys := killJourneys()
	var mutex sync.Mutex
	reached := map[string]bool{}
	listed := make([]string, len(journeys))
	swept := 0
	// The parallel journeys end before the cleanup runs.
	t.Cleanup(func() {
		if swept != len(journeys) {
			return
		}
		// The kill points are a reviewed list: a new durable write changes it,
		// so it fails here until the list is reviewed and rewritten with
		// -update.
		if !t.Failed() {
			matchesTextGolden(t, "kill-points", []byte(strings.Join(listed, "")))
		}
		for _, reference := range slices.Sorted(maps.Keys(ledger)) {
			if !reached[reference] {
				t.Errorf("ledger entry %s names a point no journey reaches: remove it", reference)
			}
		}
	})
	for index, journey := range journeys {
		t.Run(journey.name, func(t *testing.T) {
			t.Parallel()
			outcomes, keys := killJourneyOutcomes(ctx, t, journey, pristine)
			var list strings.Builder
			list.WriteString(journey.name + "\n")
			for _, key := range keys {
				list.WriteString("  " + key + "\n")
			}
			mutex.Lock()
			defer mutex.Unlock()
			swept++
			listed[index] = list.String()
			killCheckJourney(t, journey, outcomes, ledger, reached)
		})
	}
}

func TestARefusedRegistrationReachesNoKillPoint(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rig := newKillRig(t)
	if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
		t.Fatalf("seed apply: %+v", diagnostics.Of(err))
	}
	applied, _ := durableOperation(t, rig.harness)
	store := lineageReader(rig.harness)
	plan, err := store.ReadPlan(ctx, applied.ID)
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	removal := applied
	removal.ID = "op-" + strings.Repeat("dd", 16)
	removal.Verb = reconciliation.Destroy
	removal.Source = "op-" + strings.Repeat("ee", 16)
	removal.PlanDigest, err = inverse.Digest()
	if err != nil {
		t.Fatal(err)
	}
	area := rig.harness.workspace.area
	files, directories := maps.Clone(area.files), maps.Clone(area.directories)
	points := &killPoints{at: 1, counts: map[string]int{}}
	rig.arm(points)
	defer rig.disarm()
	_, err = store.Register(ctx, removal, inverse)
	if firstCode(err) != "operations.defect" {
		t.Fatalf("refused registration: %+v", diagnostics.Of(err))
	}
	if len(points.keys) != 0 || !maps.Equal(directories, area.directories) || !maps.EqualFunc(files, area.files, bytes.Equal) {
		t.Fatalf("refused registration reached %v or changed the operation area", points.keys)
	}
}

// The producer's capture and the removal's withdrawal are durable writes of
// their journeys, so the harness kills at each of them rather than only
// around them.
func TestTheKillHarnessReachesTheCustodyPublications(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for journey, point := range map[string]string{"a": "publish produced material#1", "b": "withdraw produced material#1"} {
		index := slices.IndexFunc(killJourneys(), func(candidate killJourney) bool { return candidate.name == journey })
		rig := killJourneys()[index].begin(ctx, t)
		names := &killPoints{counts: map[string]int{}}
		rig.arm(names)
		if err := killInvoke(ctx, rig.harness.service, killJourneys()[index].run); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(names.keys, point) {
			t.Fatalf("journey %s never reaches %s: %v", journey, point, names.keys)
		}
	}
}

// The preparer's before-state is the first replace of its attempt record: it
// lands after the attempt starts and before the host acts or the attempt
// completes, so the sweep kills on both sides of it.
func TestTheKillHarnessKillsAroundTheApplyPreparation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	index := slices.IndexFunc(killJourneys(), func(candidate killJourney) bool { return candidate.name == "a" })
	rig := killJourneys()[index].begin(ctx, t)
	names := &killPoints{counts: map[string]int{}}
	rig.arm(names)
	if err := killInvoke(ctx, rig.harness.service, killJourneys()[index].run); err != nil {
		t.Fatal(err)
	}
	prepared := slices.Index(names.keys, "replace <op>/blocks/"+killPreparer+"/attempt-000001.json#1")
	begun := slices.Index(names.keys, "append <op>/blocks/"+killPreparer+"/attempt-000001.jsonl#1")
	acting := slices.Index(names.keys, "append <op>/blocks/"+killPreparer+"/attempt-000001.jsonl#2")
	completed := slices.Index(names.keys, "replace <op>/blocks/"+killPreparer+"/attempt-000001.json#2")
	if begun < 0 || prepared <= begun || acting <= prepared || completed <= acting {
		t.Fatalf("the preparation is not recorded between the attempt's start and the host's first effect: %v", names.keys)
	}
}

// killJourneyOutcomes runs the journey once uninterrupted to name its writes
// and its end state, then once per write and mode interrupted there.
func killJourneyOutcomes(ctx context.Context, t *testing.T, journey killJourney, pristine []byte) ([]killOutcome, []string) {
	t.Helper()
	rig := journey.begin(ctx, t)
	names := &killPoints{counts: map[string]int{}}
	rig.arm(names)
	if err := journey.invoke(ctx, rig.harness.service, journey.run); (err != nil) != journey.fails {
		t.Fatalf("the uninterrupted journey failed = %+v, want failed %t", diagnostics.Of(err), journey.fails)
	}
	rig.disarm()
	if journey.finish != "" {
		if err := journey.invoke(ctx, rig.harness.service, journey.finish); err != nil {
			t.Fatalf("the uninterrupted journey's %s failed: %v", journey.finish, err)
		}
	}
	end := killStateOf(rig.harness.workspace, rig.harness.binder, rig.host)
	if len(names.keys) == 0 {
		t.Fatal("the journey performed no durable write")
	}
	for _, point := range journey.reaches {
		if !slices.Contains(names.keys, point) {
			t.Fatalf("the journey never reaches %s: %v", point, names.keys)
		}
	}
	var outcomes []killOutcome
	for _, mode := range killModes() {
		covered := 0
		for index, key := range names.keys {
			killed := journey.begin(ctx, t)
			invocation, cancel := context.WithCancel(ctx)
			points := &killPoints{counts: map[string]int{}, at: index + 1, mode: mode, cancel: cancel}
			killed.arm(points)
			_ = journey.invoke(invocation, killed.harness.service, journey.run)
			cancel()
			killed.disarm()
			if !points.fired || len(points.keys) <= index || points.keys[index] != key || (mode.dies() && points.snapshot == nil) {
				t.Fatalf("%s point %d is not %s in a repeated run: %v", mode, index+1, key, points.keys)
			}
			snapshot := points.snapshot
			if mode.live() {
				snapshot = killed.live()
			}
			if journey.completed && killRest(snapshot.workspace) != "applied" {
				continue
			}
			covered++
			outcome := killEvaluate(ctx, journey, mode, killed, snapshot, key, end, pristine)
			if mode.dies() {
				outcome.failures = killDistinct(append(killUnrecordedEffects(killed.live()), outcome.failures...))
			}
			outcomes = append(outcomes, outcome)
		}
		if covered == 0 {
			t.Fatalf("the journey reaches no %s point it covers", mode)
		}
	}
	return outcomes, names.keys
}

// killEvaluate proves what one interrupted write left: a readable store and
// history, the invariants, and convergence within the journey's bound by its
// retry verb, or in the exit mode by the exit status names.
func killEvaluate(ctx context.Context, journey killJourney, mode killMode, rig *killRig, snapshot *killSnapshot, key string, end killState, pristine []byte) killOutcome {
	outcome := killOutcome{key: key, mode: mode}
	service := rig.over(snapshot)
	outcome.failures = append(outcome.failures, killReadBack(snapshot.workspace)...)
	outcome.failures = append(outcome.failures, killReadable(ctx, service)...)
	outcome.failures = append(outcome.failures, killInvariants(snapshot, pristine)...)
	var watch sync.Mutex
	watched := map[string]bool{}
	snapshot.workspace.area.landing = func(_, _ string, files map[string][]byte) error {
		found := killPristineViolations(files, snapshot.workspace.evidence, pristine)
		watch.Lock()
		defer watch.Unlock()
		for _, violation := range found {
			watched["during a retry, "+violation] = true
		}
		return nil
	}
	outcome.needed = journey.bound + 1
	state := killStateOf(snapshot.workspace, snapshot.binder, snapshot.host)
	if mode == killModeExit {
		failures, needed := killFollowExits(killExitsOf(ctx, service, snapshot, pristine), journey, end)
		outcome.failures, outcome.needed = append(outcome.failures, failures...), needed
	}
	for retry := 0; mode != killModeExit && retry <= journey.bound; retry++ {
		if retry != 0 {
			_ = journey.retrying().invoke(ctx, service, journey.retry)
			outcome.failures = append(outcome.failures, killInvariants(snapshot, pristine)...)
			state = killStateOf(snapshot.workspace, snapshot.binder, snapshot.host)
		}
		if state == end {
			outcome.needed = retry
			break
		}
	}
	if mode != killModeExit && outcome.needed > journey.bound {
		outcome.failures = append(outcome.failures, fmt.Sprintf("%d %s invocations leave %+v, not %+v", journey.bound, journey.retry, state, end))
	}
	outcome.failures = append(outcome.failures, killReadable(ctx, service)...)
	watch.Lock()
	outcome.failures = append(outcome.failures, slices.Sorted(maps.Keys(watched))...)
	watch.Unlock()
	outcome.failures = killDistinct(outcome.failures)
	return outcome
}

// killReadable reads status, its history page and a plan preview, as an
// operator does first after an interruption.
func killReadable(ctx context.Context, service Service) []string {
	var failures []string
	if _, err := service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil {
		failures = append(failures, "status fails: "+err.Error())
	}
	if _, err := service.Status(ctx, StatusRequest{ContextName: testContextName, History: true}); err != nil {
		failures = append(failures, "the history page fails: "+err.Error())
	}
	if _, err := service.Plan(ctx, PlanRequest{Verb: dryRunVerb(service, testContextName), ContextName: testContextName}); err != nil {
		failures = append(failures, "the plan preview fails: "+err.Error())
	}
	return failures
}

// killFollowExits follows the exits status names, as an operator who reads
// only status does, from what a kill left. Each round runs the step status
// offers exactly as offered: its floor, clusters and tokens, preferring the
// journey's own retry, then its verb. A refused step is a dead end unless a
// remedy it names is a command the harness runs and that command is
// admitted. While every step it ran was the journey's own retry, the end state
// must come within the journey's bound, which it then proves. Otherwise the
// rounds must leave no operation running and no step offered. Status that
// offers no step over a running operation that is not the end state is a
// dead end; one that offers none over a context at rest leaves the operator's
// own retry, which the kill mode judges.
func killFollowExits(world killExits, journey killJourney, end killState) ([]string, int) {
	var failures []string
	own := true
	for round := 0; ; round++ {
		state := world.state()
		rest := world.rest()
		if state == end && own {
			if round > journey.bound {
				failures = append(failures, fmt.Sprintf("the exits status names need %d rounds, past the bound %d", round, journey.bound))
			}
			return failures, round
		}
		offered, err := world.steps()
		if err != nil {
			return append(failures, "status fails before its exit: "+err.Error()), 0
		}
		step, problem := killChooseExit(offered, journey)
		switch {
		case problem != "":
			return append(failures, problem), 0
		case step == nil && strings.HasPrefix(rest, "incomplete") && state != end:
			return append(failures, fmt.Sprintf("status offers no step over the %s it leaves", rest)), 0
		case step == nil:
			return failures, 0
		case round == journey.bound+2 && own:
			return append(failures, fmt.Sprintf("%d exits status names leave %+v, not %+v", round, state, end)), 0
		case round == journey.bound+2:
			return append(failures, fmt.Sprintf("%d exits status names leave %s, still offering %q", round, rest, offered)), 0
		}
		own = own && step.retries(journey)
		failures = append(failures, killRunStep(world, *step)...)
		failures = append(failures, world.invariants()...)
		if len(failures) != 0 {
			return failures, 0
		}
	}
}

// killExits is what following the exits reads and runs: the steps status
// offers, whether and how the context rests, its state, a step run as offered
// and the invariants after it.
type killExits struct {
	steps      func() ([]string, error)
	rest       func() string
	state      func() killState
	invoke     func(killStep) error
	invariants func() []string
}

// killExitsOf follows the exits over a killed store through the service.
func killExitsOf(ctx context.Context, service Service, snapshot *killSnapshot, pristine []byte) killExits {
	return killExits{
		steps: func() ([]string, error) {
			status, err := service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil {
				return nil, err
			}
			if status.Lifecycle != nil && status.Lifecycle.Finalization == FinalizationOwed && len(status.NextSteps) == 0 {
				return nil, errors.New("status names an owed finalization and offers no step")
			}
			return status.NextSteps, nil
		},
		rest:       func() string { return killRest(snapshot.workspace) },
		state:      func() killState { return killStateOf(snapshot.workspace, snapshot.binder, snapshot.host) },
		invoke:     func(step killStep) error { return killInvokeStep(ctx, service, step) },
		invariants: func() []string { return killInvariants(snapshot, pristine) },
	}
}

// killChooseExit picks the apply or destroy among status's steps that is the
// journey's own retry, else one of its verb, else the first.
func killChooseExit(steps []string, journey killJourney) (*killStep, string) {
	var chosen *killStep
	rank := func(step killStep) int {
		switch {
		case step.retries(journey):
			return 2
		case step.verb == journey.retry:
			return 1
		}
		return 0
	}
	for _, step := range steps {
		parsed, ok, problem := killParseStep(step)
		switch {
		case problem != "":
			return nil, problem
		case ok && (chosen == nil || rank(parsed) > rank(*chosen)):
			chosen = &parsed
		}
	}
	return chosen, ""
}

// killRemedyCommand finds the apply and destroy commands a remedy names.
var killRemedyCommand = regexp.MustCompile(`bootwright (?:apply|destroy)(?: --[a-z-]+(?: [^\s,;]+)?)*`)

// killRunStep runs one step. A step that returns an error and changes
// nothing durable was refused, which is a dead end unless one of its remedies
// names a command the harness runs that is admitted: one that succeeds or
// changes what the context holds.
func killRunStep(world killExits, step killStep) []string {
	admitted := func(step killStep) (bool, error) {
		before := world.state()
		err := world.invoke(step)
		return err == nil || world.state() != before, err
	}
	ran, err := admitted(step)
	for _, diagnostic := range diagnostics.Of(err) {
		if diagnostic.Code == authorizeUnneeded.Code || diagnostic.Code == authorizeMissing.Code {
			return []string{fmt.Sprintf("the offered %q refuses %s, so it does not carry exactly the tokens its own plan requires", step.text, diagnostic.Code)}
		}
	}
	if ran {
		return nil
	}
	for _, diagnostic := range diagnostics.Of(err) {
		for _, command := range killRemedyCommand.FindAllString(diagnostic.Remediation, -1) {
			remedy, ok, problem := killParseStep(strings.TrimRight(command, "."))
			if problem != "" || !ok || remedy.text == step.text {
				continue
			}
			if ran, _ := admitted(remedy); ran {
				return nil
			}
		}
	}
	return []string{fmt.Sprintf("the offered %q refuses, and no remedy it names is admitted: %+v", step.text, diagnostics.Of(err))}
}

func killInvokeStep(ctx context.Context, service Service, step killStep) error {
	if step.verb == reconciliation.Destroy {
		_, err := service.Destroy(ctx, DestroyRequest{
			ContextName: testContextName, Command: Command{Floor: string(step.floor), FloorClusters: step.clusters, KeepGoing: step.keepGoing, Relaxations: step.relaxations, Unregistered: step.unregistered},
			Authorizations: step.authorizations, SkipConfirmation: true,
		})
		return err
	}
	_, err := service.Apply(ctx, ApplyRequest{
		ContextName: testContextName, Stages: step.stages, Clusters: step.clusters, Authorizations: step.authorizations, SkipConfirmation: true,
	})
	return err
}

// retries reports whether the step is the journey's own retry: its verb at its
// floor, keeping going and relaxing as it does.
func (s killStep) retries(journey killJourney) bool {
	return s.verb == journey.retry && s.floor == journey.floor && s.keepGoing == journey.keepGoing && maps.Equal(s.relaxations, journey.retrying().relaxations)
}

func (j killJourney) retrying() killJourney {
	if j.continued != nil {
		j.relaxations = j.continued
	}
	return j
}

// killStep is one apply or destroy a status step names, as its flags ask.
type killStep struct {
	text                             string
	verb                             reconciliation.Verb
	floor                            reconciliation.Stage
	stages, clusters, authorizations []string
	unregistered                     []string
	relaxations                      map[string]string
	keepGoing                        bool
}

// killParseStep reads one status step. A dry run, or a command that is not an
// apply or destroy of the harness's context, is not an exit; a flag it cannot
// read is a problem.
func killParseStep(step string) (killStep, bool, string) {
	fields := strings.Fields(step)
	parsed := killStep{text: step}
	if len(fields) < 2 || fields[0] != "bootwright" || (fields[1] != string(reconciliation.Apply) && fields[1] != string(reconciliation.Destroy)) || slices.Contains(fields, "--dry-run") {
		return parsed, false, ""
	}
	parsed.verb = reconciliation.Verb(fields[1])
	var relaxations []string
	for index := 2; index < len(fields); index++ {
		flag := fields[index]
		if flag == "--keep-going" {
			parsed.keepGoing = true
			continue
		}
		if index+1 == len(fields) {
			return parsed, false, fmt.Sprintf("status offers %q, whose %s has no value", step, flag)
		}
		index++
		value := fields[index]
		switch flag {
		case "--context":
			if value != testContextName {
				return parsed, false, ""
			}
		case "--from-stage":
			parsed.floor = reconciliation.Stage(value)
		case "--stage":
			parsed.stages = strings.Split(value, ",")
		case "--clusters":
			parsed.clusters = strings.Split(value, ",")
		case "--unregistered":
			parsed.unregistered = append(parsed.unregistered, value)
		case "--authorize":
			if IsRelaxationAuthorization(value) {
				relaxations = append(relaxations, value)
			} else {
				parsed.authorizations = append(parsed.authorizations, value)
			}
		default:
			return parsed, false, fmt.Sprintf("status offers %q, whose %s the harness cannot run", step, flag)
		}
	}
	if len(relaxations) != 0 {
		read, err := ParseRelaxations(relaxations)
		if err != nil {
			return parsed, false, fmt.Sprintf("status offers %q, whose relaxations do not read: %v", step, err)
		}
		parsed.relaxations = read
	}
	return parsed, true, ""
}

// killDistinct keeps the first report of each failure, because a rule broken
// by the kill is broken again after every retry that leaves it so.
func killDistinct(failures []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, failure := range failures {
		if !seen[failure] {
			seen[failure] = true
			out = append(out, failure)
		}
	}
	return out
}

// killCheckJourney holds one journey's outcomes to the ledger and its bound.
// Only a point that converges proves a bound tight; a journey none of whose
// points converges yet has every point ledgered, and proves it once they do.
func killCheckJourney(t *testing.T, journey killJourney, outcomes []killOutcome, ledger map[string]string, reached map[string]bool) {
	t.Helper()
	deepest, converging := 0, false
	for _, outcome := range outcomes {
		reference := journey.name + "/" + outcome.key
		if outcome.mode != killModeKill {
			reference = string(outcome.mode) + " " + reference
		}
		reached[reference] = true
		if len(outcome.failures) == 0 {
			deepest, converging = max(deepest, outcome.needed), true
		}
		_, ledgered := ledger[reference]
		switch {
		case len(outcome.failures) != 0 && !ledgered:
			t.Errorf("killed at %s: %s", reference, strings.Join(outcome.failures, "; "))
		case len(outcome.failures) == 0 && ledgered:
			t.Errorf("killed at %s the store now converges: remove its ledger entry", reference)
		}
	}
	if converging && deepest < journey.bound {
		t.Errorf("no kill point needs all %d %s invocations of the bound, only %d", journey.bound, journey.retry, deepest)
	}
}

// L5: a restore killed after it reserved the whole planned set and before its
// index names it leaves the claim of an object its staged destroy took back
// unmarked; a lower floor's staged destroy then marks it again, so no
// exclusive claim of a gone object survives without its releasing mark.
func TestALowerFloorOverAKilledRestoreMarksTheGoneObjectsClaim(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	index := slices.IndexFunc(killJourneys(), func(journey killJourney) bool { return journey.name == "killed-restore-lower-floor" })
	journey := killJourneys()[index]
	rig := journey.begin(ctx, t)
	marked := func() map[string]bool {
		held := map[string]bool{}
		for _, reservation := range rig.harness.workspace.reservations {
			held[reservation.Service] = reservation.Releasing
		}
		return held
	}
	if held := marked(); held["b"] || held["a"] {
		t.Fatalf("the killed restore left the claims %+v, want b's mark cleared", rig.harness.workspace.reservations)
	}
	if err := killInvokeAt(ctx, rig.harness.service, journey.run, journey.floor); err != nil {
		t.Fatalf("the lower floor over the killed restore: %v", err)
	}
	if held := marked(); !held["b"] || held["a"] {
		t.Fatalf("the lower floor left the claims %+v, want only the gone object b's marked", rig.harness.workspace.reservations)
	}
}

// A restore stopped after its claim and before its running evidence landed
// leaves a claim that holds nothing under the trimmed context's evidence; a
// destroy that settles at the same floor reclaims it, as one over pristine
// evidence does.
func TestASettlingFloorReclaimsAStoppedRestoresClaim(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	index := slices.IndexFunc(killJourneys(), func(journey killJourney) bool { return journey.name == "staged-then-whole" })
	rig := killJourneys()[index].begin(ctx, t)
	killApplyAt(ctx, t, rig, killUnraised)
	if w := rig.harness.workspace; killIdleClaims(w) != 1 || killRest(w) != "trimmed from clusters" {
		t.Fatalf("the stopped restore left %d idle claims beside %s", killIdleClaims(w), killRest(w))
	}
	if err := killInvokeAt(ctx, rig.harness.service, reconciliation.Destroy, reconciliation.StageClusters); err != nil {
		t.Fatal(err)
	}
	if w := rig.harness.workspace; killIdleClaims(w) != 0 || killRest(w) != "trimmed from clusters" {
		t.Fatalf("the settling floor left %d idle claims beside %s", killIdleClaims(w), killRest(w))
	}
}

func (c *killHost) Facts(block reconciliation.Block) (Facts, error) { return doubleFacts(c, block) }

func (c killNodes) Facts(block reconciliation.Block) (Facts, error) { return doubleFacts(c, block) }

func (m killNodeMachines) Facts(block reconciliation.Block) (Facts, error) {
	return realizedFacts(m.killNodes.Facts(block))
}

func (h *killHost) ValidateEvidence(block reconciliation.Block, _ reconciliation.Verb, _ json.RawMessage) error {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if h.rejected[block.ID] {
		return errors.New("the evidence of " + block.ID + " names another target")
	}
	return nil
}

func (*killHost) FieldCoverage() []FieldCoverage { return nil }

// killEvidenceState is what a convergence compares of the mutation record:
// its state, since the generation counts the publications each path made.
func killEvidenceState(data []byte) string {
	evidence, readable := reconciliation.ReadEvidence(data)
	if !readable {
		return strings.TrimSpace(string(data))
	}
	return string(evidence.Operation) + "/" + string(evidence.Ownership)
}
