//go:build linux && amd64

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// planRequestDigest hashes a block's request with its kind, object and
// implementation, and without its content digest, so an automation change
// moves only its implementation's header line.
func planRequestDigest(block reconciliation.Block) string {
	digest := sha256.New()
	for _, part := range []string{block.Kind, block.Object, block.Implementation, string(block.Request)} {
		fmt.Fprintf(digest, "%d:%s", len(part), part)
	}
	return hex.EncodeToString(digest.Sum(nil))[:16]
}

func planGoldenList(out *strings.Builder, label string, values []string) {
	if len(values) != 0 {
		fmt.Fprintf(out, "  %s %s\n", label, strings.Join(values, " "))
	}
}

// planGoldenEffects writes what a block does: each impact, each presentation
// group with its Machines, its relaxation, throttle and cluster owners.
func planGoldenEffects(out *strings.Builder, block reconciliation.Block) {
	for _, impact := range block.Impacts {
		fmt.Fprintf(out, "  impact %s\n", impact)
	}
	for _, group := range block.Groups {
		fmt.Fprintf(out, "  group %s machines %s\n", group.ID, strings.Join(group.Machines, " "))
	}
	if block.Relaxation != "" {
		fmt.Fprintf(out, "  relaxation %s\n", block.Relaxation)
	}
	if block.Throttle != "" {
		fmt.Fprintf(out, "  throttle %s\n", block.Throttle)
	}
	planGoldenList(out, "cluster-owner", block.ClusterOwners)
}

