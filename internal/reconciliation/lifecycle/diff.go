package lifecycle

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const (
	diffNone      = "none"
	diffUnchanged = "unchanged"
	diffChanged   = "changed"
	diffSame      = "same"
	diffDiffers   = "differs"
	diffUnplanned = "unplanned"
	diffReadable  = "readable"
	sideApplied   = "applied"
	sidePresent   = "present"
	sideAbsent    = "absent"
	sideUnknown   = "unknown"
)

var errDiffBasisMoved = errors.New("the context's records moved while diff read them")

type diffRead struct {
	context       ContextIdentity
	operation     operationstore.Operation
	plan          reconciliation.Plan
	states        reconciliation.BlockStates
	realized      map[string]RealizationStatus
	retained      map[string]bool
	abandoned     map[string][]string
	owning        operationstore.Operation
	owningPlan    reconciliation.Plan
	owningStates  reconciliation.BlockStates
	desired       diffSide
	applied       diffSide
	markers       DiffMarkers
	appliedReason string
	input         string
	adds          bool
	inert         bool
	fresh         reconciliation.Plan
	planReason    string
	delta         reconciliation.Delta
	rebuilt       []string
	basis         basis
	presents      presenting
	digest        string
	observed      bool
	blocks        DiffBlocks
	sides         map[string]RealSide
	patches       map[string][]holderPatch
	unproven      map[api.Kind]bool
	carriers      map[string][]string
	outdated      []OutdatedClient
	warnings      []diagnostics.Diagnostic
	update        *UpdatePolicy
}

type diffSide struct {
	authored, effective api.Catalog
	paths               map[string]string
	state               *compilation.State
}

func sideOf(state *compilation.State, sources desiredstate.Sources) diffSide {
	if state == nil {
		return diffSide{}
	}
	side := diffSide{authored: state.Authored(), effective: state.Effective(), paths: map[string]string{}, state: state}
	for _, object := range side.authored.Objects() {
		if origin, found := state.Origin(object.Identity()); found && origin.Path != "" {
			side.paths[object.Identity()] = relativePath(sources.Roots, origin.Path)
		}
	}
	return side
}

func relativePath(roots []string, path string) string {
	for _, root := range roots {
		if relative, err := filepath.Rel(root, path); err == nil && relative != ".." && !strings.HasPrefix(relative, "../") {
			return relative
		}
	}
	return path
}

func relativeFiles(sources desiredstate.Sources, files []desiredstate.SourceFile) []desiredstate.SourceFile {
	relative := make([]desiredstate.SourceFile, 0, len(files))
	for _, file := range files {
		relative = append(relative, desiredstate.NewSourceFile(relativePath(sources.Roots, file.Path()), file.Bytes()))
	}
	return relative
}

func (s Service) Diff(ctx context.Context, request DiffRequest) (*DiffResult, error) {
	return s.serving(command{}).diff(ctx, request)
}

