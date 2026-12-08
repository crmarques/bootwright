package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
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
	Entry     capability.EntryPower
}

func ContractReach(capabilities CapabilityResolver, applied reconciliation.Plan) ([]BlockReach, error) {
	s := Service{capabilities: capabilities}
	var reaches []BlockReach
	for _, block := range applied.Blocks {
		row := BlockReach{Block: block.ID}
		row.Entry = contractOf(s.capabilityOf(block)).EntryPower
		var err error
		if row.Placement, err = landsOn(block); err != nil {
			return nil, err
		}
		if row.Reach, err = reachedBy(block); err != nil {
			return nil, err
		}
		reaches = append(reaches, row)
	}
	return reaches, nil
}

func ContractFacts(ctx context.Context, capabilities CapabilityResolver, applied, removal reconciliation.Plan) ([]BlockFacts, []StagedKept, error) {
	s := Service{capabilities: capabilities}
	var facts []BlockFacts
	waived := waivedRoots(removal)
	for _, block := range applied.Blocks {
		fact := BlockFacts{Block: block.ID}
		var err error
		if fact.Names, err = s.namedMachines(applied, block); err != nil {
			return nil, nil, err
		}
		if fact.RunsOn, err = reachedBy(block); err != nil {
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
			if err := s.removalFacts(removed, waived, &fact); err != nil {
				return nil, nil, err
			}
		}
		facts = append(facts, fact)
	}
	states := reconciliation.BlockStates{}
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
	return contractStagedScope(ctx, capabilities, applied, floor, clusters, exits, nil)
}

func ContractStagedScopeOver(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, floor reconciliation.Stage, clusters []string, records map[string]RemovalRecords) StagedKept {
	return contractStagedScope(ctx, capabilities, applied, floor, clusters, false, func(_ context.Context, id string) (RemovalRecords, error) {
		if read, found := records[id]; found {
			return read, nil
		}
		return RemovalRecords{State: reconciliation.BlockPending}, nil
	})
}

func contractStagedScope(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, floor reconciliation.Stage, clusters []string, exits bool, records func(context.Context, string) (RemovalRecords, error)) StagedKept {
	if len(clusters) != 0 && !reconciliation.NarrowsToClusters(floor) {
		return StagedKept{Floor: floor, Refusal: engineInputInvalid.Fail("--clusters narrows no "+string(floor)+" stage", "name clusters only with the machines, clusters or add-ons stage")}
	}
	return contractSeedScope(ctx, capabilities, applied, stagedFloor{stage: floor, clusters: clusters}, exits, records)
}

func ContractObjectScope(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, objects []string, exits bool) StagedKept {
	return contractSeedScope(ctx, capabilities, applied, stagedFloor{objects: slices.Sorted(slices.Values(objects))}, exits, nil)
}

func contractSeedScope(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, seed stagedFloor, exits bool, records func(context.Context, string) (RemovalRecords, error)) StagedKept {
	s := Service{capabilities: capabilities}.serving(command{})
	states := reconciliation.BlockStates{}
	for _, block := range applied.Blocks {
		states[block.ID] = reconciliation.BlockDone
	}
	member := lineageMember{operation: operationstore.Operation{ID: "corpus", Verb: reconciliation.Apply, State: reconciliation.OperationDone}, plan: applied, states: states}
	held := liveState{chain: lineage{member}, scope: removalScope{owned: applied, records: records}, states: states, whole: applied}
	scope, answer, err := s.takeBackScope(ctx, "corpus", seed, held)
	if err != nil && exits {
		err = s.exitFrom(ctx, "corpus", seed, held, err)
	}
	return StagedKept{Floor: seed.stage, Scope: scope, Hosts: answer.hosts, Blanks: answer.blanks, Online: answer.online, Power: answer.power, Refusal: err}
}

func ContractStagedRemoval(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, kept StagedKept) (reconciliation.Plan, error) {
	owned, err := applied.RetainClosed(kept.Scope)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	return Service{capabilities: capabilities}.removalOf(ctx, owned, operationstore.Executable{}, removalInputs{keptHosts: kept.Hosts, blanks: kept.Blanks})
}

func (s Service) removalFacts(block reconciliation.Block, waived []string, fact *BlockFacts) error {
	capability := s.capabilityOf(block)
	fact.PowerTarget = s.realizes(block)
	deletion, deletes := capability.(MachineDeletion)
	fact.DeletesMachine = deletes && deletion.DeletesMachine(block)
	release, releases := capability.(MachineRelease)
	fact.ReleasesMachine = releases && release.ReleasesMachine(block)
	coverage := s.coverage(block)
	fact.RemovesHost = coverage != ""
	fact.RetainsRoot = coverage == reconciliation.CoverageDataDisks || coverage == reconciliation.CoverageWaived
	facts, err := s.factsOf(withWaivedRoots(block, waived))
	if err != nil {
		return err
	}
	fact.OnlineRemoval, fact.PreStop = facts.OnlineRemoval, facts.PreStopRemoval
	fact.OnlineRetirement = facts.OnlineRetirement
	if facts.KeptOnline {
		fact.OnlineKeptHosts = facts.OnlineKept
	}
	fact.RelaxesMachine, fact.AbandonsMachine = offeredRelaxations(capability, block)
	_, fact.KeepsHosts = capability.(KeptHostRemoval)
	fact.RetiresOffline = contractOf(capability).RetiresOffline != ""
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

func ContractRetirementStops(capabilities CapabilityResolver, removal reconciliation.Plan) (map[string][]string, error) {
	s := Service{capabilities: capabilities}
	phases := s.computePhases(removal)
	if err := proveColumn(removal, phases, operationstore.Operation{}); err != nil {
		return nil, err
	}
	if phases.refused != nil {
		return nil, phases.refused
	}
	stops := map[string][]string{}
	for _, gate := range phases.gates {
		if !strings.HasPrefix(gate.ID, reconciliation.StopGatePrefix+"retirement-") {
			continue
		}
		members, err := reconciliation.StopGateMembers(gate)
		if err != nil {
			return nil, err
		}
		for _, id := range members.Blocks {
			stops[id] = slices.Clone(gate.Dependencies)
		}
	}
	return stops, nil
}

func ContractProvedRemoval(ctx context.Context, capabilities CapabilityResolver, removal reconciliation.Plan) error {
	_, err := proveInverse(ctx, capabilities, removal, Service{capabilities: capabilities}.computePhases(removal), operationstore.Operation{})
	return err
}
