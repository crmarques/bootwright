package lifecycle

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/fanout"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// Each gate is one step, and the blocks it covers are that step's sub-steps, so
// a removal of any size settles each proof as one row and the rows that follow
// are the plan's effects alone.
const (
	quiescenceCheck            = "quiescence"
	quiescenceCheckDescription = "prove nothing this removal takes back is still in use"
	resolutionCheck            = "resolution"
	resolutionCheckDescription = "prove the outcome of every effect this removal takes back"
)

// proveRemovable settles source evidence under the exclusive lock before any inverse starts.
func (s engine) proveRemovable(ctx context.Context, tx Transaction, store OperationStore, approved approved, decided operationPlan, material stepMaterial) (map[string]error, error) {
	name := tx.Identity().Name
	replaced, frozen, states, err := s.verifyBasis(ctx, store, decided.basis, func(basis) error {
		return enginePlanMoved.Fail(
			"the operation this removal was planned from is no longer the one the context holds",
			"repeat "+contextCommand(name, string(reconciliation.Destroy), invocationFlags(decided.floor(), reconciliation.Selection{}, nil)...)+" to plan it from the operation the context holds now")
	})
	if err != nil {
		return nil, err
	}
	if !decided.fresh {
		if err := s.verifyContinuation(ctx, tx, replaced, decided.executionProof, &approved); err != nil {
			return nil, err
		}
	}
	var members []lineageMember
	if decided.fresh {
		members, err = resolutionMembers(ctx, store, lineageMember{operation: replaced, plan: frozen, states: states})
		if err != nil {
			return nil, err
		}
	}
	if len(replaced.DeferredSourceProofs) != 0 {
		member, err := readDeferredSource(ctx, store, replaced)
		if err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	abandoned := abandonedBlocks(decided.plan)
	declared, faulted := 0, false
	for _, member := range members {
		declared += len(member.unproved(abandoned))
		faulted = faulted || member.operation.LogFault
	}
	if declared == 0 && !faulted {
		return nil, nil
	}
	reporter := &resolutionProgress{report: s.report, declared: declared}
	observer := s
	observer.options.Progress = reporter
	deferred := map[string]error{}
	for _, member := range members {
		settled, err := observer.resolveMember(ctx, tx, store, approved, decided, material, member, abandoned)
		if err != nil {
			return nil, err
		}
		if settled.fault == nil && len(settled.left) == 0 {
			continue
		}
		if s.command.keepGoing && ctx.Err() == nil && canDeferSourceProof(decided, member, settled) {
			for _, id := range settled.left {
				deferred[id] = settled.causes[id]
			}
			continue
		}
		s.reportResolution(ctx, ProgressEvent{Status: "unknown"})
		var unresolved error
		if len(settled.left) != 0 {
			outcome := "no new cleanup started"
			if decided.fresh {
				outcome = "it registered nothing"
			}
			unresolved = destroyUnprovedEffects.Fail(
				"this removal cannot prove what these effects left behind, so "+outcome+": "+strings.Join(settled.left, ", "),
				"do what the diagnostic of each reports, then repeat "+contextCommand(name, string(reconciliation.Destroy), invocationFlags(decided.floor(), reconciliation.Selection{}, authorizingUnfixed(decided.plan))...)+
					s.abandonExit(name, decided.floor(), decided.plan, settled.left))
		}
		return nil, withCause(settled.fault, withCause(settled.cause, unresolved))
	}
	if declared != 0 {
		status := "ok"
		if len(deferred) != 0 {
			status = "unknown"
		}
		s.reportResolution(ctx, ProgressEvent{Status: status})
	}
	return deferred, nil
}

func canDeferSourceProof(decided operationPlan, member lineageMember, settled memberResolution) bool {
	if settled.fault != nil || member.operation.Verb != reconciliation.Apply || member.operation.ID != decided.source ||
		len(decided.phases.preStop) != 0 || len(decided.phases.effects) != 0 || len(abandonedBlocks(decided.plan)) != 0 {
		return false
	}
	for _, retired := range decided.phases.retired {
		if retired {
			return false
		}
	}
	for _, id := range settled.left {
		if decided.basis.record.Verb == reconciliation.Destroy && decided.basis.blocks[id] != reconciliation.BlockPending {
			return false
		}
		block, found := decided.plan.Block(id)
		if !found || len(block.Dependencies) != 0 || diagnostics.ConfinementOf(settled.causes[id]) != diagnostics.ConfinementTargetAccess {
			return false
		}
	}
	return true
}

// abandonExit names, after a refusal's remedy, the abandonment that would let
// this removal leave every effect it cannot prove in place, when each one's
// capability offers it and no other relaxation of the plan names its Machine.
func (s Service) abandonExit(contextName string, floor stagedFloor, plan reconciliation.Plan, left []string) string {
	if floor.staged() {
		return ""
	}
	methods := frozenRelaxations(plan)
	added := map[string]string{}
	for _, id := range left {
		block, found := plan.Block(id)
		if !found {
			return ""
		}
		capability, resolved := s.capabilities.Resolve(block.Kind, block.Implementation)
		loci, offers := capability.(RemovalLoci)
		if !resolved || !offers {
			return ""
		}
		if hosted, offers := capability.(HostedAbandonment); offers {
			if host, guest, err := hosted.AbandonHost(block); err != nil || guest && (host == "" || methods[host] != Abandon) {
				return ""
			}
		}
		at := slices.IndexFunc(loci.Loci(block), func(locus Locus) bool {
			return !locus.GuardsOthers && slices.Contains(locus.Methods, Abandon) && methods[locus.Machine] == ""
		})
		if at < 0 {
			return ""
		}
		added[loci.Loci(block)[at].Machine] = Abandon
	}
	if len(added) == 0 {
		return ""
	}
	return "; or, to leave what they left in place unmanaged, review " +
		contextCommand(contextName, string(reconciliation.Destroy)+" --dry-run", slices.Concat(relaxationFlags(frozenRelaxations(plan)), relaxationFlags(added), poweredOffFlags(frozenPoweredOff(plan)), unregisteredFlags(plan))...) +
		" and run " + contextCommand(contextName, string(reconciliation.Destroy), append(authorizingUnfixed(plan), relaxationFlags(added)...)...)
}

type memberResolution struct {
	left         []string
	fault, cause error
	causes       map[string]error
}

func (s engine) resolveMember(ctx context.Context, tx Transaction, store OperationStore, approved approved, decided operationPlan, material stepMaterial, member lineageMember, abandoned map[string]bool) (memberResolution, error) {
	replaced := member.operation
	frozen, states := member.record()
	unproved := member.unproved(abandoned)
	if len(unproved) == 0 && !replaced.LogFault {
		return memberResolution{}, nil
	}
	replaced, log, err := restore(ctx, store, replaced)
	if err != nil {
		return memberResolution{}, err
	}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	logging := newLogBoundary(store, replaced.ID, cancel)
	defer logging.close(ctx, log)
	if len(unproved) == 0 {
		return memberResolution{}, nil
	}
	// A failed apply may hold a running block in place of the failed one it was
	// retrying, and a resolution may prove that block done. The apply first
	// takes the state its blocks give it, as a retry first records it running,
	// so a removal stopped before it records what it resolved never leaves a
	// failed apply that no block accounts for.
	if replaced.Verb == reconciliation.Apply && replaced.State == reconciliation.OperationFailed {
		if err := s.recordFromBlocks(ctx, tx, store, replaced, frozen, states); err != nil {
			return memberResolution{}, err
		}
	}
	// An apply's block its own observation proves completed is resolved done,
	// with what it produced captured before any inverse runs (D123); any other
	// is resolved by this removal's own check (D119), which proves what it
	// takes back is this context's own, or absent, rather than that the apply's
	// frozen request was realized.
	removal, phases := replaced.Verb == reconciliation.Apply, decided.replacedPhases
	if removal {
		phases = removalPhases{}
	}
	var removalPlan *reconciliation.Plan
	if removal {
		removalPlan = &decided.plan
	}
	run := invocation{tx: tx, store: store, approved: approved, boundary: logging, operation: replaced, plan: frozen, material: material, abandoned: abandoned, unregistered: frozenUnregistered(decided.plan), floor: decided.floor()}
	run.repeat = contextCommand(tx.Identity().Name, string(reconciliation.Destroy), invocationFlags(decided.floor(), reconciliation.Selection{}, authorizingUnfixed(decided.plan))...)
	causes, cause := s.observe(work, run, phases, states, removalPlan, decided.phases)
	logging.close(ctx, log)
	if err := s.recordFromBlocks(recordingContext(ctx), tx, store, replaced, frozen, states); err != nil {
		return memberResolution{}, err
	}
	// A log fault refuses the removal even when every observation proved its
	// block, because the removal's own effects would follow.
	return memberResolution{left: member.unproved(abandoned), fault: logging.err(), cause: cause, causes: causes}, nil
}

func unprovedOutside(plan reconciliation.Plan, states reconciliation.BlockStates, abandoned map[string]bool) []string {
	return slices.DeleteFunc(unprovedBlocks(plan, states), func(id string) bool { return abandoned[id] })
}

// recordFromBlocks publishes the state the replaced operation's blocks give it.
// After the resolutions it records what they proved, so its durable state
// matches its blocks whether or not this removal goes on to register. A later
// invocation then takes the ordinary road instead of observing the same
// effects again.
func (s Service) recordFromBlocks(ctx context.Context, tx Transaction, store OperationStore, replaced operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) error {
	ordered := make([]reconciliation.BlockState, 0, len(frozen.Blocks))
	for _, block := range frozen.Blocks {
		ordered = append(ordered, states.Of(block.ID))
	}
	next, err := reconciliation.NextOperationState(ordered, reconciliation.NotPaused)
	if err != nil {
		return err
	}
	// Read again, because a log fault the resolutions latched rewrote the
	// record, and replacing it from the earlier read would clear the fault.
	current, err := store.ReadOperation(ctx, replaced.ID)
	if err != nil {
		return err
	}
	// A completed apply stays done, so the next removal still covers its whole plan.
	if next == current.State || current.Verb == reconciliation.Apply && current.State == reconciliation.OperationDone {
		return nil
	}
	current.State = next
	if err := store.UpdateOperation(ctx, current); err != nil {
		return err
	}
	index, err := store.Index(ctx)
	if err != nil || index.Current != current.ID {
		return err
	}
	if trimmed(current) {
		return s.completeStaged(ctx, tx, store, current)
	}
	return s.publishRecordedEvidence(ctx, tx, current)
}

// unprovedBlocks names every block of a plan whose effect has no proved
// outcome, in frozen order.
func unprovedBlocks(plan reconciliation.Plan, states reconciliation.BlockStates) []string {
	var found []string
	for _, block := range plan.Blocks {
		if unproved(states.Of(block.ID)) {
			found = append(found, block.ID)
		}
	}
	return found
}

// resolutionProgress reports the resolutions a removal performs as one check
// row whose sub-steps are the blocks it proves, which is how a proof that
// precedes every effect reports. The engine observes blocks concurrently, so
// what it counts is guarded.
type resolutionProgress struct {
	report   func(context.Context, ProgressEvent)
	declared int
	mutex    sync.Mutex
	settled  map[string]bool
}

func (p *resolutionProgress) ReportProgress(ctx context.Context, event ProgressEvent) {
	if event.Block == "" {
		return
	}
	p.mutex.Lock()
	if event.Status != "running" {
		if p.settled == nil {
			p.settled = map[string]bool{}
		}
		p.settled[event.Block] = true
	}
	completed := len(p.settled)
	p.mutex.Unlock()
	p.report(ctx, ProgressEvent{
		Phase: CheckPhase, Block: resolutionCheck, Description: resolutionCheckDescription,
		Group: event.Block, Detail: event.Description, Status: "running",
		Completed: completed, Declared: p.declared,
	})
}

func (p *resolutionProgress) ReportLogLocation(context.Context, LogLocation) {}

// reportResolution settles the resolution proof as one row. It runs before the
// operation exists, so it belongs to no block and counts against no frozen
// total.
func (s Service) reportResolution(ctx context.Context, event ProgressEvent) {
	event.Phase, event.Block, event.Description = CheckPhase, resolutionCheck, resolutionCheckDescription
	s.report(ctx, event)
}

// proveQuiescent observes the blocks assigned to one removal boundary and
// refuses while any is still in use. Every block is probed rather than the first
// live one alone, so an operator is told everything to stop instead of
// discovering the next obstacle each time they repeat the command. A probe
// that cannot read its target refuses as not proved idle, because an
// environment that cannot prove it is idle is never assumed to be.
func (s engine) proveQuiescent(ctx context.Context, store OperationStore, contextName string, floor stagedFloor, stage *operationstore.Stage, approved approved, plan reconciliation.Plan, phases removalPhases, material stepMaterial, held lineage, skip map[string]bool) error {
	var found gateFindings
	exact := contextCommand(contextName, string(reconciliation.Destroy), invocationFlags(floor, reconciliation.Selection{}, authorizingUnfixed(plan))...)
	blocks := slices.DeleteFunc(slices.Clone(plan.Blocks), func(block reconciliation.Block) bool { return skip[block.ID] })
	if err := survivorRefusal(blocks, phases.survivors); err != nil {
		s.reportCheck(ctx, ProgressEvent{Status: "failed"})
		return err
	}
	err := s.withPython(ctx, approved, func(launch prerequisites.PythonLaunch) error {
		settled := 0
		outcomes := fanout.Run(ctx, fanout.Options[reconciliation.Block, Quiescence]{
			Limit: s.concurrency(), Capacity: s.ThrottleCapacity,
			Key: func(block reconciliation.Block) string { return block.Throttle },
			Settled: func(index int, _ fanout.Outcome[Quiescence]) {
				settled++
				s.reportCheck(ctx, ProgressEvent{
					Group: blocks[index].ID, Detail: blocks[index].Kind + "/" + blocks[index].Object, Status: "running",
					Completed: settled, Declared: len(blocks),
				})
			},
		}, blocks, func(ctx context.Context, block reconciliation.Block) (Quiescence, error) {
			return s.probeQuiescent(ctx, store, contextName, plan, stage, phases, material, held, launch, block)
		})
		if err := fanout.FirstError(outcomes); err != nil {
			return err
		}
		for index, outcome := range outcomes {
			found.add(blocks[index], outcome.Value, exact)
		}
		return nil
	})
	if err != nil {
		// A probe that never answered leaves the gate nothing to claim.
		s.reportCheck(ctx, ProgressEvent{Status: "unknown"})
		return err
	}
	if found.empty() {
		s.reportCheck(ctx, ProgressEvent{Status: "ok"})
		return nil
	}
	s.reportCheck(ctx, ProgressEvent{Status: "failed"})
	return found.refusal(contextName, exact)
}

type gateFindings struct {
	live, unread, refused, stops, remedies []string
	generic, bare, unproved, mixed         bool
	byDesign                               diagnostics.Stop
}

func (g *gateFindings) empty() bool {
	return len(g.live) == 0 && len(g.unread) == 0 && len(g.refused) == 0
}

func (g *gateFindings) add(block reconciliation.Block, state Quiescence, exact string) {
	if state.Settled() {
		return
	}
	named := block.Kind + "/" + block.Object + " (" + state.Reason + ")"
	unanswered := state.State != Live && (!state.Refused || state.Remedy == "")
	switch {
	case state.State == Live:
		g.live = append(g.live, named)
	case unanswered:
		g.unread = append(g.unread, named)
	default:
		g.refused = append(g.refused, named)
	}
	g.unproved = g.unproved || unanswered
	switch {
	case state.State == Live || unanswered || state.Refusal.Code == "" || g.byDesign.Code != "" && g.byDesign.Code != state.Refusal.Code:
		g.mixed = true
	default:
		g.byDesign = state.Refusal
	}
	switch {
	case state.Remedy != "":
		remedy := state.Remedy
		if unanswered || state.Repeats {
			remedy += ", then repeat " + exact
		}
		if !slices.Contains(g.remedies, remedy) {
			g.remedies = append(g.remedies, remedy)
		}
	case state.State != Live:
		g.bare = true
	default:
		g.generic = true
		if state.Stop != "" && !slices.Contains(g.stops, state.Stop) {
			g.stops = append(g.stops, state.Stop)
		}
	}
}

func (g *gateFindings) refusal(contextName, exact string) error {
	repeat := "then repeat " + exact
	remediation := "stop what is running, " + repeat
	if len(g.stops) != 0 {
		remediation = "stop it with " + strings.Join(g.stops, ", then ") + ", " + repeat
	}
	var named []string
	if len(g.remedies) != 0 {
		named = append(named, strings.Join(g.remedies, ", "))
	}
	if g.generic || len(g.remedies) == 0 && !g.bare {
		named = append(named, remediation)
	}
	if g.bare {
		named = append(named, "restore native access to what could not be read, "+repeat)
	}
	if g.unproved {
		named = append(named, unprovedPowerExit(contextName))
	}
	var found []string
	if len(g.live) != 0 {
		found = append(found, "still in use: "+strings.Join(g.live, ", "))
	}
	if len(g.unread) != 0 {
		found = append(found, "could not be proved idle: "+strings.Join(g.unread, ", "))
	}
	if len(g.refused) != 0 {
		found = append(found, "refused: "+strings.Join(g.refused, ", "))
	}
	stop := destroyInUse
	if !g.mixed && g.byDesign.Code != "" {
		stop = g.byDesign
	}
	return stop.Fail("this removal would take back state that is "+strings.Join(found, "; "), strings.Join(named, "; "))
}

func (s Service) probeQuiescent(ctx context.Context, store OperationStore, contextName string, plan reconciliation.Plan, stage *operationstore.Stage, phases removalPhases, material stepMaterial, held lineage, launch prerequisites.PythonLaunch, block reconciliation.Block) (Quiescence, error) {
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !ok {
		return Quiescence{}, engineOtherBuild.Fail(
			"this executable does not offer the implementation this block froze",
			"")
	}
	applyOperation, err := held.ownerFor(block.ID)
	if err != nil {
		return Quiescence{}, err
	}
	applyProved, preparations, err := s.applyRecords(ctx, store, applyOperation, block.ID)
	if err != nil {
		return Quiescence{}, err
	}
	definitions, removing := held.removalLending(plan, stage)
	lend, release, err := s.producedLender(block, definitions, removing, s.producedInContext(contextName))
	if err != nil {
		return Quiescence{}, err
	}
	defer release()
	lent, err := material.lendBound(block, ConsumeQuiescence)
	if err != nil {
		return Quiescence{}, err
	}
	defer clear(lent)
	return capability.Quiescent(ctx, Probe{
		ApplyOperation: applyOperation, ApplyProved: applyProved, ApplyPreparations: preparations, Context: contextName, Block: block, Launch: launch, Material: lent,
		RetiredWithHosts: phases.retired[block.ID], LendProduced: lend, Relaxations: frozenLoci(plan), Consumers: outlivingConsumers(phases, block.ID), Machines: s.removedMachines(plan),
	})
}

// reportCheck streams one row of a read-only gate. It belongs to no effect
// block and counts against no frozen total, including at the online boundary.
func (s Service) reportCheck(ctx context.Context, event ProgressEvent) {
	event.Phase, event.Block, event.Description = CheckPhase, quiescenceCheck, quiescenceCheckDescription
	s.report(ctx, event)
}
