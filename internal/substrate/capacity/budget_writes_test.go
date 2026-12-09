package capacity_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
)

type pathFacts map[string]string

func (p pathFacts) Observe(_ context.Context, target capacity.Target) (capacity.Facts, error) {
	identity, found := p[target.Pool]
	if !found {
		return capacity.Facts{Reason: "unread"}, nil
	}
	return capacity.Facts{Available: capacity.Quantities{CPU: 8, Memory: 1 << 30, Disk: 1000}, CPUKnown: !target.DiskOnly, MemoryKnown: !target.DiskOnly, DiskKnown: true, DiskIdentity: identity}, nil
}

func writesBudget(facts pathFacts) capacity.Budget {
	return capacity.Budget{Observer: facts, Reserves: func(capacity.Target) capacity.Reserve {
		return capacity.Reserve{Configured: true, Quantities: capacity.Quantities{Disk: 100}}
	}}
}

func diskRow(t *testing.T, checks []capacity.Check) capacity.Check {
	t.Helper()
	for _, check := range checks {
		if check.ID == "capacity.disk" {
			return check
		}
	}
	t.Fatalf("no disk row in %+v", checks)
	return capacity.Check{}
}

func TestWritesOnTheGuestsFilesystemJoinItsBudgetAndNameTheirGroup(t *testing.T) {
	allocation := capacity.Allocation{Machine: "m", Host: "host", Pool: "/pool", Local: true, Quantities: capacity.Quantities{CPU: 1, Disk: 601}}
	writes := []capacity.Write{
		{Label: "hosted package tree p", Host: "host", Path: "/served/tree", Local: true, Bytes: 200},
		{Label: "staged installer media", Host: "host", Path: "/pool/vmedia", Local: true, Bytes: 50},
		{Label: "staged installer media", Host: "host", Path: "/pool/vmedia", Local: true, Bytes: 50},
	}
	facts := pathFacts{"/pool": "fs", "/served/tree": "fs", "/pool/vmedia": "fs"}
	row := diskRow(t, mustCheck(t, writesBudget(facts), []capacity.Allocation{allocation}, writes))
	if row.Status != capacity.Failed || row.Capacity.Required != 901 || row.Capacity.Deficit != 1 {
		t.Fatalf("%+v %+v", row, row.Capacity)
	}
	for _, named := range []string{"guest disks 601", "hosted package tree p 200", "staged installer media 100", "reserve 100"} {
		if !strings.Contains(row.Reason, named) {
			t.Fatalf("%q does not name %q", row.Reason, named)
		}
	}
	facts["/served/tree"] = "other"
	row = diskRow(t, mustCheck(t, writesBudget(facts), []capacity.Allocation{allocation}, writes))
	if row.Status != capacity.Passed || row.Capacity.Required != 701 || !strings.Contains(row.Reason, "staged installer media 100") || strings.Contains(row.Reason, "tree") {
		t.Fatalf("a write on another filesystem joined the budget: %+v %+v", row, row.Capacity)
	}
	delete(facts, "/served/tree")
	row = diskRow(t, mustCheck(t, writesBudget(facts), []capacity.Allocation{allocation}, writes))
	if row.Status != capacity.Unknown || !strings.Contains(row.Reason, "/served/tree") {
		t.Fatalf("an unobserved write filesystem authorized the budget: %+v", row)
	}
	facts["/served/tree"] = "fs"
	unsized := append([]capacity.Write{}, writes...)
	unsized[0].Unknown, unsized[0].Bytes = "the media store holds no size for image dvd", 0
	row = diskRow(t, mustCheck(t, writesBudget(facts), []capacity.Allocation{allocation}, unsized))
	if row.Status != capacity.Unknown || row.Reason != unsized[0].Unknown {
		t.Fatalf("an unsized write authorized the budget: %+v", row)
	}
	if _, err := writesBudget(facts).Check(context.Background(), []capacity.Allocation{allocation}, []capacity.Write{{Label: "x", Host: "host", Path: "/p", Bytes: -1}}, false); err == nil {
		t.Fatal("a negative write was accepted")
	}
	row = diskRow(t, mustCheckDry(t, writesBudget(facts), []capacity.Allocation{allocation}, writes))
	if row.Status != capacity.Unknown || row.Capacity.Required != 601 {
		t.Fatalf("a dry run observed writes: %+v", row)
	}
}

