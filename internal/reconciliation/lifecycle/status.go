package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// Status reads durable state and samples the local mutation lease. It
// contacts no host, allocates no identity and writes nothing.
func (s Service) Status(ctx context.Context, request StatusRequest) (*StatusResult, error) {
	return s.serving(command{}).statusOf(ctx, request)
}

func (s engine) statusOf(ctx context.Context, request StatusRequest) (*StatusResult, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	name, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	var result *StatusResult
	if request.History {
		err := s.workspace.ReadHistory(ctx, name, request.HistoryCursor, func(identity ContextIdentity, selections contexts.SelectionHistory, area operationstore.Area) error {
			history, err := s.history(ctx, identity, selections, area)
			if err != nil {
				return err
			}
			history.filter(request.HistoryOperation, request.HistoryFailed)
			result = &StatusResult{Context: identity, History: history}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return result, nil
	}
	var frozen frozenReopen
	var desired *api.Catalog
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		active, holders, err := view.MutationLease(ctx)
		if err != nil {
			return err
		}
		value, selected, err := s.status(ctx, view)
		result, desired = value, selected
		if err != nil {
			return err
		}
		result.MutationActive, result.Holders = active, holders
		if active && result.Registration != nil {
			result.Registration.State = RegistrationRegistering
		}
		if request.Paths {
			var warnings []diagnostics.Diagnostic
			if result.Paths, warnings, err = s.contextPaths(ctx, name); err != nil {
				return err
			}
			result.Warnings = append(result.Warnings, warnings...)
		}
		frozen, err = frozenReopenOf(ctx, s.store(view), s.capabilities)
		if result.Lifecycle == nil {
			return err
		}
		return s.tolerated(ctx, view, operationstore.Operation{ID: result.Lifecycle.Operation}, result, err)
	})
	if err != nil {
		return nil, err
	}
	s.nameBindingHealth(ctx, name, result, frozen)
	if desired != nil {
		s.nameReadiness(ctx, name, result, *desired)
	}
	if result.Lifecycle != nil {
		result.Lifecycle.Next = stepToken(name, reconciliation.Verb(result.Lifecycle.Verb), result.NextSteps, result.Lifecycle.Next)
	}
	return result, nil
}

// contextPaths refuses a build wired with no source rather than answer empty.
func (s Service) contextPaths(ctx context.Context, name string) ([]ContextPath, []diagnostics.Diagnostic, error) {
	if s.options.Paths == nil {
		return nil, nil, engineWiringMissing.Fail("context paths are not configured", "")
	}
	paths, warnings, err := s.options.Paths.Paths(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	return append([]ContextPath{}, paths...), warnings, nil
}

// ObjectOwnership is what the context's current operation proves about one API
// object: the verb that froze its blocks and the least settled state they
// reached. Several blocks may realize one object, so the reported state is the
// one an operator must act on, never the most favorable of them.
type ObjectOwnership struct {
	Verb           string
	State          string
	Life           string
	MixedOwnership bool
}

// Ownership reports what durable evidence proves about each object the current
// operation's frozen plan names, together with the objects its removal has
// already taken back, keyed by the object's API identity. It performs no probe
// and writes nothing. An object neither names has no entry: the absence of a
// record is not evidence that nothing was realized.
func (s Service) Ownership(ctx context.Context, contextName string) (map[string]ObjectOwnership, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	name, err := s.resolve(ctx, contextName)
	if err != nil {
		return nil, err
	}
	owned := map[string]ObjectOwnership{}
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return err
		}
		operation, err := store.ReadOperation(ctx, index.Current)
		if err != nil {
			return err
		}
		plan, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return err
		}
		states, err := store.BlockStates(ctx, operation.ID, plan)
		if err != nil {
			return err
		}
		inventory, err := ownedInventory(ctx, store, lineageMember{operation: operation, plan: plan, states: states})
		if err != nil {
			return err
		}
		for _, object := range inventory {
			owned[object.Kind+"/"+object.Object] = ObjectOwnership{
				Verb: string(object.Verb), State: string(object.State), Life: string(object.Life),
				MixedOwnership: object.MixedOwnership,
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return owned, nil
}

// removedApply reads the apply a removal removes, its frozen plan and what its
// block records reached.
func removedApply(ctx context.Context, store recordReader, source string) (operationstore.Operation, reconciliation.Plan, reconciliation.BlockStates, error) {
	applied, err := store.ReadOperation(ctx, source)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, nil, err
	}
	plan, err := store.ReadPlan(ctx, applied.ID)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, nil, err
	}
	states, err := store.BlockStates(ctx, applied.ID, plan)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, nil, err
	}
	merged, reached, err := appliedView(ctx, store, applied, plan, states)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, nil, err
	}
	return applied, merged, reached, nil
}

// recordOwnership keeps the least settled state reported for one object, so a
// removal that proved one of its blocks gone never reports the object settled
// while another block of it still needs an operator.
func recordOwnership(owned map[string]ObjectOwnership, block reconciliation.Block, verb reconciliation.Verb, state reconciliation.BlockState) {
	identity := block.Kind + "/" + block.Object
	current, seen := owned[identity]
	if !seen || settlement(string(state)) < settlement(current.State) {
		owned[identity] = ObjectOwnership{Verb: string(verb), State: string(state)}
	}
}

