package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type decider struct {
	preparation  *reconciliation.PreparationScope
	sources      *compilations
	operations   OperationStoreFactory
	capabilities CapabilityResolver
	preparations []PreparationDefinition
	planner      decisionPlanner
	proofs       decisionProofs
	changeRemedy func(View) string
	command      command
	selection    reconciliation.Selection
}

func (s engine) decider(scope *reconciliation.PreparationScope) decider {
	return decider{
		preparation: scope, sources: newCompilations(s.compiler), operations: s.options.Operations,
		capabilities: s.capabilities, preparations: s.options.Preparations, planner: s, proofs: s, changeRemedy: s.changeRemedy, command: s.command,
	}
}

func (d decider) store(view View) decisionRecords {
	return d.operations(view.Operations(), view.Logs())
}

func (d decider) preparationDefinition(kind string) (PreparationDefinition, bool) {
	return preparationDefinitionOf(d.preparations, kind)
}

// decideShared takes one decision from durable state read under the shared
// lock, together with the identity of the context it read.
func (s engine) decideShared(ctx context.Context, name string, verb reconciliation.Verb, selection reconciliation.Selection, scope *reconciliation.PreparationScope) (operationPlan, ContextIdentity, error) {
	var decided operationPlan
	var identity ContextIdentity
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		if err := checkMutationLease(ctx, view); err != nil {
			return err
		}
		var err error
		identity = view.Identity()
		decided, err = s.decider(scope).decide(ctx, view, verb, selection)
		if err == nil {
			decided.review, err = s.verifyReview(view, decided)
		}
		if err != nil || !decided.noop || decided.operation.ID == "" || len(decided.plan.Blocks) == 0 {
			return err
		}
		store := s.store(view)
		decided.settledBlocks, err = s.recordedBlockResults(ctx, store, decided.operation, decided.plan, decided.states, "")
		if err == nil && decided.operation.Verb == reconciliation.Destroy && verb == reconciliation.Destroy {
			decided.remains, err = remainsOf(ctx, store, decided)
		}
		return err
	})
	return decided, identity, err
}

func checkMutationLease(ctx context.Context, view View) error {
	active, _, err := view.MutationLease(ctx)
	if err == nil && active {
		return contexts.MutationBusy(view.Identity().Name)
	}
	return err
}

// decide reads durable state and returns the one legal transition, planned
// from the context it read. Changed desired state never turns a continuation
// into a reconciliation. An operation whose finalization is due is marked
// before any other decision is taken.
func (d decider) decide(ctx context.Context, view View, verb reconciliation.Verb, selection reconciliation.Selection) (operationPlan, error) {
	if verb != reconciliation.Apply && verb != reconciliation.Destroy {
		return operationPlan{}, engineRequestDefect.Fail("a decision was asked for no verb; only apply and destroy decide", "")
	}
	d.selection = selection
	d.operations = indexReadOnce(d.operations)
	if verb == reconciliation.Apply {
		if err := refuseUnfinishedUpdate(ctx, d.store(view), view.Identity().Name, "no apply"); err != nil {
			return operationPlan{}, err
		}
	}
	decided, err := d.decideFrom(ctx, view, verb, selection)
	if err == nil {
		decided.basis.update, err = readUpdateRecords(ctx, d.store(view))
	}
	decided.basis.context = view.Identity().Name
	decided, err = d.withPhases(ctx, d.store(view), decided, err)
	decided, err = d.withEntry(ctx, view, decided, err)
	return decided, err
}

type onceIndex struct {
	read  bool
	index operationstore.Index
	err   error
}

type indexOnceStore struct {
	OperationStore
	once *onceIndex
}

func indexReadOnce(factory OperationStoreFactory) OperationStoreFactory {
	once := &onceIndex{}
	return func(records, logs operationstore.Area) OperationStore {
		return indexOnceStore{OperationStore: factory(records, logs), once: once}
	}
}

func (s indexOnceStore) ReadSuspension(ctx context.Context, owner, block string) (operationstore.Suspension, bool, error) {
	records, ok := s.OperationStore.(suspensionReader)
	if !ok {
		return operationstore.Suspension{}, false, engineRequestDefect.Fail("the operation store cannot read the sign-on suspension record of block "+block, "")
	}
	return records.ReadSuspension(ctx, owner, block)
}

func (s indexOnceStore) Index(ctx context.Context) (operationstore.Index, error) {
	if !s.once.read {
		s.once.index, s.once.err = s.OperationStore.Index(ctx)
		s.once.read = true
	}
	return s.once.index, s.once.err
}

