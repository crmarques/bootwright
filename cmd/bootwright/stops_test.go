package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var stopCodeShape = regexp.MustCompile(`^[a-z]+(\.[a-z0-9-]+)+$`)

// The composed catalog is exactly the stop catalog's rows, and bootwright
// explain prints every one of them.
func TestEveryCatalogedStopIsComposedAndExplained(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "cli", "stops.md"))
	if err != nil {
		t.Fatal(err)
	}
	head, catalog, _ := strings.Cut(string(data), "\n## Catalog\n")
	_, attesting, _ := strings.Cut(head, "and no\nother, declare `target`:\n")
	attesting, _, _ = strings.Cut(attesting, "\n`TestEveryCatalogedStopIsComposedAndExplained`")
	confining := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(attesting), "\n") {
		if code, ok := strings.CutPrefix(line, "- `"); ok {
			confining[strings.TrimSuffix(code, "`")] = true
		}
	}
	if len(confining) == 0 {
		t.Fatal("specs/cli/stops.md lists no stop that confines a failed removal")
	}
	_, boundaries, _ := strings.Cut(head, "are retry boundaries:\n")
	boundaries, _, _ = strings.Cut(boundaries, "\nA stop raised both before")
	retrying := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(boundaries), "\n") {
		if code, ok := strings.CutPrefix(line, "- `"); ok {
			retrying[strings.TrimSuffix(code, "`")] = true
		}
	}
	if len(retrying) == 0 {
		t.Fatal("specs/cli/stops.md lists no retry boundary")
	}
	_, vocabulary, _ := strings.Cut(head, "## Stop vocabulary")
	listed := map[string]bool{}
	rows := map[string][]string{}
	for _, line := range strings.Split(catalog, "\n") {
		if code, ok := strings.CutPrefix(line, "| `"); ok {
			code, _, _ = strings.Cut(code, "`")
			listed[code] = true
			cells := strings.Split(strings.Trim(line, "|"), "|")
			for i := range cells {
				cells[i] = strings.Trim(strings.TrimSpace(cells[i]), "`")
			}
			rows[code] = cells
		}
	}
	composed := stopCatalog()
	seen := map[string]bool{}
	if len(composed) != len(listed) {
		t.Fatalf("the catalog lists %d stops and the executable composes %d", len(listed), len(composed))
	}
	for _, stop := range composed {
		if !listed[stop.Code] {
			t.Errorf("the executable composes %s, which specs/cli/stops.md does not list", stop.Code)
		}
		fault := string(stop.Fault)
		if fault == "" {
			fault = "-"
		}
		want := []string{stop.Code, string(stop.Level), string(stop.Certainty), string(stop.Cause), fault, string(stop.Recovery), stop.Meaning, stop.Remedy}
		if got := rows[stop.Code]; strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Errorf("stop %s\n declared %q\n catalog  %q", stop.Code, want, got)
		}
		if failed := diagnostics.Of(stop.Fail("x", "")); len(failed) != 1 || failed[0].Certainty != stop.Certainty || stop.Meaning == "" || stop.Remedy == "" ||
			!stopCodeShape.MatchString(stop.Code) || len(stop.Code) > 64 {
			t.Errorf("stop %s is malformed or fires as %+v", stop.Code, failed)
		}
		for _, value := range []string{string(stop.Level), string(stop.Certainty), string(stop.Cause), string(stop.Fault), string(stop.Recovery)} {
			if value != "" && !strings.Contains(vocabulary, "`"+value+"`") {
				t.Errorf("stop %s uses %q, which the stop vocabulary does not define", stop.Code, value)
			}
		}
		if (stop.Confinement == diagnostics.ConfinementTarget) != confining[stop.Code] {
			t.Errorf("stop %s confines a failed removal: declared %q, catalog %t", stop.Code, stop.Confinement, confining[stop.Code])
		}
		if stop.Confinement == diagnostics.ConfinementTarget && (stop.Certainty != diagnostics.CertaintyNone || stop.Cause != diagnostics.CauseTarget) {
			t.Errorf("stop %s confines a failed removal with certainty %s and cause %s", stop.Code, stop.Certainty, stop.Cause)
		}
		removalRaisable := stop.Certainty == diagnostics.CertaintyNone && stop.Cause == diagnostics.CauseTarget &&
			slices.Contains([]diagnostics.StopLevel{diagnostics.LevelBlock, diagnostics.LevelAdapterRun, diagnostics.LevelRemoval}, stop.Level)
		if removalRaisable && stop.Confinement == "" {
			t.Errorf("stop %s may fail a removal and declares no confinement", stop.Code)
		}
		if !slices.Contains([]diagnostics.Confinement{"", diagnostics.ConfinementNone, diagnostics.ConfinementTarget, diagnostics.ConfinementTargetAccess}, stop.Confinement) ||
			(stop.Confinement != "" && stop.Confinement != diagnostics.ConfinementNone) != (stop.ConfinementReason != "") {
			t.Errorf("stop %s declares confinement %q with reason %q", stop.Code, stop.Confinement, stop.ConfinementReason)
		}
		if (stop.RetryBoundary != "") != retrying[stop.Code] {
			t.Errorf("stop %s is a retry boundary: declared %q, catalog %t", stop.Code, stop.RetryBoundary, retrying[stop.Code])
		}
		if stop.RetryBoundary != "" && (stop.Certainty != diagnostics.CertaintyPossible || !diagnostics.OnlyRetryBoundaries(stop.Fail("x", ""))) {
			t.Errorf("stop %s is a retry boundary of certainty %s", stop.Code, stop.Certainty)
		}
		delete(retrying, stop.Code)
		delete(confining, stop.Code)
		if seen[stop.Code] {
			t.Errorf("two packages declare the stop %s", stop.Code)
		}
		seen[stop.Code] = true
		var out, errOut bytes.Buffer
		if code := cli.New(cli.Config{Out: &out, ErrOut: &errOut, Stops: stopCatalog}).Run(context.Background(), []string{"explain", "--code", stop.Code}); code != 0 || !strings.Contains(strings.Join(strings.Fields(out.String()), " "), stop.Meaning) {
			t.Errorf("explain --code %s exited %d: %s%s", stop.Code, code, out.String(), errOut.String())
		}
	}
	for code := range retrying {
		t.Errorf("specs/cli/stops.md says %s is a retry boundary, which no composed stop declares", code)
	}
	for code := range confining {
		t.Errorf("specs/cli/stops.md says %s confines a failed removal, which no composed stop declares", code)
	}
}

