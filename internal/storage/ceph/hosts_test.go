package ceph

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var (
	_ lifecycle.Hosts = Capability{}
	_ lifecycle.Hosts = ImageCapability{}
	_ lifecycle.Hosts = HostCapability{}
	_ lifecycle.Hosts = PhysicalRetirementCapability{}
	_ lifecycle.Hosts = ConsumerCapability{}
	_ lifecycle.Hosts = ReplicationCapability{}
	_ lifecycle.Hosts = SignOnCapability{}
	_ lifecycle.Hosts = SMBCapability{}
)

func usesOf(use capability.Use, machines ...string) []capability.HostUse {
	uses := []capability.HostUse{}
	for _, machine := range machines {
		uses = append(uses, capability.HostUse{Machine: machine, Use: use})
	}
	return uses
}

func requireHosts(t *testing.T, got []capability.HostUse, err error, want []capability.HostUse) {
	t.Helper()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v (%v), want %v", got, err, want)
	}
}

func TestCephCoreListensOnEveryHostIncludingAProvidedOne(t *testing.T) {
	got, err := New("CephCluster", nil).Hosts(tiebreakerExecution(t, providedStretchRequest(t)).Block)
	requireHosts(t, got, err, usesOf(capability.Listens, "node-1", "node-2", "node-3", "node-4", "tie"))
}

func TestCephImageNamesNoHost(t *testing.T) {
	got, err := NewImage(nil).Hosts(auxiliaryBlock(t, auxiliaryImageRequest(PinnedRepository+":"+PinnedTag, nil)))
	requireHosts(t, got, err, []capability.HostUse{})
}

func TestCephHostPlacesOnItsOwnHostEvenAProvidedOne(t *testing.T) {
	r := providedStretchRequest(t)
	catalog, _ := tiebreakerCatalog(nil)
	packages, err := packageSources(catalog, r, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	r.Packages = packages
	data, err := HostRequest{Version: HostVersion, Host: "tie", Cluster: scopeOf(r), ImagesSeconds: hostImagesBudget, Pulls: []ImagePull{}}.canonical()
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewHost(nil).Hosts(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: data}})
	requireHosts(t, got, err, usesOf(capability.Placed, "tie"))
}

func TestCephPhysicalRetirementBootsEveryMachineItNames(t *testing.T) {
	request := PhysicalRetirementRequest{Version: PhysicalRetirementImplementation, Cluster: "storage", Hosts: []PhysicalRetirementHost{
		{Name: "monitor", Machine: "monitor", RetainRoot: true, Devices: []Device{}, EraseTargets: []PhysicalEraseTarget{}},
		{Name: "tie", Machine: "tie", RetainRoot: true, Devices: []Device{}, EraseTargets: []PhysicalEraseTarget{}},
	}}
	got, err := NewPhysicalRetirement().Hosts(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: mustCanonical(t, request)}})
	requireHosts(t, got, err, usesOf(capability.Boot, "monitor", "tie"))
}

func TestCephConsumerAndReplicationPlaceOnTheProvidedTiebreakerToo(t *testing.T) {
	consumer, e := stretchConsumer(t)
	got, err := NewConsumer(nil).Hosts(e.Block)
	requireHosts(t, got, err, usesOf(capability.Placed, append(append([]string{}, stretchInstalled...), "tie")...))
	if len(consumer.Provided) != 1 {
		t.Fatalf("the consumer froze provided %v", consumer.Provided)
	}
	replication, e := stretchReplication(t)
	got, err = NewReplication(nil).Hosts(e.Block)
	requireHosts(t, got, err, usesOf(capability.Placed, append(append(append([]string{}, stretchInstalled...), "tie"), replication.Secondary.Machines...)...))
}

func TestCephSignOnAndSMBUseTheirRequestMachines(t *testing.T) {
	signOn, e := signOnRun(t, "apply-original")
	got, err := NewSignOn(nil).Hosts(e.Block)
	requireHosts(t, got, err, usesOf(capability.Placed, signOn.Machines...))
	smb := smbShareRequest(t)
	got, err = NewSMB(nil).Hosts(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: mustCanonical(t, smb)}})
	requireHosts(t, got, err, usesOf(capability.Listens, smb.Machines...))
}

func TestOnlyTheClusterBlockCleansItsProvidedTiebreaker(t *testing.T) {
	cluster := tiebreakerExecution(t, providedStretchRequest(t)).Block
	if cleans, err := New("CephCluster", nil).CleansSurvivors(cluster); err != nil || !slices.Equal(cleans, []string{"tie"}) {
		t.Fatalf("the cluster block cleans %v (%v), want the tiebreaker", cleans, err)
	}
	pool := cluster
	pool.Kind = string(api.CephPool)
	if cleans, err := New("CephPool", nil).CleansSurvivors(pool); err != nil || len(cleans) != 0 {
		t.Fatalf("a pool block cleans %v (%v), want none", cleans, err)
	}
}

func TestAnSMBStepListensOnAProvidedTiebreakerItMustLeaveWith(t *testing.T) {
	smb := smbShareRequest(t)
	smb.Machines = append(slices.Clone(smb.Machines), "tie")
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: mustCanonical(t, smb)}}
	got, err := NewSMB(nil).Hosts(block)
	requireHosts(t, got, err, usesOf(capability.Listens, smb.Machines...))
	if leaving, err := NewSMB(nil).HostMachines(block); err != nil || !slices.Contains(leaving, "tie") {
		t.Fatalf("the SMB step leaves with %v (%v); its provided host's role comes from the plan's hardware claim", leaving, err)
	}
}

func TestOnlyACephStepThatKeepsEveryPhysicalRootReleasesItsHosts(t *testing.T) {
	r := providedStretchRequest(t)
	for i := range r.Hosts {
		if !r.Hosts[i].Provided {
			r.Hosts[i].Physical, r.Hosts[i].RetainRoot = true, true
		}
	}
	if releases, err := New(api.CephCluster, nil).ReleasesRetainedRoots(tiebreakerExecution(t, r).Block); err != nil || !releases {
		t.Fatalf("a cluster keeping every root releases %t (%v)", releases, err)
	}
	r.Hosts[0].RetainRoot = false
	if releases, err := New(api.CephCluster, nil).ReleasesRetainedRoots(tiebreakerExecution(t, r).Block); err != nil || releases {
		t.Fatalf("a cluster erasing one root releases %t (%v), want root-gone", releases, err)
	}
	if _, err := New(api.CephCluster, nil).ReleasesRetainedRoots(reconciliation.Block{}); err == nil {
		t.Fatal("an undecodable request answered a release")
	}
}

func TestAClusterWhoseSelectedRootEraseIsWaivedNamesTheErase(t *testing.T) {
	r := providedStretchRequest(t)
	for i := range r.Hosts {
		if !r.Hosts[i].Provided {
			r.Hosts[i].Physical, r.Hosts[i].RetainRoot = true, true
		}
	}
	r.Hosts[0].RetainRoot = false
	quiescence, err := New(api.CephCluster, nil).Quiescent(context.Background(), lifecycle.Probe{Block: tiebreakerExecution(t, r).Block})
	waiver := "--authorize erase=" + r.Hosts[0].Machine + ":retain"
	if err != nil || !quiescence.Refused || quiescence.Refusal.Code != cephHostsSurvive.Code || !strings.Contains(quiescence.Remedy, "without "+waiver) || strings.Contains(quiescence.Remedy, "B491") {
		t.Fatalf("a cluster whose root erase is waived = %+v (%v), want the remedy to name %s", quiescence, err, waiver)
	}
}
