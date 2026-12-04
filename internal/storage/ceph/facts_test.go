package ceph

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func boundHosts(c lifecycle.Capability, block reconciliation.Block) ([]string, error) {
	facts, err := c.Facts(block)
	return facts.Machines(lifecycle.RunsOn), err
}

func onlineKeptHosts(c lifecycle.Capability, block reconciliation.Block) ([]string, error) {
	facts, err := c.Facts(block)
	return facts.OnlineKept, err
}

func requiresOnlineRemoval(c lifecycle.Capability, block reconciliation.Block) bool {
	facts, _ := c.Facts(block)
	return facts.OnlineRemoval
}

func TestACephStepWhoseRequestDoesNotDecodeKeepsItsBoundOnlineAnswers(t *testing.T) {
	t.Parallel()
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "damaged", Request: []byte("{")}}
	for name, bound := range map[string]lifecycle.Capability{"core": Capability{}, "smb": SMBCapability{}} {
		facts, err := bound.Facts(block)
		if err == nil || !facts.Bound || !facts.OnlineRemoval || !facts.KeptOnline || len(facts.Hosts) != 0 {
			t.Fatalf("%s: a damaged block answered %+v (%v), want the decode error with a bound online removal kept online", name, facts, err)
		}
	}
}
