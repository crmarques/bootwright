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
// the members, whose order says nothing. The run that places the root of the group also has its workloads there, so a new one
// connects it again.
func (u *Unit) Groups(m *input.Model) map[string]string {
	groups := map[string]string{}
	for _, group := range m.Objects("ClusterGroup") {
		if u.Run == nil && slices.Contains(group.StandsFor(), u.Target) || u.Run != nil && slices.Contains(u.Run.Groups(), group) {
			var members []string
			for _, member := range group.StandsFor() {
				members = append(members, member.Name)
			}
			slices.Sort(members)
			about := strings.TrimSpace(group.Text("spec.primaryRef") + " of " + strings.Join(members, ", "))
			if u.Run != nil && u.Run.Places() == group {
				var workloads []string
				for _, run := range m.RunsOn(group) {
					workloads = append(workloads, run.Binding.Name)
				}
				slices.Sort(workloads)
				about += " with " + strings.Join(workloads, ", ")
			}
			groups[group.ID()] = about
		}
	}
	return groups
}

// Places gives the group whose root the content of a run places, or an empty text (GROUPS-13).
func (u *Unit) Places() string {
	if u.Run == nil || u.Run.Places() == nil {
		return ""
	}
	return u.Run.Places().ID()
}

// Placing gives the run that places the root of a group (GROUPS-13), or an empty text. A record says so, or the input when
// there is one.
func Placing(m *input.Model, records map[string]Record, group string) string {
	for _, id := range slices.Sorted(maps.Keys(records)) {
		if records[id].Places == group {
			return id
		}
	}
	if m != nil {
		for _, run := range m.Runs {
			if placed := run.Places(); placed != nil && placed.ID() == group {
				return run.ID()
			}
		}
	}
	return ""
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
