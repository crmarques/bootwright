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
	"github.com/crmarques/bootwright/internal/machine"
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
		err := s.workspace.ReadHistory(ctx, name, request.HistoryCursor, func(identity ContextIdentity, selections contexts.SelectionHistory, area operationstore.Area, journal JournalRead) error {
			history, err := s.history(ctx, identity, selections, area, journal)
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
	for attempt := 0; attempt < 2; attempt++ {
		read, snapshotErr := s.readStatusSnapshot(ctx, name, request)
		if snapshotErr != nil && (!read.indexed || ctx.Err() != nil) {
			return nil, snapshotErr
		}
		if snapshotErr == nil {
			s.nameBindingHealth(ctx, name, read.result, read.frozen)
			if read.desired != nil {
				s.nameReadiness(ctx, name, read.result, *read.desired)
			}
		}
		moved, err := s.statusMoved(ctx, name, read, snapshotErr != nil)
		if snapshotErr != nil && !moved {
			return nil, snapshotErr
		}
		if err != nil {
			return nil, err
		}
		if !moved {
			if status := read.result.Lifecycle; status != nil {
				status.Next = stepToken(name, reconciliation.Verb(status.Verb), read.result.NextSteps, status.Next)
			}
			return read.result, nil
		}
	}
	return nil, statusBasisMoving.Fail("the context's operation records moved twice during status", "")
}

type statusRead struct {
	identity ContextIdentity
	basis    basis
	indexed  bool
	result   *StatusResult
	desired  *api.Catalog
	frozen   frozenReopen
}

func (s engine) readStatusSnapshot(ctx context.Context, name string, request StatusRequest) (statusRead, error) {
	var read statusRead
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		read.identity = view.Identity()
		active, holders, err := view.MutationLease(ctx)
		if err != nil {
			return err
		}
		read.result, read.desired, err = s.status(ctx, view, &read)
		read.basis.evidence = view.Evidence()
		if err != nil {
			return err
		}
		result := read.result
		result.MutationActive, result.Holders = active, holders
		if err := openIntents(ctx, s.store(view), view.Identity().Name, result); err != nil {
			return err
		}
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
		read.frozen, err = frozenReopenOf(ctx, s.store(view), s.capabilities)
		if result.Lifecycle != nil {
			return s.tolerated(ctx, view, operationstore.Operation{ID: result.Lifecycle.Operation}, result, err)
		}
		return err
	})
	return read, err
}

// statusMoved validates the current basis after the keyring and readiness
// reads. When an earlier operation read failed, only a moved index proves
// that the error may have come from reading an operation just compacted away.
func (s Service) statusMoved(ctx context.Context, name string, read statusRead, indexOnly bool) (bool, error) {
	var moved bool
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		if view.Identity() != read.identity {
			moved = true
			return nil
		}
		if !indexOnly && !bytes.Equal(read.basis.evidence, view.Evidence()) {
			moved = true
			return nil
		}
		store := s.store(view)
		index, err := store.Index(ctx)
		moved = err == nil && index.Current != read.basis.operation
		if err != nil || moved || indexOnly {
			return err
		}
		moved, err = s.basisMoved(ctx, store, read.basis)
		if err != nil && ctx.Err() == nil {
			// A second change can retire the operation during the basis read.
			if current, indexErr := store.Index(ctx); indexErr == nil && current.Current != read.basis.operation {
				moved = true
				return nil
			}
		}
		return err
	})
	return moved, err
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

// ObjectOwnership is the verb that froze one API object's blocks and the least
// settled state any of them reached: the one an operator must act on.
type ObjectOwnership struct {
	Verb           string
	State          string
	Life           string
	MixedOwnership bool
}

// Ownership reports what evidence proves about each object the current frozen
// plan names or its removal took back, without a probe or a write. An absent
// entry is not evidence that nothing was realized.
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
		current, err := indexedInventoryMember(ctx, store)
		if err != nil || current.operation.ID == "" {
			return err
		}
		inventory, err := ownedInventory(ctx, store, current)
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

// recordOwnership keeps the least settled state of one object's blocks, so one
// block proved gone never settles an object another block still holds.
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

