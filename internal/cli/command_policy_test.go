package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func leafPaths() []string {
	var paths []string
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		if len(cmd.Commands()) == 0 {
			paths = append(paths, commandPath(cmd))
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk((&command{}).commands())
	slices.Sort(paths)
	return paths
}

// Every leaf has exactly one row, and no row names a command that is gone.
func TestCommandPolicyCoversEveryLeaf(t *testing.T) {
	leaves := leafPaths()
	for _, path := range leaves {
		if _, ok := commandPolicy[path]; !ok {
			t.Errorf("command %q has no row in commandPolicy", path)
		}
	}
	for path := range commandPolicy {
		if !slices.Contains(leaves, path) {
			t.Errorf("commandPolicy row %q matches no command", path)
		}
	}
}

// Controller entry decides who elevates, so a change shows in review.
func TestAcceptanceGoldenCommandEntry(t *testing.T) {
	entries := map[controllerEntry]string{entryController: "controller", entryRoot: "root", entryLocal: "local"}
	var rows []string
	for _, path := range leafPaths() {
		rule := policyFor(path)
		lock, when := "enter", "-"
		switch {
		case rule.entry != entryController:
			lock = "none"
		case rule.maintenance:
			lock = "maintenance"
		case rule.lockAfterConfirm:
			lock = "on-confirm"
		}
		if rule.localWhen != nil {
			when = "from-dir"
			withDir, withContext := &command{}, &command{}
			withDir.dir, withContext.dir, withContext.context = "x", "x", "c"
			if !rule.localWhen(withDir) || rule.localWhen(withContext) || rule.localWhen(&command{}) {
				t.Fatalf("%s: the local condition is not the from-dir-without-context rule", path)
			}
		}
		rows = append(rows, fmt.Sprintf("%-34s entry=%-10s lock=%-11s local-when=%s", path, entries[rule.entry], lock, when))
	}
	matchesAcceptanceGolden(t, "command-entry", strings.Join(rows, "\n"))
}
