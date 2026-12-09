//go:build linux && amd64

package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machinepkg "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

// frozenGraphExamples are the inputs whose frozen apply graph, with each
// edge's computed origin, and removal graph, with its phases, are pinned:
// together they hold an edge of every engine pass.
var frozenGraphExamples = []string{"lab-compact-hub", "lab-kubevirt-nested", "lab-rhel+enrollment", "lab-rhel+provided-time", "lab-rhel+provided-update", "lab-rhel-mirror-host", "libvirt-3-nodes-ceph-host-variants", "physical-3-nodes-ceph", "physical-tiebreaker-signon"}

// frozenGraph renders the frozen apply graph PlanOffline freezes, each edge
// with its origins and each block with its exclusive classes, and the removal
// RemovalPreview freezes from it, with the phases computePhases assigns.
func frozenGraph(t *testing.T, name string) (string, lifecycle.OfflinePlan) {
	t.Helper()
	state, _ := compileAcceptance(t, contractSources(t, name))
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	planned, err := lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: strings.ReplaceAll(name, "+", "-")}, state, nil)
	if err != nil {
		t.Fatalf("%s: %v", name, diagnostics.Of(err))
	}
	origins := map[[2]string][]string{}
	for _, origin := range planned.Origins {
		origins[[2]string{origin.Block, origin.Dependency}] = origin.Origins
	}
	var text strings.Builder
	text.WriteString("apply:\n")
	for _, block := range planned.Plan.Blocks {
		fmt.Fprintf(&text, "  %s (%s %s/%s, %s)\n", block.ID, block.Stage, block.Kind, block.Object, block.Implementation)
		for _, class := range block.Exclusive {
			fmt.Fprintf(&text, "    exclusive %s\n", class)
		}
		for _, dependency := range block.Dependencies {
			fmt.Fprintf(&text, "    waits for %s: %s\n", dependency, strings.Join(origins[[2]string{block.ID, dependency}], "; "))
		}
	}
	preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.Plan, nil)
	if err != nil {
		t.Fatalf("%s: %v", name, diagnostics.Of(err))
	}
	text.WriteString("removal:\n")
	for _, block := range preview.Plan.Blocks {
		fmt.Fprintf(&text, "  %s\n", block.ID)
		for _, dependency := range block.Dependencies {
			fmt.Fprintf(&text, "    waits for %s\n", dependency)
		}
	}
	text.WriteString("phases:\n")
	for _, phase := range []struct {
		name   string
		blocks []string
	}{{"effects", preview.Effects}, {"machines", preview.Machines}, {"retired", preview.Retired}, {"pre-stop", preview.PreStop},
		{"pre-stop machines", preview.PreStopMachines}, {"stops first", preview.StopsFirst}} {
		fmt.Fprintf(&text, "  %s: %s\n", phase.name, strings.Join(phase.blocks, ", "))
	}
	for _, block := range slices.Sorted(func(yield func(string) bool) {
		for id := range preview.LeavesWith {
			if !yield(id) {
				return
			}
		}
	}) {
		fmt.Fprintf(&text, "  %s leaves with %s\n", block, strings.Join(preview.LeavesWith[block], ", "))
	}
	if preview.SurvivorRefusal != nil {
		fmt.Fprintf(&text, "  survivors refuse: %s\n", strings.Join(refusalCodes(preview.SurvivorRefusal), ", "))
	}
	return strings.ReplaceAll(text.String(), ": \n", ":\n"), planned
}

// The frozen apply and removal graphs of each pinned input match their
// reviewed goldens, so removing an engine pass, or changing which pass adds an
// edge, shows as a reviewed difference.
func TestEveryFrozenGraphMatchesItsGolden(t *testing.T) {
	t.Parallel()
	for _, name := range frozenGraphExamples {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			text, _ := frozenGraph(t, name)
			matchesTextGolden(t, "frozen-graph-"+strings.ReplaceAll(name, "+", "-"), []byte(text))
		})
	}
}

