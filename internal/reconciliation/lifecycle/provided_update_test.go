package lifecycle

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestProvidedUpdateWaitsForEnrollmentAndGatesMachineConsumers(t *testing.T) {
	machineRef := func(family string) reconciliation.ObjectRef {
		return reconciliation.ObjectRef{Kind: string(api.Machine), Object: "witness", Family: family}
	}
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		{ID: "enroll", Kind: string(api.Machine), Object: "witness", Family: machine.EnrollmentFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "update", Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedUpdateFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "firewall", Kind: string(api.Machine), Object: "witness", Family: machine.FirewallFamily},
		{ID: "ceph", Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily), machineRef(machine.FirewallFamily)}},
	}
	got, err := reconciliation.ResolveRequirements(dependOnProvidedUpdates(dependOnEnrollment(definitions)))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{nil, {"claim"}, {"claim", "enroll"}, {"enroll"}, {"claim", "enroll", "firewall", "update"}}
	for index, definition := range got {
		if !slices.Equal(definition.Dependencies, want[index]) {
			t.Errorf("%s dependencies = %v, want %v", definition.ID, definition.Dependencies, want[index])
		}
	}
	if !slices.Equal(got[2].Exclusive, []string{"host-config/witness"}) || !slices.Equal(got[2].Exclusive, got[3].Exclusive) {
		t.Fatal("the update and firewall must not run together")
	}
}

func TestProvidedHostnameGatesMachineConsumersAndSharesTheHostExclusion(t *testing.T) {
	machineRef := func(object, family string) reconciliation.ObjectRef {
		return reconciliation.ObjectRef{Kind: string(api.Machine), Object: object, Family: family}
	}
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		{ID: "hostname", Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedHostnameFamily, Requires: []reconciliation.ObjectRef{machineRef("witness", machine.HardwareFamily)}},
		{ID: "firewall", Kind: string(api.Machine), Object: "witness", Family: machine.FirewallFamily},
		{ID: "ceph", Stage: reconciliation.StageClusters, Requires: []reconciliation.ObjectRef{machineRef("witness", machine.HardwareFamily), machineRef("witness", machine.FirewallFamily)}},
		{ID: "clients", Stage: reconciliation.StageController, Requires: []reconciliation.ObjectRef{machineRef("witness", machine.HardwareFamily)}},
		{ID: "other-claim", Kind: string(api.Machine), Object: "other", Family: machine.HardwareFamily},
		{ID: "other-ceph", Stage: reconciliation.StageClusters, Requires: []reconciliation.ObjectRef{machineRef("other", machine.HardwareFamily)}},
	}
	got, err := reconciliation.ResolveRequirements(dependOnProvidedUpdates(dependOnEnrollment(definitions)))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{nil, {"claim"}, nil, {"claim", "firewall", "hostname"}, {"claim"}, nil, {"other-claim"}}
	for index, definition := range got {
		if !slices.Equal(definition.Dependencies, want[index]) {
			t.Errorf("%s dependencies = %v, want %v", definition.ID, definition.Dependencies, want[index])
		}
	}
	if !slices.Equal(got[1].Exclusive, []string{"host-config/witness"}) || !slices.Equal(got[1].Exclusive, got[2].Exclusive) {
		t.Fatal("the hostname and firewall must not run together")
	}
	if len(got[3].Exclusive) != 0 || len(got[4].Exclusive) != 0 || len(got[6].Exclusive) != 0 {
		t.Fatal("a consumer must not take the host exclusion")
	}
}

func TestProvidedHostnameAndUpdateOfOneMachineNeverOverlap(t *testing.T) {
	machineRef := reconciliation.ObjectRef{Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily}
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		{ID: "hostname", Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedHostnameFamily, Requires: []reconciliation.ObjectRef{machineRef}},
		{ID: "update", Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedUpdateFamily, Requires: []reconciliation.ObjectRef{machineRef}},
		{ID: "ceph", Stage: reconciliation.StageClusters, Requires: []reconciliation.ObjectRef{machineRef}},
	}
	got, err := reconciliation.ResolveRequirements(dependOnProvidedUpdates(dependOnEnrollment(definitions)))
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range got[1:3] {
		if !slices.Equal(definition.Exclusive, []string{"host-config/witness"}) {
			t.Errorf("%s exclusive = %v", definition.ID, definition.Exclusive)
		}
	}
	if want := []string{"claim", "hostname", "update"}; !slices.Equal(got[3].Dependencies, want) {
		t.Errorf("ceph dependencies = %v, want %v", got[3].Dependencies, want)
	}
}

