//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
)

// removalArms are the relaxations a removal may be planned under, each the
// machines whose blocks the composed capabilities relax or abandon.
func removalArms(resolver lifecycle.CapabilityResolver, applied reconciliation.Plan) map[string]map[string]string {
	arms := map[string]map[string]string{"plain": nil}
	abandonable, guests := map[string]bool{}, map[string]string{}
	for _, block := range applied.Blocks {
		capability, ok := resolver.Resolve(block.Kind, block.Implementation)
		if !ok {
			continue
		}
		if lifecycle.OffersRelaxation(capability, block, block.Object, lifecycle.EraseRetain) {
			for _, method := range relaxationsThatChange(block) {
				if arms[method] == nil {
					arms[method] = map[string]string{}
				}
				arms[method][block.Object] = method
			}
		}
		if loci, offers := capability.(lifecycle.RemovalLoci); offers {
			for _, locus := range loci.Loci(block) {
				if locus.Whole && slices.Contains(locus.Methods, lifecycle.Abandon) {
					abandonable[locus.Machine] = true
				}
			}
		}
		if lifecycle.OffersRelaxation(capability, block, block.Object, lifecycle.Abandon) {
			abandonable[block.Object] = true
			if hosted, offers := capability.(lifecycle.HostedAbandonment); offers {
				if host, guest, err := hosted.AbandonHost(block); err == nil && guest {
					guests[block.Object] = host
				}
			}
		}
	}
	for machine := range abandonable {
		host, guest := guests[machine]
		if guest && !abandonable[host] {
			continue
		}
		if arms[lifecycle.Abandon] == nil {
			arms[lifecycle.Abandon] = map[string]string{}
		}
		arms[lifecycle.Abandon][machine] = lifecycle.Abandon
	}
	return arms
}

// relaxationsThatChange are the erase relaxations that change one relaxable
// erase: retain always, metadataClear only while some target erases more.
func relaxationsThatChange(block reconciliation.Block) []string {
	methods := []string{lifecycle.EraseRetain}
	request, err := physicalerase.DecodeEraseRequest(block.Request)
	if err != nil || slices.ContainsFunc(request.Targets, func(target physicalerase.EraseTarget) bool { return target.Method != physicalerase.EraseMetadataClear }) {
		methods = append(methods, lifecycle.EraseMetadataClear)
	}
	return methods
}

// TestEveryExampleRemovalStepStatesItsInverse is the step-pairing guard: every
// example's apply plan, removed whole through this build's composition, plainly
// and under each erase relaxation and abandonment its capabilities offer (a
// guest only beside its abandonable provider host, so the arm never refuses
// destroy.abandon-unsafe and plans too),
// freezes a removal whose every step performs or states an effect, the steps it
// leaves with or its recorded answer, unless its apply locates nothing, and whose frozen
// leaves-with answer is the one the removal phases compute from it. An arm
// relaxes only the Machines whose erase it changes, so every arm plans.
func TestEveryExampleRemovalStepStatesItsInverse(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	retired, exercised := 0, map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		applied := planned.plan.Plan
		for arm, relaxations := range removalArms(resolver, applied) {
			preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, relaxations)
			if err != nil {
				t.Errorf("%s: the %s removal refuses: %v", planned.name, arm, diagnostics.Of(err))
				continue
			}
			removal, computed := preview.Plan, preview.LeavesWith
			exercised[arm] = true
			if err := lifecycle.ContractProvedRemoval(context.Background(), resolver, removal); err != nil {
				t.Errorf("%s: a continuation of the %s removal refuses its frozen plan: %v", planned.name, arm, diagnostics.Of(err))
			}
			frozen := map[string][]string{}
			for _, block := range removal.Blocks {
				if len(block.Impacts) == 0 && !block.Inverse.Stated() && !slices.Contains(locatesNothing, block.Implementation) && !slices.Contains(effectsUnlocated, block.Implementation) {
					t.Errorf("%s: the %s removal step %s (%s) states no inverse", planned.name, arm, block.ID, block.Implementation)
				}
				if block.Inverse != nil && len(block.Inverse.LeavesWith) != 0 {
					frozen[block.ID] = block.Inverse.LeavesWith
				}
			}
			if !maps.EqualFunc(frozen, computed, slices.Equal[[]string]) {
				t.Errorf("%s: the %s removal froze leaves-with %v, and its phases compute %v", planned.name, arm, frozen, computed)
			}
			if arm == "plain" {
				retired += len(frozen)
			}
		}
	}
	if retired == 0 {
		t.Fatal("no example removal freezes a step that leaves with its hosts, so the guard compares nothing")
	}
	for _, arm := range []string{"plain", lifecycle.EraseRetain, lifecycle.EraseMetadataClear, lifecycle.Abandon} {
		if !exercised[arm] {
			t.Errorf("no example plans its removal under %s", arm)
		}
	}
}