// settlement ranks how completely a block's effect is settled. A lower rank is
// the state an operator must act on first.
func settlement(state string) int {
	switch reconciliation.BlockState(state) {
	case reconciliation.BlockUnknown:
		return 0
	case reconciliation.BlockRunning:
		return 1
	case reconciliation.BlockFailed:
		return 2
	case reconciliation.BlockPending:
		return 3
	case reconciliation.BlockDone:
		return 4
	}
	return 0
}

func (s engine) status(ctx context.Context, view View) (*StatusResult, *api.Catalog, error) {
	result := &StatusResult{
		Context:         view.Identity(),
		Clusters:        []ClusterSummary{},
		StorageClusters: []ClusterSummary{},
		Shared:          []ServiceSummary{},
		NextSteps:       []string{},
		Readiness:       []ReadinessGap{},
		Contradictions:  []string{},
	}
	selected, uncompiled, damaged, err := s.desiredStatus(ctx, view, result)
	if err != nil {
		return nil, nil, err
	}
	store := s.store(view)
	result.Capacity = capacity(ctx, view, store)
	index, err := store.Index(ctx)
	if err != nil {
		return nil, nil, err
	}
	result.SetupChecks = setupChecks(view, index.Current != "")
	if index.Current == "" {
		if err := s.idleStatus(ctx, view, store, result); err != nil || !damaged {
			return result, selected, err
		}
		uncompiled.Exit, result.NextSteps = idleDamageExit(view.Identity().Name, result.NextSteps, result.Registration == nil)
		result.Damaged = append(result.Damaged, uncompiled)
		return result, selected, nil
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil {
		return nil, nil, err
	}
	if damaged {
		uncompiled.Exit = "take back what operation " + operation.ID + " owns with " + contextCommand(view.Identity().Name, string(reconciliation.Destroy)) +
			", which plans from its frozen plan, or continue it with the build that registered it, " + buildIdentity(operation.Executable)
		result.Damaged = append(result.Damaged, uncompiled)
	}
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return nil, nil, err
	}
	// A block retried after it failed again reads the state it found, so only
	// its record's count shows the retry.
	states, attempts, err := blockRecords(ctx, store, operation.ID, plan)
	if err != nil {
		return nil, nil, err
	}
	handoffPlan, handoffStates, handoffErr := appliedView(ctx, store, operation, plan, states)
	if err = s.tolerated(ctx, view, operation, result, handoffErr); err != nil {
		return nil, nil, err
	}
	held, err := s.handoffHeld(ctx, view, store, operation, plan, handoffPlan, handoffStates)
	if err != nil {
		return nil, nil, err
	}
	held.unreadable = handoffErr != nil
	result.Handoff = handoff(view.Identity().Name, operation, handoffPlan, handoffStates, inputDrift(view, operation), held)
	if result.Contradictions, err = recordContradictions(ctx, store, operation, plan, states, attempts); err != nil {
		return nil, nil, err
	}
	logs, err := store.LogPaths(ctx, operation.ID, plan)
	if err != nil {
		logs = nil
	}
	blocks, err := s.recordedBlockResults(ctx, store, operation, plan, states, s.statusNext(ctx, view, store, operation, plan, states))
	if err != nil {
		return nil, nil, err
	}
	summary, err := s.lifecycleSummary(ctx, view, store, operation, plan, states, blocks, logs)
	if err != nil {
		return nil, nil, err
	}
	if summary.Live, err = liveBlocks(ctx, store, view.Logs().Reference(), operation.ID, plan, states, attempts); err != nil {
		return nil, nil, err
	}
	result.Lifecycle = summary
	result.Warnings, result.LogLocation = attemptWarnings(ctx, store, operation.ID, plan, attempts), store.LogDirectory(operation.ID)
	if err := s.statusOutdatedClients(ctx, store, view.Identity().Name, operation, plan, states, result); err != nil {
		return nil, nil, err
	}
	if result.Secrets.Bindings, err = bindingsHeld(ctx, view, store, operation); err != nil {
		return nil, nil, err
	}
	realized, err := realizations(ctx, store, operation, plan, states)
	if err = s.tolerated(ctx, view, operation, result, err); err != nil {
		return nil, nil, err
	} else if realized == nil {
		realized = unknownRealizations(plan)
	}
	result.Clusters = realizedClusters(result.Clusters, realized)
	result.StorageClusters = realizedStorage(result.StorageClusters, realized)
	result.Shared = realizedServices(result.Shared, realized)
	if slices.ContainsFunc(result.Damaged, func(damage contexts.Damage) bool { return damage.Scope == contexts.OperationRecordDamage }) {
		return result, selected, nil
	}
	if result.NextSteps, err = s.offered(ctx, view, store, operation, plan, states, summary.Next, summary.Restore, result.Contradictions); err != nil {
		return nil, nil, err
	}
	if damaged {
		result.NextSteps = slices.DeleteFunc(result.NextSteps, compilesInput)
	}
	return result, selected, nil
}

func compilesInput(step string) bool {
	return !strings.HasPrefix(step, "bootwright destroy ") && !strings.HasPrefix(step, "bootwright context delete ") && step != setupStep
}

