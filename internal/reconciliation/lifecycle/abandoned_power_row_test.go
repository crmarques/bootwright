package lifecycle

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type retiringOnNode struct{ *testCapability }

func (c retiringOnNode) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(c, block)
}

func (c retiringOnNode) onlineRetirementHosts(block reconciliation.Block) ([]string, error) {
	if block.ID == "retire" {
		return []string{"node-a"}, nil
	}
	return nil, nil
}

// OD55: a Machine a destroy abandons through any step keeps no on row in any
// other step's frozen column, so the power session never boots it; its off
// rows stay, so a step that needs it off still reads it fresh.
func TestAMachineAbandonedThroughAnotherStepKeepsNoOnRow(t *testing.T) {
	t.Parallel()
	retire, enrollment := definition("retire"), definition("enrollment")
	enrollment.Object = "node-a"
	service := NewForTest(TestConfig{Capabilities: testResolver{capability: retiringOnNode{testCapability: &testCapability{}}}})
	for _, abandoned := range []bool{false, true} {
		enrollment.Relaxation = ""
		if abandoned {
			enrollment.Relaxation = Abandon
		}
		plan, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{retire, enrollment})
		if err != nil {
			t.Fatal(err)
		}
		on := slices.Contains(service.computePhases(plan).power["retire"], reconciliation.HostNeed{Machine: "node-a", Power: reconciliation.PowerOn})
		if on == abandoned {
			t.Fatalf("with node-a abandoned %v, the retirement's column holds its on row: %v", abandoned, on)
		}
	}
	held := map[string][]string{"node-a": {Abandon}}
	if leavesPower(reconciliation.Block{}, reconciliation.HostNeed{Machine: "node-a", Power: reconciliation.PowerOff}, held) {
		t.Fatal("an abandoned Machine's off row in another step was dropped")
	}
}