// env-ha-shape's metadataClear arm relaxes only the Machines whose erase still
// overwrites more than metadata, and plans; relaxing every relaxable Machine,
// as the arm once did, is refused erase.relaxation-inapplicable.
func TestTheMetadataClearArmRelaxesOnlyMachinesItChanges(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	applied := corpus[index].plan.Plan
	every := map[string]string{}
	for _, block := range applied.Blocks {
		capability, _ := resolver.Resolve(block.Kind, block.Implementation)
		if lifecycle.OffersRelaxation(capability, block, block.Object, lifecycle.EraseMetadataClear) {
			every[block.Object] = lifecycle.EraseMetadataClear
		}
	}
	arm := removalArms(resolver, applied)[lifecycle.EraseMetadataClear]
	if len(every) == 0 || len(arm) == len(every) {
		t.Fatalf("env-ha-shape relaxes %v, and its metadataClear arm %v", every, arm)
	}
	if _, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, arm); err != nil {
		t.Fatalf("the arm refuses: %v", diagnostics.Of(err))
	}
	if _, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, every); !slices.Contains(refusalCodes(err), "erase.relaxation-inapplicable") {
		t.Fatalf("relaxing every Machine answers %v", refusalCodes(err))
	}
}

// actingRemovals are the removals that do work of their own even while they
// retire with their hosts: the Ceph core's manager round and tiebreaker
// teardown, the sign-on's retirement record, the Ceph host's retained-root
// cleanup and the installation's unregistration.
var actingRemovals = []string{"storage-ceph-core-v1", "storage-ceph-signon-v1", "storage-ceph-host-v1", "os-install-anaconda-v1"}

// TestARemovalThatActsNeverDeclaresNoAction holds every corpus block's
// removal: one in actingRemovals never declares no action, and one that does
// has no impact, removes no effect it declares, offers no relaxation or
// abandonment, and its Destroy, retired with its hosts or not, starts no
// runner.
func TestARemovalThatActsNeverDeclaresNoAction(t *testing.T) {
	t.Parallel()
	var calls []string
	resolver := buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), recordedRuns{calls: &calls}, exampleMediaRecords{})
	declared, acting := map[string]bool{}, map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		for _, block := range planned.plan.Plan.Blocks {
			capability, ok := resolver.Resolve(block.Kind, block.Implementation)
			if !ok {
				continue
			}
			removal, err := capability.Removal(context.Background(), block)
			if err != nil {
				t.Fatalf("%s: %s: %v", planned.name, block.ID, err)
			}
			if slices.Contains(actingRemovals, block.Implementation) {
				acting[block.Implementation] = true
				if removal.TakesNoAction {
					t.Errorf("%s: the acting removal %s (%s) declares no action", planned.name, block.ID, block.Implementation)
				}
				continue
			}
			if !removal.TakesNoAction {
				continue
			}
			declared[block.Implementation] = true
			loci, relaxes := capability.(lifecycle.RemovalLoci)
			if len(removal.Impacts) != 0 || relaxes && len(loci.Loci(block)) != 0 || slices.ContainsFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool {
				return effect.Disposition.Kind == reconciliation.DispositionRemoved
			}) {
				t.Errorf("%s: the declared removal %s (%s) acts: %+v", planned.name, block.ID, block.Implementation, removal)
			}
			for _, retired := range []bool{false, true} {
				calls = nil
				frozen := block
				frozen.Inverse = &reconciliation.Inverse{Basis: reconciliation.BasisDeclared}
				if _, err := capability.Destroy(context.Background(), lifecycle.Execution{Context: "alpha", Operation: "op-1", Attempt: 1, Block: frozen, RetiredWithHosts: retired}); err == nil || len(calls) != 0 {
					t.Errorf("%s: the declared removal %s (%s) ran %v and answered %v", planned.name, block.ID, block.Implementation, calls, err)
				}
			}
		}
	}
	for _, implementation := range actingRemovals {
		if !acting[implementation] {
			t.Errorf("no corpus input plans %s, so its row holds nothing", implementation)
		}
	}
	for _, implementation := range []string{"machine-baremetal-v1", "machine-hardware-v1", "storage-ceph-image-v1", "os-host-selinux-v1"} {
		if !declared[implementation] {
			t.Errorf("no corpus block of %s declares no action", implementation)
		}
	}
}

