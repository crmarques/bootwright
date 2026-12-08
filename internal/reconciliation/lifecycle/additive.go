package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type additiveAdmission struct {
	preparedBinding *capabilityBinding
	plan            reconciliation.Plan
	merged          reconciliation.Plan
	secrets         []string
	machineKeys     []machineHostPin
	controller      string
	external        []string
	warnings        []diagnostics.Diagnostic
	presents        presenting
}

func onlyAdds(delta desiredstate.FieldDelta) bool {
	if delta.Overflow {
		return false
	}
	for _, object := range delta.Objects {
		switch object.Action {
		case desiredstate.DeltaAdd:
		case desiredstate.DeltaReplace:
			if len(object.Fields) == 0 || slices.ContainsFunc(object.Fields, func(field desiredstate.FieldChange) bool { return field.Action != desiredstate.DeltaAdd }) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (d decider) additionClaims(fresh reconciliation.Plan, delta reconciliation.Delta) []AddedObject {
	var claimed []AddedObject
	for _, change := range delta {
		claimed = append(claimed, d.answered(fresh, change)...)
	}
	return claimed
}

func (d decider) answered(fresh reconciliation.Plan, change reconciliation.BlockChange) []AddedObject {
	block, found := fresh.Block(change.Block)
	if change.Change != reconciliation.Added || !found {
		return nil
	}
	capability, resolved := d.capabilities.Resolve(block.Kind, block.Implementation)
	answerer, answers := capability.(AdditionAnswerer)
	if !resolved || !answers {
		return nil
	}
	answer := answerer.Addition(block)
	if answer.Never {
		return nil
	}
	return answer.Objects
}

type notAnAddition struct{ error }

func (r notAnAddition) Unwrap() error { return r.error }

func refusal(err error) error {
	if err == nil {
		return nil
	}
	return notAnAddition{err}
}

func verdict(err error) error {
	if len(diagnostics.Of(err)) == 0 {
		return err
	}
	return refusal(err)
}

func isRefusal(err error) bool {
	var refused notAnAddition
	return errors.As(err, &refused)
}

func (d decider) additive(ctx context.Context, view View, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, proveCustody bool) (*additiveAdmission, error) {
	admission, err := d.addition(ctx, view, store, operation, frozen, states, proveCustody)
	var refused notAnAddition
	if errors.As(err, &refused) {
		return admission, refused.error
	}
	return admission, err
}

func (d decider) addition(ctx context.Context, view View, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, proveCustody bool) (*additiveAdmission, error) {
	if frozen.Preparation != nil || d.preparation != nil {
		return d.preparationAddition(ctx, view, store, operation, frozen, states, proveCustody)
	}
	if operation.Verb != reconciliation.Apply || operation.State != reconciliation.OperationDone || inputDrift(view, operation) == "" {
		return nil, nil
	}
	before, after, ok := d.compiledBoth(ctx, view, operation)
	if !ok {
		return nil, nil
	}
	fields := desiredstate.Delta(before.Effective(), after.Effective())
	if len(fields.Objects) == 0 {
		return nil, nil
	}
	if !onlyAdds(fields) {
		return nil, nil
	}
	judged, err := d.judgeAddition(ctx, view, store, operation, frozen, states, after, fields)
	if err != nil {
		return nil, err
	}
	chain, held, fresh, planned, delta, change := judged.chain, judged.held, judged.fresh, judged.planned, judged.delta, judged.change
	if change.field != "" {
		return nil, nil
	}
	if len(change.unclaimed) != 0 {
		return nil, refusal(applyNotAnAddition.Fail(
			"this executable would freeze the block "+change.unclaimed[0].Block+" differently from the plan this apply froze, so the input is no addition to it",
			d.changeRemedy(view)+"; "+contextCommand(view.Identity().Name, "diff")+" shows each change"))
	}
	if delta.Count(reconciliation.Added) == 0 {
		return nil, nil
	}
	if err := d.refuseNewReservations(ctx, view, before, planned, judged.pendable); err != nil {
		return nil, err
	}
	admission, err := d.admission(ctx, view, chain, held, fresh)
	if err != nil {
		return nil, err
	}
	admission.controller, admission.external, admission.warnings = planned.controller, planned.external, change.warnings()
	admission.machineKeys = planned.machineKeys
	if err := d.refuseUnnamedSecrets(view, chain, admission, addedSecrets(fields)); err != nil {
		return nil, err
	}
	if !proveCustody {
		return admission, nil
	}
	if err := d.proofs.custodyProved(ctx, view, chain, admission.plan); err != nil {
		return nil, err
	}
	return admission, nil
}

type judgedAddition struct {
	chain    lineage
	held     reconciliation.Plan
	fresh    reconciliation.Plan
	planned  capabilityBinding
	pendable []string
	delta    reconciliation.Delta
	claimed  []AddedObject
	change   changeAdmission
}

func (d decider) judgeAddition(ctx context.Context, view View, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, after *compilation.State, fields desiredstate.FieldDelta) (judgedAddition, error) {
	unfinished, err := unfinishedOver(ctx, store, operation, frozen, states)
	if err != nil {
		return judgedAddition{}, err
	}
	if len(unfinished) != 0 {
		return judgedAddition{}, refusal(applyRecordsMissing.Fail(
			"the completed apply "+operation.ID+" records no block completion for these blocks, so nothing proves it applied before it adds to it: "+strings.Join(unfinished, ", "),
			unfinishedApplyExits(view)))
	}
	if err := d.planner.refuseUnsupported(after, d.preparation); err != nil {
		return judgedAddition{}, refusal(err)
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
	if err != nil {
		return judgedAddition{}, err
	}
	pendable, err := d.planner.pendable(ctx, view, after, d.selection, false, chain.definitions())
	if err != nil {
		return judgedAddition{}, verdict(err)
	}
	fresh, planned, err := d.planner.planFrom(ctx, view, after, d.preparation, pendable)
	if err != nil {
		return judgedAddition{}, verdict(err)
	}
	held, err := chain.plan()
	if err != nil {
		return judgedAddition{}, err
	}
	delta := reconciliation.Compare(held, fresh)
	claimed := append(d.additionClaims(fresh, delta), secretsClaimed(addedSecrets(fields))...)
	change := admitChange(held, changeOwnership{states: chain.states(), claimed: claimed}, fresh, fields, changeAdditive)
	return judgedAddition{chain: chain, held: held, fresh: fresh, planned: planned, pendable: pendable, delta: delta, claimed: claimed, change: change}, nil
}

func (d decider) narrowing(ctx context.Context, view View, read facts) error {
	operation := read.operation
	if read.frozen.Preparation != nil || d.preparation != nil || operation.Verb != reconciliation.Apply || operation.State != reconciliation.OperationDone {
		return nil
	}
	before, after, ok := d.compiledBoth(ctx, view, operation)
	if !ok {
		return nil
	}
	fields := desiredstate.Delta(before.Effective(), after.Effective())
	if len(fields.Objects) == 0 {
		return nil
	}
	judged, err := d.judgeAddition(ctx, view, d.store(view), operation, read.frozen, read.states, after, fields)
	if err != nil {
		return nil
	}
	narrowed := narrowEdit(fields, d.narrowingClaims(judged, fields))
	if !narrowed.admits(judged.change) || d.keptOverEdit(judged, narrowed) {
		return nil
	}
	name := view.Identity().Name
	exit := diagnostics.Exit{Kind: diagnostics.ExitChangeInput, Args: narrowed.edits}
	return applyInputChanged.FailWith(changedInputMessage+": "+describeChanges(objectChanges(fields), fields.Overflow),
		"narrow the edit to its claimed additions: "+renderExit(name, exit)+", keeping "+strings.Join(narrowed.kept, ", ")+" added, then run "+contextCommand(name, string(reconciliation.Apply))+
			"; or "+d.changeRemedy(view)+"; "+contextCommand(name, "diff")+" shows each change",
		[]diagnostics.Exit{exit, {Kind: diagnostics.ExitDestroy}})
}

func (d decider) narrowingClaims(judged judgedAddition, fields desiredstate.FieldDelta) []AddedObject {
	claims := slices.DeleteFunc(d.additionClaims(judged.fresh, judged.delta), func(claim AddedObject) bool { return claim.Paths != nil })
	var owned []reconciliation.Block
	for _, held := range judged.chain.owned() {
		owned = append(owned, held.Block)
	}
	var added []reconciliation.Block
	for _, change := range judged.delta {
		if block, found := judged.fresh.Block(change.Block); found && change.Change == reconciliation.Added {
			added = append(added, block)
		}
	}
	held, heldNamed := d.referencedSecrets(owned)
	named, addedNamed := d.referencedSecrets(added)
	if !heldNamed || !addedNamed {
		return claims
	}
	for _, secret := range addedSecrets(fields) {
		if slices.Contains(named, secret) && !slices.Contains(held, secret) {
			claims = append(claims, secretsClaimed([]string{secret})...)
		}
	}
	return claims
}

func (d decider) referencedSecrets(blocks []reconciliation.Block) ([]string, bool) {
	var named []string
	for _, block := range blocks {
		capability, found := d.capabilities.Resolve(block.Kind, block.Implementation)
		referencer, names := capability.(SecretReferencer)
		if !found || !names {
			return nil, false
		}
		references, err := referencer.SecretReferences(block)
		if err != nil {
			return nil, false
		}
		named = append(named, references...)
	}
	return named, true
}

func (d decider) keptOverEdit(judged judgedAddition, narrowed narrowedEdit) bool {
	for _, kept := range narrowed.kept {
		if identity, _, _ := strings.Cut(kept, " "); slices.Contains(narrowed.touched, identity) {
			return true
		}
	}
	edited := func(id string) bool {
		block, found := judged.fresh.Block(id)
		return !found || slices.Contains(narrowed.touched, block.Kind+"/"+block.Object) ||
			slices.ContainsFunc(judged.change.unclaimed, func(change reconciliation.BlockChange) bool { return change.Block == id })
	}
	for _, change := range judged.delta {
		claims := d.answered(judged.fresh, change)
		if !slices.ContainsFunc(claims, func(claim AddedObject) bool { return slices.Contains(narrowed.kept, claim.Kind+"/"+claim.Name) }) {
			continue
		}
		if block, _ := judged.fresh.Block(change.Block); slices.ContainsFunc(block.Dependencies, edited) {
			return true
		}
	}
	return false
}

func (d decider) refuseNewReservations(ctx context.Context, view View, before *compilation.State, after capabilityBinding, pendable []string) error {
	_, held, err := d.planner.planFrom(ctx, view, before, d.preparation, pendable)
	if err != nil {
		return verdict(err)
	}
	unheld := func(reservation infrastructureservices.HostReservation) bool {
		return !slices.ContainsFunc(held.reservations, func(other infrastructureservices.HostReservation) bool { return reflect.DeepEqual(reservation, other) })
	}
	unkeyed := func(claim hostKeyedClaim) bool {
		return !slices.ContainsFunc(held.hostKeyed, func(other hostKeyedClaim) bool { return reflect.DeepEqual(claim, other) })
	}
	if slices.ContainsFunc(after.reservations, unheld) || slices.ContainsFunc(after.hostKeyed, unkeyed) {
		return refusal(applyNotAnAddition.Fail("the added blocks need a host reservation or an SSH reservation, which an additive apply never takes", d.changeRemedy(view)))
	}
	return nil
}

func (d decider) refuseUnnamedSecrets(view View, chain lineage, admission *additiveAdmission, added []string) error {
	if len(added) == 0 {
		return nil
	}
	var held []string
	for _, owned := range chain.owned() {
		block := owned.Block
		capability, found := d.capabilities.Resolve(block.Kind, block.Implementation)
		referencer, names := capability.(SecretReferencer)
		if !found || !names {
			return refusal(applyNotAnAddition.Fail("the block "+block.ID+" cannot name the Secrets it references, so no Secret is added beside it", d.changeRemedy(view)))
		}
		references, err := referencer.SecretReferences(block)
		if err != nil {
			return err
		}
		held = append(held, references...)
	}
	for _, name := range added {
		if !slices.Contains(admission.secrets, name) || slices.Contains(held, name) {
			return refusal(applyNotAnAddition.Fail("the Secret "+name+" is added, and no added block names it for the first time, so the input is no addition to the completed apply", d.changeRemedy(view)))
		}
	}
	return nil
}

func (d decider) compiledBoth(ctx context.Context, view View, operation operationstore.Operation) (before, after *compilation.State, ok bool) {
	sources, err := view.Revision(ctx, operation.Revision)
	if err != nil {
		return nil, nil, false
	}
	if before, err = d.sources.compileSources(ctx, sources); err != nil {
		return nil, nil, false
	}
	if after, err = d.sources.compile(ctx, view); err != nil {
		return nil, nil, false
	}
	return before, after, true
}

func (d decider) admission(ctx context.Context, view View, chain lineage, held, fresh reconciliation.Plan) (*additiveAdmission, error) {
	added, err := reconciliation.AdditiveOver(fresh, chain.members()...)
	if err != nil {
		return nil, unremovable(chain.head().operation, err)
	}
	if err := d.planner.refuseUnremovable(added); err != nil {
		return nil, err
	}
	var references []string
	for _, block := range added.Blocks {
		named, err := d.admitted(ctx, held, block, view)
		if err != nil {
			return nil, err
		}
		references = joinBindings(references, named...)
	}
	slices.Sort(references)
	merged, err := chain.merged(added)
	if err != nil {
		return nil, unremovable(chain.head().operation, err)
	}
	if added, merged, err = (Service{capabilities: d.capabilities}).mergedColumns(chain, added, merged); err != nil {
		return nil, err
	}
	if err := d.planner.refuseUnfitRemoval(ctx, merged); err != nil {
		return nil, err
	}
	return &additiveAdmission{plan: added, merged: merged, secrets: references, presents: chain.presenting()}, nil
}

func (d decider) admitted(ctx context.Context, held reconciliation.Plan, block reconciliation.Block, view View) ([]string, error) {
	remedy := d.changeRemedy(view)
	refuse := func(why string) error {
		return refusal(applyNotAnAddition.Fail("the block "+block.ID+" cannot be added to the completed apply: "+why, remedy))
	}
	capability, found := d.capabilities.Resolve(block.Kind, block.Implementation)
	if !found {
		return nil, refuse("this executable offers no implementation for it")
	}
	admitter, admits := capability.(DeltaAdmitter)
	if !admits {
		return nil, refuse("its capability admits no addition to a completed apply")
	}
	if scoped, scopes := capability.(ApplyOnlyMaterial); !scopes || !scoped.ReadsMaterialOnlyInApply(block) {
		return nil, refuse("its capability may read bound Secrets outside its own apply attempts")
	}
	referencer, names := capability.(SecretReferencer)
	if !names {
		return nil, refuse("its capability cannot name the Secrets it binds")
	}
	if err := admitter.AdmitAdded(held, block); err != nil {
		return nil, verdict(err)
	}
	return referencer.SecretReferences(block)
}

func (s engine) custodyProved(ctx context.Context, view View, chain lineage, added reconciliation.Plan) error {
	if err := s.proveLineageContracts(chain); err != nil {
		return refusal(err)
	}
	for _, block := range added.Blocks {
		references, err := s.producedReferences(block)
		if err != nil {
			return verdict(err)
		}
		if len(references) == 0 {
			continue
		}
		lend, release, err := s.producedLender(block, chain.definitions(), nil, s.producedInContext(view.Identity().Name))
		if err != nil {
			return refusal(applyNotAnAddition.Fail("the block "+block.ID+" cannot be added: "+firstMessage(err), s.changeRemedy(view)))
		}
		for _, reference := range references {
			material, err := lend(ctx, reference)
			material.Clear()
			if err != nil {
				release()
				return refusal(applyNotAnAddition.Fail("the block "+block.ID+" cannot be added: "+firstMessage(err), s.changeRemedy(view)))
			}
		}
		release()
	}
	return nil
}

func (s engine) changeRemedy(view View) string {
	name := view.Identity().Name
	return "take back what it owns with " + contextCommand(name, string(reconciliation.Destroy)) + ", then run " + s.preparationRetry(name, contextCommand(name, string(reconciliation.Apply)))
}

func (d decider) additiveTransition(view View, operation operationstore.Operation, admission *additiveAdmission, selection reconciliation.Selection) (operationPlan, error) {
	name := view.Identity().Name
	selection, err := bindSelection(name, admission.plan, selection)
	if err != nil {
		return operationPlan{}, err
	}
	if err := refuseStageBoundary(name, admission.plan, admission.plan, nil, selection); err != nil {
		return operationPlan{}, err
	}
	binding := capabilityBinding{controller: admission.controller, secrets: admission.secrets, external: admission.external, machineKeys: admission.machineKeys}
	if admission.preparedBinding != nil {
		binding = *admission.preparedBinding
	}
	binding.warnings = append(slices.Clone(binding.warnings), admission.warnings...)
	return operationPlan{
		fresh: true, verb: reconciliation.Apply, plan: admission.plan, selection: selection,
		reserveAddition: admission.preparedBinding != nil,
		predecessor:     operation.ID, lineagePlan: admission.merged,
		presents: admission.presents,
		binding:  binding,
		basis:    basis{revision: view.Identity().Revision, input: inputDigest(view)},
	}, nil
}

func (s Service) prerequisitesRefusal(ctx context.Context, view View, operation operationstore.Operation) error {
	if operation.Verb != reconciliation.Apply || operation.Predecessor == "" {
		return nil
	}
	store := s.store(view)
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return err
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: plan})
	if err != nil {
		return err
	}
	if err := s.proveLineageContracts(chain); err != nil {
		return err
	}
	owned := chain.owners()
	for _, block := range plan.Blocks {
		for _, id := range block.Prerequisites {
			owner, _, held := owned.of(id)
			if !held {
				return applyPrerequisiteLost.Fail("no apply of the lineage of "+operation.ID+" holds the prerequisite "+id, "")
			}
			if state := owner.states.Of(id); state != reconciliation.BlockDone {
				return applyPrerequisiteLost.Fail(
					"the prerequisite "+id+" of "+block.ID+", held by the apply "+owner.operation.ID+", no longer reads done: it reads "+string(state),
					"take back what the lineage owns with "+contextCommand(view.Identity().Name, string(reconciliation.Destroy)))
			}
		}
	}
	return nil
}

type candidateView struct {
	View
	inputs desiredstate.Sources
}

func (v candidateView) Inputs() desiredstate.Sources { return v.inputs }

func (v candidateView) Identity() ContextIdentity {
	identity := v.View.Identity()
	identity.Revision = ""
	return identity
}

func (s Service) AddsTo(ctx context.Context, name string, candidate desiredstate.Sources) (string, error) {
	return s.serving(command{}).addsTo(ctx, name, candidate)
}

func (s engine) addsTo(ctx context.Context, name string, candidate desiredstate.Sources) (string, error) {
	if err := s.available(ctx); err != nil {
		return "", err
	}
	var adds string
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return err
		}
		operation, err := store.ReadOperation(ctx, index.Current)
		if err != nil || operation.Verb != reconciliation.Apply || operation.State != reconciliation.OperationDone {
			return err
		}
		frozen, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return err
		}
		states, _, err := blockRecords(ctx, store, operation.ID, frozen)
		if err != nil {
			return err
		}
		if added, _ := s.decider(nil).additive(ctx, candidateView{View: view, inputs: candidate}, store, operation, frozen, states, false); added != nil {
			adds = operation.ID
		}
		return nil
	})
	return adds, err
}
