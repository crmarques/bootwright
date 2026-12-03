package lifecycle

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

var hostPreparations = []string{
	machine.EnrollmentFamily, machine.ProvidedHostnameFamily, machine.ProvidedRegistrationFamily,
	machine.ProvidedTimeFamily, machine.ProvidedUpdateFamily, machine.FirewallFamily,
}

// hostPreparationTable runs the engine's host-preparation passes over one
// Machine's claim, every subset of its preparations and one consumer of the
// claim, all in one stage, before and from the machines stage, and writes one
// row per block: the families it then waits for beyond the claim and the
// keys it will not share.
func hostPreparationTable(passes func([]reconciliation.BlockDefinition) []reconciliation.BlockDefinition) []string {
	claim := reconciliation.ObjectRef{Kind: string(api.Machine), Object: "m", Family: machine.HardwareFamily}
	var rows []string
	for _, stage := range []reconciliation.Stage{reconciliation.StageSubstrates, reconciliation.StageMachines} {
		for subset := range 1 << len(hostPreparations) {
			var present []string
			definitions := []reconciliation.BlockDefinition{{ID: "claim", Kind: string(api.Machine), Object: "m", Family: machine.HardwareFamily, Stage: stage}}
			for index, family := range hostPreparations {
				if subset&(1<<index) != 0 {
					present = append(present, family)
					definitions = append(definitions, reconciliation.BlockDefinition{ID: family, Kind: string(api.Machine), Object: "m", Family: family, Stage: stage, Requires: []reconciliation.ObjectRef{claim}})
				}
			}
			definitions = append(definitions, reconciliation.BlockDefinition{ID: "consumer", Kind: "CephCluster", Object: "c", Family: "ceph-core", Stage: stage, Requires: []reconciliation.ObjectRef{claim}})
			label := strings.Join(append([]string{string(stage)}, present...), " ")
			for _, definition := range passes(definitions) {
				if definition.ID == "claim" {
					continue
				}
				var waits []string
				for _, requirement := range definition.Requires {
					if requirement != claim {
						waits = append(waits, requirement.Family)
					}
				}
				rows = append(rows, fmt.Sprintf("[%s] %s waits %s keys %s", label, definition.ID, orNone(waits), orNone(definition.Exclusive)))
			}
		}
	}
	return rows
}

func orNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ",")
}

func engineHostPreparation(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	return dependOnProvidedUpdates(dependOnEnrollment(definitions))
}

// hostPreparationRowsHold names each stated row of the relation the table
// breaks: time waits for registration with no stage gate, a lone firewall
// takes no key, a firewall joins an open key, registration stays outside it.
func hostPreparationRowsHold(rows []string) []string {
	var broken []string
	for _, row := range []string{
		"[substrates os-provided-registration os-provided-time] os-provided-time waits os-provided-registration keys provided-os/m",
		"[substrates os-host-firewall] os-host-firewall waits none keys none",
		"[machines os-host-firewall] os-host-firewall waits none keys none",
		"[machines os-provided-update os-host-firewall] os-host-firewall waits none keys provided-os/m",
		"[machines os-provided-registration os-provided-update] os-provided-registration waits none keys none",
	} {
		if !slices.Contains(rows, row) {
			broken = append(broken, row)
		}
	}
	return broken
}

// TestTheHostPreparationTruthTableMatchesItsGolden pins the relation the two
// host-preparation passes write in testdata/host-preparation.golden.
func TestTheHostPreparationTruthTableMatchesItsGolden(t *testing.T) {
	rows := hostPreparationTable(engineHostPreparation)
	if broken := hostPreparationRowsHold(rows); len(broken) != 0 {
		t.Errorf("the relation no longer holds these rows: %q", broken)
	}
	matchesTextGolden(t, "host-preparation", []byte(strings.Join(rows, "\n")+"\n"))
}

// A planted extra edge or key moves the table and breaks its stated row.
func TestTheHostPreparationTruthTableShowsAPlantedEdgeOrKey(t *testing.T) {
	base := hostPreparationTable(engineHostPreparation)
	for name, plant := range map[string]func(*reconciliation.BlockDefinition){
		"edge": func(d *reconciliation.BlockDefinition) {
			d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: "m", Family: machine.ProvidedTimeFamily})
		},
		"key": func(d *reconciliation.BlockDefinition) { d.Exclusive = append(d.Exclusive, "provided-os/m") },
	} {
		planted := hostPreparationTable(func(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
			definitions = engineHostPreparation(definitions)
			for index := range definitions {
				if definitions[index].Family == machine.ProvidedRegistrationFamily && len(definitions) == 4 {
					plant(&definitions[index])
				}
			}
			return definitions
		})
		if slices.Equal(planted, base) {
			t.Errorf("a planted %s leaves the table unchanged", name)
		}
		if name == "key" && len(hostPreparationRowsHold(planted)) == 0 {
			t.Error("a planted key on registration leaves registration inside the key")
		}
	}
}
