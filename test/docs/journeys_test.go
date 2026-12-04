package docs_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	e2eReadmePath     = "e2e/README.md"
	drillsHeading     = "## Drills"
	drillsHeader      = "| Drill | Target block | Interruption | Read-back |"
	profileCaseHeader = "E2E case"
	noProfileHeading  = "## Cases and profiles"
	noE2ECase         = "no e2e case"
)

var (
	drillBlockID    = regexp.MustCompile("`([a-z0-9][a-z0-9-]*)`")
	profileCaseLink = regexp.MustCompile(`^\[([a-z0-9-]+)\]\(\.\./e2e/([a-z0-9-]+)/runbook\.md\)$`)
	readmeCaseLink  = regexp.MustCompile(`^\[([a-z0-9-]+)\]\(([a-z0-9-]+)/runbook\.md\)$`)
)

func journeyFindings(sources map[string]string) []string {
	var findings []string
	report := func(file string, line int, format string, args ...any) {
		findings = append(findings, fmt.Sprintf("%s:%d: %s", file, line, fmt.Sprintf(format, args...)))
	}
	cases := e2eCaseNames(sources)
	for _, name := range cases {
		file := "e2e/" + name + "/runbook.md"
		lines := strings.Split(sources[file], "\n")
		start := slices.Index(lines, drillsHeading)
		if start < 0 || slices.Contains(lines[start+1:], drillsHeading) {
			report(file, 0, "the runbook holds no single %q section", drillsHeading)
			continue
		}
		end := len(lines)
		for index := start + 1; index < len(lines); index++ {
			if strings.HasPrefix(lines[index], "## ") {
				end = index
				break
			}
		}
		body := lines[start+1 : end]
		if slices.ContainsFunc(body, func(line string) bool { return strings.HasPrefix(line, "None: ") }) {
			continue
		}
		at := slices.Index(body, drillsHeader)
		if at < 0 || at+1 >= len(body) || body[at+1] != milestoneSeparator(4) {
			report(file, start+1, "the Drills section holds neither a %q table nor a line starting %q", drillsHeader, "None: ")
			continue
		}
		rows := 0
		for index := at + 2; index < len(body) && strings.HasPrefix(body[index], "|"); index++ {
			rows++
			cells, _ := milestoneCells(body[index])
			where := start + 1 + at + 2 + (index - at - 2) + 1
			if len(cells) != 4 || slices.Contains(cells, "") {
				report(file, where, "a drill row holds %d cells, all required", len(cells))
				continue
			}
			targets := drillBlockID.FindAllStringSubmatch(cells[1], -1)
			if len(targets) == 0 {
				report(file, where, "the drill %q names no target block", cells[0])
			}
			for _, target := range targets {
				if !strings.Contains(cells[3], "`"+target[1]+"`") {
					report(file, where, "the read-back of the drill %q does not name its target block %s", cells[0], target[1])
				}
			}
		}
		if rows == 0 {
			report(file, start+1, "the Drills table holds no row")
		}
	}
	linked := map[string][]string{}
	for _, table := range coverageProfileTables {
		lines := strings.Split(sources[table.path], "\n")
		heading := slices.Index(lines, table.heading)
		if heading < 0 {
			continue
		}
		header := ""
		for _, line := range lines[heading+1:] {
			if strings.HasPrefix(line, "|") {
				header = line
				break
			}
		}
		headerCells, _ := milestoneCells(header)
		if len(headerCells) == 0 || headerCells[len(headerCells)-1] != profileCaseHeader {
			report(table.path, heading+1, "the profile table does not end in the %q column", profileCaseHeader)
			continue
		}
		for _, row := range profileRows(sources, table.path, table.heading) {
			cell := row.cells[len(row.cells)-1]
			if strings.HasPrefix(cell, noE2ECase) {
				continue
			}
			match := profileCaseLink.FindStringSubmatch(cell)
			if match == nil || match[1] != match[2] || !slices.Contains(cases, match[1]) {
				report(table.path, row.line, "the %s cell %q is neither one e2e case link nor %q", profileCaseHeader, cell, noE2ECase)
				continue
			}
			linked[match[1]] = append(linked[match[1]], table.path+":"+row.cells[0])
		}
	}
	readme := strings.Split(sources[e2eReadmePath], "\n")
	if start := slices.Index(readme, noProfileHeading); start >= 0 {
		for _, line := range readme[start+1:] {
			if strings.HasPrefix(line, "## ") {
				break
			}
			if !strings.HasPrefix(line, "| [") {
				continue
			}
			cells, _ := milestoneCells(line)
			if match := readmeCaseLink.FindStringSubmatch(cells[0]); match != nil && match[1] == match[2] {
				linked[match[1]] = append(linked[match[1]], e2eReadmePath)
			}
		}
	}
	for _, name := range cases {
		if places := linked[name]; len(places) != 1 {
			report(e2eReadmePath, 0, "the case %s is linked from %d profile rows (%s), want exactly 1", name, len(places), strings.Join(places, ", "))
		}
	}
	return findings
}

