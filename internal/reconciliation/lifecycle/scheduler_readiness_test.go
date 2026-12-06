package lifecycle

import (
	"bufio"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func readinessPlan(random *rand.Rand, size int) reconciliation.Plan {
	plan := reconciliation.Plan{Verb: reconciliation.Apply}
	for index := range size {
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "block-" + strconv.Itoa(index), Stage: reconciliation.StageMachines}}
		for range random.IntN(4) {
			if index > 0 {
				block.Dependencies = append(block.Dependencies, "block-"+strconv.Itoa(random.IntN(index)))
			}
		}
		if random.IntN(8) == 0 {
			block.Dependencies = append(block.Dependencies, "outside-the-plan")
		}
		plan.Blocks = append(plan.Blocks, block)
	}
	random.Shuffle(len(plan.Blocks), func(i, j int) { plan.Blocks[i], plan.Blocks[j] = plan.Blocks[j], plan.Blocks[i] })
	return plan
}

func TestTheSchedulerAdmitsWhatTheFrozenAdmissionAdmitsAsBlocksSettle(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 18))
	moves := []reconciliation.BlockState{reconciliation.BlockPending, reconciliation.BlockRunning, reconciliation.BlockDone, reconciliation.BlockFailed, reconciliation.BlockUnknown, reconciliation.BlockDone, reconciliation.BlockDone, reconciliation.BlockDone}
	for round := range 40 {
		plan := readinessPlan(random, 1+random.IntN(40))
		states := map[string]reconciliation.BlockState{}
		for _, block := range plan.Blocks {
			if random.IntN(3) == 0 {
				states[block.ID] = moves[random.IntN(len(moves))]
			}
		}
		c := Service{}.serving(command{}).newScheduler(invocation{plan: plan}, states, reconciliation.Selection{}, removalPhases{}, removalPhases{})
		for move := range 3 * len(plan.Blocks) {
			wantKind, want := firstAdmission(plan, c.states, c.selection, c.observed, c.worked, c.running)
			gotKind, got := admissionOver(plan, c.states, c.selection, c.observed, c.worked, c.running, false, c.startable)
			if gotKind != wantKind || !slices.Equal(got, want) {
				t.Fatalf("round %d move %d: the scheduler admits %s %v where the frozen admission admits %s %v", round, move, gotKind, got, wantKind, want)
			}
			block := plan.Blocks[random.IntN(len(plan.Blocks))]
			c.settle(step{block: block.ID, state: moves[random.IntN(len(moves))]})
		}
	}
}

// corpusPlans reads the frozen order of every apply and removal of the plan
// golden corpus: each block's id and dependencies, in frozen order.
func corpusPlans(t *testing.T) map[string]reconciliation.Plan {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "cmd", "bootwright", "testdata", "plans", "*.golden"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("the plan golden corpus is not readable: %v", err)
	}
	plans := map[string]reconciliation.Plan{}
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		section := ""
		scanner := bufio.NewScanner(file)
		scanner.Buffer(nil, 1<<20)
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "# "):
				section = strings.TrimPrefix(line, "# ")
			case section != "apply" && section != "removal":
			case strings.HasPrefix(line, "block "):
				key := filepath.Base(path) + " " + section
				plan := plans[key]
				plan.Verb = reconciliation.Apply
				if section == "removal" {
					plan.Verb = reconciliation.Destroy
				}
				plan.Blocks = append(plan.Blocks, reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: strings.TrimPrefix(line, "block "), Stage: reconciliation.StageMachines}})
				plans[key] = plan
			case strings.HasPrefix(line, "  depends "):
				key := filepath.Base(path) + " " + section
				blocks := plans[key].Blocks
				blocks[len(blocks)-1].Dependencies = strings.Fields(strings.TrimPrefix(line, "  depends "))
			}
		}
		_ = file.Close()
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return plans
}

