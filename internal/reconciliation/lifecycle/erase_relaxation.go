package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const (
	relaxingDestroy = "destroy"
	relaxingPlan    = "plan"
)

type eraseRelaxing struct {
	command      string
	methods      map[string]string
	unregistered map[string]bool
	poweredOff   map[string]bool
}

type relaxationChange int

const (
	relaxationSame relaxationChange = iota
	relaxationAdded
	relaxationDiffers
)

func (r eraseRelaxing) over(frozen reconciliation.Plan) relaxationChange {
	methods, unregistered, poweredOff := frozenRelaxations(frozen), frozenUnregistered(frozen), frozenPoweredOff(frozen)
	if r.command != relaxingDestroy && len(r.methods) == 0 && len(r.unregistered) == 0 && len(r.poweredOff) == 0 ||
		maps.Equal(r.methods, methods) && maps.Equal(r.unregistered, unregistered) && maps.Equal(r.poweredOff, poweredOff) {
		return relaxationSame
	}
	for machine := range r.poweredOff {
		if !poweredOff[machine] {
			return relaxationAdded
		}
	}
	for machine, method := range r.methods {
		if methods[machine] != method {
			return relaxationAdded
		}
	}
	for machine := range r.unregistered {
		if !unregistered[machine] {
			return relaxationAdded
		}
	}
	return relaxationDiffers
}

func (r eraseRelaxing) otherFlags() []string {
	flags := poweredOffFlags(r.poweredOff)
	if len(r.unregistered) == 0 {
		return flags
	}
	return append(flags, "--unregistered", strings.Join(slices.Sorted(maps.Keys(r.unregistered)), ","))
}

func frozenRelaxations(plan reconciliation.Plan) map[string]string {
	var methods map[string]string
	for machine, held := range frozenLoci(plan) {
		for _, method := range held {
			if method == PoweredOff {
				continue
			}
			if methods == nil {
				methods = map[string]string{}
			}
			methods[machine] = method
			break
		}
	}
	return methods
}

func frozenPoweredOff(plan reconciliation.Plan) map[string]bool {
	var machines map[string]bool
	for machine, held := range frozenLoci(plan) {
		if slices.Contains(held, PoweredOff) {
			if machines == nil {
				machines = map[string]bool{}
			}
			machines[machine] = true
		}
	}
	return machines
}

func poweredOffFlags(machines map[string]bool) []string {
	var flags []string
	for _, machine := range slices.Sorted(maps.Keys(machines)) {
		flags = append(flags, "--authorize", relaxationToken(machine, PoweredOff))
	}
	return flags
}

func frozenRelaxationFlags(plan reconciliation.Plan) []string {
	return slices.Concat(relaxationFlags(frozenRelaxations(plan)), poweredOffFlags(frozenPoweredOff(plan)), unregisteredFlags(plan))
}

func frozenLoci(plan reconciliation.Plan) map[string][]string {
	var loci map[string][]string
	add := func(machine, method string) {
		if loci == nil {
			loci = map[string][]string{}
		}
		if !slices.Contains(loci[machine], method) {
			loci[machine] = append(loci[machine], method)
			slices.Sort(loci[machine])
		}
	}
	for _, block := range plan.Blocks {
		if block.Relaxation != "" && block.Relaxation != Unregistered && len(relaxedLoci(block)) == 0 {
			add(block.Object, block.Relaxation)
		}
		if block.Inverse != nil {
			for _, locus := range block.Inverse.Relaxed {
				add(locus.Machine, locus.Method)
			}
		}
	}
	return loci
}

func relaxedLoci(block reconciliation.Block) []reconciliation.RelaxedLocus {
	if block.Inverse == nil {
		return nil
	}
	return block.Inverse.Relaxed
}

func relaxationFlags(methods map[string]string) []string {
	flags := make([]string, 0, 2*len(methods))
	for _, token := range relaxationTokens(methods) {
		flags = append(flags, "--authorize", token)
	}
	return flags
}

