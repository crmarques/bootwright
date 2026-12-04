//go:build linux && amd64

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const e2eDeviationLead = "Contract deviations open at this build: "

var (
	e2eDrillTarget    = regexp.MustCompile("`([a-z0-9][a-z0-9-]*)`")
	e2eDeviationEntry = regexp.MustCompile("`([a-z0-9-]+/[a-z0-9-]+)`")
)

type e2eDrills struct {
	targets    []string
	deviations []string
	stated     bool
}

func readE2EDrills(t *testing.T, name string) e2eDrills {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "e2e", name, "runbook.md"))
	if err != nil {
		t.Fatal(err)
	}
	var drills e2eDrills
	inside := false
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case line == "## Drills":
			inside = true
		case strings.HasPrefix(line, "## "):
			inside = false
		case inside && strings.HasPrefix(line, e2eDeviationLead):
			drills.stated = true
			for _, entry := range e2eDeviationEntry.FindAllStringSubmatch(line, -1) {
				drills.deviations = append(drills.deviations, entry[1])
			}
		case inside && strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| Drill |") && !strings.HasPrefix(line, "| ---"):
			cells := strings.Split(line, " | ")
			if len(cells) >= 2 {
				for _, target := range e2eDrillTarget.FindAllStringSubmatch(cells[1], -1) {
					drills.targets = append(drills.targets, target[1])
				}
			}
		}
	}
	return drills
}

// Each runbook states the contract deviations open for the bindings its
// planned blocks use, and names only blocks its plans hold as drill targets.
func TestEveryE2ECaseRunbookStatesItsOpenDeviationsAndRealDrillTargets(t *testing.T) {
	t.Parallel()
	script := e2eRenderScript(t)
	deviations := contractKnownDeviations()
	for _, name := range e2eCaseNames(t) {
		t.Run(name, func(t *testing.T) {
			blocks := map[string]bool{}
			implementations := map[string]bool{}
			for _, render := range e2eRenders[name] {
				for _, directory := range renderE2ECase(t, script, name, render) {
					planned, refusal := planE2EDefinitions(t, directory)
					if refusal != "" {
						continue
					}
					for _, definition := range planned {
						blocks[definition.ID] = true
						implementations[definition.Implementation] = true
					}
				}
			}
			var want []string
			for key := range deviations {
				if implementation, _, _ := strings.Cut(key, "/"); implementations[implementation] {
					want = append(want, key)
				}
			}
			slices.Sort(want)
			drills := readE2EDrills(t, name)
			for _, target := range drills.targets {
				if !blocks[target] {
					t.Errorf("e2e/%s names the drill target %q, which no plan of the case holds", name, target)
				}
			}
			if !drills.stated {
				t.Errorf("e2e/%s/runbook.md states no %q line in its Drills section; the bindings its plans use hold %q", name, strings.TrimSpace(e2eDeviationLead), want)
				return
			}
			got := slices.Clone(drills.deviations)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("e2e/%s lists the open deviations %q, and the bindings its plans use hold %q", name, got, want)
			}
		})
	}
}

func planE2EDefinitions(t *testing.T, directory string) ([]reconciliation.BlockDefinition, string) {
	t.Helper()
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{directory})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	state, _ := compileAcceptance(t, sources)
	planned, err := planOffline(t, state, filepath.Base(directory))
	if err != nil {
		return nil, fmt.Sprintf("%+v", diagnostics.Of(err))
	}
	return planned.Definitions, ""
}
