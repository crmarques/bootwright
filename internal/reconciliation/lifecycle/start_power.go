package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

// A failed removal's replacement continues it; a destroy of an unfinished apply starts a new flow.
func (s engine) startsFlow(decided operationPlan) bool {
	if !decided.fresh || decided.verb == reconciliation.Destroy && decided.basis.record.Verb == reconciliation.Destroy {
		return false
	}
	if decided.verb == reconciliation.Apply && decided.predecessor != "" && decided.restores == "" && len(decided.plan.Blocks) == 0 {
		return false
	}
	return s.command.completedPreparation == "" || decided.predecessor != s.command.completedPreparation
}

type admissionWorkspace interface {
	AdmitLifecycle(context.Context, string, func(View) error, func(Transaction) error) error
}

// Admission holds the lease without collecting abandoned files until the proof passes.
func (s Service) mutateAdmitted(ctx context.Context, name string, check func(View) error, write func(Transaction) error) error {
	if check == nil {
		return s.workspace.MutateLifecycle(ctx, name, write)
	}
	workspace, ok := s.workspace.(admissionWorkspace)
	if !ok {
		return engineRequestDefect.Fail("the workspace does not support read-only admission under its context lease", "use a build with guarded lifecycle storage")
	}
	return workspace.AdmitLifecycle(ctx, name, check, write)
}

type startTarget struct {
	probe      Probe
	reader     MachineStartPower
	binding    string
	references []string
	contained  bool
	containers []string
	cluster    reconciliation.ObjectRef
	outside    map[string]bool
}

func (s Service) containers(blocks []reconciliation.Block, block reconciliation.Block) ([]string, bool, error) {
	contained, ok := s.capabilityOf(block).(PowerContainment)
	if !ok {
		return nil, false, nil
	}
	host, err := contained.PowerContainer(block)
	if err != nil || host.Object == "" {
		return nil, false, err
	}
	var machines []string
	for _, candidate := range blocks {
		if candidate.Kind != host.Kind || candidate.Object != host.Object {
			continue
		}
		facts, err := s.factsOf(candidate)
		if err != nil {
			return nil, true, err
		}
		machines = append(machines, facts.Machines(NodeOf)...)
	}
	slices.Sort(machines)
	return slices.Compact(machines), true, nil
}

// prepareStart freezes the fleet and identities; native readings share one observer scope under the lease.
func (s engine) prepareStart(ctx context.Context, view View, decided operationPlan, before basis) (func(View) error, error) {
	targets, err := s.startTargets(ctx, view, decided)
	if err != nil || len(targets) == 0 {
		return nil, err
	}
	return s.startProof(ctx, view, decided, before, targets, false), nil
}

func (s engine) previewStart(ctx context.Context, view View, decided operationPlan, before basis) (func(View) error, []string, error) {
	targets, err := s.startTargets(ctx, view, decided)
	if err != nil || len(targets) == 0 {
		return nil, nil, err
	}
	var deferred []string
	for _, target := range targets {
		if !target.contained && len(target.references) != 0 {
			deferred = append(deferred, target.probe.Block.Object)
		}
	}
	readable := make([]startTarget, 0, len(targets))
	for _, target := range targets {
		switch {
		case !target.contained && slices.Contains(deferred, target.probe.Block.Object):
		case target.contained && slices.ContainsFunc(target.containers, func(node string) bool { return slices.Contains(deferred, node) }):
			deferred = append(deferred, target.probe.Block.Object)
		default:
			readable = append(readable, target)
		}
	}
	if len(readable) == 0 {
		return nil, deferred, nil
	}
	return s.startProof(ctx, view, decided, before, readable, false), deferred, nil
}