func idleDamageExit(name string, steps []string, updatable bool) (string, []string) {
	update := updateCommand(name)
	offersApply := slices.Contains(steps, contextCommand(name, string(reconciliation.Apply)))
	steps = slices.DeleteFunc(slices.Clone(steps), compilesInput)
	switch {
	case offersApply && updatable:
		return "replace its input with " + update, []string{update}
	case len(steps) != 0 && strings.HasPrefix(steps[0], "bootwright context delete "):
		return "delete it with " + steps[0], steps
	case len(steps) != 0:
		return "run " + steps[0] + ", then replace its input with " + update, steps
	}
	return "replace its input with " + update, []string{update}
}

func (s engine) desiredStatus(ctx context.Context, view View, result *StatusResult) (*api.Catalog, contexts.Damage, bool, error) {
	state, report, err := s.compiler.Compile(ctx, view.Inputs())
	uncompiled, damaged := revisionDamage(ctx, view, err)
	if err != nil && !damaged {
		return nil, contexts.Damage{}, false, err
	}
	if damaged {
		result.Desired.Revision = view.Identity().Revision
	}
	var selected *api.Catalog
	if state != nil && report != nil {
		catalog := state.Effective()
		selected = &catalog
		environment := ""
		if environments := catalog.OfKind(api.Environment); len(environments) == 1 {
			environment = environments[0].Name()
		}
		result.Desired = DesiredSummary{
			Revision: view.Identity().Revision, Environment: environment,
			Files: report.Counts.FilesSeen, Objects: report.Counts.ObjectsDecoded,
		}
		claimed, refused := s.capabilityKinds(), Identities(s.unsupportedRefusals(state, nil))
		result.Clusters = clusterSummaries(catalog, api.ContainerClusterCategory, claimed, refused)
		result.StorageClusters = storageSummaries(catalog, claimed, refused)
		result.Shared = refusedServices(serviceSummaries(catalog, claimed, s.options.EffectBearing), refused)
		result.Secrets = SecretSummary{Declared: len(catalog.OfKind(api.Secret))}
	}
	return selected, uncompiled, damaged, nil
}

func (s engine) lifecycleSummary(ctx context.Context, view View, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates, blocks []BlockResult, logs []string) (*LifecycleSummary, error) {
	next, err := s.decider(nil).nextOver(ctx, view, store, operation, plan, states)
	if err != nil {
		return nil, err
	}
	summary := &LifecycleSummary{
		Operation: operation.ID, Verb: string(operation.Verb), State: string(observedState(operation, plan, states)),
		Next: next, Blocks: blocks, Logs: logs, Live: []LiveBlock{},
		Executable: buildIdentity(operation.Executable), AnotherBuild: s.otherBuild(operation),
	}
	if summary.Logs == nil {
		summary.Logs = []string{}
	}
	if owed, err := finalizationOwed(ctx, view, store, operation); err != nil {
		return nil, err
	} else if owed {
		summary.Finalization = FinalizationOwed
	}
	if trimmed(operation) && !pendingRemains(plan, states) {
		verdict, err := s.decider(nil).restorable(ctx, view, store, operation)
		if err != nil {
			return nil, err
		}
		summary.Restore = &verdict
	}
	if staged(operation) {
		summary.Floor, summary.Clusters, summary.TakenBack = string(operation.Stage.Floor), slices.Clone(operation.Stage.Clusters), slices.Clone(operation.Stage.TakenBack)
	}
	summary.Lineage, err = lineageEntries(ctx, store, operation, plan, states)
	return summary, err
}

func attemptWarnings(ctx context.Context, store OperationStore, operation string, plan reconciliation.Plan, attempts map[string]int) []diagnostics.Diagnostic {
	var warned []diagnostics.Diagnostic
	for _, block := range plan.Blocks {
		if attempts[block.ID] < 1 {
			continue
		}
		record, err := store.Attempt(ctx, operation, block.ID, attempts[block.ID])
		if err != nil {
			continue
		}
		for _, warning := range record.Warnings {
			if reported, ok := adapterWarning(plan, block, warning); ok {
				warned = append(warned, reported)
			}
		}
	}
	return warned
}

// bindingsHeld counts the Secret bindings the current operation's record
// holds. A completed removal whose finalization completed released them, which
// its pristine evidence proves, so the count reads no keyring.
func bindingsHeld(ctx context.Context, view View, store recordReader, operation operationstore.Operation) (int, error) {
	if trimmed(operation) {
		held, err := restoredLineage(ctx, store, operation)
		if err != nil {
			return 0, err
		}
		replaced, err := replacedChain(ctx, store, operation)
		if err != nil {
			return 0, err
		}
		return len(joinBindings(held.bindings(), replaced.bindings()...)), nil
	}
	if operation.Verb == reconciliation.Destroy && operation.State == reconciliation.OperationDone {
		owed, err := finalizationOwed(ctx, view, store, operation)
		if err != nil || !owed {
			return 0, err
		}
	}
	if operation.Verb == reconciliation.Apply && operation.Predecessor != "" {
		held, err := lineageBindings(ctx, store, operation.ID)
		return len(held), err
	}
	return len(operation.Bindings), nil
}

func (s engine) handoffHeld(ctx context.Context, view View, store OperationStore, operation operationstore.Operation, frozen, applied reconciliation.Plan, states reconciliation.BlockStates) (handoffHeld, error) {
	var held handoffHeld
	owed, err := finalizationOwed(ctx, view, store, operation)
	if err != nil {
		return held, err
	}
	if owed {
		held.finish = planCommand(view.Identity().Name, frozen, invocationFlags(frozenFloor(operation), reconciliation.Selection{}, frozenRelaxationFlags(frozen))...)
	}
	if operation.Verb != reconciliation.Apply || operation.State != reconciliation.OperationDone {
		return held, nil
	}
	held.signOns, err = signOnStates(ctx, store, s.capabilities, operation, applied, states)
	return held, err
}

