package contextguard

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const evidenceStatesSpec = "../../../specs/state-reconciliation.md"

// TestTheEvidenceStatesTableMatchesTheGuard holds the state owner's table of
// evidence states to the guard: every operation and ownership pair has one
// row, and its Update and Dispose cells are the guard's verdict on that
// pair's canonical record. A planted wrong cell must fail.
func TestTheEvidenceStatesTableMatchesTheGuard(t *testing.T) {
	data, err := os.ReadFile(evidenceStatesSpec)
	if err != nil {
		t.Fatal(err)
	}
	spec := string(data)
	for _, violation := range evidenceStatesViolations(spec) {
		t.Error(violation)
	}
	row := "| `failed` | `retained` |"
	start := strings.Index(spec, row)
	if start < 0 {
		t.Fatalf("the table has no row %s", row)
	}
	line := spec[start : start+strings.Index(spec[start:], "\n")]
	planted := strings.Replace(spec, line, strings.Replace(line, "| no | no |", "| yes | no |", 1), 1)
	if planted == spec || len(evidenceStatesViolations(planted)) == 0 {
		t.Fatal("a planted Update cell the guard refuses passes")
	}
}

func evidenceStatesViolations(spec string) []string {
	_, section, found := strings.Cut(spec, "\n### Evidence states\n")
	if !found {
		return []string{"specs/state-reconciliation.md has no Evidence states section"}
	}
	section, _, _ = strings.Cut(section, "\n#")
	var violations []string
	seen := map[reconciliation.Evidence]bool{}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.Trim(strings.TrimSpace(cells[i]), "`")
		}
		if cells[0] == "operation" {
			continue
		}
		if len(cells) != 6 {
			violations = append(violations, fmt.Sprintf("row %q does not have six cells", line))
			continue
		}
		evidence := reconciliation.Evidence{Operation: reconciliation.MutationOperation(cells[0]), Ownership: reconciliation.MutationOwnership(cells[1])}
		data, err := mutationRecord(evidence)
		if err != nil || seen[evidence] {
			violations = append(violations, fmt.Sprintf("row %q names no state, or one named before", line))
			continue
		}
		seen[evidence] = true
		disposition, err := (Guard{}).Check(context.Background(), data, nil)
		if err != nil {
			violations = append(violations, fmt.Sprintf("the guard refuses %s and %s: %v", cells[0], cells[1], err))
			continue
		}
		verdict := func(allowed bool) string {
			if allowed {
				return "yes"
			}
			return "no"
		}
		if cells[3] != verdict(disposition.Update) || cells[4] != verdict(disposition.Dispose) {
			violations = append(violations, fmt.Sprintf("%s and %s: the table says Update %s, Dispose %s; the guard says %s, %s",
				cells[0], cells[1], cells[3], cells[4], verdict(disposition.Update), verdict(disposition.Dispose)))
		}
	}
	for _, operation := range []reconciliation.MutationOperation{reconciliation.MutationNone, reconciliation.MutationPending, reconciliation.MutationFailed, reconciliation.MutationUnknown, reconciliation.MutationApplied} {
		for _, ownership := range []reconciliation.MutationOwnership{reconciliation.OwnershipNone, reconciliation.OwnershipRetained} {
			if !seen[reconciliation.Evidence{Operation: operation, Ownership: ownership}] {
				violations = append(violations, fmt.Sprintf("the table has no row for %s and %s", operation, ownership))
			}
		}
	}
	return violations
}
