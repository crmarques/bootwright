package architecture_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const registrationWritesSpec = "specs/state-reconciliation.md"

// registrationKillPoint is one kill point a registration row names, spelled
// as the kill ledger keys it: <journey>/<write>#<occurrence>.
var registrationKillPoint = regexp.MustCompile("`([a-z-]+)/([^`]+#[0-9]+)`")

// backticked is one backticked span of a row's Write cell.
var backticked = regexp.MustCompile("`([^`]+)`")

// TestEveryRegistrationWriteRowNamesAKillPoint holds every row of the state
// owner's registration write tables to the kill harness: each names at least
// one kill point, each it names is a point its journey reaches in
// kill-points.golden, and the write its journey makes just before that point
// is one the row names, so the point judges what a crash after the row's write
// leaves. A planted made-up point, and a row naming its own write, must fail.
func TestEveryRegistrationWriteRowNamesAKillPoint(t *testing.T) {
	root := filepath.Join("..", "..")
	spec, err := os.ReadFile(filepath.Join(root, registrationWritesSpec))
	if err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile(filepath.Join(root, killPointsGolden))
	if err != nil {
		t.Fatal(err)
	}
	points := journeyPoints(string(golden))
	violations, rows := registrationWriteViolations(string(spec), points)
	for _, violation := range violations {
		t.Error(violation)
	}
	if rows == 0 {
		t.Fatal("the registration write tables have no row")
	}
	planted := strings.Replace(string(spec), "`a/replace index.json#1`", "`a/replace made-up.json#1`", 1)
	if planted == string(spec) {
		t.Fatal("the fresh apply table names no a/replace index.json#1 to plant over")
	}
	if found, _ := registrationWriteViolations(planted, points); len(found) == 0 {
		t.Fatal("a planted made-up kill point passes")
	}
	own := strings.Replace(string(spec), "`a/ensure <op>#2`", "`a/replace index.json#1`", 1)
	if own == string(spec) {
		t.Fatal("the fresh apply table names no a/ensure <op>#2 to plant over")
	}
	if found, _ := registrationWriteViolations(own, points); len(found) == 0 {
		t.Fatal("a row naming its own write as its kill point passes")
	}
}

// occurrence is the "#<n>" suffix of a kill point.
var occurrence = regexp.MustCompile(`#[0-9]+$`)

// journeyPoints reads kill-points.golden into each journey's points, each
// mapped to the write just before it, without its occurrence; a journey's
// first point maps to the empty string.
func journeyPoints(golden string) map[string]map[string]string {
	points := map[string]map[string]string{}
	var journey, previous string
	for _, line := range strings.Split(golden, "\n") {
		if point, indented := strings.CutPrefix(line, "  "); indented {
			points[journey][point] = previous
			previous = occurrence.ReplaceAllString(point, "")
		} else if line != "" {
			journey, previous = line, ""
			points[journey] = map[string]string{}
		}
	}
	return points
}

// registrationWriteViolations names every table row under Registration
// writes whose kill-point cell names no point, a point its journey does not
// reach, or one its journey does not reach right after a write the row's
// Write cell names, and counts the rows it read.
func registrationWriteViolations(spec string, points map[string]map[string]string) ([]string, int) {
	_, section, found := strings.Cut(spec, "\n### Registration writes\n")
	if !found {
		return []string{registrationWritesSpec + " has no Registration writes section"}, 0
	}
	section, _, _ = strings.Cut(section, "\n## ")
	section, _, _ = strings.Cut(section, "\n### ")
	var violations []string
	rows := 0
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| Step ") || strings.HasPrefix(line, "| ---") {
			continue
		}
		rows++
		cells := strings.Split(strings.Trim(line, "|"), "|")
		last := cells[len(cells)-1]
		writes := map[string]bool{}
		if len(cells) > 2 {
			for _, write := range backticked.FindAllStringSubmatch(cells[1], -1) {
				writes[write[1]] = true
			}
		}
		named := registrationKillPoint.FindAllStringSubmatch(last, -1)
		if len(named) == 0 {
			violations = append(violations, fmt.Sprintf("row %q names no kill point", line))
		}
		for _, match := range named {
			before, listed := points[match[1]][match[2]]
			switch {
			case !listed:
				violations = append(violations, fmt.Sprintf("row %q names %s/%s, which kill-points.golden does not list", line, match[1], match[2]))
			case !writes[before]:
				violations = append(violations, fmt.Sprintf("row %q names %s/%s, which follows %q, a write the row does not name", line, match[1], match[2], before))
			}
		}
	}
	return violations, rows
}
