package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/fanout"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

const (
	sidePartial                 = "partial"
	sideObserved                = "observed"
	observationCheck            = "observation"
	observationCheckDescription = "read what this context's apply realized, changing nothing"
)

type blockReading struct {
	state              string
	implementation     string
	evidence           json.RawMessage
	projectionReading  json.RawMessage
	withheldProjection bool
	reason             string
	remedy             string
	projections        []Projection
	notes              []string
	projected          bool
	identity           string
	owner              string
	coverage           []FieldCoverage
	provedPaths        map[string]bool
}

type fragment struct {
	block      string
	owner      string
	projection Projection
}

func (s engine) observeDiff(ctx context.Context, name string, read *diffRead) error {
	read.observed = true
	blocks := read.observedBlocks()
	if len(blocks) == 0 {
		return nil
	}
	presents := read.presents.narrowed(blocks)
	material := stepMaterial{opened: map[string]map[string]secrets.Material{}, base: presents.lineage, steps: presents.steps, capabilities: s.capabilities}
	defer material.clear()
	if failed, err := s.reopenEach(ctx, name, presents.bindings(), material); err != nil {
		return engineBindingLost.Fail(
			"the Secret binding "+failed+" the lineage of apply "+read.owning.ID+" froze cannot be reopened, so diff cannot observe its effects: "+firstMessage(err),
			unobservedDiff(name)+", or "+lostBindingExit(name)+" to abandon what the context owns")
	}
	return s.workspace.RunLifecycle(ctx, name, func(view RunView) error {
		var store recordReader = s.store(view)
		if err := s.reproveDiff(ctx, view, store, read); err != nil {
			return err
		}
		approved, err := s.approvedRuntime(ctx)
		if err != nil {
			return err
		}
		inner := ctx
		if s.options.BeginInvocation != nil {
			var release func()
			inner, release = s.options.BeginInvocation(ctx)
			defer release()
		}
		readings := s.inspectAll(inner, view, store, approved, read, blocks, material)
		if err := s.projectReadings(read, blocks, readings, material); err != nil {
			return err
		}
		read.unproven = s.unprovenKinds(blocks, readings)
		foldObjects(read, blocks, readings, s.carriers(read.applied.effective))
		return nil
	})
}

func unobservedDiff(name string) string {
	return "run " + contextCommand(name, "diff") + " without --observe"
}

func repeatObserved(name string) string {
	return "repeat " + contextCommand(name, "diff", "--observe")
}

func (r diffRead) observedBlocks() []reconciliation.Block {
	if r.owning.ID == "" {
		return nil
	}
	owned := slices.Clone(coveredBy(r.owning, r.owningPlan, r.owningStates).Blocks)
	if r.operation.Verb == reconciliation.Apply || trimmed(r.operation) {
		return owned
	}
	return slices.DeleteFunc(owned, func(block reconciliation.Block) bool {
		_, named := r.plan.Block(block.ID)
		return !named || r.states.Of(block.ID) == reconciliation.BlockDone
	})
}

func (s Service) reproveDiff(ctx context.Context, view RunView, store recordReader, read *diffRead) error {
	moved := diffContextMoved.Fail("the context changed while diff read it", repeatObserved(read.context.Name))
	if _, _, _, err := s.verifyBasis(ctx, store, read.basis, func(basis) error { return moved }); err != nil {
		return err
	}
	if view.Identity().Revision != read.context.Revision || inputDigest(view) != read.digest {
		return moved
	}
	host, err := s.host.Identity(ctx)
	if err != nil {
		return err
	}
	return verifyHostBinding(view.Controller(), view.Identity(), host, unobservedDiff(read.context.Name), nil, false)
}

