package plan

import "strings"

// Connects gives each finished add-on run and engine that `apply` connects again, with those of its needs that are new
// (BUILD-21): each one that was built or connected again since the run ended, and each one with which this still has to
// happen. The records alone say it, so `status` can too. A need that no try of the run has seen counts as connected.
func Connects(records map[string]Record) map[string][]string {
	all, seen := map[string][]string{}, map[string]bool{}
	var look func(id string)
	look = func(id string) {
		r := records[id]
		if seen[id] || !r.Done || !strings.HasPrefix(id, "AddonBinding/") && !strings.HasPrefix(id, "GitOpsEngine/") {
			return
		}
		seen[id] = true
		for _, need := range r.Needs {
			made, known := r.Uses[need]
			if look(need); known && (!records[need].Done || records[need].Made != made || all[need] != nil) {
				all[id] = append(all[id], need)
			}
		}
	}
	for id := range records {
		look(id)
	}
	return all
}
