package lifecycle

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type PreviewedRemoval struct {
	Plan                                                 reconciliation.Plan
	Effects, Machines, Retired, PreStop, PreStopMachines []string
	LeavesWith                                           map[string][]string
	StopsFirst                                           []string
	SurvivorRefusal                                      error
}

func RemovalPreview(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, relaxations map[string]string, poweredOff ...string) (PreviewedRemoval, error) {
	counted := map[string]bool{}
	for _, machine := range poweredOff {
		counted[machine] = true
	}
	return removalPreview(ctx, Service{capabilities: capabilities}, applied, removalInputs{relaxations: relaxations, poweredOff: counted})
}

func RecordedRemovalPreview(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, relaxations map[string]string, unregistered map[string]bool, records func(context.Context, string) (RemovalRecords, error)) (PreviewedRemoval, error) {
	planner := Service{capabilities: capabilities}
	return removalPreview(ctx, planner, applied, removalInputs{relaxations: relaxations, unregistered: unregistered, recorded: planner.recordedShape(records)})
}

type removalSizes struct {
	fit     map[string]error
	planned int
}

func (s engine) refuseUnfitRemoval(ctx context.Context, applied reconciliation.Plan) error {
	if len(applied.Blocks) == 0 {
		return nil
	}
	limit := s.options.PlanBytes
	if limit == 0 {
		limit = operationstore.MaxPlanBytes
	}
	if s.removals == nil {
		return s.unfitRemoval(ctx, applied, limit)
	}
	digest, err := applied.Digest()
	if err != nil {
		return s.unfitRemoval(ctx, applied, limit)
	}
	key := digest + "/" + strconv.Itoa(limit)
	if refusal, found := s.removals.fit[key]; found {
		return refusal
	}
	refusal := s.unfitRemoval(ctx, applied, limit)
	s.removals.fit[key] = refusal
	s.removals.planned++
	return refusal
}

func (s Service) unfitRemoval(ctx context.Context, applied reconciliation.Plan, limit int) error {
	removal, err := s.removalOf(ctx, applied, operationstore.Executable{}, removalInputs{})
	if err != nil {
		return nil
	}
	encoded, err := canonicaljson.Encode(removal, canonicaljson.Line)
	if err != nil {
		return err
	}
	if len(encoded)-1 >= limit {
		return reconciliation.PlanTooLarge(fmt.Sprintf("the removal this apply leaves holds %d blocks and encodes in %d bytes, over the encoded plan limit of %d", len(removal.Blocks), len(encoded)-1, limit))
	}
	return nil
}

func removalPreview(ctx context.Context, planner Service, applied reconciliation.Plan, inputs removalInputs) (PreviewedRemoval, error) {
	removal, err := planner.removalOf(ctx, applied, operationstore.Executable{}, inputs)
	if err != nil {
		return PreviewedRemoval{}, err
	}
	phases := planner.computePhases(removal)
	preview := PreviewedRemoval{
		Plan: removal, LeavesWith: phases.leavesWith,
		StopsFirst: planner.stopsFirst(removal, phases), SurvivorRefusal: survivorRefusal(removal.Blocks, phases.survivors),
	}
	for _, block := range removal.Blocks {
		for _, phase := range []struct {
			member bool
			blocks *[]string
		}{{phases.effects[block.ID], &preview.Effects}, {phases.machines[block.ID], &preview.Machines}, {phases.retired[block.ID], &preview.Retired},
			{phases.preStop[block.ID], &preview.PreStop}, {phases.preStopMachines[block.ID], &preview.PreStopMachines}} {
			if phase.member {
				*phase.blocks = append(*phase.blocks, block.ID)
			}
		}
	}
	return preview, nil
}