func journeyFixture() map[string]string {
	runbook := func(drills string) string { return "# case\n\n## Drills\n\n" + drills + "\n## 1. Run\n" }
	table := drillsHeader + "\n" + milestoneSeparator(4) + "\n| Drill | `cluster-install-a` | Ctrl-C | entry `cluster-install-a` reads `unknown` |\n"
	return map[string]string{
		"e2e/a/runbook.md":       runbook(table),
		"e2e/b/runbook.md":       runbook("None: no deliberate drill.\n"),
		"e2e/c/runbook.md":       runbook(table),
		"specs/ceph-coverage.md": "# Ceph\n\n### Profile catalog\n\n| Profile | E2E case |\n| --- | --- |\n| P1 pools | no e2e case |\n| P5 host | [a](../e2e/a/runbook.md) |\n",
		e2eReadmePath:            "# e2e\n\n## Cases and profiles\n\n| Case | Why |\n| --- | --- |\n| [b](b/runbook.md) | a |\n| [c](c/runbook.md) | b |\n",
	}
}

func TestDocsE2EJourneyCheckFindsEachViolation(t *testing.T) {
	const (
		a      = "e2e/a/runbook.md"
		ceph   = "specs/ceph-coverage.md"
		readme = e2eReadmePath
	)
	cases := []struct {
		name  string
		edits []milestoneEdit
		want  string
	}{
		{"the fixture agrees", nil, ""},
		{"a case with no profile link and no reason",
			[]milestoneEdit{milestoneReplace(readme, "| [c](c/runbook.md) | b |\n", "")},
			"the case c is linked from 0 profile rows"},
		{"a case linked from a profile row and the table",
			[]milestoneEdit{milestoneReplace(readme, "| [c](c/runbook.md) | b |\n", "| [c](c/runbook.md) | b |\n| [a](a/runbook.md) | x |\n")},
			"the case a is linked from 2 profile rows"},
		{"a profile row that names neither a case nor none",
			[]milestoneEdit{milestoneReplace(ceph, "| P1 pools | no e2e case |", "| P1 pools | later |")},
			`the E2E case cell "later" is neither one e2e case link nor "no e2e case"`},
		{"a profile row linking a case that does not exist",
			[]milestoneEdit{milestoneReplace(ceph, "| P1 pools | no e2e case |", "| P1 pools | [z](../e2e/z/runbook.md) |")},
			`the E2E case cell "[z](../e2e/z/runbook.md)"`},
		{"a profile table without the case column",
			[]milestoneEdit{milestoneReplace(ceph, "| Profile | E2E case |", "| Profile | Example |")},
			`does not end in the "E2E case" column`},
		{"a runbook with no Drills section",
			[]milestoneEdit{milestoneReplace(a, "## Drills", "## Notes")},
			`the runbook holds no single "## Drills" section`},
		{"a drill whose read-back does not name its target block",
			[]milestoneEdit{milestoneReplace(a, "entry `cluster-install-a` reads", "the entry reads")},
			"the read-back of the drill \"Drill\" does not name its target block cluster-install-a"},
		{"a drill with a missing cell",
			[]milestoneEdit{milestoneReplace(a, "| Drill | `cluster-install-a` | Ctrl-C |", "| Drill | `cluster-install-a` |  |")},
			"a drill row holds 4 cells, all required"},
		{"a Drills table without a row",
			[]milestoneEdit{milestoneReplace(a, "| Drill | `cluster-install-a` | Ctrl-C | entry `cluster-install-a` reads `unknown` |\n", "")},
			"the Drills table holds no row"},
		{"a Drills section of prose",
			[]milestoneEdit{milestoneReplace(a, drillsHeader, "Prose.")},
			`holds neither a "| Drill | Target block | Interruption | Read-back |" table`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sources := journeyFixture()
			for _, edit := range tc.edits {
				edit(t, sources)
			}
			findings := journeyFindings(sources)
			if tc.want == "" {
				if len(findings) != 0 {
					t.Fatalf("findings on an agreeing fixture:\n%s", strings.Join(findings, "\n"))
				}
				return
			}
			if !slices.ContainsFunc(findings, func(finding string) bool { return strings.Contains(finding, tc.want) }) {
				t.Fatalf("no finding contains %q; findings:\n%s", tc.want, strings.Join(findings, "\n"))
			}
		})
	}
}

func TestDocsEveryE2ECaseHoldsItsDrillsAndItsProfileLink(t *testing.T) {
	sources, err := milestoneSources("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range journeyFindings(sources) {
		t.Error(finding)
	}
}
