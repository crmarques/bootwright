package reconciliation

import (
	"slices"
	"strings"
	"testing"
)

func TestNewPlanRefusesAKeyNoConstructorMade(t *testing.T) {
	for name, edit := range map[string]func(*BlockDefinition){
		"a free exclusive string":     func(d *BlockDefinition) { d.Exclusive = []string{"container-cluster-install"} },
		"a class with no subject":     func(d *BlockDefinition) { d.Exclusive = []string{"path:"} },
		"a free throttle string":      func(d *BlockDefinition) { d.Throttle = "cluster/example" },
		"a throttle without capacity": func(d *BlockDefinition) { d.Throttle = "path:/srv/tree" },
	} {
		t.Run(name, func(t *testing.T) {
			block := definition("alpha")
			edit(&block)
			if _, err := NewPlan(Apply, []BlockDefinition{block}); err == nil {
				t.Fatal("a key no claim constructor made was frozen")
			}
		})
	}
	block := definition("alpha")
	block.Exclusive, block.Throttle = []string{CephManagerKey("example"), CephOrchestratorKey("example")}, CephOrchestratorKey("example")
	if _, err := NewPlan(Apply, []BlockDefinition{block}); err != nil {
		t.Fatalf("constructor-made keys refused: %v", err)
	}
}

func TestNoInstallClassExists(t *testing.T) {
	for _, class := range ClaimCatalog() {
		if strings.Contains(class.Name, "install") {
			t.Errorf("claim class %s serializes installs rather than a resource", class.Name)
		}
	}
}

func TestEveryClaimClassStatesItsResourceAndRemoval(t *testing.T) {
	catalog := ClaimCatalog()
	if !slices.IsSortedFunc(catalog, func(a, b ClaimClass) int { return strings.Compare(a.Name, b.Name) }) {
		t.Fatal("the claim catalog is not in name order")
	}
	for _, class := range catalog {
		if class.Resource == "" || class.Constructor == "" || len(class.Writers) == 0 || class.Scope == "" ||
			class.Removal != RemovalKept && class.Removal != RemovalDropped || class.Lifetime == "" || class.Capacity < 0 {
			t.Errorf("claim class %s leaves a column unstated: %+v", class.Name, class)
		}
		if got, ok := ClaimClassOf(class.Key("subject")); !ok || got.Name != class.Name {
			t.Errorf("a %s key reads as class %q", class.Name, got.Name)
		}
	}
}

func withClass(class ClaimClass) func() {
	saved := claimCatalog
	claimCatalog = append(slices.Clone(saved), class)
	return func() { claimCatalog = saved }
}

func TestARemovalKeepsOnlyTheClassesItsRemovalColumnKeeps(t *testing.T) {
	defer withClass(ClaimClass{Name: "zz-dropped", Removal: RemovalDropped, Lifetime: LifetimeBlock, separator: ":"})()
	apply := definition("alpha")
	apply.Exclusive = []string{"path:/srv/tree", "zz-dropped:one"}
	ceph := definition("bravo")
	ceph.Exclusive, ceph.Throttle = []string{CephManagerKey("example"), CephOrchestratorKey("example")}, CephOrchestratorKey("example")
	plan, err := NewPlan(Apply, []BlockDefinition{apply, ceph})
	if err != nil {
		t.Fatal(err)
	}
	removal, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	if alpha, _ := removal.Block("alpha"); !slices.Equal(alpha.Exclusive, []string{"path:/srv/tree"}) {
		t.Fatalf("a removal holds %v, want only the kept class", alpha.Exclusive)
	}
	if bravo, _ := removal.Block("bravo"); !slices.Equal(bravo.Exclusive, ceph.Exclusive) || bravo.Throttle != ceph.Throttle {
		t.Fatalf("a Ceph removal holds %v under %q, want its orchestrator claim and throttle", bravo.Exclusive, bravo.Throttle)
	}
}

func TestThrottleCapacityIsPerClass(t *testing.T) {
	defer withClass(ClaimClass{Name: "zz-narrow", Capacity: 2, Removal: RemovalKept, Lifetime: LifetimeBlock, separator: ":"})()
	if got := ThrottleCapacity(CephOrchestratorKey("example")); got != 8 {
		t.Fatalf("the orchestrator class admits %d, want 8", got)
	}
	if got := ThrottleCapacity("path:/srv/tree"); got != 0 {
		t.Fatalf("a class with no capacity admits %d as a throttle", got)
	}
	var definitions []BlockDefinition
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india", "juliet"} {
		narrow, wide := definition(name+"-narrow"), definition(name+"-wide")
		narrow.Throttle, wide.Throttle = "zz-narrow:x", CephOrchestratorKey("example")
		definitions = append(definitions, narrow, wide)
	}
	plan, err := NewPlan(Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	if got := ScheduleOf(plan, ThrottleCapacity).Widest; got != 2+8 {
		t.Fatalf("one wave admits %d, want each class's capacity, 2 and 8", got)
	}
}