func (s engine) idleStatus(ctx context.Context, view View, store OperationStore, result *StatusResult) error {
	result.Handoff = handoff("", operationstore.Operation{}, reconciliation.Plan{}, nil, "", handoffHeld{})
	var err error
	if result.Contradictions, err = unindexed(ctx, view, store); err != nil {
		return err
	}
	if result.Registration, err = registrationSummary(view, result.Contradictions); err != nil {
		return err
	}
	result.NextSteps = s.idleOffer(ctx, view, store, result.Contradictions)
	if result.Registration != nil && slices.Contains(result.NextSteps, contextCommand(view.Identity().Name, string(reconciliation.Apply))) {
		result.NextSteps = append(result.NextSteps, contextCommand(view.Identity().Name, string(reconciliation.Destroy)))
	}
	return nil
}

func registrationSummary(view View, unindexed []string) (*RegistrationSummary, error) {
	if len(unindexed) != 0 {
		return nil, nil
	}
	pristine, err := impliedEvidence(reconciliation.Destroy, reconciliation.OperationDone, false)
	if err != nil || bytes.Equal(view.Evidence(), pristine) && !holdsReservation(view) {
		return nil, err
	}
	name := view.Identity().Name
	held := 0
	for _, reservation := range view.Controller().State.Reservations {
		if reservation.Context == name {
			held++
		}
	}
	return &RegistrationSummary{State: RegistrationInterrupted, Reservations: held}, nil
}

// idleSteps is what status offers beside no operation. Both verbs refuse what
// no index accounts for and name the deletion the context guard admits, which
// is offered instead: over evidence that guard cannot read, the orphan
// acknowledgement, which cannot list what it abandons. An apply claims this
// host only once its setup completed, so until then setup is the only step;
// otherwise the first plan and apply.
func idleSteps(view View, unindexed []string, room bool) []string {
	switch {
	case len(unindexed) != 0 || !room && setupComplete(view.Controller()):
		command, _ := deletionCommand(view)
		return []string{command}
	case !setupComplete(view.Controller()):
		return []string{"bootwright install"}
	}
	name := view.Identity().Name
	return []string{contextCommand(name, "apply --dry-run"), contextCommand(name, string(reconciliation.Apply))}
}

// offered is each command whose decision would pass over the records status
// read, so status never offers a verb those records refuse. The operation's
// own verb comes first: it resolves, continues or finalizes the operation
// unless a record refuses its continuation, and it replaces a failed removal,
// which reads no such record. An apply owns every block it started, so its
// removal follows however it stopped, unless its records contradict what it
// started: each contradiction status names for it refuses that removal. A
// completed apply admits a removal too, but naming it there reads as an
// instruction to undo what just succeeded, unless a block of it is not done:
// then that removal and the deletion its apply's refusal names are offered. A
// completed removal holding such a block is refused by both verbs, which name
// the deletion the context guard admits, so that deletion alone is offered.
func (s engine) offered(ctx context.Context, view View, store OperationStore, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, next string, restore *RestoreVerdict, contradicted []string) ([]string, error) {
	steps := []string{}
	if operation.State == reconciliation.OperationDone {
		held, err := unfinishedOver(ctx, store, operation, frozen, states)
		if err != nil {
			return nil, err
		}
		unfinished := len(held) != 0
		owed, err := finalizationOwed(ctx, view, store, operation)
		if err != nil {
			return nil, err
		}
		if owed && !unfinished {
			return []string{planCommand(view.Identity().Name, frozen, invocationFlags(frozenFloor(operation), reconciliation.Selection{}, frozenRelaxationFlags(frozen))...)}, nil
		}
		if operation.Verb == reconciliation.Apply && operation.LogFault && inputDrift(view, operation) == "" && !unfinished {
			return []string{contextCommand(view.Identity().Name, string(reconciliation.Apply))}, nil
		}
		if trimmed(operation) && !unfinished {
			if s.setupGates(ctx, view) {
				return []string{setupStep}, nil
			}
			if next == string(reconciliation.Apply) && !s.ledgerRoom(ctx, store, "") {
				return s.ledgerSteps(ctx, view), nil
			}
			if next == string(reconciliation.Apply) && !s.operationRoom(ctx, store) {
				return s.boundSteps(ctx, view, store), nil
			}
			return trimmedSteps(view.Identity().Name, next, restore), nil
		}
		if !unfinished && operation.Verb == reconciliation.Destroy {
			return s.idleOffer(ctx, view, store, nil), nil
		}
		if !unfinished {
			return steps, nil
		}
		if operation.Verb == reconciliation.Apply {
			removal := contextCommand(view.Identity().Name, string(reconciliation.Destroy))
			if s.setupGates(ctx, view) {
				removal = setupStep
			}
			steps = append(steps, removal)
		}
		command, _ := deletionCommand(view)
		return append(steps, command), nil
	}
	refused, err := uncontinuable(ctx, store, operation, frozen)
	if err != nil {
		return nil, err
	}
	if len(refused) == 0 || next == string(reconciliation.Destroy) {
		if operation.Verb == reconciliation.Apply && next != string(reconciliation.Destroy) && !s.ledgerRoom(ctx, store, operation.ID) {
			return s.ledgerSteps(ctx, view), nil
		}
		steps = append(steps, s.continuation(ctx, view, store, operation, frozen, states, next)...)
	} else {
		command, _ := deletionCommand(view)
		steps = append(steps, command)
	}
	if operation.Verb == reconciliation.Apply && len(contradicted) == 0 && s.canTakeBack(ctx, operation, frozen, states) {
		// The removal proves the host's setup before it resolves or registers
		// anything, so setup takes its place while setup gates it.
		removal := contextCommand(view.Identity().Name, string(reconciliation.Destroy))
		if s.setupGates(ctx, view) {
			removal = setupStep
		}
		if !slices.Contains(steps, removal) {
			steps = append(steps, removal)
		}
	}
	if command, _ := deletionCommand(view); operation.Verb == reconciliation.Apply && len(contradicted) != 0 && !slices.Contains(steps, command) {
		steps = append(steps, command)
	}
	return steps, nil
}