// inspectAll starts observations in frozen order, a full throttle never holding back a later block that may run.
func (s engine) inspectAll(ctx context.Context, view RunView, store recordReader, approved approved, read *diffRead, blocks []reconciliation.Block, material stepMaterial) map[string]blockReading {
	readings := make(map[string]blockReading, len(blocks))
	appliedOwners := map[string]*compilation.State{read.owning.ID: read.applied.state}
	settle := func(block reconciliation.Block, reading blockReading) {
		reading.implementation = block.Implementation
		reading.identity = block.Kind + "/" + block.Object
		if capability, offered := s.capabilities.Resolve(block.Kind, block.Implementation); offered {
			reading.coverage = capability.FieldCoverage()
		}
		if reading.state == sidePresent && reading.owner != "" && slices.ContainsFunc(reading.coverage, func(field FieldCoverage) bool {
			return field.Class == CoverageProved && !field.WholeSet && string(field.Kind) == block.Kind
		}) {
			frozen, readOwner := appliedOwners[reading.owner]
			if !readOwner {
				owner, err := store.ReadOperation(ctx, reading.owner)
				if err == nil {
					frozen, _, _ = s.appliedState(ctx, view, owner, read.desired.state)
				}
				appliedOwners[reading.owner] = frozen
			}
			if frozen != nil {
				reading.provedPaths = retainedProofPaths(reading.coverage, block, frozen.Effective(), read.applied.effective)
			}
		}
		readings[block.ID] = reading
		s.reportObservation(ctx, ProgressEvent{
			Group: block.ID, Detail: block.Description, Status: "running", Completed: len(readings), Declared: len(blocks),
		})
	}
	canceled := blockReading{state: sideUnknown, reason: "the observation was canceled", remedy: repeatObserved(read.context.Name)}
	var waiting []reconciliation.Block
	for _, block := range blocks {
		if slices.Contains(read.rebuilt, block.ID) {
			settle(block, rebuiltReading(read, block))
			continue
		}
		waiting = append(waiting, block)
	}
	shared := NewSharedReadings()
	fanout.Run(ctx, fanout.Options[reconciliation.Block, blockReading]{
		Limit: s.concurrency(), Capacity: s.ThrottleCapacity,
		Key: func(block reconciliation.Block) string { return block.Throttle },
		Settled: func(index int, outcome fanout.Outcome[blockReading]) {
			if !outcome.Started {
				outcome.Value = canceled
			}
			settle(waiting[index], outcome.Value)
		},
	}, waiting, func(ctx context.Context, block reconciliation.Block) (blockReading, error) {
		lent, err := material.lendBound(block, ConsumeDiffObservation)
		if err != nil {
			return blockReading{}, err
		}
		defer clear(lent)
		return s.inspect(ctx, view, store, approved, read, block, lent, shared), nil
	})
	status := "ok"
	for _, reading := range readings {
		if reading.state == sideUnknown {
			status = sideUnknown
		}
	}
	s.reportObservation(ctx, ProgressEvent{Status: status, Completed: len(blocks), Declared: len(blocks)})
	return readings
}

func (s Service) reportObservation(ctx context.Context, event ProgressEvent) {
	event.Phase, event.Block, event.Description = CheckPhase, observationCheck, observationCheckDescription
	s.report(ctx, event)
}

func rebuiltReading(read *diffRead, block reconciliation.Block) blockReading {
	return blockReading{
		state:  sideUnknown,
		reason: "this executable plans block " + block.ID + " differently from the build that froze it, so its observation is not read",
		remedy: installFroze(read),
	}
}

func installFroze(read *diffRead) string {
	return "install " + registeredWith(read.owning.Executable) + ", which froze it, to observe it"
}