// planGolden renders one corpus input's frozen apply plan and its plain
// removal preview: a header with each implementation's content digest once,
// then each apply block with its family, stage, keys, request digest and
// edges by origin, then each removal block with its edges, consumption and
// inverse, each with its impacts, groups, relaxation, throttle and cluster
// owners, and the removal's phases, stops-first set and survivor refusal.
func planGolden(families map[string]string, applied reconciliation.Plan, removal lifecycle.PreviewedRemoval) string {
	var out strings.Builder
	contents := map[string]string{}
	for _, block := range append(slices.Clone(applied.Blocks), removal.Plan.Blocks...) {
		if !reconciliation.IsStopGate(block.BlockDefinition) {
			contents[block.Implementation] = block.ContentDigest
		}
	}
	out.WriteString("# content digests\n")
	for _, implementation := range slices.Sorted(func(yield func(string) bool) {
		for key := range contents {
			if !yield(key) {
				return
			}
		}
	}) {
		fmt.Fprintf(&out, "content %s %s\n", implementation, contents[implementation])
	}
	out.WriteString("# apply\n")
	for _, block := range applied.Blocks {
		fmt.Fprintf(&out, "block %s\n", block.ID)
		fmt.Fprintf(&out, "  %s %s/%s %s stage %s request %s\n", families[block.ID], block.Kind, block.Object, block.Implementation, block.Stage, planRequestDigest(block))
		planGoldenList(&out, "exclusive", block.Exclusive)
		planGoldenList(&out, "consumes", block.Consumes)
		planGoldenList(&out, "depends", block.Dependencies)
		planGoldenList(&out, "prerequisite", block.Prerequisites)
		planGoldenEffects(&out, block)
		if block.Hosts != nil {
			for _, host := range *block.Hosts {
				placed := ""
				if host.Placed {
					placed = " placed"
				}
				fmt.Fprintf(&out, "  host %s %s%s\n", host.Machine, host.Power, placed)
			}
		}
	}
	out.WriteString("# removal\n")
	for _, block := range removal.Plan.Blocks {
		fmt.Fprintf(&out, "block %s\n", block.ID)
		fmt.Fprintf(&out, "  %s/%s %s stage %s request %s\n", block.Kind, block.Object, block.Implementation, block.Stage, planRequestDigest(block))
		planGoldenList(&out, "exclusive", block.Exclusive)
		planGoldenList(&out, "consumes", block.Consumes)
		planGoldenList(&out, "depends", block.Dependencies)
		planGoldenList(&out, "prerequisite", block.Prerequisites)
		planGoldenEffects(&out, block)
		if inverse := block.Inverse; inverse != nil {
			planGoldenList(&out, "leaves-with", inverse.LeavesWith)
			planGoldenList(&out, "kept-hosts", inverse.KeptHosts)
			planGoldenList(&out, "blanks", inverse.Blanks)
			if inverse.Covers != "" {
				fmt.Fprintf(&out, "  covers %s\n", inverse.Covers)
			}
			if inverse.Needs != "" {
				fmt.Fprintf(&out, "  needs %s\n", inverse.Needs)
			}
			for _, survivor := range inverse.Survivors {
				fmt.Fprintf(&out, "  survives %s\n", lifecycle.SurvivorLine(survivor))
			}
			for _, effect := range inverse.Effects {
				fmt.Fprintf(&out, "  effect %s\n", effect.Line())
			}
			if inverse.Basis != "" {
				fmt.Fprintf(&out, "  basis %s\n", inverse.Basis)
			}
			for _, power := range []string{reconciliation.PowerOff, reconciliation.PowerOn} {
				var machines []string
				for _, need := range inverse.Hosts {
					if need.Power == power {
						machines = append(machines, need.Machine)
					}
				}
				planGoldenList(&out, "power-"+power, machines)
			}
			planGoldenList(&out, "influence", inverse.Influence)
			if inverse.Unread {
				out.WriteString("  check reads nothing\n")
			}
			for _, taker := range inverse.Takers() {
				fmt.Fprintf(&out, "  taken back by %s\n", taker)
			}
			if inverse.Phase != "" {
				fmt.Fprintf(&out, "  phase %s\n", inverse.Phase)
			}
			if inverse.Inverted != nil {
				fmt.Fprintf(&out, "  inverted %s\n", strings.Join(append([]string{fmt.Sprint(len(*inverse.Inverted))}, *inverse.Inverted...), " "))
			}
			if inverse.ReplaySafe {
				out.WriteString("  replay-safe\n")
			}
			if inverse.OnKept != "" {
				fmt.Fprintf(&out, "  on-kept %s\n", inverse.OnKept)
			}
			if inverse.OnReleased != "" {
				fmt.Fprintf(&out, "  on-released %s\n", inverse.OnReleased)
			}
			if inverse.KeptReason != "" {
				fmt.Fprintf(&out, "  kept-reason %s\n", inverse.KeptReason)
			}
		}
	}
	out.WriteString("# removal phases\n")
	for _, phase := range []struct {
		label  string
		blocks []string
	}{
		{"pre-stop", removal.PreStop}, {"pre-stop-machines", removal.PreStopMachines}, {"effects", removal.Effects},
		{"machines", removal.Machines}, {"retired", removal.Retired}, {"stops-first", removal.StopsFirst},
	} {
		fmt.Fprintf(&out, "%s %s\n", phase.label, strings.Join(append([]string{fmt.Sprint(len(phase.blocks))}, phase.blocks...), " "))
	}
	for _, block := range removal.Plan.Blocks {
		if request, err := reconciliation.StopGateMembers(block.BlockDefinition); err == nil {
			after := strings.Join(block.Dependencies, ",")
			if after == "" {
				after = "-"
			}
			fmt.Fprintf(&out, "gate %s after %s machines %s\n", block.ID, after, strings.Join(request.Machines, ","))
		}
	}
	refusal := "none"
	if removal.SurvivorRefusal != nil {
		refusal = strings.Join(refusalCodes(removal.SurvivorRefusal), " ")
	}
	fmt.Fprintf(&out, "survivor-refusal %s\n", refusal)
	return out.String()
}

// factsGolden renders what the engine reads about each block of a fresh
// apply and its removal, then a staged destroy's kept-host answer from every
// floor over the finished apply.
// entryGolden pins the Machines each fresh flow proves off before it
// registers, so a change to the entry set shows as a reviewed difference.
func entryGolden(entry lifecycle.EntryTargets) string {
	var out strings.Builder
	out.WriteString("# entry targets\n")
	planGoldenList(&out, "apply", entry.Apply)
	planGoldenList(&out, "destroy", entry.Destroy)
	return out.String()
}

