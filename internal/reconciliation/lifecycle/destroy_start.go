package lifecycle

import (
	"context"
	"maps"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type destroyStartPrompter interface {
	PromptDestroyStart(context.Context, Probe) error
}

func (s Service) promptStart(ctx context.Context, name string, decided operationPlan) error {
	switch decided.verb {
	case reconciliation.Apply:
		return s.promptApplyStart(ctx, name, decided)
	case reconciliation.Destroy:
		return s.promptDestroyStart(ctx, name, decided)
	}
	return nil
}

// promptDestroyStart asks before the operation starts, so no prompt waits while
// cleanup settles. A step re-asks a password unread here and refuses on its own,
// so a keep-going removal still completes what does not depend on that Machine.
func (s Service) promptDestroyStart(ctx context.Context, name string, decided operationPlan) error {
	for _, block := range decided.plan.Blocks {
		if decided.states.Of(block.ID) == reconciliation.BlockDone || block.Relaxation == Abandon {
			continue
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		if prompter, ok := capability.(destroyStartPrompter); ok {
			prompter.PromptDestroyStart(ctx, Probe{Context: name, Block: block})
			if err := ctx.Err(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s engine) checkDestroyStart(ctx context.Context, store recordReader, name string, decided operationPlan, material stepMaterial, deferred map[string]error) (map[string]error, error) {
	var held map[string]error
	var chain lineage
	for _, block := range decided.plan.Blocks {
		if decided.states.Of(block.ID) == reconciliation.BlockDone || block.Relaxation == Abandon || deferred[block.ID] != nil {
			continue
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		checker, ok := capability.(startChecker)
		if !ok {
			continue
		}
		if chain == nil && decided.source != "" {
			var err error
			if chain, err = sourceLineage(ctx, store, decided.source); err != nil {
				return nil, err
			}
		}
		owner := ""
		if chain != nil {
			var err error
			if owner, err = chain.ownerFor(block.ID); err != nil {
				return nil, err
			}
		}
		description := ""
		if describer, described := capability.(applyStartDescriber); described {
			description = describer.ApplyStartCheck(block)
		}
		lent, err := material.lendBound(block, ConsumeStartCheck)
		if err != nil {
			return nil, err
		}
		probe := Probe{Context: name, Block: block, ApplyOperation: owner, Material: lent}
		err = s.runStartCheck(ctx, checker, probe, "destroy-start-", description)
		clear(lent)
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return nil, err
		}
		refusal := withCause(err, s.accessUnproved(ctx, name, decided, capability, block))
		if !s.command.keepGoing {
			return nil, refusal
		}
		if held == nil {
			held = map[string]error{}
		}
		held[block.ID] = refusal
	}
	return held, nil
}

func (s engine) accessUnproved(ctx context.Context, name string, decided operationPlan, capability any, block reconciliation.Block) error {
	account := "its declared bootstrap account"
	if namer, ok := capability.(startAccountNamer); ok {
		if named := namer.StartAccount(ctx, block); named != "" {
			account = named
		}
	}
	outcome := "so this destroy started no removal"
	if !decided.fresh {
		outcome = "so this run started no further removal"
	}
	if s.command.keepGoing {
		outcome = "so its removal and every removal ordered after it wait"
	}
	return destroyAccessUnproved.Fail("Machine/"+block.Object+" could not prove first access as "+account+", "+outcome,
		"run "+contextCommand(name, string(reconciliation.Destroy), invocationFlags(decided.floor(), reconciliation.Selection{}, authorizingUnfixed(decided.plan))...)+
			" as an operator who administers Machine/"+block.Object+s.abandonExit(name, decided.floor(), decided.plan, []string{block.ID}))
}

func joinDeferred(source, access map[string]error) map[string]error {
	if len(access) == 0 {
		return source
	}
	joined := map[string]error{}
	maps.Copy(joined, source)
	maps.Copy(joined, access)
	return joined
}

func (s Service) nameStartAccounts(ctx context.Context, decided operationPlan, steps []PlanStep) {
	for index, step := range steps {
		block, found := decided.plan.Block(step.ID)
		if !found || decided.states.Of(block.ID) == reconciliation.BlockDone || block.Relaxation == Abandon {
			continue
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		if namer, ok := capability.(startAccountNamer); ok {
			if account := namer.StartAccount(ctx, block); account != "" {
				steps[index].Description += ", connecting as " + account
			}
		}
	}
}
