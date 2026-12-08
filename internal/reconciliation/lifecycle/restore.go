package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func restoredLineage(ctx context.Context, store recordReader, removal operationstore.Operation) (lineage, error) {
	held, err := statedLineage(ctx, store, removal.Source)
	if err != nil {
		return nil, err
	}
	if len(held) >= operationstore.MaxOperations {
		return nil, engineRecordsDamaged.Fail("the restoring lineage exceeds the operations a context retains", "")
	}
	if slices.ContainsFunc(held, func(member lineageMember) bool { return member.operation.ID == removal.ID }) {
		return nil, engineRecordsDamaged.Fail("the restoring lineage names its removal in a cycle", "")
	}
	restored, err := operationstore.ReadRestored(ctx, store, removal.ID, removal.Source)
	if err != nil {
		return nil, err
	}
	return append(held, readLineageMember(restored)), nil
}

type restorePlan struct {
	removal     string
	preparation *reconciliation.PreparationScope
	head        operationstore.Operation
	chain       lineage
	live        reconciliation.Plan
	fresh       reconciliation.Plan
	judged      reconciliation.Plan
	binding     capabilityBinding
	unplanned   error
	fields      desiredstate.FieldDelta
}

func (d decider) planRestore(ctx context.Context, view View, store recordReader, removal operationstore.Operation) (restorePlan, error) {
	head, err := store.ReadOperation(ctx, removal.Source)
	if err != nil {
		return restorePlan{}, err
	}
	if head.Verb != reconciliation.Apply {
		return restorePlan{}, notAnApply()
	}
	chain, err := restoredLineage(ctx, store, removal)
	if err != nil {
		return restorePlan{}, err
	}
	live, err := chain.ownedPlan()
	if err != nil {
		return restorePlan{}, unremovable(head, err)
	}
	planned := restorePlan{removal: removal.ID, head: head, chain: chain, live: live, preparation: d.preparation}
	scope, err := d.restorePreparation(ctx, view)
	var state *compilation.State
	if err == nil {
		state, err = d.sources.compile(ctx, view)
	}
	if err == nil {
		err = d.planner.refuseUnsupported(state, scope)
	}
	var pendable []string
	if err == nil {
		pendable, err = d.planner.pendable(ctx, view, state, d.selection, false, chain.definitions())
	}
	if err == nil {
		planned.fresh, planned.binding, err = d.planner.planFrom(ctx, view, state, scope, pendable)
	}
	planned.judged = planned.fresh
	if err == nil {
		planned.fields, err = d.restoredFields(ctx, view, head, state)
	}
	if err == nil && scope != nil {
		taken := func(ctx context.Context, store recordReader, _ lineageMember) ([]lineageMember, error) {
			return sourceLineage(ctx, store, removal.Source)
		}
		planned.judged, _, err = d.planner.planFromEvidence(ctx, view, state, nil, taken, pendable)
	}
	planned.unplanned = err
	return planned, nil
}

func (d decider) restoredFields(ctx context.Context, view View, head operationstore.Operation, after *compilation.State) (desiredstate.FieldDelta, error) {
	if inputDigest(view) == head.InputDigest {
		return desiredstate.FieldDelta{}, nil
	}
	unreadable := func(reason string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return engineInputMoved.Fail("the restoring apply cannot compare input revision "+head.Revision+
			" of apply "+head.ID+": "+reason,
			"preview taking back the whole context with "+
				contextCommand(view.Identity().Name, "destroy --dry-run"))
	}
	sources, err := view.Revision(ctx, head.Revision)
	if err != nil {
		return desiredstate.FieldDelta{}, unreadable(firstMessage(err))
	}
	if digestOf(sources) != head.InputDigest {
		return desiredstate.FieldDelta{}, unreadable("its bytes do not match the recorded input digest")
	}
	before, err := d.sources.compileSources(ctx, sources)
	if err != nil {
		return desiredstate.FieldDelta{}, unreadable(firstMessage(err))
	}
	return desiredstate.Delta(before.Effective(), after.Effective()), nil
}

func (planned restorePlan) change(restorable []string) changeAdmission {
	return admitChange(planned.live, changeOwnership{states: planned.chain.states(), restorable: restorable}, planned.judged, desiredstate.FieldDelta{}, changeRestoring)
}

