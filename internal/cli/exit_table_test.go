package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	stateencoding "github.com/crmarques/bootwright/internal/desiredstate/encoding"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type exitTableRow struct {
	args   string
	record func(*dispatchRecord)
	cancel error
}

func TestTheExitTableIsTheExitFunction(t *testing.T) {
	failed := diagnostics.NewFailureWithRemediation("lifecycle.state", "the operation did not complete", "", "continue it with bootwright apply --context lab")
	refused := diagnostics.NewFailureWithRemediation("context.busy", "another process holds context lab", "", "wait for it to end")
	operation := func(journey string, err error) func(*dispatchRecord) {
		return func(r *dispatchRecord) { r.result.lifecycleOperation, r.err = journeyOperation(journey), err }
	}
	diff := func(result func() *lifecycle.DiffResult) func(*dispatchRecord) {
		return func(r *dispatchRecord) { r.result.lifecycleDiff = result() }
	}
	endings := map[string]exitTableRow{
		"successful preview":                               {args: "apply --dry-run", record: func(r *dispatchRecord) { r.result.lifecyclePlan = additivePlanFixture() }},
		"apply or destroy done":                            {args: "apply --yes", record: operation("cli-apply-done-journey", nil)},
		"settled (nothing to do)":                          {args: "destroy --yes", record: operation("cli-destroy-done-journey", nil)},
		"apply paused at a chosen stop":                    {args: "apply --yes --stage substrates", record: operation("cli-apply-paused-stage-journey", nil)},
		"destroy paused awaiting the operator (stop gate)": {args: "destroy --yes", record: operation("cli-destroy-paused-for-stop-journey", failed)},
		"apply failed":                                     {args: "apply --yes", record: operation("cli-apply-failed-journey", failed)},
		"destroy failed":                                   {args: "destroy --yes", record: operation("cli-destroy-keep-going-journey", failed)},
		"unknown":                                          {args: "apply --yes", record: operation("cli-apply-unknown-journey", failed)},
		"interrupted while running":                        {args: "apply --yes", record: operation("cli-apply-interrupted-journey", nil), cancel: ErrInterrupted},
		"canceled or past a deadline":                      {args: "apply --yes", record: func(r *dispatchRecord) { r.err = context.Canceled }},
		"refused before start, a declined confirmation included": {args: "apply --yes", record: func(r *dispatchRecord) { r.err = refused }},
		"diff rendered": {args: "diff --exit-code=false", record: diff(diffRecorded)},
		"diff `--exit-code`, a difference or drift": {args: "diff --exit-code", record: diff(diffRecorded)},
		"diff `--exit-code`, only unread objects":   {args: "diff --exit-code", record: diff(diffUnknown)},
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "cli.md"))
	if err != nil {
		t.Fatal(err)
	}
	spec := string(data)
	_, leaf, found := strings.Cut(spec, "\n### Lifecycle exit status\n")
	_, table, tabled := strings.Cut(leaf, "| Ending | Receipt `state` | Receipt `next` | Exit | Next step |\n| --- | --- | --- | --- | --- |\n")
	if !found || !tabled {
		t.Fatal("specs/cli.md has no lifecycle exit table")
	}
	tokens := regexp.MustCompile("(?m)^\\| `([a-z-]+)`(?:, `([a-z-]+)`)? \\|").FindAllStringSubmatch(spec, -1)
	known := map[string]bool{}
	for _, token := range tokens {
		known[token[1]], known[token[2]] = true, token[2] != ""
	}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(table, "\n") {
		if !strings.HasPrefix(line, "| ") {
			break
		}
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		key := strings.TrimSpace(regexp.MustCompile(` \(.*\)$`).ReplaceAllString(cells[0], ""))
		if cells[0] == "destroy paused awaiting the operator (stop gate)" || cells[0] == "settled (nothing to do)" {
			key = cells[0]
		}
		row, ok := endings[key]
		if !ok {
			t.Errorf("the exit table names an ending the test does not drive: %q", cells[0])
			continue
		}
		seen[key] = true
		want, err := strconv.Atoi(strings.Trim(cells[3], "`"))
		if err != nil {
			t.Fatalf("row %q: exit %q", cells[0], cells[3])
		}
		if next := strings.Trim(cells[2], "`"); strings.HasPrefix(cells[2], "`") && !strings.Contains(next, "<") && !known[next] {
			t.Errorf("row %q names token %q, which the token table does not map", cells[0], next)
		}
		if got := runExitTableRow(row); got != want {
			t.Errorf("row %q: %s exits %d, the table says %d", cells[0], row.args, got, want)
		}
	}
	for key := range endings {
		if !seen[key] {
			t.Errorf("the exit table lacks the ending %q", key)
		}
	}
}

func runExitTableRow(row exitTableRow) int {
	record := &dispatchRecord{}
	row.record(record)
	ctx := context.Background()
	if row.cancel != nil {
		canceled, cancel := context.WithCancelCause(ctx)
		cancel(row.cancel)
		ctx = canceled
	}
	var out, errOut bytes.Buffer
	return New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record), EncodeEffectiveYAML: stateencoding.YAML, EncodeEffectiveJSON: stateencoding.JSON}).Run(ctx, strings.Fields(row.args))
}