func (s engine) diff(ctx context.Context, request DiffRequest) (*DiffResult, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	name, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	var read diffRead
	observe := request.Observe && !request.UpdatePolicy
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		value, err := s.readDiff(ctx, view, observe, request.UpdatePolicy)
		if err == nil && !observe && !request.UpdatePolicy {
			value, err = settledDiff(value, func() (diffRead, error) { return s.readDiff(ctx, view, false, false) },
				func(planned basis) (bool, error) { return s.basisMoved(ctx, s.store(view), planned) })
		}
		read = value
		if err == nil && observe && read.owning.ID != "" {
			chain, why := appliedLineage(ctx, s.store(view), read.owning)
			if why != nil {
				return why
			}
			return s.proveLineageContracts(chain)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if request.UpdatePolicy {
		return &DiffResult{Context: read.context, UpdatePolicy: read.update}, nil
	}
	if observe {
		if err := s.observeDiff(ctx, name, &read); err != nil {
			return nil, err
		}
	}
	return read.result(), nil
}

func (s engine) readDiff(ctx context.Context, view View, observed, updatePolicy bool) (diffRead, error) {
	var store recordReader = s.store(view)
	read := diffRead{context: view.Identity()}
	index, err := store.Index(ctx)
	if err != nil {
		return diffRead{}, err
	}
	var attempts map[string]int
	if index.Current != "" {
		if attempts, err = read.readCurrent(ctx, store, index.Current); err != nil {
			return diffRead{}, err
		}
	}
	read.owning, read.owningPlan, read.owningStates, err = s.owningApply(ctx, store, read.operation, read.plan, read.states)
	if err != nil {
		return diffRead{}, err
	}
	desired, err := s.compile(ctx, view)
	if err != nil {
		return diffRead{}, err
	}
	selected := view.Inputs()
	read.desired = sideOf(desired, selected)
	read.markers.Desired = relativeFiles(selected, selected.Markers)
	applied, frozen, reason := s.appliedState(ctx, view, read.owning, desired)
	if err := ctx.Err(); err != nil {
		return diffRead{}, err
	}
	read.applied, read.appliedReason = sideOf(applied, frozen), reason
	if applied != nil {
		read.markers.Applied = relativeFiles(frozen, frozen.Markers)
	}
	read.carriers = s.carriers(read.applied.effective, read.desired.effective)
	read.realized = carriedRealizations(read.realized, read.carriers)
	read.fresh, read.planReason = s.freshPlan(ctx, view, desired)
	read.delta = reconciliation.Compare(read.owningPlan, read.fresh)
	if err := ctx.Err(); err != nil {
		return diffRead{}, err
	}
	read.input = inputState(view, read.operation, read.owning)
	if updatePolicy {
		read.update = s.classifyUpdate(ctx, view, store, read)
		return read, ctx.Err()
	}
	read.rebuilt = s.rebuiltBlocks(ctx, view, read.owning, read.owningPlan, frozen)
	if err := ctx.Err(); err != nil {
		return diffRead{}, err
	}
	if read.input == diffChanged && read.operation.ID == read.owning.ID {
		read.inert = s.classifyUpdate(ctx, view, store, read).Verdict == string(claimInert)
	}
	if read.input == diffChanged && read.operation.ID == read.owning.ID && !read.inert {
		added, err := s.decider(nil).addition(ctx, view, store, read.owning, read.owningPlan, read.owningStates, observed)
		if err != nil && !isRefusal(err) {
			return diffRead{}, err
		}
		read.adds = added != nil
	}
	read.basis = recorded(read.operation, read.states, attempts)
	if observed {
		if read.presents, err = currentPresenting(ctx, store, read.operation, read.plan, read.states, read.owning); err != nil {
			return diffRead{}, err
		}
	}
	read.digest = inputDigest(view)
	if read.operation.Verb == reconciliation.Apply {
		read.outdated, read.warnings = s.outdatedClients(ctx, store, view.Identity().Name, read.owning, read.owningPlan)
	}
	return read, nil
}

func (r *diffRead) readCurrent(ctx context.Context, store recordReader, id string) (map[string]int, error) {
	operation, err := store.ReadOperation(ctx, id)
	if err != nil {
		return nil, err
	}
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return nil, err
	}
	states, attempts, err := blockRecords(ctx, store, operation.ID, plan)
	if err != nil {
		return nil, err
	}
	realized, err := readInventory(ctx, store, operation, plan, states)
	if err != nil {
		return nil, err
	}
	r.operation, r.plan, r.states = operation, plan, states
	r.realized, r.retained, r.abandoned = realized.objects, realized.retained, realized.abandoned
	return attempts, nil
}

func (s Service) owningApply(ctx context.Context, store recordReader, current operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates) (operationstore.Operation, reconciliation.Plan, reconciliation.BlockStates, error) {
	switch {
	case current.ID == "":
		return operationstore.Operation{}, reconciliation.Plan{}, nil, nil
	case current.Verb == reconciliation.Apply:
		merged, reached, err := appliedView(ctx, store, current, plan, states)
		return current, merged, reached, err
	case current.Source == "":
		return operationstore.Operation{}, reconciliation.Plan{}, nil, nil
	case trimmed(current):
		return keptApply(ctx, store, current)
	}
	return removedApply(ctx, store, current.Source)
}

