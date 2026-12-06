package diagnostics

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestAStopFiresWithItsClassesAndRemedy(t *testing.T) {
	stop := Stop{Code: "runner.deadline", Level: LevelAdapterRun, Certainty: CertaintyUnproved, Cause: CauseDeadline, Recovery: RecoveryRepeat,
		Meaning: "the run reached its deadline", Remedy: "repeat the operation"}
	reported := Of(stop.Fail("the run of block a reached its deadline", ""))
	data, err := json.Marshal(reported)
	want := `[{"severity":"error","code":"runner.deadline","message":"the run of block a reached its deadline","remediation":"repeat the operation","cause":"deadline","recovery":"repeat","certainty":"unproved"}]`
	if err != nil || string(data) != want {
		t.Fatalf("a stop fires as %s (%v)", data, err)
	}
	if !Unproved(stop.Fail("x", "")) || Unproved(Stop{Certainty: CertaintyPossible}.Fail("x", "")) || Unproved(NewFailure("test.plain", "x", "")) {
		t.Fatal("Unproved does not follow the certainty")
	}
	if named := Of(stop.Fail("x", "do this")); named[0].Remediation != "do this" {
		t.Fatalf("a raiser's remedy was replaced: %+v", named)
	}
}

func TestEveryFailureInAJoinedErrorCountsTowardsItsCertainty(t *testing.T) {
	boundary := Stop{Code: "test.boundary", Certainty: CertaintyPossible, RetryBoundary: "journaled"}.Fail("boundary", "")
	other := Stop{Code: "test.boundary-other", Certainty: CertaintyPossible, RetryBoundary: "journaled"}.Fail("boundary", "")
	possible := Stop{Code: "test.possible", Certainty: CertaintyPossible}.Fail("possible", "")
	unproved := Stop{Code: "test.unproved", Certainty: CertaintyUnproved}.Fail("unproved", "")
	for _, check := range []struct {
		name               string
		err                error
		unproved, boundary bool
	}{
		{"one boundary", boundary, false, true},
		{"two wrapped boundaries", fmt.Errorf("run: %w", errors.Join(boundary, other)), false, true},
		{"a boundary before an unproved stop", errors.Join(boundary, unproved), true, false},
		{"a possible stop before an unproved stop", errors.Join(possible, unproved), true, false},
		{"a boundary beside a plain error", errors.Join(boundary, errors.New("plain")), false, false},
		{"a boundary beside a possible stop that is no boundary", errors.Join(boundary, possible), false, false},
		{"no error", nil, false, false},
	} {
		if Unproved(check.err) != check.unproved || OnlyRetryBoundaries(check.err) != check.boundary {
			t.Errorf("%s: unproved %t, only boundaries %t", check.name, Unproved(check.err), OnlyRetryBoundaries(check.err))
		}
	}
}

func TestOnlyAStopWhoseEveryExitDeletesTheContextIsTerminal(t *testing.T) {
	for _, check := range []struct {
		name     string
		stop     Stop
		terminal bool
	}{
		{"only the context deletion", Stop{Exits: []Exit{{Kind: ExitDeleteContext}}}, true},
		{"a destroy beside the context deletion", Stop{Exits: []Exit{{Kind: ExitDeleteContext}, {Kind: ExitDestroy}}}, false},
		{"an undeclared exit under abandon-context", Stop{Recovery: RecoveryAbandonContext}, true},
		{"an undeclared exit under repeat", Stop{Recovery: RecoveryRepeat}, false},
	} {
		if check.stop.Terminal() != check.terminal {
			t.Errorf("%s: terminal %t", check.name, check.stop.Terminal())
		}
	}
}

// A raised stop carries its declared exits, or the exits its raise site found
// with their arguments, on the diagnostic, and never serializes them.
func TestARaisedStopCarriesItsExitsOnTheDiagnostic(t *testing.T) {
	stop := Stop{Code: "test.exits", Recovery: RecoveryFixThenRepeat, Exits: []Exit{{Kind: ExitFixTarget}, {Kind: ExitRepeat}}}
	declared := Of(stop.Fail("x", ""))
	if len(declared) != 1 || len(declared[0].Exits) != 2 || declared[0].Exits[0].Kind != ExitFixTarget || declared[0].Exits[1].Kind != ExitRepeat {
		t.Fatalf("a raised stop carries %+v", declared)
	}
	found := []Exit{{Kind: ExitFixTarget}, {Kind: ExitStagedDestroy, Args: []string{"--from-stage", "machines"}}}
	err := stop.FailWith("x", "", found)
	found[1].Kind = ExitDestroy
	instance := Of(err)
	if len(instance[0].Exits) != 2 || instance[0].Exits[1].Kind != ExitStagedDestroy || !slices.Equal(instance[0].Exits[1].Args, []string{"--from-stage", "machines"}) {
		t.Fatalf("a raise site's exits arrive as %+v", instance[0].Exits)
	}
	instance[0].Exits[0].Kind = ExitDefect
	if again := Of(err); again[0].Exits[0].Kind != ExitFixTarget {
		t.Fatalf("a reader changed the raised exits: %+v", again[0].Exits)
	}
	if data, err := json.Marshal(instance); err != nil || string(data) != `[{"severity":"error","code":"test.exits","message":"x","recovery":"fix-then-repeat"}]` {
		t.Fatalf("the exits serialize as %s (%v)", data, err)
	}
}

// A raised stop's exits, and each read of them, own their Args: a caller
// that edits one changes neither the stop nor a later read.
func TestARaisedStopsExitArgsAreItsOwn(t *testing.T) {
	stop := Stop{Code: "engine.example", Cause: CauseInput, Recovery: RecoveryChangeInput, Exits: []Exit{{Kind: ExitRun, Verb: "apply", Args: []string{"--context", "lab"}}}}
	err := stop.Fail("message", "")
	Of(err)[0].Exits[0].Args[0] = "edited"
	if again := Of(err)[0].Exits[0].Args[0]; again != "--context" || stop.Exits[0].Args[0] != "--context" {
		t.Fatalf("an edit of a read exit reached the failure (%q) or the stop (%q)", again, stop.Exits[0].Args[0])
	}
}
