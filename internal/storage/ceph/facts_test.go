package ceph

import (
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