func inverseOf(recorded *reconciliation.Recorded, leavesWith, keptHosts, blanks []string, covers, needs string, survivors []reconciliation.Survivor) *reconciliation.Inverse {
	inverse := &reconciliation.Inverse{Recorded: recorded.Clone(), LeavesWith: slices.Clone(leavesWith), KeptHosts: slices.Clone(keptHosts), Blanks: slices.Clone(blanks), Covers: covers, Needs: needs, Survivors: slices.Clone(survivors)}
	if !inverse.Stated() {
		return nil
	}
	return inverse
}

func (s Service) freezeInverse(plan reconciliation.Plan, claims map[string]removalClaim, requested map[string]string, contextName string) (reconciliation.Plan, error) {
	if err := s.refuseBothPhases(plan); err != nil {
		return reconciliation.Plan{}, err
	}
	phases := s.computePhases(plan)
	if phases.refused != nil {
		return reconciliation.Plan{}, phases.refused
	}
	if err := s.refuseUnsafeAbandonment(plan, phases, requested); err != nil {
		return reconciliation.Plan{}, err
	}
	effects, bases, err := s.dispositionsOf(plan, phases, claims)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	if phases.modesRefused != nil {
		return reconciliation.Plan{}, phases.modesRefused
	}
	definitions := make([]reconciliation.BlockDefinition, 0, len(plan.Blocks))
	var contradicted []string
	for _, block := range plan.Blocks {
		definition := block.BlockDefinition
		var keptHosts, blanks []string
		replaySafe := false
		if definition.Inverse != nil {
			keptHosts, blanks, replaySafe = definition.Inverse.KeptHosts, definition.Inverse.Blanks, definition.Inverse.ReplaySafe
		}
		claim := claims[block.ID]
		hosts := phases.power[block.ID]
		if claim.takesNoAction() {
			hosts = slices.DeleteFunc(slices.Clone(hosts), func(row reconciliation.HostNeed) bool { return row.Power == reconciliation.PowerOn })
		}
		definition.Inverse = withRelaxed(withModes(withColumn(withEffects(withOrder(inverseOf(claim.recorded, phases.leavesWith[block.ID], keptHosts, blanks, phases.covers[block.ID], phases.needs[block.ID], phases.survives[block.ID]), phases.order[block.ID], replaySafe), effects[block.ID], bases[block.ID]), hosts, phases.influence[block.ID]), phases.modes[block.ID]), relaxedLoci(block))
		definition.Dependencies = phases.order[block.ID].dependencies
		definition.Impacts = withPowerImpacts(definition.Impacts, hosts)
		if withdrawn := s.accessImpacts(block, effects[block.ID], contextName); len(withdrawn) != 0 {
			definition.Impacts = append(slices.Clone(definition.Impacts), withdrawn...)
		}
		definition.Consumes = reconciliation.ConsumedBy(effects[block.ID])
		if unread(claim, bases[block.ID]) {
			definition.Inverse = withUnread(definition.Inverse)
		}
		if claim.takesNoAction() && len(phases.leavesWith[block.ID]) != 0 {
			contradicted = append(contradicted, block.ID)
		}
		definitions = append(definitions, definition)
	}
	definitions = append(definitions, phases.gates...)
	if len(contradicted) != 0 {
		return reconciliation.Plan{}, destroyInverseUnstated.Fail(
			"these removal steps take no action of their own while their effects leave with the steps that remove their hosts: "+strings.Join(contradicted, ", "),
			"")
	}
	if err := refusePowerConflict(plan, phases.power, phases.gone); err != nil {
		return reconciliation.Plan{}, err
	}
	return reconciliation.NewPlan(reconciliation.Destroy, definitions)
}

func withEffects(inverse *reconciliation.Inverse, effects []reconciliation.LocatedEffect, basis string) *reconciliation.Inverse {
	if len(effects) == 0 && basis == "" {
		return inverse
	}
	if inverse == nil {
		inverse = &reconciliation.Inverse{}
	}
	inverse.Effects, inverse.Basis = slices.Clone(effects), basis
	return inverse
}

