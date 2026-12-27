package plan

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/input"
)

// Connects gives each finished add-on run and engine that `apply` connects again, with those of its needs that are new
// (BUILD-21): each one that was built or connected again since the run ended, each one with which this still has to happen,
// and each group that has other members or another primary. The records say it, and for a group the input, so `status` can
// too. A need that no try of the run has seen counts as connected. Without an input, the groups do not count.
func Connects(records map[string]Record, m *input.Model) map[string][]string {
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
		all[id] = append(all[id], regrouped(id, r, m)...)
	}
	for id := range records {
		look(id)
	}
	maps.DeleteFunc(all, func(_ string, news []string) bool { return len(news) == 0 })
	return all
}

// regrouped gives each group of a unit that is not the one of its record any more (GROUPS-6).
func regrouped(id string, r Record, m *input.Model) (news []string) {
	if m == nil {
		return nil
	}
	u := Find(m, id)
	if u == nil {
		return nil
	}
	now := u.Groups(m)
	for name := range r.Uses {
		if strings.HasPrefix(name, "ClusterGroup/") && now[name] == "" { // the cluster of an engine has left it
			now[name] = "none"
		}
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if now[name] != r.Uses[name] {
			news = append(news, name)
		}
	}
	return news
}

// Groups gives each group that a run names, or that has the cluster of an engine, as the record keeps it: with the primary and
// the members, whose order says nothing.
func (u *Unit) Groups(m *input.Model) map[string]string {
	groups := map[string]string{}
	for _, group := range m.Objects("ClusterGroup") {
		if u.Run == nil && slices.Contains(group.StandsFor(), u.Target) || u.Run != nil && slices.Contains(u.Run.Groups(), group) {
			var members []string
			for _, member := range group.StandsFor() {
				members = append(members, member.Name)
			}
			slices.Sort(members)
			groups[group.ID()] = strings.TrimSpace(group.Text("spec.primaryRef") + " of " + strings.Join(members, ", "))
		}
	}
	return groups
}

// Must gives the needs without which the work on a unit cannot begin. A run that is only connected again goes on without the
// members of a group, except the primary: they can be lost (GROUPS-4).
func (u *Unit) Must() []string {
	if u.Run == nil || u.Action != Connect {
		return u.Needs
	}
	return slices.DeleteFunc(slices.Clone(u.Needs), func(need string) bool {
		_, target, _ := strings.Cut(need, " on ")
		return u.Run.Spares(cmp.Or(target, need))
	})
}
