package ceph

import (
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A physical cluster that erases one root beside roots the API keeps never retires with its hosts, so a destroy that is not
// retiring it refuses ceph.hosts-survive naming the kept roots that hold its state and the erased ones, with the declarations that
// would let it retire; any other cluster that does not retire keeps the generic B491 refusal.
func TestAMixedRootCephClusterNamesItsRootsWhenItCannotRetire(t *testing.T) {
	t.Parallel()
	const reason = "this cluster's state stays on the roots of node-2, node-3, which the API keeps, while it selects the roots of node-1 for erase, so the cluster cannot retire with its hosts"
	const remedy = "declare spec.hardware.rootDisk.onRemoval on Machine/node-2, Machine/node-3 so every root is erased, or remove it from Machine/node-1 so every root is kept and each host step cleans the cluster's state off it, then apply again and repeat the destroy"
	for _, test := range []struct {
		name           string
		physical, kept []bool
		reason, remedy string
	}{
		{name: "one erased root beside kept roots", physical: []bool{true, true, true}, kept: []bool{false, true, true}, reason: reason, remedy: remedy},
		{name: "every root erased", physical: []bool{true, true, true}, kept: []bool{false, false, false}, reason: survivingReason, remedy: survivingRemedy},
		{name: "every root kept", physical: []bool{true, true, true}, kept: []bool{true, true, true}, reason: survivingReason, remedy: survivingRemedy},
		{name: "virtual hosts", physical: []bool{false, false, false}, kept: []bool{false, false, false}, reason: survivingReason, remedy: survivingRemedy},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := coreRequest()
			for i := range r.Hosts {
				r.Hosts[i].Physical, r.Hosts[i].RetainRoot = test.physical[i], test.kept[i]
			}
			block := executionFor(t, r).Block
			for _, relaxations := range []map[string][]string{nil, {"node-1": {lifecycle.EraseRetain}}} {
				q, err := New(api.CephCluster, nil).Quiescent(context.Background(), lifecycle.Probe{Block: block, Relaxations: relaxations})
				if err != nil || q.State != lifecycle.Unproved || !q.Refused || q.Refusal.Code != cephHostsSurvive.Code || q.Reason != test.reason || q.Remedy != test.remedy {
					t.Fatalf("under %v the cluster that does not retire = %+v (%v), want reason %q and remedy %q", relaxations, q, err, test.reason, test.remedy)
				}
			}
		})
	}
}
