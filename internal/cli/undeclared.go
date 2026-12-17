package cli

import (
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
)

// APPLY-2, PLAN-35, PLAN-41. An owned record that the pinned blueprint
// no longer declares stays on the target and shows as a note on every plan.
func (c *command) undeclaredNotes(b *blueprint.Admission, state *engine.State) {
	declared := make(map[string]bool, len(b.Objects))
	for _, o := range b.Objects {
		declared[o.Identity()] = true
	}
	objects := map[string]bool{}
	runs := map[string]engine.Record{}
	decided := map[string]bool{}
	for _, r := range state.Records {
		if r.Creator == "" || r.Outcome == "" || r.Action == "verify" || slices.Contains([]string{"removed", "detached", "forgotten", "released"}, r.Outcome) {
			continue
		}
		if r.Recipe != nil && r.Recipe.Binding != nil {
			id := r.Recipe.Binding.ID()
			if _, ok := b.Runs[id]; ok {
				continue
			}
			if r.Disposition == "retain" {
				decided[id] = true
			}
			if prior, seen := runs[id]; !seen || prior.Disposition == "" {
				runs[id] = r
			}
		} else if r.Disposition != "retain" && !declared[r.Object] {
			objects[r.Object] = true
		}
	}
	base := "bootwright destroy --context " + plain(c.context) + " --undeclared"
	for _, id := range slices.Sorted(maps.Keys(objects)) {
		kind, name, _ := strings.Cut(id, "/")
		c.notes = append(c.notes, diagnostic{
			Code: "apply.undeclared-owned", Class: "note",
			Message: id + " is owned by this context and the blueprint no longer declares it. Nothing was removed.",
			Details: map[string]any{"object": map[string]string{"kind": kind, "name": name}},
			Next:    base + " --kind " + plain(kind) + " --name " + plain(name) + " --dry-run",
		})
	}
	for _, id := range slices.Sorted(maps.Keys(runs)) {
		if decided[id] {
			continue
		}
		binding := runs[id].Recipe.Binding
		run := base + " --kind AddonBinding --name " + plain(binding.BindingRef) + " --target " + plain(binding.TargetName) + " --disposition "
		var choices []string
		dispositions := []string{"retain", "detach", "remove"}
		if finish := runs[id].Disposition; finish != "" {
			dispositions = []string{finish}
		}
		for _, disposition := range dispositions {
			choices = append(choices, run+disposition+" --dry-run")
		}
		c.notes = append(c.notes, diagnostic{
			Code: "apply.undeclared-owned", Class: "note",
			Message: id + " is an add-on run of this context that no binding selects. Nothing was removed.",
			Details: map[string]any{"object": map[string]string{"kind": string(binding.TargetKind), "name": binding.TargetName, "binding": binding.BindingRef}, "alternatives": choices},
			Next:    choices[0],
		})
	}
}