func relaxationToken(machine, method string) string {
	switch method {
	case Abandon:
		return AbandonAuthorization + machine
	case PoweredOff:
		return PoweredOffAuthorization + machine
	}
	return EraseAuthorization + machine + ":" + method
}

func abandonedBlocks(plan reconciliation.Plan) map[string]bool {
	var abandoned map[string]bool
	for _, block := range plan.Blocks {
		if block.Relaxation == Abandon {
			if abandoned == nil {
				abandoned = map[string]bool{}
			}
			abandoned[block.ID] = true
		}
	}
	return abandoned
}

type blockRelaxation struct {
	method string
	loci   []reconciliation.RelaxedLocus
}

func relaxable(locus Locus, method string) bool {
	return slices.Contains(locus.Methods, method) && (method == PoweredOff || !locus.GuardsOthers)
}

func relaxedRemoval(ctx context.Context, capability Capability, block reconciliation.Block, removal Removal, methods map[string]string, poweredOff map[string]bool) (Removal, blockRelaxation, error) {
	loci, offers := capability.(RemovalLoci)
	if !offers {
		return removal, blockRelaxation{}, nil
	}
	declared := loci.Loci(block)
	var parts, counted []reconciliation.RelaxedLocus
	for _, locus := range declared {
		if method, named := methods[locus.Machine]; named && relaxable(locus, method) {
			parts = append(parts, reconciliation.RelaxedLocus{Machine: locus.Machine, Method: method})
		}
	}
	seen := withWaivedRoots(withParts(block, parts), waivedMachines(methods))
	for _, locus := range loci.Loci(seen) {
		if poweredOff[locus.Machine] && relaxable(locus, PoweredOff) {
			counted = append(counted, reconciliation.RelaxedLocus{Machine: locus.Machine, Method: PoweredOff})
		}
	}
	switch {
	case len(parts)+len(counted) == 0:
		return removal, blockRelaxation{}, nil
	case len(parts) > 1 && slices.ContainsFunc(parts, func(part reconciliation.RelaxedLocus) bool { return part.Method != EraseRetain }):
		return Removal{}, blockRelaxation{}, engineInputInvalid.Fail("--authorize "+relaxationToken(parts[0].Machine, parts[0].Method)+" and "+relaxationToken(parts[1].Machine, parts[1].Method)+
			" each relax a part of the removal step "+block.ID+", which relaxes one Machine's part", "repeat naming one of them")
	}
	var result Removal
	relaxed := slices.SortedFunc(slices.Values(slices.Concat(parts, counted)), reconciliation.CompareRelaxed)
	for index, locus := range slices.Concat(parts, counted) {
		part, err := loci.Relax(ctx, withWaivedRoots(withParts(block, relaxed), waivedMachines(methods)), locus.Method, locus.Machine)
		if err != nil {
			return Removal{}, blockRelaxation{}, err
		}
		if index == 0 {
			result = part
			continue
		}
		for _, impact := range part.Impacts {
			if !slices.Contains(result.Impacts, impact) {
				result.Impacts = append(result.Impacts, impact)
			}
		}
		for _, effect := range part.Effects {
			if !slices.ContainsFunc(result.Effects, func(stated reconciliation.LocatedEffect) bool {
				return reconciliation.CompareEffects(stated, effect) == 0
			}) {
				result.Effects = append(result.Effects, effect)
			}
		}
	}
	slices.SortFunc(result.Effects, reconciliation.CompareEffects)
	whole := len(declared) == 1 && len(relaxed) == 1 && (relaxed[0].Machine == block.Object || declared[0].Whole && relaxed[0].Method == Abandon) && relaxed[0].Method != PoweredOff
	if whole && relaxed[0].Machine != block.Object {
		return result, blockRelaxation{method: relaxed[0].Method, loci: relaxed}, nil
	}
	if whole {
		return result, blockRelaxation{method: relaxed[0].Method}, nil
	}
	return result, blockRelaxation{loci: relaxed}, nil
}