// effectsUnlocated is the files fill, which removes what it placed but
// locates no effect yet; the image and release fills declare theirs taken
// back by their Registry.
var effectsUnlocated = []string{mirrorfill.FilesImplementation}

// locatesNothing are the removals whose apply leaves nothing at any location:
// the physical retirement only recorded its policy, the Ceph image only
// resolved a reference and the KubeVirt host only proved its host cluster.
var locatesNothing = []string{ceph.PhysicalRetirementImplementation, ceph.ImageImplementation, kubevirt.HostImplementation}

// actsWhileRetiring are the effects a step that retires with its hosts still
// removes itself: the Ceph host's cleanup of a retained root and the Ceph
// core's teardown of a provided tiebreaker. Every other effect of a retiring
// step leaves with the steps that remove its hosts, or stays.
var actsWhileRetiring = map[string][]string{
	ceph.HostImplementation: {"the owned Ceph FSID state of ", "the remote run leases of "},
	ceph.Implementation:     {"the tiebreaker monitor of "},
}

// TestEveryEffectHasADisposition walks every corpus removal under every arm:
// each step has a located effect or states nothing, each effect exactly one
// disposition of the closed set, each leaves-with block one the step leaves
// with when it retires with its hosts, no removed effect of a retiring step
// outside actsWhileRetiring, each retained reason one of the closed
// table, and no effect on a deleted virtual Machine is retained. The
// bare-metal arm keeps its agent-installed data on released nodes and takes
// it back with the root of each erased node.
func TestEveryEffectHasADisposition(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	releasedClusterRoot, erasedClusterRoot := false, false
	fleetAccess := map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		for arm, relaxations := range removalArms(resolver, planned.plan.Plan) {
			preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, relaxations)
			if err != nil {
				t.Errorf("%s: the %s removal refuses: %v", planned.name, arm, diagnostics.Of(err))
				continue
			}
			deleted := map[string]bool{}
			for _, block := range preview.Plan.Blocks {
				if block.Inverse != nil && block.Inverse.Covers == reconciliation.CoverageDeleted && block.Relaxation != lifecycle.Abandon {
					deleted[block.Object] = true
				}
			}
			for _, block := range preview.Plan.Blocks {
				inverse := block.Inverse
				if slices.Contains(effectsUnlocated, block.Implementation) || reconciliation.IsStopGate(block.BlockDefinition) {
					continue
				}
				if inverse == nil || len(inverse.Effects) == 0 {
					if !slices.Contains(locatesNothing, block.Implementation) {
						t.Errorf("%s: the %s removal step %s (%s) locates no effect", planned.name, arm, block.ID, block.Implementation)
					}
					continue
				}
				for _, effect := range inverse.Effects {
					disposition := effect.Disposition
					location, _ := reconciliation.ParseLocation(effect.Location)
					switch {
					case disposition.Kind == reconciliation.DispositionRemoved && len(disposition.Blocks) == 0 && disposition.Reason == "":
					case disposition.Kind == reconciliation.DispositionTakenBackBy && len(disposition.Blocks) == 1 && disposition.Reason == "" && location.Scope == reconciliation.LocationService:
					case disposition.Kind == reconciliation.DispositionLeavesWith && disposition.Reason == "" && len(disposition.Blocks) != 0 &&
						(len(inverse.LeavesWith) == 0 || !slices.ContainsFunc(disposition.Blocks, func(step string) bool { return !slices.Contains(inverse.LeavesWith, step) })):
					case disposition.Kind == reconciliation.DispositionRetained && len(disposition.Blocks) == 0 && reconciliation.KnownRetainedReason(disposition.Reason):
						if location.Scope == reconciliation.LocationMachine && deleted[location.Machine] {
							t.Errorf("%s: the %s removal step %s retains %s on a deleted virtual Machine", planned.name, arm, block.ID, effect.Line())
						}
					default:
						t.Errorf("%s: the %s removal step %s gives %s no single disposition of the closed set", planned.name, arm, block.ID, effect.Line())
					}
					if disposition.Kind == reconciliation.DispositionRemoved && len(inverse.LeavesWith) != 0 && !reconciliation.IsCustody(effect) &&
						!slices.ContainsFunc(actsWhileRetiring[block.Implementation], func(prefix string) bool { return strings.HasPrefix(effect.Object, prefix) }) {
						t.Errorf("%s: the %s removal step %s retires with its hosts and still freezes %s, which its own removal does not touch while retiring", planned.name, arm, block.ID, effect.Line())
					}
					if block.Implementation == installation.Implementation && strings.HasPrefix(effect.Object, "the fleet SSH key") && arm == "plain" {
						fleetAccess[disposition.Kind] = true
					}
					if block.Implementation == agentinstall.InstallImplementation && arm == "plain" && effect.Class == reconciliation.EffectData &&
						location.Scope == reconciliation.LocationMachine && location.Part == reconciliation.MachineRoot {
						if disposition.Equal(reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedReleasedMachine}) {
							releasedClusterRoot = true
						}
						if disposition.Kind == reconciliation.DispositionLeavesWith && len(disposition.Blocks) == 1 {
							covering, found := preview.Plan.Block(disposition.Blocks[0])
							if found && covering.Object == location.Machine && covering.Implementation == physicalerase.EraseImplementation {
								erasedClusterRoot = true
							}
						}
					}
				}
			}
		}
	}
	if !releasedClusterRoot || !erasedClusterRoot {
		t.Errorf("physical cluster data at node roots: kept on a released Machine %t, leaves with its own erase %t; want both", releasedClusterRoot, erasedClusterRoot)
	}
	if !fleetAccess[reconciliation.DispositionRetained] || !fleetAccess[reconciliation.DispositionLeavesWith] {
		t.Errorf("the physical installations' fleet key and sudoers entry froze only %v, want it retained on a released Machine and leaving with an erased root", fleetAccess)
	}
}