// Every engine pass adds an edge, or an exclusive class, and every removal
// phase holds a block, in some pinned graph, and every frozen edge has a
// computed origin, so a golden fails when any one pass or phase is removed.
func TestTheFrozenGraphGoldensHoldEveryEnginePass(t *testing.T) {
	t.Parallel()
	held := map[string]bool{}
	for _, name := range frozenGraphExamples {
		text, planned := frozenGraph(t, name)
		for _, line := range strings.Split(text, "\n") {
			if phase, blocks, found := strings.Cut(strings.TrimSpace(line), ": "); found && blocks != "" {
				held["phase "+phase] = true
			}
		}
		for _, edge := range planned.Origins {
			if len(edge.Origins) == 0 {
				t.Errorf("%s: the edge %s -> %s has no computed origin", name, edge.Block, edge.Dependency)
			}
			for _, origin := range edge.Origins {
				held[strings.Fields(origin)[0]] = true
			}
		}
		for _, block := range planned.Plan.Blocks {
			for _, class := range block.Exclusive {
				if strings.HasPrefix(class, "host-config/") {
					held["exclusive host-config"] = true
				}
			}
		}
	}
	for _, origin := range []string{lifecycle.OriginDeclared, "requires", lifecycle.OriginEnrollment, lifecycle.OriginProvidedWait, lifecycle.OriginHostReadiness,
		lifecycle.OriginStageTail, lifecycle.OriginProducedInput, lifecycle.OriginController, "exclusive host-config",
		"phase effects", "phase machines", "phase retired", "phase pre-stop", "phase pre-stop machines", "phase stops first"} {
		if !held[origin] {
			t.Errorf("no pinned graph holds %s", origin)
		}
	}
}

// inventoriedCapabilities is this build's composition with the hardware
// identity every synthesized disk inventory pins.
func inventoriedCapabilities(t *testing.T) capabilityResolver {
	t.Helper()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	discovery := diskdiscovery.New(nil).WithIdentities(refinementIdentity{}).WithMedia(exampleMediaRecords{}).WithProtections(cephcluster.RootDiskProtections).WithRefinements(cephcluster.RootDiskRefinement).WithNonces(discoveryNonce)
	var policies []installation.RetirementPolicy
	for _, bound := range resolver {
		if policy, retires := bound.capability.(installation.RetirementPolicy); retires {
			policies = append(policies, policy)
		}
	}
	for index, bound := range resolver {
		switch {
		case bound.kind == installation.Kind && bound.implementation == diskdiscovery.DiscoveryImplementation:
			resolver[index].capability = discovery
		case bound.kind == installation.Kind && bound.implementation == physicalerase.EraseImplementation:
			resolver[index].capability = physicalerase.New(nil).WithIdentities(refinementIdentity{}).WithMedia(exampleMediaRecords{}).WithRetirementPolicies(policies...).WithDiscoveredRoots(discovery.Roots)
		case bound.kind == installation.Kind && bound.implementation == installation.Implementation:
			resolver[index].capability = installation.New(nil).WithIdentities(refinementIdentity{}).WithMedia(exampleMediaRecords{}).WithRetirementPolicies(policies...).WithDiscoveredRoots(discovery.Roots).WithDiscoveredRootProof(discovery.ProveRoot)
		}
	}
	return resolver
}

// automaticPreparation is the composition with synthesized inventories, its
// options and identity, and the scope of the automatic disk-discovery
// preparation a fresh apply of the state opens, or none.
func automaticPreparation(t *testing.T, name string, state *compilation.State) (capabilityResolver, lifecycle.Options, lifecycle.ContextIdentity, *reconciliation.PreparationScope) {
	t.Helper()
	resolver := inventoriedCapabilities(t)
	options := offlineOptions()
	options.Preparations = discoveryPreparations(resolver)
	identity := lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: strings.ReplaceAll(name, "+", "-"), Incarnation: "example-incarnation"}
	controller, err := lifecycle.ControllerMachine(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	selection, err := reconciliation.ParseSelection(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	definition := options.Preparations[0]
	targets, err := definition.Automatic(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply, Context: identity, Controller: controller, State: state,
		AppliedEvidence: func(context.Context, string, string) ([]lifecycle.BlockEvidence, error) { return nil, nil }}, selection)
	if err != nil {
		t.Fatalf("%s: %v", name, diagnostics.Of(err))
	}
	if len(targets) == 0 {
		return resolver, options, identity, nil
	}
	slices.Sort(targets)
	return resolver, options, identity, &reconciliation.PreparationScope{Kind: definition.Kind, Command: string(reconciliation.Apply), Targets: slices.Compact(targets), PreparePrerequisites: true}
}

