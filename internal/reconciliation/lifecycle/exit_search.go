package lifecycle

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type takeBackImpact int

const (
	impactNone takeBackImpact = iota
	impactRelease
	impactWithdraw
	impactErase
)

func (i takeBackImpact) String() string {
	return [...]string{"none", "release", "withdraw", "erase"}[i]
}

type takeBackExit struct {
	seed    stagedFloor
	scope   []string
	impact  takeBackImpact
	impacts []string
}

func (e takeBackExit) exit() diagnostics.Exit {
	return stagedDestroyExit(e.seed)
}

func stagedDestroyExit(floor stagedFloor) diagnostics.Exit {
	return diagnostics.Exit{Kind: diagnostics.ExitStagedDestroy, Args: floor.flags()}
}

func (e takeBackExit) command(name string) string {
	text := renderExit(name, e.exit()) + " (" + strconv.Itoa(len(e.scope)) + " steps, impact " + e.impact.String()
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
	text, found := s.exitRemedy(ctx, name, refused, held)
	if len(found) == 0 {
		return err
	}
	return destroyStageKeepsHost.FailWith(reported[0].Message, reported[0].Remediation+"; "+text, append(slices.Clone(reported[0].Exits), found...))
}

func (s engine) exitRemedy(ctx context.Context, name string, refused stagedFloor, held liveState) (string, []diagnostics.Exit) {
	live := held.scope.owned
	var seeded []string
	for _, block := range live.Blocks {
		if refused.seeds(live, block, s.isStep(block)) {
			seeded = append(seeded, block.ID)
		}
	}
	covering, before := s.takeBacksCovering(ctx, name, held, refused, seeded)
	if len(covering) != 0 {
		return "the least harmful take-back admitted over these records is " + covering[0].command(name), []diagnostics.Exit{covering[0].exit()}
	}
	if len(before) != 0 {
		then := stagedDestroyExit(refused)
		return "or take back in two steps: first " + before[0].command(name) + ", then " + renderExit(name, then), []diagnostics.Exit{before[0].exit(), then}
	}
	return "", nil
}

func (s engine) smallestTakeBack(ctx context.Context, name string, held liveState, targets []string) (takeBackExit, bool) {
	covering, _ := s.takeBacksCovering(ctx, name, held, stagedFloor{}, targets)
	if len(covering) == 0 {
		return takeBackExit{}, false
	}
	return covering[0], true
}

func (s engine) takeBacksCovering(ctx context.Context, name string, held liveState, refused stagedFloor, targets []string) ([]takeBackExit, []takeBackExit) {
	live := held.scope.owned
	var covering, before []takeBackExit
	for _, seed := range slices.Concat(objectSeeds(live, refused, targets), takeBackSeeds(live, refused, targets)) {
		scope, answer, err := s.takeBackScope(ctx, name, seed, held)
		if err != nil || len(scope) == 0 {
			continue
		}
		exit, err := s.impactOf(ctx, live, seed, scope, answer, held.scope.records)
		if err != nil {
			continue
		}
		switch {
		case !slices.ContainsFunc(targets, func(id string) bool { return !slices.Contains(scope, id) }):
			covering = append(covering, exit)
		case refused.staged() && !seed.seeded() && !refused.seeded() && seed.stage != refused.stage && seed.stage.AtOrAbove(refused.stage) && slices.Equal(seed.clusters, refused.clusters):
			before = append(before, exit)
		}
	}
	slices.SortStableFunc(covering, exitOrder)
	slices.SortStableFunc(before, exitOrder)
	return covering, before
}

func renderExit(name string, exit diagnostics.Exit) string {
	switch exit.Kind {
	case diagnostics.ExitStagedDestroy:
		return contextCommand(name, "destroy --dry-run", exit.Args...)
	case diagnostics.ExitChangeInput:
		edits := make([]string, 0, len(exit.Args))
		for _, arg := range exit.Args {
			action, target, _ := strings.Cut(arg, " ")
			switch action {
			case inputRemove:
				edits = append(edits, "remove "+target+" from the input")
			case inputRestore:
				edits = append(edits, "restore "+target+" to the input")
			case inputRevert:
				edits = append(edits, "revert "+target)
			default:
				edits = append(edits, arg)
			}
		}
		return strings.Join(edits, ", ")
	}
	return ""
}

