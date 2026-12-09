package operationstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func journalAdmission() JournalAdmission {
	return JournalAdmission{
		Verb:          "destroy",
		Actor:         JournalActor{UID: 1234, Login: "operator"},
		Authorization: []JournalAuthorization{{Kind: "abandon", Target: "example-host"}},
		Confirmation:  "interactive",
	}
}

type countingEntropy struct{ next byte }

func (c *countingEntropy) Read(p []byte) (int, error) {
	for i := range p {
		c.next++
		p[i] = c.next
	}
	return len(p), nil
}

func testJournal(area Area) Journal {
	writer := testBuild.Executable
	writer.Modified = true
	journal := NewJournal(area, fixedClock()).Writing(writer, (&countingEntropy{}).Read)
	return journal
}

func TestContextJournalClosesASeparateExclusiveSlot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	first, err := journal.Admit(ctx, journalAdmission())
	if err != nil || first.Sequence() != 1 {
		t.Fatalf("first admission = %d, %v", first.Sequence(), err)
	}
	original := bytes.Clone(area.files[journalPath(1)])
	second, err := journal.Admit(ctx, journalAdmission())
	if err != nil || second.Sequence() != 2 {
		t.Fatalf("second admission = %d, %v", second.Sequence(), err)
	}
	if err := journal.Finish(ctx, second, InvocationSucceeded); err != nil {
		t.Fatal(err)
	}
	if err := journal.Finish(ctx, second, InvocationFailed); err == nil {
		t.Fatal("a second terminal publication replaced the admitted outcome")
	}
	oldest, receipts, err := journal.Receipts(ctx)
	if err != nil || oldest != 1 || len(receipts) != 2 {
		t.Fatalf("retained window = %d, %+v, %v", oldest, receipts, err)
	}
	if !receipts[0].Interrupted || receipts[0].Outcome != InvocationOpen ||
		receipts[1].Interrupted || receipts[1].Outcome != InvocationSucceeded ||
		receipts[1].Admission.Actor.Login != "operator" ||
		receipts[1].Admission.Authorization[0].Target != "example-host" ||
		!bytes.Equal(original, area.files[journalPath(1)]) {
		t.Fatalf("the interrupted receipt, actor, authorization or terminal is wrong: %+v", receipts)
	}
}

// Equal admissions at the same time differ by their nonces, and a short draw
// admits nothing.
func TestContextJournalAdmissionsCarryDistinctNonces(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	for range 2 {
		if _, err := journal.Admit(ctx, journalAdmission()); err != nil {
			t.Fatal(err)
		}
	}
	var first, second journalEvent
	if err := decode(area.files[journalPath(1)], MaxJournalRecordBytes, &first); err != nil {
		t.Fatal(err)
	}
	if err := decode(area.files[journalPath(3)], MaxJournalRecordBytes, &second); err != nil {
		t.Fatal(err)
	}
	if first.Nonce == second.Nonce {
		t.Fatalf("two admissions share nonce %s", first.Nonce)
	}
	short := NewJournal(area, fixedClock()).Writing(testBuild.Executable, func(p []byte) (int, error) { return len(p) - 1, nil })
	if _, err := short.Admit(ctx, journalAdmission()); err == nil || area.files[journalPath(5)] != nil {
		t.Fatalf("a short nonce draw admitted a command: %v", err)
	}
}

func TestContextJournalWillNotCloseAReplacementInTheSameSlot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	first, err := journal.Admit(ctx, journalAdmission())
	if err != nil {
		t.Fatal(err)
	}
	admission := bytes.Clone(area.files[journalPath(1)])
	delete(area.files, journalPath(1))
	delete(area.files, journalHorizonPath)
	second, err := journal.Admit(ctx, journalAdmission())
	if err != nil || first.Sequence() != second.Sequence() {
		t.Fatalf("the test did not reuse the lost slot: %v", err)
	}
	if err := journal.Finish(ctx, first, InvocationFailed); err == nil || area.files[journalPath(2)] != nil {
		t.Fatalf("the old ticket closed a different admission: %v", err)
	}
	if err := journal.Finish(ctx, second, InvocationSucceeded); err != nil {
		t.Fatal(err)
	}
	area.files[journalPath(1)] = admission
	if _, _, err := journal.Receipts(ctx); err == nil {
		t.Fatal("a terminal event for another admission appeared in history")
	}
}

