package lifecycle

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// linkedMachine declares a role and links its Machine block by the relation
// its test names, or by none.
type linkedMachine struct {
	machineCapability
	role     capability.Role
	relation HostRelation
}

func (m linkedMachine) Contract() capability.Contract { return capability.Contract{Role: m.role} }

func (m linkedMachine) Facts(block reconciliation.Block) (Facts, error) {
	if m.relation == "" {
		return Facts{OnKept: RefusedWhileKept(NoKeptRemoval)}, nil
	}
	return Facts{OnKept: RefusedWhileKept(NoKeptRemoval)}.Of(m.relation, block.Object), nil
}

// A block whose own link disagrees with its binding's role refuses before
// the power targets are read, naming the block, so a realizing arm that
// links its Machine otherwise is never left unproved; an agreeing link and
// a double that declares no role pass.
func TestAPowerTargetWhoseLinkDisagreesWithItsRoleRefuses(t *testing.T) {
	t.Parallel()
	block := reachBlock("machine-node-a", "Machine", "node-machine-v1", "node-a", reconciliation.StageMachines, nil)
	plan := reconciliation.Plan{Verb: reconciliation.Apply, Blocks: []reconciliation.Block{block}}
	for name, test := range map[string]struct {
		role     capability.Role
		relation HostRelation
		refuses  bool
	}{
		"a realizing arm linking prepares":   {capability.RealizesMachine, Prepares, true},
		"a realizing arm linking nothing":    {capability.RealizesMachine, "", true},
		"a claim linking realizes":           {capability.ClaimsMachine, Realizes, true},
		"a service linking a Machine":        {capability.Service, Prepares, true},
		"a preparation linking nothing":      {capability.PreparesHost, "", true},
		"a realizing arm linking realizes":   {capability.RealizesMachine, Realizes, false},
		"a double declaring no role":         {"", Realizes, false},
		"a cluster binding linking no block": {capability.Cluster, "", false},
	} {
		service := NewForTest(TestConfig{Capabilities: keptResolver{{Kind: "Machine", Implementation: "node-machine-v1"}: linkedMachine{machineCapability{&testCapability{}}, test.role, test.relation}}})
		_, err := service.powerTargets(operationPlan{verb: reconciliation.Apply, plan: plan})
		reported := diagnostics.Of(err)
		if refused := len(reported) == 1 && reported[0].Code == engineWiringMissing.Code && strings.Contains(reported[0].Message, "block machine-node-a"); refused != test.refuses || !test.refuses && err != nil {
			t.Errorf("%s: power targets returned %v", name, reported)
		}
	}
}