func withParts(block reconciliation.Block, parts []reconciliation.RelaxedLocus) reconciliation.Block {
	if len(parts) == 0 {
		return block
	}
	inverse := reconciliation.Inverse{}
	if block.Inverse != nil {
		inverse = *block.Inverse
	}
	inverse.Relaxed = parts
	block.Inverse = &inverse
	return block
}

func (s Service) proveRelaxed(plan reconciliation.Plan, remedy string) error {
	held, waived := frozenLoci(plan), waivedRoots(plan)
	for _, machine := range slices.Sorted(maps.Keys(held)) {
		if slices.Contains(held[machine], PoweredOff) && (slices.Contains(held[machine], EraseRetain) || slices.Contains(held[machine], Abandon)) {
			return destroyInverseMoved.Fail("the removal plan froze "+relaxationToken(machine, PoweredOff)+" beside another relaxation of Machine/"+machine+", which this executable never counts stopped", remedy)
		}
	}
	for _, block := range plan.Blocks {
		for _, locus := range relaxedLoci(block) {
			loci, offers := s.capabilityOf(block).(RemovalLoci)
			if offers && slices.ContainsFunc(loci.Loci(withWaivedRoots(block, waived)), func(declared Locus) bool {
				return declared.Machine == locus.Machine && relaxable(declared, locus.Method)
			}) {
				continue
			}
			return destroyInverseMoved.Fail(
				"the removal plan froze the step "+block.ID+" relaxed by "+relaxationToken(locus.Machine, locus.Method)+", and this executable offers no such relaxation of that step", remedy)
		}
	}
	for _, block := range plan.Blocks {
		loci, offers := s.capabilityOf(block).(RemovalLoci)
		if !offers || RecordedNoAction(block) || block.Inverse != nil && len(block.Inverse.KeptHosts) != 0 {
			continue
		}
		for _, declared := range loci.Loci(block) {
			for _, method := range held[declared.Machine] {
				if !relaxable(declared, method) || frozenPart(block, declared.Machine, method) {
					continue
				}
				return destroyInverseMoved.Fail(
					"the removal plan holds "+relaxationToken(declared.Machine, method)+" and did not freeze it on the step "+block.ID+", whose part on Machine/"+declared.Machine+" this executable relaxes by it", remedy)
			}
		}
	}
	return nil
}

func waivedMachines(methods map[string]string) []string {
	var machines []string
	for machine, method := range methods {
		if method == EraseRetain {
			machines = append(machines, machine)
		}
	}
	slices.Sort(machines)
	return machines
}

func waivedRoots(plan reconciliation.Plan) []string {
	held := frozenLoci(plan)
	var waived []string
	for _, machine := range slices.Sorted(maps.Keys(held)) {
		if slices.Contains(held[machine], EraseRetain) {
			waived = append(waived, machine)
		}
	}
	return waived
}