const (
	inputRemove  = "remove"
	inputRestore = "restore"
	inputRevert  = "revert"
)

func inputEdit(action, target string) string {
	return action + " " + target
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

func objectSeeds(live reconciliation.Plan, refused stagedFloor, targets []string) []stagedFloor {
	var objects []string
	for _, id := range targets {
		if block, found := live.Block(id); found && block.Stage.AtOrAbove(reconciliation.StageInfrastructureServices) {
			objects = append(objects, reconciliation.ObjectSeedOf(block.BlockDefinition))
		}
	}
	objects = slices.Compact(slices.Sorted(slices.Values(objects)))
	var seeds []stagedFloor
	add := func(seed stagedFloor) {
		if !seed.same(refused) && !slices.ContainsFunc(seeds, seed.same) {
			seeds = append(seeds, seed)
		}
	}
	if len(objects) > 1 {
		add(stagedFloor{objects: objects})
	}
	for _, object := range objects {
		add(stagedFloor{objects: []string{object}})
	}
	return seeds
}

func (s engine) impactOf(ctx context.Context, live reconciliation.Plan, seed stagedFloor, scope []string, answer keptAnswer, records func(context.Context, string) (RemovalRecords, error)) (takeBackExit, error) {
	exit := takeBackExit{seed: seed, scope: scope}
	owned, err := live.RetainClosed(scope)
	if err != nil {
		return exit, err
	}
	removal, err := s.removalOf(ctx, owned, operationstore.Executable{}, removalInputs{relaxations: s.command.relaxing.machines(), unregistered: s.command.relaxing.unregisteredMachines(), poweredOff: s.command.relaxing.poweredOffMachines(),
		recorded: s.recordedShape(records), keptHosts: answer.hosts, blanks: answer.blanks})
	if err != nil {
		return exit, err
	}
	note := func(impact takeBackImpact, text string) {
		exit.impact = max(exit.impact, impact)
		exit.impacts = append(exit.impacts, text)
	}
	for _, block := range removal.Blocks {
		capability := s.capabilityOf(block)
		if s.isStep(block) {
			if deletion, deletes := capability.(MachineDeletion); deletes && deletion.DeletesMachine(block) {
				note(impactErase, "deletes Machine/"+block.Object)
			} else if release, releases := capability.(MachineRelease); releases && release.ReleasesMachine(block) {
				note(impactRelease, "releases Machine/"+block.Object)
			}
		}
		erases, withdrawn := lossesOf(block)
		for _, entry := range withdrawn {
			note(impactWithdraw, "the removal of "+block.ID+" withdraws access to "+entry+"; it needs data-loss")
		}
		if erases {
			note(impactErase, "the removal of "+block.ID+" needs data-loss")
		}
	}
	slices.Sort(exit.impacts)
	return exit, nil
}

func lossesOf(block reconciliation.Block) (bool, []string) {
	if !slices.Contains(block.Consumes, reconciliation.AuthorizationDataLoss) {
		return false, nil
	}
	var effects []reconciliation.LocatedEffect
	if block.Inverse != nil {
		effects = block.Inverse.Effects
	}
	withdrawn := withdrawnAccess(effects)
	erases := len(withdrawn) == 0 || block.Relaxation != "" || len(block.Inverse.Blanks) != 0 || slices.ContainsFunc(effects, func(effect reconciliation.LocatedEffect) bool {
		return !reconciliation.IsCustody(effect) && effect.Disposition.Kind == reconciliation.DispositionRemoved &&
			(effect.Class == reconciliation.EffectData || effect.Class == reconciliation.EffectDiskOverwrite)
	})
	return erases, withdrawn
}

func exitOrder(a, b takeBackExit) int {
	if a.impact != b.impact {
		return int(a.impact) - int(b.impact)
	}
	if a.seed.seeded() != b.seed.seeded() {
		if a.seed.seeded() {
			return -1
		}
		return 1
	}
	if len(a.scope) != len(b.scope) {
		return len(a.scope) - len(b.scope)
	}
	if (len(a.seed.clusters) == 0) != (len(b.seed.clusters) == 0) {
		return len(b.seed.clusters) - len(a.seed.clusters)
	}
	return strings.Compare(strings.Join(a.seed.flags(), " "), strings.Join(b.seed.flags(), " "))
}
