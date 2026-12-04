package docs_test

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	acceptanceLedgerPath     = "docs/acceptance.md"
	milestoneGatePrefix      = "**Gate:**"
	milestoneLastUngatedItem = 2222
	journeyRowHeader         = "| Date | Build | Case | Profile | Subject | Drills | Facts | Deviations | Log digest | Accepted by |"
)

var (
	milestoneGateLine  = regexp.MustCompile(`^\*\*Gate:\*\* case ([A-Za-z0-9][A-Za-z0-9-]*); baseline ([0-9a-f]{40}); subject (.+)\.$`)
	milestoneGatePath  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
	milestoneOwedUnder = regexp.MustCompile(`(?i)\bowed under\b`)
	milestoneOwedItem  = regexp.MustCompile(`\[(B[0-9]+)\]\([^)]*#(b[0-9]+)\)`)
	milestoneOwedRow   = regexp.MustCompile(`\]\([^)]*docs/acceptance\.md[^)]*\)`)
	milestoneSentence  = regexp.MustCompile(`\.(\s|$)`)
	milestoneLiveEnv   = regexp.MustCompile(`^\*\*Live acceptance:\*\* environment ([a-z-]+);`)
	journeyBuild       = regexp.MustCompile(`^Commit [0-9a-f]{40}; Source clean$`)
)

var coverageProfileTables = []struct{ path, heading string }{
	{"specs/ceph-coverage.md", "### Profile catalog"},
	{"specs/openshift-coverage.md", "## Acceptance profiles"},
	{"specs/add-on-coverage.md", "## Acceptance profiles"},
}

type profileRow struct {
	page  string
	line  int
	cells []string
}

func milestoneSourcePath(name string) bool {
	if page, _ := path.Match("specs/milestones/*.md", name); page || name == milestoneStatusPath || name == acceptanceLedgerPath {
		return true
	}
	if matched, _ := path.Match("e2e/*/runbook.md", name); matched || name == e2eReadmePath {
		return true
	}
	return slices.ContainsFunc(coverageProfileTables, func(table struct{ path, heading string }) bool { return table.path == name })
}

func profileRows(sources map[string]string, page, heading string) []profileRow {
	lines := strings.Split(sources[page], "\n")
	start := slices.Index(lines, heading)
	if start < 0 {
		return nil
	}
	var rows []profileRow
	position := 0
	for index := start + 1; index < len(lines); index++ {
		line := lines[index]
		if strings.HasPrefix(line, "|") {
			position++
			if position > 2 {
				cells, _ := milestoneCells(line)
				rows = append(rows, profileRow{page: page, line: index + 1, cells: cells})
			}
			continue
		}
		if position > 0 || strings.HasPrefix(line, "#") {
			break
		}
	}
	return rows
}

func e2eCaseNames(sources map[string]string) []string {
	var names []string
	for name := range sources {
		if matched, _ := path.Match("e2e/*/runbook.md", name); matched {
			names = append(names, strings.Split(name, "/")[1])
		}
	}
	slices.Sort(names)
	return names
}

func gateCases(sources map[string]string) map[string]bool {
	cases := map[string]bool{}
	for _, name := range e2eCaseNames(sources) {
		cases[name] = true
	}
	for _, table := range coverageProfileTables {
		for _, row := range profileRows(sources, table.path, table.heading) {
			if fields := strings.Fields(row.cells[0]); len(fields) > 0 {
				cases[fields[0]] = true
			}
		}
	}
	return cases
}

func (c *milestoneCheck) gateLine(file string, lines []string, item milestoneItem, heading int) {
	var gates, live []int
	for index := heading; index < len(lines) && !strings.HasPrefix(lines[index], "#"); index++ {
		switch {
		case strings.HasPrefix(lines[index], milestoneGatePrefix):
			gates = append(gates, index)
		case strings.HasPrefix(lines[index], milestoneLivePrefix):
			live = append(live, index)
		}
	}
	number, _ := strconv.Atoi(strings.TrimPrefix(item.id, "B"))
	required := item.delivery == milestoneAwaiting && number > milestoneLastUngatedItem && len(live) == 1
	if required {
		if match := milestoneLiveEnv.FindStringSubmatch(lines[live[0]]); match == nil || match[1] == "no-live-run" {
			required = false
		}
	}
	if len(gates) == 0 {
		if required {
			c.report(file, item.line, "%s awaits operator acceptance and is numbered above B%d, so it carries one Gate line (docs/acceptance.md, Gate line)", item.id, milestoneLastUngatedItem)
		}
		return
	}
	if len(gates) > 1 {
		c.report(file, gates[1]+1, "%s has %d Gate lines, want 1", item.id, len(gates))
		return
	}
	match := milestoneGateLine.FindStringSubmatch(lines[gates[0]])
	if match == nil {
		c.report(file, gates[0]+1, "%s Gate line %q is not the form docs/acceptance.md states", item.id, lines[gates[0]])
		return
	}
	if !c.cases[match[1]] {
		c.report(file, gates[0]+1, "%s Gate line names case %q, which is no e2e case and no coverage profile", item.id, match[1])
	}
	c.subjectPaths(file, gates[0]+1, item.id+" Gate line", match[3])
}

