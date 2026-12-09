package main

import (
	"testing"

	"github.com/crmarques/bootwright/internal/addons/instance"
	"github.com/crmarques/bootwright/internal/containercluster/networking"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
)

// B1862, B1861, B1880: the composed operation store admits exactly the kept-host
// contracts the Ceph capabilities and the libvirt, KubeVirt and vSphere root disk resets record
// beside a staged destroy's plan, each only beside a plan that needs it.
func TestTheOperationStoreAdmitsTheKeptHostContracts(t *testing.T) {
	store := operationStoreFactory(systemClock{}, lifecycle.Executable{}, nil)(nil, nil)
	for implementation, need := range map[string]operationstore.KeptNeed{
		ceph.KeptImplementation:                operationstore.KeepsHosts,
		ceph.KeptHostImplementation:            operationstore.KeepsHosts,
		libvirt.RootResetImplementation:        operationstore.BlanksRoots,
		kubevirt.RootResetImplementation:       operationstore.BlanksRoots,
		instance.OnlineRemovalImplementation:   operationstore.KeepsHosts,
		networking.OnlineRemovalImplementation: operationstore.KeepsHosts,
		vsphere.RootResetImplementation:        operationstore.BlanksRoots,
	} {
		if admitted := store.AdmitsKeptContract(implementation); admitted != need {
			t.Fatalf("the operation store admits the kept-host contract %s by need %d, want %d", implementation, admitted, need)
		}
	}
	for _, implementation := range []string{ceph.Implementation, libvirt.MachineImplementation, kubevirt.MachineImplementation, vsphere.Implementation} {
		if store.AdmitsKeptContract(implementation) != 0 {
			t.Fatalf("the operation store admits the block contract %s as a kept-host one", implementation)
		}
	}
}

type boundKeptContract struct {
	lifecycle.Capability
	contract capability.Contract
}

func (c boundKeptContract) Contract() capability.Contract { return c.contract }

func TestTheOperationStoreAdmitsTheContractsFromItsBindings(t *testing.T) {
	resolver := capabilityResolver{{
		kind: "Machine", implementation: "synthetic-machine",
		capability: boundKeptContract{contract: capability.Contract{
			KeptHosts: capability.Identity{Implementation: "synthetic-kept-hosts"},
			RootReset: capability.Identity{Implementation: "synthetic-root-reset"},
		}},
	}}
	store := operationStoreFactory(systemClock{}, lifecycle.Executable{}, resolver)(nil, nil)
	if got := store.AdmitsKeptContract("synthetic-kept-hosts"); got != operationstore.KeepsHosts {
		t.Fatalf("the bound kept-host contract admits need %d", got)
	}
	if got := store.AdmitsKeptContract("synthetic-root-reset"); got != operationstore.BlanksRoots {
		t.Fatalf("the bound root-reset contract admits need %d", got)
	}
	if got := store.AdmitsKeptContract(ceph.KeptImplementation); got != 0 {
		t.Fatalf("the store admits an unbound Ceph contract for need %d", got)
	}
}