// preparationAndFullPlan plans the automatic disk-discovery preparation of a
// fresh context, then the full plan with each prepared inventory completed.
func preparationAndFullPlan(t *testing.T, name string, state *compilation.State) (prepared, full lifecycle.OfflinePlan, prepares bool, err error) {
	t.Helper()
	ctx := context.Background()
	resolver, options, identity, scope := automaticPreparation(t, name, state)
	if scope == nil {
		return prepared, full, false, nil
	}
	prepared, err = lifecycle.PlanPreparationOffline(ctx, resolver, options, identity, state, nil, *scope)
	if err != nil {
		return prepared, full, true, fmt.Errorf("the preparation refuses: %s", strings.Join(refusalMessages(err), "; "))
	}
	var discovered []reconciliation.Block
	for _, block := range prepared.Plan.Blocks {
		if block.Implementation == diskdiscovery.DiscoveryImplementation {
			discovered = append(discovered, block)
		}
	}
	records := refinementInventories(t, state.Effective(), reconciliation.Plan{Verb: reconciliation.Apply, Blocks: discovered}, identity)
	full, err = lifecycle.PlanOffline(ctx, resolver, options, identity, state, func(_ context.Context, kind, object string) ([]lifecycle.BlockEvidence, error) {
		return slices.DeleteFunc(slices.Clone(records), func(r lifecycle.BlockEvidence) bool { return r.Kind != kind || r.Object != object }), nil
	})
	if err != nil {
		return prepared, full, true, fmt.Errorf("the full plan refuses: %s", strings.Join(refusalMessages(err), "; "))
	}
	return prepared, full, true, nil
}

// preparationAgainstFullPlan lists each way the preparation is not an
// ancestor-closed part of the full plan that compares equal with it.
func preparationAgainstFullPlan(t *testing.T, name string, state *compilation.State) ([]string, bool) {
	t.Helper()
	prepared, full, prepares, err := preparationAndFullPlan(t, name, state)
	if err != nil {
		return []string{err.Error()}, prepares
	}
	if !prepares {
		return nil, false
	}
	var failures []string
	kept := map[string]bool{}
	for _, block := range prepared.Plan.Blocks {
		kept[block.ID] = true
	}
	for _, change := range reconciliation.Compare(prepared.Plan, full.Plan) {
		if kept[change.Block] && change.Change != reconciliation.Same {
			failures = append(failures, fmt.Sprintf("the prepared block %s is %s in the full plan", change.Block, change.Change))
		}
	}
	for _, block := range prepared.Plan.Blocks {
		whole, found := full.Plan.Block(block.ID)
		if !found {
			continue
		}
		for _, dependency := range whole.Dependencies {
			if !kept[dependency] {
				failures = append(failures, fmt.Sprintf("the prepared block %s waits in the full plan for %s, which the preparation does not hold", block.ID, dependency))
			}
		}
	}
	slices.Sort(failures)
	return failures, true
}

// preparationDeviations are the preparation inputs whose automatic preparation
// is not yet an ancestor-closed part of the full plan, each with the finding
// that records why. A listed input that holds, or an unlisted one that does
// not, fails.
var preparationDeviations = map[string]string{}

// preparationInputs are the bare-metal inputs whose fresh apply first runs the
// automatic disk-discovery preparation: the tracked discovery overlay, the
// physical Ceph example with every root disk discovered, and a physical
// OpenShift example with a managed artifact mirror and one discovered host.
func preparationInputs(t *testing.T) map[string]*compilation.State {
	t.Helper()
	inputs := map[string]*compilation.State{}
	inputs["lab-baremetal+discovery"], _ = compileAcceptance(t, contractSources(t, "lab-baremetal+discovery"))
	discovered, _ := discoveryRefinementCatalogs(t)
	inputs["physical-3-nodes-ceph+discovery"] = compilation.NewState(discovered, discovered, nil)
	overlay, err := filepath.Abs(filepath.Join("testdata", "preparation-overlays", "managed-mirror-discovery"))
	if err != nil {
		t.Fatal(err)
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{exampleCopyWithout(t, "lab-physical", "environment.yaml", filepath.Join("secret-descriptors", "artifact-server-tls.yaml")), overlay})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	inputs["lab-physical+managed-mirror-discovery"], _ = compileAcceptance(t, sources)
	return inputs
}

