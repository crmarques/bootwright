package architecture_test

import (
	"go/ast"
	"sort"
	"testing"
)

// replaySafeAwaitingWindowB names a package whose removal declares itself
// replay-safe although it never answers inconclusive. The flag is frozen into
// a destroy plan's inverse, so dropping it moves that plan and waits for the
// next format window.
var replaySafeAwaitingWindowB = map[string]string{
	"internal/managedos/diskdiscovery": "owed:replaysafe-disk-discovery (window B)",
}

// TestReplaySafeIsSetOnlyWhereARemovalCanBeInconclusive keeps the replay-safe
// flag where it is read: the engine replays a removal only after an
// inconclusive answer, so a package that declares a replay-safe removal also
// answers inconclusive somewhere in its production source.
func TestReplaySafeIsSetOnlyWhereARemovalCanBeInconclusive(t *testing.T) {
	declares, answers := map[string]bool{}, map[string]bool{}
	for _, source := range productionSources(t) {
		ast.Inspect(source.syntax, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.KeyValueExpr:
				key, isKey := typed.Key.(*ast.Ident)
				value, isValue := typed.Value.(*ast.Ident)
				if isKey && isValue && key.Name == "ReplaySafe" && value.Name == "true" {
					declares[source.owner] = true
				}
			case *ast.SelectorExpr:
				if typed.Sel.Name == "EffectInconclusive" {
					answers[source.owner] = true
				}
			}
			return true
		})
	}
	owners := make([]string, 0, len(declares))
	for owner := range declares {
		owners = append(owners, owner)
	}
	sort.Strings(owners)
	for _, owner := range owners {
		_, awaiting := replaySafeAwaitingWindowB[owner]
		switch {
		case answers[owner] && awaiting:
			t.Errorf("%s answers inconclusive, so it no longer awaits window B; remove it from replaySafeAwaitingWindowB", owner)
		case !answers[owner] && !awaiting:
			t.Errorf("%s declares a replay-safe removal but never answers inconclusive, so the engine never reads the flag", owner)
		}
	}
	for owner := range replaySafeAwaitingWindowB {
		if !declares[owner] {
			t.Errorf("%s no longer declares a replay-safe removal; remove it from replaySafeAwaitingWindowB", owner)
		}
	}
	if !declares["internal/managedos/installation"] {
		t.Fatal("the installation removal, which answers inconclusive, declares no replay-safe removal; the check reads nothing")
	}
}