// A stop's own remedy names a context-backed command with --context, as the
// output spec requires of every remediation that names one.
func TestEveryCatalogedRemedyNamingAContextBackedCommandCarriesTheContext(t *testing.T) {
	named := 0
	for _, stop := range stopCatalog() {
		for _, remedy := range regexp.MustCompile(`bootwright (?:status|plan|apply|destroy|diff|secret|machine|cluster)\b[^,;.]*`).FindAllString(stop.Remedy, -1) {
			named++
			if !strings.Contains(remedy, "--context <context>") {
				t.Errorf("stop %s: the remedy names %q without --context <context>", stop.Code, remedy)
			}
		}
	}
	if named == 0 {
		t.Fatal("no stop remedy names a context-backed command, so the check proves nothing")
	}
}

// A stop's remedy names a supported exit: never a backup restore, which no
// command performs, nor a removal by hand; a stop whose records cannot
// continue names the context deletion that remains.
func TestEveryCatalogedRemedyNamesASupportedExit(t *testing.T) {
	restore := regexp.MustCompile(`(?i)\bbackup\b`)
	byHand := regexp.MustCompile(`(?i)\bremov\w*\b[^.;]*\bby hand\b|\bby hand\b[^.;]*\bremov\w*\b`)
	abandoning := 0
	for _, stop := range stopCatalog() {
		if match := restore.FindString(stop.Remedy); match != "" {
			t.Errorf("stop %s: the remedy %q names a backup restore, which no command performs", stop.Code, stop.Remedy)
		}
		if match := byHand.FindString(stop.Remedy); match != "" {
			t.Errorf("stop %s: the remedy %q names a removal by hand %q", stop.Code, stop.Remedy, match)
		}
		if stop.Recovery == diagnostics.RecoveryAbandonContext {
			abandoning++
			if !strings.Contains(stop.Remedy, "context delete") {
				t.Errorf("stop %s abandons the context, but its remedy %q names no context delete", stop.Code, stop.Remedy)
			}
		}
	}
	if abandoning == 0 {
		t.Fatal("no stop abandons its context, so the check proves nothing")
	}
}

// codeSubjects and codeSituations are the code naming rule of
// specs/cli/stops.md: the subjects an operator acts on and the closed
// situation suffixes.
var (
	codeSubjects   = []string{"context", "operation", "apply", "destroy", "plan", "input", "adapter", "host", "ceph", "erase", "libvirt", "kubevirt", "vsphere"}
	codeSituations = []string{"busy", "changed", "missing", "unproved", "refused", "damaged", "unsupported-build", "unhealthy", "unready", "shadowed", "unrevoked", "redacted"}
)

func codeFollowsTheNamingRule(code string) bool {
	subject, situation, found := strings.Cut(code, ".")
	if !found || !slices.Contains(codeSubjects, subject) || !stopCodeShape.MatchString(code) || strings.Contains(situation, ".") {
		return false
	}
	return slices.ContainsFunc(codeSituations, func(suffix string) bool {
		return situation == suffix || strings.HasSuffix(situation, "-"+suffix)
	})
}

// Every warning code a stored attempt keeps and status relays follows the
// code naming rule, and the old names do not.
func TestRelayedWarningCodesFollowTheNamingRule(t *testing.T) {
	t.Parallel()
	for _, code := range append(lifecycle.RelayedWarnings(), adapterprotocol.WarningCodes()...) {
		if !codeFollowsTheNamingRule(code) {
			t.Errorf("the relayed warning code %s breaks the code naming rule of specs/cli/stops.md", code)
		}
	}
	for _, planted := range []string{"storage.health", "storage.not-ready", "substrate.shadowed-route", "substrate.lend-not-revoked", "runner.output-redacted"} {
		if codeFollowsTheNamingRule(planted) {
			t.Errorf("the code naming rule admits %s", planted)
		}
	}
}