func keptApply(ctx context.Context, store recordReader, removal operationstore.Operation) (operationstore.Operation, reconciliation.Plan, reconciliation.BlockStates, error) {
	applied, err := store.ReadOperation(ctx, removal.Source)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, nil, err
	}
	chain, err := restoredLineage(ctx, store, removal)
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, nil, err
	}
	live, err := chain.ownedPlan()
	if err != nil {
		return operationstore.Operation{}, reconciliation.Plan{}, nil, unremovable(applied, err)
	}
	_, states := chain.live()
	return applied, live, states, nil
}

func (s Service) appliedState(ctx context.Context, view View, owning operationstore.Operation, desired *compilation.State) (*compilation.State, desiredstate.Sources, string) {
	if owning.ID == "" {
		return nil, desiredstate.Sources{}, ""
	}
	unreadable := func(detail string) (*compilation.State, desiredstate.Sources, string) {
		return nil, desiredstate.Sources{}, "the input revision " + owning.Revision + " that apply " + owning.ID + " froze cannot be read: " + detail
	}
	sources, err := view.Revision(ctx, owning.Revision)
	if err != nil {
		return unreadable(firstMessage(err))
	}
	if digestOf(sources) != owning.InputDigest {
		return unreadable("its bytes no longer match the input digest apply " + owning.ID + " recorded")
	}
	if owning.InputDigest == inputDigest(view) {
		return desired, sources, ""
	}
	state, err := s.compileSources(ctx, sources)
	if err != nil {
		return unreadable(firstMessage(err))
	}
	return state, sources, ""
}

func (s engine) freshPlan(ctx context.Context, view View, desired *compilation.State) (reconciliation.Plan, string) {
	plan, err := s.planSelected(ctx, view, desired, planningOwners)
	if err != nil {
		return reconciliation.Plan{}, firstMessage(err)
	}
	return plan, ""
}

func (s engine) planSelected(ctx context.Context, view View, state *compilation.State, owners ownersOf) (reconciliation.Plan, error) {
	if err := s.refuseUnsupported(state, nil); err != nil {
		return reconciliation.Plan{}, err
	}
	pendable, err := s.pendable(ctx, view, state, reconciliation.Selection{}, true, nil)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	plan, _, err := s.planFromEvidence(ctx, view, state, nil, owners, pendable)
	return plan, err
}

func (s engine) rebuiltBlocks(ctx context.Context, view View, owning operationstore.Operation, owningPlan reconciliation.Plan, frozen desiredstate.Sources) []string {
	if owning.ID == "" || !s.otherBuild(owning) {
		return nil
	}
	replanned := reconciliation.Plan{}
	if len(frozen.Files) != 0 {
		if state, err := s.compileSources(ctx, frozen); err == nil {
			if plan, err := s.planSelected(ctx, view, state, appliedOwners); err == nil {
				replanned = plan
			}
		}
	}
	var rebuilt []string
	for _, change := range reconciliation.Compare(owningPlan, replanned) {
		if change.Change == reconciliation.Removed || change.Change == reconciliation.Changed {
			rebuilt = append(rebuilt, change.Block)
		}
	}
	return rebuilt
}

func inputState(view View, current, owning operationstore.Operation) string {
	switch {
	case owning.ID == "", current.Verb == reconciliation.Destroy && current.State == reconciliation.OperationDone && !trimmed(current):
		return diffNone
	case inputDrift(view, owning) == "":
		return diffUnchanged
	}
	return diffChanged
}

func firstMessage(err error) string {
	if reported := diagnostics.Of(err); len(reported) != 0 {
		return reported[0].Message
	}
	return err.Error()
}

func (r diffRead) planState() string {
	switch {
	case r.planReason != "":
		return diffUnplanned
	case r.owning.ID == "":
		return diffNone
	}
	if _, differs := r.delta.First(); differs {
		return diffDiffers
	}
	return diffSame
}