func (s Service) ledgerRoom(ctx context.Context, store OperationStore, continued string) bool {
	room, err := store.ApplyInvocationRoom(ctx, continued)
	return room || err != nil
}

func (s Service) operationRoom(ctx context.Context, store OperationStore) bool {
	room, err := store.RoomFor(ctx, reconciliation.Apply)
	return room || err != nil
}

func (s Service) idleOffer(ctx context.Context, view View, store OperationStore, unindexed []string) []string {
	room := s.ledgerRoom(ctx, store, "")
	if len(unindexed) == 0 && room && setupComplete(view.Controller()) && !s.operationRoom(ctx, store) {
		return s.boundSteps(ctx, view, store)
	}
	return idleSteps(view, unindexed, room)
}

func (s Service) boundSteps(ctx context.Context, view View, store OperationStore) []string {
	evidence, readable := reconciliation.ReadEvidence(view.Evidence())
	if readable && removalRoom(ctx, store) {
		removal := contextCommand(view.Identity().Name, string(reconciliation.Destroy))
		if s.setupGates(ctx, view) {
			removal = setupStep
		}
		if evidence != reconciliation.PristineEvidence() {
			return []string{removal}
		}
		if idle, err := store.Idle(ctx); err != nil || len(idle) != 0 {
			return []string{removal}
		}
	}
	command, _ := deletionCommand(view)
	return []string{command}
}

func (s Service) ledgerSteps(ctx context.Context, view View) []string {
	removal := contextCommand(view.Identity().Name, string(reconciliation.Destroy))
	if s.setupGates(ctx, view) {
		removal = setupStep
	}
	command, _ := deletionCommand(view)
	return []string{removal, command}
}

func trimmedSteps(name, next string, restore *RestoreVerdict) []string {
	whole := []string{contextCommand(name, "destroy --dry-run"), contextCommand(name, string(reconciliation.Destroy))}
	if restore != nil && restore.Refused != nil && restore.Refused.Floor != "" {
		floor := stagedFloor{stage: reconciliation.Stage(restore.Refused.Floor)}
		return []string{contextCommand(name, "apply --dry-run"), contextCommand(name, "destroy --dry-run", invocationFlags(floor, reconciliation.Selection{}, nil)...), contextCommand(name, string(reconciliation.Destroy), invocationFlags(floor, reconciliation.Selection{}, nil)...), whole[1]}
	}
	if next != string(reconciliation.Apply) {
		return whole
	}
	return []string{contextCommand(name, "apply --dry-run"), contextCommand(name, string(reconciliation.Apply)), whole[1]}
}

// setupStep is the step status offers in place of every verb the retained
// controller setup refuses. Setup is context-free, so it names no context.
const setupStep = "bootwright install"

// setupGates reports whether the controller setup refuses every transition
// that runs a block or registers: setup has not completed on this host, or
// this build's controller runtime cannot be located, which every effect and
// every registration runs in (approvedRuntime).
func (s Service) setupGates(ctx context.Context, view View) bool {
	if !setupComplete(view.Controller()) {
		return true
	}
	_, err := s.locateRuntime(ctx, false)
	return err != nil
}

// continuation is the command that takes an incomplete operation on. A
// continuation or resolution that still has a block to run re-proves what the
// records hold before it runs one, so status offers it only where that
// re-proof passes over what status reads: the frozen input, other-build blocks,
// the closure, the controller setup, which setup completes in its place, and the
// context's binding. Where it refuses, status offers the exit that refusal
// names and that status may run: the deletion over a removal, while the
// removal that supersedes an apply is offered beside it anyway. Status probes
// no host, so a binding recorded for another host is the continuation's own
// refusal. A finalization runs no block and is held to nothing here. A
// replacement is a fresh removal, which is not held to that re-proof but
// proves the host's setup like every transition that registers, so setup
// takes its place while setup gates it.
func (s engine) continuation(ctx context.Context, view View, store OperationStore, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, next string) []string {
	command := s.statusNext(ctx, view, store, operation, frozen, states)
	if !pendingRemains(frozen, states) {
		return []string{command}
	}
	if next == string(reconciliation.Destroy) {
		if s.setupGates(ctx, view) {
			return []string{setupStep}
		}
		return []string{command}
	}
	if err := s.recordedRefusal(view, operation, s.proveExecution(ctx, view, operation, frozen, states)); err != nil {
		return refusalExit(view, err)
	}
	if s.setupGates(ctx, view) {
		return []string{setupStep}
	}
	if !slices.ContainsFunc(view.Controller().State.Bindings, func(item prerequisites.ControllerBinding) bool {
		return item.Context == view.Identity().Name
	}) {
		return refusalExit(view, engineControllerUnbound.FailWith("this context is not bound to a controller host", s.unboundExit(view, operation, supersedable(operation, frozen, states)), unboundExits(supersedable(operation, frozen, states))))
	}
	located, _, err := s.frozenLocation(ctx, operation.Closure)
	if err != nil {
		return []string{setupStep}
	}
	if err := s.closureRefusal(ctx, view, operation, &located, supersedable(operation, frozen, states)); err != nil {
		return refusalExit(view, err)
	}
	return []string{command}
}