func factsGolden(facts []lifecycle.BlockFacts, kept []lifecycle.StagedKept) string {
	var out strings.Builder
	out.WriteString("# facts\n")
	for _, fact := range facts {
		var flags []string
		for _, flag := range []struct {
			label string
			set   bool
		}{
			{"apply-only-material", fact.ApplyOnlyMaterial}, {"controller-independent", fact.ControllerIndependent}, {"controller-precursor", fact.ControllerPrecursor},
			{"power-target", fact.PowerTarget}, {"deletes-machine", fact.DeletesMachine}, {"releases-machine", fact.ReleasesMachine},
			{"removes-host", fact.RemovesHost}, {"retains-root", fact.RetainsRoot}, {"online-removal", fact.OnlineRemoval}, {"pre-stop", fact.PreStop},
			{"keeps-hosts", fact.KeepsHosts}, {"retires-offline", fact.RetiresOffline}, {"relaxes-machine", fact.RelaxesMachine}, {"abandons-machine", fact.AbandonsMachine},
		} {
			if flag.set {
				flags = append(flags, flag.label)
			}
		}
		if len(fact.Names)+len(fact.RunsOn)+len(fact.Produced)+len(flags)+len(fact.OnlineRetirement)+len(fact.OnlineKeptHosts)+len(fact.ContainedBy)+len(fact.HostedOn) == 0 {
			continue
		}
		fmt.Fprintf(&out, "block %s\n", fact.Block)
		planGoldenList(&out, "names", fact.Names)
		planGoldenList(&out, "runs-on", fact.RunsOn)
		planGoldenList(&out, "produces", fact.Produced)
		planGoldenList(&out, "is", flags)
		planGoldenList(&out, "online-retirement", fact.OnlineRetirement)
		planGoldenList(&out, "online-kept-hosts", fact.OnlineKeptHosts)
		planGoldenList(&out, "contained-by", fact.ContainedBy)
		if fact.HostedOn != "" {
			fmt.Fprintf(&out, "  hosted-on %s\n", fact.HostedOn)
		}
	}
	out.WriteString("# staged kept hosts\n")
	for _, floor := range kept {
		if floor.Refusal != nil {
			fmt.Fprintf(&out, "floor %s refuses %s\n", floor.Floor, strings.Join(refusalCodes(floor.Refusal), " "))
			continue
		}
		fmt.Fprintf(&out, "floor %s scope %d\n", floor.Floor, len(floor.Scope))
		for _, id := range floor.Scope {
			if hosts, found := floor.Hosts[id]; found {
				line := strings.Join(hosts, " ")
				if floor.Online[id] {
					line += " online"
				}
				if blanks := floor.Blanks[id]; len(blanks) != 0 {
					line += " blanks " + strings.Join(blanks, " ")
				}
				fmt.Fprintf(&out, "  keeps %s %s\n", id, line)
			}
		}
		for _, power := range floor.Power {
			fmt.Fprintf(&out, "  power %s %s %s\n", power.Block, power.Machine, power.Power)
		}
	}
	return out.String()
}

func corpusFamilies(planned plannedExample) map[string]string {
	families := map[string]string{}
	for _, block := range planned.blocks {
		families[block.definition.ID] = block.family
	}
	return families
}

