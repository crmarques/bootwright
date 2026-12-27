package plan

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// lostByBuild names each disk that is written when an object is built (SAFETY-86). It comes only from the input. What others
// have in the objects of an add-on, only the package build finds out.
func lostByBuild(m *input.Model, o *input.Object) []string {
	var lost []string
	switch {
	case o.Kind.Name == "Machine" && Physical(o) && o.Get("spec.os.install") != nil:
		lost = append(lost, o.ID()+": "+rootDisk(o))
		lost = append(lost, dataDisks(o, "overwrite")...)
	case o.Kind.Name == "StorageCluster":
		lost = append(lost, disksOf(m, o)...)
	case o.Kind.Name == "KubernetesCluster":
		for _, member := range Members(m, o) {
			if Physical(member) { // SAFETY-89
				lost = append(lost, member.ID()+": every disk of the machine, also one that is not declared")
			}
		}
	}
	return lost
}

// LostWith says what gets lost with the last try when the unit starts again (BUILD-15). was is the unit with the input of that
// try. The question names all of it. Right before the work, the package build compares this with what the question named
// (SAFETY-88).
func (u *Unit) LostWith(m *input.Model, was *Unit, removing bool) []string {
	if u.Repeats(was) && !removing { // nobody knows what is left by a removal that has begun
		return nil
	}
	lost, o := lostByRemoval(m, was), was.Object
	if holds(o) {
		lost[0] += ", as far as an earlier try made it"
	}
	if Physical(o) && o.Get("spec.os.install") != nil {
		lost = append(lost, o.ID()+": "+rootDisk(o))
	}
	return lost
}

// Repeats says whether the flow itself brings what the last try left to the declared result. Else the removal of that try
// makes room first (BUILD-15). was is the unit with the input of that try, and u itself when this is the same.
func (u *Unit) Repeats(was *Unit) bool {
	switch {
	case u.Run != nil:
		// ADDONS-41. The content of a workload is only on one member, so it first goes from the former primary (GROUPS-6).
		return was.Run.Addon.Name == u.Run.Addon.Name && was.Target.Text("spec.primaryRef") == u.Target.Text("spec.primaryRef")
	case u.Object.Kind.Name == "GitRepository":
		// Its removal would take a login away that engines use.
		return was.Object.Text("spec.serverRef") == u.Object.Text("spec.serverRef") && was.Object.Text("spec.project") == u.Object.Text("spec.project")
	}
	return was == u && !slices.ContainsFunc(u.Object.Kind.ServedBy, func(s definition.Service) bool {
		with := u.Object.Implementation(s.Interface)
		return with != nil && !with.Repeatable
	})
}

// earlier adds what the removal of the last try takes, for the question, and what it uses, so that no other unit uses that
// at the same time. It works with the input of that try (BUILD-15), and refuses what `destroy` would refuse. Without that
// input, the unit stops before its first effect.
func (u *Unit) earlier(m *input.Model, records map[string]Record, old Old) fail.List {
	was, r := u, records[u.ID]
	if r.Digest != u.Digest {
		var err error
		if m, err = old(r.Commit); err != nil {
			return nil
		}
		if was = u.Was(m, r.HandedOver); was == nil {
			return nil
		}
	}
	u.Loses = with(u.LostWith(m, was, r.Removing), u.Loses)
	if was == u {
		return nil
	}
	u.Exclusive = with(u.Exclusive, was.Exclusive)
	return taken(m, was, records, true)
}

// with adds what a list does not have yet.
func with(list, more []string) []string {
	for _, one := range more {
		if !slices.Contains(list, one) {
			list = append(list, one)
		}
	}
	return list
}

// lostByRemoval says what is lost for good when a unit is removed. The root disk of a physical machine comes from its
// record, so the package build adds it.
func lostByRemoval(m *input.Model, u *Unit) []string {
	var lost []string
	if holds(u.Object) {
		lost = append(lost, what(u.Object))
	}
	if u.Object.Kind.Name == "StorageCluster" {
		lost = append(lost, disksOf(m, u.Object)...)
	}
	return lost
}