func TestProvidedRegistrationPrecedesTheUpdateAndEveryMachineConsumer(t *testing.T) {
	machineRef := func(family string) reconciliation.ObjectRef {
		return reconciliation.ObjectRef{Kind: string(api.Machine), Object: "witness", Family: family}
	}
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		{ID: "enroll", Kind: string(api.Machine), Object: "witness", Family: machine.EnrollmentFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "registration", Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedRegistrationFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "update", Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedUpdateFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "firewall", Kind: string(api.Machine), Object: "witness", Family: machine.FirewallFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "ceph", Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily), machineRef(machine.FirewallFamily)}},
		{ID: "other", Kind: string(api.Machine), Object: "other", Family: machine.HardwareFamily},
		{ID: "other-ceph", Requires: []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: "other", Family: machine.HardwareFamily}}},
	}
	got, err := reconciliation.ResolveRequirements(dependOnProvidedUpdates(dependOnEnrollment(definitions)))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{nil, {"claim"}, {"claim", "enroll"}, {"claim", "enroll", "registration"}, {"claim", "enroll"}, {"claim", "enroll", "firewall", "registration", "update"}, nil, {"other"}}
	for index, definition := range got {
		if !slices.Equal(definition.Dependencies, want[index]) {
			t.Errorf("%s dependencies = %v, want %v", definition.ID, definition.Dependencies, want[index])
		}
	}
}

func TestProvidedRegistrationFollowsTheHostnameAndPrecedesTheUpdate(t *testing.T) {
	machineRef := func(family string) reconciliation.ObjectRef {
		return reconciliation.ObjectRef{Kind: string(api.Machine), Object: "witness", Family: family}
	}
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		{ID: "hostname", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedHostnameFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "registration", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedRegistrationFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "update", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedUpdateFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "ceph", Stage: reconciliation.StageClusters, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "firewall", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.FirewallFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
		{ID: "enroll", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.EnrollmentFamily, Requires: []reconciliation.ObjectRef{machineRef(machine.HardwareFamily)}},
	}
	got, err := reconciliation.ResolveRequirements(dependOnProvidedUpdates(dependOnEnrollment(definitions)))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{nil, {"claim", "enroll"}, {"claim", "enroll", "hostname"}, {"claim", "enroll", "registration"}, {"claim", "enroll", "hostname", "registration", "update"}, {"claim", "enroll"}, {"claim"}}
	for index, definition := range got {
		if !slices.Equal(definition.Dependencies, want[index]) {
			t.Errorf("%s dependencies = %v, want %v", definition.ID, definition.Dependencies, want[index])
		}
	}
	if len(got[2].Exclusive) != 0 {
		t.Errorf("the registration took the host exclusion %v", got[2].Exclusive)
	}
}

func TestProvidedTimeFollowsTheHostnameAndRegistrationAndPrecedesEveryMachineConsumer(t *testing.T) {
	machineRef := func(object, family string) reconciliation.ObjectRef {
		return reconciliation.ObjectRef{Kind: string(api.Machine), Object: object, Family: family}
	}
	hardware := []reconciliation.ObjectRef{machineRef("witness", machine.HardwareFamily)}
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		{ID: "clock", Stage: reconciliation.StageInfrastructureServices, Kind: string(api.NTPServer), Object: "clock"},
		{ID: "hostname", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedHostnameFamily, Requires: hardware},
		{ID: "registration", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedRegistrationFamily, Requires: hardware},
		{ID: "time", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedTimeFamily,
			Requires: []reconciliation.ObjectRef{hardware[0], {Kind: string(api.NTPServer), Object: "clock", Family: reconciliation.EveryBlock}}},
		{ID: "update", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.ProvidedUpdateFamily, Requires: hardware},
		{ID: "ceph", Stage: reconciliation.StageClusters, Requires: hardware},
		{ID: "firewall", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.FirewallFamily, Requires: hardware},
		{ID: "enroll", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.EnrollmentFamily, Requires: hardware},
		{ID: "controller-consumer", Stage: reconciliation.StageController, Requires: hardware},
		{ID: "other", Kind: string(api.Machine), Object: "other", Family: machine.HardwareFamily},
		{ID: "other-ceph", Stage: reconciliation.StageClusters, Requires: []reconciliation.ObjectRef{machineRef("other", machine.HardwareFamily)}},
	}
	got, err := reconciliation.ResolveRequirements(dependOnProvidedUpdates(dependOnEnrollment(definitions)))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"claim": nil, "clock": nil, "hostname": {"claim", "enroll"}, "registration": {"claim", "enroll", "hostname"},
		"time":     {"claim", "clock", "enroll", "hostname", "registration"},
		"update":   {"claim", "enroll", "registration", "time"},
		"ceph":     {"claim", "enroll", "hostname", "registration", "time", "update"},
		"firewall": {"claim", "enroll"}, "enroll": {"claim"}, "controller-consumer": {"claim", "enroll", "registration", "update"},
		"other": nil, "other-ceph": {"other"},
	}
	for _, definition := range got {
		if !slices.Equal(definition.Dependencies, want[definition.ID]) {
			t.Errorf("%s dependencies = %v, want %v", definition.ID, definition.Dependencies, want[definition.ID])
		}
		shared := slices.Contains(definition.Exclusive, "host-config/witness")
		if wantShared := slices.Contains([]string{"hostname", "time", "update", "firewall"}, definition.ID); shared != wantShared {
			t.Errorf("%s shares the host-config exclusion = %v, want %v", definition.ID, shared, wantShared)
		}
	}
}