func (r diffRead) result() *DiffResult {
	plan := DiffPlan{State: r.planState(), Reason: r.planReason, Rebuilt: append([]string{}, r.rebuilt...)}
	if plan.State == diffSame || plan.State == diffDiffers {
		plan.Changed, plan.Added, plan.Removed = r.delta.Count(reconciliation.Changed), r.delta.Count(reconciliation.Added), r.delta.Count(reconciliation.Removed)
	}
	operation := DiffOperation{ID: r.operation.ID, Verb: string(r.operation.Verb), State: string(observedState(r.operation, r.plan, r.states)), Apply: r.owning.ID, Revision: r.owning.Revision}
	if r.owning.ID != "" {
		operation.Applied, operation.ApplyState = cmp.Or(r.appliedReason, diffReadable), string(r.owning.State)
	}
	if r.owning.ID == r.operation.ID {
		operation.ApplyState = operation.State
	}
	result := &DiffResult{Context: r.context, Operation: operation, Input: r.input, Adds: r.adds, Inert: r.inert, Plan: plan, Observed: r.observed, Blocks: r.blocks, Objects: joinObjects(r), Markers: r.markers,
		OutdatedClients: r.outdated, Warnings: r.warnings}
	Judge(result)
	return result
}

type objectPlan struct {
	change string
	blocks []string
}

func (r diffRead) objectPlans() map[string]objectPlan {
	plans := map[string]objectPlan{}
	if r.planReason == "" {
		for _, object := range r.delta.Objects() {
			plans[object.Kind+"/"+object.Object] = objectPlan{change: string(object.Change), blocks: object.Blocks}
		}
		return carriedPlans(plans, r.carriers)
	}
	for _, block := range r.owningPlan.Blocks {
		identity := block.Kind + "/" + block.Object
		plans[identity] = objectPlan{blocks: append(plans[identity].blocks, block.ID)}
	}
	return carriedPlans(plans, r.carriers)
}

func (s Service) carriers(catalogs ...api.Catalog) map[string][]string {
	carriers := map[string][]string{}
	for _, bound := range s.capabilities.Bindings() {
		capability, resolved := s.capabilities.Resolve(bound.Kind, bound.Implementation)
		carrier, carries := capability.(Carrier)
		if !resolved || !carries {
			continue
		}
		for _, catalog := range catalogs {
			for host, objects := range carrier.Carries(catalog) {
				for _, object := range objects {
					if !slices.Contains(carriers[object], host) {
						carriers[object] = append(carriers[object], host)
					}
				}
			}
		}
	}
	for _, hosts := range carriers {
		slices.Sort(hosts)
	}
	return carriers
}

func carriedRealizations(realized map[string]RealizationStatus, carriers map[string][]string) map[string]RealizationStatus {
	for _, identity := range mapKeys(carriers) {
		if _, own := realized[identity]; own {
			continue
		}
		for _, host := range carriers[identity] {
			status, named := realized[host]
			if !named {
				continue
			}
			if current, seen := realized[identity]; !seen || realizationRank(status) < realizationRank(current) {
				realized[identity] = status
			}
		}
	}
	return realized
}

func realizationRank(status RealizationStatus) int {
	switch status {
	case RealizationUnknown:
		return 0
	case RealizationFailed:
		return 1
	case RealizationRetained:
		return 2
	case RealizationPending:
		return 3
	case RealizationDone:
		return 4
	}
	return 0
}

func carriedPlans(plans map[string]objectPlan, carriers map[string][]string) map[string]objectPlan {
	for _, identity := range mapKeys(carriers) {
		if _, own := plans[identity]; own {
			continue
		}
		for _, host := range carriers[identity] {
			hosted, planned := plans[host]
			if !planned {
				continue
			}
			carried, seen := plans[identity]
			if seen && carried.change != hosted.change {
				carried.change = string(reconciliation.Changed)
			} else {
				carried.change = hosted.change
			}
			carried.blocks = append(carried.blocks, hosted.blocks...)
			plans[identity] = carried
		}
	}
	return plans
}

func (r diffRead) realizes(block reconciliation.Block, identity string) bool {
	host := block.Kind + "/" + block.Object
	return host == identity || slices.Contains(r.carriers[identity], host)
}

