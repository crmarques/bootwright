package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

type updateGroup struct {
	from    string
	secrets []string
}

func (g updateGroup) key() string { return g.from + "\x00" + strings.Join(g.secrets, "\x00") }

type updateStep struct {
	block reconciliation.Block
	group updateGroup
}

type PlannedUpdate struct {
	Step    string
	Secrets []string
}

func (b updateBasis) steps() []updateStep {
	var steps []updateStep
	for _, holder := range b.holders {
		step := updateStep{block: holder.block, group: updateGroup{from: holder.binding}}
		for _, pair := range b.pending {
			if pair.step == holder.block.ID {
				step.group.secrets = append(step.group.secrets, pair.secret)
			}
		}
		if len(step.group.secrets) != 0 {
			slices.Sort(step.group.secrets)
			steps = append(steps, step)
		}
	}
	slices.SortFunc(steps, func(x, y updateStep) int { return strings.Compare(x.block.ID, y.block.ID) })
	return steps
}

func (b updateBasis) planned() []PlannedUpdate {
	var planned []PlannedUpdate
	for _, step := range b.steps() {
		planned = append(planned, PlannedUpdate{Step: step.block.ID, Secrets: slices.Clone(step.group.secrets)})
	}
	return planned
}

func groupsOf(steps []updateStep) []updateGroup {
	seen := map[string]updateGroup{}
	for _, step := range steps {
		seen[step.group.key()] = step.group
	}
	return slices.SortedFunc(maps.Values(seen), func(x, y updateGroup) int { return strings.Compare(x.key(), y.key()) })
}

func sameSteps(left, right []updateStep) bool {
	return slices.EqualFunc(left, right, func(x, y updateStep) bool {
		return x.block.ID == y.block.ID && x.block.ContentDigest == y.block.ContentDigest && x.group.key() == y.group.key()
	})
}

func (s Service) derivePending(ctx context.Context, name string, store recordReader) (updateBasis, error) {
	basis, err := s.readUpdateBasis(ctx, store)
	if err != nil || basis.current == "" || len(basis.holders) == 0 {
		return basis, err
	}
	pins, err := s.binder.Pins(ctx, custody.PinsRequest{ContextName: name})
	if err != nil {
		return updateBasis{}, err
	}
	basis.pending = pendingOf(basis.holders, pins)
	return basis, nil
}

func (s Service) derivePendingIn(ctx context.Context, tx Transaction, store recordReader) (updateBasis, error) {
	basis, err := s.readUpdateBasis(ctx, store)
	if err != nil || basis.current == "" || len(basis.holders) == 0 {
		return basis, err
	}
	err = tx.Secrets(ctx, func(selected secretstore.Context, area secretstore.Area) error {
		pins, err := s.binder.PinsInArea(ctx, selected, area)
		basis.pending = pendingOf(basis.holders, pins)
		return err
	})
	return basis, err
}

func updatePlanOf(steps []updateStep) (reconciliation.Plan, error) {
	ids := make([]string, 0, len(steps))
	for _, step := range steps {
		ids = append(ids, step.block.ID)
	}
	definitions := make([]reconciliation.BlockDefinition, 0, len(steps))
	for _, step := range steps {
		definition := step.block.BlockDefinition
		definition.Dependencies = slices.DeleteFunc(slices.Clone(definition.Dependencies), func(id string) bool { return !slices.Contains(ids, id) })
		definition.Prerequisites = nil
		definition.Hosts = nil
		definitions = append(definitions, definition)
	}
	return reconciliation.NewPlan(reconciliation.Update, definitions)
}

func admitUpdatePlan(steps []updateStep, plan reconciliation.Plan) error {
	held := reconciliation.Plan{Verb: reconciliation.Apply}
	for _, step := range steps {
		held.Blocks = append(held.Blocks, step.block)
	}
	admission := admitChange(withoutColumns(held), changeOwnership{}, plan, desiredstate.FieldDelta{}, changeUpdate)
	if len(admission.unclaimed) != 0 {
		return engineRequestDefect.Fail("the update plan changes the step "+admission.unclaimed[0].Block+" beyond placing a Secret's new version", "")
	}
	return nil
}

