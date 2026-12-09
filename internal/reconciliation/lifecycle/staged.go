package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func staged(operation operationstore.Operation) bool {
	return operation.Verb == reconciliation.Destroy && operation.Stage != nil
}

func trimmed(operation operationstore.Operation) bool {
	return staged(operation) && operation.State == reconciliation.OperationDone
}

func frozenFloor(operation operationstore.Operation) stagedFloor {
	if !staged(operation) {
		return stagedFloor{}
	}
	return floorOf(operation.Stage)
}

func (t operationPlan) staged() bool {
	return t.stage != nil || !t.fresh && staged(t.operation)
}

func (d decider) stagedDecision(ctx context.Context, view View, store decisionRecords, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, attempts map[string]int) (operationPlan, bool, error) {
	name := view.Identity().Name
	switch {
	case !d.command.askedFloor().staged() && !staged(operation):
		return operationPlan{}, false, nil
	case staged(operation) && operation.State != reconciliation.OperationDone && (!d.command.askedFloor().staged() || d.command.askedFloor().same(frozenFloor(operation))):
		return operationPlan{}, false, nil
	case staged(operation) && operation.State != reconciliation.OperationDone && d.command.askedFloor().staged() && !d.command.askedFloor().covers(frozenFloor(operation), frozen, Service{capabilities: d.capabilities}.isStep):
		return operationPlan{}, true, stageChanged(name, operation, frozen, states, d.command.askedFloor())
	case operation.Verb == reconciliation.Destroy && !staged(operation):
		if operation.State == reconciliation.OperationDone {
			return operationPlan{}, false, nil
		}
		return operationPlan{}, true, destroyStageChanged.Fail(
			"the unfinished destroy "+operation.ID+" takes back the whole context, which a staged destroy cannot narrow",
			"finish it with "+continuationCommand(name, operation, frozen, states))
	}
	live, err := d.liveOf(ctx, store, name, operation, frozen, states, attempts)
	if err != nil {
		return operationPlan{}, true, err
	}
	if !d.command.askedFloor().staged() {
		decided, err := d.planner.freshDestroy(ctx, name, operation.Executable, live.source, live.scope, false)
		return decided, true, err
	}
	ids, answered, err := d.planner.takeBackScope(ctx, name, d.command.askedFloor(), live)
	if err != nil {
		return operationPlan{}, true, d.planner.exitFrom(ctx, name, d.command.askedFloor(), live, err)
	}
	if len(ids) == 0 {
		return settledDestroy(ctx, store, operationPlan{noop: true, keeps: true, verb: reconciliation.Destroy, operation: operation, plan: frozen, states: states}), true, nil
	}
	scope := live.scope
	if scope.owned, err = scope.owned.RetainClosed(ids); err != nil {
		return operationPlan{}, true, err
	}
	scope.started, scope.keptHosts, scope.blanks, scope.narrowed = len(scope.owned.Blocks), answered.hosts, answered.blanks, true
	decided, err := d.planner.freshDestroy(ctx, name, operation.Executable, live.source, scope, false)
	if err != nil {
		return operationPlan{}, true, err
	}
	if err := refuseLeavingOutside(name, decided.plan); err != nil {
		return operationPlan{}, true, err
	}
	taken := append(slices.Clone(ids), live.unstarted...)
	if staged(operation) {
		taken = append(taken, operation.Stage.TakenBack...)
	}
	slices.Sort(taken)
	decided.stage = d.command.askedFloor().record(slices.Compact(taken), answered.power)
	decided.release, decided.kept = nil, keptOf(live.scope.owned, ids)
	decided.keptBlocks = slices.DeleteFunc(slices.Clone(live.scope.owned.Blocks), func(block reconciliation.Block) bool { return slices.Contains(ids, block.ID) })
	decided, err = d.widen(ctx, store, decided, operation, frozen, states)
	return decided, true, err
}

type widening struct {
	operation string
	from      stagedFloor
}

func (d decider) widen(ctx context.Context, store decisionRecords, decided operationPlan, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) (operationPlan, error) {
	if !staged(operation) || operation.State == reconciliation.OperationDone {
		return decided, nil
	}
	decided.widens = &widening{operation: operation.ID, from: floorOf(operation.Stage)}
	return d.replacing(ctx, store, decided, operation, frozen, states)
}

func (t operationPlan) widened() string {
	if t.widens == nil {
		return ""
	}
	return "which widens the unfinished staged destroy " + t.widens.operation + " from " + t.widens.from.named() + " to " + t.floor().named()
}

type liveState struct {
	chain     lineage
	source    string
	scope     removalScope
	states    reconciliation.BlockStates
	unstarted []string
	whole     reconciliation.Plan
}

