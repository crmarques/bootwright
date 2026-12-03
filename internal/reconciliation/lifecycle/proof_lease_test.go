package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// D12c-F01: east's Linux preflight and west's installation become ready
// together and share no key. The preflight holds east's installation keys from
// its start and keeps them for that installation, so west's installation, which
// shares the install key, never starts between east's proof and its consumer.
func TestALinuxPreflightKeepsItsInstallationsKeysUntilItStarts(t *testing.T) {
	t.Parallel()
	west := dependent("cluster-install-west", "cluster-media-west", "cluster-media-east")
	east := dependent("cluster-install-east", "preflight-east")
	west.Exclusive, east.Exclusive = []string{"container-cluster-install"}, []string{"container-cluster-install"}
	h := scheduled(t, 4, definition("cluster-media-west"), definition("cluster-media-east"), dependent("preflight-east", "cluster-media-east"), west, east)
	h.capability.lessors = []string{"preflight-east"}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	calls := h.capability.calls
	preflight, eastInstall, westInstall := slices.Index(calls, "apply:preflight-east"), slices.Index(calls, "apply:cluster-install-east"), slices.Index(calls, "apply:cluster-install-west")
	if preflight < 0 || eastInstall < 0 || westInstall < 0 || !(preflight < eastInstall && eastInstall < westInstall) {
		t.Fatalf("blocks started as %v, want west's installation after east's preflight and installation", calls)
	}
}

// Each Agent node has its own preflight, and every one of them shares a media
// key with the installation they all lead to. The first preflight's lease does
// not keep the next one from starting, so the installation is never stranded.
func TestPreflightsOfOneInstallationEachStartUnderTheLease(t *testing.T) {
	t.Parallel()
	preflight := func(id string) reconciliation.BlockDefinition {
		value := dependent(id, "cluster-media-east")
		value.Exclusive = []string{"controller-media"}
		return value
	}
	west := dependent("cluster-install-west", "cluster-media-west", "cluster-media-east")
	east := dependent("cluster-install-east", "preflight-one", "preflight-two")
	west.Exclusive, east.Exclusive = []string{"container-cluster-install"}, []string{"container-cluster-install", "controller-media"}
	h := scheduled(t, 4, definition("cluster-media-west"), definition("cluster-media-east"), preflight("preflight-one"), preflight("preflight-two"), west, east)
	h.capability.lessors = []string{"preflight-one", "preflight-two"}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	calls := h.capability.calls
	eastInstall, westInstall := slices.Index(calls, "apply:cluster-install-east"), slices.Index(calls, "apply:cluster-install-west")
	if len(calls) != 6 || eastInstall < 0 || westInstall < eastInstall {
		t.Fatalf("blocks started as %v, want every block once and west's installation after east's", calls)
	}
}

// Each physical node's preflight claims its own BMC media key, and the
// installation claims them all. Both preflights run together under the lease,
// so the first node's hour does not span the second node's preflight.
func TestSiblingPreflightsWithTheirOwnMediaKeysRunTogether(t *testing.T) {
	t.Parallel()
	preflight := func(id, key string) reconciliation.BlockDefinition {
		value := definition(id)
		value.Exclusive = []string{key}
		return value
	}
	east := dependent("cluster-install-east", "preflight-one", "preflight-two")
	east.Exclusive = []string{"bmc-media-one", "bmc-media-two", "container-cluster-install"}
	h := scheduled(t, 4, preflight("preflight-one", "bmc-media-one"), preflight("preflight-two", "bmc-media-two"), east)
	h.capability.lessors = []string{"preflight-one", "preflight-two"}
	watch := newOverlap(3)
	t.Cleanup(watch.open)
	h.capability.hold, h.capability.released = watch.enter, watch.leave
	finished := make(chan error, 1)
	go func() {
		_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
		finished <- err
	}()
	if both := watch.gather(t, 2); !slices.Equal(both, []string{"preflight-one", "preflight-two"}) {
		t.Fatalf("preflights in flight together = %v", both)
	}
	watch.open()
	if err := returnedWithin(t, finished); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.capability.calls, "apply:cluster-install-east") {
		t.Fatalf("the installation never started: %v", h.capability.calls)
	}
}

// A preflight whose installation also waits on a block that will not run
// keeps no hold once done, so another cluster's installation still runs.
func TestAKeptLeaseNeedsEveryOtherDependencyOfItsInstallationAdmitted(t *testing.T) {
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{
		definition("preflight-east"), definition("cluster-media-east"), dependent("cluster-install-east", "preflight-east", "cluster-media-east"),
	})
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]reconciliation.BlockState{"preflight-east": reconciliation.BlockDone, "cluster-media-east": reconciliation.BlockFailed, "cluster-install-east": reconciliation.BlockPending}
	c := Service{}.newScheduler(invocation{plan: plan}, states, reconciliation.Selection{}, removalPhases{}, removalPhases{})
	if c.leaseKept("cluster-install-east") {
		t.Fatal("a lease was kept for an installation whose media failed")
	}
	c.states["cluster-media-east"] = reconciliation.BlockPending
	c.worked["cluster-media-east"] = true
	if c.leaseKept("cluster-install-east") {
		t.Fatal("a lease was kept for an installation whose media this invocation could not start")
	}
	c.states["cluster-media-east"] = reconciliation.BlockDone
	if !c.leaseKept("cluster-install-east") {
		t.Fatal("no lease was kept for an installation every other dependency of which is done")
	}
}

// Installations whose nodes pull from the context's managed mirror hold their
// own BMC media keys and no one-install key, so both clusters' preflights run
// together under their leases, and then both installations.
func TestManagedMirrorInstallationsAndTheirPreflightsRunTogether(t *testing.T) {
	t.Parallel()
	keyed := func(value reconciliation.BlockDefinition, key string) reconciliation.BlockDefinition {
		value.Exclusive = []string{key}
		return value
	}
	h := scheduled(t, 4,
		keyed(definition("preflight-west"), "bmc-media-west"), keyed(definition("preflight-east"), "bmc-media-east"),
		keyed(dependent("cluster-install-west", "preflight-west"), "bmc-media-west"),
		keyed(dependent("cluster-install-east", "preflight-east"), "bmc-media-east"))
	h.capability.lessors = []string{"preflight-west", "preflight-east"}
	watch := newOverlap(4)
	t.Cleanup(watch.open)
	h.capability.hold, h.capability.released = watch.enter, watch.leave
	finished := make(chan error, 1)
	go func() {
		_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
		finished <- err
	}()
	if both := watch.gather(t, 2); !slices.Equal(both, []string{"preflight-east", "preflight-west"}) {
		t.Fatalf("preflights in flight together = %v", both)
	}
	watch.admit()
	if both := watch.gather(t, 2); !slices.Equal(both, []string{"cluster-install-east", "cluster-install-west"}) {
		t.Fatalf("installations in flight together = %v", both)
	}
	watch.open()
	if err := returnedWithin(t, finished); err != nil {
		t.Fatal(err)
	}
	if !watch.together("cluster-install-east", "cluster-install-west") {
		t.Fatal("the installations never ran together")
	}
}
