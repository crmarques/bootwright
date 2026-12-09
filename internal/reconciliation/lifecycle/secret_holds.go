package lifecycle

import (
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

func (s Service) SecretHolds(ctx context.Context, name string) (custody.Holds, error) {
	if err := s.available(ctx); err != nil {
		return custody.Holds{}, err
	}
	running, err := impliedEvidence(reconciliation.Apply, reconciliation.OperationRunning, false)
	if err != nil {
		return custody.Holds{}, err
	}
	var holds custody.Holds
	var search exitSearch
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		raised := readsAs(view, running)
		if index.Current == "" {
			holds.Registering = raised
			return nil
		}
		current, err := store.ReadOperation(ctx, index.Current)
		if err != nil {
			return err
		}
		holds.Registering = raised && (current.Verb != reconciliation.Apply || current.State != reconciliation.OperationRunning)
		plan, err := store.ReadPlan(ctx, current.ID)
		if err != nil {
			return err
		}
		states, err := store.BlockStates(ctx, current.ID, plan)
		if err != nil {
			return err
		}
		chain, err := ownedLineage(ctx, store, lineageMember{operation: current, plan: plan, states: states})
		if err != nil {
			return err
		}
		holds.Bindings = s.stepHolds(chain)
		return s.restOf(ctx, store, name, current, plan, states, index, &holds, &search)
	})
	if err != nil {
		return custody.Holds{}, err
	}
	s.exitsOf(ctx, name, search, &holds)
	return holds, nil
}

// exitSearch is the live state a leafless holder's take-back is searched over,
// which runs once the lifecycle read returned.
type exitSearch struct {
	live    *liveState
	targets map[string][]string
}

// restOf reports whether the lineage is at rest and, if not, the command that
// finishes it; at rest it reads what the exit search of a leafless holder needs.
func (s Service) restOf(ctx context.Context, store OperationStore, name string, current operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates, index operationstore.Index, holds *custody.Holds, search *exitSearch) error {
	unfinished, err := operationstore.UnfinishedUpdate(ctx, store, index)
	if err != nil {
		return err
	}
	switch {
	case unfinished != "":
		holds.Finish = contextCommand(name, string(reconciliation.Apply))
	case !operationstore.UpdatesRide(current):
		holds.Finish = contextCommand(name, string(current.Verb), invocationFlags(floorOf(current.Stage), reconciliation.Selection{}, authorizingUnfixed(plan))...)
	}
	holds.AtRest = holds.Finish == "" && !holds.Registering
	search.targets = map[string][]string{}
	for _, hold := range holds.Bindings {
		for secret, steps := range hold.Unleafed {
			search.targets[secret] = joinBindings(search.targets[secret], steps...)
		}
	}
	if !holds.AtRest || len(search.targets) == 0 {
		return nil
	}
	live, err := s.serving(command{}).decider(nil).liveOf(ctx, store, name, current, plan, states, nil)
	search.live = &live
	return err
}

func (s Service) exitsOf(ctx context.Context, name string, search exitSearch, holds *custody.Holds) {
	if search.live == nil {
		return
	}
	served := s.serving(command{})
	holds.Exits = map[string]string{}
	for secret, targets := range search.targets {
		if found, ok := served.smallestTakeBack(ctx, name, *search.live, targets); ok {
			holds.Exits[secret] = found.command(name)
		}
	}
}

// stepHolds holds each step's effect material until a removal proves it gone.
func (s Service) stepHolds(chain lineage) []custody.Hold {
	var holds []custody.Hold
	at := map[string]int{}
	for _, member := range chain {
		for _, binding := range member.operation.Bindings {
			if _, named := at[binding]; !named {
				at[binding] = len(holds)
				holds = append(holds, custody.Hold{Binding: binding, Operation: holdingOperation(member.operation, member.observed())})
			}
		}
		for _, update := range member.updates {
			for _, binding := range update.Operation.Bindings {
				if _, named := at[binding]; !named {
					at[binding] = len(holds)
					holds = append(holds, custody.Hold{Binding: binding, Operation: holdingOperation(update.Operation, observedState(update.Operation, update.Plan, update.States))})
				}
			}
		}
	}
	moves := chain.moves()
	presents := chain.presenting()
	for _, holding := range chain.ownership().Holdings() {
		if chain[holding.Holder].operation.Verb == reconciliation.Destroy && holding.State == reconciliation.BlockDone && holding.Life == reconciliation.LifeAbsent {
			continue
		}
		block := holding.Block
		if holding.Incarnation >= 0 {
			block = holding.Created
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		effect, classified := EffectMaterial(capability, block)
		presentation := presents.of(holding.Block.ID)
		index, presenting := at[presentation]
		if presenting && classified {
			holds[index].Presenting = joinBindings(holds[index].Presenting, effect...)
			holds[index].Unleafed = unleafedIn(holds[index].Unleafed, capability, block, effect)
		}
		bindings := joinBindings(nil, presentation)
		if holding.Incarnation >= 0 {
			bindings = joinBindings(bindings, chain[holding.Incarnation].operation.Bindings...)
		}
		bindings = joinBindings(bindings, moves[holding.Block.ID]...)
		for _, binding := range bindings {
			index, named := at[binding]
			if !named {
				continue
			}
			holds[index].All = holds[index].All || !classified || !presenting
			holds[index].Secrets = joinBindings(holds[index].Secrets, effect...)
		}
	}
	for index := range holds {
		slices.Sort(holds[index].Secrets)
		slices.Sort(holds[index].Presenting)
	}
	return holds
}

// unleafedIn adds each effect Secret of a block its capability declares no
// leaf for, under the block's step.
func unleafedIn(unleafed map[string][]string, capability Capability, block reconciliation.Block, effect []string) map[string][]string {
	leaves, err := declaredLeaves(capability, block, effect)
	for _, secret := range effect {
		if err != nil || !slices.Contains(leaves, secret) {
			if unleafed == nil {
				unleafed = map[string][]string{}
			}
			unleafed[secret] = joinBindings(unleafed[secret], block.ID)
		}
	}
	return unleafed
}

func holdingOperation(operation operationstore.Operation, state reconciliation.OperationState) string {
	return "the " + string(operation.Verb) + " " + operation.ID + " (" + string(state) + ")"
}

func EffectMaterial(capability Capability, block reconciliation.Block) ([]string, bool) {
	effect, classified, err := effectMaterialOf(capability, block)
	return effect, classified && err == nil
}

func effectMaterialOf(capability Capability, block reconciliation.Block) ([]string, bool, error) {
	referencer, named := capability.(SecretReferencer)
	classifier, classifies := capability.(SecretClassifier)
	if !named || !classifies {
		return nil, false, nil
	}
	references, err := referencer.SecretReferences(block)
	if err != nil {
		return nil, false, err
	}
	classes, err := classifier.SecretClasses(block)
	if err != nil {
		return nil, false, err
	}
	var effect []string
	for _, reference := range references {
		if class := classes.Of(reference); class != secrets.AccessCredential && class != secrets.TrustAnchor {
			effect = append(effect, reference)
		}
	}
	return effect, true, nil
}
