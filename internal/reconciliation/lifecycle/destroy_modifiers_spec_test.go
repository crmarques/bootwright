package lifecycle

import (
	"context"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const destroyModifiersHeading = "### Destroy modifiers"

// destroyModifierColumns names each entry-state column of the matrix by the
// state-machine rows whose arrangements reach it.
var destroyModifierColumns = []struct {
	header string
	rows   []string
}{
	{"No operation or completed destroy", []string{"no operation, or completed destroy"}},
	{"Apply unfinished", []string{"apply running", "apply failed", "apply failed, every block `done`", "apply paused", "apply unknown", "restoring apply running, paused, unknown or failed"}},
	{"Apply done", []string{"apply done"}},
	{"Whole destroy unfinished", []string{"destroy running", "destroy paused", "destroy failed", "destroy unknown"}},
	{"Staged destroy unfinished", []string{"staged destroy running, paused, unknown or failed"}},
	{"Trimmed", []string{"staged destroy done (trimmed)"}},
}

// modifierProbe is one destroy carrying a modifier over an arranged state: the
// request it sends, given the floor the current operation froze, or the
// clusters floor where none did, and the Machine a token names.
type modifierProbe func(floor stagedFloor, machine string) DestroyRequest

// destroyModifierRows is how the test sends each row's modifier. A row with
// clusters reaches its states over two clusters; every other row over the
// state machine's own arrangements. A token names the Machine of a step the
// destroy without it would remove.
var destroyModifierRows = map[string]struct {
	probes   []modifierProbe
	clusters bool
	token    bool
}{
	"`--from-stage <floor>`": {probes: []modifierProbe{
		func(floor stagedFloor, _ string) DestroyRequest {
			return DestroyRequest{Command: Command{Floor: string(floor.stage)}}
		},
		func(stagedFloor, string) DestroyRequest {
			return DestroyRequest{Command: Command{Floor: string(reconciliation.StageSubstrates)}}
		},
		func(stagedFloor, string) DestroyRequest {
			return DestroyRequest{Command: Command{Floor: string(reconciliation.StageAddOns)}}
		},
	}},
	"`--from-stage <floor> --clusters <names>`": {clusters: true, probes: []modifierProbe{
		func(stagedFloor, string) DestroyRequest {
			return DestroyRequest{Command: Command{Floor: string(reconciliation.StageClusters), FloorClusters: []string{"a"}}}
		},
		func(stagedFloor, string) DestroyRequest {
			return DestroyRequest{Command: Command{Floor: string(reconciliation.StageClusters), FloorClusters: []string{"b"}}}
		},
		func(stagedFloor, string) DestroyRequest {
			return DestroyRequest{Command: Command{Floor: string(reconciliation.StageClusters), FloorClusters: []string{"a", "b"}}}
		},
	}},
	"`--object <Kind/name>`": {probes: []modifierProbe{
		func(stagedFloor, string) DestroyRequest {
			return DestroyRequest{Command: Command{Objects: []string{"ArtifactServer/charlie"}}}
		},
		func(stagedFloor, string) DestroyRequest {
			return DestroyRequest{Command: Command{Objects: []string{"ArtifactServer/bravo"}}}
		},
	}},
	"`--keep-going`": {probes: []modifierProbe{
		func(stagedFloor, string) DestroyRequest { return DestroyRequest{Command: Command{KeepGoing: true}} },
	}},
	"`--authorize erase=<machine>:<method>`": {token: true, probes: []modifierProbe{
		func(_ stagedFloor, machine string) DestroyRequest {
			return DestroyRequest{Command: Command{Relaxations: map[string]string{machine: EraseRetain}}}
		},
	}},
	"`--authorize abandon=<machine>`": {token: true, probes: []modifierProbe{
		func(_ stagedFloor, machine string) DestroyRequest {
			return DestroyRequest{Command: Command{Relaxations: map[string]string{machine: Abandon}}}
		},
	}},
	"`--unregistered <machines>`": {token: true, probes: []modifierProbe{
		func(_ stagedFloor, machine string) DestroyRequest {
			return DestroyRequest{Command: Command{Unregistered: []string{machine}}}
		},
	}},
	"`--dry-run`": {probes: []modifierProbe{
		func(stagedFloor, string) DestroyRequest { return DestroyRequest{} },
	}},
}

// modifierRefusals are the refusals a modifier itself raises before
// registration; a destroy the preview admits must raise none of them.
var modifierRefusals = []string{engineInputInvalid.Code, authorizeUnneeded.Code, destroyStageChanged.Code, destroyStageKeepsUnfinished.Code}

// clusteredArrangements reach each column over two clusters, a and b, with an
// add-on of a: the narrowed staged destroys are the state machine's own.
func clusteredArrangements() map[string]map[string]func(*testing.T, *harness) {
	rows := stateMachineRows()
	return map[string]map[string]func(*testing.T, *harness){
		"No operation or completed destroy": {"no operation": func(_ *testing.T, h *harness) { twoClustersOver(h) }},
		"Apply unfinished": {
			"an apply whose add-on of a failed":           clusteredApply(reconciliation.OutcomeFailed),
			"an apply whose add-on of a lost its outcome": clusteredApply(reconciliation.OutcomeUnknown),
		},
		"Apply done": {
			"a completed apply": func(t *testing.T, h *harness) { twoClustersOver(h); completeApply(t, h) },
			"a completed apply that lost the add-on's block record": func(t *testing.T, h *harness) {
				twoClustersOver(h)
				lose(h, path.Join(completeApply(t, h), "blocks", "gitops-a")+"/")
			},
		},
		"Whole destroy unfinished": {
			"a removal whose block failed":           clusteredRemoval(reconciliation.OutcomeFailed, ""),
			"a removal whose block lost its outcome": clusteredRemoval(reconciliation.OutcomeUnknown, ""),
			"a removal whose executor died":          clusteredRemoval(reconciliation.OutcomeFailed, reconciliation.OperationRunning),
		},
		"Staged destroy unfinished": {"a staged destroy narrowed to one cluster whose block failed": rows["staged destroy running, paused, unknown or failed"].cases["a staged destroy narrowed to one cluster whose block failed"].arrange},
		"Trimmed":                   {"a staged destroy from the clusters stage of one cluster": rows["staged destroy done (trimmed)"].cases["a staged destroy from the clusters stage of one cluster"].arrange},
	}
}

func clusteredApply(outcome reconciliation.Outcome) func(*testing.T, *harness) {
	return func(t *testing.T, h *harness) {
		twoClustersOver(h)
		h.capability.outcomeFor = map[string]Result{"gitops-a": {Outcome: outcome}}
		if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
			t.Fatalf("the apply whose add-on reported %s succeeded", outcome)
		}
		h.capability.outcomeFor = nil
	}
}

