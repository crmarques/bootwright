package operationstore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore/areadouble"
)

func registeredPair(t *testing.T) (*Store, *memoryArea, reconciliation.Plan, Operation, Operation) {
	t.Helper()
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	first := testOperation(t, plan)
	if err := registerFixture(store, ctx, first, plan); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ID = "op-" + strings.Repeat("cd", 16)
	return store, area, plan, first, second
}

func interruptRegistration(t *testing.T, store *Store, area *memoryArea, operation Operation, plan reconciliation.Plan) {
	t.Helper()
	area.fail["replace "+indexPath] = errors.New("the index could not be published")
	if err := registerFixture(store, context.Background(), operation, plan); err == nil {
		t.Fatal("a registration whose index could not be published succeeded")
	}
	delete(area.fail, "replace "+indexPath)
	for _, record := range []string{"plan.json", "operation.json", "status.json"} {
		if _, written := area.files[operation.ID+"/"+record]; !written {
			t.Fatalf("the interrupted registration wrote no %s", record)
		}
	}
}

func TestAReclaimRemovesAnInterruptedRegistrationNoIndexNames(t *testing.T) {
	ctx := context.Background()
	store, area, plan, first, second := registeredPair(t)
	interruptRegistration(t, store, area, second, plan)
	claimed, err := store.Claimed(ctx)
	if err != nil || !slices.Equal(claimed, []string{first.ID, second.ID}) {
		t.Fatalf("claimed %v (%v), want both directories", claimed, err)
	}
	idle, err := store.Idle(ctx)
	if err != nil || !slices.Equal(idle, []string{second.ID}) {
		t.Fatalf("idle %v (%v), want the interrupted registration alone", idle, err)
	}
	reclaimed, err := store.Reclaim(ctx)
	if err != nil || !slices.Equal(reclaimed, []string{second.ID}) {
		t.Fatalf("reclaimed %v (%v), want the interrupted registration", reclaimed, err)
	}
	if areadouble.IsDirectory(area.files, area.directories, second.ID) {
		t.Fatalf("the reclaim kept the interrupted registration: %v", area.files)
	}
	if claimed, err := store.Claimed(ctx); err != nil || !slices.Equal(claimed, []string{first.ID}) {
		t.Fatalf("claimed %v (%v) after the reclaim, want the registered operation alone", claimed, err)
	}
	if again, err := store.Reclaim(ctx); err != nil || len(again) != 0 {
		t.Fatalf("a second reclaim removed %v (%v)", again, err)
	}
	if err := registerFixture(store, ctx, second, plan); err != nil {
		t.Fatalf("the identity the reclaim freed registered no operation: %v", err)
	}
}

func TestAnInterruptedRegistrationNoLongerCountsTowardTheRetainedBound(t *testing.T) {
	ctx := context.Background()
	store, area, plan, _, second := registeredPair(t)
	interruptRegistration(t, store, area, second, plan)
	for index := range MaxOperations - 1 - AdmissionOperations(plan) {
		area.directories["slot-"+FormatIndex(index)] = true
	}
	next := "op-" + strings.Repeat("0f", 16)
	if err := store.Claim(ctx, next, plan); err == nil {
		t.Fatal("a claim exceeded the retained operation bound while an interrupted registration held a slot")
	}
	if _, err := store.Reclaim(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Claim(ctx, next, plan); err != nil {
		t.Fatalf("a claim refused after the reclaim freed the interrupted registration's slot: %v", err)
	}
}

func TestAReclaimKeepsWhatAnIndexMemberNamesAndWhatWasStarted(t *testing.T) {
	ctx := context.Background()
	store, area, plan, first, second := registeredPair(t)
	if err := registerFixture(store, ctx, second, plan); err != nil {
		t.Fatal(err)
	}
	started := "op-" + strings.Repeat("e1", 16)
	area.files[started+"/plan.json"] = []byte("{}\n")
	area.files[started+"/operation.json"] = []byte("{}\n")
	area.directories[started+"/blocks"] = true
	area.directories[started+"/blocks/alpha"] = true
	foreign := "op-" + strings.Repeat("e2", 16)
	area.files[foreign+"/plan.json"] = []byte("{}\n")
	area.files[foreign+"/note.txt"] = []byte("left by someone\n")
	if reclaimed, err := store.Reclaim(ctx); err != nil || len(reclaimed) != 0 {
		t.Fatalf("reclaimed %v (%v), want nothing: the previous operation is named by the current one, and the others hold block records or an unknown record", reclaimed, err)
	}
	for _, kept := range []string{first.ID, second.ID, started, foreign} {
		if !areadouble.IsDirectory(area.files, area.directories, kept) {
			t.Fatalf("the reclaim removed %s", kept)
		}
	}
}

func TestAReclaimRemovesNoRegistrationItCannotProveUnnamed(t *testing.T) {
	ctx := context.Background()
	store, area, plan, first, second := registeredPair(t)
	interruptRegistration(t, store, area, second, plan)
	registration := area.files[first.ID+"/operation.json"]
	delete(area.files, first.ID+"/operation.json")
	if reclaimed, err := store.Reclaim(ctx); err != nil || len(reclaimed) != 0 {
		t.Fatalf("reclaimed %v (%v) while the current operation's registration was missing", reclaimed, err)
	}
	area.files[first.ID+"/operation.json"] = []byte("not a registration\n")
	if reclaimed, err := store.Reclaim(ctx); err != nil || len(reclaimed) != 0 {
		t.Fatalf("reclaimed %v (%v) while the current operation's registration was unreadable", reclaimed, err)
	}
	area.files[first.ID+"/operation.json"] = registration
	if reclaimed, err := store.Reclaim(ctx); err != nil || !slices.Equal(reclaimed, []string{second.ID}) {
		t.Fatalf("reclaimed %v (%v) once the registration was readable again", reclaimed, err)
	}
}

func TestRegisterReturnsTheOperationAsStored(t *testing.T) {
	ctx := context.Background()
	store, _, plan, first, second := registeredPair(t)
	second.OwnershipID, second.PreviousPublished, second.ApplyInvocation = "", "", 0
	stored, err := store.Register(WithApplyInvocation(ctx, 7), second, plan)
	if err != nil {
		t.Fatal(err)
	}
	if stored.OwnershipID != store.area.ContextOwnershipID() || stored.PreviousPublished != first.ID || stored.ApplyInvocation != 7 {
		t.Fatalf("the returned operation is not the stored one: %+v", stored)
	}
	read, err := store.ReadOperation(ctx, second.ID)
	if err != nil || read.OwnershipID != stored.OwnershipID || read.PreviousPublished != stored.PreviousPublished || read.ApplyInvocation != stored.ApplyInvocation {
		t.Fatalf("the stored record %+v (%v) disagrees with the returned operation", read, err)
	}
}
