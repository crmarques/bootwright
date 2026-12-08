package lifecycle

import (
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type stagedFloor struct {
	stage    reconciliation.Stage
	clusters []string
	objects  []string
}

func floorOf(stage *operationstore.Stage) stagedFloor {
	if stage == nil {
		return stagedFloor{}
	}
	return stagedFloor{stage: stage.Floor, clusters: slices.Clone(stage.Clusters), objects: slices.Clone(stage.Objects)}
}

func (f stagedFloor) staged() bool { return f.stage != "" || f.seeded() }

func (f stagedFloor) seeded() bool { return len(f.objects) != 0 }

func (f stagedFloor) same(other stagedFloor) bool {
	if f.seeded() || other.seeded() {
		return slices.Equal(f.objects, other.objects)
	}
	return f.stage == other.stage && slices.Equal(f.clusters, other.clusters)
}

func (f stagedFloor) covers(other stagedFloor, plan reconciliation.Plan, isStep func(reconciliation.Block) bool) bool {
	if !f.seeded() && !other.seeded() {
		return other.stage.AtOrAbove(f.stage) && (len(f.clusters) == 0 ||
			len(other.clusters) != 0 && !slices.ContainsFunc(other.clusters, func(name string) bool { return !slices.Contains(f.clusters, name) }))
	}
	if f.seeded() && other.seeded() {
		return !slices.ContainsFunc(other.objects, func(object string) bool { return !slices.Contains(f.objects, object) })
	}
	if f.seeded() {
		return false
	}
	return !slices.ContainsFunc(plan.Blocks, func(block reconciliation.Block) bool {
		return other.seeds(plan, block, isStep(block)) && !f.seeds(plan, block, isStep(block))
	})
}

func (f stagedFloor) at(stage reconciliation.Stage) stagedFloor {
	if !reconciliation.NarrowsToClusters(stage) {
		return stagedFloor{stage: stage}
	}
	return stagedFloor{stage: stage, clusters: slices.Clone(f.clusters)}
}

func (f stagedFloor) joined(other stagedFloor) stagedFloor {
	lower := f.stage
	if lower.AtOrAbove(other.stage) {
		lower = other.stage
	}
	if len(f.clusters) == 0 || len(other.clusters) == 0 {
		return stagedFloor{stage: lower}
	}
	return stagedFloor{stage: lower, clusters: slices.Compact(slices.Sorted(slices.Values(slices.Concat(f.clusters, other.clusters))))}.at(lower)
}

func (f stagedFloor) flags() []string {
	if !f.staged() {
		return nil
	}
	if f.seeded() {
		return []string{"--object", strings.Join(f.objects, ",")}
	}
	flags := []string{"--from-stage", string(f.stage)}
	if len(f.clusters) != 0 {
		flags = append(flags, "--clusters", strings.Join(f.clusters, ","))
	}
	return flags
}

func (f stagedFloor) named() string {
	if f.seeded() {
		return "the " + agreeing(f.objects, "object ", "objects ") + strings.Join(f.objects, ", ")
	}
	named := "the " + string(f.stage) + " stage"
	switch len(f.clusters) {
	case 0:
		return named
	case 1:
		return named + " of cluster " + f.clusters[0]
	}
	return named + " of clusters " + strings.Join(f.clusters, ", ")
}

func (f stagedFloor) seeds(plan reconciliation.Plan, block reconciliation.Block, step bool) bool {
	if f.seeded() {
		return block.Stage.AtOrAbove(reconciliation.StageInfrastructureServices) && slices.Contains(f.objects, reconciliation.ObjectSeedOf(block.BlockDefinition))
	}
	return block.Stage.AtOrAbove(f.stage) && (len(f.clusters) == 0 || f.names(plan, block) || f.ownsMachine(block, step))
}

func (f stagedFloor) ownsMachine(block reconciliation.Block, step bool) bool {
	if f.seeded() {
		return step && f.seeds(reconciliation.Plan{}, block, step)
	}
	return f.stage == reconciliation.StageMachines && step && len(block.ClusterOwners) != 0 &&
		!slices.ContainsFunc(block.ClusterOwners, func(owner string) bool { return !slices.Contains(f.clusters, owner) })
}

func (f stagedFloor) names(plan reconciliation.Plan, block reconciliation.Block) bool {
	return slices.ContainsFunc(reconciliation.ClusterOwners(plan, block), func(name string) bool { return slices.Contains(f.clusters, name) })
}

func (f stagedFloor) record(taken []string, power []operationstore.KeptPower) *operationstore.Stage {
	if f.seeded() {
		return &operationstore.Stage{Objects: slices.Clone(f.objects), TakenBack: taken, KeptPower: power}
	}
	return &operationstore.Stage{Floor: f.stage, Clusters: slices.Clone(f.clusters), TakenBack: taken, KeptPower: power}
}

func (s Service) foreignClusters(live reconciliation.Plan, floor stagedFloor, scope []string) ([]string, stagedFloor) {
	var foreign []string
	wider := floor
	for first := true; len(wider.clusters) != 0; first = false {
		var added []string
		for _, block := range live.Blocks {
			owners := reconciliation.ClusterOwners(live, block)
			if !slices.Contains(scope, block.ID) || len(owners) == 0 || wider.names(live, block) {
				continue
			}
			if first {
				foreign = append(foreign, block.ID+" (cluster "+strings.Join(owners, ", cluster ")+")")
			}
			added = append(added, owners...)
		}
		if len(added) == 0 {
			break
		}
		next := wider.joined(stagedFloor{stage: wider.stage, clusters: added})
		if next.same(wider) {
			break
		}
		wider, scope = next, s.closure(live, next)
	}
	return foreign, wider
}

func refuseClusters(name string, floor stagedFloor, held liveState) error {
	if len(floor.clusters) == 0 {
		return nil
	}
	for _, block := range held.whole.Blocks {
		if len(block.ClusterOwners) == 0 && clusterChild(block.BlockDefinition) {
			return engineInputInvalid.Fail("the frozen plan lacks cluster ownership for "+block.ID+", so --clusters cannot narrow a staged destroy of it",
				"take back the whole stage with "+contextCommand(name, "destroy --dry-run", "--from-stage", string(floor.stage))+", or the whole context with "+contextCommand(name, string(reconciliation.Destroy)))
		}
	}
	var planned, atFloor []string
	for _, holding := range held.chain.ownership().Holdings() {
		owners := reconciliation.ClusterOwners(reconciliation.Plan{}, holding.Block)
		planned = append(planned, owners...)
		if holding.Block.Stage.AtOrAbove(floor.stage) {
			atFloor = append(atFloor, owners...)
		}
	}
	if unknown := absent(floor.clusters, planned); len(unknown) != 0 {
		return engineInputInvalid.Fail("--clusters names "+strings.Join(unknown, ", ")+", which "+agreeing(unknown, "owns", "own")+" no step of this context",
			"name the clusters whose steps to take back, or take back the whole stage with "+contextCommand(name, "destroy --dry-run", "--from-stage", string(floor.stage)))
	}
	if idle := absent(floor.clusters, atFloor); len(idle) != 0 {
		remedy := "name only clusters with steps at the " + string(floor.stage) + " stage"
		if lower := floor.at(reconciliation.StageClusters); floor.stage != reconciliation.StageClusters {
			remedy += ", or take back from the clusters stage with " + contextCommand(name, "destroy --dry-run", lower.flags()...)
		}
		return engineInputInvalid.Fail("--clusters names "+strings.Join(idle, ", ")+", which "+agreeing(idle, "holds", "hold")+" nothing at or above the "+string(floor.stage)+" stage",
			remedy)
	}
	return nil
}

func absent(names, held []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(held, name) })
}