func withPowerImpacts(impacts []string, hosts []reconciliation.HostNeed) []string {
	impacts = slices.Clone(impacts)
	for _, row := range hosts {
		for _, impact := range []string{"power-on " + row.Machine, "power-off " + row.Machine} {
			if row.Power == reconciliation.PowerOn && !slices.Contains(impacts, impact) {
				impacts = append(impacts, impact)
			}
		}
	}
	return impacts
}

func withColumn(inverse *reconciliation.Inverse, hosts []reconciliation.HostNeed, influence []string) *reconciliation.Inverse {
	if len(hosts) == 0 && len(influence) == 0 {
		return inverse
	}
	if inverse == nil {
		inverse = &reconciliation.Inverse{}
	}
	inverse.Hosts, inverse.Influence = slices.Clone(hosts), slices.Clone(influence)
	return inverse
}

func withUnread(inverse *reconciliation.Inverse) *reconciliation.Inverse {
	if inverse == nil {
		inverse = &reconciliation.Inverse{}
	}
	inverse.Unread = true
	return inverse
}

func withRelaxed(inverse *reconciliation.Inverse, relaxed []reconciliation.RelaxedLocus) *reconciliation.Inverse {
	if len(relaxed) == 0 {
		return inverse
	}
	if inverse == nil {
		inverse = &reconciliation.Inverse{}
	}
	inverse.Relaxed = slices.Clone(relaxed)
	return inverse
}

func proveInverse(ctx context.Context, replay CapabilityResolver, plan reconciliation.Plan, phases removalPhases, operation operationstore.Operation) (removalPhases, error) {
	remedy := "continue or replace the removal with the build that registered it"
	if operation.ID != "" {
		remedy = "continue or replace the removal " + operation.ID + " with " + registeredWith(operation.Executable)
	}
	if phases.refused != nil {
		return phases, phases.refused
	}
	for _, block := range plan.Blocks {
		if reconciliation.IsStopGate(block.BlockDefinition) {
			continue
		}
		frozen := block.Inverse
		if frozen == nil {
			frozen = &reconciliation.Inverse{}
		}
		if computed := phases.leavesWith[block.ID]; !slices.Equal(frozen.LeavesWith, computed) {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" leaves with "+leavesWithList(frozen.LeavesWith)+", and this executable computes "+leavesWithList(computed),
				remedy)
		}
		if computed := phases.covers[block.ID]; frozen.Covers != computed {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" covers "+factOrNone(frozen.Covers)+" of its Machine, and this executable computes "+factOrNone(computed),
				remedy)
		}
		if computed := phases.needs[block.ID]; frozen.Needs != computed {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" needs "+factOrNone(frozen.Needs)+" of its hosts, and this executable computes "+factOrNone(computed),
				remedy)
		}
		if computed := phases.survives[block.ID]; !slices.Equal(frozen.Survivors, computed) {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" leaves on its surviving hosts "+survivorList(frozen.Survivors)+", and this executable computes "+survivorList(computed),
				remedy)
		}
		if err := proveOrder(ctx, replay, block, *frozen, phases.order[block.ID], operation.Executable, remedy); err != nil {
			return phases, err
		}
	}
	if err := proveGates(plan, phases.gates, remedy); err != nil {
		return phases, err
	}
	if phases.modesRefused != nil {
		return phases, phases.modesRefused
	}
	if err := proveModes(plan, phases.modes, remedy); err != nil {
		return phases, err
	}
	phases.retired = frozenRetired(plan)
	return phases, nil
}

