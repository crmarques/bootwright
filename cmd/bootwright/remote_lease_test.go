//go:build linux && amd64

package main

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// Every capability whose worker can outlive its SSH channel on a Ceph host
// declares the lease that worker holds, so the residue rule reads its
// observation's in-flight cause, and no other binding declares one.
func TestACapabilityDeclaringRemoteLeasesReportsInFlight(t *testing.T) {
	t.Parallel()
	leased := []string{ceph.Implementation, ceph.HostImplementation, ceph.ConsumerImplementation, ceph.SMBImplementation, ceph.ReplicationImplementation, ceph.SignOnImplementation}
	runner := &contractRunner{}
	seen := map[string]bool{}
	for _, bound := range buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}) {
		holder, declares := bound.capability.(lifecycle.RemoteLeaseHolder)
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: bound.kind, Implementation: bound.implementation}}
		switch {
		case slices.Contains(leased, bound.implementation) && (!declares || !holder.RemoteLeases(block)):
			t.Errorf("%s %s starts remote Ceph workers and declares no lease", bound.kind, bound.implementation)
		case !slices.Contains(leased, bound.implementation) && declares:
			t.Errorf("%s %s declares a remote lease no worker of it holds", bound.kind, bound.implementation)
		}
		seen[bound.implementation] = true
	}
	for _, implementation := range leased {
		if !seen[implementation] {
			t.Errorf("%s is not bound", implementation)
		}
	}
}