func (planned restorePlan) uncarried() (bool, error) {
	if planned.fields.Empty() {
		return false, nil
	}
	full, err := planned.chain.applies().plan()
	if err != nil {
		return false, err
	}
	dropped := false
	for _, change := range reconciliation.Compare(full, planned.judged) {
		if _, kept := planned.live.Block(change.Block); kept {
			continue
		}
		switch {
		case change.Change == reconciliation.Added || change.Change == reconciliation.Changed && change.Request:
			return false, nil
		case change.Change == reconciliation.Removed:
			dropped = true
		}
	}
	carried := dropped && !planned.fields.Overflow && !slices.ContainsFunc(planned.fields.Objects, func(object desiredstate.ObjectDelta) bool { return object.Action != desiredstate.DeltaRemove })
	return !carried, nil
}

func (d decider) restorePreparation(ctx context.Context, view View) (*reconciliation.PreparationScope, error) {
	if d.preparation != nil || len(d.preparations) == 0 {
		return d.preparation, nil
	}
	scope, _, err := d.planner.automaticScope(ctx, view, d.selection)
	if err != nil || scope == nil {
		return nil, err
	}
	return d.planner.admitPreparation(*scope)
}

func (d decider) restorable(ctx context.Context, view View, store recordReader, removal operationstore.Operation) (RestoreVerdict, error) {
	planned, err := d.planRestore(ctx, view, store, removal)
	if err != nil {
		return RestoreVerdict{}, err
	}
	kept, refused := d.admitRestore(view.Identity().Name, removal, planned)
	if refused == nil {
		return RestoreVerdict{Admitted: true}, nil
	}
	reported := diagnostics.Of(refused)
	if kept.Unchecked != "" && (len(reported) == 0 || reported[0].Code != applySettleReadsKeptOutput.Code) {
		return RestoreVerdict{Unchecked: kept.Unchecked}, nil
	}
	first := reported[0]
	return RestoreVerdict{Refused: &RestoreRefusal{Code: first.Code, Message: first.Message, Remedy: first.Remediation, Floor: kept.Floor}}, nil
}

type RestoreVerdict struct {
	Admitted  bool
	Refused   *RestoreRefusal
	Unchecked string
}

type RestoreRefusal struct {
	Code    string
	Message string
	Remedy  string
	Floor   string
}

func (d decider) admitRestore(name string, removal operationstore.Operation, planned restorePlan) (KeptChange, error) {
	if planned.unplanned != nil {
		return KeptChange{Removal: removal.ID, Unchecked: firstMessage(planned.unplanned)}, planned.unplanned
	}
	restorable := append(slices.Clone(removal.Stage.TakenBack), planned.chain.unstarted()...)
	change := planned.change(restorable)
	changed := slices.DeleteFunc(slices.Clone(change.unclaimed), func(change reconciliation.BlockChange) bool { return change.Change == reconciliation.Added })
	if len(changed) != 0 {
		remedy, floor := d.planner.keptChanges(name, planned.live, changed)
		why := "would freeze it differently"
		switch {
		case changed[0].Change == reconciliation.Removed:
			why = "plans it no more"
		case !changed[0].Request:
			why = "would order it differently"
		}
		kept := KeptChange{Removal: removal.ID, Remedy: remedy, Floor: string(floor)}
		for _, change := range changed {
			kept.Steps = append(kept.Steps, change.Block)
		}
		return kept, applyKeptBlockChanged.Fail("the staged destroy "+removal.ID+" kept the step "+changed[0].Block+", and this executable "+why+" from the selected input", remedy)
	}
	var added, unknown []string
	for _, block := range slices.Concat(planned.judged.Blocks, planned.fresh.Blocks) {
		if _, held := planned.live.Block(block.ID); held || slices.Contains(added, block.ID) {
			continue
		}
		added = append(added, block.ID)
		if !slices.Contains(restorable, block.ID) {
			unknown = append(unknown, block.ID)
		}
	}
	if len(unknown) != 0 {
		remedy := "restore without " + strings.Join(unknown, ", ") + " by importing an input that does not declare it and running " + contextCommand(name, string(reconciliation.Apply)) +
			"; then an add-on instance is added by the additive apply, and anything else needs the whole context taken back with " + contextCommand(name, "destroy --dry-run") + ", then apply again"
		return KeptChange{Removal: removal.ID, Added: unknown, Remedy: remedy}, applyRestoreAddsNew.Fail(
			"the selected input declares the step "+strings.Join(unknown, ", ")+", which no staged destroy of this context took back, and a restoring apply re-creates only what one took back", remedy)
	}
	uncarried, err := planned.uncarried()
	if err != nil {
		return KeptChange{Removal: removal.ID, Unchecked: firstMessage(err)}, err
	}
	if uncarried {
		edit := strings.TrimPrefix(describeChanges(objectChanges(planned.fields), planned.fields.Overflow), "it ")
		remedy := "revert the edit, or take back the whole context with " + contextCommand(name, "destroy --dry-run") + " and " + contextCommand(name, string(reconciliation.Destroy)) + ", then apply again"
		return KeptChange{Removal: removal.ID, Uncarried: edit, Remedy: remedy}, applyKeptBlockChanged.Fail(
			"the selected input "+edit+", and no step the restore re-creates carries it out", remedy)
	}
	released := change.released()
	if err := d.planner.refuseKeptReads(name, removal.ID, planned.chain, planned.live, released); err != nil {
		return KeptChange{Removal: removal.ID, Released: released, Unchecked: firstMessage(err)}, err
	}
	if len(added) != 0 && len(released) == 0 {
		return KeptChange{}, nil
	}
	return KeptChange{Removal: removal.ID, Empty: len(added) == 0, Released: released}, nil
}

