package lifecycle

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type BlockFacts struct {
	Block                      string
	Names, RunsOn              []string
	Produced                   []string
	ApplyOnlyMaterial          bool
	ControllerIndependent      bool
	ControllerPrecursor        bool
	PowerTarget                bool
	DeletesMachine             bool
	ReleasesMachine            bool
	RemovesHost                bool
	RetainsRoot                bool
	OnlineRemoval, PreStop     bool
	OnlineRetirement           []string
	HostedOn                   string
	KeepsHosts, RetiresOffline bool
	OnlineKeptHosts            []string
	ContainedBy                []string
	RelaxesMachine             bool
	AbandonsMachine            bool
}

// StagedKept is a staged destroy's kept-host answer from one floor over a finished apply.
type StagedKept struct {
	Floor   reconciliation.Stage
	Scope   []string
	Hosts   map[string][]string
	Blanks  map[string][]string
	Online  map[string]bool
	Power   []operationstore.KeptPower
	Refusal error
}

type BlockReach struct {
	Block     string
	Placement []string
	Reach     []string
	Entry     EntryPower
}

func ContractReach(capabilities CapabilityResolver, applied reconciliation.Plan) ([]BlockReach, error) {
	s := Service{capabilities: capabilities}
	var reaches []BlockReach
	for _, block := range applied.Blocks {
		row := BlockReach{Block: block.ID}
		if declared, declares := s.capabilityOf(block).(EntryPowerDeclarer); declares {
			row.Entry = declared.EntryPower(block)
		}
		var err error
		if row.Placement, err = s.placement(applied, block); err != nil {
			return nil, err
		}
		if row.Reach, err = s.reach(applied, block); err != nil {
			return nil, err
		}
		reaches = append(reaches, row)
	}
	return reaches, nil
}

func ContractFacts(ctx context.Context, capabilities CapabilityResolver, applied, removal reconciliation.Plan) ([]BlockFacts, []StagedKept, error) {
	s := Service{capabilities: capabilities}
	bindings := capabilities.Bindings()
	var facts []BlockFacts
	for _, block := range applied.Blocks {
		fact := BlockFacts{Block: block.ID}
		var err error
		if fact.Names, err = s.namedMachines(applied, block); err != nil {
			return nil, nil, err
		}
		if fact.RunsOn, err = s.reach(applied, block); err != nil {
			return nil, nil, err
		}
		if fact.ContainedBy, _, err = s.containers(applied.Blocks, block); err != nil {
			return nil, nil, err
		}
		capability := s.capabilityOf(block)
		if provider, provides := capability.(ProducedOutputProvider); provides {
			if fact.Produced, err = provider.ProducedOutputs(block); err != nil {
				return nil, nil, err
			}
		}
		scoped, scopes := capability.(ApplyOnlyMaterial)
		fact.ApplyOnlyMaterial = scopes && scoped.ReadsMaterialOnlyInApply(block)
		independent, isIndependent := capability.(ControllerIndependent)
		fact.ControllerIndependent = isIndependent && independent.IndependentOfController(block.BlockDefinition)
		precursor, precedes := capability.(ControllerPrecursor)
		fact.ControllerPrecursor = precedes && precursor.PrecedesController(block.BlockDefinition)
		if removed, found := removal.Block(block.ID); found {
			if err := s.removalFacts(bindings, removed, &fact); err != nil {
				return nil, nil, err
			}
		}
		facts = append(facts, fact)
	}
	states := map[string]reconciliation.BlockState{}
	for _, block := range applied.Blocks {
		states[block.ID] = reconciliation.BlockDone
	}
	held := liveState{scope: removalScope{owned: applied}, states: states, whole: applied}
	var kept []StagedKept
	for _, floor := range reconciliation.Floors() {
		scope, answer, err := s.takeBackScope(ctx, "corpus", stagedFloor{stage: floor}, held)
		kept = append(kept, StagedKept{Floor: floor, Scope: scope, Hosts: answer.hosts, Blanks: answer.blanks, Online: answer.online, Power: answer.power, Refusal: err})
	}
	return facts, kept, nil
}

