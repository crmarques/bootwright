package lifecycle

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// E12-01: an observed diff names the fields the real side moved away from
// what the apply applied as drift, apart from the operator's own edit.
func TestObserveSeparatesDriftFromTheEdit(t *testing.T) {
	t.Parallel()
	f, projecting, _ := observedFixture(t, "alpha", "bravo")
	projecting.answers["alpha"] = imageObservation("v9", reconciliation.EffectCompleted)
	f.publish("rev-77777777777777777777777777777777", "kind: Environment\nedited: true\n", diffState(serverObject("alpha", "v1"), serverObject("bravo", "v2")))
	result := f.observe(t)
	alpha, bravo := objectOf(t, result, api.ArtifactServer, "alpha"), objectOf(t, result, api.ArtifactServer, "bravo")
	if !reflect.DeepEqual(alpha.Real.Drift, []string{"spec.image"}) {
		t.Fatalf("the drifted object names the drift %v: %+v", alpha.Real.Drift, alpha.Real)
	}
	if len(bravo.Real.Drift) != 0 || bravo.Desired == nil || sameObject(bravo.Desired, bravo.Real.Object) {
		t.Fatalf("the edited object reads drift %v, real %+v against %+v", bravo.Real.Drift, bravo.Real.Object, bravo.Desired)
	}
	if records := f.diff(t); len(objectOf(t, records, api.ArtifactServer, "alpha").Real.Drift) != 0 {
		t.Fatal("a records-only diff names drift it never read")
	}
}

// E12-06: over a removal, the header's apply state is the apply's own, not
// the removal's.
func TestTheDiffHeaderNamesTheApplysOwnState(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha", "bravo")
	applied := f.apply(t)
	f.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	_, _ = f.service.Destroy(t.Context(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	operation := f.diff(t).Operation
	if operation.Verb != "destroy" || operation.Apply != applied || operation.ApplyState != "done" || operation.State == operation.ApplyState {
		t.Fatalf("the header reads %+v", operation)
	}
	g := newDiffHarness(t, "alpha")
	g.apply(t)
	if own := g.diff(t).Operation; own.ApplyState != own.State || own.ApplyState != "done" {
		t.Fatalf("an apply's own diff reads %+v", own)
	}
}

// E12-08: a records-only diff re-checks its basis once, reads again when it
// moved, and marks the result when it moved again; it never refuses.
func TestARecordsOnlyDiffRechecksItsBasisOnce(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name         string
		moves, reads int
		checks       int
		warned       bool
	}{
		{"settled", 0, 0, 1, false},
		{"moved once", 1, 1, 2, false},
		{"moved twice", 2, 1, 2, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			reads, checks := 0, 0
			first := diffRead{context: ContextIdentity{Name: "lab"}}
			settled, err := settledDiff(first, func() (diffRead, error) {
				reads++
				return diffRead{context: ContextIdentity{Name: "lab"}}, nil
			}, func(basis) (bool, error) {
				checks++
				return checks <= test.moves, nil
			})
			warned := len(settled.warnings) == 1 && settled.warnings[0].Code == "diff.basis-moving" && settled.warnings[0].Severity == "warning"
			if err != nil || reads != test.reads || checks != test.checks || warned != test.warned || len(settled.warnings) > 1 {
				t.Fatalf("read %d times, checked %d times, warnings %+v, err %v", reads, checks, settled.warnings, err)
			}
		})
	}
	failed := errors.New("unreadable")
	if _, err := settledDiff(diffRead{}, nil, func(basis) (bool, error) { return false, failed }); !errors.Is(err, failed) {
		t.Fatalf("an unreadable basis = %v", err)
	}
	f := newDiffHarness(t, "alpha")
	f.apply(t)
	if result := f.diff(t); len(result.Warnings) != 0 {
		t.Fatalf("a settled context warns %+v", result.Warnings)
	}
}

// Review of WP7.2 step 4 (minor3): drift past the comparison's bound keeps
// real.drift a list of paths and says it is cut short apart.
func TestDriftPastTheBoundStaysAListOfPaths(t *testing.T) {
	t.Parallel()
	var ours, theirs []api.FieldValue
	for index := range desiredstate.DeltaLimit + 10 {
		name := "f" + strconv.Itoa(index)
		ours, theirs = append(ours, api.FieldValue{Name: name, Value: api.StringValue("a")}), append(theirs, api.FieldValue{Name: name, Value: api.StringValue("b")})
	}
	paths, overflow := drift(api.NewObject(api.Network, "n", api.Value{}, api.MapValue(ours...)), api.NewObject(api.Network, "n", api.Value{}, api.MapValue(theirs...)))
	if !overflow || len(paths) == 0 {
		t.Fatalf("drift = %d paths, overflow %v", len(paths), overflow)
	}
	for _, path := range paths {
		if strings.Contains(path, " ") {
			t.Fatalf("drift holds %q, which is no path", path)
		}
	}
}