// TestEveryCorpusPlanMatchesItsGolden pins, for every planning corpus input
// that plans, its frozen apply plan and its plain removal preview in
// testdata/plans/<input>.golden; a golden whose input no longer plans fails.
func TestEveryCorpusPlanMatchesItsGolden(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	planned := map[string]bool{}
	for _, input := range plannedCorpus(t) {
		planned[input.name] = true
		removal, err := lifecycle.RemovalPreview(context.Background(), resolver, input.plan.Plan, nil)
		if err != nil {
			t.Errorf("%s: the removal refuses: %v", input.name, diagnostics.Of(err))
			continue
		}
		facts, kept, err := lifecycle.ContractFacts(context.Background(), resolver, input.plan.Plan, removal.Plan)
		if err != nil {
			t.Errorf("%s: the engine reads no facts: %v", input.name, diagnostics.Of(err))
			continue
		}
		entry, err := lifecycle.ContractEntry(context.Background(), resolver, input.plan.Plan, removal.Plan)
		if err != nil {
			t.Errorf("%s: the engine reads no entry targets: %v", input.name, diagnostics.Of(err))
			continue
		}
		matchesTextGolden(t, filepath.Join("plans", input.name), []byte(planGolden(corpusFamilies(input), input.plan.Plan, removal)+factsGolden(facts, kept)+entryGolden(entry)))
	}
	goldens, err := filepath.Glob(filepath.Join("testdata", "plans", "*.golden"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range goldens {
		if name := strings.TrimSuffix(filepath.Base(path), ".golden"); !planned[name] {
			t.Errorf("%s pins %s, which no planning corpus input plans; delete it", path, name)
		}
	}
}

// The golden moves on a removed edge, a changed phase, stops-first set,
// survivor refusal, impact, group, retained effect, removal consumption and
// request, and a changed content digest
// moves only its implementation's header line.
func TestTheCorpusPlanGoldenShowsEachPlantedChange(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	input := corpus[index]
	removal, err := lifecycle.RemovalPreview(context.Background(), resolver, input.plan.Plan, nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	families := corpusFamilies(input)
	base := strings.Split(planGolden(families, input.plan.Plan, removal), "\n")
	changed := func(applied reconciliation.Plan, preview lifecycle.PreviewedRemoval) []string {
		var lines []string
		for i, line := range strings.Split(planGolden(families, applied, preview), "\n") {
			if i >= len(base) || base[i] != line {
				lines = append(lines, line)
			}
		}
		return lines
	}
	clone := func() reconciliation.Plan {
		plan := input.plan.Plan
		plan.Blocks = slices.Clone(plan.Blocks)
		return plan
	}
	edged := slices.IndexFunc(input.plan.Plan.Blocks, func(block reconciliation.Block) bool { return len(block.Dependencies) != 0 })
	if edged < 0 || len(removal.Retired) == 0 {
		t.Fatal("env-ha-shape freezes no edge or no retirement")
	}
	plan := clone()
	plan.Blocks[edged].Dependencies = plan.Blocks[edged].Dependencies[1:]
	if lines := changed(plan, removal); len(lines) == 0 {
		t.Error("a removed edge leaves the golden unchanged")
	}
	phased := removal
	phased.Retired = phased.Retired[1:]
	if lines := changed(input.plan.Plan, phased); len(lines) != 1 || !strings.HasPrefix(lines[0], "retired ") {
		t.Errorf("a changed phase moves %q", lines)
	}
	stopped := removal
	stopped.StopsFirst = append(slices.Clone(removal.StopsFirst), "planted")
	if lines := changed(input.plan.Plan, stopped); len(lines) != 1 || !strings.HasPrefix(lines[0], "stops-first ") {
		t.Errorf("a changed stops-first set moves %q", lines)
	}
	refused := removal
	refused.SurvivorRefusal = errors.New("planted.survivor")
	if lines := changed(input.plan.Plan, refused); len(lines) != 1 || lines[0] != "survivor-refusal planted.survivor" {
		t.Errorf("a planted survivor refusal moves %q", lines)
	}
	plan = clone()
	plan.Blocks[edged].Impacts = append(slices.Clone(plan.Blocks[edged].Impacts), "planted-impact")
	if lines := changed(plan, removal); len(lines) == 0 {
		t.Error("a planted impact leaves the golden unchanged")
	}
	retained := slices.IndexFunc(removal.Plan.Blocks, func(block reconciliation.Block) bool { return len(block.Inverse.Kept()) != 0 })
	if retained < 0 {
		t.Fatal("env-ha-shape freezes no retaining removal")
	}
	inverted := removal
	inverted.Plan.Blocks = slices.Clone(removal.Plan.Blocks)
	inverse := *inverted.Plan.Blocks[retained].Inverse
	inverse.Effects = append(reconciliation.CloneEffects(inverse.Effects), reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationController, "planted", reconciliation.RetainedOutlivesContext))
	inverted.Plan.Blocks[retained].Inverse = &inverse
	if lines := changed(input.plan.Plan, inverted); len(lines) == 0 {
		t.Error("a planted retained effect leaves the golden unchanged")
	}
	for _, power := range []string{reconciliation.PowerOff, reconciliation.PowerOn} {
		powered := slices.IndexFunc(removal.Plan.Blocks, func(block reconciliation.Block) bool {
			return block.Inverse != nil && slices.ContainsFunc(block.Inverse.Hosts, func(need reconciliation.HostNeed) bool { return need.Power == power })
		})
		if powered < 0 {
			t.Fatalf("env-ha-shape freezes no power-%s need", power)
		}
		needed := removal
		needed.Plan.Blocks = slices.Clone(removal.Plan.Blocks)
		column := *needed.Plan.Blocks[powered].Inverse
		column.Hosts = append(slices.Clone(column.Hosts), reconciliation.HostNeed{Machine: "zz-planted", Power: power})
		needed.Plan.Blocks[powered].Inverse = &column
		if lines := changed(input.plan.Plan, needed); len(lines) != 1 || !strings.HasPrefix(lines[0], "  power-"+power+" ") || !strings.HasSuffix(lines[0], " zz-planted") {
			t.Errorf("a planted power-%s row moves %q", power, lines)
		}
	}
	plan = clone()
	hosted := slices.IndexFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.Hosts != nil && len(*block.Hosts) != 0 })
	if hosted < 0 {
		t.Fatal("env-ha-shape freezes no apply host row")
	}
	rows := slices.Clone(*plan.Blocks[hosted].Hosts)
	rows[0].Power, rows[0].Placed = "planted", false
	plan.Blocks[hosted].Hosts = &rows
	if lines := changed(plan, removal); len(lines) != 1 || lines[0] != "  host "+rows[0].Machine+" planted" {
		t.Errorf("a planted apply host row moves %q", lines)
	}
	influencing := slices.IndexFunc(removal.Plan.Blocks, func(block reconciliation.Block) bool {
		return block.Inverse != nil && len(block.Inverse.Influence) != 0
	})
	if influencing < 0 {
		t.Fatal("env-ha-shape freezes no influence")
	}
	influenced := removal
	influenced.Plan.Blocks = slices.Clone(removal.Plan.Blocks)
	changes := *influenced.Plan.Blocks[influencing].Inverse
	changes.Influence = append(slices.Clone(changes.Influence), "zz-planted")
	influenced.Plan.Blocks[influencing].Inverse = &changes
	if lines := changed(input.plan.Plan, influenced); len(lines) != 1 || !strings.HasPrefix(lines[0], "  influence ") || !strings.HasSuffix(lines[0], " zz-planted") {
		t.Errorf("a planted influence moves %q", lines)
	}
	consumed := removal
	consumed.Plan.Blocks = slices.Clone(removal.Plan.Blocks)
	consumed.Plan.Blocks[retained].Consumes = append(slices.Clone(consumed.Plan.Blocks[retained].Consumes), "planted")
	if lines := changed(input.plan.Plan, consumed); len(lines) == 0 {
		t.Error("a planted removal consumption leaves the golden unchanged")
	}
	grouped := removal
	grouped.Plan.Blocks = slices.Clone(removal.Plan.Blocks)
	grouped.Plan.Blocks[0].Groups = append(slices.Clone(grouped.Plan.Blocks[0].Groups), reconciliation.Group{ID: "planted", Machines: []string{"m"}})
	if lines := changed(input.plan.Plan, grouped); len(lines) == 0 {
		t.Error("a planted removal group leaves the golden unchanged")
	}
	plan = clone()
	plan.Blocks[0].Request = append(slices.Clone(plan.Blocks[0].Request[:len(plan.Blocks[0].Request)-1]), []byte(`,"planted":true}`)...)
	if lines := changed(plan, removal); len(lines) != 1 || !strings.Contains(lines[0], " request ") {
		t.Errorf("a changed request moves %q", lines)
	}
	plan = clone()
	implementation := plan.Blocks[0].Implementation
	for i := range plan.Blocks {
		if plan.Blocks[i].Implementation == implementation {
			plan.Blocks[i].ContentDigest = "planted"
		}
	}
	planted := removal
	planted.Plan.Blocks = slices.Clone(removal.Plan.Blocks)
	for i := range planted.Plan.Blocks {
		if planted.Plan.Blocks[i].Implementation == implementation {
			planted.Plan.Blocks[i].ContentDigest = "planted"
		}
	}
	if lines := changed(plan, planted); !slices.Equal(lines, []string{"content " + implementation + " planted"}) {
		t.Errorf("a changed content digest moves %q", lines)
	}
}