func proveColumn(plan reconciliation.Plan, phases removalPhases, operation operationstore.Operation) error {
	remedy := "continue or replace the removal with the build that registered it"
	if operation.ID != "" {
		remedy = "continue or replace the removal " + operation.ID + " with " + registeredWith(operation.Executable)
	}
	for _, block := range plan.Blocks {
		frozen := block.Inverse
		if frozen == nil {
			frozen = &reconciliation.Inverse{}
		}
		if computed := phases.power[block.ID]; !slices.Equal(frozen.Hosts, computed) {
			return destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" needs "+hostNeedList(frozen.Hosts)+", and this executable computes "+hostNeedList(computed),
				remedy)
		}
		if computed := phases.influence[block.ID]; !slices.Equal(frozen.Influence, computed) {
			return destroyInverseMoved.Fail(
				"the removal plan froze that the services of the step "+block.ID+" can change "+machineList(frozen.Influence)+", and this executable computes "+machineList(computed),
				remedy)
		}
	}
	return nil
}

func survivorList(survivors []reconciliation.Survivor) string {
	if len(survivors) == 0 {
		return "no host"
	}
	described := make([]string, 0, len(survivors))
	for _, survivor := range survivors {
		described = append(described, SurvivorLine(survivor))
	}
	return strings.Join(described, ", ")
}

func SurvivorLine(survivor reconciliation.Survivor) string {
	if survivor.RemovedBy == "" {
		return survivor.Machine + " (left)"
	}
	return survivor.Machine + " (removed by " + survivor.RemovedBy + ")"
}

func factOrNone(fact string) string {
	if fact == "" {
		return "nothing"
	}
	return fact
}

func frozenRetired(plan reconciliation.Plan) map[string]bool {
	retired := map[string]bool{}
	for _, block := range plan.Blocks {
		if block.Inverse != nil && len(block.Inverse.LeavesWith) != 0 {
			retired[block.ID] = true
		}
	}
	return retired
}

func leavesWithList(ids []string) string {
	if len(ids) == 0 {
		return "no step"
	}
	return strings.Join(ids, ", ")
}

func (s Service) refuseUnsafeAbandonment(plan reconciliation.Plan, phases removalPhases, requested map[string]string) error {
	for _, machine := range slices.Sorted(maps.Keys(requested)) {
		if requested[machine] != Abandon {
			continue
		}
		if err := s.refuseGuardedAbandonment(plan, phases, machine); err != nil {
			return err
		}
		if err := s.refuseHostedAbandonment(plan, requested, machine); err != nil {
			return err
		}
	}
	abandoned, gone := map[string]bool{}, map[string]bool{}
	installed, _ := s.hostRoles(plan)
	for machine, method := range frozenRelaxations(plan) {
		abandoned[machine] = method == Abandon
	}
	for _, block := range plan.Blocks {
		gone[block.Object] = gone[block.Object] || reconciliation.RootGone(phases.covers[block.ID])
	}
	for _, machine := range slices.Sorted(maps.Keys(abandoned)) {
		if !abandoned[machine] || !installed[machine] || gone[machine] {
			continue
		}
		var unsafe []string
		for _, block := range plan.Blocks {
			if !abandonedPart(block, machine) && s.reachesAbandoned(withWaivedRoots(block, waivedRoots(plan)), machine, phases) {
				unsafe = append(unsafe, block.ID)
			}
		}
		if len(unsafe) != 0 {
			return destroyAbandonUnsafe.Fail(
				"--authorize "+relaxationToken(machine, Abandon)+" leaves Machine/"+machine+" in place, and this destroy keeps its root disk while these steps, which cannot be abandoned, still reach it to take back what they placed there: "+strings.Join(unsafe, ", "),
				"repeat the destroy without --authorize "+relaxationToken(machine, Abandon)+" once Machine/"+machine+" can boot")
		}
	}
	return nil
}

func abandonedPart(block reconciliation.Block, machine string) bool {
	return block.Relaxation == Abandon || slices.Contains(relaxedLoci(block), reconciliation.RelaxedLocus{Machine: machine, Method: Abandon})
}