func refusalExit(view View, refusal error) []string {
	var failed *diagnostics.Failure
	if !errors.As(refusal, &failed) {
		return nil
	}
	for _, diagnostic := range failed.Diagnostics {
		if slices.ContainsFunc(diagnostic.Exits, func(exit diagnostics.Exit) bool { return exit.Kind == diagnostics.ExitDeleteContext }) {
			command, _ := deletionCommand(view)
			return []string{command}
		}
	}
	return nil
}

// setupComplete is the controller setup an apply needs before it claims this
// host: a setup subtree holding a receipt and no interrupted setup.
func setupComplete(controller prerequisites.StorageView) bool {
	return controller.Exists && controller.Prepared
}

// setupChecks reports what the stored controller evidence already proves, in
// the controller's readiness vocabulary. It performs no host probe, so a check
// the evidence does not prove ready is not-ready, never guessed either way,
// except the binding the first apply publishes, which is pending while the
// context holds no operation.
func setupChecks(view View, operated bool) []SetupCheck {
	controller := view.Controller()
	binding, bundle := "pending", "not-ready"
	if operated {
		binding = "not-ready"
	}
	if setupComplete(controller) {
		bundle = "ready"
	}
	if controller.Exists && controller.Initialized && slices.ContainsFunc(controller.State.Bindings, func(item prerequisites.ControllerBinding) bool {
		return item.Context == view.Identity().Name
	}) {
		binding = "ready"
	}
	return []SetupCheck{
		{ID: "controller-binding", Status: binding},
		{ID: "execution-bundle", Status: bundle},
	}
}

// clusterSummaries reports the cluster roots of one kind as their declarations
// leave them: unsupported when no capability claims the kind or its capability
// refuses the object, and otherwise pending until a block proves otherwise.
func clusterSummaries(catalog api.Catalog, category api.Category, claimed, refused []string) []ClusterSummary {
	out := []ClusterSummary{}
	for _, object := range catalog.OfCategory(category) {
		out = append(out, ClusterSummary{Name: object.Name(), Kind: string(object.Kind()), Status: declaredStatus(object.Kind(), object, claimed, refused)})
	}
	slices.SortFunc(out, func(x, y ClusterSummary) int { return strings.Compare(x.Name, y.Name) })
	return out
}

// serviceSummaries reports what a managed service's lifecycle would do. A kind
// this executable claims is pending until its block proves otherwise;
// everything else stays unsupported.
func serviceSummaries(catalog api.Catalog, claimed []string, bearing EffectBearing) []ServiceSummary {
	out := []ServiceSummary{}
	if bearing == nil {
		return out
	}
	for _, object := range catalog.Objects() {
		kind := object.Kind()
		effect, bears := bearing(object)
		if !bears || !effect.Shared {
			continue
		}
		status := RealizationUnsupported
		if slices.Contains(claimed, string(kind)) {
			status = RealizationPending
		}
		out = append(out, ServiceSummary{Kind: string(kind), Name: object.Name(), Machine: effect.Machine, Status: status})
	}
	slices.SortFunc(out, func(x, y ServiceSummary) int {
		if order := strings.Compare(x.Kind, y.Kind); order != 0 {
			return order
		}
		return strings.Compare(x.Name, y.Name)
	})
	return out
}

// refusedServices reports each managed service its capability refuses as
// unsupported.
func refusedServices(services []ServiceSummary, refused []string) []ServiceSummary {
	for index, service := range services {
		if slices.Contains(refused, service.Kind+"/"+service.Name) {
			services[index].Status = RealizationUnsupported
		}
	}
	return services
}

type realizationRead struct {
	objects   map[string]RealizationStatus
	abandoned []reconciliation.Block
}

// realizations reports, by API identity, what the current operation proves
// about each object its frozen plan names, whatever its declaration now says.
// An apply reports what its blocks of the object reached. A removal reports an
// object whose removal started by what that removal reached, and one whose
// removal has not started by what the nearest removal it replaces did to it,
// or else by what the apply it removes proved. An object that apply owned and
// the removal no longer names, wholly or in part, was taken back by an earlier
// attempt, so it is pending again. An object of a completed removal whose
// block record does not read done is unknown. An object neither names has no
// entry.
func realizations(ctx context.Context, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) (map[string]RealizationStatus, error) {
	read, err := readRealizations(ctx, store, operation, frozen, states)
	return read.objects, err
}

