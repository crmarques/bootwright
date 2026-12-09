package reconciliation

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

func deltaPlan(t *testing.T, definitions ...BlockDefinition) Plan {
	t.Helper()
	built, err := NewPlan(Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func deltaOf(frozen, fresh []BlockDefinition, t *testing.T) Delta {
	t.Helper()
	return Compare(deltaPlan(t, frozen...), deltaPlan(t, fresh...))
}

func changeOf(delta Delta, block string) Change {
	for _, entry := range delta {
		if entry.Block == block {
			return entry.Change
		}
	}
	return ""
}

func TestCompareClassifiesEveryBlock(t *testing.T) {
	edit := func(change func(*BlockDefinition)) BlockDefinition {
		d := definition("a")
		d.Groups = slices.Clone(d.Groups)
		change(&d)
		return d
	}
	for _, test := range []struct {
		name   string
		fresh  BlockDefinition
		expect Change
	}{
		{"identical", definition("a"), Same},
		{"a description", edit(func(d *BlockDefinition) { d.Description = "serve it differently" }), Same},
		{"impacts", edit(func(d *BlockDefinition) { d.Impacts = []string{"serve-a"} }), Same},
		{"a group description", edit(func(d *BlockDefinition) { d.Groups[0].Description = "fetch the image" }), Same},
		{"a request", edit(func(d *BlockDefinition) { d.Request = json.RawMessage(`{"name":"a","x":1}`) }), Changed},
		{"dependencies", edit(func(d *BlockDefinition) { d.Dependencies = []string{"b"} }), Changed},
		{"a stage", edit(func(d *BlockDefinition) { d.Stage = StageClusters }), Changed},
		{"consumes", edit(func(d *BlockDefinition) { d.Consumes = []string{AuthorizationDataLoss} }), Changed},
		{"a group machine", edit(func(d *BlockDefinition) { d.Groups[0].Machines = []string{"elsewhere"} }), Changed},
	} {
		t.Run(test.name, func(t *testing.T) {
			frozen := []BlockDefinition{definition("a"), definition("b")}
			fresh := []BlockDefinition{test.fresh, definition("b")}
			delta := deltaOf(frozen, fresh, t)
			if got := changeOf(delta, "a"); got != test.expect {
				t.Fatalf("change of a = %q, want %q (%+v)", got, test.expect, delta)
			}
			if got := changeOf(delta, "b"); got != Same {
				t.Fatalf("change of b = %q, want %q", got, Same)
			}
		})
	}
	t.Run("added and removed", func(t *testing.T) {
		delta := deltaOf([]BlockDefinition{definition("a"), definition("gone")}, []BlockDefinition{definition("a"), definition("new")}, t)
		want := map[string]Change{"a": Same, "gone": Removed, "new": Added}
		for block, change := range want {
			if got := changeOf(delta, block); got != change {
				t.Fatalf("change of %s = %q, want %q", block, got, change)
			}
		}
		if delta.Count(Added) != 1 || delta.Count(Removed) != 1 || delta.Count(Same) != 1 || delta.Count(Changed) != 0 {
			t.Fatalf("counts over %+v are wrong", delta)
		}
	})
	t.Run("kind and object follow the side that holds the block", func(t *testing.T) {
		gone, fresh := definition("gone"), definition("new")
		gone.Object, fresh.Object = "gone-object", "new-object"
		delta := deltaOf([]BlockDefinition{gone}, []BlockDefinition{fresh}, t)
		want := Delta{
			{Block: "gone", Kind: "ArtifactServer", Object: "gone-object", Change: Removed},
			{Block: "new", Kind: "ArtifactServer", Object: "new-object", Change: Added},
		}
		if !reflect.DeepEqual(delta, want) {
			t.Fatalf("delta = %+v, want %+v", delta, want)
		}
	})
	t.Run("unmarshalable effects read changed", func(t *testing.T) {
		broken := deltaPlan(t, definition("a"))
		broken.Blocks[0].Request = json.RawMessage(`{`)
		delta := Compare(broken, broken)
		if got := changeOf(delta, "a"); got != Changed {
			t.Fatalf("change of a = %q, want %q", got, Changed)
		}
	})
}

func TestCompareKeepsFrozenOrderThenFreshOrder(t *testing.T) {
	frozen := []BlockDefinition{definition("a"), definition("b", "a"), definition("c", "b"), definition("d", "c")}
	fresh := []BlockDefinition{definition("a"), definition("x", "a"), definition("c"), definition("y", "x"), definition("d", "c")}
	delta := deltaOf(frozen, fresh, t)
	var got []string
	for _, entry := range delta {
		got = append(got, entry.Block+"="+string(entry.Change))
	}
	want := []string{"a=same", "b=removed", "c=changed", "d=same", "x=added", "y=added"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("delta order = %v, want %v", got, want)
	}
	first, differs := delta.First()
	if !differs || first.Block != "b" {
		t.Fatalf("first = %+v, %t, want b", first, differs)
	}
}

func oldEffectsOf(block Block) []byte {
	block.Description, block.Impacts = "", nil
	groups := make([]Group, 0, len(block.Groups))
	for _, group := range block.Groups {
		group.Description = ""
		groups = append(groups, group)
	}
	block.Groups = groups
	encoded, err := json.Marshal(block)
	if err != nil {
		return nil
	}
	return encoded
}

func oldDifferingBlock(frozen, fresh Plan) (string, bool) {
	planned := make(map[string][]byte, len(fresh.Blocks))
	for _, block := range fresh.Blocks {
		planned[block.ID] = oldEffectsOf(block)
	}
	for _, block := range frozen.Blocks {
		theirs, found := planned[block.ID]
		ours := oldEffectsOf(block)
		if !found || ours == nil || theirs == nil || !bytes.Equal(ours, theirs) {
			return block.ID, true
		}
		delete(planned, block.ID)
	}
	for _, block := range fresh.Blocks {
		if _, extra := planned[block.ID]; extra {
			return block.ID, true
		}
	}
	return "", false
}

func randomDefinitions(rng *rand.Rand, pool []string) []BlockDefinition {
	var definitions []BlockDefinition
	previous := ""
	for _, id := range pool {
		if rng.Intn(4) == 0 {
			continue
		}
		var dependencies []string
		if previous != "" && rng.Intn(3) != 0 {
			dependencies = []string{previous}
		}
		d := definition(id, dependencies...)
		d.Groups = slices.Clone(d.Groups)
		switch rng.Intn(10) {
		case 0:
			d.Description = "another description"
		case 1:
			d.Impacts = []string{"another-impact"}
		case 2:
			d.Groups[0].Description = "another group description"
		case 3:
			d.Request = json.RawMessage(`{"name":"` + id + `","x":1}`)
		case 4:
			d.Stage = StageClusters
		case 5:
			d.Consumes = []string{AuthorizationDataLoss}
		case 6:
			d.Groups[0].Machines = []string{"elsewhere"}
		}
		definitions = append(definitions, d)
		previous = id
	}
	return definitions
}

func TestFirstAgreesWithTheDifferingBlockItReplaces(t *testing.T) {
	rng := rand.New(rand.NewSource(86))
	pool := []string{"a", "b", "c", "d", "e", "f", "g"}
	differing := 0
	for i := 0; i < 200; i++ {
		definitions := randomDefinitions(rng, pool)
		frozen := deltaPlan(t, definitions...)
		fresh := deltaPlan(t, randomDefinitions(rng, pool)...)
		if i%3 == 0 {
			reworded := slices.Clone(definitions)
			for j := range reworded {
				reworded[j].Description = "reworded"
				reworded[j].Impacts = nil
			}
			fresh = deltaPlan(t, reworded...)
		}
		wantBlock, wantDiffers := oldDifferingBlock(frozen, fresh)
		got, gotDiffers := Compare(frozen, fresh).First()
		if gotDiffers != wantDiffers || got.Block != wantBlock {
			t.Fatalf("pair %d: first = %q, %t, want %q, %t", i, got.Block, gotDiffers, wantBlock, wantDiffers)
		}
		if wantDiffers {
			differing++
		}
	}
	if differing == 0 || differing == 200 {
		t.Fatalf("%d of 200 pairs differ, so the comparison is not exercised both ways", differing)
	}
}

func TestObjectsFoldsBlocksByObject(t *testing.T) {
	delta := Delta{
		{Block: "same-1", Kind: "K", Object: "same", Change: Same},
		{Block: "add-1", Kind: "K", Object: "add", Change: Added},
		{Block: "gone-1", Kind: "K", Object: "gone", Change: Removed},
		{Block: "mix-1", Kind: "K", Object: "mix", Change: Same},
		{Block: "same-2", Kind: "K", Object: "same", Change: Same},
		{Block: "add-2", Kind: "K", Object: "add", Change: Added},
		{Block: "gone-2", Kind: "K", Object: "gone", Change: Removed},
		{Block: "mix-2", Kind: "K", Object: "mix", Change: Added},
		{Block: "other-kind", Kind: "L", Object: "same", Change: Removed},
		{Block: "mix-3", Kind: "K", Object: "mix", Change: Same},
	}
	want := []ObjectChange{
		{Kind: "K", Object: "same", Change: Same, Blocks: []string{"same-1", "same-2"}},
		{Kind: "K", Object: "add", Change: Added, Blocks: []string{"add-1", "add-2"}},
		{Kind: "K", Object: "gone", Change: Removed, Blocks: []string{"gone-1", "gone-2"}},
		{Kind: "K", Object: "mix", Change: Changed, Blocks: []string{"mix-1", "mix-2", "mix-3"}},
		{Kind: "L", Object: "same", Change: Removed, Blocks: []string{"other-kind"}},
	}
	got := delta.Objects()
	if len(got) != len(want) {
		t.Fatalf("objects = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Kind != want[i].Kind || got[i].Object != want[i].Object || got[i].Change != want[i].Change || !slices.Equal(got[i].Blocks, want[i].Blocks) {
			t.Fatalf("object %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if len(Delta(nil).Objects()) != 0 {
		t.Fatal("an empty delta must fold to no objects")
	}
}

// A removal's continuation reads its inverse's words as presentation and what
// its effect leaves with as part of the effect.
func TestCompareReadsAnInversesWordsAsSameAndItsLeavesWithAsChanged(t *testing.T) {
	removal := func(inverse *Inverse, impacts ...string) Plan {
		alpha, bravo := definition("alpha"), definition("bravo", "alpha")
		alpha.Impacts, alpha.Inverse = append([]string{}, impacts...), inverse
		built, err := NewPlan(Destroy, []BlockDefinition{alpha, bravo})
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	kept := func(object string) []LocatedEffect {
		return []LocatedEffect{RetainedEffect(EffectData, LocationController, object, RetainedOutlivesContext)}
	}
	frozen := removal(&Inverse{Effects: kept("the unit of alpha"), LeavesWith: []string{"bravo"}})
	for name, tc := range map[string]struct {
		fresh Plan
		want  Change
	}{
		"other retained words":      {removal(&Inverse{Effects: kept("the alpha unit"), LeavesWith: []string{"bravo"}}), Same},
		"no retained words":         {removal(&Inverse{LeavesWith: []string{"bravo"}}), Same},
		"leaves with nothing":       {removal(&Inverse{Effects: kept("the unit of alpha")}), Changed},
		"no inverse and no leaving": {removal(nil, "remove-unit alpha"), Changed},
	} {
		if got := changeOf(Compare(frozen, tc.fresh), "alpha"); got != tc.want {
			t.Errorf("%s reads %s, want %s", name, got, tc.want)
		}
	}
	effect := removal(&Inverse{LeavesWith: []string{"bravo"}}, "remove-unit alpha")
	if got := changeOf(Compare(effect, removal(&Inverse{LeavesWith: []string{"bravo"}, KeptHosts: []string{"node-1"}}, "remove-unit alpha")), "alpha"); got != Changed {
		t.Errorf("the same effect complete on kept hosts reads %s", got)
	}
	declared := removal(&Inverse{Effects: kept("the unit of alpha"), Basis: BasisDeclared})
	if got := changeOf(Compare(declared, removal(&Inverse{Effects: kept("the alpha unit"), Basis: BasisDeclared})), "alpha"); got != Same {
		t.Errorf("other retained words of a declared step read %s", got)
	}
	if got := changeOf(Compare(declared, removal(&Inverse{Effects: kept("the unit of alpha")})), "alpha"); got != Changed {
		t.Errorf("a step no longer settled by declaration reads %s", got)
	}
}

func TestCompareIncludesTheKeptRootsABlockBlanks(t *testing.T) {
	removal := func(machine string) Plan {
		step := definition("alpha")
		step.Impacts = []string{"blank one kept root"}
		step.Consumes = []string{AuthorizationDataLoss}
		step.Inverse = &Inverse{KeptHosts: []string{"one", "two"}, Blanks: []string{machine}, Effects: []LocatedEffect{BlankedRoot(machine)}}
		plan, err := NewPlan(Destroy, []BlockDefinition{step})
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	if got := changeOf(Compare(removal("one"), removal("two")), "alpha"); got != Changed {
		t.Fatalf("a different root reset reads %s", got)
	}
}

func TestCompareReadsARelaxedPartAsChanged(t *testing.T) {
	removal := func(relaxed ...RelaxedLocus) Plan {
		step := definition("alpha")
		step.Inverse = &Inverse{LeavesWith: []string{"bravo"}, Relaxed: relaxed}
		plan, err := NewPlan(Destroy, []BlockDefinition{step, definition("bravo", "alpha")})
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	if got := changeOf(Compare(removal(), removal(RelaxedLocus{Machine: "tie", Method: RelaxAbandon})), "alpha"); got != Changed {
		t.Fatalf("a part relaxed only by the fresh plan reads %s", got)
	}
}

// WP7.2: Compare tells a request change from an edge change: a moved edge
// alone is Changed without Request, naming the edge it moved, and a moved
// request or Stage is a request change.
func TestCompareSeparatesRequestFromEdgeChanges(t *testing.T) {
	edit := func(change func(*BlockDefinition)) BlockDefinition {
		d := definition("a")
		change(&d)
		return d
	}
	for _, test := range []struct {
		name    string
		fresh   BlockDefinition
		request bool
		edges   []EdgeChange
	}{
		{"a dependency", edit(func(d *BlockDefinition) { d.Dependencies = []string{"b"} }), false, []EdgeChange{{Kind: EdgeDependency, Added: []string{"b"}}}},
		{"a prerequisite", edit(func(d *BlockDefinition) { d.Prerequisites = []string{"elsewhere"} }), false, []EdgeChange{{Kind: EdgePrerequisite, Added: []string{"elsewhere"}}}},
		{"an exclusive key", edit(func(d *BlockDefinition) { d.Exclusive = []string{"path:/x"} }), false, []EdgeChange{{Kind: EdgeExclusive, Added: []string{"path:/x"}}}},
		{"a throttle", edit(func(d *BlockDefinition) { d.Throttle = "ceph-orchestrator/x" }), false, []EdgeChange{{Kind: EdgeThrottle, Added: []string{"ceph-orchestrator/x"}}}},
		{"a request", edit(func(d *BlockDefinition) { d.Request = json.RawMessage(`{"name":"a","x":1}`) }), true, nil},
		{"a stage", edit(func(d *BlockDefinition) { d.Stage = StageClusters }), true, nil},
		{"a request and a dependency", edit(func(d *BlockDefinition) {
			d.Request, d.Dependencies = json.RawMessage(`{"name":"a","x":1}`), []string{"b"}
		}), true, []EdgeChange{{Kind: EdgeDependency, Added: []string{"b"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			delta := deltaOf([]BlockDefinition{definition("a"), definition("b")}, []BlockDefinition{test.fresh, definition("b")}, t)
			got := delta[0]
			if got.Change != Changed || got.Request != test.request || !reflect.DeepEqual(got.Edges, test.edges) {
				t.Fatalf("the change is %+v", got)
			}
			if delta.EdgeOnly() == test.request || delta.RequestChanged() != test.request {
				t.Fatalf("edge only %t, request changed %t", delta.EdgeOnly(), delta.RequestChanged())
			}
		})
	}
	if same := deltaOf([]BlockDefinition{definition("a")}, []BlockDefinition{definition("a")}, t); same.EdgeOnly() || same.RequestChanged() {
		t.Fatal("an equal plan reads as a change")
	}
	if added := deltaOf([]BlockDefinition{definition("a")}, []BlockDefinition{definition("a"), definition("b")}, t); added.EdgeOnly() || !added.RequestChanged() {
		t.Fatal("an added block reads as an edge change")
	}
}

func TestMergedEdgesAddsOnlyPendingDependenciesAndReportsCycles(t *testing.T) {
	a, b, c := definition("a"), definition("b"), definition("c")
	a.Dependencies = []string{"b"}
	frozen := deltaPlan(t, a, b, c)
	a.Dependencies = []string{"c"}
	b.Dependencies = []string{"a"}
	fresh := deltaPlan(t, a, b, c)
	cyclic, cycle := MergedEdges(frozen, fresh, func(string) bool { return true })
	if !slices.Contains(cycle, "a") || !slices.Contains(cycle, "b") || slices.Contains(cycle, "c") {
		t.Fatalf("cycle = %v, want only the mutually dependent blocks", cycle)
	}
	if block, _ := cyclic.Block("a"); !slices.Equal(block.Dependencies, []string{"b", "c"}) {
		t.Fatalf("merged dependencies = %v, want both frozen and fresh edges", block.Dependencies)
	}
	settled, cycle := MergedEdges(frozen, fresh, func(id string) bool { return id != "b" })
	if len(cycle) != 0 {
		t.Fatalf("settled block acquired a new dependency: %v", cycle)
	}
	if block, _ := settled.Block("b"); len(block.Dependencies) != 0 {
		t.Fatalf("settled dependencies = %v", block.Dependencies)
	}
	if block, _ := frozen.Block("a"); !slices.Equal(block.Dependencies, []string{"b"}) {
		t.Fatalf("changed the frozen plan's dependencies: %v", block.Dependencies)
	}
}
