package reconciliation

import (
	"bytes"
	"encoding/json"
	"testing"
)

func proofWindowPlan(change func(proof, install, other *BlockDefinition)) ([]BlockDefinition, error) {
	proof, install, other := definition("preflight"), definition("install", "preflight"), definition("other")
	install.Exclusive = []string{"bmc-media:shared"}
	proof.ProofWindow = &ProofWindow{Dependent: "install", LifetimeSeconds: 3600}
	if change != nil {
		change(&proof, &install, &other)
	}
	definitions := []BlockDefinition{proof, install, other}
	_, err := NewPlan(Apply, definitions)
	return definitions, err
}

func TestAProofWindowMustNameADirectDependentHoldingTheSpan(t *testing.T) {
	if _, err := proofWindowPlan(nil); err != nil {
		t.Fatalf("a window naming its direct dependent was refused: %v", err)
	}
	for name, change := range map[string]func(proof, install, other *BlockDefinition){
		"absent dependent":       func(proof, _, _ *BlockDefinition) { proof.ProofWindow.Dependent = "missing" },
		"not a direct dependent": func(proof, _, _ *BlockDefinition) { proof.ProofWindow.Dependent = "other" },
		"a dependent with no claim": func(_, install, _ *BlockDefinition) {
			install.Exclusive = nil
		},
		"a second dependent":      func(_, _, other *BlockDefinition) { other.Dependencies = []string{"preflight"} },
		"no lifetime":             func(proof, _, _ *BlockDefinition) { proof.ProofWindow.LifetimeSeconds = 0 },
		"over the lifetime bound": func(proof, _, _ *BlockDefinition) { proof.ProofWindow.LifetimeSeconds = MaxProofLifetimeSeconds + 1 },
		"a windowed dependent": func(_, install, other *BlockDefinition) {
			other.Exclusive = []string{"bmc-media:other"}
			install.ProofWindow = &ProofWindow{Dependent: "other", LifetimeSeconds: 60}
			other.Dependencies = []string{"install"}
		},
	} {
		if _, err := proofWindowPlan(change); err == nil {
			t.Errorf("%s: the plan admitted the window", name)
		}
	}
}

func TestOnlyAReadOnlyBlockDeclaresAProofWindow(t *testing.T) {
	if _, err := proofWindowPlan(func(proof, _, _ *BlockDefinition) { proof.Consumes = []string{AuthorizationDataLoss} }); err == nil {
		t.Fatal("a block that consumes an authorization declared a proof window")
	}
	_, destroy := NewPlan(Destroy, []BlockDefinition{func() BlockDefinition {
		value := definition("preflight")
		value.ProofWindow = &ProofWindow{Dependent: "install", LifetimeSeconds: 60}
		return value
	}()})
	if destroy == nil {
		t.Fatal("a removal plan declared a proof window")
	}
}

func TestAProofWindowConsumerResolvesToItsOneBlock(t *testing.T) {
	proof, install := definition("preflight"), definition("install", "preflight")
	install.Kind, install.Object, install.Family, install.Exclusive = "OpenShiftCluster", "east", "cluster-install", []string{"bmc-media:shared"}
	proof.ProofWindow = &ProofWindow{Consumer: ObjectRef{Kind: "OpenShiftCluster", Object: "east", Family: "cluster-install"}, LifetimeSeconds: 3600}
	plan, err := NewPlan(Apply, []BlockDefinition{proof, install})
	if err != nil {
		t.Fatal(err)
	}
	frozen, _ := plan.Block("preflight")
	if frozen.ProofWindow == nil || frozen.ProofWindow.Dependent != "install" || frozen.ProofWindow.Consumer != (ObjectRef{}) {
		t.Fatalf("frozen window = %+v", frozen.ProofWindow)
	}
	encoded, err := json.Marshal(frozen.BlockDefinition)
	if err != nil || !bytes.Contains(encoded, []byte(`"proofWindow":{"dependent":"install","lifetimeSeconds":3600}`)) {
		t.Fatalf("frozen block = %s (%v)", encoded, err)
	}
	proof.ProofWindow.Consumer.Object = "west"
	if _, err := NewPlan(Apply, []BlockDefinition{proof, install}); err == nil {
		t.Fatal("a window naming no block of the plan was admitted")
	}
}

func TestAPlanWithoutAProofWindowEncodesNoWindowAndAChangedWindowIsAContentChange(t *testing.T) {
	definitions, err := proofWindowPlan(nil)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := NewPlan(Apply, []BlockDefinition{definition("other")})
	if err != nil {
		t.Fatal(err)
	}
	if encoded, _ := json.Marshal(plain); bytes.Contains(encoded, []byte("proofWindow")) {
		t.Fatalf("a plan without a window encodes one: %s", encoded)
	}
	frozen, _ := NewPlan(Apply, definitions)
	definitions[0].ProofWindow = &ProofWindow{Dependent: "install", LifetimeSeconds: 1800}
	fresh, err := NewPlan(Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range Compare(frozen, fresh) {
		if change.Block == "preflight" && (change.Change != Changed || len(change.Edges) != 0) {
			t.Fatalf("a changed window compares as %+v", change)
		}
	}
	first, _ := frozen.Digest()
	second, _ := fresh.Digest()
	if first == second {
		t.Fatal("the plan digest does not cover the proof window")
	}
}

func TestInvertingOrNarrowingDropsAWindowItsDependentDoesNotKeep(t *testing.T) {
	definitions, err := proofWindowPlan(nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := NewPlan(Apply, definitions)
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	if block, _ := inverse.Block("preflight"); block.ProofWindow != nil {
		t.Fatal("the removal kept an apply's proof window")
	}
	narrowed, err := plan.Retain([]string{"preflight", "other"})
	if err != nil {
		t.Fatal(err)
	}
	if block, _ := narrowed.Block("preflight"); block.ProofWindow != nil {
		t.Fatal("a narrowing kept a window whose dependent it dropped")
	}
}