func (s Service) refuseGuardedAbandonment(plan reconciliation.Plan, phases removalPhases, machine string) error {
	token := "--authorize " + relaxationToken(machine, Abandon)
	for _, block := range plan.Blocks {
		loci, offers := s.capabilityOf(block).(RemovalLoci)
		if offers && slices.ContainsFunc(loci.Loci(block), func(locus Locus) bool { return locus.Machine == machine && locus.GuardsOthers }) {
			return destroyAbandonUnsafe.Fail(
				token+" names Machine/"+machine+", whose part of the step "+block.ID+" guards other Machines and is never abandoned",
				"repeat the destroy without "+token+" once Machine/"+machine+" answers")
		}
		if link, own := s.ownHost(block); own && link.Machine == machine && (phases.covers[block.ID] == reconciliation.CoverageRootErased || phases.covers[block.ID] == reconciliation.CoverageDataDisks) {
			return destroyAbandonUnsafe.Fail(
				token+" names Machine/"+machine+", whose disks the step "+block.ID+" erases, and a Machine with a declared erase is never abandoned with its data left on its disks",
				"repeat the destroy without "+token+" once Machine/"+machine+" can boot its erase, or delete the context with bootwright context delete --purge --allow-orphans")
		}
	}
	return nil
}

func (s Service) refuseHostedAbandonment(plan reconciliation.Plan, requested map[string]string, machine string) error {
	token := "--authorize " + relaxationToken(machine, Abandon)
	for _, block := range plan.Blocks {
		hosted, offers := s.capabilityOf(block).(HostedAbandonment)
		if !offers || block.Object != machine {
			continue
		}
		host, guest, err := hosted.AbandonHost(block)
		if err != nil {
			return err
		}
		if !guest || host != "" && requested[host] == Abandon {
			continue
		}
		where, remedy := "the controller", "repeat the destroy without "+token+" so the step "+block.ID+" removes the guest"
		if host != "" {
			where = "Machine/" + host
			remedy += ", or delete the context with bootwright context delete --purge --allow-orphans once " + where + " is lost"
		}
		return destroyAbandonUnsafe.Fail(
			token+" names Machine/"+machine+", whose step "+block.ID+" leaves its guest on "+where+", which this destroy still reaches and whose removal then meets a guest it does not own; a guest is left in place only beside its provider host", remedy)
	}
	return nil
}

func abandonedGuests(capabilities CapabilityResolver, plan reconciliation.Plan, methods map[string]string) (map[string]string, error) {
	guests := map[string]string{}
	if capabilities == nil || !slices.Contains(slices.Collect(maps.Values(methods)), Abandon) {
		return guests, nil
	}
	for _, block := range plan.Blocks {
		capability, _ := capabilities.Resolve(block.Kind, block.Implementation)
		hosted, offers := capability.(HostedAbandonment)
		if !offers || methods[block.Object] != "" {
			continue
		}
		host, guest, err := hosted.AbandonHost(block)
		if err != nil {
			return nil, destroyAbandonUnsafe.Fail(
				"this destroy cannot read which provider host holds the guest of the step "+block.ID+", so it cannot tell whether an abandoned provider host leaves Machine/"+block.Object+" in place: "+err.Error(),
				"repeat the destroy without the abandonment of a provider host, naming each Machine to leave in place")
		}
		if guest && host != "" && methods[host] == Abandon {
			guests[block.Object] = host
		}
	}
	return guests, nil
}

func expandedAbandonment(capabilities CapabilityResolver, plan reconciliation.Plan, methods map[string]string) (map[string]string, error) {
	guests, err := abandonedGuests(capabilities, plan, methods)
	if err != nil || len(guests) == 0 {
		return methods, err
	}
	expanded := maps.Clone(methods)
	for guest := range guests {
		expanded[guest] = Abandon
	}
	return expanded, nil
}

func (s Service) reachesAbandoned(block reconciliation.Block, machine string, phases removalPhases) bool {
	if len(block.Impacts) == 0 || !slices.Contains(s.witnessHosts(block), machine) {
		return false
	}
	return !phases.retired[block.ID] || phases.needs[block.ID] == reconciliation.NeedHostReleased
}