func TestHostSELinuxFollowsTheProvidedStepsAndGatesMachineConsumers(t *testing.T) {
	hardware := []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily}}
	step := func(id, family string) reconciliation.BlockDefinition {
		return reconciliation.BlockDefinition{ID: id, Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: family, Requires: hardware}
	}
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		step("hostname", machine.ProvidedHostnameFamily), step("registration", machine.ProvidedRegistrationFamily),
		step("time", machine.ProvidedTimeFamily), step("update", machine.ProvidedUpdateFamily), step("selinux", machine.SELinuxFamily),
		step("firewall", machine.FirewallFamily),
		{ID: "ceph", Stage: reconciliation.StageClusters, Requires: hardware},
		{ID: "controller-consumer", Stage: reconciliation.StageController, Requires: hardware},
	}
	got, err := reconciliation.ResolveRequirements(dependOnProvidedUpdates(definitions))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"claim": nil, "hostname": {"claim"}, "registration": {"claim", "hostname"}, "time": {"claim", "hostname", "registration"},
		"update": {"claim", "registration", "time"}, "selinux": {"claim", "hostname", "registration", "time", "update"},
		"firewall": {"claim"}, "ceph": {"claim", "hostname", "registration", "selinux", "time", "update"},
		"controller-consumer": {"claim", "registration", "update"},
	}
	for _, definition := range got {
		if !slices.Equal(definition.Dependencies, want[definition.ID]) {
			t.Errorf("%s dependencies = %v, want %v", definition.ID, definition.Dependencies, want[definition.ID])
		}
		shared := slices.Contains(definition.Exclusive, reconciliation.HostConfigKey("witness"))
		if wantShared := slices.Contains([]string{"hostname", "time", "update", "selinux", "firewall"}, definition.ID); shared != wantShared {
			t.Errorf("%s shares the host-config exclusion = %v, want %v", definition.ID, shared, wantShared)
		}
	}
}

func TestHostSELinuxGatesOnlyRequirementsOfItsMachineKind(t *testing.T) {
	definitions := []reconciliation.BlockDefinition{
		{ID: "claim", Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily},
		{ID: "selinux", Stage: reconciliation.StageMachines, Kind: string(api.Machine), Object: "witness", Family: machine.SELinuxFamily,
			Requires: []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: "witness", Family: machine.HardwareFamily}}},
		{ID: "other-claim", Kind: "Other", Object: "witness", Family: machine.HardwareFamily},
		{ID: "foreign", Stage: reconciliation.StageClusters, Kind: "Other", Object: "consumer",
			Requires: []reconciliation.ObjectRef{{Kind: "Other", Object: "witness", Family: machine.HardwareFamily}}},
	}
	for _, definition := range dependOnHostSELinux(definitions) {
		if definition.ID == "foreign" && (len(definition.Requires) != 1 || len(definition.Exclusive) != 0) {
			t.Fatalf("a requirement of another kind was gated on the Machine's SELinux: %+v", definition)
		}
	}
}