func joinObjects(read diffRead) []ObjectDiff {
	plans := read.objectPlans()
	identities := catalogIdentities(read.desired.authored, read.applied.authored)
	for _, key := range slices.Concat(mapKeys(plans), mapKeys(read.realized), mapKeys(read.sides)) {
		kind, name, _ := strings.Cut(key, "/")
		if identity := (objectIdentity{kind: api.Kind(kind), name: name}); !slices.Contains(identities, identity) {
			identities = append(identities, identity)
		}
	}
	slices.SortFunc(identities, compareIdentities)
	objects := make([]ObjectDiff, 0, len(identities))
	for _, identity := range identities {
		key := string(identity.kind) + "/" + identity.name
		object := ObjectDiff{
			Kind: identity.kind, Name: identity.name, Plan: plans[key].change, Blocks: slices.Clone(plans[key].blocks),
			Realization: read.realized[key], Path: read.desired.paths[key], Real: recordedSide(read, key),
		}
		if declared, found := read.desired.authored.Find(identity.kind, identity.name); found {
			object.Desired = canonicalObject(declared)
		}
		if side, found := read.sides[key]; found {
			object.Real = side
		}
		if abandoned := read.abandonedSide(key); abandoned.State != "" {
			object.Real, object.Realization = abandoned, RealizationUnknown
		}
		if object.Desired == nil && object.Real.State == sideAbsent {
			continue
		}
		object.Real.Path = cmp.Or(object.Real.Path, read.applied.paths[key])
		object.Real.Object = patchHolder(object.Real.Object, read.patches[key])
		applied, declared := read.applied.authored.Find(identity.kind, identity.name)
		if declared && object.Real.Source == sideObserved && object.Real.Object != nil {
			var overflow bool
			if object.Real.Drift, overflow = drift(*canonicalObject(applied), *object.Real.Object); overflow {
				object.Real.Notes = append(object.Real.Notes, "drift names the first paths only: more moved than the comparison names")
			}
		}
		object.Real.Discovered = !declared && (object.Real.State == sidePresent || object.Real.State == sidePartial)
		objects = append(objects, object)
	}
	return objects
}

func drift(applied, real api.Object) ([]string, bool) {
	delta := desiredstate.Delta(api.NewCatalog([]api.Object{applied}), api.NewCatalog([]api.Object{real}))
	var paths []string
	for _, object := range delta.Objects {
		for _, field := range object.Fields {
			paths = append(paths, field.String())
		}
	}
	return paths, delta.Overflow
}

func settledDiff(read diffRead, reread func() (diffRead, error), moved func(basis) (bool, error)) (diffRead, error) {
	for attempt := 0; ; attempt++ {
		changed, err := moved(read.basis)
		switch {
		case err != nil:
			return diffRead{}, err
		case !changed:
			return read, nil
		case attempt == 1:
			read.warnings = append(read.warnings, warned(diffBasisMoving,
				"the context's records moved twice while diff read them, so this comparison may join two of their states",
				"repeat "+contextCommand(read.context.Name, "diff")+" once the running operation settles"))
			return read, nil
		}
		if read, err = reread(); err != nil {
			return diffRead{}, err
		}
	}
}

func (s Service) basisMoved(ctx context.Context, store recordReader, planned basis) (bool, error) {
	_, _, _, err := s.verifyBasis(ctx, store, planned, func(basis) error { return errDiffBasisMoved })
	if errors.Is(err, errDiffBasisMoved) {
		return true, nil
	}
	return false, err
}

func mapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func (r diffRead) abandonedSide(identity string) RealSide {
	blocks := slices.Clone(r.abandoned[identity])
	for _, carrier := range r.carriers[identity] {
		blocks = append(blocks, r.abandoned[carrier]...)
	}
	if len(blocks) == 0 {
		return RealSide{}
	}
	slices.Sort(blocks)
	return RealSide{Source: sideApplied, State: sideUnknown,
		Reason: "destroy " + r.operation.ID + " abandoned " + strings.Join(slices.Compact(blocks), ", ") + " in place on its host"}
}