func withWaivedRoots(block reconciliation.Block, waived []string) reconciliation.Block {
	parts := slices.Clone(relaxedLoci(block))
	for _, machine := range waived {
		if part := (reconciliation.RelaxedLocus{Machine: machine, Method: EraseRetain}); !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	return withParts(block, parts)
}

func frozenPart(block reconciliation.Block, machine, method string) bool {
	return block.Relaxation == method && block.Object == machine || slices.Contains(relaxedLoci(block), reconciliation.RelaxedLocus{Machine: machine, Method: method})
}

func finalizedRelaxations(marked operationPlan) map[string][]string {
	if !marked.finalize {
		return nil
	}
	return frozenLoci(marked.plan)
}

func (s engine) refuseInapplicableRelaxations(contextName string, decided operationPlan, finalized map[string][]string) error {
	methods := s.command.relaxing.machines()
	if err := s.refuseUncountedPoweredOff(contextName, decided, finalized); err != nil || len(methods) == 0 {
		return err
	}
	var held map[string]string
	if decided.verb == reconciliation.Destroy && !decided.noop && !decided.unclaimed && !decided.finalize {
		held = frozenRelaxations(decided.plan)
	}
	guests, _ := abandonedGuests(s.capabilities, decided.plan, methods)
	for _, machine := range slices.Sorted(maps.Keys(methods)) {
		if held[machine] == methods[machine] || slices.Contains(finalized[machine], methods[machine]) || slices.ContainsFunc(slices.Collect(maps.Keys(guests)), func(guest string) bool { return guests[guest] == machine && held[guest] == Abandon }) {
			continue
		}
		others := maps.Clone(methods)
		delete(others, machine)
		token := relaxationToken(machine, methods[machine])
		reason := "declares no spec.hardware.rootDisk.onRemoval or spec.hardware.dataDisks[].onRemoval this destroy performs, so the relaxation changes nothing"
		if slices.ContainsFunc(decided.plan.Blocks, func(block reconciliation.Block) bool { return block.Object == machine && s.recordsNothing(block) }) {
			reason = "holds a removal step whose apply records prove it has nothing to take back, so the relaxation changes nothing"
		}
		if methods[machine] == Abandon {
			reason = "holds no step this destroy can leave in place, so the abandonment changes nothing"
		}
		command := "destroy"
		if s.command.relaxing.command == relaxingPlan {
			command = "destroy --dry-run"
		}
		flags := append(relaxationFlags(others), s.command.relaxing.otherFlags()...)
		if s.command.keepGoing {
			flags = append(flags, "--keep-going")
		}
		return authorizeUnneeded.Fail(
			"--authorize "+token+" names Machine/"+machine+", which "+reason,
			"repeat "+contextCommand(contextName, command, invocationFlags(decided.floor(), reconciliation.Selection{}, flags)...)+" without --authorize "+token)
	}
	return nil
}

func (s engine) refuseUncountedPoweredOff(contextName string, decided operationPlan, finalized map[string][]string) error {
	var held map[string]bool
	if decided.verb == reconciliation.Destroy && !decided.noop && !decided.unclaimed && !decided.finalize {
		held = frozenPoweredOff(decided.plan)
	}
	for _, machine := range slices.Sorted(maps.Keys(s.command.relaxing.poweredOff)) {
		if held[machine] || slices.Contains(finalized[machine], PoweredOff) {
			continue
		}
		token := relaxationToken(machine, PoweredOff)
		others := s.command.relaxing.poweredOffMachines()
		delete(others, machine)
		command := "destroy"
		if s.command.relaxing.command == relaxingPlan {
			command = "destroy --dry-run"
		}
		flags := slices.Concat(relaxationFlags(s.command.relaxing.machines()), poweredOffFlags(others))
		if len(s.command.relaxing.unregistered) != 0 {
			flags = append(flags, "--unregistered", strings.Join(slices.Sorted(maps.Keys(s.command.relaxing.unregistered)), ","))
		}
		if s.command.keepGoing {
			flags = append(flags, "--keep-going")
		}
		return authorizeUnneeded.Fail(
			"--authorize "+token+" names Machine/"+machine+", which holds no part of a step this destroy runs whose managers its power proof may count stopped; only a physical Ceph data host whose root this destroy erases takes it, because a kept root must boot for its own FSID cleanup",
			"repeat "+contextCommand(contextName, command, invocationFlags(decided.floor(), reconciliation.Selection{}, flags)...)+" without --authorize "+token)
	}
	return nil
}

var attendedRelaxations = []string{Abandon, PoweredOff}

func (r eraseRelaxing) attended(plan reconciliation.Plan) (string, string, bool) {
	for _, machine := range waivedPartly(plan) {
		if r.methods[machine] == EraseRetain {
			return machine, EraseRetain, true
		}
	}
	for _, machine := range slices.Sorted(maps.Keys(r.methods)) {
		if slices.Contains(attendedRelaxations, r.methods[machine]) {
			return machine, r.methods[machine], true
		}
	}
	if machines := slices.Sorted(maps.Keys(r.poweredOff)); len(machines) != 0 && slices.Contains(attendedRelaxations, PoweredOff) {
		return machines[0], PoweredOff, true
	}
	return "", "", false
}

func attendedRelaxation(r eraseRelaxing, plan reconciliation.Plan) bool {
	_, _, attended := r.attended(plan)
	return attended
}

func waivedPartly(plan reconciliation.Plan) []string {
	var machines []string
	for _, block := range plan.Blocks {
		for _, locus := range relaxedLoci(block) {
			if locus.Method == EraseRetain && !slices.Contains(machines, locus.Machine) {
				machines = append(machines, locus.Machine)
			}
		}
	}
	slices.Sort(machines)
	return machines
}

func (s engine) refuseUnattendedRelaxation(contextName string, plan reconciliation.Plan, unattended bool) error {
	machine, method, attended := s.command.relaxing.attended(plan)
	if !unattended || !attended {
		return nil
	}
	methods := s.command.relaxing.machines()
	what := "leave the steps of Machine/" + machine + " in place"
	switch method {
	case PoweredOff:
		what = "count the managers of Machine/" + machine + " stopped on its power proof"
	case EraseRetain:
		what = "keep the Ceph data on the disks of Machine/" + machine
	}
	return authorizeRelaxationUnattended.Fail(
		"an unattended destroy cannot "+what+", because --authorize "+relaxationToken(machine, method)+" takes a confirmation an operator answers",
		"run "+contextCommand(contextName, s.command.relaxing.command, append(relaxationFlags(methods), s.command.relaxing.otherFlags()...)...)+" in a terminal without --yes, and confirm its plan")
}

func refuseChangedRelaxations(contextName string, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) error {
	held := relaxationTokens(frozenRelaxations(frozen))
	for _, machine := range slices.Sorted(maps.Keys(frozenPoweredOff(frozen))) {
		held = append(held, relaxationToken(machine, PoweredOff))
	}
	if flags := unregisteredFlags(frozen); len(flags) != 0 {
		held = append(held, strings.Join(flags, " "))
	}
	if len(held) == 0 {
		held = []string{"none"}
	}
	return authorizeRelaxationChanged.Fail(
		"the "+string(operation.Verb)+" "+operation.ID+" continues only under the relaxations its plan froze ("+strings.Join(held, ", ")+"), and this invocation names a different set",
		"continue it with "+continuationCommand(contextName, operation, frozen, states)+", or replace it with a fresh destroy by naming a relaxation its plan does not hold")
}

func relaxationTokens(methods map[string]string) []string {
	tokens := make([]string, 0, len(methods))
	for _, machine := range slices.Sorted(maps.Keys(methods)) {
		tokens = append(tokens, relaxationToken(machine, methods[machine]))
	}
	return tokens
}

func replacingTokens(ctx context.Context, capabilities CapabilityResolver, frozen reconciliation.Plan, states reconciliation.BlockStates) ([]string, error) {
	if capabilities == nil {
		return nil, nil
	}
	methods, unregistered := frozenRelaxations(frozen), frozenUnregistered(frozen)
	tokens := []string{}
	add := func(token string) {
		if !slices.Contains(tokens, token) {
			tokens = append(tokens, token)
		}
	}
	for _, block := range frozen.Blocks {
		capability, resolved := capabilities.Resolve(block.Kind, block.Implementation)
		_, records := capability.(RecordedRemoval)
		if !resolved || states.Of(block.ID) == reconciliation.BlockDone || records && RecordedNoAction(block) {
			continue
		}
		if loci, offers := capability.(RemovalLoci); offers {
			for _, locus := range loci.Loci(block) {
				for _, method := range locus.Methods {
					if !locus.GuardsOthers && methods[locus.Machine] != method {
						add("--authorize " + relaxationToken(locus.Machine, method))
					}
				}
			}
		}
		unregisterer, unregisters := capability.(RemovalUnregisterer)
		if !unregisters || unregistered[block.Object] {
			continue
		}
		if _, ok, err := unregisterer.Unregistered(ctx, block); err != nil {
			return nil, err
		} else if ok {
			add("--unregistered " + block.Object)
		}
	}
	slices.Sort(tokens)
	return tokens, nil
}
