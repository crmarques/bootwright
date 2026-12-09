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
	return NewForTest(TestConfig{Options: Options{Concurrency: 4}, Capabilities: testResolver{}}).schedulerOver(nil, nil, approved{}, nil, operationstore.Operation{}, plan, states, nil, reconciliation.Selection{})
}

// D12c-F01: east's preflight and its installation hold east's claims as one
// span, from the preflight's start until the installation settles, across a
// renewal of an expired proof; west's installation, which shares a BMC media
// key with east's, never starts in between.
func TestNoOtherInstallStartsBetweenAPreflightAndItsInstallSettle(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, definition("cluster-media-west"), definition("cluster-media-east"),
		keyed(windowed("preflight-east", "cluster-install-east", "cluster-media-east"), "bmc:east"),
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
		keyed(windowed("preflight-east", "install-east"), "bmc:east"), keyed(dependent("install-east", "preflight-east"), "bmc-media:shared"),
		keyed(definition("install-west"), "bmc-media:shared"))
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
	definitions := []reconciliation.BlockDefinition{definition("media"), keyed(windowed("preflight", "install"), "bmc:one"),
		keyed(dependent("install", "media", "preflight"), "bmc-media:shared")}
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
	c.held["bmc-media:shared"] = "other"
	if c.groupAdmits("install") {
		t.Fatal("the preflight's group starts while another block holds a claim it spans")
	}
}

// Three preflights of one cluster each hold their own key; they start together,
// and the installation follows with no stall.
func TestThreePreflightsOfOneClusterStartTogetherThenTheInstallWithNoStall(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight-one", "install"), "bmc:one"), keyed(windowed("preflight-two", "install"), "bmc:two"),
		keyed(windowed("preflight-three", "install"), "bmc:three"),
		keyed(dependent("install", "preflight-one", "preflight-three", "preflight-two"), "bmc:one", "bmc:three", "bmc:two"))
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
	definitions := []reconciliation.BlockDefinition{keyed(definition("alpha"), "bmc-media:shared"), keyed(windowed("preflight", "install"), "bmc:one"),
		keyed(dependent("install", "preflight"), "bmc-media:shared")}
	c := windowScheduler(t, map[string]reconciliation.BlockState{"alpha": reconciliation.BlockPending, "preflight": reconciliation.BlockDone, "install": reconciliation.BlockPending}, definitions...)
	c.reserveContinuations()
	next, _, ok := c.next()
	if !ok || next.ID != "install" {
		t.Fatalf("the continuation starts %q (%t), want the installation over its done preflight first", next.ID, ok)
	}
}

// An installation that finds its proofs expired and unused ends its attempt
// with no effect, and its proofs return to pending in the same renewal.
func TestExpiredUnusedProofsReturnToPendingInOneTransaction(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight", "install"), "bmc:one"), keyed(dependent("install", "preflight"), "bmc:one"))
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
}

// A third expiry in one invocation stops with no effect; the next apply
// renews again under a fresh budget and completes.
func TestAThirdExpiryInOneInvocationStopsAndANewInvocationRenews(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight", "install"), "bmc:one"), keyed(dependent("install", "preflight"), "bmc:one"))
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
	for number := 1; number <= operationstore.MaxProofRenewals+1; number++ {
		attempt, err := store.Attempt(ctx, operation, "install", number)
		if err != nil || (len(attempt.Renewed) != 0) != (number <= operationstore.MaxProofRenewals) {
			t.Fatalf("first apply attempt %d = %+v (%v)", number, attempt, err)
		}
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("the next apply = %+v, calls %v", diagnostics.Of(err), h.capability.calls)
	}
	fresh, err := store.Attempt(ctx, operation, "install", operationstore.MaxProofRenewals+2)
	if err != nil || !slices.Equal(fresh.Renewed, []string{"preflight"}) {
		t.Fatalf("the first attempt after restart = %+v (%v)", fresh, err)
	}
	if record, err := store.Block(ctx, operation, "install"); err != nil || record.State != reconciliation.BlockDone {
		t.Fatalf("install after a new apply = %+v (%v)", record, err)
	}
}

// An expiry that names an object no proof of the dependent's group carries is
// no renewal: the attempt fails with the capability's own refusal.
func TestAnExpiryOutsideTheGroupRenewsNothing(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, keyed(windowed("preflight", "install"), "bmc:one"), definition("other"), keyed(dependent("install", "preflight"), "bmc:one"))
	h.capability.expiring = map[string][]string{"install": {"other"}}
	h.capability.expiries = map[string]int{"install": 1}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an expiry outside the group completed")
	}
	if count := len(slices.DeleteFunc(slices.Clone(h.capability.calls), func(call string) bool { return call != "apply:preflight" })); count != 1 {
		t.Fatalf("the preflight ran %d times: %v", count, h.capability.calls)
	}
}