func (s Service) refuseKeptReads(name, removal string, chain lineage, live reconciliation.Plan, released []string) error {
	if len(released) == 0 {
		return nil
	}
	full, err := chain.applies().plan()
	if err != nil {
		return err
	}
	definitions := planDefinitions(full)
	for _, id := range released {
		dropped, found := full.Block(id)
		if !found {
			continue
		}
		references, err := s.producedReferences(dropped)
		if err != nil {
			return err
		}
		for _, reference := range references {
			producer, err := s.producedProducer(reference, definitions)
			if err != nil {
				return err
			}
			if _, kept := live.Block(producer); !kept {
				continue
			}
			remedy := "declare " + id + " again so the restore re-creates it and run " + contextCommand(name, string(reconciliation.Apply)) +
				", or take back the whole context with " + contextCommand(name, "destroy --dry-run") + " and " + contextCommand(name, string(reconciliation.Destroy))
			return applySettleReadsKeptOutput.Fail("the selected input drops the step "+id+", which the staged destroy "+removal+" took back and which reads the output "+
				reference.Kind+"/"+reference.Object+"/"+reference.Output+" of the kept step "+producer+", so settling would end the trimmed state with that output still issued to a reader that no longer exists", remedy)
		}
	}
	return nil
}

func (d decider) restoring(ctx context.Context, view View, store decisionRecords, removal operationstore.Operation, selection reconciliation.Selection) (operationPlan, error) {
	name := view.Identity().Name
	planned, err := d.planRestore(ctx, view, store, removal)
	if err != nil {
		return operationPlan{}, err
	}
	kept, err := d.admitRestore(name, removal, planned)
	if err != nil {
		return operationPlan{}, err
	}
	head, chain, live := planned.head, planned.chain, planned.live
	restoring := reconciliation.Restoring
	if kept.Empty {
		restoring = func(fresh, _ reconciliation.Plan) (reconciliation.Plan, error) {
			return reconciliation.RestoringNone(fresh)
		}
	}
	added, err := restoring(planned.fresh, live)
	if err != nil {
		return operationPlan{}, unremovable(head, err)
	}
	if err := d.planner.refuseUnremovable(added); err != nil {
		return operationPlan{}, err
	}
	merged, err := chain.merged(added)
	if err != nil {
		return operationPlan{}, unremovable(head, err)
	}
	if added, merged, err = (Service{capabilities: d.capabilities}).mergedColumns(chain, added, merged); err != nil {
		return operationPlan{}, err
	}
	if err := d.planner.refuseUnfitRemoval(ctx, merged); err != nil {
		return operationPlan{}, err
	}
	if err := d.proofs.restoreProved(ctx, view, chain, live, added); err != nil {
		return operationPlan{}, err
	}
	if selection, err = bindSelection(name, added, selection); err != nil {
		return operationPlan{}, err
	}
	if kept.Empty && selection.Empty() {
		selection = reconciliation.Selection{}
	} else if err := refuseStageBoundary(name, added, added, nil, selection); err != nil {
		return operationPlan{}, err
	}
	binding, err := d.planner.addedSecrets(added, planned.binding)
	if err != nil {
		return operationPlan{}, err
	}
	binding.warnings = append(slices.Clone(binding.warnings), planned.change(append(slices.Clone(removal.Stage.TakenBack), chain.unstarted()...)).warnings()...)
	return operationPlan{
		fresh: true, verb: reconciliation.Apply, plan: added, selection: selection, binding: binding,
		predecessor: head.ID, restores: removal.ID, releases: kept.Released, running: keptRunning(removal.Stage), lineagePlan: merged, presents: chain.presenting().narrowed(live.Blocks),
		basis: basis{revision: view.Identity().Revision, input: inputDigest(view)},
	}, nil
}