func (s engine) planUpdates(ctx context.Context, name string, skipConfirmation bool) (bool, error) {
	var basis updateBasis
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		var err error
		basis, err = s.derivePending(ctx, name, s.store(view))
		return err
	})
	if err == nil && s.command.expectPlan != "" && (basis.unfinished != "" || len(basis.pending) != 0) {
		return false, reviewMoved(reconciliation.Apply, name, "the context has a pending credential update")
	}
	if err != nil || basis.unfinished != "" || len(basis.pending) == 0 {
		return basis.unfinished != "", err
	}
	if err := basis.unleafed(name); err != nil {
		return false, err
	}
	if !skipConfirmation {
		if err := s.confirmUpdate(ctx, name, basis); err != nil {
			return false, err
		}
	}
	confirmation := "interactive"
	if skipConfirmation || !confirm.Required(s.options.Confirmer).Interactive() {
		confirmation = "unattended"
	}
	s.configureJournal(operationPlan{verb: reconciliation.Apply}, nil, nil, confirmation)
	return true, s.registerUpdate(ctx, name, basis)
}

type preparedRebind interface {
	PrepareRebind(context.Context, custody.RebindRequest) (custody.ScopedRebind, error)
}

func (s engine) registerUpdate(ctx context.Context, name string, planned updateBasis) error {
	binder, ok := s.binder.(preparedRebind)
	if !ok {
		return engineRequestDefect.Fail("the credential store cannot rebind inside the admitted transaction", "")
	}
	held := s.held(ctx, name)
	steps := planned.steps()
	groups := groupsOf(steps)
	prepared := make(map[string]custody.ScopedRebind, len(groups))
	for _, group := range groups {
		issue, err := binder.PrepareRebind(ctx, custody.RebindRequest{ContextName: name, BindingID: group.from, Names: group.secrets})
		if err != nil {
			return err
		}
		prepared[group.key()] = issue
	}
	located, err := s.approvedRuntime(ctx)
	if err != nil {
		return err
	}
	var issued, kept []string
	written, collectable := false, false
	err = s.workspace.MutateLifecycle(ctx, name, func(tx Transaction) error {
		store := s.store(tx)
		basis, err := s.derivePendingIn(ctx, tx, store)
		if err != nil {
			return err
		}
		if basis.current != planned.current || basis.tip != planned.tip || basis.unfinished != "" || !sameSteps(basis.steps(), steps) {
			return engineUpdateMoved.Fail("the context's operation, its updates or a held Secret's current version changed after the apply planned the update of "+planned.describe()+", so nothing was registered", "")
		}
		if err := s.bindUpdateInvocation(tx.Identity()); err != nil {
			return err
		}
		s.admitJournal(ctx, tx, "")
		moved := map[string]string{}
		err = tx.Secrets(ctx, func(selected secretstore.Context, area secretstore.Area) error {
			for _, group := range groups {
				binding, err := prepared[group.key()](ctx, selected, area)
				if err != nil {
					return err
				}
				issued, moved[group.key()] = append(issued, binding.ID), binding.ID
			}
			return nil
		})
		if err != nil {
			return err
		}
		operation, plan, err := s.updateOperation(ctx, tx, store, basis, steps, moved, located)
		if err != nil {
			return err
		}
		written = true
		if err := store.RegisterUpdate(s.invocationContext(ctx), operation, plan); err != nil {
			return err
		}
		_, _ = store.Reclaim(ctx)
		if current, err := store.ReadOperation(ctx, basis.current); err == nil {
			kept, collectable = keptBindings(recordingContext(ctx), store, current)
		}
		return nil
	})
	if err != nil && !written {
		return beside(err, s.releaseBindings(ctx, name, issued))
	}
	if err == nil && collectable {
		s.collect(ctx, name, held, kept)
	}
	return err
}

// keptBindings names the bindings of the ridden lineage and a staged destroy's source.
func keptBindings(ctx context.Context, store recordReader, current operationstore.Operation) ([]string, bool) {
	if !operationstore.UpdatesRide(current) {
		return nil, false
	}
	kept, err := lineageBindings(ctx, store, current.ID)
	if err != nil {
		return nil, false
	}
	if current.Verb == reconciliation.Destroy {
		source, err := lineageBindings(ctx, store, current.Source)
		if err != nil {
			return nil, false
		}
		kept = joinBindings(kept, source...)
	}
	return joinBindings(kept, current.Bindings...), true
}

