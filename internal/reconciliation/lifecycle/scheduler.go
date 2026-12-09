package lifecycle

import (
	"context"
	"errors"
	"slices"
	"sync"
	"syscall"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// MaxRunningBlocks defaults the invocation's running-block limit.
// The graph, exclusive claims and throttles decide what may run together.
// This host capacity limit can be overridden and is never frozen in the plan.
const MaxRunningBlocks = 16

// step is one block this invocation put in flight, and what it proved.
type step struct {
	block string
	state reconciliation.BlockState
	err   error
	// unstarted is an attempt that could not start. It performed no effect
	// and recorded nothing, so state is the one the block already had.
	unstarted bool
	observing bool
	announced bool
	position  int
	warnings  []operationstore.Warning
	members   map[string]reconciliation.BlockState
	renewed   bool
}

// scheduler starts every block the frozen plan admits, up to the bound, and
// re-evaluates as each one settles. It owns no durable state: the block
// records remain the truth, and this decides only what runs next.
type scheduler struct {
	service engine
	invocation
	selection reconciliation.Selection
	bound     int

	states    reconciliation.BlockStates
	readiness readiness
	// running are the blocks this invocation has in flight, unlike the durable running
	// state: an executor that died mid-attempt, an unproved effect rather than work in progress.
	running map[string]bool
	// observed and worked keep this invocation from resolving, or attempting, any block twice (D146).
	observed  map[string]bool
	worked    map[string]bool
	announced map[string]int
	// An unstarted attempt blocks further admission; its refusal may affect others.
	unstarted           map[string]bool
	causedByObservation map[string]bool
	// held maps each exclusive resource in use to the block using it.
	held          map[string]string
	windows       proofWindows
	throttled     map[string]int
	capacity      func(string) int
	causes        map[string]error
	keepGoing     bool
	stopAdmission bool
	fenced        map[string]bool
	results       chan step
	// observeOnly admits resolutions and nothing else. A removal uses it to
	// prove the outcome of the effects it is about to take back, which is
	// read-only and may start no attempt of the operation it observes.
	observeOnly bool
	// removal marks the observation a fresh removal makes of the apply it
	// supersedes: each unproved block is read by the check of the block of
	// its plan that takes it back (D119), unless the apply's own observation
	// proves it completed (D123).
	removal           *reconciliation.Plan
	phases            removalPhases
	removalPlanPhases removalPhases
	onlineBlocked     bool
	warned            []positionedWarning
}

// invocation is what each attempt and resolution runs under; once boundary latches a fault, nothing further is admitted.
type invocation struct {
	deferredSource map[string]error
	abandoned      map[string]bool
	unregistered   map[string]bool
	effects        map[string]bool
	selection      reconciliation.Selection
	floor          stagedFloor
	repeat         string
	gates          gateEntry
	phases         removalPhases
	clusterStarts  *sync.Map
	power          *powerSessions
	readiness      *sync.Map
	tx             Transaction
	store          OperationStore
	approved       approved
	boundary       *logBoundary
	operation      operationstore.Operation
	plan           reconciliation.Plan
	edges          *reconciliation.Plan
	material       stepMaterial
}

func (i invocation) ordered() reconciliation.Plan {
	return executionProof{edges: i.edges}.ordered(i.plan)
}

// removalReading reads a block by the block of plan that takes it back, when plan is set.
type removalReading struct {
	plan    *reconciliation.Plan
	retired map[string]bool
}

func (r removalReading) relaxations() map[string][]string {
	if r.plan == nil {
		return nil
	}
	return frozenLoci(*r.plan)
}

type positionedWarning struct {
	position   int
	diagnostic diagnostics.Diagnostic
}

// converge runs the operation's blocks until nothing more may start, and
// reports whether it stopped at a stage or operator-stop boundary and what any
// block that did not complete reported.
func (s engine) converge(ctx context.Context, work invocation, phases removalPhases, states reconciliation.BlockStates, selection reconciliation.Selection, result *OperationResult) (bool, error) {
	if work.clusterStarts == nil {
		work.clusterStarts = &sync.Map{}
	}
	work.selection = selection
	run := s.newScheduler(work, states, selection, phases, removalPhases{})
	boundary, err := run.converge(ctx)
	slices.SortStableFunc(run.warned, func(first, second positionedWarning) int { return first.position - second.position })
	for _, warning := range run.warned {
		result.Warnings = append(result.Warnings, warning.diagnostic)
	}
	if ctx.Err() == nil {
		result.UnstartedBranches = run.unstartedBranches()
	}
	return boundary, err
}

// unstartedBranches names pending roots left by the default apply stop.
// The report uses the same graph and resource fences as keep-going.
func (c *scheduler) unstartedBranches() []string {
	if c.operation.Verb != reconciliation.Apply || c.keepGoing || c.boundary.faulted() ||
		len(c.unstarted) != 0 || c.anyState(unproved) {
		return nil
	}
	failed := false
	for _, block := range c.plan.Blocks {
		if c.states.Of(block.ID) != reconciliation.BlockFailed {
			continue
		}
		if !c.worked[block.ID] || !confinedTargetFailure(c.causes[block.ID]) || !c.fence(block.ID) {
			return nil
		}
		failed = true
	}
	if !failed {
		return nil
	}
	var roots []string
	for index, block := range c.plan.Blocks {
		if !c.worked[block.ID] && c.startable(index, block) && c.free(block) {
			roots = append(roots, block.ID)
		}
	}
	return roots
}

// observe resolves every unproved effect of an operation and starts nothing
// else, leaving the block states it was given holding what each one proved.
// removal, when set, says a fresh removal resolves an apply's blocks, by the
// check of the block of that plan that takes each one back.
func (s engine) observe(ctx context.Context, work invocation, phases removalPhases, states reconciliation.BlockStates, removal *reconciliation.Plan, removalPlanPhases removalPhases) (map[string]error, error) {
	run := s.newScheduler(work, states, reconciliation.Selection{}, phases, removalPlanPhases)
	run.observeOnly = true
	run.removal = removal
	_, err := run.converge(ctx)
	return run.causes, err
}

// Concurrency reports how many of an operation's blocks this service runs at
// once: the bound composition gave it, or MaxRunningBlocks when it gave none.
// It is what every scheduler the service creates is bounded by.
func (s Service) Concurrency() int {
	if s.options.Concurrency <= 0 {
		return MaxRunningBlocks
	}
	return s.options.Concurrency
}

func (s Service) ThrottleCapacity(key string) int {
	if s.options.Throttle <= 0 {
		return reconciliation.ThrottleCapacity(key)
	}
	return s.options.Throttle
}

func (s engine) newScheduler(work invocation, states reconciliation.BlockStates, selection reconciliation.Selection, phases, removalPlanPhases removalPhases) *scheduler {
	plan := work.plan
	return &scheduler{
		keepGoing: s.command.keepGoing && (work.operation.Verb == reconciliation.Apply || work.operation.Verb == reconciliation.Destroy),
		service:   s, invocation: work, selection: selection, bound: s.concurrency(),
		states: states, readiness: newReadiness(work.ordered(), states), running: map[string]bool{}, observed: map[string]bool{}, worked: map[string]bool{},
		unstarted: map[string]bool{}, causedByObservation: map[string]bool{}, announced: map[string]int{},
		held: map[string]string{}, windows: newProofWindows(plan), throttled: map[string]int{}, capacity: s.ThrottleCapacity, causes: map[string]error{},
		results: make(chan step, len(plan.Blocks)),
		phases:  phases, removalPlanPhases: removalPlanPhases,
	}
}

func (c *scheduler) reading() removalReading {
	if c.removal != nil {
		return removalReading{plan: c.removal, retired: c.removalPlanPhases.retired}
	}
	return removalReading{retired: c.phases.retired}
}

func (c *scheduler) converge(ctx context.Context) (bool, error) {
	for {
		// Cancellation admits nothing further, and the blocks already in
		// flight are waited for rather than abandoned: each one records its
		// own outcome, and an abandoned attempt is an unproved effect.
		if ctx.Err() == nil {
			c.admit(ctx)
		}
		if len(c.running) == 0 {
			break
		}
		c.settle(<-c.results)
	}
	c.closeAnnounced(ctx)
	// A log fault requests cancellation, so a stop it caused is never a pause
	// whether or not that request has reached this context yet. Nor is one an
	// attempt that could not start caused: its block was startable, and only
	// the failure stopped it.
	if ctx.Err() != nil || c.boundary.faulted() || len(c.unstarted) != 0 {
		return false, c.cause()
	}
	// A stop that leaves an effect unproved is not a pause: a block still
	// durably running is one whose resolution could not start.
	pause := pendingRemains(c.plan, c.states) && !c.anyState(unproved)
	if refusal := c.refusedAfterResolution(); refusal != nil {
		return pause, withCause(c.cause(), refusal)
	}
	return pause, c.cause()
}

func (c *scheduler) refusedAfterResolution() error {
	if c.operation.Verb != reconciliation.Apply || c.observeOnly || len(c.observed) == 0 || len(c.worked) != 0 {
		return nil
	}
	if kind, admitted := admissionOver(c.plan, c.states, c.selection, c.observed, c.worked, c.running, c.keepGoing, c.startable); kind != StepRetry || len(admitted) != 0 {
		return nil
	}
	return refuseStageBoundary(c.tx.Identity().Name, c.plan, c.ordered(), c.states, c.selection)
}

// admit starts every block the durable state and the bound allow, so a wave of
// independent work goes out together rather than one block at a time. A
// latched log fault admits nothing, whatever the cancellation it requested has
// reached so far, and neither does an attempt that could not start; what is
// already in flight is waited for either way.
func (c *scheduler) admit(ctx context.Context) {
	for {
		select {
		case finished := <-c.results:
			c.settle(finished)
			continue
		default:
		}
		if ctx.Err() != nil || len(c.running) >= c.bound || c.boundary.faulted() || len(c.unstarted) != 0 || c.onlineBlocked || c.stopAdmission {
			return
		}
		c.reserveContinuations()
		block, position, ok := c.next()
		if !ok {
			return
		}
		if !c.admitGate(ctx, block) {
			return
		}
		c.start(ctx, block, position)
	}
}

// next preserves recovery order; other first attempts
// advance the longest selected unfinished chain, with frozen order breaking ties.
// A worked pending block never starts twice: its earlier start was refused.
func (c *scheduler) next() (reconciliation.Block, int, bool) {
	kind, admitted := admissionOver(c.plan, c.states, c.selection, c.observed, c.worked, c.running, c.keepGoing, c.startable)
	switch {
	case kind == StepResolve:
		for _, index := range admitted {
			block := c.plan.Blocks[index]
			if !c.running[block.ID] && c.deferredSource[block.ID] == nil && !c.abandoned[block.ID] && c.free(block) {
				return block, index, true
			}
		}
		return reconciliation.Block{}, 0, false
	case c.observeOnly:
		return reconciliation.Block{}, 0, false
	}
	if kind == StepStart {
		priority := remainingChains(c.plan, c.states, c.selection)
		slices.SortStableFunc(admitted, func(first, second int) int {
			return priority[c.plan.Blocks[second].ID] - priority[c.plan.Blocks[first].ID]
		})
	}
	for _, index := range admitted {
		block := c.plan.Blocks[index]
		if !c.running[block.ID] && !c.worked[block.ID] && c.deferredSource[block.ID] == nil && c.free(block) {
			return block, index, true
		}
	}
	return reconciliation.Block{}, 0, false
}

// firstAdmission is what admission takes first, as plan positions in frozen
// order: while any effect is unproved, StepResolve and every unproved block
// neither observed nor worked; otherwise StepRetry while any block is failed,
// else StepStart, with every selected failed block not yet worked and every
// startable block, but no startable block once a worked block has failed, and
// nothing until this invocation works a block when no failed block
// is selected. The scheduler, the refusal of a selection that admits nothing and
// the stage preview all derive from it, so the preview marks exactly what the
// next apply admits.
func firstAdmission(plan reconciliation.Plan, states reconciliation.BlockStates, selection reconciliation.Selection, observed, worked, running map[string]bool) (string, []int) {
	return admissionOver(plan, states, selection, observed, worked, running, false, startableIn(plan, states, selection))
}

func admissionOver(plan reconciliation.Plan, states reconciliation.BlockStates, selection reconciliation.Selection, observed, worked, running map[string]bool, keepGoing bool, startable func(int, reconciliation.Block) bool) (string, []int) {
	admitted := []int{}
	if slices.ContainsFunc(plan.Blocks, func(block reconciliation.Block) bool { return unproved(states.Of(block.ID)) }) {
		for index, block := range plan.Blocks {
			if unproved(states.Of(block.ID)) && !observed[block.ID] && !worked[block.ID] {
				admitted = append(admitted, index)
			}
		}
		return StepResolve, admitted
	}
	kind := StepStart
	if slices.ContainsFunc(plan.Blocks, func(block reconciliation.Block) bool { return states.Of(block.ID) == reconciliation.BlockFailed }) {
		kind = StepRetry
		failedAgain := false
		for index, block := range plan.Blocks {
			switch {
			case states.Of(block.ID) != reconciliation.BlockFailed, running[block.ID]:
			case worked[block.ID]:
				failedAgain = !keepGoing
			case selection.Admits(block):
				admitted = append(admitted, index)
			}
		}
		if failedAgain || len(admitted) == 0 && len(worked) == 0 {
			return kind, admitted
		}
	}
	for index, block := range plan.Blocks {
		if startable(index, block) {
			admitted = append(admitted, index)
		}
	}
	slices.Sort(admitted)
	return kind, admitted
}

// anyState reports whether any block of the plan is in a state, including one
// this invocation is working on right now.
func (c *scheduler) anyState(is func(reconciliation.BlockState) bool) bool {
	return slices.ContainsFunc(c.plan.Blocks, func(block reconciliation.Block) bool {
		return is(c.states.Of(block.ID))
	})
}

func (c *scheduler) throttleAvailable(block reconciliation.Block) bool {
	return block.Throttle == "" || c.throttled[block.Throttle] < c.capacity(block.Throttle)
}

func (c *scheduler) fence(id string) bool {
	block, found := c.plan.Block(id)
	machines, err := c.service.namedMachines(c.plan, block)
	if !found || err != nil {
		return false
	}
	if c.fenced == nil {
		c.fenced = map[string]bool{}
	}
	for _, key := range block.Exclusive {
		c.fenced["key:"+key] = true
	}
	if block.Throttle != "" {
		c.fenced["key:"+block.Throttle] = true
	}
	for _, machine := range machines {
		c.fenced["machine:"+machine] = true
	}
	return true
}

func (c *scheduler) outsideFences(block reconciliation.Block) bool {
	if len(c.fenced) == 0 {
		return true
	}
	machines, err := c.service.namedMachines(c.plan, block)
	if err != nil || block.Throttle != "" && c.fenced["key:"+block.Throttle] {
		return false
	}
	for _, key := range block.Exclusive {
		if c.fenced["key:"+key] {
			return false
		}
	}
	return !slices.ContainsFunc(machines, func(machine string) bool { return c.fenced["machine:"+machine] })
}

// free reports whether the throttle and every exclusive resource admit the block.
func (c *scheduler) free(block reconciliation.Block) bool {
	if !c.throttleAvailable(block) || !c.outsideFences(block) {
		return false
	}
	for _, key := range block.Exclusive {
		if _, busy := c.held[key]; busy {
			return false
		}
	}
	return c.windowFree(block)
}

// start puts one block in flight under its own goroutine. Its position is the
// place it holds in the frozen plan, so a row an operator reads names the
// same step the plan they confirmed listed.
func (c *scheduler) start(ctx context.Context, block reconciliation.Block, position int) {
	c.running[block.ID] = true
	prior := c.states.Of(block.ID)
	declared := prior == reconciliation.BlockFailed && !c.observeOnly && !c.observed[block.ID] && retryUnobserved(ctx, c.store, c.operation, block)
	observing := unproved(prior) || declared
	if observing {
		c.observed[block.ID] = true
	} else {
		c.worked[block.ID] = true
	}
	for _, key := range block.Exclusive {
		c.held[key] = block.ID
	}
	if !observing {
		c.takeSpan(block)
	}
	if block.Throttle != "" {
		c.throttled[block.Throttle]++
	}
	command := c.observingCommand()
	retry := observing && !c.observeOnly && c.selection.Admits(block)
	go func() {
		var state reconciliation.BlockState
		var err error
		var recorded, unstarted, announced bool
		var warnings []operationstore.Warning
		if observing {
			// The observation's durable transition is authoritative even when it
			// reports a refusal, so the operation state matches the record; one
			// that never started recorded nothing, and the block keeps its state.
			state, recorded, err = c.service.rollForward(ctx, c.invocation, block, position+1, len(c.plan.Blocks), retry)
			// A cut that left a declared row behind its block rolls it forward
			// to failed, which waits on an observation as the row does.
			if err == nil && (!recorded || declared || retry && state == reconciliation.BlockFailed && retryUnobserved(ctx, c.store, c.operation, block)) {
				if reconciliation.IsStopGate(block.BlockDefinition) {
					state, recorded, err = c.service.resolveGate(ctx, c.invocation, block, position+1, len(c.plan.Blocks), retry)
				} else {
					state, recorded, err = c.service.resolveUnknown(ctx, c.invocation, block, position+1, len(c.plan.Blocks), c.reading(), command, retry)
				}
			}
			if !recorded || err != nil {
				state = c.reread(ctx, block.ID, prior, state, recorded)
			}
			unstarted = retry && state == reconciliation.BlockFailed && retryUnobserved(ctx, c.store, c.operation, block)
			announced = retry && state == reconciliation.BlockFailed
		} else {
			// An attempt that never started performed no effect; its block
			// holds what its record reads, running when the start landed.
			state, recorded, err = c.service.attempt(ctx, c.invocation, block, c.phases.retired, position+1, len(c.plan.Blocks),
				func(reported []operationstore.Warning) { warnings = reported })
			if !recorded {
				state, unstarted = c.durable(ctx, block.ID, prior), true
			} else if err != nil {
				state = c.reread(ctx, block.ID, prior, state, recorded)
			}
		}
		c.service.settleStep(ctx, c.invocation, block.ID)
		renewed := errors.As(err, new(proofsRenewed))
		if renewed {
			err = nil
		}
		c.results <- step{block: block.ID, state: state, err: err, unstarted: unstarted, observing: observing, announced: announced, position: position + 1, warnings: warnings,
			members: c.memberStates(ctx, block.ID, state), renewed: renewed}
	}()
}

// durable re-reads a block whose start or resolution reported a failure, so
// the operation is recorded from its block records alone (F09-06).
func (c *scheduler) durable(ctx context.Context, block string, prior reconciliation.BlockState) reconciliation.BlockState {
	record, err := c.store.Block(recordingContext(ctx), c.operation.ID, block)
	if err != nil {
		return reconciliation.BlockUnknown
	}
	if record.State == "" {
		return prior
	}
	return record.State
}

func (c *scheduler) reread(ctx context.Context, block string, prior, returned reconciliation.BlockState, recorded bool) reconciliation.BlockState {
	record, err := c.store.Block(recordingContext(ctx), c.operation.ID, block)
	switch {
	case err == nil && record.State != "":
		return record.State
	case recorded:
		return returned
	}
	return prior
}

// observingCommand is the exact command that observes again a block a
// resolution leaves unknown, read from the states the scheduler holds when the
// block starts: the removal that resolves an apply's blocks, with its own
// plan's tokens, or the continuation of this operation.
func (c *scheduler) observingCommand() string {
	name := c.tx.Identity().Name
	if c.repeat != "" {
		return c.repeat
	}
	if c.removal != nil {
		return contextCommand(name, string(reconciliation.Destroy), invocationFlags(c.floor, reconciliation.Selection{}, authorizingUnfixed(*c.removal))...)
	}
	if c.operation.Verb == reconciliation.Apply && !c.selection.Empty() {
		return selectedContinuation(name, c.plan, c.states, c.selection)
	}
	if command := continuationCommand(name, c.operation, c.plan, c.states); command != "" {
		if c.operation.Verb == reconciliation.Apply {
			return c.service.preparationRetry(name, command)
		}
		return command
	}
	return contextCommand(name, string(c.operation.Verb), invocationFlags(c.floor, reconciliation.Selection{}, nil)...)
}

// settle records what one block proved and frees what it held.
func (c *scheduler) settle(finished step) {
	delete(c.running, finished.block)
	if index := slices.IndexFunc(c.plan.Blocks, func(block reconciliation.Block) bool { return block.ID == finished.block }); index >= 0 && c.plan.Blocks[index].Throttle != "" {
		c.throttled[c.plan.Blocks[index].Throttle]--
	}
	for key, holder := range c.held {
		if holder == finished.block {
			delete(c.held, key)
		}
	}
	c.readiness.moved(finished.block, c.states.Of(finished.block), finished.state)
	c.states[finished.block] = finished.state
	c.settleWindow(finished)
	c.warn(finished)
	if c.keepGoing && c.worked[finished.block] && finished.state == reconciliation.BlockFailed {
		c.stopAdmission = !confinedTargetFailure(finished.err) || !c.fence(finished.block) || c.stopAdmission
	}
	if finished.unstarted {
		c.unstarted[finished.block] = true
	}
	if finished.announced {
		c.announced[finished.block] = finished.position
	}
	if held := errors.As(finished.err, new(retryHeld)); !held || c.causes[finished.block] == nil {
		delete(c.causes, finished.block)
		delete(c.causedByObservation, finished.block)
		if finished.err != nil {
			c.causes[finished.block] = finished.err
			c.causedByObservation[finished.block] = finished.observing
		}
	}
}

// closeAnnounced settles the row of every announced retry that never started.
func (c *scheduler) closeAnnounced(ctx context.Context) {
	for _, block := range c.plan.Blocks {
		position, ok := c.announced[block.ID]
		if ok && (!c.worked[block.ID] || c.unstarted[block.ID]) {
			c.service.report(ctx, ProgressEvent{Block: block.ID, Description: block.Description, Status: string(c.states.Of(block.ID)), Position: position, Total: len(c.plan.Blocks)})
		}
	}
}

// cause joins what every block that did not complete reported, in frozen plan
// order. Blocks run together, so which one failed first is a race; the plan's
// own order is the one an operator already read.
func (c *scheduler) cause() error {
	var reported []diagnostics.Diagnostic
	only := false
	for _, block := range c.plan.Blocks {
		reported = append(reported, c.reported(block.ID)...)
		only = only || errors.As(c.causes[block.ID], new(onlyExit))
	}
	if len(reported) == 0 {
		return nil
	}
	if only {
		return onlyExit{&diagnostics.Failure{Diagnostics: reported}}
	}
	return &diagnostics.Failure{Diagnostics: reported}
}

// reported is what one block's cause says. A cause that carries no diagnostic,
// such as an operation-store write that failed, is still why its block did not
// complete, so it is reported the way the CLI reports any failure that escaped
// a typed boundary: as runtime.internal, naming the block and never the
// failure's own text, which may carry a private path or a raw store message. A
// cancellation carries none either, and is left for the boundary that
// recognizes it.
func (c *scheduler) reported(block string) []diagnostics.Diagnostic {
	err := c.causes[block]
	if err == nil {
		return nil
	}
	if reported := diagnostics.Of(err); len(reported) != 0 {
		return c.named(block, reported)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	if stop, fault, found := environmentFault(err); found {
		return c.named(block, diagnostics.Of(stop.Fail("the block "+block+" stopped because "+fault, "")))
	}
	if held := (retryHeld{}); errors.As(err, &held) {
		return c.named(block, diagnostics.Of(held.stop(block, c.observingCommand())))
	}
	if c.unstarted[block] && !c.causedByObservation[block] {
		return c.named(block, diagnostics.Of(engineStartUnrecorded.Fail("the attempt of the block "+block+" could not record its start, so it performed no effect", "")))
	}
	return c.named(block, diagnostics.Of(engineEscaped.Fail("the block "+block+" stopped on a failure that escaped a typed boundary", "")))
}

func (c *scheduler) named(id string, reported []diagnostics.Diagnostic) []diagnostics.Diagnostic {
	block, ok := c.plan.Block(id)
	if !ok || block.Kind == "" || block.Object == "" {
		return reported
	}
	for index := range reported {
		if reported[index].Object == nil {
			reported[index].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: block.Kind, Name: block.Object}
		}
	}
	return reported
}

func (c *scheduler) warn(finished step) {
	if finished.position < 1 || finished.position > len(c.plan.Blocks) {
		return
	}
	block := c.plan.Blocks[finished.position-1]
	for _, warning := range finished.warnings {
		if reported, ok := adapterWarning(c.plan, block, warning); ok {
			c.warned = append(c.warned, positionedWarning{position: finished.position, diagnostic: reported})
		}
	}
}

func environmentFault(err error) (diagnostics.Stop, string, bool) {
	var written interface{ StoreWrite() }
	var errno syscall.Errno
	if !errors.As(err, &written) || !errors.As(err, &errno) {
		return diagnostics.Stop{}, "", false
	}
	switch errno {
	case syscall.ENOSPC, syscall.EDQUOT, syscall.EFBIG:
		return engineRecordsFull, "a filesystem holding its records or logs had no room (" + errno.Error() + ")", true
	case syscall.EROFS:
		return engineRecordsReadOnly, "a filesystem holding its records or logs is read-only", true
	case syscall.EACCES, syscall.EPERM:
		return engineRecordsDenied, "a record or log could not be accessed (" + errno.Error() + ")", true
	case syscall.EIO:
		return engineRecordsDevice, "a record or log write met a device error (" + errno.Error() + ")", true
	}
	return diagnostics.Stop{}, "", false
}

func confinedTargetFailure(err error) bool {
	failure, ok := err.(*diagnostics.Failure)
	if !ok || diagnostics.ConfinementOf(err) != diagnostics.ConfinementTarget {
		return false
	}
	stop := failure.Diagnostics[0]
	return stop.Certainty == diagnostics.CertaintyNone || stop.Certainty == diagnostics.CertaintyPossible
}