// Review finding 1: a continuation's reserved span never holds back the
// observation of an unproved block that shares one of its claims, so a later
// apply always observes it and then makes progress.
func TestASpanNeverHoldsBackAnObservation(t *testing.T) {
	t.Parallel()
	c := windowScheduler(t, map[string]reconciliation.BlockState{"preflight-a": reconciliation.BlockDone, "install-a": reconciliation.BlockFailed, "install-b": reconciliation.BlockUnknown},
		keyed(windowed("preflight-a", "install-a"), "bmc:a"), keyed(dependent("install-a", "preflight-a"), "bmc-media:shared"), keyed(definition("install-b"), "bmc-media:shared"))
	c.reserveContinuations()
	next, _, ok := c.next()
	if !ok || next.ID != "install-b" {
		t.Fatalf("the apply starts %q (%t), want the observation of install-b", next.ID, ok)
	}
	c.reserveContinuations()
	if c.spanOpen("install-a") {
		t.Fatal("a continuation reserved its span while a block is still unproved")
	}
}

// Review finding 3: a failed proof's retry opens its group's span only through
// group admission, which waits for every other dependency of the dependent.
func TestARetriedProofOpensItsSpanOnlyThroughGroupAdmission(t *testing.T) {
	t.Parallel()
	pending := reconciliation.BlockPending
	c := windowScheduler(t, map[string]reconciliation.BlockState{"media": pending, "preflight": reconciliation.BlockFailed, "install": pending},
		definition("media"), keyed(windowed("preflight", "install"), "bmc:one"), keyed(dependent("install", "media", "preflight"), "bmc-media:shared"))
	preflight, _ := c.plan.Block("preflight")
	if c.free(preflight) {
		t.Fatal("the failed preflight retries while its installation's media is pending")
	}
	c.readiness.moved("media", pending, reconciliation.BlockDone)
	c.states["media"] = reconciliation.BlockDone
	if !c.free(preflight) {
		t.Fatal("the failed preflight waits although its group is admitted")
	}
}

// Review finding 9: with two continuations sharing a claim, the one earlier in
// the frozen order always takes it.
func TestContinuationsReserveInFrozenOrder(t *testing.T) {
	t.Parallel()
	done, failed := reconciliation.BlockDone, reconciliation.BlockFailed
	for range 64 {
		c := windowScheduler(t, map[string]reconciliation.BlockState{"preflight-a": done, "preflight-b": done, "install-a": failed, "install-b": failed},
			keyed(windowed("preflight-a", "install-a"), "bmc:a"), keyed(windowed("preflight-b", "install-b"), "bmc:b"),
			keyed(dependent("install-a", "preflight-a"), "bmc-media:shared"), keyed(dependent("install-b", "preflight-b"), "bmc-media:shared"))
		c.reserveContinuations()
		if !c.spanOpen("install-a") || c.spanOpen("install-b") {
			t.Fatalf("the reservation took spans %v, want install-a's", c.windows.spans)
		}
	}
}

// Review finding 8: one expired proof renews the whole group, so the proofs
// of one dependent never expire one after another.
func TestAnExpiryRenewsTheWholeGroup(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{keyed(windowed("preflight-one", "install"), "bmc:one"),
		keyed(windowed("preflight-two", "install"), "bmc:two"), keyed(dependent("install", "preflight-one", "preflight-two"), "bmc:one", "bmc:two")})
	if err != nil {
		t.Fatal(err)
	}
	done := func(string) reconciliation.BlockState { return reconciliation.BlockDone }
	if proofs := renewableProofs(plan, done, "install", []string{"preflight-two"}); !slices.Equal(proofs, []string{"preflight-one", "preflight-two"}) {
		t.Fatalf("the renewal names %v, want the whole group", proofs)
	}
	if proofs := renewableProofs(plan, done, "install", []string{"elsewhere"}); proofs != nil {
		t.Fatalf("an expiry outside the group renews %v", proofs)
	}
}

// Review finding 5: only a proof a renewal named returns from done to pending
// without a new observation.
func TestOnlyARenewedProofSkipsItsObservationHold(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{windowed("preflight", "install"), keyed(dependent("install", "preflight"), "bmc:shared"), definition("plain")})
	if err != nil {
		t.Fatal(err)
	}
	preflight, _ := plan.Block("preflight")
	plain, _ := plan.Block("plain")
	done, pending := reconciliation.BlockDone, reconciliation.BlockPending
	for _, test := range []struct {
		name    string
		block   reconciliation.Block
		renewed []string
		want    bool
	}{
		{"a renewed proof", preflight, []string{"preflight"}, true},
		{"a proof its dependent did not renew", preflight, nil, false},
		{"a block that declares no window", plain, []string{"plain"}, false},
	} {
		if got := renewedProof(test.block, done, pending, test.renewed); got != test.want {
			t.Errorf("%s: renewed = %t, want %t", test.name, got, test.want)
		}
	}
	if renewedProof(preflight, done, done, []string{"preflight"}) {
		t.Error("a proof whose record still reads done counts as renewed")
	}
}

func TestAnApplyPreviewNamesEachProofsRenewals(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{windowed("preflight", "install"), keyed(dependent("install", "preflight"), "bmc:shared")})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps(plan, reconciliation.BlockStates{}) {
		if want := (step.ID == "preflight"); (step.Renewal != nil) != want || want && *step.Renewal != (ProofRenewal{Before: "install", Times: operationstore.MaxProofRenewals}) {
			t.Fatalf("step %s states the renewal %+v", step.ID, step.Renewal)
		}
	}
}