func (d decider) liveOf(ctx context.Context, store decisionRecords, name string, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, attempts map[string]int) (liveState, error) {
	if operation.Verb == reconciliation.Apply {
		owned := frozen
		if operation.State != reconciliation.OperationDone {
			owned = reconciliation.OwnedSubset(frozen, states)
			if len(owned.Blocks) != 0 {
				if err := refuseContradictions(ctx, store, name, operation, frozen, states, attempts); err != nil {
					return liveState{}, err
				}
			}
		}
		scope, err := removalOver(ctx, store, operation, frozen, owned)
		if err != nil {
			return liveState{}, err
		}
		held, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
		if err != nil {
			return liveState{}, err
		}
		whole, err := held.plan()
		if err != nil {
			return liveState{}, err
		}
		return liveState{chain: held, source: operation.ID, scope: scope, states: held.states(), unstarted: held.unstarted(), whole: whole}, nil
	}
	head, err := store.ReadOperation(ctx, operation.Source)
	if err != nil {
		return liveState{}, err
	}
	if head.Verb != reconciliation.Apply {
		return liveState{}, notAnApply()
	}
	headPlan, err := store.ReadPlan(ctx, head.ID)
	if err != nil {
		return liveState{}, err
	}
	headStates, err := store.BlockStates(ctx, head.ID, headPlan)
	if err != nil {
		return liveState{}, err
	}
	owned := headPlan
	if head.State != reconciliation.OperationDone {
		owned = reconciliation.OwnedSubset(headPlan, headStates)
	}
	scope, err := removalOver(ctx, store, head, headPlan, owned)
	if err != nil {
		return liveState{}, err
	}
	folded, err := removalLineage(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
	if err != nil {
		return liveState{}, err
	}
	live, held := folded.live()
	if scope.owned, err = scope.owned.Retain(live); err != nil {
		return liveState{}, err
	}
	scope.started = len(scope.owned.Blocks)
	scope.presents, scope.inherited = folded.presenting(), folded.replacedRebounds()
	scope.release = slices.Clone(scope.release)
	for _, member := range folded {
		if member.operation.Verb == reconciliation.Destroy {
			scope.release = joinBindings(scope.release, member.operation.Bindings...)
		}
	}
	return liveState{chain: folded, source: head.ID, scope: scope, states: held, whole: scope.owned}, nil
}

func keptOf(live reconciliation.Plan, scope []string) []string {
	var kept []string
	for _, block := range live.Blocks {
		if !slices.Contains(scope, block.ID) {
			kept = append(kept, block.ID)
		}
	}
	return kept
}

func (s Service) takeBackScope(ctx context.Context, name string, floor stagedFloor, held liveState) ([]string, keptAnswer, error) {
	live, states := held.scope.owned, held.states
	if err := refuseClusters(name, floor, held); err != nil {
		return nil, keptAnswer{}, err
	}
	floor, err := s.objectFloor(name, floor, live)
	if err != nil {
		return nil, keptAnswer{}, err
	}
	scope := s.closure(live, floor)
	if err := s.landsOnOwnedMachine(name, floor, live, scope); err != nil {
		return nil, keptAnswer{}, err
	}
	if foreign, wider := s.foreignClusters(live, floor, scope); len(foreign) != 0 {
		return nil, keptAnswer{}, destroyStageOtherCluster.Fail(
			"these steps of clusters a staged destroy from "+floor.named()+" does not name depend on what it takes back: "+strings.Join(foreign, ", "),
			"take back their clusters too with "+contextCommand(name, "destroy --dry-run", wider.flags()...)+", or take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
	}
	if below := belowFloor(live, scope, floor.stage); len(below) != 0 {
		lower := s.widened(live, floor)
		remedy := "take back the whole context with " + contextCommand(name, "destroy --dry-run")
		if reconciliation.ValidFloor(lower.stage) {
			remedy = "take back from a lower stage with " + contextCommand(name, "destroy --dry-run", lower.flags()...)
		}
		return nil, keptAnswer{}, destroyStageBelowFloor.Fail(
			"these steps below "+floor.named()+" depend on what a staged destroy from it takes back: "+strings.Join(below, ", "), remedy)
	}
	var unfinished []string
	for _, block := range live.Blocks {
		if state := states.Of(block.ID); !slices.Contains(scope, block.ID) && state != reconciliation.BlockDone {
			unfinished = append(unfinished, block.ID+" ("+string(state)+")")
		}
	}
	if len(unfinished) != 0 {
		named := ""
		if wider := floor.joined(stagedFloor{stage: floor.stage, clusters: keptOwners(live, scope, states)}); len(wider.clusters) != 0 && !wider.same(floor) {
			named = ", take them back by naming their clusters too with " + contextCommand(name, "destroy --dry-run", wider.flags()...)
		}
		return nil, keptAnswer{}, destroyStageKeepsUnfinished.Fail(
			"a staged destroy from "+floor.named()+" would keep these steps, which are not done: "+strings.Join(unfinished, ", "),
			"finish them with "+contextCommand(name, "apply")+named+", take them back with a lower stage, or take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
	}
	if len(scope) == 0 {
		return scope, keptAnswer{}, nil
	}
	answered, err := s.keptHosts(ctx, name, floor, live, held.whole, scope, s.unstartedWith(held, floor, scope), held.scope.records)
	return scope, answered, err
}

func (s Service) landsOnOwnedMachine(name string, floor stagedFloor, live reconciliation.Plan, scope []string) error {
	for _, machine := range live.Blocks {
		if !floor.ownsMachine(machine, s.isStep(machine)) {
			continue
		}
		for _, block := range live.Blocks {
			if s.stepOf(block, machine.Object) || slices.Contains(scope, block.ID) {
				continue
			}
			placed, err := landsOn(block)
			if err != nil {
				return err
			}
			if slices.Contains(placed, machine.Object) {
				owned := "which only the named clusters own and this staged destroy would release"
				if floor.seeded() {
					owned = "which this staged destroy takes back"
				}
				return destroyStageKeepsHost.Fail("the step "+block.ID+", which "+floor.named()+" keeps, lands on Machine/"+machine.Object+", "+owned,
					"take back the whole context with "+contextCommand(name, "destroy --dry-run"))
			}
		}
	}
	return nil
}

func (s Service) unstartedWith(held liveState, floor stagedFloor, scope []string) []string {
	if len(floor.clusters) == 0 && !floor.seeded() {
		return held.unstarted
	}
	reached := s.closureFrom(held.whole, func(block reconciliation.Block) bool {
		return floor.seeds(held.whole, block, s.isStep(block)) || slices.Contains(scope, block.ID)
	})
	return slices.DeleteFunc(slices.Clone(held.unstarted), func(id string) bool { return !slices.Contains(reached, id) })
}

func keptOwners(live reconciliation.Plan, scope []string, states reconciliation.BlockStates) []string {
	var owners []string
	for _, block := range live.Blocks {
		if !slices.Contains(scope, block.ID) && states.Of(block.ID) != reconciliation.BlockDone {
			owners = append(owners, reconciliation.ClusterOwners(live, block)...)
		}
	}
	return owners
}

func (s Service) widened(live reconciliation.Plan, floor stagedFloor) stagedFloor {
	lower := floor
	for scope := s.closure(live, floor); ; {
		next := lowestStage(live, belowFloor(live, scope, lower.stage))
		if next == "" || !reconciliation.ValidFloor(next) {
			if next != "" {
				lower = lower.at(next)
			}
			return lower
		}
		lower = lower.at(next)
		scope = s.closure(live, lower)
	}
}

func (s Service) closure(live reconciliation.Plan, floor stagedFloor) []string {
	return s.closureFrom(live, func(block reconciliation.Block) bool { return floor.seeds(live, block, s.isStep(block)) })
}

func (s Service) closureFrom(live reconciliation.Plan, seeds func(reconciliation.Block) bool) []string {
	in := map[string]bool{}
	for _, block := range live.Blocks {
		if seeds(block) {
			in[block.ID] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, block := range live.Blocks {
			if !in[block.ID] && (slices.ContainsFunc(block.Dependencies, func(id string) bool { return in[id] }) || s.consumesFrom(live, block, in)) {
				in[block.ID], changed = true, true
			}
		}
	}
	var scope []string
	for _, block := range live.Blocks {
		if in[block.ID] {
			scope = append(scope, block.ID)
		}
	}
	return scope
}

func (s Service) consumesFrom(live reconciliation.Plan, consumer reconciliation.Block, in map[string]bool) bool {
	capability, ok := s.capabilities.Resolve(consumer.Kind, consumer.Implementation)
	reader, reads := capability.(ProducedInputConsumer)
	if !ok || !reads {
		return false
	}
	inputs, err := reader.ProducedInputs(consumer)
	if err != nil {
		return slices.ContainsFunc(live.Blocks, func(provider reconciliation.Block) bool { return in[provider.ID] })
	}
	return slices.ContainsFunc(inputs, func(input ProducedInput) bool {
		return slices.ContainsFunc(live.Blocks, func(provider reconciliation.Block) bool {
			return in[provider.ID] && provider.Kind == input.Kind && provider.Object == input.Object
		})
	})
}

func belowFloor(live reconciliation.Plan, scope []string, floor reconciliation.Stage) []string {
	var below []string
	for _, block := range live.Blocks {
		if slices.Contains(scope, block.ID) && !block.Stage.AtOrAbove(floor) {
			below = append(below, block.ID)
		}
	}
	return below
}

func lowestStage(live reconciliation.Plan, ids []string) reconciliation.Stage {
	lowest := reconciliation.Stage("")
	for _, block := range live.Blocks {
		if slices.Contains(ids, block.ID) && (lowest == "" || !block.Stage.AtOrAbove(lowest)) {
			lowest = block.Stage
		}
	}
	return lowest
}

type keptAnswer struct {
	hosts, blanks map[string][]string
	online        map[string]bool
	power         []operationstore.KeptPower
}

func (s Service) keptHosts(ctx context.Context, name string, floor stagedFloor, live, whole reconciliation.Plan, scope, unstarted []string, records func(context.Context, string) (RemovalRecords, error)) (keptAnswer, error) {
	fleet := s.fleetOf(live, scope)
	virtual, released := fleet.virtual, fleet.released
	steps := slices.Concat(scope, unstarted)
	bound, parted, err := keptRunsOn(whole, steps, fleet)
	if err != nil {
		return keptAnswer{}, err
	}
	answer, settled, modes := keptAnswer{hosts: map[string][]string{}, blanks: map[string][]string{}, online: map[string]bool{}}, map[string]bool{}, map[string]keptMode{}
	readOf := func(id string) (RemovalRecords, error) {
		if !slices.Contains(scope, id) || records == nil {
			return RemovalRecords{State: reconciliation.BlockPending}, nil
		}
		return records(ctx, id)
	}
	for _, id := range steps {
		block, _ := whole.Block(id)
		mode, err := s.liveKept(block)
		if err != nil {
			return keptAnswer{}, err
		}
		rides := s.ridesCluster(block)
		if mode.onKept == reconciliation.OnKeptOnline && rides && s.leavesWithCluster(whole, block, steps, bound) {
			mode.onKept = reconciliation.OnKeptWithCluster
		}
		modes[id] = mode
		hosts := slices.DeleteFunc(slices.Clone(bound[id]), func(machine string) bool { return released[machine] })
		if len(bound[id]) == 0 || mode.onKept == reconciliation.OnKeptUntouched {
			settled[id] = len(bound[id]) != 0
			continue
		}
		if !mode.removesOnKept() {
			continue
		}
		online := mode.onKept == reconciliation.OnKeptOnline
		named, err := s.keptNamed(whole, block, online)
		if err != nil {
			return keptAnswer{}, err
		}
		if online && rides {
			named = append(named, bound[id]...)
		}
		answer.online[id] = online
		if len(hosts) == 0 {
			if err := s.releasedKept(name, floor, block, mode, bound[id], virtual, readOf); err != nil {
				return keptAnswer{}, err
			}
			settled[id] = true
			continue
		}
		if slices.ContainsFunc(hosts, func(machine string) bool { return !slices.Contains(named, machine) }) {
			continue
		}
		if err := s.keptOnline(name, floor, whole, block, steps, hosts, online, parted[id] || len(hosts) != len(bound[id])); err != nil {
			return keptAnswer{}, err
		}
		blanks, err := s.keptRecords(name, floor, whole, block, mode, steps, hosts, virtual, readOf)
		if err != nil {
			return keptAnswer{}, err
		}
		if blanks != nil {
			answer.blanks[id] = blanks
		}
		answer.hosts[id] = hosts
	}
	for _, id := range steps {
		block, _ := whole.Block(id)
		if settled[id] || answer.hosts[id] != nil {
			continue
		}
		machines := slices.DeleteFunc(slices.Clone(bound[id]), func(machine string) bool { return released[machine] })
		if len(machines) == 0 {
			if len(bound[id]) == 0 {
				continue
			}
			if err := s.rereadable(ctx, name, block, slices.Contains(scope, id), records); err != nil {
				return keptAnswer{}, err
			}
			continue
		}
		if modes[id].onKept == reconciliation.OnKeptWithCluster && s.retiresWith(whole, block, answer.hosts, machines) {
			continue
		}
		return keptAnswer{}, fleet.unkept(name, floor, live, scope, id, machines, onlineHolder(answer, machines))
	}
	return answer, s.keptPower(name, whole, &answer)
}

func (s Service) keptRecords(name string, floor stagedFloor, whole reconciliation.Plan, block reconciliation.Block, mode keptMode, steps, hosts []string, virtual map[string]bool, readOf func(string) (RemovalRecords, error)) ([]string, error) {
	read, err := readOf(block.ID)
	if err != nil {
		return nil, err
	}
	refusal, err := s.recordAnswer(block, mode, read, HostsKept)
	switch {
	case err != nil:
		return nil, err
	case refusal != "" && mode.onKept == reconciliation.OnKeptOnline:
		return nil, onlineRefusal(name, floor, block.ID, hosts, refusal, read, virtual)
	case refusal == "" && mode.onKept != reconciliation.OnKeptBlank:
		return nil, nil
	case refusal == "":
		refusal = "its removal blanks their root disks"
	}
	physical := slices.ContainsFunc(hosts, func(machine string) bool { return !virtual[machine] })
	blank, blanked := "", ""
	if !physical {
		if blank, err = s.unblankable(whole, steps, hosts); err != nil {
			return nil, err
		}
	}
	if !physical && blank == "" {
		if blanked, err = s.recordAnswer(block, mode, read, HostsBlanked); err != nil {
			return nil, err
		}
	}
	if physical || blank != "" || blanked != "" {
		return nil, keptHostRefusal(name, floor.stage, block.ID, hosts, refusal, blank, physical)
	}
	return hosts, nil
}

func (s Service) keptNamed(whole reconciliation.Plan, block reconciliation.Block, online bool) ([]string, error) {
	named, err := s.namedMachines(whole, block)
	if err != nil || !online {
		return named, err
	}
	facts, err := s.factsOf(block)
	return append(named, facts.OnlineKept...), err
}

func (s Service) releasedKept(name string, floor stagedFloor, block reconciliation.Block, mode keptMode, machines []string, virtual map[string]bool, readOf func(string) (RemovalRecords, error)) error {
	read, err := readOf(block.ID)
	if err != nil {
		return err
	}
	refusal, err := s.recordAnswer(block, mode, read, HostsReleased)
	switch {
	case err != nil:
		return err
	case refusal != "" && mode.onKept == reconciliation.OnKeptOnline:
		return onlineRefusal(name, floor, block.ID, machines, refusal, read, virtual)
	case refusal != "":
		return keptHostRefusal(name, floor.stage, block.ID, machines, refusal, "", true)
	}
	return nil
}

func onlineRefusal(name string, floor stagedFloor, id string, machines []string, refusal string, read RemovalRecords, virtual map[string]bool) error {
	remedy := "take back the whole context with " + contextCommand(name, string(reconciliation.Destroy))
	if !slices.ContainsFunc(machines, func(machine string) bool { return !virtual[machine] }) {
		remedy = "take back from the machines stage with " + contextCommand(name, "destroy --dry-run", "--from-stage", string(reconciliation.StageMachines)) + ", which deletes them, or " + remedy
	}
	if read.State == reconciliation.BlockUnknown || read.State == reconciliation.BlockRunning {
		remedy = "resolve the step with " + contextCommand(name, string(reconciliation.Apply)) + ", then repeat " +
			contextCommand(name, string(reconciliation.Destroy), invocationFlags(floor, reconciliation.Selection{}, nil)...) + ", or " + remedy
	}
	return destroyStageKeepsHost.Fail("the step "+id+" runs on Machine/"+strings.Join(machines, ", Machine/")+", which stay below the "+string(floor.stage)+" stage, and "+refusal, remedy)
}

func keptRunsOn(whole reconciliation.Plan, steps []string, fleet keptFleet) (map[string][]string, map[string]bool, error) {
	bound, parted := map[string][]string{}, map[string]bool{}
	for _, id := range steps {
		block, found := whole.Block(id)
		if !found {
			continue
		}
		machines, err := landsOn(block)
		if err != nil {
			return nil, nil, err
		}
		parted[id] = slices.ContainsFunc(machines, func(machine string) bool { return fleet.managed[machine] && fleet.deleted[machine] })
		bound[id] = slices.DeleteFunc(machines, func(machine string) bool { return !fleet.managed[machine] || fleet.deleted[machine] })
	}
	return bound, parted, nil
}

func (s Service) keptOnline(name string, floor stagedFloor, whole reconciliation.Plan, block reconciliation.Block, steps, hosts []string, online, parted bool) error {
	if !online {
		return nil
	}
	if parted {
		return partlyKept(name, block.ID, hosts)
	}
	if s.ridesCluster(block) {
		return nil
	}
	for _, id := range block.Dependencies {
		dependency, found := whole.Block(id)
		if !found || slices.Contains(steps, id) {
			continue
		}
		if mode, err := s.liveKept(dependency); err == nil && mode.onKept == reconciliation.OnKeptOnline {
			both := contextCommand(name, "destroy --dry-run", "--from-stage", string(floor.stage)) + ", which names no cluster"
			if floor.seeded() {
				both = contextCommand(name, "destroy --dry-run", "--object", strings.Join(append(slices.Clone(floor.objects), reconciliation.ObjectSeedOf(dependency.BlockDefinition)), ","))
			}
			return destroyStageKeepsHost.Fail("the step "+block.ID+" is taken back from its kept hosts with the teardown of the step "+id+" it depends on, which this staged destroy keeps",
				"take back both with "+both+", or take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
		}
	}
	return nil
}

func partlyKept(name, id string, hosts []string) error {
	return destroyStageKeepsHost.Fail("the step "+id+" is taken back from Machine/"+strings.Join(hosts, ", Machine/")+" while they run, and this staged destroy deletes or releases its other hosts, which its teardown would then have to reach first (B1895)",
		"take back from the clusters stage first with "+contextCommand(name, "destroy --dry-run", "--from-stage", string(reconciliation.StageClusters))+
			", which keeps every host running, or take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
}

func onlineHolder(answer keptAnswer, machines []string) string {
	for _, id := range slices.Sorted(maps.Keys(answer.hosts)) {
		if answer.online[id] && slices.ContainsFunc(machines, func(machine string) bool { return slices.Contains(answer.hosts[id], machine) }) {
			return id
		}
	}
	return ""
}

type keptFleet struct {
	managed, deleted, virtual, released, claimed map[string]bool
	releasing                                    map[string]string
}

func (s Service) fleetOf(live reconciliation.Plan, scope []string) keptFleet {
	fleet := keptFleet{managed: map[string]bool{}, deleted: map[string]bool{}, virtual: map[string]bool{}, released: map[string]bool{}, claimed: map[string]bool{}, releasing: map[string]string{}}
	for _, block := range live.Blocks {
		host, own := s.ownHost(block)
		if !own {
			continue
		}
		machine := host.Machine
		fleet.managed[machine] = true
		if deletion, deletes := s.capabilityOf(block).(MachineDeletion); deletes && deletion.DeletesMachine(block) {
			fleet.virtual[machine] = true
			fleet.deleted[machine] = fleet.deleted[machine] || slices.Contains(scope, block.ID)
		}
		if release, releases := s.capabilityOf(block).(MachineRelease); releases && release.ReleasesMachine(block) {
			fleet.claimed[machine], fleet.releasing[block.ID] = true, machine
			fleet.released[machine] = fleet.released[machine] || slices.Contains(scope, block.ID)
		}
	}
	return fleet
}

func (f keptFleet) unkept(name string, floor stagedFloor, live reconciliation.Plan, scope []string, id string, machines []string, holder string) error {
	reason := "these Machines stay below the " + string(floor.stage) + " stage, and no staged destroy takes such a step back on a Machine it keeps"
	remedy := "take back from the machines stage with " + contextCommand(name, "destroy --dry-run", "--from-stage", string(reconciliation.StageMachines)) +
		", or take back the whole context with " + contextCommand(name, string(reconciliation.Destroy))
	switch {
	case holder != "":
		reason = "the step " + holder + " is taken back from these Machines while they run, and this step, which reaches them, states no removal of its own there (B1875)"
		remedy = "take back the whole context with " + contextCommand(name, string(reconciliation.Destroy))
	case slices.ContainsFunc(machines, func(machine string) bool { return f.claimed[machine] && !f.released[machine] }):
		reason = "a physical Machine stays below the " + string(floor.stage) + " stage, and a staged destroy takes back a step on it only with the Machine's own step"
	case slices.ContainsFunc(machines, func(machine string) bool { return f.physicalInScope(live, scope, machine) }):
		reason = "a physical Machine is always kept unless its own step only releases it, and no staged destroy takes back a step on it otherwise"
		remedy = "take back the whole context with " + contextCommand(name, string(reconciliation.Destroy))
	}
	return destroyStageKeepsHost.Fail("the step "+id+" runs on Machine/"+strings.Join(machines, ", Machine/")+": "+reason, remedy)
}

func (s Service) rereadable(ctx context.Context, name string, block reconciliation.Block, scoped bool, records func(context.Context, string) (RemovalRecords, error)) error {
	refusal, err := s.rereadRefusal(block, func() (RemovalRecords, error) {
		if !scoped || records == nil {
			return RemovalRecords{State: reconciliation.BlockPending}, nil
		}
		return records(ctx, block.ID)
	})
	if err != nil {
		return err
	}
	if refusal != "" {
		return destroyStageKeepsHost.Fail("the step "+block.ID+" read the disks of Machine/"+block.Object+", which this staged destroy releases, and "+refusal+", so nothing proves the restore can read them again",
			"take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
	}
	return nil
}

func keptHostRefusal(name string, floor reconciliation.Stage, id string, machines []string, refusal, blank string, physical bool) error {
	message := "the step " + id + " runs on Machine/" + strings.Join(machines, ", Machine/") + ", which stay below the " + string(floor) + " stage, and " + refusal
	if physical {
		return destroyStageKeepsHost.Fail(message+"; a physical Machine keeps what was written to its disks, and no step of this context blanks a node's disks",
			"take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
	}
	return destroyStageKeepsHost.Fail(message+", and the removal cannot blank their root disks: "+blank,
		"take back from the machines stage with "+contextCommand(name, "destroy --dry-run", "--from-stage", string(reconciliation.StageMachines))+
			", or take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
}

func (s Service) unblankable(whole reconciliation.Plan, steps, machines []string) (string, error) {
	for _, machine := range machines {
		var reset RootDiskReset
		for _, block := range whole.Blocks {
			if candidate, resets := s.capabilityOf(block).(RootDiskReset); resets && s.stepOf(block, machine) {
				if refusal := candidate.RootResetRefusal(block); refusal != "" {
					return "Machine/" + machine + " " + refusal, nil
				}
				reset = candidate
			}
		}
		if reset == nil {
			return "the substrate of Machine/" + machine + " blanks no root disk", nil
		}
		for _, block := range whole.Blocks {
			deletion, deletes := s.capabilityOf(block).(MachineDeletion)
			own := s.stepOf(block, machine) && deletes && deletion.DeletesMachine(block)
			if slices.Contains(steps, block.ID) || own {
				continue
			}
			if lives, err := landsOn(block); err != nil {
				return "", err
			} else if slices.Contains(lives, machine) {
				return "the step " + block.ID + ", which stays, lives on Machine/" + machine, nil
			}
		}
	}
	return "", nil
}

func (s Service) namedMachines(whole reconciliation.Plan, block reconciliation.Block) ([]string, error) {
	var machines []string
	for _, id := range block.Dependencies {
		if dependency, found := whole.Block(id); found {
			if host, own := s.ownHost(dependency); own {
				machines = append(machines, host.Machine)
			}
		}
	}
	facts, err := s.factsOf(block)
	if err != nil {
		return nil, err
	}
	machines = append(machines, facts.Machines(RunsOn)...)
	return append(machines, facts.Machines(NodeOf)...), nil
}

func (s Service) leavesWithCluster(whole reconciliation.Plan, block reconciliation.Block, steps []string, bound map[string][]string) bool {
	seen, pending := map[string]bool{}, slices.Clone(block.Dependencies)
	for len(pending) != 0 {
		id := pending[0]
		pending = pending[1:]
		dependency, found := whole.Block(id)
		if seen[id] || !found {
			continue
		}
		seen[id] = true
		pending = append(pending, dependency.Dependencies...)
		if slices.Contains(steps, id) && !s.ridesCluster(dependency) &&
			slices.ContainsFunc(bound[id], func(machine string) bool { return slices.Contains(bound[block.ID], machine) }) {
			return true
		}
	}
	return false
}

func (s Service) retiresWith(whole reconciliation.Plan, block reconciliation.Block, answered map[string][]string, machines []string) bool {
	var covered []string
	seen, pending := map[string]bool{}, slices.Clone(block.Dependencies)
	for len(pending) != 0 {
		id := pending[0]
		pending = pending[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		covered = append(covered, answered[id]...)
		if dependency, found := whole.Block(id); found {
			pending = append(pending, dependency.Dependencies...)
		}
	}
	return !slices.ContainsFunc(machines, func(machine string) bool { return !slices.Contains(covered, machine) })
}

func (s Service) keptPower(name string, whole reconciliation.Plan, answer *keptAnswer) error {
	var err error
	answer.power, err = s.keptPowerOf(name, whole, s.keptRows(whole, answer.hosts))
	return err
}

func (s Service) keptPowerOf(name string, whole reconciliation.Plan, rows map[string][]reconciliation.HostNeed) ([]operationstore.KeptPower, error) {
	var kept []operationstore.KeptPower
	needs, by := map[string]string{}, map[string]string{}
	var machines []string
	for _, id := range slices.Sorted(maps.Keys(rows)) {
		for _, row := range rows[id] {
			machine, power := row.Machine, row.Power
			if needs[machine] != "" && needs[machine] != power {
				return nil, destroyStageKeepsHost.Fail("the step "+by[machine]+" is taken back while Machine/"+machine+" is "+powerWord(needs[machine])+
					", and the step "+id+" only while it is "+powerWord(power), "take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
			}
			needs[machine], by[machine] = power, id
			machines = append(machines, machine)
		}
	}
	slices.Sort(machines)
	for _, machine := range slices.Compact(machines) {
		found := false
		for _, block := range whole.Blocks {
			if s.realizes(block) && s.stepOf(block, machine) {
				kept, found = append(kept, operationstore.KeptPower{Block: block.ID, Machine: machine, Power: needs[machine]}), true
			}
		}
		if !found && needs[machine] == operationstore.PoweredOn {
			at := slices.IndexFunc(whole.Blocks, func(block reconciliation.Block) bool {
				return s.stepOf(block, machine)
			})
			if at >= 0 {
				kept, found = append(kept, operationstore.KeptPower{Block: whole.Blocks[at].ID, Machine: machine, Power: operationstore.Reachable}), true
			}
		}
		if !found {
			return kept, destroyStageKeepsHost.Fail("no step of this context can prove the kept Machine/"+machine+" "+powerWord(needs[machine]),
				"take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
		}
	}
	slices.SortFunc(kept, func(x, y operationstore.KeptPower) int { return strings.Compare(x.Block, y.Block) })
	return kept, nil
}

func powerWord(power string) string {
	if power == operationstore.Reachable {
		return "reachable over its own connection"
	}
	return "powered " + power
}

func (f keptFleet) physicalInScope(live reconciliation.Plan, scope []string, machine string) bool {
	return f.claimed[machine] && slices.ContainsFunc(live.Blocks, func(block reconciliation.Block) bool {
		return f.releasing[block.ID] == machine && slices.Contains(scope, block.ID)
	})
}

func refuseLeavingOutside(name string, plan reconciliation.Plan) error {
	for _, block := range plan.Blocks {
		if block.Inverse == nil {
			continue
		}
		for _, witness := range block.Inverse.LeavesWith {
			if _, found := plan.Block(witness); !found {
				return destroyStageKeepsHost.Fail("the step "+block.ID+" leaves with "+witness+", which a staged destroy keeps",
					"take back the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
			}
		}
	}
	return nil
}

func stageChanged(name string, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, floor stagedFloor) error {
	held := frozenFloor(operation)
	message := "the unfinished staged destroy " + operation.ID + " froze " + held.named() + ", not " + floor.named()
	widen := ""
	covering := held.joined(floor)
	if held.seeded() && floor.seeded() {
		covering = stagedFloor{objects: slices.Compact(slices.Sorted(slices.Values(slices.Concat(held.objects, floor.objects))))}
	}
	if covering.staged() && !covering.same(held) && (held.seeded() == floor.seeded()) {
		widen = ", widen it with " + contextCommand(name, "destroy --dry-run", covering.flags()...)
	}
	return destroyStageChanged.Fail(message+", which does not cover it, so it cannot narrow it",
		"finish it with "+continuationCommand(name, operation, frozen, states)+widen+", or review taking back the whole context with "+contextCommand(name, "destroy --dry-run")+" and run "+contextCommand(name, string(reconciliation.Destroy)))
}

func refuseTrimmed(name string, operation operationstore.Operation) error {
	took := "the staged destroy " + operation.ID + " took back " + frozenFloor(operation).named() + " and everything built on it"
	return prepareRefused.Fail(took+", and only an apply restores it", "restore it with "+contextCommand(name, string(reconciliation.Apply))+" first")
}

func floorOfCommand(floor string, clusters, objects []string, relaxations map[string]string, poweredOff []string) (stagedFloor, error) {
	if len(objects) != 0 {
		return objectsOfCommand(floor, clusters, objects, relaxations, poweredOff)
	}
	if floor == "" && len(clusters) != 0 {
		return stagedFloor{}, engineInputInvalid.Fail("--clusters narrows only a staged destroy", "repeat with --from-stage machines, --from-stage clusters or --from-stage add-ons, or destroy without --clusters")
	}
	if floor == "" {
		return stagedFloor{}, nil
	}
	if !reconciliation.ValidFloor(reconciliation.Stage(floor)) {
		return stagedFloor{}, engineInputInvalid.Fail("--from-stage "+floor+" is no stage a destroy takes back from", "name one of substrates, machines, clusters or add-ons, or destroy without --from-stage")
	}
	if len(clusters) != 0 && !reconciliation.NarrowsToClusters(reconciliation.Stage(floor)) {
		return stagedFloor{}, engineInputInvalid.Fail("--clusters narrows only the machines, clusters or add-ons floor, and the "+floor+" stage holds steps no cluster owns", "repeat with --from-stage machines, --from-stage clusters or --from-stage add-ons, or without --clusters")
	}
	for _, cluster := range clusters {
		if !reconciliation.ValidSegment(cluster) {
			return stagedFloor{}, engineInputInvalid.Fail("--clusters names must be lowercase DNS labels", "repeat naming each cluster by its name")
		}
	}
	if err := refuseStagedRelaxations(relaxations, poweredOff, "or destroy without --from-stage"); err != nil {
		return stagedFloor{}, err
	}
	fixed := stagedFloor{stage: reconciliation.Stage(floor), clusters: slices.Compact(slices.Sorted(slices.Values(clusters)))}
	if len(fixed.clusters) == 0 {
		fixed.clusters = nil
	}
	return fixed, nil
}

func objectsOfCommand(floor string, clusters, objects []string, relaxations map[string]string, poweredOff []string) (stagedFloor, error) {
	if floor != "" || len(clusters) != 0 {
		return stagedFloor{}, engineInputInvalid.Fail("--object seeds a staged destroy by its objects, which --from-stage and --clusters seed by a floor", "repeat with --object alone, or with --from-stage and without --object")
	}
	for _, object := range objects {
		if !reconciliation.ValidObjectSeed(object) {
			return stagedFloor{}, engineInputInvalid.Fail("--object "+object+" names no object as Kind/name", "name each object by its kind and name, such as Machine/<name>")
		}
	}
	if err := refuseStagedRelaxations(relaxations, poweredOff, "or destroy without --object"); err != nil {
		return stagedFloor{}, err
	}
	return stagedFloor{objects: slices.Compact(slices.Sorted(slices.Values(objects)))}, nil
}

func keptSteps(ctx context.Context, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) ([]string, error) {
	folded, err := removalLineage(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
	if err != nil {
		return nil, err
	}
	return folded.keptLive(), nil
}

func (l lineage) keptLive() []string {
	live, _ := l.live()
	kept := l.kept()
	return slices.DeleteFunc(live, func(id string) bool { return !kept[id] })
}

func (t operationPlan) floor() stagedFloor {
	switch {
	case t.verb != reconciliation.Destroy:
		return stagedFloor{}
	case t.stage != nil:
		return floorOf(t.stage)
	case t.requested.staged():
		return t.requested
	case staged(t.operation) && !t.fresh:
		return floorOf(t.operation.Stage)
	}
	return stagedFloor{}
}

// planBinding is the plan a confirmation names; Attended marks one an unattended run refuses.
func (s engine) planBinding(decided operationPlan) (*confirm.PlanBinding, error) {
	digest, err := decided.plan.Digest()
	if err != nil {
		return nil, err
	}
	binding := &confirm.PlanBinding{Digest: digest, Steps: len(decided.plan.Blocks), Widening: decided.widened(), Remains: decided.remains.Machines()}
	if floor := decided.floor(); decided.verb == reconciliation.Destroy && floor.staged() {
		binding.Floor, binding.Kept = floor.flags(), len(decided.kept)
	}
	scoped := decided.authorizationPlan()
	for _, block := range scoped.Blocks {
		if len(block.Consumes) == 0 {
			continue
		}
		binding.Consuming++
		if link, own := s.ownHost(block); own && !slices.Contains(binding.Machines, link.Machine) {
			binding.Machines = append(binding.Machines, link.Machine)
		}
		for _, impact := range block.Impacts {
			if verb, _, _ := strings.Cut(impact, " "); slices.Contains(diskImpacts, verb) {
				binding.Disks++
			}
		}
	}
	for _, block := range decided.plan.Blocks {
		for _, impact := range block.Impacts {
			if fields := strings.Fields(impact); len(fields) == 3 && fields[0] == KeepsCephDataImpact {
				binding.Retained = append(binding.Retained, "Machine/"+fields[1]+" "+fields[2])
			}
		}
	}
	slices.Sort(binding.Retained)
	for _, block := range decided.plan.Blocks {
		if block.Inverse != nil {
			binding.Withdraws = append(binding.Withdraws, withdrawnAccess(block.Inverse.Effects)...)
		}
		for _, impact := range block.Impacts {
			if _, command, found := exportOfImpact(impact); found && command != "" {
				binding.Exports = append(binding.Exports, command)
			}
		}
	}
	binding.Withdraws = append(binding.Withdraws, decided.plan.Withdraws...)
	for machine, method := range frozenRelaxations(decided.plan) {
		if method == Abandon {
			binding.Abandoned = append(binding.Abandoned, "Machine/"+machine)
		}
	}
	slices.Sort(binding.Abandoned)
	binding.Releases, binding.Ends = slices.Clone(decided.releases), decided.settles()
	binding.Attended = decided.widens != nil && len(requiredTokens(decided.plan)) == 0 || attendedRelaxation(s.command.relaxing, decided.plan) || decided.settles() || len(s.command.rollback) != 0
	return binding, nil
}

const KeepsCephDataImpact = "keep-ceph-data"

func (t operationPlan) settles() bool {
	return t.fresh && t.verb == reconciliation.Apply && t.restores != "" && len(t.plan.Blocks) == 0
}

var diskImpacts = []string{"remove-disk", "remove-data-volume", "metadata-clear", "clear-disk", "logical-overwrite", "boot-offline-erase"}

func (t operationPlan) scope() *StagedScope {
	floor := t.floor()
	if t.verb != reconciliation.Destroy || !floor.staged() {
		return nil
	}
	scope := &StagedScope{Floor: string(floor.stage), Clusters: append([]string{}, floor.clusters...), Objects: slices.Clone(floor.objects), Removed: []string{}, Kept: append([]string{}, t.kept...), KeptPowerTargets: []string{}}
	stage := t.stage
	if stage == nil && !t.fresh && staged(t.operation) {
		stage = t.operation.Stage
	}
	if stage != nil {
		for _, target := range stage.KeptPower {
			scope.KeptPowerTargets = append(scope.KeptPowerTargets, "Machine/"+target.Machine+" "+powerWord(target.Power))
		}
	}
	for _, block := range t.plan.Blocks {
		scope.Removed = append(scope.Removed, block.ID)
	}
	return scope
}

type Widening struct {
	Operation    string
	From         string
	FromClusters []string
	FromObjects  []string
}

func (t operationPlan) widening() *Widening {
	if t.widens == nil {
		return nil
	}
	return &Widening{Operation: t.widens.operation, From: string(t.widens.from.stage), FromClusters: append([]string{}, t.widens.from.clusters...), FromObjects: slices.Clone(t.widens.from.objects)}
}

type StagedScope struct {
	Floor            string
	Clusters         []string
	Objects          []string
	Removed          []string
	Kept             []string
	KeptPowerTargets []string
}

func (d decider) decideStaged(ctx context.Context, view View, store decisionRecords, verb reconciliation.Verb, selection reconciliation.Selection, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, attempts map[string]int) (operationPlan, bool, error) {
	if verb == reconciliation.Apply {
		if err := d.admitPreparationCommand(frozen, operation); err != nil {
			return operationPlan{}, true, err
		}
		if trimmed(operation) && d.preparation != nil && d.preparation.Command != string(reconciliation.Apply) {
			return operationPlan{}, true, refuseTrimmed(view.Identity().Name, operation)
		}
		if trimmed(operation) {
			decided, err := d.restoring(ctx, view, store, operation, selection)
			return plannedFrom(decided, operation, states, attempts), true, err
		}
		return operationPlan{}, false, nil
	}
	decided, handled, err := d.stagedDecision(ctx, view, store, operation, frozen, states, attempts)
	if !handled || err != nil {
		return operationPlan{}, handled, err
	}
	decided.requested = d.command.askedFloor()
	return plannedFrom(decided, operation, states, attempts), true, nil
}

func keptOver(ctx context.Context, store recordReader, verb reconciliation.Verb, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) ([]string, error) {
	if verb != reconciliation.Destroy || !staged(operation) {
		return nil, nil
	}
	return keptSteps(ctx, store, operation, frozen, states)
}

func refuseStagedRelaxations(relaxations map[string]string, poweredOff []string, other string) error {
	for _, machine := range slices.Sorted(maps.Keys(relaxations)) {
		if relaxations[machine] == Abandon {
			return engineInputInvalid.Fail("--authorize abandon="+machine+" leaves steps in place, which a staged destroy never does", "repeat without abandon=, "+other)
		}
	}
	if machines := slices.Sorted(slices.Values(poweredOff)); len(machines) != 0 {
		return engineInputInvalid.Fail("--authorize powered-off="+machines[0]+" relaxes the manager retirement of a cluster a whole destroy retires, which a staged destroy never does", "repeat without powered-off=, "+other)
	}
	return nil
}