func TestContextJournalRetainsOnlyItsRollingWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	const invocations = 5000
	var compacted JournalTicket
	for i := 1; i <= invocations; i++ {
		ticket, err := journal.Admit(ctx, journalAdmission())
		if err != nil || ticket.Sequence() != i {
			t.Fatalf("admission %d = %d, %v", i, ticket.Sequence(), err)
		}
		if i == 1 {
			compacted = ticket
		}
		if err := journal.Finish(ctx, ticket, InvocationSucceeded); err != nil {
			t.Fatalf("finish %d: %v", i, err)
		}
	}
	oldest, receipts, err := journal.Receipts(ctx)
	if err != nil || oldest != invocations-journalWindow+1 || len(receipts) != journalWindow ||
		receipts[len(receipts)-1].Sequence != invocations || len(area.files) != 2*journalWindow+1 {
		t.Fatalf("oldest = %d, retained receipts = %d, files = %d, %v", oldest, len(receipts), len(area.files), err)
	}
	if err := journal.Finish(ctx, compacted, InvocationFailed); err == nil {
		t.Fatal("closed a compacted invocation")
	}
}

func TestContextJournalResumesAnInterruptedTrim(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	for i := 1; i <= journalWindow; i++ {
		if _, err := journal.Admit(ctx, journalAdmission()); err != nil {
			t.Fatal(err)
		}
	}
	interrupted := errors.New("interrupted after the new horizon")
	area.fail["unlink "+journalPath(1)] = interrupted
	ticket, err := journal.Admit(ctx, journalAdmission())
	if ticket.Sequence() != 0 || !errors.Is(err, interrupted) {
		t.Fatalf("trim reported %d, %v", ticket.Sequence(), err)
	}
	delete(area.fail, "unlink "+journalPath(1))
	if _, stillPresent := area.files[journalPath(1)]; !stillPresent {
		t.Fatal("the test did not cut before deleting the compacted event")
	}
	oldest, receipts, err := journal.Receipts(ctx)
	if err != nil || oldest != 2 || len(receipts) != journalWindow-1 {
		t.Fatalf("interrupted trim retained the wrong window: %d, %d, %v", oldest, len(receipts), err)
	}
	// A prior rename can also be visible before its directory sync. A
	// retry must prove that exact horizon durably before touching slot 1.
	notDurable := errors.New("horizon directory has not synced")
	area.fail["replace "+journalHorizonPath] = notDurable
	if _, err := journal.Admit(ctx, journalAdmission()); !errors.Is(err, notDurable) {
		t.Fatalf("retry did not re-prove the horizon: %v", err)
	}
	if _, stillPresent := area.files[journalPath(1)]; !stillPresent {
		t.Fatal("retry removed an event before proving its horizon durable")
	}
	delete(area.fail, "replace "+journalHorizonPath)
	if ticket, err := journal.Admit(ctx, journalAdmission()); err != nil || ticket.Sequence() != journalWindow+1 {
		t.Fatalf("retry returned %d, %v", ticket.Sequence(), err)
	}
	if _, stillPresent := area.files[journalPath(1)]; stillPresent {
		t.Fatal("retry did not finish deleting the compacted event")
	}
	delete(area.files, journalPath(3))
	if _, _, err := journal.Receipts(ctx); err == nil {
		t.Fatal("a missing retained event was treated as a compacted event")
	}
}

func TestContextJournalRefusesAuthorizationValues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	admission := journalAdmission()
	for _, invalid := range []JournalAuthorization{
		{Kind: "data-loss=" + strings.Repeat("b", 64)},
		{Kind: "data-loss", Target: strings.Repeat("b", 64)},
		{Kind: "erase", Target: "example-host:metadata-clear"},
		{Kind: "abandon"},
	} {
		admission.Authorization = []JournalAuthorization{invalid}
		if _, err := journal.Admit(ctx, admission); err == nil || len(area.files) != 0 {
			t.Fatalf("journal accepted non-projected authorization %+v", invalid)
		}
	}
}

func TestContextJournalKeepsALargeScopeWithoutTruncation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	journal := testJournal(emptyArea())
	admission := journalAdmission()
	admission.Authorization = nil
	for i := range reconciliation.MaxBlocks {
		name := fmt.Sprintf("node-%03d-%s", i, strings.Repeat("x", 54))
		admission.Scope.Machines = append(admission.Scope.Machines, name)
		admission.Authorization = append(admission.Authorization, JournalAuthorization{Kind: "unregistered", Target: name})
	}
	admission.Authorization = append(admission.Authorization, JournalAuthorization{Kind: "rebind", Target: "disk-pin"})
	if _, err := journal.Admit(ctx, admission); err != nil {
		t.Fatal(err)
	}
	_, receipts, err := journal.Receipts(ctx)
	if err != nil || len(receipts) != 1 || len(receipts[0].Admission.Scope.Machines) != reconciliation.MaxBlocks ||
		len(receipts[0].Admission.Authorization) != reconciliation.MaxBlocks+1 {
		t.Fatalf("bounded read lost targets or authorization, receipts=%d, err=%v", len(receipts), err)
	}
}

