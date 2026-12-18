package plan

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// InventoryID names the RAM-only inventory step of a bare-metal Machine
// (MACHINES-33).
func InventoryID(machine string) string { return api.Machine.ID(machine) + "/inventory" }

// inventoryMedia names the MachineImage and ArtifactServer that serve the
// inventory image of a Machine (MACHINES-48), or empty names.
func (g *graph) inventoryMedia(name string, spec *api.MachineSpec) (image, server string) {
	if spec.OS.Install != nil {
		profile, ok := g.index[api.MachineInstallProfile.ID(spec.OS.Install.ProfileRef)].Spec.(*api.MachineInstallProfileSpec)
		if ok && profile.Installer != nil {
			return profile.Installer.ImageRef, profile.Installer.ArtifactServer.ServerRef
		}
		return "", ""
	}
	for _, o := range g.b.Objects {
		c, ok := o.Spec.(*api.OpenShiftClusterSpec)
		if !ok {
			continue
		}
		media, ok := c.Install.MediaServer()
		if !ok {
			continue
		}
		for _, n := range c.Nodes {
			if n.MachineRef == name {
				server = media.ServerRef
			}
		}
	}
	return spec.Hardware.MaintenanceImageRef, server
}

// inventory adds the inventory step of an overwrite bare-metal Machine, or
// of any bare-metal Machine in the plan of machine discover, and returns its id, or "" when the Machine has none. The step also waits for
// what the Machine's OpenShift install needs besides its Machines, so the
// report it proves is fresh when that install starts.
func (g *graph) inventory(o api.Object, spec *api.MachineSpec, machine Step) (string, error) {
	h := spec.Hardware
	if h == nil || h.HostRef == "" || !h.OverwritesRoot() && !g.discover || spec.OS.Provided != nil {
		return "", nil
	}
	image, server := g.inventoryMedia(o.Metadata.Name, spec)
	if image == "" || server == "" {
		return "", nil
	}
	key := o.Identity()
	needs := append(slices.Clone(machine.Needs), api.MachineImage.ID(image), api.ArtifactServer.ID(server))
	for _, c := range g.b.Objects {
		cluster, ok := c.Spec.(*api.OpenShiftClusterSpec)
		if !ok || g.discover || !slices.ContainsFunc(cluster.Nodes, func(n api.OpenShiftNode) bool { return n.MachineRef == o.Metadata.Name }) {
			continue
		}
		for _, need := range g.b.Needs[c.Identity()] {
			if !strings.HasPrefix(need, api.Machine.ID("")) && !g.reaches(need, key) {
				needs = append(needs, need)
			}
		}
	}
	slices.Sort(needs)
	s := Step{ID: InventoryID(o.Metadata.Name), Object: key, Action: "inventory", Timeout: "1h", Needs: slices.Compact(needs)}
	return s.ID, g.add(s, []any{h.HostRef, h.RootDisk, h.DataDisks, image, server})
}

// reaches reports whether the object from needs the object to, directly or
// through other objects.
func (g *graph) reaches(from, to string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(id string) bool {
		if id == to {
			return true
		}
		if seen[id] {
			return false
		}
		seen[id] = true
		return slices.ContainsFunc(g.b.Needs[id], walk)
	}
	return walk(from)
}