// labServicesRemovalLeaks names each lab-services apply block that consumes an
// authorization and each removal step that consumes data-loss or plans an
// impact other than a removal or a close.
func labServicesRemovalLeaks(applied, removal reconciliation.Plan) []string {
	var leaks []string
	for _, block := range applied.Blocks {
		if len(block.Consumes) != 0 {
			leaks = append(leaks, "apply "+block.ID+" consumes "+strings.Join(block.Consumes, " "))
		}
	}
	for _, block := range removal.Blocks {
		if slices.Contains(block.Consumes, "data-loss") {
			leaks = append(leaks, "removal "+block.ID+" consumes data-loss")
		}
		for _, impact := range block.Impacts {
			if !strings.HasPrefix(impact, "remove-") && !strings.HasPrefix(impact, "close-") {
				leaks = append(leaks, "removal "+block.ID+" plans "+impact)
			}
		}
	}
	return leaks
}

// The lab-services apply consumes no authorization, and its removal consumes
// no data-loss and only removes and closes (B671); a planted data-loss
// consumption fails.
func TestLabServicesRemovalOnlyRemovesAndCloses(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-services"))
	planned, err := lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: "lab-services"}, state, nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	removal, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.Plan, nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(removal.Plan.Blocks) == 0 {
		t.Fatal("the lab-services removal plans nothing")
	}
	if leaks := labServicesRemovalLeaks(planned.Plan, removal.Plan); len(leaks) != 0 {
		t.Fatalf("lab-services: %v", leaks)
	}
	planted := removal.Plan
	planted.Blocks = slices.Clone(planted.Blocks)
	planted.Blocks[0].Consumes = append(slices.Clone(planted.Blocks[0].Consumes), "data-loss")
	if leaks := labServicesRemovalLeaks(planned.Plan, planted); len(leaks) != 1 {
		t.Fatalf("a planted data-loss consumption leaks %v", leaks)
	}
}