func (s Service) inspection(ctx context.Context, view RunView, store recordReader, approved approved, launch prerequisites.PythonLaunch, read *diffRead, block reconciliation.Block, material map[string]secrets.Material, shared *SharedReadings) (Execution, error) {
	owner, err := routedIn(ctx, store, read.owning, block.ID)
	if err != nil {
		return Execution{}, err
	}
	proved, err := s.applyDependencies(ctx, store, owner.ID, block.ID)
	if err != nil {
		return Execution{}, err
	}
	setup := view.Controller()
	bound, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
	execution := Execution{
		Context: view.Identity().Name, OwnershipID: view.Identity().OwnershipID, Incarnation: view.Identity().Incarnation, ApplyOperation: owner.ID, ApplyProved: proved, Block: block,
		Launch: launch, Material: material, ApplyRegistered: owner.Created, Shared: shared, Projecting: true,
		LocateTool: checkedToolLookup(bound, block, func(inner context.Context, tool evidence.InstalledTool) (string, error) {
			return s.locateTool(inner, store, setup, read.context.Name, read.owning, read.owningPlan, tool)
		}),
	}
	if block.Stage == reconciliation.StageController {
		execution.Stage = readOnlyStage(setup)
	}
	return execution, nil
}

func (s Service) inspect(ctx context.Context, view RunView, store recordReader, approved approved, read *diffRead, block reconciliation.Block, material map[string]secrets.Material, shared *SharedReadings) blockReading {
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !ok {
		return blockReading{state: sideUnknown, reason: "this executable does not offer the implementation block " + block.ID + " froze", remedy: installFroze(read)}
	}
	if recorded, ok := capability.(NothingLive); ok {
		return recordedReading(ctx, store, read, block, recorded)
	}
	suspension, cluster, err := signOnSuspension(ctx, store, s.capabilities, read.owning, block)
	if err != nil {
		return blockReading{state: sideUnknown, reason: firstMessage(err), remedy: "restore what the reason names, then " + repeatObserved(read.context.Name)}
	}
	if suspension == SignOnSuspending || suspension == SignOnResuming {
		return interruptedSignOn(suspension, read.context.Name, cluster)
	}
	var observation Observation
	explained := unexplained
	var owner string
	warned := &warningCollector{}
	err = s.withPython(ctx, approved, func(launch prerequisites.PythonLaunch) error {
		execution, err := s.inspection(ctx, view, store, approved, launch, read, block, material, shared)
		if err != nil {
			return err
		}
		owner = execution.ApplyOperation
		execution.Warn = warned.collect
		execution.SignOn = suspension
		lend, release, lendErr := s.producedLender(block, planDefinitions(read.owningPlan), nil, s.producedInContext(read.context.Name))
		if lendErr != nil {
			return lendErr
		}
		defer release()
		execution.LendProduced = lend
		execution.PreviousEvidence, err = previousBlockEvidence(ctx, store, execution.ApplyOperation, block.ID)
		if err != nil {
			return err
		}
		observation, explained, err = s.observeForReport(ctx, store, read.owning, capability, execution, reconciliation.Apply, capability.Observe)
		ClearProduced(observation.Produced)
		observation.Produced = nil
		return err
	})
	reading := observationReading(read.context.Name, block, observation, explained, err)
	reading.owner = owner
	reading.projectionReading, reading.withheldProjection = observation.Projected, observation.withheldProjection
	if suspension == SignOnSuspended && reading.state == sidePresent {
		reading.notes = append(reading.notes, suspendedNote(block, read.context.Name, cluster))
	}
	return withWarnings(reading, block, warned.reported(), material)
}

func withWarnings(reading blockReading, block reconciliation.Block, warned []operationstore.Warning, material map[string]secrets.Material) blockReading {
	if reading.state == sideUnknown {
		return reading
	}
	for _, warning := range warned {
		if !carriesLent([][]byte{[]byte(warning.Message)}, material) {
			reading.notes = append(reading.notes, block.ID+": "+warning.Message)
		}
	}
	return reading
}

