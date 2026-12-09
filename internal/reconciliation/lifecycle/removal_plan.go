package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

// freshDestroy plans removal from the plan the operation being removed froze,
// so a build whose derivation has moved since still removes exactly the effects
// that exist. It reads no desired state: the frozen requests are the effects,
// and this executable only reads them.
//
// An apply that started no block owns nothing, so its removal carries no block:
// it registers, performs nothing and completes, which releases what the apply
// claimed and leaves the context at rest rather than holding an apply that only
// the exact input it froze could ever continue. startedNothing says the caller
// proved the operation is such an apply (mayHaveStartedNothing). Anywhere else
// an empty set means the operation contradicts its own block records, and a
// removal of nothing would release the material the effects still on the host
// need, so it refuses.
func (s engine) freshDestroy(ctx context.Context, contextName string, frozenBy operationstore.Executable, source string, scope removalScope, startedNothing bool) (operationPlan, error) {
	if scope.started == 0 && !startedNothing {
		return operationPlan{}, engineRecordsContradict.Fail(
			"the operation this removal supersedes records no block it still owns",
			reviewStatus(contextName))
	}
	if err := s.proveContracts(scope.owned, scope.contracts); err != nil {
		return operationPlan{}, engineOtherBuild.Fail(contractMessage(err), removeWith(frozenBy))
	}
	plan, err := s.removalOf(ctx, scope.owned, frozenBy, removalInputs{relaxations: s.command.relaxing.machines(), unregistered: s.command.relaxing.unregisteredMachines(), poweredOff: s.command.relaxing.poweredOffMachines(), recorded: s.recordedShape(scope.records), keptHosts: scope.keptHosts, blanks: scope.blanks, context: contextName})
	var unlisted []diagnostics.Diagnostic
	if err == nil {
		plan, unlisted, err = s.withOrphans(ctx, contextName, plan, !scope.narrowed)
	}
	if err != nil {
		return operationPlan{}, err
	}
	return operationPlan{
		fresh: true, unlisted: unlisted, verb: reconciliation.Destroy, plan: plan,
		source: source, reopen: scope.presents.lineage, presents: scope.presents, replacements: scope.inherited, release: scope.release, takes: scope.operations,
	}, nil
}

// withOrphans freezes every custodied or kept entry no step of a whole removal produces, or warns when custody cannot be listed.
func (s Service) withOrphans(ctx context.Context, contextName string, plan reconciliation.Plan, whole bool) (reconciliation.Plan, []diagnostics.Diagnostic, error) {
	held, err := s.binder.HeldProduced(ctx, custody.ReadProducedRequest{ContextName: contextName})
	if _, unreadable := unreadableMaterial(err); unreadable {
		if refused := refusePendingWithdrawal(plan, nil, true, contextName); refused != nil {
			return reconciliation.Plan{}, nil, refused
		}
		return plan, []diagnostics.Diagnostic{s.unlistedCustody(ctx, contextName, err)}, nil
	}
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	var keys []string
	for _, entry := range held {
		keys = append(keys, entry.Block+"/"+entry.Name)
	}
	if err := refusePendingWithdrawal(plan, keys, false, contextName); err != nil || !whole {
		return plan, nil, err
	}
	kept, err := s.keptEntries(plan)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	frozen := frozenCustody(plan, nil)
	var orphans []string
	for _, key := range append(keys, kept...) {
		if !slices.Contains(frozen, key) {
			orphans = append(orphans, key)
		}
	}
	slices.Sort(orphans)
	if plan, err = plan.WithWithdraws(slices.Compact(orphans)); err != nil {
		return reconciliation.Plan{}, nil, err
	}
	return plan, nil, refusePendingWithdrawal(plan, keys, false, contextName)
}

func (s Service) keptEntries(plan reconciliation.Plan) ([]string, error) {
	var entries []string
	for _, block := range plan.Blocks {
		keeper, keeps := s.capabilityOf(block).(Keeper)
		if !keeps {
			continue
		}
		entry, kept, err := keeper.Keeps(block)
		if err != nil {
			return nil, err
		}
		if _, produced := plan.Block(entry.Block); kept && !produced {
			entries = append(entries, entry.Block+"/"+entry.Name)
		}
	}
	return entries, nil
}

func refusePendingWithdrawal(plan reconciliation.Plan, held []string, unlisted bool, contextName string) error {
	pending := func(entry string) bool {
		return strings.HasSuffix(entry, pendingSuffix) && (unlisted || slices.Contains(held, entry))
	}
	refuse := func(entry, name string) error {
		return engineCredentialPending.Fail("this destroy would withdraw "+entry+", a pending administrator credential no command exports, while the cluster it opens stays",
			"finish the retained update with bootwright cluster update-admin-creds --context "+contextName+name+", then repeat the destroy")
	}
	for _, block := range plan.Blocks {
		if block.Inverse == nil {
			continue
		}
		for _, effect := range block.Inverse.Effects {
			entry, custodied := reconciliation.CustodyEntryOf(effect)
			if !custodied || effect.Class != reconciliation.EffectData || !pending(entry) {
				continue
			}
			cluster := block.Object
			if location, err := reconciliation.ParseLocation(effect.Location); err == nil && location.Name != "" {
				cluster = location.Name
			}
			return refuse(entry, " --name "+cluster)
		}
	}
	for _, entry := range plan.Withdraws {
		if pending(entry) {
			return refuse(entry, "")
		}
	}
	return nil
}