func (d decider) withEntry(ctx context.Context, view View, decided operationPlan, err error) (operationPlan, error) {
	if err != nil {
		return decided, err
	}
	decided.entry, err = d.planner.entryTargets(ctx, view, decided)
	if err == nil && view != nil && decided.verb == reconciliation.Destroy && (!decided.fresh || decided.basis.record.Verb == reconciliation.Destroy) {
		var recorded operationstore.PowerIntents
		recorded, err = d.operations(view.Operations(), view.Logs()).ReadPowerIntents(ctx)
		for _, intent := range recorded.Intents {
			decided.intents = append(decided.intents, intent.Machine)
		}
	}
	if err == nil && len(decided.plan.Blocks) != 0 && d.sources.hasCompiled() {
		decided.sites = d.planSites(ctx, view, decided, false)
	}
	return decided, err
}

func (d decider) withPhases(ctx context.Context, store recordReader, decided operationPlan, err error) (operationPlan, error) {
	if err != nil || decided.verb != reconciliation.Destroy {
		return decided, err
	}
	decided.phases = d.planner.computePhases(decided.plan)
	decided.applyOnly = applyOnlySteps(d.capabilities, decided.presents, decided.plan)
	if decided.noop || decided.finalize {
		return decided, nil
	}
	if !decided.fresh {
		phases, err := proveContinued(ctx, d.capabilities, d.planner.proveEffects, d.proofs.proveKeptContracts, store, decided.plan, decided.phases, decided.operation)
		decided.phases = phases
		return decided, err
	}
	phases, err := proveInverse(ctx, nil, decided.plan, decided.phases, decided.operation)
	if err != nil {
		return decided, err
	}
	decided.phases = phases
	return decided, proveColumn(decided.plan, phases, decided.operation)
}

func proveContinued(ctx context.Context, capabilities CapabilityResolver, effects func(context.Context, reconciliation.Plan, removalPhases, operationstore.Operation) error, kept func(context.Context, recordReader, reconciliation.Plan, operationstore.Operation) error, store recordReader, plan reconciliation.Plan, phases removalPhases, operation operationstore.Operation) (removalPhases, error) {
	phases, err := proveInverse(ctx, capabilities, plan, phases, operation)
	if err != nil {
		return phases, err
	}
	if err = effects(ctx, plan, phases, operation); err == nil {
		err = proveColumn(plan, phases, operation)
	}
	if err == nil {
		err = proveRecorded(ctx, capabilities, store, plan, operation)
	}
	if err == nil {
		err = kept(ctx, store, plan, operation)
	}
	if err == nil && staged(operation) {
		err = Service{capabilities: capabilities}.proveKeptProjection(ctx, store, plan, operation)
	}
	return phases, err
}

func (d decider) decideFrom(ctx context.Context, view View, verb reconciliation.Verb, selection reconciliation.Selection) (operationPlan, error) {
	store := d.store(view)
	index, err := store.Index(ctx)
	if err != nil {
		return operationPlan{}, err
	}
	if index.Current == "" {
		if classify(verb, standing{}) == transitionSettle {
			return unclaimed(ctx, view, store)
		}
		// A lost index reads as no operation, and an apply registered over it
		// would leave the effects its records name to nothing.
		if err := refuseUnindexed(ctx, view, store); err != nil {
			return operationPlan{}, err
		}
		return d.freshApply(ctx, view, selection)
	}
	read, err := d.readStanding(ctx, view, store, verb, index.Current)
	if err != nil {
		return operationPlan{}, err
	}
	return d.decideOver(ctx, view, store, verb, selection, read)
}

// facts is what one decision reads of the current operation's records, once, under the shared lock.
type facts struct {
	operation  operationstore.Operation
	frozen     reconciliation.Plan
	states     reconciliation.BlockStates
	attempts   map[string]int
	held       standing
	drift      string
	relaxation relaxationChange
}

// readStanding refuses an unadmitted preparation before it reads whether a finalization is due.
func (d decider) readStanding(ctx context.Context, view View, store decisionRecords, verb reconciliation.Verb, current string) (facts, error) {
	operation, err := store.ReadOperation(ctx, current)
	if err != nil {
		return facts{}, err
	}
	frozen, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return facts{}, err
	}
	states, attempts, err := blockRecords(ctx, store, operation.ID, frozen)
	if err != nil {
		return facts{}, err
	}
	if verb == reconciliation.Apply && d.preparation != nil && d.preparation.Command != string(reconciliation.Apply) &&
		frozen.Preparation != nil && frozen.Preparation.Command == string(reconciliation.Apply) {
		if err := d.admitPreparationCommand(frozen, operation); err != nil {
			return facts{}, err
		}
	}
	read := d.factsOver(view, operation, frozen, states, attempts)
	if !read.held.pending {
		owed, err := finalizationOwed(ctx, view, store, operation)
		if err != nil {
			return facts{}, err
		}
		read.held.finalizing = owed
	}
	return read, nil
}

func (d decider) factsOver(view View, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, attempts map[string]int) facts {
	return facts{
		operation: operation, frozen: frozen, states: states, attempts: attempts,
		held: standingOf(operation, frozen, states), drift: inputDrift(view, operation), relaxation: d.command.relaxing.over(frozen),
	}
}