func recordedReading(ctx context.Context, store recordReader, read *diffRead, block reconciliation.Block, recorded NothingLive) blockReading {
	owner, err := routedIn(ctx, store, read.owning, block.ID)
	var record BlockEvidence
	if err == nil {
		record, err = blockEvidence(ctx, store, owner.ID, block, reconciliation.Apply)
		record.Block = block
	}
	if err != nil {
		return blockReading{state: sideUnknown, reason: firstMessage(err), remedy: "restore what the reason names, then " + repeatObserved(read.context.Name)}
	}
	nothing := block.Implementation + " holds nothing live"
	switch {
	case record.State != reconciliation.BlockDone:
		return blockReading{state: sideUnknown, reason: "apply " + owner.ID + " records block " + block.ID + " " + string(record.State) + ", and " + nothing, remedy: reviewStatus(read.context.Name)}
	case !recorded.RecordProves(record):
		return blockReading{state: sideUnknown, reason: "the record apply " + owner.ID + " holds of block " + block.ID + " does not prove its effect, and " + nothing, remedy: reviewStatus(read.context.Name)}
	}
	return blockReading{state: sidePresent, evidence: slices.Clone(record.Evidence), notes: []string{block.ID + ": " + nothing + ", so it reads apply " + owner.ID + "'s record"}}
}

func observationReading(contextName string, block reconciliation.Block, observation Observation, explained Unresolved, err error) blockReading {
	if err == nil {
		switch observation.Effect {
		case reconciliation.EffectNoEffect:
			return blockReading{state: sideAbsent, notes: []string{block.ID + ": its observation proves none of this effect exists"}}
		case reconciliation.EffectPartial:
			notes := []string{block.ID + ": part of this effect is realized as its frozen request states"}
			if observation.Shortfall != "" {
				notes = append(notes, block.ID+": "+observation.Shortfall)
			}
			return blockReading{state: sidePartial, evidence: observation.Evidence, notes: notes}
		case reconciliation.EffectCompleted:
			return blockReading{state: sidePresent, evidence: observation.Evidence}
		}
	}
	reading := blockReading{state: sideUnknown, reason: explained.Reason, remedy: explained.Remedy}
	if explained == unexplained {
		reading.remedy = "restore what the reason names, then " + repeatObserved(contextName)
		if err != nil {
			reading.reason = firstMessage(err)
		}
		if reading.reason == UnrecordedMaterialRefusal {
			reading.remedy = "this observation needs an operation, so " + contextCommand(contextName, "diff") + " reads this block from its records"
		}
	}
	return reading
}