// TestEveryEffectLocationNamesAReferenceOfItsRequest holds each located effect
// to its frozen request: every name a location carries, other than the
// controller's, is the block's object or a string of its canonical request.
func TestEveryEffectLocationNamesAReferenceOfItsRequest(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, planned := range plannedCorpus(t) {
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, nil)
		if err != nil {
			t.Errorf("%s: the removal refuses: %v", planned.name, diagnostics.Of(err))
			continue
		}
		for _, block := range preview.Plan.Blocks {
			if block.Inverse == nil {
				continue
			}
			references := requestStrings(t, block.Request)
			references[block.Object] = true
			for _, effect := range block.Inverse.Effects {
				location, err := reconciliation.ParseLocation(effect.Location)
				if err != nil {
					t.Errorf("%s: the step %s locates %s outside the grammar", planned.name, block.ID, effect.Line())
					continue
				}
				for _, name := range []string{location.Machine, location.Disk, location.Service, location.Name} {
					if name != "" && name != location.Service && !references[name] {
						t.Errorf("%s: the step %s locates %s, whose %q its frozen request does not reference", planned.name, block.ID, effect.Line(), name)
					}
				}
			}
		}
	}
}

func requestStrings(t *testing.T, request json.RawMessage) map[string]bool {
	t.Helper()
	var decoded any
	if err := json.Unmarshal(request, &decoded); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	var walk func(any)
	walk = func(value any) {
		switch value := value.(type) {
		case string:
			found[value] = true
		case []any:
			for _, item := range value {
				walk(item)
			}
		case map[string]any:
			for _, item := range value {
				walk(item)
			}
		}
	}
	walk(decoded)
	return found
}

