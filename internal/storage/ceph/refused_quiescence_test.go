package ceph

import (
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func physicalClusterBlock(t *testing.T) reconciliation.Block {
	t.Helper()
	catalog, cluster := physicalCatalog()
	r, err := baseRequest(catalog, cluster, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: string(api.CephCluster), Object: "example", Request: data}}
}

// A removal gate offers the deletion exit only for a target nothing answered
// for. Each surviving-host return and the physical-retirement refusal read
// their target and refuse by design, so they carry Refused, and the physical
// one alone asks for the exact repeat after its remedy.
func TestCephQuiescenceReadAndRefusedByDesignIsMarkedRefused(t *testing.T) {
	ctx := context.Background()
	_, consumer := stretchConsumer(t)
	_, smb := retiredSMB(t, requestMap("label", "mon", "count", 2))
	_, replication := stretchReplication(t)
	_, signOn := signOnRun(t, "synthetic")
	host, hostRequest, _ := hostExecution(t, "node-1")
	for i := range hostRequest.Cluster.Hosts {
		hostRequest.Cluster.Hosts[i].RetainRoot = true
	}
	hostRaw, err := hostRequest.canonical()
	if err != nil {
		t.Fatal(err)
	}
	host.Block.Request = hostRaw
	cluster := executionFor(t, coreRequest()).Block
	for name, test := range map[string]struct {
		capability lifecycle.Capability
		probe      lifecycle.Probe
		repeats    bool
	}{
		"the cluster":         {New(api.CephCluster, nil), lifecycle.Probe{Block: cluster}, false},
		"a host":              {NewHost(nil), lifecycle.Probe{Block: host.Block}, false},
		"a consumer":          {NewConsumer(nil), lifecycle.Probe{Block: consumer.Block, ApplyOperation: consumer.ApplyOperation}, false},
		"an SMB share":        {NewSMB(nil), lifecycle.Probe{Block: smb.Block, ApplyOperation: smb.ApplyOperation}, false},
		"a replication":       {NewReplication(nil), lifecycle.Probe{Block: replication.Block, ApplyOperation: replication.ApplyOperation}, false},
		"a sign-on":           {NewSignOn(nil), lifecycle.Probe{Block: signOn.Block, ApplyOperation: signOn.ApplyOperation}, false},
		"physical retirement": {New(api.CephCluster, nil), lifecycle.Probe{Block: physicalClusterBlock(t), RetiredWithHosts: true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			q, err := test.capability.Quiescent(ctx, test.probe)
			if err != nil || q.State != lifecycle.Unproved || q.Remedy == "" || !q.Refused || q.Repeats != test.repeats {
				t.Fatalf("quiescence = %+v (%v), want Refused with Repeats %t", q, err, test.repeats)
			}
		})
	}
}

// A policy record the retirement cannot decode is a failure to read it, never a
// refusal by design.
func TestCephPhysicalRetirementPolicyThatCannotBeReadIsAnErrorNotARefusal(t *testing.T) {
	block := physicalClusterBlock(t)
	probe := lifecycle.Probe{Block: block, RetiredWithHosts: true, ApplyProved: []lifecycle.BlockEvidence{corruptPolicyProof("example")}}
	q, err := New(api.CephCluster, nil).Quiescent(context.Background(), probe)
	if err == nil || q.Refused || q.Repeats {
		t.Fatalf("an unreadable policy record gave %+v (%v), want an error", q, err)
	}
}