// Each journal write is a kill point: a crash after an admission leaves it
// open, read as interrupted once a later one exists; a crash at the horizon
// leaves the retained window whole; a crash after the trim and before the
// admission leaves no gap, and the next admission takes the next sequence.
func TestAJournalKilledBetweenItsWritesReadsWhatItProves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	killed := errors.New("killed")
	first, err := journal.Admit(ctx, journalAdmission())
	if err != nil {
		t.Fatal(err)
	}
	area.fail["write "+journalPath(2)] = killed
	if err := journal.Finish(ctx, first, InvocationSucceeded); !errors.Is(err, killed) {
		t.Fatalf("finish under a kill = %v", err)
	}
	delete(area.fail, "write "+journalPath(2))
	if _, receipts, err := journal.Receipts(ctx); err != nil || len(receipts) != 1 || receipts[0].Outcome != InvocationOpen || receipts[0].Interrupted {
		t.Fatalf("an open latest admission reads %+v (%v)", receipts, err)
	}
	for range journalWindow - 1 {
		if _, err := journal.Admit(ctx, journalAdmission()); err != nil {
			t.Fatal(err)
		}
	}
	if _, receipts, err := journal.Receipts(ctx); err != nil || !receipts[0].Interrupted || receipts[len(receipts)-1].Interrupted {
		t.Fatalf("the open admission before later ones reads %+v (%v)", receipts[0], err)
	}
	area.fail["replace "+journalHorizonPath] = killed
	if _, err := journal.Admit(ctx, journalAdmission()); !errors.Is(err, killed) {
		t.Fatalf("admission killed at the horizon = %v", err)
	}
	delete(area.fail, "replace "+journalHorizonPath)
	if oldest, receipts, err := journal.Receipts(ctx); err != nil || oldest != 1 || len(receipts) != journalWindow {
		t.Fatalf("the window after a kill at the horizon = %d, %d (%v)", oldest, len(receipts), err)
	}
	area.fail["write "+journalPath(2*journalWindow+1)] = killed
	if _, err := journal.Admit(ctx, journalAdmission()); !errors.Is(err, killed) {
		t.Fatalf("admission killed after its trim = %v", err)
	}
	delete(area.fail, "write "+journalPath(2*journalWindow+1))
	if oldest, receipts, err := journal.Receipts(ctx); err != nil || oldest != 2 || len(receipts) != journalWindow-1 {
		t.Fatalf("the window after a kill between trim and admission = %d, %d (%v)", oldest, len(receipts), err)
	}
	if ticket, err := journal.Admit(ctx, journalAdmission()); err != nil || ticket.Sequence() != journalWindow+1 {
		t.Fatalf("the admission after the kill = %d (%v)", ticket.Sequence(), err)
	}
}

// Concurrent power batches share the lease, so a later one never proves an
// earlier one ended; only a later admission under the exclusive lease does.
func TestAnOpenBatchBesideALaterBatchIsNotInterrupted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	power := JournalAdmission{Verb: "power-on", Actor: JournalActor{UID: 1234, Login: "operator"}, Confirmation: "not-required",
		Scope: JournalScope{Machines: []string{"example-host"}}}
	for range 2 {
		if _, err := journal.Admit(ctx, power); err != nil {
			t.Fatal(err)
		}
	}
	if _, receipts, err := journal.Receipts(ctx); err != nil || receipts[0].Interrupted {
		t.Fatalf("an open batch beside a later batch reads %+v (%v)", receipts, err)
	}
	if _, err := journal.Admit(ctx, journalAdmission()); err != nil {
		t.Fatal(err)
	}
	_, receipts, err := journal.Receipts(ctx)
	if err != nil || !receipts[0].Interrupted || !receipts[1].Interrupted || receipts[2].Interrupted {
		t.Fatalf("the batches before an exclusive admission read %+v (%v)", receipts, err)
	}
}

// An event another build wrote, with a member this build does not know, reads
// as that build's record and names it, never as damage.
func TestAJournalEventOfAnotherBuildNamesThatBuild(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	if _, err := journal.Admit(ctx, journalAdmission()); err != nil {
		t.Fatal(err)
	}
	later := bytes.Replace(area.files[journalPath(1)], []byte(`"version":"devel"`), []byte(`"version":"v9.9.9"`), 1)
	later = bytes.Replace(later, []byte(`"recorded":`), []byte(`"laterMember":true,"recorded":`), 1)
	area.files[journalPath(1)] = later
	_, _, err := journal.Receipts(ctx)
	message := fmt.Sprint(diagnostics.Of(err))
	if !strings.Contains(message, "operations.record-unsupported") || !strings.Contains(message, "v9.9.9") {
		t.Fatalf("an event of another build reads %s", message)
	}
}