func (s Service) releaseBindings(ctx context.Context, name string, bindings []string) error {
	for _, binding := range bindings {
		if _, err := s.binder.Release(recordingContext(ctx), custody.BindingRequest{ContextName: name, BindingID: binding}); err != nil {
			return err
		}
	}
	return nil
}

func (s Service) updateOperation(ctx context.Context, tx Transaction, store OperationStore, basis updateBasis, steps []updateStep, moved map[string]string, located approved) (operationstore.Operation, reconciliation.Plan, error) {
	plan, err := updatePlanOf(steps)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	if err := admitUpdatePlan(steps, plan); err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	digest, err := plan.Digest()
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	contracts, err := s.executionContracts(plan)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	record := &registering{}
	if err := record.survey(ctx, store); err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	identity, err := s.allocate(record)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, err
	}
	member := &operationstore.UpdateMember{Over: basis.current, Prior: basis.tip}
	var bindings []string
	for _, step := range steps {
		to := moved[step.group.key()]
		member.Moves = append(member.Moves, operationstore.UpdateMove{Step: step.block.ID, From: step.group.from, To: to, Secrets: slices.Clone(step.group.secrets)})
		bindings = joinBindings(bindings, to)
	}
	slices.Sort(bindings)
	closure := located.closure
	stamp := s.options.Clock.Now().UTC().Truncate(1e9).Format("2006-01-02T15:04:05Z07:00")
	operation := operationstore.Operation{
		Version: operationstore.OperationVersion, ID: identity, Verb: reconciliation.Update,
		Context: tx.Identity().Name, OwnershipID: tx.Identity().OwnershipID, Revision: tx.Identity().Revision,
		PlanDigest: digest, AutomationDigest: s.automation.CatalogDigest(),
		Executable: s.options.Executable, Closure: &closure, Contracts: contracts, Bindings: bindings,
		State: reconciliation.OperationRunning, Update: member, Created: stamp, Updated: stamp,
	}
	return operation, plan, nil
}

func (s Service) refusePendingUpdate(ctx context.Context, tx Transaction, store OperationStore) error {
	name := tx.Identity().Name
	if err := refuseUnfinishedUpdate(ctx, store, name, "no apply"); err != nil {
		return err
	}
	basis, err := s.derivePendingIn(ctx, tx, store)
	if err != nil || len(basis.pending) == 0 {
		return err
	}
	if err := basis.unleafed(name); err != nil {
		return err
	}
	return engineUpdateMoved.Fail("a held Secret's current version changed after the apply planned, so it no longer places "+basis.describe()+" first, and nothing was registered", "")
}

func (s Service) confirmUpdate(ctx context.Context, name string, basis updateBasis) error {
	plan, err := updatePlanOf(basis.steps())
	if err != nil {
		return err
	}
	digest, err := plan.Digest()
	if err != nil {
		return err
	}
	if s.options.Presenter == nil {
		return engineRequestDefect.Fail("lifecycle plan presentation is not configured", "")
	}
	result := planPreview(plan, plan, nil, reconciliation.Selection{}, s.ThrottleCapacity)
	planned, held := map[string][]string{}, []string{}
	for _, update := range basis.planned() {
		planned[update.Step], held = update.Secrets, joinBindings(held, update.Secrets...)
	}
	for index, step := range result.Steps {
		result.Steps[index].Description = "place the current version of " + strings.Join(planned[step.ID], ", ") + " in " + step.Object
		result.Updates = append(result.Updates, PlannedUpdate{Step: step.ID, Secrets: slices.Clone(planned[step.ID])})
	}
	slices.Sort(held)
	result.Context, result.Verb, result.Plan = ContextIdentity{Name: name}, string(reconciliation.Update), digest
	result.Receipt = Receipt{Operation: "none", Verb: string(reconciliation.Update), State: "preview", Next: string(reconciliation.Apply)}
	if err := s.options.Presenter.PresentLifecyclePlan(ctx, result); err != nil {
		return err
	}
	question := confirm.Question{Kind: confirm.UpdateSecrets, Context: name, Objects: held, Plan: &confirm.PlanBinding{Digest: digest, Steps: len(plan.Blocks)}}
	return confirm.Required(s.options.Confirmer).Confirm(ctx, question)
}
