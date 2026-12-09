package installation

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestAManagedInstalledMachineWithoutAProfileModeInstallsEnforcing(t *testing.T) {
	for _, test := range []struct {
		management, mode, want string
	}{
		{"", "", "enforcing"},
		{"managed", "", "enforcing"},
		{"external", "", ""},
		{"", "permissive", "permissive"},
		{"external", "disabled", "disabled"},
	} {
		install := api.MapValue(api.FieldValue{Name: "install", Value: api.MapValue(api.FieldValue{Name: "profileRef", Value: api.StringValue("rhel")})})
		fields := []api.FieldValue{{Name: "os", Value: install}}
		if test.management != "" {
			fields = append(fields, api.FieldValue{Name: "selinux", Value: api.MapValue(api.FieldValue{Name: "management", Value: api.StringValue(test.management)})})
		}
		machine := api.NewObject(api.Machine, "host", api.Value{}, api.MapValue(fields...))
		var security []api.FieldValue
		if test.mode != "" {
			security = append(security, api.FieldValue{Name: "selinux", Value: api.MapValue(api.FieldValue{Name: "mode", Value: api.StringValue(test.mode)})})
		}
		customizations := api.MapValue(api.FieldValue{Name: "security", Value: api.MapValue(security...)})
		profile := api.NewObject(api.MachineInstallProfile, "rhel", api.Value{}, api.MapValue(api.FieldValue{Name: "customizations", Value: customizations}))
		if got := selinuxMode(api.NewCatalog([]api.Object{machine, profile}), machine, customizations); got != test.want {
			t.Errorf("management %q with profile mode %q renders %q, want %q", test.management, test.mode, got, test.want)
		}
	}
}

func TestAManagedInstalledMachineCompletesOnlyWithItsSELinuxProof(t *testing.T) {
	for _, management := range []string{"managed", "external"} {
		request := Request{Address: "198.51.100.11", ExpectedRelease: "9.8", SELinux: management}
		request.freezeDerived()
		if request.Requires.SELinux != (management == "managed") {
			t.Fatalf("%s management requires the SELinux proof = %v", management, request.Requires.SELinux)
		}
		complete := Evidence{
			Address: NewAddressText(request.Address), HostKey: NewGuestText("ssh-ed25519 AAAAHOST"), Image: true, Marker: NewGuestText("{}"),
			Postcondition: true, Power: "On", Reachable: true, Request: fixtureDigest,
			Network: true, NetworkReading: NetworkCompared, NetworkReboot: true, NetworkDifferences: []NetworkDifference{}, Update: UpdateEvidence{State: updateNone},
			OS: OSEvidence{ID: "rhel", VersionID: OSToken(request.ExpectedRelease)},
		}
		err := ValidatePresence(encode(t, complete), request, fixtureDigest, "{}")
		if (err == nil) != (management == "external") {
			t.Fatalf("%s management without the SELinux proof = %v", management, err)
		}
		complete.SELinux = true
		if err := ValidatePresence(encode(t, complete), request, fixtureDigest, "{}"); err != nil {
			t.Fatalf("%s management with the SELinux proof = %v", management, err)
		}
	}
}

func TestAnUnprovedManagedSELinuxRefusalNamesTheMachineAndTheNativeSteps(t *testing.T) {
	refused := selinuxUnproved(Request{Identity: Identity{Object: "host"}})
	if got := diagnostics.Of(refused); len(got) != 1 || !strings.Contains(got[0].Message, "Machine/host") || !strings.Contains(got[0].Remediation, "fixfiles -F onboot") {
		t.Fatalf("refusal = %+v", got)
	}
}