func ContractStagedScope(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, floor reconciliation.Stage, clusters []string, exits bool) StagedKept {
	s := Service{capabilities: capabilities}.serving(command{})
	states := map[string]reconciliation.BlockState{}
	for _, block := range applied.Blocks {
		states[block.ID] = reconciliation.BlockDone
	}
	member := lineageMember{operation: operationstore.Operation{ID: "corpus", Verb: reconciliation.Apply, State: reconciliation.OperationDone}, plan: applied, states: states}
	held := liveState{chain: lineage{member}, scope: removalScope{owned: applied}, states: states, whole: applied}
	seed := stagedFloor{stage: floor, clusters: clusters}
	if len(clusters) != 0 && !reconciliation.NarrowsToClusters(floor) {
		return StagedKept{Floor: floor, Refusal: engineInputInvalid.Fail("--clusters narrows no "+string(floor)+" stage", "name clusters only with the machines, clusters or add-ons stage")}
	}
	scope, answer, err := s.takeBackScope(ctx, "corpus", seed, held)
	if err != nil && exits {
		err = s.exitFrom(ctx, "corpus", seed, held, err)
	}
	return StagedKept{Floor: floor, Scope: scope, Hosts: answer.hosts, Blanks: answer.blanks, Online: answer.online, Power: answer.power, Refusal: err}
}

func (s Service) removalFacts(bindings []CapabilityBinding, block reconciliation.Block, fact *BlockFacts) error {
	capability := s.capabilityOf(block)
	fact.PowerTarget = managedPowerTarget(bindings, block)
	deletion, deletes := capability.(MachineDeletion)
	fact.DeletesMachine = deletes && deletion.DeletesMachine(block)
	release, releases := capability.(MachineRelease)
	fact.ReleasesMachine = releases && release.ReleasesMachine(block)
	coverage := s.coverage(block)
	fact.RemovesHost = coverage != ""
	fact.RetainsRoot = coverage == reconciliation.CoverageDataDisks || coverage == reconciliation.CoverageWaived
	online, onlineRemoval := capability.(OnlineRemoval)
	fact.OnlineRemoval = onlineRemoval && online.RequiresOnlineRemoval(block)
	preStop, preStops := capability.(PreStopRemoval)
	fact.PreStop = preStops && preStop.RequiresPreStopRemoval(block)
	relaxer, relaxes := capability.(RemovalRelaxer)
	fact.RelaxesMachine = relaxes && relaxer.RelaxesMachine(block)
	abandoner, abandons := capability.(RemovalAbandoner)
	fact.AbandonsMachine = abandons && abandoner.AbandonsMachine(block)
	_, fact.KeepsHosts = capability.(KeptHostRemoval)
	retirement, retiresOffline := capability.(OfflineRetirement)
	fact.RetiresOffline = retiresOffline && retirement.RetiresOffline()
	var err error
	if retiring, retires := capability.(OnlineRetirement); retires {
		if fact.OnlineRetirement, err = retiring.OnlineRetirementHosts(block); err != nil {
			return err
		}
	}
	if keeping, keeps := capability.(OnlineKeptHosts); keeps {
		if fact.OnlineKeptHosts, err = keeping.OnlineKeptHosts(block); err != nil {
			return err
		}
	}
	if hosted, hosts := capability.(HostedConsumer); hosts {
		home, err := hosted.HostObject(block)
		if err != nil {
			return err
		}
		fact.HostedOn = home.Kind + "/" + home.Object
		if home.Family != "" {
			fact.HostedOn += " " + home.Family
		}
	}
	return nil
}

type EntryTargets struct {
	Apply, ApplyPreview, Destroy, DestroyPreview []string
}

func ContractEntry(ctx context.Context, capabilities CapabilityResolver, applied, removal reconciliation.Plan) (EntryTargets, error) {
	s := Service{capabilities: capabilities}.serving(command{})
	apply := operationPlan{verb: reconciliation.Apply, fresh: true, plan: applied}
	destroy := operationPlan{verb: reconciliation.Destroy, fresh: true, plan: removal, phases: s.computePhases(removal)}
	destroy.basis.record.Verb = reconciliation.Apply
	var entry EntryTargets
	for _, side := range []struct {
		decided          operationPlan
		admits, previews *[]string
	}{{apply, &entry.Apply, &entry.ApplyPreview}, {destroy, &entry.Destroy, &entry.DestroyPreview}} {
		var err error
		if side.decided.entry, err = s.entryTargets(ctx, nil, side.decided); err != nil {
			return EntryTargets{}, err
		}
		for _, block := range side.decided.entry {
			*side.admits = append(*side.admits, block.Object)
		}
		*side.previews = s.stopsBeforeRunning(side.decided)
	}
	return entry, nil
}