// exampleCopyWithout copies the tracked example into a test directory without the
// named files, which an overlay declares again.
func exampleCopyWithout(t *testing.T, name string, omitted ...string) string {
	t.Helper()
	source, err := filepath.Abs(examplePath(t, name))
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	err = filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil || slices.Contains(omitted, relative) {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(target, relative), 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, relative), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return target
}

// Over every bare-metal input that prepares, the automatic preparation is
// ancestor-closed in the full plan planned after it and each of its blocks
// compares equal there, except the listed deviations, which must still fail.
func TestEveryPreparationIsAnAncestorClosedPartOfTheFullPlan(t *testing.T) {
	t.Parallel()
	inputs := preparationInputs(t)
	for name := range preparationDeviations {
		if _, found := inputs[name]; !found {
			t.Errorf("preparationDeviations lists %s, which is no preparation input", name)
		}
	}
	for name, state := range inputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			failures, prepares := preparationAgainstFullPlan(t, name, state)
			deviation, listed := preparationDeviations[name]
			switch {
			case !prepares:
				t.Fatalf("%s needs no preparation", name)
			case len(failures) != 0 && !listed:
				t.Fatalf("the preparation is no closed part of the full plan:\n%s", strings.Join(failures, "\n"))
			case len(failures) == 0 && listed:
				t.Fatalf("the preparation is a closed part of the full plan, and preparationDeviations still lists %s", deviation)
			}
		})
	}
}

// envHaShapeDiscovery is the env-ha-shape planning input with the root disk of
// each of its Ceph Machines discovered instead of declared.
func envHaShapeDiscovery(t *testing.T) *compilation.State {
	t.Helper()
	source, err := filepath.Abs(filepath.Join(planningCorpus, "env-ha-shape", "state"))
	if err != nil {
		t.Fatal(err)
	}
	discovered := 0
	declared := regexp.MustCompile(`(?m)^    rootDisk:\n(?:      .*\n)+`)
	target := copyRewritten(t, source, func(relative string, data []byte) []byte {
		if filepath.Dir(relative) != filepath.Join("infra", "machines", "ceph") || !declared.Match(data) {
			return data
		}
		discovered++
		return declared.ReplaceAll(data, []byte("    rootDisk:\n      discover: {}\n"))
	})
	if discovered != 6 {
		t.Fatalf("env-ha-shape declares %d installed Ceph Machines, not six", discovered)
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{target})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	state, _ := compileAcceptance(t, sources)
	return state
}

