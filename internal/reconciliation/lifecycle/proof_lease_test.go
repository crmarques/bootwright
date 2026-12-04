package lifecycle

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// D12c-F01: east's Linux preflight and west's installation become ready
// together and share no key. The preflight holds east's installation keys from
// its start and keeps them for that installation, so west's installation, which
// shares a BMC media key with it, never starts between east's proof and its
// consumer.
func TestALinuxPreflightKeepsItsInstallationsKeysUntilItStarts(t *testing.T) {
	t.Parallel()
	west := dependent("cluster-install-west", "cluster-media-west", "cluster-media-east")
	east := dependent("cluster-install-east", "preflight-east")
	west.Exclusive, east.Exclusive = []string{"bmc-media:shared"}, []string{"bmc-media:shared"}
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
	west.Exclusive, east.Exclusive = []string{"bmc-media:shared"}, []string{"bmc-media:shared", "controller-media"}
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
	east.Exclusive = []string{"bmc-media-one", "bmc-media-two"}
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
	c := Service{}.serving(command{}).newScheduler(invocation{plan: plan}, states, reconciliation.Selection{}, removalPhases{}, removalPhases{})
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

// Two installations that share no key, each holding only its own BMC media
// key as planning gives every installation, run their preflights
// together under their leases, and then both installations.
func TestInstallationsSharingNoKeyRunTogetherWithTheirPreflights(t *testing.T) {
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

func TestAnObservedLessorKeepsNoProofLease(t *testing.T) {
	t.Parallel()
	l1, l2 := definition("l1"), definition("l2")
	c1, c2 := exclusive("c1", "bmc"), exclusive("c2", "bmc")
	c1.Dependencies, c2.Dependencies = []string{"l1"}, []string{"l2"}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{l1, l2, c1, c2})
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]reconciliation.BlockState{"l1": reconciliation.BlockUnknown, "l2": reconciliation.BlockUnknown, "c1": reconciliation.BlockPending, "c2": reconciliation.BlockPending}
	run := NewForTest(TestConfig{Options: Options{Concurrency: 4}}).schedulerOver(nil, nil, approved{}, nil, operationstore.Operation{}, plan, states, nil, reconciliation.Selection{})
	run.leases = map[string]proofLease{"l1": {"c1": {"bmc"}}, "l2": {"c2": {"bmc"}}}
	first, _, ok := run.next()
	if !ok || first.ID != "l1" {
		t.Fatalf("first = %q %t", first.ID, ok)
	}
	run.running["l1"], run.observed["l1"] = true, true
	run.takeLease(first)
	if len(run.leasedKeys) != 0 {
		t.Fatalf("l1's resolution took a proof lease on %v", slices.Sorted(maps.Keys(run.leasedKeys)))
	}
	if second, _, ok := run.next(); !ok || second.ID != "l2" {
		t.Fatalf("while l1 resolves, the next step = %q (%t): l2's resolution waits behind a lease l1 took only to read", second.ID, ok)
	}
	run.settle(step{block: "l1", state: reconciliation.BlockDone})
	if second, _, ok := run.next(); !ok || second.ID != "l2" {
		t.Fatalf("after l1 resolved done, nothing running, the next step = %q (%t): l2's resolution stalls behind l1's kept lease for c1", second.ID, ok)
	}
}

func TestALessorWorkedAfterItsResolutionKeepsItsProofLease(t *testing.T) {
	t.Parallel()
	l1, l2 := definition("l1"), definition("l2")
	c1, c2 := exclusive("c1", "bmc"), exclusive("c2", "bmc")
	c1.Dependencies, c2.Dependencies = []string{"l1"}, []string{"l2"}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{l1, l2, c1, c2})
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]reconciliation.BlockState{"l1": reconciliation.BlockFailed, "l2": reconciliation.BlockDone, "c1": reconciliation.BlockPending, "c2": reconciliation.BlockPending}
	run := NewForTest(TestConfig{Options: Options{Concurrency: 4}}).schedulerOver(nil, nil, approved{}, nil, operationstore.Operation{}, plan, states, nil, reconciliation.Selection{})
	run.leases = map[string]proofLease{"l1": {"c1": {"bmc"}}, "l2": {"c2": {"bmc"}}}
	retried, _, ok := run.next()
	if !ok || retried.ID != "l1" {
		t.Fatalf("first = %q %t", retried.ID, ok)
	}
	run.observed["l1"] = true
	run.running["l1"], run.worked["l1"] = true, true
	run.takeLease(retried)
	run.settle(step{block: "l1", state: reconciliation.BlockDone})
	if hold := run.leasedKeys["bmc"]; hold == nil || hold.consumer != "c1" || !hold.kept {
		t.Fatalf("l1, resolved failed and then retried done, keeps no proof lease for c1: %+v", hold)
	}
	if next, _, ok := run.next(); !ok || next.ID != "c1" {
		t.Fatalf("after l1's retry, the next step = %q (%t), want c1 under l1's lease", next.ID, ok)
	}
}