func readRealizations(ctx context.Context, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) (realizationRead, error) {
	if operation.Verb == reconciliation.Apply {
		var err error
		if frozen, states, err = appliedView(ctx, store, operation, frozen, states); err != nil {
			return realizationRead{}, err
		}
	}
	reached := reachedByObject(frozen, states)
	realized := make(map[string]RealizationStatus, len(reached))
	read := realizationRead{objects: realized}
	if operation.Verb != reconciliation.Destroy {
		for identity, blocks := range reached {
			realized[identity] = appliedStatus(blocks)
		}
		return read, nil
	}
	var applied map[string][]reconciliation.BlockState
	owned := map[string]int{}
	var replaced map[string]RealizationStatus
	if operation.Source != "" {
		removed, source, sourceStates, err := removedApply(ctx, store, operation.Source)
		if err != nil {
			return realizationRead{}, err
		}
		held, err := removalLineage(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
		if err != nil {
			return realizationRead{}, err
		}
		for _, holding := range held.ownership().Holdings() {
			if holding.Life == reconciliation.LifeAbandoned {
				read.abandoned = append(read.abandoned, holding.Block)
			}
		}
		kept := held.kept()
		applied = reachedByObject(source, sourceStates)
		for _, block := range coveredBy(removed, source, sourceStates).Blocks {
			if !kept[block.ID] {
				realized[block.Kind+"/"+block.Object] = RealizationPending
				owned[block.Kind+"/"+block.Object]++
			}
		}
		for identity, blocks := range reachedByObject(keptPlan(source, kept), sourceStates) {
			if owned[identity] == 0 {
				realized[identity] = appliedStatus(blocks)
			}
		}
		replaced = replacedStatuses(held.replacedReach())
	}
	for identity, blocks := range reached {
		realized[identity] = removedStatus(blocks, applied[identity], owned[identity], replaced[identity])
		if operation.State == reconciliation.OperationDone && slices.ContainsFunc(blocks, notDone) {
			realized[identity] = RealizationUnknown
		}
	}
	for _, block := range read.abandoned {
		realized[block.Kind+"/"+block.Object] = RealizationUnknown
	}
	return read, nil
}

func keptPlan(source reconciliation.Plan, kept map[string]bool) reconciliation.Plan {
	held := reconciliation.Plan{Verb: source.Verb}
	for _, block := range source.Blocks {
		if kept[block.ID] {
			held.Blocks = append(held.Blocks, block)
		}
	}
	return held
}

func replacedStatuses(nearestFirst []map[string][]reconciliation.BlockState) map[string]RealizationStatus {
	decided := map[string]RealizationStatus{}
	for _, reached := range nearestFirst {
		for identity, blocks := range reached {
			if _, known := decided[identity]; !known {
				if status, decides := replacedStatus(blocks); decides {
					decided[identity] = status
				}
			}
		}
	}
	return decided
}

// replacedStatus is what a replaced removal's blocks of one object did to it,
// once any of them is no longer pending: an unproved block leaves it unknown,
// a failed one failed, and one proved gone took it back.
func replacedStatus(reached []reconciliation.BlockState) (RealizationStatus, bool) {
	switch {
	case !slices.ContainsFunc(reached, func(state reconciliation.BlockState) bool { return state != reconciliation.BlockPending }):
		return "", false
	case slices.ContainsFunc(reached, unproved):
		return RealizationUnknown, true
	case slices.Contains(reached, reconciliation.BlockFailed):
		return RealizationFailed, true
	case slices.Contains(reached, reconciliation.BlockDone):
		return RealizationPending, true
	}
	return RealizationUnknown, true
}

func notDone(state reconciliation.BlockState) bool { return state != reconciliation.BlockDone }

// reachedByObject is the state each block of a frozen plan reached, grouped by
// the object it realizes. A lost record reads as pending.
func reachedByObject(frozen reconciliation.Plan, states reconciliation.BlockStates) map[string][]reconciliation.BlockState {
	reached := map[string][]reconciliation.BlockState{}
	for _, block := range frozen.Blocks {
		identity := block.Kind + "/" + block.Object
		reached[identity] = append(reached[identity], states.Of(block.ID))
	}
	return reached
}

// appliedStatus is what an apply's blocks of one object prove, reporting the
// block an operator must act on first: an unproved one, then a failed one,
// then one not yet started. Only blocks that are all done prove it realized.
func appliedStatus(reached []reconciliation.BlockState) RealizationStatus {
	switch {
	case slices.ContainsFunc(reached, unproved):
		return RealizationUnknown
	case slices.Contains(reached, reconciliation.BlockFailed):
		return RealizationFailed
	case slices.Contains(reached, reconciliation.BlockPending):
		return RealizationPending
	case slices.ContainsFunc(reached, notDone):
		return RealizationUnknown
	}
	return RealizationDone
}

// removedStatus is what a removal's blocks of one object prove: an unproved or
// failed removal block reads so, and a removal block proved gone took it back.
// Until its removal starts it reads what the nearest removal it replaces did
// to it, then pending when the removed apply owns none of it or the removal
// names fewer of its blocks than that apply owned, and otherwise what the
// removed apply proved about it.
func removedStatus(reached, applied []reconciliation.BlockState, owned int, replaced RealizationStatus) RealizationStatus {
	switch {
	case slices.ContainsFunc(reached, unproved):
		return RealizationUnknown
	case slices.Contains(reached, reconciliation.BlockFailed):
		return RealizationFailed
	case slices.Contains(reached, reconciliation.BlockDone) && slices.ContainsFunc(reached, notDone):
		return RealizationUnknown
	case slices.Contains(reached, reconciliation.BlockDone):
		return RealizationPending
	case replaced != "":
		return replaced
	case len(applied) == 0, len(reached) < owned:
		return RealizationPending
	}
	return appliedStatus(applied)
}

func realizedClusters(clusters []ClusterSummary, realized map[string]RealizationStatus) []ClusterSummary {
	for index, cluster := range clusters {
		if status, named := realized[cluster.Kind+"/"+cluster.Name]; named {
			clusters[index].Status = status
		}
	}
	return clusters
}

func realizedServices(services []ServiceSummary, realized map[string]RealizationStatus) []ServiceSummary {
	for index, service := range services {
		if status, named := realized[service.Kind+"/"+service.Name]; named {
			services[index].Status = status
		}
	}
	return services
}

// buildIdentity names the build an operation recorded, in the spelling the
// version command reports, so it can be read back as a command to run: a
// build stamped with a commit and no version is devel, as that command calls
// it. A record naming neither names no build.
func buildIdentity(executable operationstore.Executable) string {
	return operationstore.BuildIdentity(executable)
}

type UnfinishedOperation struct {
	ID, Verb, State, Build string
}

func ReadUnfinished(ctx context.Context, workspace Workspace, operations OperationStoreFactory, name string) (UnfinishedOperation, bool, error) {
	var found UnfinishedOperation
	var unfinished bool
	err := workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := operations(view.Operations(), view.Logs())
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return err
		}
		operation, err := store.ReadOperation(ctx, index.Current)
		if err != nil || operation.State == reconciliation.OperationDone {
			return err
		}
		frozen, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return err
		}
		states, err := store.BlockStates(ctx, operation.ID, frozen)
		if err != nil {
			return err
		}
		found, unfinished = UnfinishedOperation{ID: operation.ID, Verb: string(operation.Verb), State: string(observedState(operation, frozen, states)), Build: buildIdentity(operation.Executable)}, true
		return nil
	})
	return found, unfinished, err
}

