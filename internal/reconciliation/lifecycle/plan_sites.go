package lifecycle

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// planSites can reopen a frozen revision for a preview. Entry power only uses
// a compilation the decision already read.
func (d decider) planSites(ctx context.Context, view View, decided operationPlan, preview bool) map[string]string {
	sources, ok := d.siteSources(ctx, view, decided)
	if !ok {
		return nil
	}
	state := d.sources.cached(sources)
	if state == nil && preview {
		state, _ = d.sources.compileSources(ctx, sources)
	}
	if state == nil {
		return nil
	}
	sites := map[string]string{}
	for _, object := range state.Effective().OfKind(api.Machine) {
		if site := machine.Site(object); site != "" {
			sites[object.Name()] = site
		}
	}
	return sites
}

func (d decider) siteSources(ctx context.Context, view View, decided operationPlan) (desiredstate.Sources, bool) {
	verb := decided.verb
	revision := decided.basis.revision
	source := decided.source
	if revision == "" || decided.finalize {
		revision = decided.operation.Revision
	}
	if source == "" || decided.finalize {
		source = decided.operation.Source
	}
	if decided.finalize {
		verb = decided.operation.Verb
	}
	if verb == reconciliation.Destroy {
		if source == "" {
			return desiredstate.Sources{}, false
		}
		apply := decided.basis.record
		if apply.ID != source {
			var err error
			apply, err = d.store(view).ReadOperation(ctx, source)
			if err != nil {
				return desiredstate.Sources{}, false
			}
		}
		if apply.Verb != reconciliation.Apply {
			return desiredstate.Sources{}, false
		}
		revision = apply.Revision
	}
	if revision == "" {
		return desiredstate.Sources{}, false
	}
	if revision == view.Identity().Revision {
		return view.Inputs(), true
	}
	sources, err := view.Revision(ctx, revision)
	return sources, err == nil
}

func (s Service) namePlanSites(decided operationPlan, steps []PlanStep) {
	if len(decided.sites) == 0 {
		return
	}
	plan := decided.executionProof.ordered(decided.plan)
	blocks := make(map[string]reconciliation.Block, len(plan.Blocks))
	for _, block := range plan.Blocks {
		blocks[block.ID] = block
	}
	for index := range steps {
		block, found := blocks[steps[index].ID]
		if !found {
			continue
		}
		if !decided.fresh && s.proveContracts(reconciliation.Plan{Blocks: []reconciliation.Block{block}}, decided.operation.Contracts) != nil {
			continue
		}
		if facts, err := s.factsOf(block); err == nil {
			steps[index].Site = commonSite(decided.sites, facts.Hosts)
		}
	}
}

func commonSite(sites map[string]string, hosts []HostLink) string {
	if len(hosts) == 0 {
		return ""
	}
	site := sites[hosts[0].Machine]
	for _, host := range hosts[1:] {
		if sites[host.Machine] != site {
			return ""
		}
	}
	return site
}