// clusteredRemoval leaves a whole destroy over two clusters whose first block
// reports outcome, rewritten to state when one is given.
func clusteredRemoval(outcome reconciliation.Outcome, state reconciliation.OperationState) func(*testing.T, *harness) {
	return func(t *testing.T, h *harness) {
		twoClustersOver(h)
		completeApply(t, h)
		h.capability.outcomes = []Result{{Outcome: outcome}}
		if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
			t.Fatalf("the removal whose block reported %s succeeded", outcome)
		}
		h.capability.outcomes = nil
		if state != "" {
			rewriteState(t, h, path.Join(currentOperation(t, h), "status.json"), string(state))
		}
	}
}

func twoClustersOver(h *harness) {
	h.capability.definitions = []reconciliation.BlockDefinition{
		stagedDefinition("alpha", reconciliation.StageInfrastructureServices),
		ownedClusterBlock("cluster-a", api.OpenShiftCluster, "a", "alpha"),
		ownedClusterBlock("cluster-b", api.OpenShiftCluster, "b", "alpha"),
		clusterAddOn("gitops-a", "a"),
	}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = anyKindResolver{testResolver{capability: h.capability}} })
}

// arrangedCase is one durable state a column covers.
type arrangedCase struct {
	name    string
	arrange func(*testing.T, *harness)
}

func columnCases(t *testing.T, column int, clustered bool) []arrangedCase {
	t.Helper()
	var cases []arrangedCase
	if clustered {
		for name, arrange := range clusteredArrangements()[destroyModifierColumns[column].header] {
			cases = append(cases, arrangedCase{name, arrange})
		}
		return cases
	}
	rows := stateMachineRows()
	for _, row := range destroyModifierColumns[column].rows {
		known, found := rows[row]
		if !found {
			t.Fatalf("the column %q names the state-machine row %q, which the test does not know", destroyModifierColumns[column].header, row)
		}
		for name, test := range known.cases {
			cases = append(cases, arrangedCase{row + ", " + name, test.arrange})
		}
	}
	slices.SortFunc(cases, func(x, y arrangedCase) int { return strings.Compare(x.name, y.name) })
	return cases
}

