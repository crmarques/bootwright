package diagnostics

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestAStopFiresWithItsClassesAndRemedy(t *testing.T) {
	stop := Stop{Code: "runner.deadline", Level: LevelAdapterRun, Certainty: CertaintyUnproved, Cause: CauseDeadline, Recovery: RecoveryRepeat,
		Meaning: "the run reached its deadline", Remedy: "repeat the operation"}
	reported := Of(stop.Fail("the run of block a reached its deadline", ""))
	data, err := json.Marshal(reported)
	want := `[{"severity":"error","code":"runner.deadline","message":"the run of block a reached its deadline","remediation":"repeat the operation","cause":"deadline","recovery":"repeat"}]`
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