// TestTheFixtureDestroyStillPlansCephCoreHostAndSignOn holds the acting Ceph
// removals to their acting shape once every capability locates its effects:
// env-ha-shape's plain removal plans, and its Ceph core, host and sign-on
// steps, like physical-3-nodes-ceph's core, keep their impacts and freeze no
// basis; the core still freezes its retirement need.
func TestTheFixtureDestroyStillPlansCephCoreHostAndSignOn(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	seen := map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		if planned.name != "env-ha-shape" && planned.name != "physical-3-nodes-ceph" {
			continue
		}
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, nil)
		if err != nil {
			t.Fatalf("%s: the plain removal refuses: %v", planned.name, diagnostics.Of(err))
		}
		for _, block := range preview.Plan.Blocks {
			if !slices.Contains([]string{ceph.Implementation, ceph.HostImplementation, ceph.SignOnImplementation}, block.Implementation) {
				continue
			}
			seen[planned.name+" "+block.Implementation] = true
			if block.Inverse != nil && block.Inverse.Basis != "" || len(block.Impacts) == 0 {
				t.Errorf("%s: the acting Ceph step %s froze basis %q with impacts %v", planned.name, block.ID, block.Inverse.Basis, block.Impacts)
			}
			if block.Implementation == ceph.Implementation && (block.Inverse == nil || block.Inverse.Needs == "") {
				t.Errorf("%s: the Ceph core step %s froze no retirement need", planned.name, block.ID)
			}
		}
	}
	for _, want := range []string{"env-ha-shape " + ceph.Implementation, "env-ha-shape " + ceph.HostImplementation, "env-ha-shape " + ceph.SignOnImplementation, "physical-3-nodes-ceph " + ceph.Implementation} {
		if !seen[want] {
			t.Errorf("the corpus plans no %s step", want)
		}
	}
}

// A host whose erase the operator waives or whose Machine step is abandoned
// keeps its data, so a retiring step's service effect never leaves with that
// step: it stays retained with the waiver or abandonment, under every
// relaxation arm the corpus offers, and the custodied access to it is withdrawn
// as a loss of data.
func TestAServiceEffectIsRetainedWhereItsHostsStepIsWaivedOrAbandoned(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	kept := 0
	for _, planned := range plannedCorpus(t) {
		for arm, relaxations := range removalArms(resolver, planned.plan.Plan) {
			if arm == "plain" {
				continue
			}
			preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, relaxations)
			if err != nil {
				continue
			}
			waived := map[string]bool{}
			for _, block := range preview.Plan.Blocks {
				waived[block.ID] = block.Inverse != nil && block.Inverse.Covers == reconciliation.CoverageWaived || block.Relaxation == lifecycle.Abandon
			}
			for _, block := range preview.Plan.Blocks {
				if block.Inverse == nil {
					continue
				}
				waives := slices.ContainsFunc(block.Inverse.LeavesWith, func(id string) bool { return waived[id] })
				for _, effect := range block.Inverse.Effects {
					if location, _ := reconciliation.ParseLocation(effect.Location); location.Scope != reconciliation.LocationService || effect.Disposition.Kind == reconciliation.DispositionAbsent {
						continue
					}
					if reconciliation.IsCustody(effect) {
						if waives && (effect.Class != reconciliation.EffectData || effect.Disposition.Kind != reconciliation.DispositionRemoved) {
							t.Errorf("%s %s: %s keeps a waived service and freezes %s, not a withdrawal of access to it", planned.name, arm, block.ID, effect.Line())
						}
						continue
					}
					reason := effect.Disposition.Reason
					if !waives {
						if slices.ContainsFunc(effect.Disposition.Blocks, func(id string) bool { return waived[id] }) {
							t.Errorf("%s %s: %s freezes %s", planned.name, arm, block.ID, effect.Line())
						}
						continue
					}
					if effect.Disposition.Kind != reconciliation.DispositionRetained || reason != reconciliation.RetainedOperatorWaiver && reason != reconciliation.RetainedAbandonment {
						t.Errorf("%s %s: %s leaves with %v, a waived or abandoned step among them, and freezes %s", planned.name, arm, block.ID, block.Inverse.LeavesWith, effect.Line())
					}
					kept++
				}
			}
		}
	}
	if kept == 0 {
		t.Fatal("no relaxation arm of the corpus retires a service effect with a waived or abandoned step")
	}
}

