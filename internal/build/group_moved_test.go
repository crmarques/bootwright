package build

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// Only Git has an application in the folder of the group, from a repository that no workload uses. Every member can read it, so
// that the root can move. No other folder may have an application of this name.
//
// Proves: GROUPS-8, GROUPS-9, ENGINE-78
func TestOnlyGitNamesARepository(t *testing.T) {
	t.Parallel()
	const engines = "platform/engines"
	w := newWorld(t)
	more := map[string]string{"input-files/addons/moving.yaml": plain, "input-files/addons/joined.yaml": ""}
	w.grouped(ofWest, more)
	w.build()
	reads := func() bool { return slices.Contains(w.Thing("engine/hub")["repositories"].([]any), any("shared")) }
	if reads() {
		t.Fatal("the hub reads it already, so the test proves nothing")
	}
	files := w.branch(w.path("git/" + engines + ".git"))
	at := slices.IndexFunc(slices.Sorted(maps.Keys(files)), func(name string) bool {
		return strings.HasPrefix(name, "clusters/west/") && strings.Contains(files[name], "teams/shared")
	})
	file := strings.ReplaceAll(files[slices.Sorted(maps.Keys(files))[at]], `\n`, "\n")
	page := func() bool { // whether the runbook gives it to the engine of the hub
		pages := w.pages()
		maps.DeleteFunc(pages, func(name string, data []byte) bool {
			return !strings.Contains(name, "-GitOpsEngine-engine@hub/") || !strings.Contains(string(data), `"shared"`)
		})
		return len(pages) > 0
	}
	if page() {
		t.Error("a page names a repository that the engine does not read")
	}
	w.people(engines, map[string]string{"clusters/pair/added.yaml": file})
	w.capture("engines", engines)
	w.grouped(ofWest, more)
	if !page() {
		t.Error("the page does not give the repository to the other member")
	}
	w.removed(engineOnHub)
	w.build()
	w.inGit("west", "hub")
	if !reads() || asMap(w.Thing("engine/hub")["applications"])["added"] != nil {
		t.Errorf("the other member has %v", w.Thing("engine/hub"))
	}
	w.people(engines, map[string]string{"clusters/hub/added.yaml": file})
	w.capture("engines", engines)
	w.grouped(ofWest, more)
	w.removed(engineOnHub)
	w.failed("engine.invalid", engineOnHub)
}