// pendingAgainstFullPlan withholds the synthesized inventory of each
// discovery Machine in turn, plans with that Machine pendable, and lists each
// way the plan is not the full plan's ancestor-closed part without exactly
// the Machine's own steps, the steps host-linked to it and their descendants,
// or a pending shape differs from the full plan's block.
func pendingAgainstFullPlan(t *testing.T, name string, state *compilation.State) []string {
	t.Helper()
	ctx := context.Background()
	resolver, options, identity, scope := automaticPreparation(t, name, state)
	if scope == nil {
		return []string{name + " needs no preparation"}
	}
	prepared, err := lifecycle.PlanPreparationOffline(ctx, resolver, options, identity, state, nil, *scope)
	if err != nil {
		return []string{"the preparation refuses: " + strings.Join(refusalMessages(err), "; ")}
	}
	var discovered []reconciliation.Block
	for _, block := range prepared.Plan.Blocks {
		if block.Implementation == diskdiscovery.DiscoveryImplementation {
			discovered = append(discovered, block)
		}
	}
	records := refinementInventories(t, state.Effective(), reconciliation.Plan{Verb: reconciliation.Apply, Blocks: discovered}, identity)
	evidence := func(withheld string) func(context.Context, string, string) ([]lifecycle.BlockEvidence, error) {
		return func(_ context.Context, kind, object string) ([]lifecycle.BlockEvidence, error) {
			return slices.DeleteFunc(slices.Clone(records), func(r lifecycle.BlockEvidence) bool {
				return r.Kind != kind || r.Object != object || r.Object == withheld
			}), nil
		}
	}
	full, err := lifecycle.PlanOffline(ctx, resolver, options, identity, state, evidence(""))
	if err != nil {
		return []string{"the full plan refuses: " + strings.Join(refusalMessages(err), "; ")}
	}
	wholeDefinitions := map[string]reconciliation.BlockDefinition{}
	for _, definition := range full.Definitions {
		wholeDefinitions[definition.ID] = definition
	}
	var failures []string
	for _, machine := range scope.Targets {
		pending, err := lifecycle.PlanPendingOffline(ctx, resolver, options, identity, state, evidence(machine), []string{machine})
		if err != nil {
			failures = append(failures, machine+": the pending plan refuses: "+strings.Join(refusalMessages(err), "; "))
			continue
		}
		kept := map[string]bool{}
		for _, block := range pending.Plan.Blocks {
			kept[block.ID] = true
		}
		for _, change := range reconciliation.Compare(pending.Plan, full.Plan) {
			if kept[change.Block] && change.Change != reconciliation.Same {
				failures = append(failures, fmt.Sprintf("%s: the frozen block %s is %s in the full plan", machine, change.Block, change.Change))
			}
		}
		var cut []string
		for _, block := range full.Plan.Blocks {
			if !kept[block.ID] {
				cut = append(cut, block.ID)
			}
			for _, dependency := range block.Dependencies {
				if kept[block.ID] && !kept[dependency] {
					failures = append(failures, fmt.Sprintf("%s: the frozen block %s waits in the full plan for %s, which the pending plan does not hold", machine, block.ID, dependency))
				}
			}
		}
		slices.Sort(cut)
		if want := waitingOn(t, resolver, full.Plan, machine); !slices.Equal(cut, want) {
			failures = append(failures, fmt.Sprintf("%s: the pending plan leaves out %v, and the full plan's steps waiting on it are %v", machine, cut, want))
		}
		failures = append(failures, claimsOfCutSteps(t, resolver, machine, full, pending)...)
		installs := false
		for _, shape := range pending.Pending {
			whole, found := wholeDefinitions[shape.ID]
			switch {
			case !found:
				failures = append(failures, fmt.Sprintf("%s: the pending shape %s is no block of the full plan", machine, shape.ID))
			case kept[shape.ID]:
				failures = append(failures, fmt.Sprintf("%s: the pending shape %s is frozen", machine, shape.ID))
			case shape.Kind != whole.Kind || shape.Object != whole.Object || shape.Family != whole.Family || shape.Stage != whole.Stage || shape.Implementation != whole.Implementation || !slices.Equal(shape.Requires, whole.Requires):
				failures = append(failures, fmt.Sprintf("%s: the pending shape %s differs from the full plan's block: %+v, want %+v", machine, shape.ID,
					[]any{shape.Kind, shape.Object, shape.Family, shape.Stage, shape.Implementation, shape.Requires}, []any{whole.Kind, whole.Object, whole.Family, whole.Stage, whole.Implementation, whole.Requires}))
			}
			installs = installs || shape.Family == installation.InstallFamily && shape.Object == machine
		}
		if !installs {
			failures = append(failures, machine+": no pending shape installs it")
		}
	}
	slices.Sort(failures)
	return failures
}

// claimsOfCutSteps lists each reservation, SSH claim and Secret the pending
// plan keeps although the full plan names it only for steps the pending plan
// cut.
func claimsOfCutSteps(t *testing.T, resolver lifecycle.CapabilityResolver, machine string, full, pending lifecycle.OfflinePlan) []string {
	t.Helper()
	objects := func(plan reconciliation.Plan) map[string]bool {
		held := map[string]bool{}
		for _, block := range plan.Blocks {
			held[block.Kind+"/"+block.Object] = true
			for _, group := range block.Groups {
				for _, member := range group.Machines {
					held["Machine/"+member] = true
				}
			}
		}
		return held
	}
	references := func(plan reconciliation.Plan) map[string]bool {
		named := map[string]bool{}
		for _, block := range plan.Blocks {
			capability, found := resolver.Resolve(block.Kind, block.Implementation)
			referencer, names := capability.(lifecycle.SecretReferencer)
			if !found || !names {
				continue
			}
			secrets, err := referencer.SecretReferences(block)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range secrets {
				named[secret] = true
			}
		}
		return named
	}
	var failures []string
	fullObjects, keptObjects := objects(full.Plan), objects(pending.Plan)
	for _, claim := range pending.Reservations {
		kind, named := infrastructureservices.ClaimObjectKind(claim)
		if claim.Kind == machinepkg.EnrollmentFamily {
			kind, named = "Machine", true
		}
		if named && fullObjects[kind+"/"+claim.Service] && !keptObjects[kind+"/"+claim.Service] {
			failures = append(failures, fmt.Sprintf("%s: the pending plan keeps the %s reservation of %s/%s, whose steps it cut", machine, claim.Kind, kind, claim.Service))
		}
	}
	fullSecrets, keptSecrets := references(full.Plan), references(pending.Plan)
	for _, secret := range pending.Secrets {
		if fullSecrets[secret] && !keptSecrets[secret] {
			failures = append(failures, fmt.Sprintf("%s: the pending plan keeps the Secret %s only cut steps name", machine, secret))
		}
	}
	return failures
}