// decideOver marks a due finalization the verb performs and decides again; a preview decides over the record it would leave.
func (d decider) decideOver(ctx context.Context, view View, store decisionRecords, verb reconciliation.Verb, selection reconciliation.Selection, read facts) (operationPlan, error) {
	operation, frozen, states := read.operation, read.frozen, read.states
	if classify(verb, read.held) == transitionFinalize {
		return finalization(ctx, store, verb, read)
	}
	decided, err := d.decideBy(ctx, view, store, verb, selection, read)
	if err != nil {
		return decided, err
	}
	decided, err = withLineagePlan(ctx, store, decided, operation, frozen, states)
	if err == nil {
		decided, err = withPresenting(ctx, store, decided, operation, frozen, states)
	}
	if err == nil && decided.noop && verb == reconciliation.Apply && selection.Targeted() {
		plan := frozen
		if len(decided.lineagePlan.Blocks) != 0 {
			plan = decided.lineagePlan
		}
		err = checkTargets(view.Identity().Name, plan, selection)
	}
	return decided, err
}

func (d decider) decideBy(ctx context.Context, view View, store decisionRecords, verb reconciliation.Verb, selection reconciliation.Selection, read facts) (operationPlan, error) {
	operation, frozen, states, attempts := read.operation, read.frozen, read.states, read.attempts
	if read.held.missingRemovalRecords() {
		return operationPlan{}, destroyRecordsMissing.Fail(
			"the completed destroy "+operation.ID+" records no block completion for these blocks, so nothing proves their effects removed: "+strings.Join(unfinishedBlocks(frozen, states), ", "),
			deletionExit(view))
	}
	if decided, handled, err := d.decideStaged(ctx, view, store, verb, selection, operation, frozen, states, attempts); handled {
		return decided, err
	}
	name := view.Identity().Name
	held := read.held
	var admitted *additiveAdmission
	var refused error
	if verb == reconciliation.Apply {
		if read.drift != "" && operation.Verb == reconciliation.Apply && operation.State == reconciliation.OperationDone &&
			d.preparation == nil && selection.Empty() {
			if decided, err := d.settleInert(ctx, view, store, read); decided.fresh || err != nil {
				return plannedFrom(decided, operation, states, attempts), err
			}
		}
		admitted, refused = d.additive(ctx, view, store, operation, frozen, states, true)
		if refused != nil && (d.preparation != nil || frozen.Preparation != nil) {
			return operationPlan{}, refused
		}
		held.additive = admitted != nil
	}
	switch classify(verb, held) {
	case transitionAdd:
		decided, err := d.additiveTransition(view, operation, admitted, selection)
		if err != nil {
			return operationPlan{}, err
		}
		return plannedFrom(decided, operation, states, attempts), nil
	case transitionReplaceRemoval:
		return d.supersede(ctx, view, store, operation, frozen, states, attempts)
	case transitionRefuse:
		return operationPlan{}, d.refuseOver(ctx, view, operation, frozen, states)
	case transitionSettle:
		if operation.Verb == reconciliation.Apply {
			decided, err := d.settleApply(ctx, view, read, refused)
			return plannedFrom(decided, operation, states, attempts), err
		}
		return settledDestroy(ctx, store, operationPlan{noop: true, verb: verb, operation: operation, plan: frozen, states: states}), nil
	case transitionFresh:
		if operation.Verb == reconciliation.Apply {
			scope, err := removalOver(ctx, store, operation, frozen, completedOwnership(frozen))
			if err != nil {
				return operationPlan{}, err
			}
			decided, err := d.planner.freshDestroy(ctx, name, operation.Executable, operation.ID, scope, false)
			if err != nil {
				return operationPlan{}, err
			}
			return plannedFrom(decided, operation, states, attempts), nil
		}
		decided, err := d.freshApply(ctx, view, selection)
		if err != nil {
			return operationPlan{}, err
		}
		return plannedFrom(decided, operation, states, attempts), nil
	}
	if verb == reconciliation.Destroy && operation.Verb == reconciliation.Destroy {
		switch read.relaxation {
		case relaxationAdded:
			return d.supersede(ctx, view, store, operation, frozen, states, attempts)
		case relaxationDiffers:
			return operationPlan{}, refuseChangedRelaxations(name, operation, frozen, states)
		}
	}
	if err := refuseUncontinuable(ctx, store, d.capabilities, view, operation, frozen, states); err != nil {
		return operationPlan{}, err
	}
	proof := d.proofs.proveExecution(ctx, view, operation, frozen, states)
	if verb == reconciliation.Apply {
		bound, err := bindSelection(name, frozen, selection)
		if err != nil {
			return operationPlan{}, err
		}
		if err := refuseStageBoundary(name, frozen, proof.ordered(frozen), states, bound); err != nil {
			return operationPlan{}, err
		}
		selection = bound
	}
	decided := operationPlan{verb: verb, operation: operation, plan: frozen, states: states, source: operation.Source, selection: selection}
	if verb == reconciliation.Destroy && operation.Source != "" && !staged(operation) {
		released, err := sourceBindings(ctx, store, operation.Source)
		if err != nil {
			return operationPlan{}, err
		}
		decided.release = released
	}
	kept, err := keptOver(ctx, store, verb, operation, frozen, states)
	if decided.kept = kept; err != nil {
		return operationPlan{}, err
	}
	decided.executionProof = proof
	return plannedFrom(decided, operation, states, attempts), nil
}