func (c *milestoneCheck) subjectPaths(file string, line int, owner, subject string) {
	for _, subjectPath := range strings.Split(subject, ", ") {
		if !milestoneGatePath.MatchString(subjectPath) || slices.Contains(strings.Split(subjectPath, "/"), "..") {
			c.report(file, line, "%s subject %q is not a relative repository path", owner, subjectPath)
		}
	}
}

func (c *milestoneCheck) owedSentences() {
	for _, file := range slices.Sorted(mapsKeys(c.sources)) {
		if !milestonePagePath.MatchString(file) && file != milestoneDeliveredPath && file != milestoneBacklogPath {
			continue
		}
		lines := strings.Split(c.sources[file], "\n")
		for start := 0; start < len(lines); {
			if strings.TrimSpace(lines[start]) == "" {
				start++
				continue
			}
			end := start
			for end < len(lines) && strings.TrimSpace(lines[end]) != "" {
				end++
			}
			paragraph := strings.Join(lines[start:end], " ")
			for _, found := range milestoneOwedUnder.FindAllStringIndex(paragraph, -1) {
				rest := paragraph[found[1]:]
				if stop := milestoneSentence.FindStringIndex(rest); stop != nil {
					rest = rest[:stop[0]]
				}
				if !c.linksItemOrRow(rest) {
					c.report(file, start+1, "an owed sentence %q links no item with a row and no ledger row", strings.TrimSpace(paragraph[max(0, found[0]-20):found[1]])+rest)
				}
			}
			start = end
		}
	}
}

func (c *milestoneCheck) linksItemOrRow(text string) bool {
	if milestoneOwedRow.MatchString(text) {
		return true
	}
	for _, match := range milestoneOwedItem.FindAllStringSubmatch(text, -1) {
		if match[1] == strings.ToUpper(match[2]) && len(c.rows[match[1]]) > 0 {
			return true
		}
	}
	return false
}

func (c *milestoneCheck) journeyRows() {
	lines, ok := c.sources[acceptanceLedgerPath]
	if !ok {
		return
	}
	rows := strings.Split(lines, "\n")
	start := slices.Index(rows, journeyRowHeader)
	if start < 0 {
		c.report(acceptanceLedgerPath, 0, "no Journey row table with the header %q", journeyRowHeader)
		return
	}
	if start+1 >= len(rows) || rows[start+1] != milestoneSeparator(10) {
		c.report(acceptanceLedgerPath, start+2, "the Journey row table lacks its separator row")
		return
	}
	for index := start + 2; index < len(rows) && strings.HasPrefix(rows[index], "|"); index++ {
		cells, _ := milestoneCells(rows[index])
		if len(cells) != 10 {
			c.report(acceptanceLedgerPath, index+1, "Journey row has %d cells, want 10", len(cells))
			continue
		}
		if !journeyBuild.MatchString(cells[1]) {
			c.report(acceptanceLedgerPath, index+1, "Journey row Build %q is not `Commit <40-digit id>; Source clean`", cells[1])
		}
		if !c.cases[cells[2]] {
			c.report(acceptanceLedgerPath, index+1, "Journey row names case %q, which is no e2e case and no coverage profile", cells[2])
		}
		c.subjectPaths(acceptanceLedgerPath, index+1, "Journey row", cells[4])
	}
}

func mapsKeys(sources map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for key := range sources {
			if !yield(key) {
				return
			}
		}
	}
}

const (
	gateFixtureCommit  = "0000000000000000000000000000000000000001"
	gateFixtureLine    = "**Gate:** case lab-sno; baseline " + gateFixtureCommit + "; subject internal/reconciliation, ansible/roles/x/tasks/main.yml."
	gateFixtureJourney = "| 2026-12-03 | Commit " + gateFixtureCommit + "; Source clean | lab-sno | none | internal/cli | `cluster-media-sno` interrupted | none | none | Retained locally | Owner: B4, accepted on 2026-12-03 |"
)

func journeyFixtureLedger(rows ...string) string {
	return "# Ledger\n\n## Journey row\n\n" + journeyRowHeader + "\n" + milestoneSeparator(10) + "\n" + strings.Join(rows, "\n") + "\n\n## Next\n"
}

