package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func windowed(id, dependent string, dependencies ...string) reconciliation.BlockDefinition {
	value := dependent0(id, dependencies...)
	value.ProofWindow = &reconciliation.ProofWindow{Dependent: dependent, LifetimeSeconds: 3600}
	return value
}

func dependent0(id string, dependencies ...string) reconciliation.BlockDefinition {
	if len(dependencies) == 0 {
		return definition(id)
	}
	return dependent(id, dependencies...)
}

func keyed(value reconciliation.BlockDefinition, keys ...string) reconciliation.BlockDefinition {
	slices.Sort(keys)
	value.Exclusive = keys
	return value
}

func windowScheduler(t *testing.T, states map[string]reconciliation.BlockState, definitions ...reconciliation.BlockDefinition) *scheduler {
	t.Helper()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	return NewForTest(TestConfig{Options: Options{Concurrency: 4}}).schedulerOver(nil, nil, approved{}, nil, operationstore.Operation{}, plan, states, nil, reconciliation.Selection{})
}

// D12c-F01: east's preflight and its installation hold east's claims as one
// span, from the preflight's start until the installation settles, across a
// renewal of an expired proof; west's installation, which shares a BMC media
// key with east's, never starts in between.
func TestNoOtherInstallStartsBetweenAPreflightAndItsInstallSettle(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, definition("cluster-media-west"), definition("cluster-media-east"),
		keyed(windowed("preflight-east", "cluster-install-east", "cluster-media-east"), "bmc-east"),
		keyed(dependent("cluster-install-west", "cluster-media-west"), "bmc-media:shared"),
		keyed(dependent("cluster-install-east", "preflight-east", "cluster-media-east"), "bmc-media:shared"))
	h.capability.expiring = map[string][]string{"cluster-install-east": {"preflight-east"}}
	h.capability.expiries = map[string]int{"cluster-install-east": 1}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	calls := h.capability.calls
	if count := len(slices.DeleteFunc(slices.Clone(calls), func(call string) bool { return call != "apply:preflight-east" })); count != 2 {
		t.Fatalf("the preflight ran %d times, want once and once more after its renewal: %v", count, calls)
	}
	first, last := slices.Index(calls, "apply:preflight-east"), slices.Index(calls, "apply:cluster-install-west")
	lastEast := len(calls) - 1 - slices.Index(reversed(calls), "apply:cluster-install-east")
	if last > first && last < lastEast {
		t.Fatalf("west's installation started between east's preflight and east's installation settling: %v", calls)
	}
}

// The span is taken when the group starts and held through a renewal until
// the dependent settles; a block sharing a spanned claim waits all that time.
func TestTheSpanHoldsFromTheGroupsStartUntilItsDependentSettles(t *testing.T) {
	t.Parallel()
	pending, done := reconciliation.BlockPending, reconciliation.BlockDone
	c := windowScheduler(t, map[string]reconciliation.BlockState{"preflight-east": pending, "install-east": pending, "install-west": pending},
		keyed(windowed("preflight-east", "install-east"), "bmc-east"), keyed(dependent("install-east", "preflight-east"), "bmc-media"),
		keyed(definition("install-west"), "bmc-media"))
	west, _ := c.plan.Block("install-west")
	preflight, _ := c.plan.Block("preflight-east")
	if !c.free(west) || !c.free(preflight) {
		t.Fatal("before the group starts, the claims are not free")
	}
	c.takeSpan(preflight)
	for _, moment := range []struct {
		name     string
		finished step
	}{
		{"the preflight is done", step{block: "preflight-east", state: done}},
		{"the installation renewed the proof", step{block: "install-east", state: pending, renewed: true, members: map[string]reconciliation.BlockState{"preflight-east": pending}}},
		{"the preflight is done again", step{block: "preflight-east", state: done}},
	} {
		c.settle(moment.finished)
		if c.free(west) {
			t.Fatalf("after %s, west's installation may take east's spanned claim", moment.name)
		}
	}
	c.settle(step{block: "install-east", state: done})
	if !c.free(west) {
		t.Fatal("east's installation settled, yet its span still holds the claim")
	}
}

func reversed(values []string) []string {
	out := slices.Clone(values)
	slices.Reverse(out)
	return out
}

// The group starts only once every other dependency of its dependent is done.
func TestGroupAdmissionWaitsForTheInstallsOtherDependencies(t *testing.T) {
	t.Parallel()
	definitions := []reconciliation.BlockDefinition{definition("media"), keyed(windowed("preflight", "install"), "bmc-one"),
		keyed(dependent("install", "media", "preflight"), "bmc-media")}
	pending := reconciliation.BlockPending
	c := windowScheduler(t, map[string]reconciliation.BlockState{"media": pending, "preflight": pending, "install": pending}, definitions...)
	if c.groupAdmits("install") {
		t.Fatal("the preflight's group starts while its installation's media is pending")
	}
	c.readiness.moved("media", pending, reconciliation.BlockDone)
	c.states["media"] = reconciliation.BlockDone
	if !c.groupAdmits("install") {
		t.Fatal("the preflight's group waits although every other dependency of its installation is done")
	}
	c.held["bmc-media"] = "other"
	if c.groupAdmits("install") {
		t.Fatal("the preflight's group starts while another block holds a claim it spans")
	}
}