// OD21 on the env-ha-shape plan with one data host's root erased (every corpus cluster keeps its roots): powered-off on that host freezes in the cluster
// step's inverse only, never relaxes or leaves in place that host's own steps, and its physical erase step still runs as declared.
func TestAPoweredOffDataHostFreezesInItsClusterStepAndKeepsItsEraseStep(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	applied := corpus[index].plan.Plan
	const off, cluster = "ceph-dc1-01", "ceph-cluster-ceph-shape"
	definitions := make([]reconciliation.BlockDefinition, 0, len(applied.Blocks))
	for _, block := range applied.Blocks {
		definition := block.BlockDefinition
		if block.ID == cluster {
			request, err := ceph.DecodeRequest(block.Request)
			if err != nil {
				t.Fatal(err)
			}
			for i := range request.Hosts {
				request.Hosts[i].RetainRoot = request.Hosts[i].RetainRoot && request.Hosts[i].Machine != off
			}
			if definition.Request, err = request.Canonical(); err != nil {
				t.Fatal(err)
			}
		}
		definitions = append(definitions, definition)
	}
	applied, err := reconciliation.NewPlan(applied.Verb, definitions)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, nil, off)
	if err != nil {
		t.Fatalf("the powered-off arm refuses: %v", diagnostics.Of(err))
	}
	for _, block := range preview.Plan.Blocks {
		var relaxed []reconciliation.RelaxedLocus
		if block.Inverse != nil {
			relaxed = block.Inverse.Relaxed
		}
		if block.ID == cluster {
			if block.Relaxation != "" || !slices.Equal(relaxed, []reconciliation.RelaxedLocus{{Machine: off, Method: lifecycle.PoweredOff}}) ||
				!slices.ContainsFunc(block.Impacts, func(impact string) bool { return strings.Contains(impact, "its erase still runs") }) {
				t.Fatalf("the cluster step froze %q %+v, impacts %v", block.Relaxation, relaxed, block.Impacts)
			}
			continue
		}
		if block.Relaxation != "" || len(relaxed) != 0 {
			t.Fatalf("the step %s was relaxed %q %+v", block.ID, block.Relaxation, relaxed)
		}
	}
	erase, found := preview.Plan.Block("physical-erase-" + off)
	if !found || len(erase.Impacts) == 0 {
		t.Fatalf("the erase step of %s left the plan: %+v", off, erase)
	}
	if erase.Inverse == nil || !slices.Contains(erase.Inverse.Hosts, reconciliation.HostNeed{Machine: off, Power: reconciliation.PowerOff}) {
		t.Fatalf("the erase step of %s needs no power-off, so the entry would not read it: %+v", off, erase.Inverse)
	}
	retiring, _ := preview.Plan.Block(cluster)
	if slices.ContainsFunc(retiring.Inverse.Hosts, func(row reconciliation.HostNeed) bool { return row.Machine == off }) ||
		!slices.ContainsFunc(retiring.Inverse.Hosts, func(row reconciliation.HostNeed) bool { return row.Power == reconciliation.PowerOn }) {
		t.Fatalf("the cluster step's power rows %+v name the powered-off %s or no host the round powers on", retiring.Inverse.Hosts, off)
	}
	plain, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, nil)
	if err != nil {
		t.Fatalf("the plain destroy refuses: %v", diagnostics.Of(err))
	}
	if err := lifecycle.ContractProvedRemoval(context.Background(), resolver, preview.Plan); err != nil {
		t.Fatalf("a continuation refuses the powered-off plan: %v", diagnostics.Of(err))
	}
	if conflicts := append(stopStepNeedConflicts(t, resolver, applied, preview.Plan), stopStepNeedConflicts(t, resolver, applied, plain.Plan)...); len(conflicts) != 0 {
		t.Fatalf("a stop step stops a Machine a running step still needs: %v", conflicts)
	}
	if relaxed, whole := stopGatesOf(t, preview.Plan, "machine-"+off), stopGatesOf(t, plain.Plan, "machine-"+off); !slices.Equal(relaxed, whole) || len(whole) == 0 || !slices.Contains(erase.Dependencies, cluster) {
		t.Fatalf("the powered-off %s is stopped by %v (by %v without the relaxation) and its erase follows %v, not the cluster step", off, relaxed, whole, erase.Dependencies)
	}
	provided, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, nil, "ceph-dc3-arbiter")
	if err != nil || slices.ContainsFunc(provided.Plan.Blocks, func(block reconciliation.Block) bool { return block.Inverse != nil && len(block.Inverse.Relaxed) != 0 }) {
		t.Fatalf("powered-off froze on the provided tiebreaker, which offers it not: %v", diagnostics.Of(err))
	}
}

func stopGatesOf(t *testing.T, plan reconciliation.Plan, member string) []string {
	t.Helper()
	var gates []string
	for _, block := range plan.Blocks {
		if !reconciliation.IsStopGate(block.BlockDefinition) {
			continue
		}
		members, err := reconciliation.StopGateMembers(block.BlockDefinition)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(members.Blocks, member) {
			gates = append(gates, block.ID+" after "+strings.Join(block.Dependencies, ","))
		}
	}
	return gates
}