// refuseOver refuses a verb over an incomplete operation of the other verb,
// which only an apply over an incomplete removal reaches. It names that
// removal's continuation, or the fresh removal that replaces a failed one,
// only where the proof that command would make admits it: the continuation's
// re-proof, which rebuilds no runtime, or the replacement's host proof.
// Otherwise it names the exit that proof's refusal names, followed by that
// refusal. A finalization runs no block and is held to neither.
func (d decider) refuseOver(ctx context.Context, view View, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) error {
	const message = "must be continued before another operation"
	name := view.Identity().Name
	next := nextAction(operation, frozen, states)
	var proof error
	switch {
	case next == string(reconciliation.Destroy):
		proof = d.proofs.verifyRemovalHost(ctx, view)
	case pendingRemains(frozen, states):
		proof = d.proofs.verifyContinuation(ctx, view, operation, d.proofs.proveExecution(ctx, view, operation, frozen, states), nil)
	}
	refused := diagnostics.Of(proof)
	if proof != nil && len(refused) == 0 {
		return proof
	}
	if len(refused) != 0 {
		return withCause(engineOtherVerbIncomplete.Fail("an incomplete "+string(operation.Verb)+" "+message, refused[0].Remediation), proof)
	}
	remediation := "continue it with "
	if next == string(reconciliation.Destroy) {
		remediation = "replace it with "
	}
	return engineOtherVerbIncomplete.Fail("an incomplete "+string(operation.Verb)+" "+message,
		remediation+continuationCommand(name, operation, frozen, states))
}

// completedOwnership is a completed apply's whole frozen plan: every block of
// it ran, so a block whose record reads anything but done is taken back too
// (Q93); proveRemovable resolves the unproved ones first.
func completedOwnership(frozen reconciliation.Plan) reconciliation.Plan {
	return frozen
}

// settleApply is an apply over a completed apply. A changed input refuses by
// naming what changed and the removal it needs. The unchanged input settles only
// while every block of the frozen plan is done, because the settled verb reports
// that completion: a block whose record reads anything else, a lost one included,
// contradicts it, and nothing then proves the input applied.
func (d decider) settleApply(ctx context.Context, view View, read facts, additiveRefusal error) (operationPlan, error) {
	operation, frozen, states := read.operation, read.frozen, read.states
	if read.drift != "" {
		if additiveRefusal != nil {
			return operationPlan{}, additiveRefusal
		}
		if narrowed := d.narrowing(ctx, view, read); narrowed != nil {
			return operationPlan{}, narrowed
		}
		return operationPlan{}, d.changedInput(ctx, view, operation)
	}
	unfinished, err := unfinishedOver(ctx, d.store(view), operation, frozen, states)
	if err != nil {
		return operationPlan{}, err
	}
	if len(unfinished) != 0 {
		return operationPlan{}, applyRecordsMissing.Fail(
			"the completed apply "+operation.ID+" records no block completion for these blocks, so this input cannot be proved applied: "+strings.Join(unfinished, ", "),
			unfinishedApplyExits(view))
	}
	return operationPlan{noop: true, verb: reconciliation.Apply, operation: operation, plan: frozen, states: states}, nil
}

// settleInert records the selected revision without reading Machines or changing their effects.
func (d decider) settleInert(ctx context.Context, view View, store recordReader, read facts) (operationPlan, error) {
	operation := read.operation
	before, after, ok := d.compiledBoth(ctx, view, operation)
	if !ok || !inertFields(desiredstate.Delta(before.Authored(), after.Authored()), desiredstate.Delta(before.Effective(), after.Effective())) {
		return operationPlan{}, ctx.Err()
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: read.frozen, states: read.states})
	if err != nil {
		return operationPlan{}, err
	}
	if len(chain.ownership().Unfinished()) != 0 {
		return operationPlan{}, applyRecordsMissing.Fail(
			"the completed apply "+operation.ID+" has unfinished blocks in its lineage, so this input cannot be proved applied",
			unfinishedApplyExits(view))
	}
	held, err := chain.plan()
	if err != nil {
		return operationPlan{}, err
	}
	fresh, err := d.planner.planSelected(ctx, view, after, planningOwners)
	if err != nil || admitInert(held, fresh) != claimInert {
		return operationPlan{}, ctx.Err()
	}
	if err := d.proofs.proveLineageContracts(chain); err != nil {
		return operationPlan{}, err
	}
	settle, err := reconciliation.RestoringNone(fresh)
	if err != nil {
		return operationPlan{}, err
	}
	return operationPlan{
		fresh: true, verb: reconciliation.Apply, plan: settle,
		predecessor: operation.ID, lineagePlan: held,
		basis: basis{revision: view.Identity().Revision, input: inputDigest(view)},
	}, nil
}

