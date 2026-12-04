package ceph

import (
	"context"
	"encoding/json"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	keptWithCluster = "it makes no call of its own: it needs its cluster step done, which refuses this teardown first, so it never ran and the cluster's teardown leaves nothing of it"
)

func keptWith(ctx context.Context, e lifecycle.Execution) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(KeptTeardown{Hosts: []KeptTeardownHost{}, Request: e.Block.RequestDigest, Version: KeptTeardownVersion})
	if err != nil {
		return nil, cephRequestInvalid.Fail("the Ceph kept-host teardown evidence cannot be encoded", "")
	}
	return data, nil
}

func destroyKeptWith(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	evidence, err := keptWith(ctx, e)
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}, nil
}

func observeKeptWith(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	evidence, err := keptWith(ctx, e)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: evidence}, nil
}

func (c SMBCapability) KeptHostsRefusal(block reconciliation.Block, records lifecycle.RemovalRecords, fate lifecycle.HostFate) lifecycle.KeptHostAnswer {
	return c.removal().KeptHostsRefusal(block, records, fate)
}

func (c SMBCapability) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().KeptHostsRemoval(ctx, block)
}

func (c ConsumerCapability) KeptHostsRefusal(block reconciliation.Block, records lifecycle.RemovalRecords, fate lifecycle.HostFate) lifecycle.KeptHostAnswer {
	return c.removal().KeptHostsRefusal(block, records, fate)
}

func (c ConsumerCapability) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().KeptHostsRemoval(ctx, block)
}

func (c ReplicationCapability) KeptHostsRefusal(block reconciliation.Block, records lifecycle.RemovalRecords, fate lifecycle.HostFate) lifecycle.KeptHostAnswer {
	return c.removal().KeptHostsRefusal(block, records, fate)
}

func (c ReplicationCapability) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().KeptHostsRemoval(ctx, block)
}

func (c SignOnCapability) KeptHostsRefusal(block reconciliation.Block, records lifecycle.RemovalRecords, fate lifecycle.HostFate) lifecycle.KeptHostAnswer {
	return c.removal().KeptHostsRefusal(block, records, fate)
}

func (c SignOnCapability) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().KeptHostsRemoval(ctx, block)
}