// arranged is a fresh harness holding the case, with the relaxing capability
// in place unless the arrangement brings its own; held reports which.
func arranged(t *testing.T, test arrangedCase) (*harness, bool) {
	t.Helper()
	h := newPlannedHarness(t, chainedDefinitions())
	own := &modifierCapability{testCapability: h.capability}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: own} })
	test.arrange(t, h)
	held, _ := h.service.capabilities.(testResolver)
	return h, held.capability == Capability(own)
}

// heldFloor is the floor the current operation froze, or the clusters floor.
func heldFloor(t *testing.T, h *harness) stagedFloor {
	t.Helper()
	ctx := context.Background()
	floor := stagedFloor{stage: reconciliation.StageClusters}
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		store := h.service.store(view)
		index, err := store.Index(ctx)
		if err != nil || index.Current == "" {
			return nil
		}
		operation, err := store.ReadOperation(ctx, index.Current)
		if err == nil && operation.Stage != nil {
			floor = floorOf(operation.Stage)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return floor
}

// previewed sends request through the destroy's preview, `destroy --dry-run`.
func previewed(h *harness, request DestroyRequest) (*PlanResult, string) {
	result, err := h.service.Plan(context.Background(), PlanRequest{
		ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{KeepGoing: request.Command.KeepGoing, Relaxations: request.Command.Relaxations, Unregistered: request.Command.Unregistered, PoweredOff: request.Command.PoweredOff, Floor: request.Command.Floor, FloorClusters: request.Command.FloorClusters, Objects: request.Command.Objects},
	})
	if err != nil {
		return nil, "refuses `" + firstCode(err) + "`"
	}
	return result, "admits"
}

// removedMachine names the Machine of a step the destroy without a token
// would remove, or a Machine no step names where it removes nothing.
func removedMachine(h *harness, request DestroyRequest) string {
	request.Command.Relaxations, request.Command.Unregistered, request.Command.PoweredOff = nil, nil, nil
	result, _ := previewed(h, request)
	if result == nil {
		return "unnamed"
	}
	for _, step := range slices.Backward(result.Steps) {
		if step.State != string(reconciliation.BlockDone) {
			return step.Object
		}
	}
	return "unnamed"
}

// destroyModifierOutcomes drives every probe of every row over every case of
// every column, through the preview and through the destroy itself, and
// returns what each cell observed.
func destroyModifierOutcomes(t *testing.T) map[string]map[string]map[string]bool {
	t.Helper()
	observed := map[string]map[string]map[string]bool{}
	for row, modifier := range destroyModifierRows {
		observed[row] = map[string]map[string]bool{}
		for column := range destroyModifierColumns {
			header := destroyModifierColumns[column].header
			observed[row][header] = map[string]bool{}
			for _, test := range columnCases(t, column, modifier.clusters) {
				for index, probe := range modifier.probes {
					h, held := arranged(t, test)
					if modifier.token && !held {
						continue
					}
					request := probe(heldFloor(t, h), "")
					if modifier.token {
						request = probe(heldFloor(t, h), removedMachine(h, request))
					}
					_, outcome := previewed(h, request)
					observed[row][header][outcome] = true
					d, _ := arranged(t, test)
					request.ContextName, request.SkipConfirmation = testContextName, true
					_, err := d.service.Destroy(context.Background(), request)
					code := firstCode(err)
					switch {
					case outcome != "admits" && outcome != "refuses `"+code+"`":
						t.Errorf("%s, %s, probe %d: the preview %s and the destroy returns %q (%v)", row, test.name, index, outcome, code, err)
					case outcome == "admits" && slices.Contains(modifierRefusals, code):
						t.Errorf("%s, %s, probe %d: the preview admits and the destroy refuses %s (%v)", row, test.name, index, code, err)
					}
				}
			}
		}
	}
	return observed
}

// matrixMismatches compares each cell, a list of outcomes joined by " or ",
// with the set of outcomes the code returned for its row and column.
func matrixMismatches(table [][]string, observed map[string]map[string]map[string]bool) []string {
	var mismatches []string
	seen := map[string]bool{}
	for _, row := range table {
		outcomes, known := observed[row[0]]
		if !known {
			mismatches = append(mismatches, "the matrix holds the row "+row[0]+", which the test does not send")
			continue
		}
		seen[row[0]] = true
		for column, cell := range row[1:] {
			got := slices.Sorted(maps.Keys(outcomes[destroyModifierColumns[column].header]))
			want := strings.Split(cell, " or ")
			slices.Sort(want)
			if !slices.Equal(got, want) {
				mismatches = append(mismatches, row[0]+" over "+destroyModifierColumns[column].header+" reads "+cell+", and the code "+strings.Join(got, " or "))
			}
		}
	}
	for row := range observed {
		if !seen[row] {
			mismatches = append(mismatches, "the matrix holds no row "+row)
		}
	}
	return mismatches
}

// TestTheDestroyModifiersMatrixMatchesTheCode reads the destroy modifiers
// matrix of the state owner and sends each modifier, through the preview and
// through the destroy, over every durable state each column covers; a cell
// must name exactly the outcomes the code returns there, so a row, a column or
// a cell changed on either side fails here, as a planted wrong cell does.
func TestTheDestroyModifiersMatrixMatchesTheCode(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(transitionSpec)
	if err != nil {
		t.Fatal(err)
	}
	header := []string{"Modifier"}
	for _, column := range destroyModifierColumns {
		header = append(header, column.header)
	}
	table := specTable(t, strings.Split(string(data), "\n"), destroyModifiersHeading, header...)
	observed := destroyModifierOutcomes(t)
	for _, mismatch := range matrixMismatches(table, observed) {
		t.Error(mismatch)
	}
	planted := slices.Clone(table)
	planted[0] = slices.Clone(planted[0])
	planted[0][1] = "refuses `engine.input-invalid`"
	if planted[0][1] == table[0][1] {
		planted[0][1] = "admits"
	}
	if len(matrixMismatches(planted, observed)) == 0 {
		t.Errorf("a planted wrong cell %q under %s passes", planted[0][1], table[0][0])
	}
}

// TestAModifierBesideAStageDecidesAsTheStage holds the combinations the matrix
// rows leave out, over every durable state the state machine covers and at
// the floor the current operation froze, an earlier and a later one: --clusters
// without --from-stage and abandon= or powered-off= with it refuse engine.input-invalid before the
// state is read; --keep-going decides as the stage alone; erase= and
// --unregistered refuse what the stage alone refuses, refuse
// authorize.unneeded where it removes nothing, and otherwise admit a token
// naming the
// Machine of a step the staged destroy removes.
func TestAModifierBesideAStageDecidesAsTheStage(t *testing.T) {
	t.Parallel()
	for row, known := range stateMachineRows() {
		for name, test := range known.cases {
			arrangement := arrangedCase{row + ", " + name, test.arrange}
			for _, floor := range []string{"", string(reconciliation.StageSubstrates), string(reconciliation.StageAddOns)} {
				h, held := arranged(t, arrangement)
				if floor == "" {
					floor = string(heldFloor(t, h).stage)
				}
				stage := DestroyRequest{Command: Command{Floor: floor}}
				alone, outcome := previewed(h, stage)
				machine := removedMachine(h, stage)
				expect := func(kind string, request DestroyRequest, want string) {
					if _, got := previewed(h, request); got != want {
						t.Errorf("%s at the %s floor: %s beside --stage %s, want %s", arrangement.name, floor, kind, got, want)
					}
				}
				expect("--clusters without it", DestroyRequest{Command: Command{FloorClusters: []string{"a"}}}, "refuses `"+engineInputInvalid.Code+"`")
				expect("abandon=", DestroyRequest{Command: Command{Floor: floor, Relaxations: map[string]string{machine: Abandon}}}, "refuses `"+engineInputInvalid.Code+"`")
				expect("powered-off=", DestroyRequest{Command: Command{Floor: floor, PoweredOff: []string{machine}}}, "refuses `"+engineInputInvalid.Code+"`")
				expect("--object with it", DestroyRequest{Command: Command{Floor: floor, Objects: []string{"ArtifactServer/charlie"}}}, "refuses `"+engineInputInvalid.Code+"`")
				expect("abandon= with --object", DestroyRequest{Command: Command{Objects: []string{"ArtifactServer/charlie"}, Relaxations: map[string]string{machine: Abandon}}}, "refuses `"+engineInputInvalid.Code+"`")
				expect("--keep-going", DestroyRequest{Command: Command{Floor: floor, KeepGoing: true}}, outcome)
				if !held {
					continue
				}
				token := outcome
				if alone != nil && (alone.Settled || len(alone.Steps) == 0) {
					token = "refuses `" + authorizeUnneeded.Code + "`"
				}
				expect("erase=", DestroyRequest{Command: Command{Floor: floor, Relaxations: map[string]string{machine: EraseRetain}}}, token)
				expect("--unregistered", DestroyRequest{Command: Command{Floor: floor, Unregistered: []string{machine}}}, token)
			}
		}
	}
}