// unlistedCustody names the keyring's path and the store's words, never its content.
func (s Service) unlistedCustody(ctx context.Context, contextName string, cause error) diagnostics.Diagnostic {
	reported := diagnostics.Of(cause)
	keyring := "the keyring of context " + contextName
	if s.options.Paths != nil {
		if paths, _, err := s.options.Paths.Paths(ctx, contextName); err == nil {
			for _, place := range paths {
				if place.Kind == "store" {
					keyring = "the keyring at " + place.Path + "/secrets"
				}
			}
		}
	}
	return warned(planAccessOutlivesDestroy,
		"this destroy cannot list the entries custody holds ("+reported[0].Code+": "+keyring+" reports "+reported[0].Message+"), so it freezes no withdrawal; it takes the infrastructure back and its completion refuses until the keyring reads again",
		keyringRemedy(contextName, cause)+", then repeat the destroy to complete it; or run "+lostBindingExit(contextName)+", which abandons what custody holds")
}

// stopsFirst names the objects whose removal the quiescence gate refuses while
// they run, so the plan says what to stop before the operator confirms it.
func (s Service) stopsFirst(plan reconciliation.Plan, phases removalPhases) []string {
	var named []string
	for _, block := range plan.Blocks {
		if phases.machines[block.ID] || phases.preStopMachines[block.ID] || block.Relaxation == Abandon {
			continue
		}
		capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
		if !ok {
			continue
		}
		if contractOf(capability).ProbesQuiescence && !slices.Contains(named, block.Object) {
			named = append(named, block.Object)
		}
	}
	return named
}

// removalOf turns the frozen blocks an operation still owns into the plan that
// removes them. Every block keeps the identity, implementation, content digest
// and request its apply froze; its capability supplies only what removing it
// decides, so the plan describes the effects that exist rather than the effects
// this executable would create from the same input today.
func (s Service) removalOf(ctx context.Context, owned reconciliation.Plan, executable operationstore.Executable, inputs removalInputs) (reconciliation.Plan, error) {
	inverted, err := invertOwned(owned)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	if inputs.relaxations, err = expandedAbandonment(s.capabilities, owned, inputs.relaxations); err != nil {
		return reconciliation.Plan{}, err
	}
	definitions := make([]reconciliation.BlockDefinition, 0, len(inverted.Blocks))
	claims := map[string]removalClaim{}
	for _, block := range inverted.Blocks {
		removal, relaxation, err := s.removalFor(ctx, block, executable, inputs)
		if err != nil {
			return reconciliation.Plan{}, err
		}
		claims[block.ID] = claimOf(removal)
		definition := block.BlockDefinition
		definition.Relaxation = relaxation.method
		definition.Dependencies = slices.Clone(definition.Dependencies)
		// Requirements are already resolved into the frozen dependencies this
		// removal inverted, and a subset may no longer contain the block a
		// requirement names.
		definition.Requires = nil
		definition.Description, definition.Impacts = removal.Description, removal.Impacts
		blanks := inputs.blanks[block.ID]
		blanking := blankEffects(blanks)
		definition.Consumes, definition.Groups = reconciliation.ConsumedBy(blanking), removal.Groups
		draft := inverseOf(answerOnly(removal.Recorded), nil, inputs.keptHosts[block.ID], blanks, "", "", nil)
		definition.Inverse = withRelaxed(withEffects(withOrder(draft, frozenStep{}, removal.ReplaySafe), blanking, ""), relaxation.loci)
		definitions = append(definitions, definition)
	}
	plan, err := reconciliation.NewPlan(reconciliation.Destroy, definitions)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	return s.freezeInverse(plan, claims, inputs.relaxations, inputs.context)
}