func TestWritesWithoutGuestsHaveOneDiskBudgetPerHostAndFilesystem(t *testing.T) {
	writes := []capacity.Write{
		{Label: "package tree", Host: "publisher", Path: "/served/tree", Bytes: 600},
		{Label: "installer image", Host: "publisher", Path: "/served/iso", Bytes: 400},
		{Label: "installer image", Host: "publisher", Path: "/separate/iso", Bytes: 1001},
		{Label: "mirror upload", Host: "mirror", Path: "/served/tree", Unknown: "the upload has no recorded size"},
		{Label: "mirror upload", Host: "unreachable", Path: "/absent", Bytes: 10},
	}
	facts := pathFacts{"/served/tree": "shared", "/served/iso": "shared", "/separate/iso": "separate"}
	checks := mustCheck(t, writesBudget(facts), nil, writes)
	if len(checks) != 4 {
		t.Fatalf("got %d checks for four disk destinations: %+v", len(checks), checks)
	}
	for _, expected := range []struct {
		target   string
		status   string
		required int64
		deficit  int64
		reason   string
	}{
		{"publisher:/served/tree", capacity.Passed, 1000, 0, "installer image 400, package tree 600"},
		{"publisher:/separate/iso", capacity.Failed, 1001, 1, "installer image 1001"},
		{"mirror:/served/tree", capacity.Unknown, 0, 0, "the upload has no recorded size"},
		{"unreachable:/absent", capacity.Unknown, 10, 0, "the filesystem the mirror upload at /absent lands on could not be observed"},
	} {
		index := slices.IndexFunc(checks, func(row capacity.Check) bool { return row.Target == expected.target })
		if index < 0 {
			t.Fatalf("missing %s: %+v", expected.target, checks)
		}
		row := checks[index]
		if row.ID != "capacity.disk" || row.Status != expected.status || row.Capacity.Required != expected.required ||
			row.Capacity.Deficit != expected.deficit || row.Capacity.Reserve != 0 || !strings.Contains(row.Reason, expected.reason) {
			t.Fatalf("%s: got %+v with %+v", expected.target, row, row.Capacity)
		}
	}
}

func TestUnobservedWriteMakesAllItsHostDiskChecksUnknownInEitherOrder(t *testing.T) {
	writes := []capacity.Write{
		{Label: "installer image", Host: "publisher", Path: "/unreadable", Bytes: 500},
		{Label: "installer image", Host: "publisher", Path: "/served/iso", Bytes: 1200},
	}
	budget := writesBudget(pathFacts{"/served/iso": "known"})
	for _, order := range [][]capacity.Write{writes, {writes[1], writes[0]}} {
		rows := mustCheck(t, budget, nil, order)
		if len(rows) != 2 {
			t.Fatalf("expected two disk checks, got %+v", rows)
		}
		for _, row := range rows {
			if row.Status != capacity.Unknown || !strings.Contains(row.Reason, "/unreadable") {
				t.Fatalf("%s failed to account for the unobserved write: %+v", row.Target, row)
			}
		}
	}
}

func mustCheck(t *testing.T, budget capacity.Budget, allocations []capacity.Allocation, writes []capacity.Write) []capacity.Check {
	t.Helper()
	checks, err := budget.Check(context.Background(), allocations, writes, false)
	if err != nil {
		t.Fatal(err)
	}
	return checks
}

func mustCheckDry(t *testing.T, budget capacity.Budget, allocations []capacity.Allocation, writes []capacity.Write) []capacity.Check {
	t.Helper()
	checks, err := budget.Check(context.Background(), allocations, writes, true)
	if err != nil {
		t.Fatal(err)
	}
	return checks
}

type completion map[string]bool

func (c completion) Ownership(context.Context, string) (map[string]machine.OwnershipState, error) {
	return nil, nil
}

func (c completion) Completed(_ context.Context, contextName, kind, implementation, object string) (bool, error) {
	return c[contextName+"/"+kind+"/"+implementation+"/"+object], nil
}

func TestPendingWritesAskTheBlockByItsImplementation(t *testing.T) {
	var asked []string
	projector := capacity.WriteProjector(func(_ context.Context, _ api.Catalog, _ string, _ []capacity.Allocation, pending capacity.Unfinished) ([]capacity.Write, error) {
		for _, implementation := range []string{"install", "firewall"} {
			if waiting, err := pending("Machine", implementation, "m"); err != nil || waiting {
				asked = append(asked, implementation)
			}
		}
		return nil, nil
	})
	if _, err := capacity.PendingWrites(context.Background(), projector, completion{"lab/Machine/install/m": true}, api.Catalog{}, "lab", nil); err != nil || strings.Join(asked, ",") != "firewall" {
		t.Fatalf("pending %v, %v", asked, err)
	}
	asked = nil
	if _, err := capacity.PendingWrites(context.Background(), projector, nil, api.Catalog{}, "lab", nil); err != nil || strings.Join(asked, ",") != "install,firewall" {
		t.Fatalf("without ownership, pending %v, %v", asked, err)
	}
	if writes, err := capacity.PendingWrites(context.Background(), nil, completion{}, api.Catalog{}, "lab", nil); writes != nil || err != nil {
		t.Fatal("a missing projector projected writes")
	}
}