func (s engine) startTargets(ctx context.Context, view View, decided operationPlan) ([]startTarget, error) {
	if !s.startsFlow(decided) {
		return nil, nil
	}
	if decided.verb == reconciliation.Destroy {
		if err := survivorRefusal(decided.plan.Blocks, decided.phases.survivors); err != nil {
			return nil, err
		}
	}
	blocks := decided.entry
	if len(blocks) == 0 {
		return nil, nil
	}
	store := s.store(view)
	held, err := startOwners(ctx, store, decided)
	if err != nil {
		return nil, err
	}
	owned, presents := held.owners(), held.presenting()
	if decided.verb == reconciliation.Destroy || decided.restores != "" {
		presents = decided.presents
	}
	targets := make([]startTarget, 0, len(blocks))
	known, managed, err := s.containment(ctx, view, decided, blocks)
	if err != nil {
		return nil, err
	}
	for _, block := range blocks {
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		reader, ok := capability.(MachineStartPower)
		if !ok {
			return nil, startPowerRefused.Fail("no power reader is available for Machine/"+block.Object, "use a build that can prove this machine's native power state")
		}
		target := startTarget{reader: reader, probe: Probe{Admission: true, Context: view.Identity().Name, Block: block}}
		if target.containers, target.contained, err = s.containers(known, block); err != nil || target.contained {
			if err != nil {
				return nil, err
			}
			target.cluster, _ = s.capabilityOf(block).(PowerContainment).PowerContainer(block)
			target.outside = map[string]bool{}
			for _, node := range target.containers {
				target.outside[node] = !managed[node]
			}
			targets = append(targets, target)
			continue
		}
		if target.references, err = reader.StartPowerSecrets(block); err != nil {
			return nil, err
		}
		if owner, _, found := owned.of(block.ID); found {
			target.binding = presents.of(block.ID)
			target.probe.ApplyOperation = owner.operation.ID
			if target.probe.PreviousEvidence, err = previousBlockEvidence(ctx, store, owner.operation.ID, block.ID); err != nil {
				return nil, err
			}
			if target.probe.ApplyProved, target.probe.ApplyPreparations, err = s.applyRecords(ctx, store, owner.operation.ID, block.ID); err != nil {
				return nil, err
			}
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func (s engine) startProof(ctx context.Context, view View, decided operationPlan, before basis, targets []startTarget, advisory bool) func(View) error {
	identity := view.Identity()
	clusters, err := s.preparedClusters(ctx, view, decided)
	return func(current View) error {
		if err != nil {
			return err
		}
		refuse := func(latest basis) error { return s.contextChanged(decided, before, latest) }
		if _, _, _, err := s.verifyBasis(ctx, s.store(current), before, refuse); err != nil {
			return err
		}
		if current.Identity() != identity || decided.basis.input != "" && inputDigest(current) != decided.basis.input {
			return engineInputMoved.Fail("the input changed before machine power admission", "repeat "+contextCommand(identity.Name, string(decided.verb), invocationFlags(decided.floor(), reconciliation.Selection{}, nil)...))
		}
		located, err := s.locateRuntime(ctx, false)
		if err != nil {
			if advisory {
				return ctx.Err()
			}
			return err
		}
		entered := false
		runtimeErr := s.withPython(ctx, located, func(launch prerequisites.PythonLaunch) error {
			scoped := func(blocked []string) string {
				return scopedInstall(identity.Name, decided, blocked, clusters, s.keepsStep(ctx, current, decided, clusters))
			}
			entered = true
			return s.proveStartPower(ctx, identity.Name, decided, targets, launch, scoped, advisory)
		})
		if advisory && !entered {
			return ctx.Err()
		}
		return runtimeErr
	}
}

type leasedReadWorkspace interface {
	ReadLifecycleUnderLease(context.Context, string, func(View) error) error
}

// A known live target refuses early. The final proof handles unavailable readings.
func (s engine) adviseStartPower(ctx context.Context, identity ContextIdentity, decided operationPlan) error {
	if !s.startsFlow(decided) || len(decided.entry) == 0 {
		return nil
	}
	workspace, ok := s.workspace.(leasedReadWorkspace)
	if !ok {
		return nil
	}
	return workspace.ReadLifecycleUnderLease(ctx, identity.Name, func(view View) error {
		if view.Identity() != identity {
			return engineInputMoved.Fail("the context changed before machine power admission", "repeat the command for this context")
		}
		targets, err := s.startTargets(ctx, view, decided)
		if err != nil {
			return err
		}
		targets = slices.DeleteFunc(targets, func(target startTarget) bool {
			return target.contained || len(target.references) == 0
		})
		if len(targets) == 0 {
			return nil
		}
		return s.startProof(ctx, view, decided, decided.basis, targets, true)(view)
	})
}

type startReading struct {
	event ProgressEvent
	power Quiescence
	err   error
}

func nativeStartTargets(targets []startTarget) []int {
	var native []int
	for index, target := range targets {
		if !target.contained {
			native = append(native, index)
		}
	}
	return native
}

func (s engine) readNativeStartPower(ctx context.Context, targets []startTarget, launch prerequisites.PythonLaunch, rebinds []string, advisory bool) []startReading {
	native := nativeStartTargets(targets)
	finished := make(chan startReading, max(1, min(s.concurrency(), len(native))))
	readings := make([]startReading, len(targets))
	next, running, failed := 0, 0, false
	for {
		for running < cap(finished) && next < len(native) && !failed && ctx.Err() == nil {
			target := targets[native[next]]
			event := ProgressEvent{Phase: CheckPhase, Block: "start-power-" + target.probe.Block.ID, Position: native[next] + 1, Total: len(targets),
				Description: "prove Machine/" + target.probe.Block.Object + " is powered off, changing nothing", Status: "running"}
			if !advisory {
				s.report(ctx, event)
			}
			go func() {
				power, err := s.readStartPower(ctx, target, launch, rebinds)
				finished <- startReading{event: event, power: power, err: err}
			}()
			next++
			running++
		}
		if running == 0 {
			break
		}
		reading := <-finished
		running--
		failed = failed || !advisory && reading.err != nil
		reading.event.Status = "ok"
		if reading.err != nil || !reading.power.Settled() {
			reading.event.Status = "failed"
		}
		if !advisory {
			s.report(ctx, reading.event)
		}
		readings[reading.event.Position-1] = reading
	}

	return readings
}

func (s engine) proveStartPower(ctx context.Context, name string, decided operationPlan, targets []startTarget, launch prerequisites.PythonLaunch, scoped func([]string) string, advisory bool) error {
	if s.options.BeginInvocation != nil {
		var release func()
		ctx, release = s.options.BeginInvocation(ctx)
		defer release()
	}

	readings := s.readNativeStartPower(ctx, targets, launch, decided.rebinds, advisory)

	if err := ctx.Err(); err != nil {
		return err
	}
	for _, reading := range readings {
		if !advisory && reading.err != nil {
			return reading.err
		}
	}
	for index, target := range targets {
		if !target.contained {
			continue
		}
		event := ProgressEvent{Phase: CheckPhase, Block: "start-power-" + target.probe.Block.ID, Position: index + 1, Total: len(targets),
			Description: "prove Machine/" + target.probe.Block.Object + " is powered off by its host cluster's node Machines, changing nothing", Status: "ok"}
		readings[index] = startReading{event: event, power: containedPower(target, targets, readings)}
		if !readings[index].power.Settled() {
			event.Status = "failed"
		}
		s.report(ctx, event)
	}
	var remedies, machines []string
	blocked := map[string][]string{}
	unproved := false
	for i, reading := range readings {
		q := reading.power
		if q.Settled() || advisory && (reading.err != nil || q.State != Live) {
			continue
		}
		machine := targets[i].probe.Block.Object
		site := decided.sites[machine]
		blocked[site] = append(blocked[site], "Machine/"+machine+" ("+q.Reason+")")
		machines = append(machines, machine)
		if q.State == Live && q.Stop != "" {
			remedies = append(remedies, q.Stop)
		}
		unproved = unproved || q.State != Live
		if q.Remedy != "" && !slices.Contains(remedies, q.Remedy) {
			remedies = append(remedies, q.Remedy)
		}
	}
	if len(blocked) != 0 {
		remedies = append(remedies, "prove the named machines powered off or absent and repeat "+s.startPowerRepeat(name, decided))
		if unproved {
			remedies = append(remedies, unprovedPowerExit(name))
		}
		if exit := scoped(machines); exit != "" {
			remedies = append(remedies, exit)
		}
		var groups []string
		for _, site := range slices.Sorted(maps.Keys(blocked)) {
			group := strings.Join(blocked[site], ", ")
			if site != "" {
				group = "site " + site + ": " + group
			}
			groups = append(groups, group)
		}
		return startPowerRefused.Fail("cannot start "+string(decided.verb)+": "+strings.Join(groups, ", "), strings.Join(remedies, "; "))
	}
	return nil
}

// containedPower is off only when every host node Machine read off in this round.
func containedPower(target startTarget, targets []startTarget, readings []startReading) Quiescence {
	cluster := target.cluster.Kind + "/" + target.cluster.Object
	if len(target.containers) == 0 {
		return Quiescence{State: Unproved, Reason: "no node Machine of its host cluster is known to prove it off", Remedy: "declare the node Machines of " + cluster}
	}
	for _, machine := range target.containers {
		if target.outside[machine] {
			return Quiescence{State: Unproved, Reason: "its host cluster's node Machine/" + machine + " is not a managed Machine of this context, so nothing proves it off",
				Remedy: "declare Machine/" + machine + " as a managed Machine of this context, or correct the nodes of " + cluster}
		}
		index := slices.IndexFunc(targets, func(node startTarget) bool { return !node.contained && node.probe.Block.Object == machine })
		if index < 0 || !readings[index].power.Settled() {
			return Quiescence{State: Unproved, Reason: "its host cluster's node Machine/" + machine + " was not proved off in this check"}
		}
	}
	return Quiescence{State: Quiescent, Reason: "every node Machine of its host cluster is proved off"}
}

func (s engine) startPowerRepeat(name string, decided operationPlan) string {
	if prep := decided.removed().Preparation; decided.verb == reconciliation.Apply && prep != nil && prep.Command != string(reconciliation.Apply) {
		return preparationScopeCommand(name, *prep)
	}
	tokens := authorizing(decided.authorizationPlan())
	for _, secret := range decided.rebinds {
		tokens = append(tokens, "--authorize", RebindAuthorization+secret)
	}
	return s.preparationRetry(name, contextCommand(name, string(decided.verb), invocationFlags(decided.floor(), decided.selection, tokens)...))
}

func unprovedPowerExit(name string) string {
	return "a Machine that can never answer again leaves only " + lostBindingExit(name) + ", which abandons every effect this context owns"
}

func (s Service) powerTargets(decided operationPlan) ([]reconciliation.Block, error) {
	plan := decided.removed()
	if decided.restores != "" {
		plan = decided.plan
	}
	var blocks []reconciliation.Block
	needOff := decided.verb == reconciliation.Destroy
	off := offNeeds(plan)
	if decided.verb == reconciliation.Apply && decided.predecessor != "" && decided.restores == "" && decided.plan.Preparation == nil {
		var err error
		off, err = addedOffNeeds(decided.plan)
		if err != nil {
			return nil, err
		}
		needOff = true
	}
	for _, block := range plan.Blocks {
		if err := s.misLinked(block); err != nil {
			return nil, err
		}
		if link, _ := s.ownHost(block); s.realizes(block) && (!needOff || off[link.Machine]) {
			blocks = append(blocks, block)
		}
	}
	if decided.restores == "" {
		return blocks, nil
	}
	needs, err := s.reachTable(decided.lineagePlan, decided.plan, false)
	if err != nil {
		return nil, err
	}
	for _, need := range needs {
		if !slices.Contains(decided.running, need.Machine) && !slices.ContainsFunc(blocks, func(held reconciliation.Block) bool { return held.ID == need.Block.ID }) {
			blocks = append(blocks, need.Block)
		}
	}
	return blocks, nil
}

func addedOffNeeds(added reconciliation.Plan) (map[string]bool, error) {
	off := map[string]bool{}
	for _, block := range added.Blocks {
		column, err := frozenColumn(block)
		if err != nil {
			return nil, err
		}
		for _, row := range column {
			if row.Power == reconciliation.PowerOff {
				off[row.Machine] = true
			}
		}
	}
	return off, nil
}

type reachNeed struct {
	Machine string
	Block   reconciliation.Block
	For     []string
}

func (s Service) reachTable(lineage, added reconciliation.Plan, running bool) ([]reachNeed, error) {
	var needs []reachNeed
	for _, step := range added.Blocks {
		block, found := lineage.Block(step.ID)
		if !found {
			continue
		}
		reached := reachedBy
		if running {
			reached = startedFor
		}
		machines, err := reached(block)
		if err != nil {
			return nil, err
		}
		for _, machine := range machines {
			for _, kept := range lineage.Blocks {
				if !s.realizes(kept) || !s.stepOf(kept, machine) {
					continue
				}
				if _, readded := added.Block(kept.ID); readded {
					continue
				}
				index := slices.IndexFunc(needs, func(need reachNeed) bool { return need.Block.ID == kept.ID })
				if index < 0 {
					needs = append(needs, reachNeed{Machine: machine, Block: kept})
					index = len(needs) - 1
				}
				needs[index].For = append(needs[index].For, block.ID)
			}
		}
	}
	slices.SortFunc(needs, func(a, b reachNeed) int { return strings.Compare(a.Machine, b.Machine) })
	return needs, nil
}

func (s Service) powersOn(decided operationPlan) ([]string, error) {
	if decided.verb != reconciliation.Apply || decided.predecessor == "" && (decided.fresh || decided.operation.Predecessor == "") {
		return nil, nil
	}
	needs, err := s.reachTable(decided.lineagePlan, decided.plan, true)
	var lines []string
	for _, need := range needs {
		steps := slices.DeleteFunc(need.For, func(step string) bool { return decided.states.Of(step) == reconciliation.BlockDone })
		if len(steps) != 0 {
			lines = append(lines, "Machine/"+need.Machine+" for "+strings.Join(steps, ", "))
		}
	}
	return lines, err
}

func startOwners(ctx context.Context, store recordReader, decided operationPlan) (lineage, error) {
	source := decided.source
	if source == "" {
		source = decided.predecessor
	}
	switch {
	case decided.restores != "":
		removal, err := store.ReadOperation(ctx, decided.restores)
		if err != nil {
			return nil, err
		}
		return restoredLineage(ctx, store, removal)
	case source != "":
		return sourceLineage(ctx, store, source)
	}
	return nil, nil
}

func (s engine) entryTargets(ctx context.Context, view View, decided operationPlan) ([]reconciliation.Block, error) {
	if !s.startsFlow(decided) {
		return nil, nil
	}
	blocks, err := s.powerTargets(decided)
	if err != nil {
		return nil, err
	}
	if blocks, err = s.intentTargets(ctx, view, decided, blocks); err != nil {
		return nil, err
	}
	prep := decided.removed().Preparation
	if decided.verb == reconciliation.Apply && prep != nil && prep.Command != string(reconciliation.Apply) {
		return slices.DeleteFunc(blocks, func(block reconciliation.Block) bool { return !slices.Contains(prep.Targets, block.Object) }), nil
	}
	if decided.verb != reconciliation.Apply || decided.restores != "" || prep == nil {
		return blocks, nil
	}
	// Automatic discovery's frozen plan can select fewer machines than its installation admits.
	fleet, err := s.fleetBlocks(ctx, view, func(_ CapabilityBinding, bound Capability) bool { _, reads := bound.(MachineStartPower); return reads })
	if err != nil {
		return nil, err
	}
	unread, err := s.unreadFleet(ctx, view, decided, prep.Targets)
	return slices.DeleteFunc(fleet, func(block reconciliation.Block) bool { return !s.realizes(block) || unread[block.Object] }), err
}

func automaticPreparation(decided operationPlan) bool {
	prep := decided.removed().Preparation
	return decided.verb == reconciliation.Apply && decided.restores == "" && prep != nil && prep.Command == string(reconciliation.Apply)
}

// containment returns the blocks a contained target's host cluster is found among, the full fleet's an automatic preparation's included, and the managed Machines.
func (s Service) containment(ctx context.Context, view View, decided operationPlan, blocks []reconciliation.Block) ([]reconciliation.Block, map[string]bool, error) {
	known := append(slices.Clone(decided.plan.Blocks), decided.lineagePlan.Blocks...)
	managed := map[string]bool{}
	targets, err := s.powerTargets(decided)
	if err != nil {
		return nil, nil, err
	}
	var kinds []string
	for _, block := range append(targets, blocks...) {
		managed[block.Object] = true
		if contained, ok := s.capabilityOf(block).(PowerContainment); ok {
			if cluster, err := contained.PowerContainer(block); err != nil {
				return nil, nil, err
			} else if cluster.Kind != "" {
				kinds = append(kinds, cluster.Kind)
			}
		}
	}
	if len(kinds) == 0 || !automaticPreparation(decided) {
		return known, managed, nil
	}
	fleet, err := s.fleetBlocks(ctx, view, func(binding CapabilityBinding, bound Capability) bool {
		_, reads := bound.(MachineStartPower)
		return !reads && slices.Contains(kinds, binding.Kind)
	})
	return append(known, fleet...), managed, err
}

func (s Service) fleetBlocks(ctx context.Context, view View, keep func(CapabilityBinding, Capability) bool) ([]reconciliation.Block, error) {
	state, err := s.compile(ctx, view)
	if err != nil {
		return nil, err
	}
	controller, err := controllerMachine(state)
	if err != nil {
		return nil, err
	}
	input := s.planInput(view, state, controller, nil)
	var blocks []reconciliation.Block
	for _, bound := range s.capabilities.Bindings() {
		capability, ok := s.capabilities.Resolve(bound.Kind, bound.Implementation)
		if !ok {
			return nil, planCapabilityMissing.Fail("a machine implementation cannot be resolved", "")
		}
		if !keep(bound, capability) {
			continue
		}
		contribution, err := capability.Plan(ctx, input)
		if err != nil {
			return nil, err
		}
		for _, definition := range contribution.Definitions {
			digest, err := reconciliation.RequestDigest(definition)
			if err != nil {
				return nil, err
			}
			blocks = append(blocks, reconciliation.Block{BlockDefinition: definition, RequestDigest: digest})
		}
	}
	return blocks, nil
}

func (s Service) readStartPower(ctx context.Context, target startTarget, launch prerequisites.PythonLaunch, rebinds []string) (Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return Quiescence{}, err
	}
	probe := target.probe
	probe.Launch = launch
	material := map[string]secrets.Material{}
	defer clearMaterial(material)
	if len(target.references) != 0 && probe.ApplyOperation != "" {
		if target.binding == "" {
			return Quiescence{}, startPowerRefused.Fail("the owning apply has no credential binding for Machine/"+probe.Block.Object, "")
		}
		bound, err := s.binder.Reopen(ctx, custody.BindingRequest{ContextName: probe.Context, BindingID: target.binding})
		if err != nil {
			return Quiescence{}, err
		}
		for _, value := range bound {
			name := value.Version.Declaration.Name
			if slices.Contains(target.references, name) && !slices.Contains(rebinds, name) {
				material[name] = value.Material
			} else {
				value.Material.Clear()
			}
		}
	}
	material, err := LentMaterial(s.capabilityOf(probe.Block), probe.Block, ConsumeStartPower, material)
	if err != nil {
		return Quiescence{}, err
	}
	defer clearMaterial(material)
	var current []string
	for _, name := range target.references {
		if probe.ApplyOperation == "" || slices.Contains(rebinds, name) {
			current = append(current, name)
		} else if _, found := material[name]; !found {
			return Quiescence{}, startPowerRefused.Fail("the owning apply did not bind the required access for Machine/"+probe.Block.Object, "restore its frozen credentials")
		}
	}
	borrowed, err := s.lend(ctx, probe.Context, current)
	if err != nil {
		return Quiescence{}, err
	}
	defer clearMaterial(borrowed)
	rebound, err := LentMaterial(s.capabilityOf(probe.Block), probe.Block, ConsumeStartPower, borrowed)
	if err != nil {
		return Quiescence{}, err
	}
	for name, value := range rebound {
		material[name] = value
	}
	probe.Material = material
	return target.reader.StartPower(ctx, probe)
}

func (s engine) startFor(ctx context.Context, identity ContextIdentity, decided operationPlan) (func(View) error, error) {
	var check func(View) error
	err := s.workspace.ReadLifecycle(ctx, identity.Name, func(view View) error {
		if review := decided.review.check(decided.verb, nil); review != nil {
			if err := review(view); err != nil {
				return err
			}
		}
		if view.Identity() != identity {
			return engineInputMoved.Fail("the context changed before machine power admission", "repeat the command for this context")
		}
		var err error
		check, err = s.prepareStart(ctx, view, decided, decided.basis)
		return err
	})
	return check, err
}

func (s engine) startAfterFinalization(ctx context.Context, identity ContextIdentity, verb reconciliation.Verb, selection reconciliation.Selection, scope *reconciliation.PreparationScope, marked operationPlan) (func(View) error, error) {
	var check func(View) error
	err := s.workspace.ReadLifecycle(ctx, identity.Name, func(view View) error {
		if view.Identity() != identity {
			return engineInputMoved.Fail("the context changed before machine power admission", "repeat the command for this context")
		}
		next, err := s.decider(scope).afterFinalization(ctx, view, verb, selection, marked)
		if err != nil {
			return nil
		} // The invocation will only recover the completed record.
		check, err = s.prepareStart(ctx, view, next, marked.basis)
		return err
	})
	return check, err
}

func (s engine) finishBeforeStart(ctx context.Context, identity ContextIdentity, marked operationPlan, selection reconciliation.Selection, check func(View) error) (*OperationResult, error) {
	if err := s.finalizeRecovery(ctx, identity.Name, marked, check); err != nil {
		return nil, err
	}
	next := marked.verb
	marked.verb = marked.operation.Verb
	result := settled(identity, marked, RecoveredBeforeStart)
	result.Receipt.Next = string(next)
	result.NextCommand = s.preparationRetry(identity.Name, contextCommand(identity.Name, "apply --dry-run", invocationFlags(stagedFloor{}, selection, nil)...), "--dry-run")
	return result, nil
}

func (s engine) intentTargets(ctx context.Context, view View, decided operationPlan, blocks []reconciliation.Block) ([]reconciliation.Block, error) {
	if view == nil {
		return blocks, nil
	}
	recorded, err := s.store(view).ReadPowerIntents(ctx)
	if err != nil {
		return nil, err
	}
	abandoned := frozenLoci(decided.plan)
	for _, intent := range recorded.Intents {
		if slices.Contains(abandoned[intent.Machine], Abandon) || slices.ContainsFunc(blocks, func(block reconciliation.Block) bool { return block.Object == intent.Machine }) {
			continue
		}
		index := slices.IndexFunc(decided.plan.Blocks, func(block reconciliation.Block) bool { return block.ID == intent.Block })
		known := decided.plan.Blocks
		if index < 0 {
			index, known = slices.IndexFunc(decided.lineagePlan.Blocks, func(block reconciliation.Block) bool { return block.ID == intent.Block }), decided.lineagePlan.Blocks
		}
		if index < 0 || known[index].Object != intent.Machine {
			return nil, startPowerRefused.Fail("operation "+intent.Operation+" started Machine/"+intent.Machine+" for the step "+intent.Step+
				" and left its power intent open, and this context's records no longer identify that Machine",
				"stop Machine/"+intent.Machine+" outside Bootwright, then delete the context with "+lostBindingExit(view.Identity().Name))
		}
		blocks = append(blocks, known[index])
	}
	return blocks, nil
}
