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
}

type relaxationChange int

const (
	relaxationSame relaxationChange = iota
	relaxationAdded
	relaxationDiffers
)

func (r eraseRelaxing) over(frozen reconciliation.Plan) relaxationChange {
	methods, unregistered := frozenRelaxations(frozen), frozenUnregistered(frozen)
	if r.command != relaxingDestroy && len(r.methods) == 0 && len(r.unregistered) == 0 || maps.Equal(r.methods, methods) && maps.Equal(r.unregistered, unregistered) {
		return relaxationSame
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

func (r eraseRelaxing) unregisteredFlags() []string {
	if len(r.unregistered) == 0 {
		return nil
	}
	return []string{"--unregistered", strings.Join(slices.Sorted(maps.Keys(r.unregistered)), ",")}
}

func frozenRelaxations(plan reconciliation.Plan) map[string]string {
	var methods map[string]string
	for machine, held := range frozenLoci(plan) {
		if methods == nil {
			methods = map[string]string{}
		}
		methods[machine] = held[0]
	}
	return methods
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
		if block.Relaxation != "" && block.Relaxation != Unregistered {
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
	if method == Abandon {
		return AbandonAuthorization + machine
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

func relaxedRemoval(ctx context.Context, capability Capability, block reconciliation.Block, removal Removal, methods map[string]string) (Removal, blockRelaxation, error) {
	loci, offers := capability.(RemovalLoci)
	if !offers {
		return removal, blockRelaxation{}, nil
	}
	declared := loci.Loci(block)
	var relaxed []reconciliation.RelaxedLocus
	for _, locus := range declared {
		if method, named := methods[locus.Machine]; named && !locus.GuardsOthers && slices.Contains(locus.Methods, method) {
			relaxed = append(relaxed, reconciliation.RelaxedLocus{Machine: locus.Machine, Method: method})
		}
	}
	switch {
	case len(relaxed) == 0:
		return removal, blockRelaxation{}, nil
	case len(relaxed) > 1:
		return Removal{}, blockRelaxation{}, engineWiringMissing.Fail("the removal step "+block.ID+" offers more than one Machine part a relaxation names, and a step relaxes one", "")
	}
	locus := relaxed[0]
	result, err := loci.Relax(ctx, block, locus.Method, locus.Machine)
	if err != nil {
		return Removal{}, blockRelaxation{}, err
	}
	whole := len(declared) == 1 && locus.Machine == block.Object
	switch {
	case locus.Method != Abandon:
		result.Consumes = slices.Compact(slices.Sorted(slices.Values(slices.Concat(removal.Consumes, result.Consumes, []string{reconciliation.AuthorizationDataLoss}))))
	case whole:
		result.Consumes = []string{}
	}
	if whole {
		return result, blockRelaxation{method: locus.Method}, nil
	}
	return result, blockRelaxation{loci: relaxed}, nil
}

func (s Service) proveRelaxed(plan reconciliation.Plan, remedy string) error {
	for _, block := range plan.Blocks {
		for _, locus := range relaxedLoci(block) {
			loci, offers := s.capabilityOf(block).(RemovalLoci)
			if offers && slices.ContainsFunc(loci.Loci(block), func(declared Locus) bool {
				return declared.Machine == locus.Machine && !declared.GuardsOthers && slices.Contains(declared.Methods, locus.Method)
			}) {
				continue
			}
			return destroyInverseMoved.Fail(
				"the removal plan froze the step "+block.ID+" relaxed by "+relaxationToken(locus.Machine, locus.Method)+", and this executable offers no such relaxation of that step", remedy)
		}
	}
	return nil
}

func finalizedRelaxations(marked operationPlan) map[string]string {
	if !marked.finalize {
		return nil
	}
	return frozenRelaxations(marked.plan)
}

func (s engine) refuseInapplicableRelaxations(contextName string, decided operationPlan, finalized map[string]string) error {
	methods := s.command.relaxing.machines()
	if len(methods) == 0 {
		return nil
	}
	var held map[string]string
	if decided.verb == reconciliation.Destroy && !decided.noop && !decided.unclaimed && !decided.finalize {
		held = frozenRelaxations(decided.plan)
	}
	for _, machine := range slices.Sorted(maps.Keys(methods)) {
		if held[machine] == methods[machine] || finalized[machine] == methods[machine] {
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
		flags := append(relaxationFlags(others), s.command.relaxing.unregisteredFlags()...)
		if s.command.keepGoing {
			flags = append(flags, "--keep-going")
		}
		return authorizeUnneeded.Fail(
			"--authorize "+token+" names Machine/"+machine+", which "+reason,
			"repeat "+contextCommand(contextName, command, invocationFlags(decided.floor(), reconciliation.Selection{}, flags)...)+" without --authorize "+token)
	}
	return nil
}

var attendedRelaxations = []string{Abandon}

func (r eraseRelaxing) attended() (string, bool) {
	for _, machine := range slices.Sorted(maps.Keys(r.methods)) {
		if slices.Contains(attendedRelaxations, r.methods[machine]) {
			return machine, true
		}
	}
	return "", false
}

func attendedRelaxation(r eraseRelaxing) bool {
	_, attended := r.attended()
	return attended
}

func (s engine) refuseUnattendedRelaxation(contextName string, unattended bool) error {
	machine, attended := s.command.relaxing.attended()
	if !unattended || !attended {
		return nil
	}
	methods := s.command.relaxing.machines()
	return authorizeRelaxationUnattended.Fail(
		"an unattended destroy cannot leave the steps of Machine/"+machine+" in place, because --authorize "+relaxationToken(machine, methods[machine])+" takes a confirmation an operator answers",
		"run "+contextCommand(contextName, s.command.relaxing.command, append(relaxationFlags(methods), s.command.relaxing.unregisteredFlags()...)...)+" in a terminal without --yes, and confirm its plan")
}

func refuseChangedRelaxations(contextName string, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) error {
	held := relaxationTokens(frozenRelaxations(frozen))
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
