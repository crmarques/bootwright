package plan

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// memberMachines is the machine set each cluster object derives, in declared
// order, because callers append it to dependency edges and member lists.
func memberMachines(spec any) ([]string, bool) {
	var names []string
	switch s := spec.(type) {
	case *api.OpenShiftClusterSpec:
		for _, n := range s.Nodes {
			names = append(names, n.MachineRef)
		}
	case *api.CephClusterSpec:
		for _, h := range s.Topology.Hosts {
			names = append(names, h.MachineRef)
		}
	default:
		return nil, false
	}
	return names, true
}

// Proves: PLAN-9
func TestMemberMachinesGolden(t *testing.T) {
	var out strings.Builder
	for _, source := range goldenSources(t) {
		for _, o := range resolveSource(t, source.files).Objects {
			if names, ok := memberMachines(o.Spec); ok {
				out.WriteString(source.name + " | " + o.Identity() + " | " + strings.Join(names, ",") + "\n")
			}
		}
	}
	matchesGolden(t, "member-machines.golden", out.String())
}