func revisionDamage(ctx context.Context, view View, err error) (contexts.Damage, bool) {
	reported := diagnostics.Of(err)
	if err == nil || ctx.Err() != nil || len(reported) == 0 {
		return contexts.Damage{}, false
	}
	return contexts.Damage{
		Scope: contexts.RevisionDamage, Subject: view.Identity().Revision, Code: reported[0].Code,
		Message: "revision " + view.Identity().Revision + " of context " + view.Identity().Name + " no longer compiles: " + reported[0].Message,
	}, true
}

func updateCommand(name string) string {
	return "bootwright context update --name " + name + " --input-dir <dir>"
}

func recordsDamage(operation string, err error) (contexts.Damage, bool) {
	var failure *diagnostics.Failure
	if !errors.As(err, &failure) {
		return contexts.Damage{}, false
	}
	for _, reported := range failure.Diagnostics {
		if reported.Cause == diagnostics.CauseRecords && reported.Recovery == diagnostics.RecoveryAbandonContext {
			return contexts.Damage{Scope: contexts.OperationRecordDamage, Subject: operation, Code: reported.Code, Message: "the records of operation " + operation + " cannot be read: " + reported.Message, Exit: reported.Remediation}, true
		}
	}
	return contexts.Damage{}, false
}

func (s engine) tolerated(ctx context.Context, view View, operation operationstore.Operation, result *StatusResult, err error) error {
	damage, damaged := recordsDamage(operation.ID, err)
	if !damaged {
		return err
	}
	if source := damagedSource(ctx, s.store(view), operation.ID); source != "" {
		damage.Subject, damage.Message = source, strings.Replace(damage.Message, "the records of operation "+operation.ID, "the records of operation "+source+", the source of operation "+operation.ID+",", 1)
	}
	damage.Exit = strings.ReplaceAll(damage.Exit, "<context>", view.Identity().Name)
	if !slices.Contains(result.Damaged, damage) {
		result.Damaged = append(result.Damaged, damage)
	}
	for i := range result.Damaged {
		if result.Damaged[i].Scope == contexts.RevisionDamage {
			result.Damaged[i].Exit = damage.Exit
		}
	}
	result.NextSteps = []string{}
	if command, readable := deletionCommand(view); readable {
		result.NextSteps = []string{command}
	}
	return nil
}

func damagedSource(ctx context.Context, store OperationStore, id string) string {
	operation, err := store.ReadOperation(ctx, id)
	if err != nil || operation.Source == "" {
		return ""
	}
	if _, err := store.ReadPlan(ctx, id); err != nil {
		return ""
	}
	if _, err := store.ReadOperation(ctx, operation.Source); err != nil {
		return operation.Source
	}
	if _, err := store.ReadPlan(ctx, operation.Source); err != nil {
		return operation.Source
	}
	return ""
}

func unknownRealizations(plan reconciliation.Plan) map[string]RealizationStatus {
	realized := map[string]RealizationStatus{}
	for _, block := range plan.Blocks {
		realized[block.Kind+"/"+block.Object] = RealizationUnknown
	}
	return realized
}