func (s Service) projectReadings(read *diffRead, blocks []reconciliation.Block, readings map[string]blockReading, material stepMaterial) error {
	for _, block := range blocks {
		reading := readings[block.ID]
		if reading.withheldProjection {
			return projectionMaterialRefusal(block.ID, read.context.Name)
		}
		if reading.state != sidePresent && reading.state != sidePartial || read.appliedReason != "" {
			continue
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		projector, ok := capability.(Projector)
		if len(reading.projectionReading) > MaxProjectionReading {
			readings[block.ID] = unreadableProjection(block.ID)
			continue
		}
		if !ok {
			if len(reading.projectionReading) != 0 {
				return planCapabilityDefect.Fail("block "+block.ID+" returned a projection reading without a projector", "")
			}
			continue
		}
		lent, lendErr := material.lendBound(block, ConsumeDiffObservation)
		if lendErr != nil {
			return lendErr
		}
		if projectionReadingCarriesLent(reading.projectionReading, lent) {
			clear(lent)
			return projectionMaterialRefusal(block.ID, read.context.Name)
		}
		projections, err := projector.Project(read.applied.effective, block, reading.evidence, reading.projectionReading)
		refused := refuseLentMaterial(projections, lent, block.ID, read.context.Name)
		clear(lent)
		if refused != nil {
			return refused
		}
		if err != nil && len(reading.projectionReading) != 0 {
			readings[block.ID] = unreadableProjection(block.ID)
			continue
		}
		if err != nil {
			err = planCapabilityDefect.Fail("the evidence of block "+block.ID+" could not be projected", "")
		}
		var discovers []api.Kind
		if discoverer, ok := capability.(Discoverer); ok {
			discovers = discoverer.Discovers()
		}
		coverage := capability.FieldCoverage()
		for _, projection := range projections {
			if err == nil {
				err = admissible(coverage, discovers, read.applied.authored, projection)
			}
		}
		if err != nil {
			reading = blockReading{state: sideUnknown, reason: firstMessage(err), remedy: "restore what the reason names, then " + repeatObserved(read.context.Name)}
		} else {
			reading.projections, reading.projected = projections, len(projections) > 0
		}
		readings[block.ID] = reading
	}
	return nil
}

func unreadableProjection(block string) blockReading {
	explained := Undecodable("the projection reading of block "+block, nil).Unresolved()
	return blockReading{state: sideUnknown, reason: explained.Reason, remedy: explained.Remedy}
}

func (s Service) unprovenKinds(blocks []reconciliation.Block, readings map[string]blockReading) map[api.Kind]bool {
	kinds := map[api.Kind]bool{}
	for _, block := range blocks {
		if readings[block.ID].state != sideUnknown {
			continue
		}
		capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
		if !ok {
			continue
		}
		for _, field := range capability.FieldCoverage() {
			if field.Class == CoverageObserved {
				kinds[field.Kind] = true
			}
		}
	}
	return kinds
}

func foldObjects(read *diffRead, blocks []reconciliation.Block, readings map[string]blockReading, appliedCarriers map[string][]string) {
	own, fragments := map[string][]string{}, map[string][]fragment{}
	for _, block := range blocks {
		identity := block.Kind + "/" + block.Object
		own[identity] = append(own[identity], block.ID)
		for _, projection := range readings[block.ID].projections {
			target := string(projection.Kind) + "/" + projection.Name
			fragments[target] = append(fragments[target], fragment{block: block.ID, owner: identity, projection: projection})
		}
		switch reading := readings[block.ID]; {
		case reading.state == sideUnknown:
			read.blocks.Unknown++
		case reading.state != sideAbsent && !reading.projected:
			read.blocks.Observed++
			read.blocks.Unprojected++
		default:
			read.blocks.Observed++
		}
	}
	names := read.claimedNames()
	for _, identity := range mapKeys(fragments) {
		kind, name, _ := strings.Cut(identity, "/")
		if !declaredIn(read.applied.authored, api.Kind(kind), name) {
			names.names[identity] = true
		}
	}
	read.sides, read.patches = map[string]RealSide{}, map[string][]holderPatch{}
	var splits []split
	for _, identity := range mapKeys(fragments) {
		kept, split := read.attribute(identity, fragments[identity], names)
		fragments[identity], splits = kept, append(splits, split...)
	}
	for _, identity := range slices.Concat(mapKeys(own), mapKeys(fragments)) {
		ids := own[identity]
		if len(ids) == 0 {
			ids = fragmentBlocks(fragments[identity])
		}
		read.sides[identity] = read.observedSide(identity, ids, readings, fragments[identity], names)
	}
	for _, copied := range splits {
		read.sides[copied.identity()] = read.splitSide(copied, readings, names)
	}
	for identity, carriers := range appliedCarriers {
		if _, observed := read.sides[identity]; observed {
			continue
		}
		var coverage []blockReading
		for _, carrier := range carriers {
			for _, id := range own[carrier] {
				reading := readings[id]
				if reading.owner != "" && (reading.state == sidePresent || reading.state == sidePartial) {
					coverage = append(coverage, reading)
				}
			}
		}
		if len(coverage) == 0 {
			continue
		}
		side := recordedSide(*read, identity)
		if side.Object != nil {
			side.NotCompared = uncomparedAppliedFields(*side.Object, coverage, read.patches[identity])
			read.sides[identity] = side
		}
	}
}

func fragmentBlocks(fragments []fragment) []string {
	var ids []string
	for _, source := range fragments {
		if !slices.Contains(ids, source.block) {
			ids = append(ids, source.block)
		}
	}
	return ids
}

func foldState(ids []string, readings map[string]blockReading) string {
	states := make([]string, 0, len(ids))
	for _, id := range ids {
		states = append(states, readings[id].state)
	}
	switch {
	case slices.Contains(states, sideUnknown):
		return sideUnknown
	case !slices.ContainsFunc(states, func(state string) bool { return state != sideAbsent }):
		return sideAbsent
	case slices.Contains(states, sidePartial), slices.Contains(states, sideAbsent):
		return sidePartial
	}
	return sidePresent
}

func (r diffRead) observedSide(identity string, ids []string, readings map[string]blockReading, fragments []fragment, names claimedNames) RealSide {
	side := RealSide{Source: sideObserved, State: foldState(ids, readings)}
	switch {
	case side.State == sideUnknown:
		for _, id := range ids {
			if reading := readings[id]; reading.state == sideUnknown {
				side.Reason, side.Remedy = reading.reason, reading.remedy
				break
			}
		}
		return side
	case side.State == sideAbsent:
		side.Reason = "its observation proves none of it exists"
		return side
	case r.appliedReason != "":
		side.State, side.Reason, side.Remedy = sideUnknown, r.appliedReason, reviewStatus(r.context.Name)
		return side
	}
	for _, id := range ids {
		side.Notes = append(side.Notes, readings[id].notes...)
	}
	kind, name, _ := strings.Cut(identity, "/")
	coverage := comparisonReadings(ids, fragments, readings)
	if len(fragments) == 0 {
		side.Source = sideApplied
		if applied, found := r.applied.authored.Find(api.Kind(kind), name); found {
			side.Object = canonicalObject(applied)
			if len(coverage) != 0 {
				side.NotCompared = uncomparedAppliedFields(applied, coverage, r.patches[identity])
			}
		}
		side.Notes = append(side.Notes, "observed "+side.State+"; "+unrendered(ids, readings)+" no field, so the fields shown are what apply "+r.owning.ID+" applied")
		return side
	}
	if _, declared := r.applied.authored.Find(api.Kind(kind), name); !declared {
		return r.discoveredSide(api.Kind(kind), name, side, fragments, names)
	}
	return r.projectedSide(api.Kind(kind), name, side, fragments, coverage...)
}

func unrendered(ids []string, readings map[string]blockReading) string {
	var implementations []string
	for _, id := range ids {
		reading := readings[id]
		if reading.state != sidePresent && reading.state != sidePartial || slices.Contains(implementations, reading.implementation) {
			continue
		}
		implementations = append(implementations, reading.implementation)
	}
	slices.Sort(implementations)
	if len(implementations) == 1 {
		return implementations[0] + " renders"
	}
	return strings.Join(implementations, ", ") + " render"
}

func conflictNotes(fragments []fragment, shape *api.Shape, conflicts []string) []string {
	slices.Sort(conflicts)
	notes := make([]string, 0, len(conflicts))
	for _, path := range conflicts {
		var observed []string
		for _, source := range fragments {
			if value, found := valueAt(canonical(source.projection.Observed, shape), shape, "spec", path); found {
				observed = append(observed, source.block+" observes "+shortValue(value))
			}
		}
		notes = append(notes, path+": "+strings.Join(observed, ", "))
	}
	return notes
}

func readOnlyStage(setup prerequisites.StorageView) *ControllerStage {
	refuse := func() error {
		return engineRequestDefect.Fail("an observation may not authorize a host effect", "")
	}
	return &ControllerStage{
		Setup:              setup,
		ClientArea:         func(context.Context, string) (prerequisites.BundleArea, error) { return nil, refuse() },
		SealClientArea:     func(context.Context, string) error { return refuse() },
		RetireToolAreas:    func(context.Context, string) error { return refuse() },
		RetainDependencies: func(context.Context, []prerequisites.DependencySource) error { return refuse() },
		Prepare:            func(context.Context, prerequisites.StagePreparation) error { return refuse() },
	}
}