// unfinishedApplyExits names the destroy of the whole frozen plan, or the deletion.
func unfinishedApplyExits(view View) string {
	return "take back its whole frozen plan with " + contextCommand(view.Identity().Name, string(reconciliation.Destroy)) +
		", which first resolves each unproved block, or " + deletionExit(view)
}

// unfinishedBlocks names each block of a frozen plan whose record reads
// anything but done, with the state it reads, in frozen order. A lost record
// reads as pending.
func unfinishedBlocks(frozen reconciliation.Plan, states reconciliation.BlockStates) []string {
	unfinished := []string{}
	for _, block := range frozen.Blocks {
		state := states.Of(block.ID)
		if state == reconciliation.BlockDone {
			continue
		}
		unfinished = append(unfinished, block.ID+" ("+string(state)+")")
	}
	return unfinished
}

const driftRevision = "revision"

func inputDrift(view View, operation operationstore.Operation) string {
	identity := view.Identity()
	if operation.Context != identity.Name || operation.Revision != identity.Revision {
		return driftRevision
	}
	return ""
}

const changedInputMessage = "the desired state changed after this apply completed"

func (d decider) changedInput(ctx context.Context, view View, operation operationstore.Operation) error {
	name := view.Identity().Name
	remedy := d.changeRemedy(view)
	destroy := []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}
	named, ok := d.namedChange(ctx, view, operation)
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ok {
		return applyInputChanged.FailWith(changedInputMessage, remedy, destroy)
	}
	return applyInputChanged.FailWith(changedInputMessage+": "+named, remedy+"; "+contextCommand(name, "diff")+" shows each change", destroy)
}

const sameObjects = "its bytes changed, but it declares the same objects"

func (d decider) namedChange(ctx context.Context, view View, operation operationstore.Operation) (string, bool) {
	sources, err := view.Revision(ctx, operation.Revision)
	if err != nil {
		return "", false
	}
	before, err := d.sources.compileSources(ctx, sources)
	if err != nil {
		return "", false
	}
	after, err := d.sources.compile(ctx, view)
	if err != nil {
		return "", false
	}
	delta := desiredstate.Delta(before.Effective(), after.Effective())
	if delta.Empty() {
		return sameObjects, true
	}
	return describeChanges(objectChanges(delta), delta.Overflow), true
}

// refuseStageBoundary refuses before any effect exactly when the selected
// stages admit no work, as admission's first choice decides it. It names the
// exact apply that would unblock the operation, the selection widened by the
// stage it needs, so a selection mistake is corrected rather than silently
// doing nothing. A stage expansion binds authorization to the work it admits.
// While any block is failed, the work is the retries the scheduler would
// start, so a selection that admits none of the failed blocks refuses whichever
// one comes first.
func refuseStageBoundary(contextName string, plan, ordered reconciliation.Plan, states reconciliation.BlockStates, selection reconciliation.Selection) error {
	if !selection.Stages.Selects(reconciliation.StageController) {
		for _, block := range plan.Blocks {
			if block.Stage == reconciliation.StageController && unproved(states.Of(block.ID)) {
				return applyControllerUnproved.Fail("the controller stage has an unproved effect",
					"repeat "+widenedApply(contextName, plan, states, selection, reconciliation.StageController))
			}
		}
	}
	kind, admitted := firstAdmission(ordered, states, selection, nil, nil, nil)
	if len(admitted) != 0 {
		return nil
	}
	if selection.Targeted() {
		return targetedBoundary(contextName, plan, states, selection, kind)
	}
	tokens := authorizing(authorizationPlan(plan, states, reconciliation.Selection{}))
	if selection.Until != "" {
		flags := tokens
		if len(selection.Stages) != 0 {
			flags = append([]string{"--stage", strings.Join(selection.Stages.Names(), ",")}, tokens...)
		}
		unstaged := selection
		unstaged.Stages = nil
		if kind == StepStart {
			if ready := reconciliation.Startable(ordered, states, unstaged); len(ready) != 0 {
				return applyStageEmpty.Fail("the selected stages have nothing to start",
					"repeat "+widenedApply(contextName, plan, states, selection, ready[0].Stage))
			}
		}
		if kind == StepRetry {
			for _, block := range plan.Blocks {
				if states.Of(block.ID) == reconciliation.BlockFailed && unstaged.Admits(block) {
					return applyStageExcludesRetry.Fail("the block this operation must retry is outside the selected stages",
						"repeat "+widenedApply(contextName, plan, states, selection, block.Stage))
				}
			}
		}
		return applyStageEmpty.Fail(
			"the add-on instance --until names and the blocks it requires have nothing to start under this selection",
			"repeat "+contextCommand(contextName, string(reconciliation.Apply), flags...)+" without --until")
	}
	if kind == StepRetry {
		failed, _ := plan.Block(heldBehind(ordered, states, nil))
		return applyStageExcludesRetry.Fail(
			"the block this operation must retry is outside the selected stages",
			"repeat "+widenedApply(contextName, plan, states, selection, failed.Stage))
	}
	ready := reconciliation.Ready(ordered, states)
	if len(ready) == 0 {
		return applyStageEmpty.Fail("the selected stages have nothing to start",
			"repeat "+contextCommand(contextName, string(reconciliation.Apply), tokens...)+" without --stage")
	}
	return applyStageEmpty.Fail(
		"the selected stages have nothing to start",
		"repeat "+widenedApply(contextName, plan, states, selection, ready[0].Stage))
}