// The facts section moves on a planted power target and a planted kept host.
func TestTheCorpusFactsGoldenShowsEachPlantedChange(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	removal, err := lifecycle.RemovalPreview(context.Background(), resolver, corpus[index].plan.Plan, nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	facts, kept, err := lifecycle.ContractFacts(context.Background(), resolver, corpus[index].plan.Plan, removal.Plan)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	base := factsGolden(facts, kept)
	planted := slices.Clone(facts)
	target := slices.IndexFunc(planted, func(fact lifecycle.BlockFacts) bool { return !fact.PowerTarget })
	planted[target].PowerTarget = true
	if factsGolden(planted, kept) == base {
		t.Error("a planted power target leaves the facts golden unchanged")
	}
	floor := slices.IndexFunc(kept, func(answer lifecycle.StagedKept) bool { return len(answer.Hosts) != 0 })
	if floor < 0 {
		t.Fatal("env-ha-shape keeps no host from any floor")
	}
	moved := slices.Clone(kept)
	moved[floor].Online = map[string]bool{}
	if factsGolden(facts, moved) == base {
		t.Error("a kept host no longer online leaves the facts golden unchanged")
	}
}

// A fresh flow's preview names under Power off before running exactly the Machines
// its admission proves off, on every corpus input.
func TestEveryCorpusPreviewStopsWhatAdmissionReads(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, input := range plannedCorpus(t) {
		removal, err := lifecycle.RemovalPreview(context.Background(), resolver, input.plan.Plan, nil)
		if err != nil {
			t.Errorf("%s: the removal preview: %v", input.name, diagnostics.Of(err))
			continue
		}
		entry, err := lifecycle.ContractEntry(context.Background(), resolver, input.plan.Plan, removal.Plan)
		if err != nil {
			t.Errorf("%s: %v", input.name, diagnostics.Of(err))
			continue
		}
		admits := func(names []string) []string { return slices.Compact(slices.Sorted(slices.Values(names))) }
		if !slices.Equal(entry.ApplyPreview, admits(entry.Apply)) {
			t.Errorf("%s: the apply preview stops %v, admission reads %v", input.name, entry.ApplyPreview, entry.Apply)
		}
		if !slices.Equal(entry.DestroyPreview, admits(entry.Destroy)) {
			t.Errorf("%s: the destroy preview stops %v, admission reads %v", input.name, entry.DestroyPreview, entry.Destroy)
		}
	}
}
