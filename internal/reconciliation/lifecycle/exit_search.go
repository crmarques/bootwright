package lifecycle

import (
	"context"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type takeBackImpact int

const (
	impactNone takeBackImpact = iota
	impactRelease
	impactErase
)

func (i takeBackImpact) String() string { return [...]string{"none", "release", "erase"}[i] }

type takeBackExit struct {
	seed    stagedFloor
	scope   []string
	impact  takeBackImpact
	impacts []string
}

func (e takeBackExit) command(name string) string {
	text := contextCommand(name, "destroy --dry-run", e.seed.flags()...) + " (" + strconv.Itoa(len(e.scope)) + " steps, impact " + e.impact.String()
	if shown := e.impacts[:min(len(e.impacts), 3)]; len(shown) != 0 {
		text += ": " + strings.Join(shown, ", ")
		if more := len(e.impacts) - len(shown); more != 0 {
			text += " and " + strconv.Itoa(more) + " more"
		}
	}
	return text + ")"
}

func (s engine) exitFrom(ctx context.Context, name string, refused stagedFloor, held liveState, err error) error {
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != destroyStageKeepsHost.Code {
		return err
	}
	exit := s.exitRemedy(ctx, name, refused, held)
	if exit == "" {
		return err
	}
	return destroyStageKeepsHost.Fail(reported[0].Message, reported[0].Remediation+"; "+exit)
}

func (s engine) exitRemedy(ctx context.Context, name string, refused stagedFloor, held liveState) string {
	live := held.scope.owned
	var seeded []string
	for _, block := range live.Blocks {
		if refused.seeds(live, block) {
			seeded = append(seeded, block.ID)
		}
	}
	var covering, before []takeBackExit
	for _, seed := range takeBackSeeds(live, refused, seeded) {
		scope, answer, err := s.takeBackScope(ctx, name, seed, held)
		if err != nil || len(scope) == 0 {
			continue
		}
		exit, err := s.impactOf(ctx, live, seed, scope, answer, held.scope.records)
		if err != nil {
			continue
		}
		switch {
		case !slices.ContainsFunc(seeded, func(id string) bool { return !slices.Contains(scope, id) }):
			covering = append(covering, exit)
		case seed.stage != refused.stage && seed.stage.AtOrAbove(refused.stage) && slices.Equal(seed.clusters, refused.clusters):
			before = append(before, exit)
		}
	}
	slices.SortStableFunc(covering, exitOrder)
	slices.SortStableFunc(before, exitOrder)
	if len(covering) != 0 {
		return "the least harmful take-back admitted over these records is " + covering[0].command(name)
	}
	if len(before) != 0 {
		return "or take back in two steps: first " + before[0].command(name) + ", then " + contextCommand(name, "destroy --dry-run", refused.flags()...)
	}
	return ""
}

func takeBackSeeds(live reconciliation.Plan, refused stagedFloor, seeded []string) []stagedFloor {
	var owners []string
	for _, id := range seeded {
		if block, found := live.Block(id); found {
			owners = append(owners, reconciliation.ClusterOwners(live, block)...)
		}
	}
	owners = slices.Compact(slices.Sorted(slices.Values(owners)))
	sets := [][]string{nil}
	if len(refused.clusters) != 0 {
		sets = append(sets, refused.clusters)
	}
	if len(owners) != 0 {
		sets = append(sets, owners)
	}
	for _, owner := range owners {
		sets = append(sets, []string{owner})
	}
	var seeds []stagedFloor
	for _, stage := range reconciliation.Floors() {
		for _, clusters := range sets {
			if len(clusters) != 0 && !reconciliation.NarrowsToClusters(stage) {
				continue
			}
			seed := stagedFloor{stage: stage, clusters: slices.Clone(clusters)}
			if !seed.same(refused) && !slices.ContainsFunc(seeds, seed.same) {
				seeds = append(seeds, seed)
			}
		}
	}
	return seeds
}

func (s engine) impactOf(ctx context.Context, live reconciliation.Plan, seed stagedFloor, scope []string, answer keptAnswer, records func(context.Context, string) (RemovalRecords, error)) (takeBackExit, error) {
	exit := takeBackExit{seed: seed, scope: scope}
	owned, err := live.RetainClosed(scope)
	if err != nil {
		return exit, err
	}
	removal, err := s.removalOf(ctx, owned, operationstore.Executable{}, removalInputs{relaxations: s.command.relaxing.machines(), unregistered: s.command.relaxing.unregisteredMachines(),
		nothing: s.nothingRecorded(records), keptHosts: answer.hosts, blanks: answer.blanks})
	if err != nil {
		return exit, err
	}
	note := func(impact takeBackImpact, text string) {
		exit.impact = max(exit.impact, impact)
		exit.impacts = append(exit.impacts, text)
	}
	for _, block := range removal.Blocks {
		capability := s.capabilityOf(block)
		if block.Kind == string(api.Machine) {
			if deletion, deletes := capability.(MachineDeletion); deletes && deletion.DeletesMachine(block) {
				note(impactErase, "deletes Machine/"+block.Object)
			} else if release, releases := capability.(MachineRelease); releases && release.ReleasesMachine(block) {
				note(impactRelease, "releases Machine/"+block.Object)
			}
		}
		if slices.Contains(block.Consumes, reconciliation.AuthorizationDataLoss) {
			note(impactErase, "the removal of "+block.ID+" needs data-loss")
		}
	}
	slices.Sort(exit.impacts)
	return exit, nil
}

func exitOrder(a, b takeBackExit) int {
	if a.impact != b.impact {
		return int(a.impact) - int(b.impact)
	}
	if len(a.scope) != len(b.scope) {
		return len(a.scope) - len(b.scope)
	}
	if (len(a.seed.clusters) == 0) != (len(b.seed.clusters) == 0) {
		return len(b.seed.clusters) - len(a.seed.clusters)
	}
	return strings.Compare(strings.Join(a.seed.flags(), " "), strings.Join(b.seed.flags(), " "))
}