// Three preflights of one cluster each hold their own key; they start together,
// and the installation follows with no stall.
func TestThreePreflightsOfOneClusterStartTogetherThenTheInstallWithNoStall(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight-one", "install"), "bmc-one"), keyed(windowed("preflight-two", "install"), "bmc-two"),
		keyed(windowed("preflight-three", "install"), "bmc-three"),
		keyed(dependent("install", "preflight-one", "preflight-three", "preflight-two"), "bmc-one", "bmc-three", "bmc-two"))
	watch := newOverlap(4)
	t.Cleanup(watch.open)
	h.capability.hold, h.capability.released = watch.enter, watch.leave
	finished := make(chan error, 1)
	go func() {
		_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
		finished <- err
	}()
	if all := watch.gather(t, 3); !slices.Equal(all, []string{"preflight-one", "preflight-three", "preflight-two"}) {
		t.Fatalf("preflights in flight together = %v", all)
	}
	watch.open()
	if err := returnedWithin(t, finished); err != nil {
		t.Fatal(err)
	}
	if calls := h.capability.calls; calls[len(calls)-1] != "apply:install" {
		t.Fatalf("the installation did not follow its preflights: %v", calls)
	}
}

// A continuation whose group is done gives the installation the spanned claims
// before a ready block that the frozen order would start first.
func TestAContinuationGivesTheInstallTheSpannedClaimsFirst(t *testing.T) {
	t.Parallel()
	definitions := []reconciliation.BlockDefinition{keyed(definition("alpha"), "bmc-media"), keyed(windowed("preflight", "install"), "bmc-one"),
		keyed(dependent("install", "preflight"), "bmc-media")}
	c := windowScheduler(t, map[string]reconciliation.BlockState{"alpha": reconciliation.BlockPending, "preflight": reconciliation.BlockDone, "install": reconciliation.BlockPending}, definitions...)
	c.reserveContinuations()
	next, _, ok := c.next()
	if !ok || next.ID != "install" {
		t.Fatalf("the continuation starts %q (%t), want the installation over its done preflight first", next.ID, ok)
	}
}

// An installation that finds its proofs expired and unused ends its attempt
// with no effect, and its proofs return to pending in the same renewal, which
// the invocation counts.
func TestExpiredUnusedProofsReturnToPendingInOneTransaction(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight", "install"), "bmc-one"), keyed(dependent("install", "preflight"), "bmc-one"))
	h.capability.expiring = map[string][]string{"install": {"preflight"}}
	h.capability.expiries = map[string]int{"install": 1}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store := recordsOf(h)
	operation := currentOperation(t, h)
	renewed, err := store.Attempt(ctx, operation, "install", 1)
	if err != nil || renewed.Outcome != reconciliation.OutcomeFailed || renewed.Effect != reconciliation.EffectNoEffect || !slices.Equal(renewed.Renewed, []string{"preflight"}) {
		t.Fatalf("the renewed attempt = %+v (%v)", renewed, err)
	}
	for block, attempts := range map[string]int{"preflight": 2, "install": 2} {
		record, err := store.Block(ctx, operation, block)
		if err != nil || record.State != reconciliation.BlockDone || record.Attempts != attempts {
			t.Fatalf("%s = %+v (%v)", block, record, err)
		}
	}
	if receipts, err := store.ApplyInvocations(ctx); err != nil || len(receipts) != 1 || receipts[0].Renewals != 1 {
		t.Fatalf("receipts = %+v (%v)", receipts, err)
	}
}

// A third expiry in one invocation stops with no effect; the next apply
// renews again under a fresh budget and completes.
func TestAThirdExpiryInOneInvocationStopsAndANewInvocationRenews(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight", "install"), "bmc-one"), keyed(dependent("install", "preflight"), "bmc-one"))
	h.capability.expiring = map[string][]string{"install": {"preflight"}}
	h.capability.expiries = map[string]int{"install": 4}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if reported := diagnostics.Of(err); !slices.ContainsFunc(reported, func(found diagnostics.Diagnostic) bool { return found.Code == proofWindowExhausted.Code }) {
		t.Fatalf("the third expiry reported %+v", reported)
	}
	ctx := context.Background()
	store := recordsOf(h)
	operation := currentOperation(t, h)
	if record, err := store.Block(ctx, operation, "install"); err != nil || record.State != reconciliation.BlockFailed || record.Attempts != 3 {
		t.Fatalf("install after the third expiry = %+v (%v)", record, err)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("the next apply = %+v, calls %v", diagnostics.Of(err), h.capability.calls)
	}
	receipts, err := store.ApplyInvocations(ctx)
	if err != nil || len(receipts) != 2 || receipts[0].Renewals != operationstore.MaxProofRenewals || receipts[1].Renewals != 1 {
		t.Fatalf("receipts = %+v (%v)", receipts, err)
	}
	if record, err := store.Block(ctx, operation, "install"); err != nil || record.State != reconciliation.BlockDone {
		t.Fatalf("install after a new apply = %+v (%v)", record, err)
	}
}

// An expiry that names an object no proof of the dependent's group carries is
// no renewal: the attempt fails with the capability's own refusal.
func TestAnExpiryOutsideTheGroupRenewsNothing(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight", "install"), "bmc-one"), definition("other"), keyed(dependent("install", "preflight"), "bmc-one"))
	h.capability.expiring = map[string][]string{"install": {"other"}}
	h.capability.expiries = map[string]int{"install": 1}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an expiry outside the group completed")
	}
	if count := len(slices.DeleteFunc(slices.Clone(h.capability.calls), func(call string) bool { return call != "apply:preflight" })); count != 1 {
		t.Fatalf("the preflight ran %d times: %v", count, h.capability.calls)
	}
}