func (s Service) addedSecrets(added reconciliation.Plan, binding capabilityBinding) (capabilityBinding, error) {
	named := []string{}
	for _, claim := range binding.hostKeyed {
		named = joinBindings(named, claim.knownHostsRef)
	}
	for _, block := range added.Blocks {
		capability, found := s.capabilities.Resolve(block.Kind, block.Implementation)
		referencer, names := capability.(SecretReferencer)
		if !found || !names {
			continue
		}
		references, err := referencer.SecretReferences(block)
		if err != nil {
			return capabilityBinding{}, err
		}
		named = joinBindings(named, references...)
	}
	binding.secrets = slices.DeleteFunc(slices.Clone(binding.secrets), func(secret string) bool { return !slices.Contains(named, secret) })
	return binding, nil
}

func (s Service) keptChanges(name string, live reconciliation.Plan, changed []reconciliation.BlockChange) (string, reconciliation.Stage) {
	var floor reconciliation.Stage
	whole := false
	for _, change := range changed {
		block, _ := live.Block(change.Block)
		lower := s.widened(live, stagedFloor{stage: block.Stage}).stage
		switch {
		case !reconciliation.ValidFloor(block.Stage) || !reconciliation.ValidFloor(lower):
			whole = true
		case floor == "" || floor.AtOrAbove(lower):
			floor = lower
		}
	}
	if whole || floor == "" {
		return "take back the whole context with " + contextCommand(name, "destroy --dry-run") + ", then apply again", ""
	}
	return "take it back with " + contextCommand(name, "destroy --dry-run", "--from-stage", string(floor)) + ", then apply again", floor
}

type KeptChange struct {
	Removal   string
	Steps     []string
	Added     []string
	Empty     bool
	Released  []string
	Uncarried string
	Remedy    string
	Unchecked string
	Floor     string
}

func (s Service) KeptChanges(ctx context.Context, name string, candidate desiredstate.Sources) (KeptChange, error) {
	return s.serving(command{}).keptChangesOf(ctx, name, candidate)
}

func (s engine) keptChangesOf(ctx context.Context, name string, candidate desiredstate.Sources) (KeptChange, error) {
	if err := s.available(ctx); err != nil {
		return KeptChange{}, err
	}
	var kept KeptChange
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return err
		}
		removal, err := store.ReadOperation(ctx, index.Current)
		if err != nil || !trimmed(removal) {
			return err
		}
		decision := s.decider(nil)
		planned, err := decision.planRestore(ctx, candidateView{View: view, inputs: candidate}, store, removal)
		if err != nil {
			kept = KeptChange{Removal: removal.ID, Unchecked: firstMessage(err)}
			return nil
		}
		kept, _ = decision.admitRestore(name, removal, planned)
		return nil
	})
	return kept, err
}

func (s Service) restoreProved(ctx context.Context, view View, chain lineage, live, added reconciliation.Plan) error {
	if err := s.proveLineageContracts(chain); err != nil {
		return err
	}
	contracts, err := s.executionContracts(added)
	if err != nil {
		return err
	}
	for _, member := range chain.applies() {
		for implementation, contract := range member.operation.Contracts {
			if current, found := contracts[implementation]; found && current != contract {
				return engineOtherBuild.Fail("this executable would freeze another execution contract for "+implementation+" than the apply "+member.operation.ID+" froze", removeWith(member.operation.Executable))
			}
		}
	}
	definitions := append(planDefinitions(live), planDefinitions(added)...)
	read := s.producedInContext(view.Identity().Name)
	for _, block := range added.Blocks {
		references, err := s.producedReferences(block)
		if err != nil {
			return err
		}
		if len(references) == 0 {
			continue
		}
		lend, release, err := s.producedLender(block, definitions, nil, read)
		if err != nil {
			return err
		}
		for _, reference := range references {
			producer, err := s.producedProducer(reference, definitions)
			if _, restored := added.Block(producer); err == nil && restored {
				continue
			}
			material, err := lend(ctx, reference)
			material.Clear()
			if err != nil {
				release()
				return err
			}
		}
		release()
	}
	return nil
}

func keptRunning(stage *operationstore.Stage) []string {
	var machines []string
	if stage == nil {
		return nil
	}
	for _, target := range stage.KeptPower {
		if target.Power != operationstore.PoweredOff {
			machines = append(machines, target.Machine)
		}
	}
	return machines
}