// Members gives the Machines of a cluster.
func Members(m *input.Model, o *input.Object) []*input.Object {
	var members []*input.Object
	nodes, _ := o.Get("spec.nodes").([]any)
	for _, node := range nodes {
		name, _ := node.(map[string]any)["machineRef"].(string)
		members = append(members, m.Object("Machine", name))
	}
	return members
}

// Spread says how a provider spreads the members of a cluster over its hosts (PROVIDERS-70). It is nil for a machine that
// is no member.
func Spread(m *input.Model, machine *input.Object) map[string]any {
	for _, cluster := range m.Objects("KubernetesCluster") {
		role := cluster.Text(yamltext.Entry("spec.nodes", yamltext.Match{Field: "machineRef", Value: machine.Name}) + ".role")
		if role == "" {
			continue
		}
		enforcement := cluster.Text(yamltext.Entry("spec.placement.spread", yamltext.Match{Field: "role", Value: role}) + ".enforcement")
		return map[string]any{"group": cluster.Name + "/" + role, "enforcement": cmp.Or(enforcement, "preferred")}
	}
	return nil
}

// Physical says whether a Machine is hardware, and not a virtual machine.
func Physical(machine *input.Object) bool { return machine.Text("spec.hardware.hostRef") != "" }

// Host gives the cluster in which a virtual machine runs, or nil.
func Host(m *input.Model, machine *input.Object) *input.Object {
	if provider := m.Object("MachineProvider", machine.Text("spec.hardware.providerRef")); provider != nil {
		for _, r := range provider.References {
			if r.Object.Kind.Name == "KubernetesCluster" {
				return r.Object
			}
		}
	}
	return nil
}

// holds says whether data goes with an object: a cluster, something inside a storage cluster, a virtual machine, or a
// system that Bootwright installed.
func holds(o *input.Object) bool {
	if o.Kind.Name == "Machine" {
		return o.Get("spec.os.install") != nil || o.Get("spec.os.provided") == nil && !Physical(o)
	}
	return o.Kind.Name == "KubernetesCluster" || o.Kind.Name == "StorageCluster" || o.Kind.MemberOf != ""
}

func what(o *input.Object) string {
	switch {
	case o.Kind.Name == "Machine" && Physical(o):
		return "the system on " + o.ID()
	case o.Kind.Name == "Machine":
		return "the virtual machine " + o.ID() + " with its disks"
	case o.Kind.Name == "KubernetesCluster":
		return o.ID() + " with everything on it"
	}
	return o.ID() + " with its data"
}

// rootDisk says which disk an installer writes, and what is lost with it.
func rootDisk(machine *input.Object) string {
	disk, _ := machine.Get("spec.hardware.rootDisk").(map[string]any)
	switch {
	case disk["discover"] != nil: // DISKS-7, DISKS-9
		return "the one blank disk that `rootDisk.discover` finds, or the one that an earlier try of this context marked"
	case disk["onInstall"] == "overwrite":
		return "root disk " + DiskName(disk) + ", with all its data"
	}
	return "root disk " + DiskName(disk) + ", when it is blank or an earlier try of this context marked it"
}

func disksOf(m *input.Model, cluster *input.Object) []string {
	var found []string
	for _, member := range Members(m, cluster) {
		found = append(found, dataDisks(member, "")...)
	}
	return found
}

// dataDisks names those with this `onInstall`, or all.
func dataDisks(machine *input.Object, onInstall string) []string {
	var found []string
	disks, _ := machine.Get("spec.hardware.dataDisks").([]any)
	for _, one := range disks {
		disk := one.(map[string]any)
		if onInstall == "" || disk["onInstall"] == onInstall {
			found = append(found, machine.ID()+": data disk "+DiskName(disk))
		}
	}
	return found
}

// DiskName gives what tells a disk from others.
func DiskName(disk map[string]any) string {
	var words []string
	for _, name := range []string{"serialNumber", "wwn", "sizeBytes"} {
		if disk[name] != nil {
			words = append(words, fmt.Sprintf("%s %v", name, disk[name]))
		}
	}
	return strings.Join(words, ", ")
}