func TestDocsMilestoneCheckFindsEachGateLineViolation(t *testing.T) {
	const (
		m3        = "specs/milestones/m3.md"
		delivered = milestoneDeliveredPath
	)
	withGate := func(line string) milestoneEdit {
		return milestoneReplace(m3, milestoneFixtureLive, milestoneFixtureLive+"\n\n"+line)
	}
	owed := func(sentence string) milestoneEdit {
		return milestoneReplace(delivered, "B3 is in no Items field.", sentence)
	}
	cases := []struct {
		name  string
		edits []milestoneEdit
		want  string
	}{
		{"a well-formed Gate line whose commit resolves nowhere", []milestoneEdit{withGate(gateFixtureLine)}, ""},
		{"a Gate line naming a profile key",
			[]milestoneEdit{withGate(strings.Replace(gateFixtureLine, "case lab-sno", "case P5", 1)),
				milestoneAdd("specs/ceph-coverage.md", "# Ceph\n\n### Profile catalog\n\n| Profile | Example |\n| --- | --- |\n| P5 host variants | [x/](../examples/x/) |\n")}, ""},
		{"a commit id of 39 digits", []milestoneEdit{withGate(strings.Replace(gateFixtureLine, gateFixtureCommit, gateFixtureCommit[1:], 1))},
			"B4 Gate line \"**Gate:** case lab-sno; baseline 000000000000000000000000000000000000001"},
		{"a commit id in capitals", []milestoneEdit{withGate(strings.Replace(gateFixtureLine, gateFixtureCommit, strings.Repeat("A", 40), 1))},
			"B4 Gate line"},
		{"a case that does not exist", []milestoneEdit{withGate(strings.Replace(gateFixtureLine, "case lab-sno", "case lab-nowhere", 1))},
			`B4 Gate line names case "lab-nowhere", which is no e2e case and no coverage profile`},
		{"a subject that climbs out of the tree", []milestoneEdit{withGate(strings.Replace(gateFixtureLine, "internal/reconciliation", "../outside", 1))},
			`B4 Gate line subject "../outside" is not a relative repository path`},
		{"two Gate lines", []milestoneEdit{withGate(gateFixtureLine + "\n\n" + gateFixtureLine)}, "B4 has 2 Gate lines, want 1"},
		{"an item numbered above B2222 awaiting with no Gate line",
			[]milestoneEdit{milestoneReplace(m3, "| [B4](#b4) |", "| [B2223](#b2223) |"), milestoneReplace(m3, "### B4\n", "### B2223\n")},
			"B2223 awaits operator acceptance and is numbered above B2222, so it carries one Gate line"},
		{"an item numbered above B2222 that awaits no live run",
			[]milestoneEdit{milestoneReplace(m3, "| [B4](#b4) |", "| [B2223](#b2223) |"), milestoneReplace(m3, "### B4\n", "### B2223\n"),
				milestoneReplace(m3, "environment libvirt-lab; batch P1; origin backlog", "environment no-live-run; batch P1; origin P1")}, ""},
		{"an owed sentence linking an open item", []milestoneEdit{owed("A run is owed under [B1](m1.md#b1).")}, ""},
		{"an owed sentence wrapped over two lines", []milestoneEdit{owed("A live run is owed\nunder [B1](m1.md#b1). It is next.")}, ""},
		{"an owed sentence linking a ledger row", []milestoneEdit{owed("A run is owed under [the row](../../docs/acceptance.md#ledger).")}, ""},
		{"an owed sentence with no link", []milestoneEdit{owed("A run is owed under the next round.")}, "an owed sentence"},
		{"an owed sentence linking an item with no row", []milestoneEdit{owed("A run is owed under [B99](m1.md#b99).")}, "an owed sentence"},
		{"an owed sentence whose link is in the next sentence", []milestoneEdit{owed("A run is owed under the round. See [B1](m1.md#b1).")}, "an owed sentence"},
		{"a Journey row that agrees", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(gateFixtureJourney))}, ""},
		{"a Journey row with a short build", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(strings.Replace(gateFixtureJourney, gateFixtureCommit, "abc", 1)))},
			"Journey row Build"},
		{"a Journey row naming no case", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(strings.Replace(gateFixtureJourney, "| lab-sno |", "| lab-gone |", 1)))},
			`Journey row names case "lab-gone"`},
		{"a Journey row of nine cells", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(strings.Replace(gateFixtureJourney, "| none | none |", "| none |", 1)))},
			"Journey row has 9 cells, want 10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sources := milestoneFixture()
			for _, edit := range tc.edits {
				edit(t, sources)
			}
			findings := milestoneFindings(sources)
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

func TestDocsAcceptanceLedgerHoldsTheJourneyRowTable(t *testing.T) {
	sources, err := milestoneSources("../..")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sources[acceptanceLedgerPath], "\n"+journeyRowHeader+"\n") {
		t.Fatalf("%s holds no Journey row table with the header %q", acceptanceLedgerPath, journeyRowHeader)
	}
	if len(e2eCaseNames(sources)) == 0 {
		t.Fatal("the sources hold no e2e case runbook")
	}
}