func (s Service) removalFor(ctx context.Context, block reconciliation.Block, executable operationstore.Executable, inputs removalInputs) (Removal, blockRelaxation, error) {
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !ok {
		return Removal{}, blockRelaxation{}, engineOtherBuild.Fail(
			"this executable provides no "+block.Implementation+" to remove the block "+block.ID+" with",
			removeWith(executable))
	}
	removal, err := capability.Removal(ctx, withWaivedRoots(block, waivedMachines(inputs.relaxations)))
	if err == nil {
		_, err = capability.Facts(block)
	}
	if err != nil {
		return Removal{}, blockRelaxation{}, unreadable(block, executable, err)
	}
	if err := s.misLinked(block); err != nil {
		return Removal{}, blockRelaxation{}, err
	}
	block.Relaxation = ""
	replaySafe := removal.ReplaySafe
	if hosts := inputs.keptHosts[block.ID]; len(hosts) != 0 {
		removal, err = keptRemoval(ctx, capability, block, executable)
		removal = blankedRemoval(removal, inputs.blanks[block.ID])
		removal.ReplaySafe = replaySafe
		return removal, blockRelaxation{}, err
	}
	removal, relaxation, err := s.selectedRemoval(ctx, capability, block, removal, inputs)
	removal.ReplaySafe = replaySafe
	return removal, relaxation, err
}

func keptRemoval(ctx context.Context, capability Capability, block reconciliation.Block, executable operationstore.Executable) (Removal, error) {
	kept, keeps := capability.(KeptHostRemoval)
	if !keeps {
		return Removal{}, engineOtherBuild.Fail("this executable cannot take back the block "+block.ID+" while the Machines it runs on stay", removeWith(executable))
	}
	removal, err := kept.KeptHostsRemoval(ctx, block)
	if err != nil {
		return Removal{}, unreadable(block, executable, err)
	}
	return removal, nil
}

func blankedRemoval(removal Removal, machines []string) Removal {
	if len(machines) == 0 {
		return removal
	}
	removal.Impacts = slices.Clone(removal.Impacts)
	for _, machine := range machines {
		removal.Impacts = append(removal.Impacts, "blank the root disk of Machine/"+machine+", erasing the system installed on it",
			"keep the data disks and TPM state of Machine/"+machine+" with their contents")
	}
	removal.Effects = slices.Concat(removal.Effects, blankEffects(machines))
	slices.SortFunc(removal.Effects, reconciliation.CompareEffects)
	return removal
}

func blankEffects(machines []string) []reconciliation.LocatedEffect {
	effects := make([]reconciliation.LocatedEffect, 0, len(machines))
	for _, machine := range machines {
		effects = append(effects, reconciliation.BlankedRoot(machine))
	}
	return effects
}

// invertOwned shapes the owned set as a removal. An apply's plan is inverted so
// every block waits on its own dependents; a removal's own plan already is that
// inverse and is only narrowed, which drops the edges to blocks it no longer
// carries.
func invertOwned(owned reconciliation.Plan) (reconciliation.Plan, error) {
	if owned.Verb == reconciliation.Apply {
		return owned.Inverse()
	}
	owned = removalGraph(owned)
	identities := make([]string, 0, len(owned.Blocks))
	owned.Blocks = slices.Clone(owned.Blocks)
	for index, block := range owned.Blocks {
		identities = append(identities, block.ID)
		owned.Blocks[index].Inverse, owned.Blocks[index].Consumes = nil, nil
		owned.Blocks[index].Impacts = slices.DeleteFunc(slices.Clone(block.Impacts), func(impact string) bool {
			_, _, withdraws := exportOfImpact(impact)
			return withdraws
		})
	}
	return owned.Retain(identities)
}

// unreadable reports a frozen block this executable cannot read, naming what it
// holds and the executable that wrote it, so the remedy is a command rather
// than the obstacle that stopped it.
func unreadable(block reconciliation.Block, executable operationstore.Executable, err error) error {
	detail := ": " + err.Error()
	if reported := diagnostics.Of(err); len(reported) != 0 {
		detail = ": " + reported[0].Message
	}
	return engineOtherBuild.Fail(
		"the request the block "+block.ID+" froze cannot be read by this executable"+detail,
		removeWith(executable))
}

// removeWith names the executable that registered what is being removed, or
// the record itself when that executable carries no identity.
func removeWith(executable operationstore.Executable) string {
	return "remove it with " + registeredWith(executable)
}

type Undoing struct {
	Effect reconciliation.LocatedEffect
	Impact string
}

func ReleasedMedia(machine string) reconciliation.LocatedEffect {
	return reconciliation.RemovedEffect(reconciliation.EffectConfiguration, reconciliation.LocationMachine+"/"+machine+"/"+reconciliation.MachineBMC,
		"the virtual optical media in Machine/"+machine+"'s BMC, released before its erase boots and ejected with the trust it set after")
}

func UndoneEffects(undoings []Undoing) []reconciliation.LocatedEffect {
	effects := make([]reconciliation.LocatedEffect, 0, len(undoings))
	for _, undoing := range undoings {
		effects = append(effects, undoing.Effect)
	}
	return effects
}

func UndoneImpacts(undoings []Undoing, absent []string) []string {
	var impacts []string
	for _, undoing := range undoings {
		if undoing.Impact == "" || undoing.Effect.Disposition.Kind != reconciliation.DispositionRemoved || slices.Contains(absent, undoing.Effect.Key()) {
			continue
		}
		impacts = append(impacts, undoing.Impact)
	}
	return impacts
}