// waitingOn is the sorted identities of the plan's blocks of Machine/machine,
// its blocks whose facts link any host relation to it, and their descendants.
func waitingOn(t *testing.T, resolver lifecycle.CapabilityResolver, plan reconciliation.Plan, machine string) []string {
	t.Helper()
	waiting := map[string]bool{}
	dependants := map[string][]string{}
	var next []string
	for _, block := range plan.Blocks {
		for _, dependency := range block.Dependencies {
			dependants[dependency] = append(dependants[dependency], block.ID)
		}
		linked := block.Kind == "Machine" && block.Object == machine
		if capability, found := resolver.Resolve(block.Kind, block.Implementation); found && !linked {
			facts, err := capability.Facts(block)
			if err != nil {
				t.Fatal(err)
			}
			linked = slices.ContainsFunc(facts.Hosts, func(link lifecycle.HostLink) bool { return link.Machine == machine })
		}
		if linked {
			next = append(next, block.ID)
		}
	}
	for len(next) != 0 {
		id := next[len(next)-1]
		next = next[:len(next)-1]
		if !waiting[id] {
			waiting[id] = true
			next = append(next, dependants[id]...)
		}
	}
	return slices.Sorted(maps.Keys(waiting))
}

// copyRewritten copies a directory into a test directory, each file through
// rewrite.
func copyRewritten(t *testing.T, source string, rewrite func(relative string, data []byte) []byte) string {
	t.Helper()
	target := t.TempDir()
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(target, relative), 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, relative), rewrite(relative, data), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return target
}

// With each discovery Machine's inventory withheld in turn, a plan with that
// Machine pendable freezes the full plan's ancestor-closed part without
// exactly what waits on the Machine, each frozen block compares the same and
// each pending shape is the full plan's block; with nothing pendable, every
// corpus input plans exactly as PlanOffline plans it.
func TestEveryPendingClosureIsAComparedPartOfTheFullPlan(t *testing.T) {
	t.Parallel()
	inputs := preparationInputs(t)
	inputs["env-ha-shape+discovery"] = envHaShapeDiscovery(t)
	for name, state := range inputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if failures := pendingAgainstFullPlan(t, name, state); len(failures) != 0 {
				t.Fatalf("the pending plan is no compared part of the full plan:\n%s", strings.Join(failures, "\n"))
			}
		})
	}
	t.Run("corpus", func(t *testing.T) {
		t.Parallel()
		resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
		for _, input := range corpusInputs(t) {
			state, _, err := compiledAcceptance(input.sources)
			if err != nil {
				continue
			}
			identity := lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: strings.ReplaceAll(input.name, "+", "-")}
			whole, wholeErr := lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), identity, state, nil)
			pending, pendingErr := lifecycle.PlanPendingOffline(context.Background(), resolver, offlineOptions(), identity, state, nil, nil)
			if !slices.Equal(refusalTuples(wholeErr), refusalTuples(pendingErr)) {
				t.Errorf("%s: with nothing pendable it is refused with %v, and PlanOffline with %v", input.name, refusalTuples(pendingErr), refusalTuples(wholeErr))
				continue
			}
			wholeDigest, _ := whole.Plan.Digest()
			pendingDigest, _ := pending.Plan.Digest()
			if wholeDigest != pendingDigest || !reflect.DeepEqual(whole.Plan, pending.Plan) || len(pending.Pending) != 0 {
				t.Errorf("%s: with nothing pendable the plan differs from PlanOffline's", input.name)
			}
		}
	})
}