func recordedSide(read diffRead, identity string) RealSide {
	side := RealSide{Source: sideApplied, State: sideAbsent}
	current := read.operation
	status, named := read.realized[identity]
	switch {
	case read.owning.ID == "":
		side.Reason = "no operation of this context realized it"
	case named && status == RealizationDone:
		return read.appliedSide(identity, true)
	case named && status == RealizationPending && current.Verb == reconciliation.Destroy:
		side.Reason = "destroy " + current.ID + " took it back"
	case named && status == RealizationPending:
		side.Reason = "apply " + current.ID + " has not realized it"
	case named && current.Verb == reconciliation.Destroy && read.partlyRemoved(identity):
		removed, remaining := read.removalOf(identity)
		side.State = sideUnknown
		if read.retained[identity] || slices.ContainsFunc(read.carriers[identity], func(carrier string) bool { return read.retained[carrier] }) {
			side.Reason = "destroy " + current.ID + " completed removal steps " + strings.Join(removed, ", ") +
				" and has yet to finish " + strings.Join(remaining, ", ")
		} else {
			side.Reason = "destroy " + current.ID + " has removed " + strings.Join(removed, ", ") + " and not yet " + strings.Join(remaining, ", ")
		}
	case named:
		side.State, side.Remedy = sideUnknown, reviewStatus(read.context.Name)
		side.Reason = "its blocks read " + string(status) + ": " + strings.Join(read.blocksOf(identity), ", ")
	case current.Verb == reconciliation.Destroy && current.State == reconciliation.OperationDone && !trimmed(current):
		side.Reason = "destroy " + current.ID + " took it back"
	default:
		return read.appliedSide(identity, false)
	}
	return side
}

func (r diffRead) appliedSide(identity string, realized bool) RealSide {
	side := RealSide{Source: sideApplied, State: sidePresent}
	if r.appliedReason != "" {
		side.State, side.Reason = sideUnknown, r.appliedReason
		return side
	}
	kind, name, _ := strings.Cut(identity, "/")
	applied, found := r.applied.authored.Find(api.Kind(kind), name)
	switch {
	case found:
		side.Object = canonicalObject(applied)
	case realized:
		side.State, side.Remedy = sideUnknown, reviewStatus(r.context.Name)
		side.Reason = "the input revision " + r.owning.Revision + " that apply " + r.owning.ID + " froze does not declare it"
	default:
		side.State, side.Reason = sideAbsent, "apply "+r.owning.ID+" did not declare it"
	}
	return side
}

// partlyRemoved reports a removal that proved some of an object's blocks gone
// and has not yet run the others, which proves nothing of the object as a whole.
func (r diffRead) partlyRemoved(identity string) bool {
	removed, remaining := r.removalOf(identity)
	return len(removed) != 0 && len(remaining) != 0 && !slices.ContainsFunc(r.plan.Blocks, func(block reconciliation.Block) bool {
		state := r.states.Of(block.ID)
		return r.realizes(block, identity) && (unproved(state) || state == reconciliation.BlockFailed)
	})
}

func (r diffRead) removalOf(identity string) ([]string, []string) {
	var removed, remaining []string
	for _, block := range r.plan.Blocks {
		switch {
		case !r.realizes(block, identity):
		case r.states.Of(block.ID) == reconciliation.BlockDone:
			removed = append(removed, block.ID)
		default:
			remaining = append(remaining, block.ID)
		}
	}
	return removed, remaining
}

func (r diffRead) blocksOf(identity string) []string {
	var unsettled, named []string
	for _, block := range r.plan.Blocks {
		if !r.realizes(block, identity) {
			continue
		}
		named = append(named, block.ID)
		if r.states.Of(block.ID) != reconciliation.BlockDone {
			unsettled = append(unsettled, block.ID)
		}
	}
	if len(unsettled) != 0 {
		return unsettled
	}
	if len(named) != 0 {
		return named
	}
	for _, block := range r.owningPlan.Blocks {
		if r.realizes(block, identity) {
			named = append(named, block.ID)
		}
	}
	return named
}