// A later build's journal version or verb names that build, never damage.
func TestAJournalOfAnotherVersionOrVerbNamesItsBuild(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, edit := range map[string]struct{ path, from, to, want string }{
		"event version": {journalPath(1), `"version":1`, `"version":2`, "journal event version 2"},
		"verb":          {journalPath(1), `"verb":"destroy"`, `"verb":"power-cycle"`, `verb "power-cycle"`},
		"horizon":       {journalHorizonPath, `"version":1`, `"version":2`, "journal horizon version 2"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			area := emptyArea()
			journal := testJournal(area)
			for range journalWindow + 1 {
				if _, err := journal.Admit(ctx, journalAdmission()); err != nil {
					t.Fatal(err)
				}
			}
			if name != "horizon" {
				edit.path = journalPath(2*journalWindow + 1)
			}
			later := bytes.Replace(area.files[edit.path], []byte(`"version":"devel"`), []byte(`"version":"v9.9.9"`), 1)
			area.files[edit.path] = bytes.Replace(later, []byte(edit.from), []byte(edit.to), 1)
			_, _, err := journal.Receipts(ctx)
			message := fmt.Sprint(diagnostics.Of(err))
			if !strings.Contains(message, "operations.record-unsupported") || !strings.Contains(message, edit.want) || !strings.Contains(message, "v9.9.9") {
				t.Fatalf("a later build's %s reads %s", name, message)
			}
		})
	}
}

// Each event names the one written before it and the head names the last, so
// an altered, removed or latest-lost event is listed, never refused, and a
// later command still admits.
func TestAJournalListsAnAlteredOrRemovedEventAndStillAdmits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := map[string]struct {
		damage func(map[string][]byte)
		want   string
	}{
		"altered": {func(files map[string][]byte) {
			files[journalPath(1)] = []byte(strings.Replace(string(files[journalPath(1)]), `"login":"operator"`, `"login":"intruder"`, 1))
		}, "event-2.json does not follow event-1.json: the earlier event was altered or replaced"},
		"removed": {func(files map[string][]byte) { delete(files, journalPath(3)) }, "command #2 has no admission: event-3.json is missing"},
		"latest":  {func(files map[string][]byte) { delete(files, journalPath(5)) }, "the latest journal event the horizon horizon.json names is missing or altered"},
		"garbage": {func(files map[string][]byte) { files[journalPath(1)] = []byte("{") }, "event-1.json cannot be read"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			area := emptyArea()
			journal := testJournal(area)
			first, err := journal.Admit(ctx, journalAdmission())
			if err != nil {
				t.Fatal(err)
			}
			if err := journal.Finish(ctx, first, InvocationSucceeded); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err := journal.Admit(ctx, journalAdmission()); err != nil {
					t.Fatal(err)
				}
			}
			if view, err := journal.Read(ctx); err != nil || len(view.Contradictions) != 0 {
				t.Fatalf("an intact journal reads contradictions %q (%v)", view.Contradictions, err)
			}
			c.damage(area.files)
			view, err := journal.Read(ctx)
			if err != nil || !slices.ContainsFunc(view.Contradictions, func(found string) bool { return strings.HasPrefix(found, c.want) }) {
				t.Fatalf("the damaged journal reads %q (%v), want %q", view.Contradictions, err, c.want)
			}
			if _, _, err := journal.Receipts(ctx); err == nil {
				t.Fatal("a caller needing an undamaged window read a damaged one")
			}
			if ticket, err := journal.Admit(ctx, journalAdmission()); err != nil || ticket.Sequence() != 4 {
				t.Fatalf("an admission after the damage = %d (%v)", ticket.Sequence(), err)
			}
		})
	}
}

// Compaction keeps the link of each removed event a retained one follows, so a
// long journal whose terminals land out of order still reads unbroken.
func TestACompactedJournalKeepsItsChain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	var open []JournalTicket
	for index := range 3 * journalWindow {
		ticket, err := journal.Admit(ctx, journalAdmission())
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, ticket)
		if index%3 == 2 {
			for _, ticket := range open[:len(open)-1] {
				if err := journal.Finish(ctx, ticket, InvocationSucceeded); err != nil {
					t.Fatal(err)
				}
			}
			open = open[len(open)-1:]
		}
	}
	view, err := journal.Read(ctx)
	if err != nil || len(view.Contradictions) != 0 || view.Oldest != 2*journalWindow+1 {
		t.Fatalf("a compacted journal reads oldest %d, contradictions %q (%v)", view.Oldest, view.Contradictions, err)
	}
}