// With one Ceph Machine's inventory missing, the plan of a scoped apply of
// both OpenShift clusters of env-ha-shape holds both clusters' steps and no
// step of that Machine or of either fdf add-on, runs no Ceph step, warns for
// the Machine, and its entry check never reads the Machine.
func TestTheEnvHaShapeScopedPlanInstallsBothClustersWithOneCephHostPending(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	state := envHaShapeDiscovery(t)
	resolver, options, identity, scope := automaticPreparation(t, "env-ha-shape+discovery", state)
	if scope == nil {
		t.Fatal("env-ha-shape+discovery needs no preparation")
	}
	prepared, err := lifecycle.PlanPreparationOffline(ctx, resolver, options, identity, state, nil, *scope)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	var discovered []reconciliation.Block
	for _, block := range prepared.Plan.Blocks {
		if block.Implementation == diskdiscovery.DiscoveryImplementation {
			discovered = append(discovered, block)
		}
	}
	withheld := scope.Targets[0]
	records := refinementInventories(t, state.Effective(), reconciliation.Plan{Verb: reconciliation.Apply, Blocks: discovered}, identity)
	evidence := func(_ context.Context, kind, object string) ([]lifecycle.BlockEvidence, error) {
		return slices.DeleteFunc(slices.Clone(records), func(r lifecycle.BlockEvidence) bool {
			return r.Kind != kind || r.Object != object || r.Object == withheld
		}), nil
	}
	selection, err := reconciliation.ParseSelection(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	selection.Clusters = []string{"ocp-east", "ocp-west"}
	planned, warnings, err := lifecycle.PlanScopedOffline(ctx, resolver, options, identity, state, evidence, selection)
	if err != nil {
		t.Fatalf("the scoped plan refuses: %v", diagnostics.Of(err))
	}
	bound, ok := selection.Bind(planned.Plan)
	if !ok {
		t.Fatal("the selection does not bind the scoped plan")
	}
	owners := map[string]bool{}
	for _, block := range planned.Plan.Blocks {
		if block.Kind == "CephCluster" && bound.Admits(block) {
			t.Errorf("the scoped apply runs the Ceph step %s", block.ID)
		}
		for _, owner := range reconciliation.ClusterOwners(planned.Plan, block) {
			owners[owner] = true
		}
		if block.Object == withheld || strings.Contains(block.ID, "fdf") {
			t.Errorf("the scoped plan freezes %s (%s/%s), which waits for Machine/%s", block.ID, block.Kind, block.Object, withheld)
		}
	}
	if !owners["ocp-east"] || !owners["ocp-west"] {
		t.Errorf("the scoped plan installs the clusters %v", slices.Sorted(maps.Keys(owners)))
	}
	full, err := lifecycle.PlanOffline(ctx, resolver, options, identity, state, func(_ context.Context, kind, object string) ([]lifecycle.BlockEvidence, error) {
		return slices.DeleteFunc(slices.Clone(records), func(r lifecycle.BlockEvidence) bool { return r.Kind != kind || r.Object != object }), nil
	})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	waiting := strconv.Itoa(len(full.Plan.Blocks)-len(planned.Plan.Blocks)) + " steps wait for the disk inventory of Machine/" + withheld
	if !slices.ContainsFunc(warnings, func(warning diagnostics.Diagnostic) bool {
		return warning.Code == "apply.inventory-pending" && warning.Message == waiting
	}) {
		t.Errorf("the scoped plan warns %+v, want %q", warnings, waiting)
	}
	entry, err := lifecycle.ContractEntry(ctx, resolver, planned.Plan, reconciliation.Plan{Verb: reconciliation.Destroy})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if slices.Contains(entry.Apply, withheld) || slices.ContainsFunc(entry.ApplyPreview, func(stop string) bool { return strings.Contains(stop, withheld) }) {
		t.Errorf("the scoped apply's entry reads %v and previews %v, naming Machine/%s", entry.Apply, entry.ApplyPreview, withheld)
	}
}