func targetedBoundary(name string, plan reconciliation.Plan, states reconciliation.BlockStates, selection reconciliation.Selection, kind string) error {
	unstaged := selection
	unstaged.Stages = nil
	unstaged, _ = unstaged.Bind(plan)
	ready := reconciliation.Ready(plan, states)
	for _, block := range plan.Blocks {
		if !unstaged.Admits(block) {
			continue
		}
		if kind == StepRetry && states.Of(block.ID) == reconciliation.BlockFailed ||
			kind == StepStart && slices.ContainsFunc(ready, func(ready reconciliation.Block) bool { return ready.ID == block.ID }) {
			wider := selection
			wider.Stages = append(slices.Clone(selection.Stages), block.Stage)
			wider.Stages, _ = reconciliation.ParseStages(wider.Stages.Names())
			return applyStageEmpty.Fail("the selected stages leave prerequisite "+block.ID+" outside this invocation",
				"review "+contextCommand(name, "apply --dry-run", invocationFlags(stagedFloor{}, wider, nil)...))
		}
	}
	if kind == StepRetry {
		failed := heldBehind(plan, states, nil)
		return applyStageExcludesRetry.Fail("the selected targets cannot retry "+failed,
			"review the failed block and explicitly select its target with bootwright apply --dry-run")
	}
	return applyStageEmpty.Fail("the selected targets have no work that can start",
		"review the recorded status and select a target with pending work or its required shared targets")
}

func checkTargets(contextName string, plan reconciliation.Plan, selection reconciliation.Selection) error {
	if len(selection.Clusters) != 0 {
		for _, block := range plan.Blocks {
			if len(block.ClusterOwners) == 0 && clusterChild(block.BlockDefinition) {
				return applyTargetOwnershipMissing.Fail("the frozen plan lacks cluster ownership for "+block.ID,
					"")
			}
		}
	}
	if missing := selection.MissingTargets(plan); len(missing) != 0 {
		return applyTargetUnknown.Fail("the plan has no blocks for selected targets: "+strings.Join(missing, ", "),
			"inspect this context with "+contextCommand(contextName, "status")+" and select a target with planned work")
	}
	return nil
}

func bindSelection(contextName string, plan reconciliation.Plan, selection reconciliation.Selection) (reconciliation.Selection, error) {
	if err := checkTargets(contextName, plan, selection); err != nil {
		return selection, err
	}
	bound, ok := selection.Bind(plan)
	if ok {
		return bound, nil
	}
	if selection.Targeted() {
		return selection, applyUntilUnknown.Fail("the add-on named by --until is outside the selected targets or absent from the plan",
			"select its cluster and name a planned add-on instance")
	}
	candidates := reconciliation.UntilCandidates(plan)
	if len(candidates) == 0 {
		return selection, applyUntilUnknown.Fail("the plan has no add-on instance for --until to name",
			"repeat "+contextCommand(contextName, string(reconciliation.Apply))+" without --until")
	}
	if len(candidates) > 8 {
		candidates = append(candidates[:8], "and "+strconv.Itoa(len(candidates)-8)+" more")
	}
	return selection, applyUntilUnknown.Fail("the plan has no add-on instance named by --until",
		"name one of: "+strings.Join(candidates, ", "))
}

// widenedApply is the apply whose selection adds the stage a refusal needs, in
// the canonical order --stage lists them, with the plan's authorizations.
func widenedApply(name string, plan reconciliation.Plan, states reconciliation.BlockStates, selection reconciliation.Selection, needed reconciliation.Stage) string {
	stages := append(slices.Clone(selection.Stages), needed)
	selection.Stages, _ = reconciliation.ParseStages(stages.Names())
	bound, _ := selection.Bind(plan)
	return contextCommand(name, "apply", invocationFlags(stagedFloor{}, bound, authorizing(authorizationPlan(plan, states, bound)))...)
}