func (s engine) status(ctx context.Context, view View, read *statusRead) (*StatusResult, *api.Catalog, error) {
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
	declarations := selected
	if damaged {
		declarations = nil
	}
	store := s.store(view)
	result.Capacity = capacity(ctx, view, store)
	index, err := store.Index(ctx)
	if err != nil {
		return nil, nil, err
	}
	read.basis.operation, read.indexed = index.Current, true
	result.SetupChecks = setupChecks(view, index.Current != "")
	if index.Current == "" {
		err := s.idleStatus(ctx, view, store, result)
		result.Machines = machineSummaries(declarations, nil, len(result.Contradictions) != 0)
		if err != nil || !damaged {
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
			", which plans from its frozen plan, or continue it with the build that registered it, " + operationstore.BuildIdentity(operation.Executable)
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
	read.basis = basis{operation: index.Current, state: operation.State, record: operation, blocks: states, attempts: attempts}
	if err := s.statusHandoff(ctx, view, store, operation, plan, states, result); err != nil {
		return nil, nil, err
	}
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
	if len(summary.Live) != 0 {
		result.ReadAt = s.options.Clock.Now()
	}
	result.Warnings, result.LogLocation = attemptWarnings(ctx, store, operation.ID, plan, attempts), store.LogDirectory(operation.ID)
	if err := s.statusOutdatedClients(ctx, store, view.Identity().Name, operation, plan, states, result); err != nil {
		return nil, nil, err
	}
	if result.Secrets.Bindings, err = bindingsHeld(ctx, view, store, operation); err != nil {
		return nil, nil, err
	}
	if err := s.statusInventory(ctx, view, store, operation, plan, states, declarations, result); err != nil {
		return nil, nil, err
	}
	if hasOperationRecordDamage(result) {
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

func (s engine) statusHandoff(ctx context.Context, view View, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates, result *StatusResult) error {
	handoffPlan, handoffStates, handoffErr := appliedView(ctx, store, operation, plan, states)
	if err := s.tolerated(ctx, view, operation, result, handoffErr); err != nil {
		return err
	}
	held, err := s.handoffHeld(ctx, view, store, operation, plan, handoffPlan, handoffStates)
	if err != nil {
		return err
	}
	held.unreadable = handoffErr != nil
	result.Handoff = handoff(view.Identity().Name, operation, handoffPlan, handoffStates, inputDrift(view, operation), held)
	return nil
}

func hasOperationRecordDamage(result *StatusResult) bool {
	return slices.ContainsFunc(result.Damaged, func(damage contexts.Damage) bool {
		return damage.Scope == contexts.OperationRecordDamage
	})
}

func (s engine) statusInventory(ctx context.Context, view View, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates, declarations *api.Catalog, result *StatusResult) error {
	read, err := readInventory(ctx, store, operation, plan, states)
	realized := read.objects
	if err = s.tolerated(ctx, view, operation, result, err); err != nil {
		return err
	} else if realized == nil {
		realized = unknownRealizations(plan)
	}
	result.Clusters = realizedClusters(result.Clusters, realized)
	result.StorageClusters = realizedStorage(result.StorageClusters, realized)
	result.Shared = realizedServices(result.Shared, realized)
	addOwnedStatusRows(result, declarations, read)
	if len(result.Contradictions) == 0 && !hasOperationRecordDamage(result) {
		result.AddonObjects, err = s.addonObjectInventory(ctx, store, read)
		if err = s.tolerated(ctx, view, operation, result, err); err != nil {
			return err
		}
	}
	var progress map[string][]machine.HeldBlock
	var progressErr error
	if read.inventory != nil {
		progress, progressErr = s.machineProgress(read.lineage, read.fold)
		for _, reported := range diagnostics.Of(progressErr) {
			result.Warnings = append(result.Warnings, diagnostics.Diagnostic{
				Severity: "warning", Code: reported.Code, Message: reported.Message, Remediation: reported.Remediation,
			})
		}
	}
	result.Machines = machineSummaries(declarations, progress, read.inventory == nil || progressErr != nil || len(result.Contradictions) != 0)
	return nil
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
		Executable: operationstore.BuildIdentity(operation.Executable), AnotherBuild: s.otherBuild(operation),
	}
	if summary.Logs == nil {
		summary.Logs = []string{}
	}
	pending := pendingRemains(plan, states)
	if !pending {
		if owed, err := finalizationOwed(ctx, view, store, operation); err != nil {
			return nil, err
		} else if owed {
			summary.Finalization = FinalizationOwed
		}
	}
	if trimmed(operation) && !pending {
		verdict, err := s.decider(nil).restorable(ctx, view, store, operation)
		if err != nil {
			return nil, err
		}
		summary.Restore = &verdict
	}
	if staged(operation) {
		summary.Floor, summary.Clusters, summary.TakenBack = string(operation.Stage.Floor), slices.Clone(operation.Stage.Clusters), slices.Clone(operation.Stage.TakenBack)
		summary.Objects = slices.Clone(operation.Stage.Objects)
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

// bindingsHeld counts the current record's Secret bindings, zero once pristine
// evidence proves a completed removal released them; it reads no keyring.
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
	if !pendingRemains(frozen, states) {
		if owed, err := finalizationOwed(ctx, view, store, operation); err != nil {
			return held, err
		} else if owed {
			held.finish = planCommand(view.Identity().Name, frozen, invocationFlags(frozenFloor(operation), reconciliation.Selection{}, frozenRelaxationFlags(frozen))...)
		}
	}
	if operation.Verb != reconciliation.Apply || operation.State != reconciliation.OperationDone {
		return held, nil
	}
	signOns, err := signOnStates(ctx, store, s.capabilities, operation, applied, states)
	held.signOns = signOns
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
	if err != nil || readsAs(view, pristine) && !holdsReservation(view) {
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

// idleSteps is what status offers beside no operation: over unindexed records
// the deletion the context guard admits (the orphan acknowledgement over
// unreadable evidence), before setup only setup, otherwise plan and apply.
func idleSteps(view View, unindexed []string) []string {
	switch {
	case len(unindexed) != 0:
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
		if !unfinished {
			if owed, err := finalizationOwed(ctx, view, store, operation); err != nil {
				return nil, err
			} else if owed {
				return []string{planCommand(view.Identity().Name, frozen, invocationFlags(frozenFloor(operation), reconciliation.Selection{}, frozenRelaxationFlags(frozen))...)}, nil
			}
		}
		if operation.Verb == reconciliation.Apply && operation.LogFault && inputDrift(view, operation) == "" && !unfinished {
			return []string{contextCommand(view.Identity().Name, string(reconciliation.Apply))}, nil
		}
		if trimmed(operation) && !unfinished {
			if s.setupGates(ctx, view) {
				return []string{setupStep}, nil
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

func (s Service) operationRoom(ctx context.Context, store OperationStore) bool {
	room, err := store.RoomFor(ctx, reconciliation.Apply)
	return room || err != nil
}

func (s Service) idleOffer(ctx context.Context, view View, store OperationStore, unindexed []string) []string {
	if len(unindexed) == 0 && setupComplete(view.Controller()) && !s.operationRoom(ctx, store) {
		return s.boundSteps(ctx, view, store)
	}
	return idleSteps(view, unindexed)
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

// setupGates reports whether setup is incomplete or this build's controller
// runtime (approvedRuntime) is missing, which refuses every block and registration.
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

func addOwnedStatusRows(result *StatusResult, selected *api.Catalog, read inventoryRead) {
	for _, object := range read.inventory {
		life := object.HeldLife()
		if life == reconciliation.LifeAbsent {
			continue
		}
		kind := api.Kind(object.Kind)
		declared := false
		if selected != nil {
			_, declared = selected.Find(kind, object.Object)
		}
		result.Owned = append(result.Owned, OwnedObjectSummary{
			Kind: object.Kind, Name: object.Object, Life: life, Declared: declared, DeclarationUnreadable: selected == nil,
		})
		if declared || selected == nil {
			continue
		}
		category, _ := api.CategoryOf(kind)
		cluster := ClusterSummary{
			Kind: object.Kind, Name: object.Object, Status: read.objects[object.Kind+"/"+object.Object], Undeclared: true,
		}
		switch category {
		case api.ContainerClusterCategory:
			result.Clusters = append(result.Clusters, cluster)
		case api.StorageClusterCategory:
			result.StorageClusters = append(result.StorageClusters, cluster)
		}
	}
	byName := func(a, b ClusterSummary) int { return strings.Compare(a.Name, b.Name) }
	slices.SortStableFunc(result.Clusters, byName)
	slices.SortStableFunc(result.StorageClusters, byName)
}

type inventoryRead struct {
	inventory []reconciliation.OwnedObject
	objects   map[string]RealizationStatus
	retained  map[string]bool
	abandoned map[string][]string
	lineage   lineage
	fold      reconciliation.Ownership
}

func readInventory(ctx context.Context, store recordReader, operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates) (inventoryRead, error) {
	held, err := inventoryLineage(ctx, store, lineageMember{operation: operation, plan: plan, states: states})
	if err != nil {
		return inventoryRead{}, err
	}
	fold := held.ownership()
	inventory := fold.Inventory()
	if inventory == nil {
		return inventoryRead{}, engineRecordsDamaged.Fail("the current operation's recorded ownership cannot be folded", "")
	}
	read := inventoryRead{inventory: inventory, objects: make(map[string]RealizationStatus, len(inventory)), lineage: held, fold: fold}
	for _, object := range inventory {
		identity := object.Kind + "/" + object.Object
		read.objects[identity] = inventoryRealization(object, operation)
		if object.Retained {
			if read.retained == nil {
				read.retained = map[string]bool{}
			}
			read.retained[identity] = true
		}
		if len(object.Abandoned) != 0 {
			if read.abandoned == nil {
				read.abandoned = map[string][]string{}
			}
			read.abandoned[identity] = object.Abandoned
		}
	}
	return read, nil
}

func machineSummaries(catalog *api.Catalog, progress map[string][]machine.HeldBlock, unknown bool) []MachineSummary {
	positions := machine.ProgressRows(catalog, progress)
	result := make([]MachineSummary, 0, len(positions))
	for _, position := range positions {
		lifecycle := position.Lifecycle
		if unknown {
			lifecycle = machine.LifecycleUnknown
		}
		result = append(result, MachineSummary{
			Name: position.Name, Site: position.Site, Declared: position.Declared, DeclarationUnreadable: catalog == nil,
			Lifecycle: lifecycle, Blocking: position.Blocking,
		})
	}
	return result
}

func inventoryRealization(object reconciliation.OwnedObject, operation operationstore.Operation) RealizationStatus {
	if len(object.Abandoned) != 0 {
		return RealizationUnknown
	}
	if operation.Verb == reconciliation.Destroy {
		current := object.CurrentRemoval
		if operation.State == reconciliation.OperationDone && (current.Pending || unproved(current.Started) || current.Started == reconciliation.BlockFailed) {
			return RealizationUnknown
		}
		if unproved(current.Started) || current.Started == reconciliation.BlockDone && current.Pending {
			return RealizationUnknown
		}
		if current.Started == reconciliation.BlockFailed {
			return RealizationFailed
		}
		if current.Pending {
			switch object.PreviousRemoval {
			case reconciliation.BlockRunning, reconciliation.BlockUnknown:
				return RealizationUnknown
			case reconciliation.BlockFailed:
				return RealizationFailed
			case reconciliation.BlockDone:
				return retainedOrPending(object.Retained)
			}
		}
	}
	if object.State == reconciliation.BlockFailed {
		return RealizationFailed
	}
	if unproved(object.State) {
		return RealizationUnknown
	}
	switch object.Life {
	case reconciliation.LifeUnproved, reconciliation.LifeRealizing, reconciliation.LifeRemoving, reconciliation.LifeAbandoned:
		return RealizationUnknown
	case reconciliation.LifePartial, reconciliation.LifeInconclusive, reconciliation.LifeNoEffect:
		return RealizationFailed
	case reconciliation.LifeRealized:
		return RealizationDone
	}
	return retainedOrPending(object.Retained)
}

func retainedOrPending(retained bool) RealizationStatus {
	if retained {
		return RealizationRetained
	}
	return RealizationPending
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
		if err != nil {
			if build := operationstore.RegisteringIdentity(operationstore.RegisteringBuildHint(err)); build != "" {
				found = UnfinishedOperation{ID: index.Current, Verb: "unknown", State: "unreadable", Build: build}
			}
			return err
		}
		if operation.State == reconciliation.OperationDone {
			return nil
		}
		found = UnfinishedOperation{ID: operation.ID, Verb: string(operation.Verb), State: "unreadable",
			Build: operationstore.RegisteringIdentity(operation.Executable)}
		frozen, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return err
		}
		states, err := store.BlockStates(ctx, operation.ID, frozen)
		if err != nil {
			return err
		}
		found.State, unfinished = string(observedState(operation, frozen, states)), true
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

func openIntents(ctx context.Context, store OperationStore, name string, result *StatusResult) error {
	recorded, err := store.ReadPowerIntents(ctx)
	if err != nil {
		return err
	}
	for _, intent := range recorded.Intents {
		result.PowerIntents = append(result.PowerIntents, PowerIntentSummary{Machine: intent.Machine, Operation: intent.Operation, Step: intent.Step, Found: intent.Found})
		if stop := contextCommand(name, "machine stop", "--name", intent.Machine); !slices.Contains(result.NextSteps, stop) {
			result.NextSteps = append(result.NextSteps, stop)
		}
	}
	return nil
}
