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
	acceptanceLedgerPath    = "docs/acceptance.md"
	milestoneGatePrefix     = "**Gate:**"
	milestoneGateFirstPhase = 5
	journeyRowHeader        = "| Date | Build | Case | Profile | Subject | Drills | Facts | Deviations | Log digest | Accepted by |"
	journeyFactsHeader      = "| Fact | Implied by | Item |"
)

var (
	milestoneGateLine     = regexp.MustCompile(`^\*\*Gate:\*\* case ([A-Za-z0-9][A-Za-z0-9-]*); baseline ([0-9a-f]{40}); subject (.+)\.$`)
	milestoneGatePath     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
	milestoneOwedUnder    = regexp.MustCompile(`(?i)\bowed under\b`)
	milestoneOwedItem     = regexp.MustCompile(`\[(B[0-9]+)\]\([^)]*#(b[0-9]+)\)`)
	milestoneOwedWord     = regexp.MustCompile(`(?i)\bowed under\b|\bowed\b|\bawaits? (an? )?live (run|check|proof|acceptance)\b`)
	milestoneOwedRow      = regexp.MustCompile(`\]\([^)]*docs/acceptance\.md#(ledger|journey-row)\)`)
	milestoneOwedLive     = regexp.MustCompile(`(?i)\b(live|operator)\b`)
	milestoneCodeSpan     = regexp.MustCompile("`[^`]*`")
	milestoneLinkTarget   = regexp.MustCompile(`\]\([^)]*\)`)
	milestoneAbbreviation = regexp.MustCompile(`(?i)\b(e\.g|i\.e|vs)$`)
	milestoneSentence     = regexp.MustCompile(`\.(\s|$)`)
	milestoneLiveEnv      = regexp.MustCompile(`^\*\*Live acceptance:\*\* environment ([a-z-]+); batch [^;]+; origin (backlog|P[1-9])\.$`)
	journeyDeviations     = regexp.MustCompile("^(none|`[a-z0-9-]+/[a-z0-9-]+`(, `[a-z0-9-]+/[a-z0-9-]+`)*)$")
	journeyBuild          = regexp.MustCompile(`^Commit [0-9a-f]{40}; Source clean$`)
	journeyFactName       = regexp.MustCompile("^`[a-z0-9]+(-[a-z0-9]+)*`$")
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

func profileKeys(sources map[string]string) map[string]bool {
	keys := map[string]bool{}
	for _, table := range coverageProfileTables {
		for _, row := range profileRows(sources, table.path, table.heading) {
			if fields := strings.Fields(row.cells[0]); len(fields) > 0 {
				keys[fields[0]] = true
			}
		}
	}
	return keys
}

func gateCases(sources map[string]string) map[string]bool {
	cases := profileKeys(sources)
	for _, name := range e2eCaseNames(sources) {
		cases[name] = true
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
	required := false
	if item.delivery == milestoneAwaiting && len(live) == 1 {
		if match := milestoneLiveEnv.FindStringSubmatch(lines[live[0]]); match != nil && match[1] != "no-live-run" && match[2] != "backlog" {
			phase, _ := strconv.Atoi(strings.TrimPrefix(match[2], "P"))
			required = phase >= milestoneGateFirstPhase
		}
	}
	if len(gates) == 0 {
		if required {
			c.report(file, item.line, "%s awaits operator acceptance with its origin in phase %d or later, so it carries one Gate line (docs/acceptance.md, Gate line)", item.id, milestoneGateFirstPhase)
		}
		return
	}
	if len(gates) > 1 {
		c.report(file, gates[1]+1, "%s has %d Gate lines, want 1", item.id, len(gates))
		return
	}
	last := gates[0]
	for index := gates[0] + 1; index < len(lines) && !strings.HasPrefix(lines[index], "#"); index++ {
		if strings.TrimSpace(lines[index]) != "" {
			last = index
		}
	}
	if last != gates[0] || (len(live) == 1 && live[0] > gates[0]) {
		c.report(file, gates[0]+1, "%s Gate line does not end its section after the Live acceptance line", item.id)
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
		pattern := milestoneOwedUnder
		switch {
		case file == milestoneDeliveredPath || file == milestoneBacklogPath:
			pattern = milestoneOwedWord
		case !milestonePagePath.MatchString(file):
			continue
		}
		lines := strings.Split(c.sources[file], "\n")
		exempt := awaitingSections(lines)
		for start := 0; start < len(lines); {
			if strings.TrimSpace(lines[start]) == "" {
				start++
				continue
			}
			end := start
			for end < len(lines) && strings.TrimSpace(lines[end]) != "" {
				end++
			}
			if !exempt[start] && !strings.HasPrefix(lines[start], "#") {
				c.owedParagraph(file, start+1, strings.Join(lines[start:end], " "), pattern)
			}
			start = end
		}
	}
}

func awaitingSections(lines []string) map[int]bool {
	exempt := map[int]bool{}
	for start := 0; start < len(lines); start++ {
		if !milestoneItemSection.MatchString(lines[start]) {
			continue
		}
		end := start + 1
		for end < len(lines) && !strings.HasPrefix(lines[end], "#") {
			end++
		}
		if slices.ContainsFunc(lines[start:end], func(line string) bool { return strings.HasPrefix(line, milestoneLivePrefix) }) {
			for index := start; index < end; index++ {
				exempt[index] = true
			}
		}
	}
	return exempt
}

func (c *milestoneCheck) owedParagraph(file string, line int, paragraph string, pattern *regexp.Regexp) {
	masked := milestoneCodeSpan.ReplaceAllStringFunc(paragraph, func(span string) string { return strings.Repeat(" ", len(span)) })
	masked = milestoneLinkTarget.ReplaceAllStringFunc(masked, func(target string) string { return "]" + strings.Repeat(" ", len(target)-1) })
	var boundaries [][2]int
	for _, stop := range milestoneSentence.FindAllStringIndex(masked, -1) {
		if !milestoneAbbreviation.MatchString(masked[:stop[0]]) {
			boundaries = append(boundaries, [2]int{stop[0], stop[1]})
		}
	}
	for _, found := range pattern.FindAllStringIndex(masked, -1) {
		from, to := 0, len(paragraph)
		for _, boundary := range boundaries {
			if boundary[1] <= found[0] {
				from = boundary[1]
			}
			if boundary[0] >= found[1] {
				to = boundary[0]
				break
			}
		}
		if strings.EqualFold(masked[found[0]:found[1]], "owed") && !milestoneOwedLive.MatchString(masked[from:to]) {
			continue
		}
		if !c.linksItemOrRow(paragraph[from:to]) {
			c.report(file, line, "the owed sentence %q links no item with a row and no ledger row (docs/acceptance.md, Gate line)", strings.TrimSpace(paragraph[from:to]))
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

func (c *milestoneCheck) journeyRows(delivered map[string]bool) {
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
	facts := c.caseFacts(delivered)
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
		if cells[3] != "none" && !c.profiles[cells[3]] {
			c.report(acceptanceLedgerPath, index+1, "Journey row Profile %q is neither none nor a coverage profile key", cells[3])
		}
		if cells[6] != "none" {
			c.journeyFacts(index+1, cells[2], cells[6], facts[cells[2]])
		}
		if !journeyDeviations.MatchString(cells[7]) {
			c.report(acceptanceLedgerPath, index+1, "Journey row Deviations %q is neither none nor contractKnownDeviations keys in backticks", cells[7])
		}
		c.subjectPaths(acceptanceLedgerPath, index+1, "Journey row", cells[4])
	}
}

func (c *milestoneCheck) caseFacts(delivered map[string]bool) map[string]map[string]bool {
	facts := map[string]map[string]bool{}
	for _, name := range e2eCaseNames(c.sources) {
		file := "e2e/" + name + "/runbook.md"
		lines := strings.Split(c.sources[file], "\n")
		start, end, found := c.section(file, lines, "## Facts")
		if !found {
			continue
		}
		rows := c.table(file, lines, start, end, journeyFactsHeader)
		if len(rows) == 0 {
			c.report(file, start, "the Facts section holds no facts")
		}
		facts[name] = map[string]bool{}
		for _, row := range rows {
			fact := row.cells[0]
			if !journeyFactName.MatchString(fact) {
				c.report(file, row.line, "Fact %q must be a lowercase name in backticks", fact)
				continue
			}
			if facts[name][fact] {
				c.report(file, row.line, "the Facts section repeats %s", fact)
			}
			if row.cells[1] == "" {
				c.report(file, row.line, "Fact %s needs an observable", fact)
			}
			owner := row.cells[2]
			id := milestoneNamedItem.FindString(owner)
			link := strings.HasPrefix(owner, "["+id+"](") && strings.HasSuffix(owner, ")")
			if id == "" || owner != id && !link || len(c.rows[id]) == 0 && !delivered[id] {
				c.report(file, row.line, "Fact %s names unknown item %q", fact, owner)
			}
			facts[name][fact] = true
		}
	}
	return facts
}

func (c *milestoneCheck) journeyFacts(line int, name, cell string, facts map[string]bool) {
	seen := map[string]bool{}
	for _, fact := range strings.Split(cell, ", ") {
		if !journeyFactName.MatchString(fact) {
			c.report(acceptanceLedgerPath, line, "Journey row Facts %q must be none or a comma-separated list of backticked names", cell)
			return
		}
		if !facts[fact] {
			c.report(acceptanceLedgerPath, line, "Journey row names fact %s outside case %s's Facts table", fact, name)
		}
		if seen[fact] {
			c.report(acceptanceLedgerPath, line, "Journey row repeats fact %s", fact)
		}
		seen[fact] = true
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
	const runbook = "e2e/lab-sno/runbook.md"
	withFacts := func(rows string) milestoneEdit {
		return milestoneReplace(runbook, "# lab-sno\n", "# lab-sno\n\n## Facts\n\n"+journeyFactsHeader+"\n"+milestoneSeparator(3)+"\n"+rows)
	}
	withJourneyFacts := func(facts string) milestoneEdit {
		row := strings.Replace(gateFixtureJourney, "| none | none | Retained", "| "+facts+" | none | Retained", 1)
		return milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(row))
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
		{"an item owed from phase 5 awaiting with no Gate line",
			[]milestoneEdit{milestoneReplace(m3, "| [B4](#b4) |", "| [B2100](#b2100) |"), milestoneReplace(m3, "### B4\n", "### B2100\n"),
				milestoneReplace(m3, "batch P1; origin backlog", "batch P5; origin P5")},
			"B2100 awaits operator acceptance with its origin in phase 5 or later, so it carries one Gate line"},
		{"an item owed from phase 4 awaiting with no Gate line",
			[]milestoneEdit{milestoneReplace(m3, "batch P1; origin backlog", "batch P4; origin P4")}, ""},
		{"an item owed from phase 5 that awaits no live run",
			[]milestoneEdit{milestoneReplace(m3, "environment libvirt-lab; batch P1; origin backlog", "environment no-live-run; batch P5; origin P5")}, ""},
		{"a Gate line before its Live acceptance line",
			[]milestoneEdit{milestoneReplace(m3, milestoneFixtureLive, gateFixtureLine+"\n\n"+milestoneFixtureLive)},
			"B4 Gate line does not end its section after the Live acceptance line"},
		{"text after the Gate line",
			[]milestoneEdit{withGate(gateFixtureLine + "\n\nMore detail.")},
			"B4 Gate line does not end its section after the Live acceptance line"},
		{"an owed sentence linking an open item", []milestoneEdit{owed("A run is owed under [B1](m1.md#b1).")}, ""},
		{"an owed sentence wrapped over two lines", []milestoneEdit{owed("A live run is owed\nunder [B1](m1.md#b1). It is next.")}, ""},
		{"an owed sentence linking a ledger row", []milestoneEdit{owed("A run is owed under [the row](../../docs/acceptance.md#ledger).")}, ""},
		{"an owed sentence with no link", []milestoneEdit{owed("A run is owed under the next round.")}, "the owed sentence"},
		{"an owed sentence linking an item with no row", []milestoneEdit{owed("A run is owed under [B99](m1.md#b99).")}, "the owed sentence"},
		{"an owed sentence whose link is in the next sentence", []milestoneEdit{owed("A run is owed under the round. See [B1](m1.md#b1).")}, "the owed sentence"},
		{"an owed word in a delivered record with a live run and no link", []milestoneEdit{owed("A live run on the host is owed.")}, "the owed sentence"},
		{"an owed word with a live run and a ledger link", []milestoneEdit{owed("A live run on the host is [owed](../../docs/acceptance.md#ledger).")}, ""},
		{"an owed word with a live run and a Journey row link", []milestoneEdit{owed("A live run on the host is [owed](../../docs/acceptance.md#journey-row).")}, ""},
		{"an owed word linking another part of the ledger page", []milestoneEdit{owed("A live run on the host is [owed](../../docs/acceptance.md#row-format).")}, "the owed sentence"},
		{"an owed word with no live run or operator", []milestoneEdit{owed("Eight entries are owed a kill point.")}, ""},
		{"an owed word inside a link target", []milestoneEdit{owed("See [the record](delivered.md#x899--tests-left-owed-are-written) for the live run.")}, ""},
		{"an owed sentence with an abbreviation before its link", []milestoneEdit{owed("A live run is owed, e.g. on the host, under [B1](m1.md#b1).")}, ""},
		{"an awaiting phrase with no link", []milestoneEdit{owed("The item awaits a live run.")}, "the owed sentence"},
		{"an awaiting phrase with an open item", []milestoneEdit{owed("The item awaits a live run under [B1](m1.md#b1).")}, ""},
		{"an owed word in an awaiting item section", []milestoneEdit{milestoneReplace(m3, "Detail of B4.", "Detail of B4. A live run is owed.")}, ""},
		{"a Journey row naming no profile", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(strings.Replace(gateFixtureJourney, "| lab-sno | none |", "| lab-sno | P9 |", 1)))},
			`Journey row Profile "P9"`},
		{"a Journey row naming a profile that exists", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(strings.Replace(gateFixtureJourney, "| lab-sno | none |", "| lab-sno | P5 |", 1))),
			milestoneAdd("specs/ceph-coverage.md", "# Ceph\n\n### Profile catalog\n\n| Profile | Example |\n| --- | --- |\n| P5 host variants | [x/](../examples/x/) |\n")}, ""},
		{"a Journey row with deviation keys", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(strings.Replace(gateFixtureJourney, "| none | none | Retained", "| none | `os-host-firewall-v1/observe-unknown-explained` | Retained", 1)))}, ""},
		{"a Journey row with listed facts", []milestoneEdit{
			withFacts("| `tls-fetch` | A verified media fetch completes | B4 |\n| `ssh-pin` | The pinned login succeeds | B4 |\n"),
			withJourneyFacts("`tls-fetch`, `ssh-pin`")}, ""},
		{"a Journey row with an unknown fact", []milestoneEdit{
			withFacts("| `tls-fetch` | A verified media fetch completes | B4 |\n"),
			withJourneyFacts("`ssh-pin`")}, "Journey row names fact `ssh-pin` outside case lab-sno"},
		{"a Journey row with unquoted facts", []milestoneEdit{withJourneyFacts("tls-fetch")}, `Journey row Facts "tls-fetch"`},
		{"a repeated fact in a journey", []milestoneEdit{
			withFacts("| `tls-fetch` | A verified media fetch completes | B4 |\n"),
			withJourneyFacts("`tls-fetch`, `tls-fetch`")}, "Journey row repeats fact `tls-fetch`"},
		{"a fact without an observable", []milestoneEdit{
			withFacts("| `tls-fetch` |  | B4 |\n"), withJourneyFacts("none")}, "needs an observable"},
		{"a fact with an unknown item owner", []milestoneEdit{
			withFacts("| `tls-fetch` | A verified media fetch completes | B999999 |\n"),
			withJourneyFacts("`tls-fetch`")}, "names unknown item"},
		{"a fact with a delivered item owner", []milestoneEdit{
			owed("**Items:** B999998"),
			withFacts("| `tls-fetch` | A verified media fetch completes | B999998 |\n"),
			withJourneyFacts("`tls-fetch`")}, ""},
		{"a Journey row with deviations in prose", []milestoneEdit{milestoneAdd(acceptanceLedgerPath, journeyFixtureLedger(strings.Replace(gateFixtureJourney, "| none | none | Retained", "| none | some | Retained", 1)))},
			`Journey row Deviations "some"`},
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
