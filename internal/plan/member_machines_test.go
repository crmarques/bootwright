package plan

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: PLAN-9
func TestMemberMachinesGolden(t *testing.T) {
	var out strings.Builder
	for _, source := range goldenSources(t) {
		for _, o := range resolveSource(t, source.files).Objects {
			if m, ok := o.Spec.(api.MemberMachiner); ok {
				out.WriteString(source.name + " | " + o.Identity() + " | " + strings.Join(m.MemberMachines(), ",") + "\n")
			}
		}
	}
	matchesGolden(t, "member-machines.golden", out.String())
}