// freshApply is the one fresh-plan decision: apply registers the transition it
// returns and plan previews that same transition, so each refusal it makes is
// the one both verbs report before registration. It is pure, because a preview
// takes it too: it compiles the frozen input and plans, and binds, reserves and
// writes nothing.
func (d decider) freshApply(ctx context.Context, view View, selection reconciliation.Selection) (operationPlan, error) {
	state, err := d.sources.compile(ctx, view)
	if err != nil {
		return operationPlan{}, err
	}
	if err := d.planner.refuseUnsupported(state, d.preparation); err != nil {
		return operationPlan{}, err
	}
	pendable, err := d.planner.pendable(ctx, view, state, selection, false, nil)
	if err != nil {
		return operationPlan{}, err
	}
	plan, binding, err := d.planner.planFrom(ctx, view, state, d.preparation, pendable)
	if err != nil {
		return operationPlan{}, err
	}
	if err := d.planner.refuseUnremovable(plan); err != nil {
		return operationPlan{}, err
	}
	if err := d.planner.refuseUnfitRemoval(ctx, plan); err != nil {
		return operationPlan{}, err
	}
	if len(plan.Blocks) == 0 {
		return operationPlan{}, applyNothingDeclared.Fail("the selected Environment declares nothing this executable would create", "declare a managed infrastructure service, or see "+supportedExample)
	}
	if err := refuseWaitingTargets(view.Identity().Name, plan, binding, selection); err != nil {
		return operationPlan{}, err
	}
	selection, err = bindSelection(view.Identity().Name, plan, selection)
	if err != nil {
		return operationPlan{}, err
	}
	if err := refuseStageBoundary(view.Identity().Name, plan, plan, nil, selection); err != nil {
		return operationPlan{}, err
	}
	return operationPlan{
		fresh: true, verb: reconciliation.Apply, plan: plan, binding: binding, selection: selection,
		basis: basis{revision: view.Identity().Revision, input: inputDigest(view)},
	}, nil
}

// supersedable reports whether a fresh removal may replace an incomplete
// operation. Any apply that has not completed qualifies, because what it owns
// is every block it started and that set is the same whether a block stopped
// at a boundary, failed, or lost its outcome to an interruption. An unproved
// block is not an exception to that: the removal proves it before it registers
// anything, and a block it cannot prove refuses the removal there. An
// incomplete removal is continued instead, and only a failed one is replaced,
// because a removal that lost an outcome is resolved by repeating itself.
// Replacement is the road out of a repair that changes what a block freezes,
// since a continuation keeps its frozen blocks.
func supersedable(operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) bool {
	return replaces(operation.Verb, decidedState(operation, frozen, states))
}

// mayHaveStartedNothing reports whether an operation's own state admits that it
// owns no effect. An apply registers before its first block starts, so one that
// stopped before starting any is still running or paused. A completed apply's
// blocks are all done, a failed or unknown apply holds the block that made it
// so or, lagging behind them, blocks that are all done, and a failed removal
// whose blocks are all done is finalized before any decision reaches here.
func mayHaveStartedNothing(operation operationstore.Operation) bool {
	return operation.Verb == reconciliation.Apply &&
		(operation.State == reconciliation.OperationRunning || operation.State == reconciliation.OperationPaused)
}