func TestReadyAndTheSchedulerAgreeWithAdmitStart(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 1569))
	plans := corpusPlans(t)
	for round := range 40 {
		plans["random-"+strconv.Itoa(round)] = readinessPlan(random, 1+random.IntN(40))
	}
	moves := []reconciliation.BlockState{reconciliation.BlockPending, reconciliation.BlockRunning, reconciliation.BlockDone, reconciliation.BlockFailed, reconciliation.BlockUnknown, reconciliation.BlockDone, reconciliation.BlockDone}
	dependants := 0
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for name := range plans {
			if !yield(name) {
				return
			}
		}
	}) {
		plan := plans[name]
		for _, block := range plan.Blocks {
			dependants += len(block.Dependencies)
		}
		for range 8 {
			states := reconciliation.BlockStates{}
			for _, block := range plan.Blocks {
				if random.IntN(2) == 0 {
					states[block.ID] = moves[random.IntN(len(moves))]
				}
			}
			c := NewForTest(TestConfig{}).serving(command{}).newScheduler(invocation{plan: plan}, states, reconciliation.Selection{}, removalPhases{}, removalPhases{})
			for move := range len(plan.Blocks) + 1 {
				var want []string
				for index, block := range plan.Blocks {
					admitted := c.states.Of(block.ID) == reconciliation.BlockPending && reconciliation.AdmitStart(plan, c.states, block) == (reconciliation.StartRefusal{})
					if c.startable(index, block) != admitted {
						t.Fatalf("%s move %d: the scheduler startable(%s) = %t, AdmitStart over a pending block = %t", name, move, block.ID, !admitted, admitted)
					}
					if admitted {
						want = append(want, block.ID)
					}
				}
				var ready []string
				for _, block := range reconciliation.Ready(plan, c.states) {
					ready = append(ready, block.ID)
				}
				if !slices.Equal(ready, want) {
					t.Fatalf("%s move %d: Ready = %v, AdmitStart admits %v", name, move, ready, want)
				}
				block := plan.Blocks[random.IntN(len(plan.Blocks))]
				c.settle(step{block: block.ID, state: moves[random.IntN(len(moves))]})
			}
		}
	}
	if dependants == 0 {
		t.Fatal("the corpus holds no frozen dependency")
	}
}

func TestAdmissionDoesNotDependOnWhetherAResolutionRanFirst(t *testing.T) {
	first, second := definition("alpha"), definition("bravo")
	first.Stage, second.Stage = reconciliation.StageInfrastructureServices, reconciliation.StageMachines
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{first, second})
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]reconciliation.BlockState{"alpha": reconciliation.BlockFailed, "bravo": reconciliation.BlockPending}
	selection := reconciliation.Selection{Stages: reconciliation.StageSelection{reconciliation.StageMachines}}
	for name, observed := range map[string]map[string]bool{"before any resolution": nil, "after a resolution": {"alpha": true}} {
		kind, admitted := firstAdmission(plan, states, selection, observed, nil, nil)
		if kind != StepRetry || len(admitted) != 0 {
			t.Fatalf("%s: admission = %s %v, want the retry kind with nothing admitted", name, kind, admitted)
		}
	}
	if kind, admitted := firstAdmission(plan, states, selection, nil, map[string]bool{"alpha": true}, nil); kind != StepRetry || len(admitted) != 0 {
		t.Fatalf("after an attempt admission = %s %v", kind, admitted)
	}
}

func BenchmarkSchedulerAdmissionOverAWidePlan(b *testing.B) {
	plan := readinessPlan(rand.New(rand.NewPCG(1, 2)), 256)
	c := Service{}.serving(command{}).newScheduler(invocation{plan: plan}, map[string]reconciliation.BlockState{}, reconciliation.Selection{}, removalPhases{}, removalPhases{})
	for b.Loop() {
		admissionOver(plan, c.states, c.selection, c.observed, c.worked, c.running, false, c.startable)
	}
}

func BenchmarkFrozenAdmissionOverAWidePlan(b *testing.B) {
	plan := readinessPlan(rand.New(rand.NewPCG(1, 2)), 256)
	states := map[string]reconciliation.BlockState{}
	for b.Loop() {
		firstAdmission(plan, states, reconciliation.Selection{}, nil, nil, nil)
	}
}