func agreeing(names []string, one, many string) string {
	if len(names) == 1 {
		return one
	}
	return many
}

func (s Service) objectFloor(name string, floor stagedFloor, live reconciliation.Plan) (stagedFloor, error) {
	if !floor.seeded() {
		return floor, nil
	}
	resolved := stagedFloor{objects: slices.Clone(floor.objects)}
	for _, object := range floor.objects {
		seeded := false
		for _, block := range live.Blocks {
			if reconciliation.ObjectSeedOf(block.BlockDefinition) != object {
				continue
			}
			switch {
			case block.Stage == reconciliation.StageController:
				return stagedFloor{}, unseedable(name, object, "its step "+block.ID+" belongs to the controller stage, which no staged destroy takes back")
			case s.preparing(block):
				return stagedFloor{}, unseedable(name, object, "its step "+block.ID+" is a hardware claim or an enrollment, which no staged destroy takes back")
			}
			seeded = true
			if resolved.stage == "" || !block.Stage.AtOrAbove(resolved.stage) {
				resolved.stage = block.Stage
			}
		}
		if !seeded {
			return stagedFloor{}, unseedable(name, object, "no step of it this context owns is at or above the infrastructure-services stage")
		}
	}
	return resolved, nil
}

func (s Service) preparing(block reconciliation.Block) bool {
	if block.Stage.AtOrAbove(reconciliation.StageSubstrates) {
		return false
	}
	return slices.ContainsFunc(s.options.Preparations, func(definition PreparationDefinition) bool {
		return slices.ContainsFunc(definition.Bindings, func(binding CapabilityBinding) bool {
			return binding.Kind == block.Kind && binding.Implementation == block.Implementation
		})
	})
}

func unseedable(name, object, reason string) error {
	return engineInputInvalid.Fail("--object "+object+" names no object a staged destroy can take back: "+reason,
		"name an object whose steps this context owns, as "+contextCommand(name, "destroy --dry-run")+" shows them, or take back a stage with "+contextCommand(name, "destroy --dry-run", "--from-stage", string(reconciliation.StageSubstrates)))
}