// supersede plans a fresh removal over what an incomplete operation still owns:
// the blocks an apply started, or the blocks a removal has not yet proved gone.
func (d decider) supersede(ctx context.Context, view View, store decisionRecords, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, attempts map[string]int) (operationPlan, error) {
	name := view.Identity().Name
	if operation.Verb == reconciliation.Apply {
		// An empty set the operation's own state cannot explain is refused by
		// freshDestroy first, whatever else the records say.
		owned, startedNothing := reconciliation.OwnedSubset(frozen, states), mayHaveStartedNothing(operation)
		if len(owned.Blocks) != 0 || startedNothing {
			if err := refuseContradictions(ctx, store, name, operation, frozen, states, attempts); err != nil {
				return operationPlan{}, err
			}
		}
		scope, err := removalOver(ctx, store, operation, frozen, owned)
		if err != nil {
			return operationPlan{}, err
		}
		decided, err := d.planner.freshDestroy(ctx, name, operation.Executable, operation.ID, scope, startedNothing)
		if err != nil {
			return operationPlan{}, err
		}
		return plannedFrom(decided, operation, states, attempts), nil
	}
	if staged(operation) {
		if err := refuseStagedRelaxations(d.command.relaxing.machines(), slices.Collect(maps.Keys(d.command.relaxing.poweredOffMachines())), "since the unfinished staged destroy "+operation.ID+" continues only as a staged destroy"); err != nil {
			return operationPlan{}, err
		}
	}
	// A superseded removal is continued by nothing, so its own binding is
	// released beside the lineage's once the replacement completes. The one it
	// reopens is the removal's own, which differs from the lineage root's only
	// after an access-credential rebind.
	scope, err := replacementOf(ctx, store, operation, frozen, states)
	if err != nil {
		return operationPlan{}, err
	}
	scope.keptHosts, scope.blanks, scope.narrowed = frozenKept(frozen), frozenBlanks(frozen), staged(operation)
	decided, err := d.planner.freshDestroy(ctx, name, operation.Executable, operation.Source, scope, false)
	if err != nil {
		return operationPlan{}, err
	}
	if staged(operation) {
		decided.stage = floorOf(operation.Stage).record(slices.Clone(operation.Stage.TakenBack), slices.Clone(operation.Stage.KeptPower))
		if err := proveRecorded(ctx, d.capabilities, store, decided.plan, operation); err != nil {
			return operationPlan{}, err
		}
		decided.release = nil
		folded, err := removalLineage(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
		if err != nil {
			return operationPlan{}, err
		}
		decided.kept, decided.keptBlocks = folded.keptLive(), folded.keptBlocks()
	}
	if decided, err = d.replacing(ctx, store, decided, operation, frozen, states); err != nil {
		return operationPlan{}, err
	}
	return plannedFrom(decided, operation, states, attempts), nil
}

func (d decider) replacing(ctx context.Context, store decisionRecords, decided operationPlan, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) (operationPlan, error) {
	var err error
	decided.replacedPhases = d.planner.computePhases(frozen)
	if len(unprovedOutside(frozen, states, nil)) != 0 {
		if decided.replacedPhases, err = proveInverse(ctx, d.capabilities, frozen, decided.replacedPhases, operation); err != nil {
			return operationPlan{}, err
		}
		if err = d.planner.proveEffects(ctx, frozen, decided.replacedPhases, operation); err != nil {
			return operationPlan{}, err
		}
		if err = proveColumn(frozen, decided.replacedPhases, operation); err != nil {
			return operationPlan{}, err
		}
		if err = proveRecorded(ctx, d.capabilities, store, frozen, operation); err != nil {
			return operationPlan{}, err
		}
	}
	return decided, nil
}

// plannedFrom records the durable state a transition was planned from. The
// decision is read under the shared lock and the effects run under the
// exclusive one, so the transition re-proves this before it registers. It
// keeps the input a fresh apply recorded compiling its plan.
func plannedFrom(decided operationPlan, operation operationstore.Operation, states reconciliation.BlockStates, attempts map[string]int) operationPlan {
	planned := recorded(operation, states, attempts)
	decided.basis.operation, decided.basis.state, decided.basis.record = planned.operation, planned.state, planned.record
	decided.basis.blocks, decided.basis.attempts = planned.blocks, planned.attempts
	return decided
}

// recorded is the basis an operation's records give, sharing nothing with
// them. Its bindings stay an empty set rather than none, because the record
// it is compared with decodes an empty set that way.
func recorded(operation operationstore.Operation, states reconciliation.BlockStates, attempts map[string]int) basis {
	record := operation
	record.Bindings = slices.Clone(operation.Bindings)
	return basis{
		operation: operation.ID, state: operation.State, record: record,
		blocks: maps.Clone(states), attempts: maps.Clone(attempts),
	}
}

// blockRecords reads each frozen block's record: the state it proves and the
// attempts it counts. A block retried by another invocation that failed again
// leaves the state it found, so only its count shows the retry. A lost record
// reads as pending with no attempt.
func blockRecords(ctx context.Context, store recordReader, id string, frozen reconciliation.Plan) (reconciliation.BlockStates, map[string]int, error) {
	states := make(reconciliation.BlockStates, len(frozen.Blocks))
	attempts := make(map[string]int, len(frozen.Blocks))
	for _, block := range frozen.Blocks {
		record, err := store.Block(ctx, id, block.ID)
		if err != nil {
			return nil, nil, err
		}
		states[block.ID], attempts[block.ID] = record.State, record.Attempts
	}
	return states, attempts, nil
}

func firstBinding(bindings []string) string {
	if len(bindings) == 0 {
		return ""
	}
	return bindings[0]
}

// inputDigest binds the operation to the exact frozen bytes it planned from,
// independently of the revision identity the registry records.
func inputDigest(view View) string {
	return digestOf(view.Inputs())
}

func digestOf(sources desiredstate.Sources) string {
	parts := make([]string, 0, len(sources.Files))
	for _, file := range sources.Files {
		content := sha256.Sum256(file.Bytes())
		parts = append(parts, file.Path()+"\x00"+hex.EncodeToString(content[:]))
	}
	slices.Sort(parts)
	digest := sha256.Sum256([]byte("bootwright.reconciliation.input-v1\x00" + strings.Join(parts, "\x00")))
	return hex.EncodeToString(digest[:])
}
