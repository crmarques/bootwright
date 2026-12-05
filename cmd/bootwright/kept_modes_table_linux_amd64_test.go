//go:build linux && amd64

package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const keptModesSpec = "../../specs/deferred/staged-destroy.md"

const keptModesHeading = "## Kept and released modes"

var keptModesHeader = []string{
	"| Kind | Implementation | `onKept` | `onReleased` | Declared reason | On released hosts |",
	"| --- | --- | --- | --- | --- | --- |",
}

// keptModesTable is the table of the frozen kept and released modes the
// corpus whole removals observe, one row per binding and pair, with the
// answer that decides a step whose hosts a staged destroy all releases.
func keptModesTable(t *testing.T) []string {
	t.Helper()
	ctx := context.Background()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	var mu sync.Mutex
	rows := map[string]bool{}
	t.Run("corpus", func(t *testing.T) {
		for _, input := range plannedCorpus(t) {
			t.Run(input.name, func(t *testing.T) {
				t.Parallel()
				removal, err := lifecycle.RemovalPreview(ctx, resolver, input.plan.Plan, nil)
				if err != nil {
					t.Errorf("%s: the removal refuses: %v", input.name, diagnostics.Of(err))
					return
				}
				for _, block := range removal.Plan.Blocks {
					if reconciliation.IsStopGate(block.BlockDefinition) {
						continue
					}
					capability, found := resolver.Resolve(block.Kind, block.Implementation)
					if !found || block.Inverse == nil {
						t.Errorf("%s: %s has no capability or no frozen modes", input.name, block.ID)
						continue
					}
					if _, removes := capability.(lifecycle.KeptHostRemoval); !removes && slices.Contains([]string{reconciliation.OnKeptRecords, reconciliation.OnKeptBlank, reconciliation.OnKeptOnline}, block.Inverse.OnKept) {
						t.Errorf("%s: %s freezes onKept %s without lifecycle.KeptHostRemoval, which the engine refuses engine.request-defect", input.name, block.ID, block.Inverse.OnKept)
						continue
					}
					row := keptModesRow(block, capability)
					mu.Lock()
					rows[row] = true
					mu.Unlock()
				}
			})
		}
	})
	table := slices.Sorted(func(yield func(string) bool) {
		for row := range rows {
			if !yield(row) {
				return
			}
		}
	})
	return append(slices.Clone(keptModesHeader), table...)
}

func keptModesRow(block reconciliation.Block, capability lifecycle.Capability) string {
	inverse := block.Inverse
	reason := "none"
	if inverse.KeptReason != "" {
		reason = inverse.KeptReason
	}
	_, removes := capability.(lifecycle.KeptHostRemoval)
	_, rereads := capability.(lifecycle.DiskRereading)
	released := "settles"
	switch {
	case inverse.OnKept == reconciliation.OnKeptUntouched:
	case removes && slices.Contains([]string{reconciliation.OnKeptRecords, reconciliation.OnKeptBlank, reconciliation.OnKeptOnline}, inverse.OnKept):
		released = "record answer"
	case rereads:
		released = "reread answer"
	}
	if inverse.OnReleased == reconciliation.OnReleasedRefuses {
		released += ", not `refuses`"
	}
	return "| " + strings.Join([]string{block.Kind, block.Implementation, "`" + inverse.OnKept + "`", "`" + inverse.OnReleased + "`", reason, released}, " | ") + " |"
}

// TestTheKeptAndReleasedModesTableMatchesTheDeclarations holds the table of
// the staged-destroy page's Kept and released modes section to the modes this
// build freezes for every binding over every corpus whole removal; rerun with
// -update to write the table.
func TestTheKeptAndReleasedModesTableMatchesTheDeclarations(t *testing.T) {
	t.Parallel()
	want := keptModesTable(t)
	data, err := os.ReadFile(keptModesSpec)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	start := slices.Index(lines, keptModesHeading)
	if start < 0 || slices.Contains(lines[start+1:], keptModesHeading) {
		t.Fatalf("%s must hold exactly one %q heading", keptModesSpec, keptModesHeading)
	}
	first, end := -1, len(lines)
	for index := start + 1; index < len(lines); index++ {
		switch {
		case strings.HasPrefix(lines[index], "## "):
			end = index
		case strings.HasPrefix(lines[index], "|") && first < 0:
			first = index
		}
		if end == index {
			break
		}
	}
	if first < 0 {
		t.Fatalf("%s: %q holds no table", keptModesSpec, keptModesHeading)
	}
	last := first
	for last < end && strings.HasPrefix(lines[last], "|") {
		last++
	}
	if got := lines[first:last]; !slices.Equal(got, want) {
		if *update {
			rewritten := slices.Concat(lines[:first], want, lines[last:])
			if err := os.WriteFile(keptModesSpec, []byte(strings.Join(rewritten, "\n")), 0o644); err != nil {
				t.Fatal(err)
			}
			return
		}
		t.Errorf("%s: the %q table differs from the modes the build freezes; rerun with -update to write it:\n%s", keptModesSpec, keptModesHeading, lineDiff(strings.Join(got, "\n")+"\n", strings.Join(want, "\n")+"\n"))
	}
}
