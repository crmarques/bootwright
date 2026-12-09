package machine

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func selinuxMachine(arm string, management string) api.Object {
	os := api.MapValue(api.FieldValue{Name: arm, Value: api.MapValue()})
	if arm == "install" {
		os = api.MapValue(api.FieldValue{Name: "install", Value: api.MapValue(api.FieldValue{Name: "profileRef", Value: api.StringValue("rhel")})})
	}
	fields := []api.FieldValue{{Name: "os", Value: os}}
	if management != "" {
		fields = append(fields, api.FieldValue{Name: "selinux", Value: api.MapValue(api.FieldValue{Name: "management", Value: api.StringValue(management)})})
	}
	return api.NewObject(api.Machine, "host", api.Value{}, api.MapValue(fields...))
}

func selinuxProfile(mode string) api.Object {
	var security []api.FieldValue
	if mode != "" {
		security = append(security, api.FieldValue{Name: "selinux", Value: api.MapValue(api.FieldValue{Name: "mode", Value: api.StringValue(mode)})})
	}
	return api.NewObject(api.MachineInstallProfile, "rhel", api.Value{}, api.MapValue(api.FieldValue{Name: "customizations", Value: api.MapValue(
		api.FieldValue{Name: "security", Value: api.MapValue(security...)})}))
}

func TestSELinuxOmissionFollowsTheLifecycleAndTheInstallProfile(t *testing.T) {
	for _, test := range []struct {
		arm, management, mode, want string
	}{
		{"provided", "", "", SELinuxExternal},
		{"provided", "managed", "", SELinuxManaged},
		{"install", "", "", SELinuxManaged},
		{"install", "", "enforcing", SELinuxManaged},
		{"install", "", "permissive", SELinuxExternal},
		{"install", "", "disabled", SELinuxExternal},
		{"install", "external", "", SELinuxExternal},
		{"clusterInstalled", "", "", SELinuxExternal},
	} {
		object := selinuxMachine(test.arm, test.management)
		if got := SELinuxManagement(object, api.NewCatalog([]api.Object{object, selinuxProfile(test.mode)})); got != test.want {
			t.Errorf("%s with management %q and profile mode %q resolves %q, want %q", test.arm, test.management, test.mode, got, test.want)
		}
	}
}

func TestManagedSELinuxRefusesAtValidateWhereItCannotHold(t *testing.T) {
	for _, test := range []struct {
		name   string
		object api.Object
		mode   string
		want   string
	}{
		{"a non-enforcing profile", selinuxMachine("install", "managed"), "permissive", "sets security.selinux.mode to permissive or disabled"},
		{"a downstream installer", selinuxMachine("clusterInstalled", "managed"), "", "downstream installer owns"},
		{"a provided host without lifecycle access", selinuxMachine("provided", "managed"), "", "pinned lifecycle SSH access"},
	} {
		issues := validateSELinux(test.object, api.NewCatalog([]api.Object{test.object, selinuxProfile(test.mode)}))
		if len(issues) != 1 || issues[0].Field != "$.spec.selinux.management" || !strings.Contains(issues[0].Message, test.want) {
			t.Errorf("%s: issues = %+v", test.name, issues)
		}
	}
	object := selinuxMachine("install", "managed")
	if issues := validateSELinux(object, api.NewCatalog([]api.Object{object, selinuxProfile("enforcing")})); len(issues) != 0 {
		t.Errorf("managed over an enforcing profile refuses: %+v", issues)
	}
	external := selinuxMachine("install", "external")
	if issues := validateSELinux(external, api.NewCatalog([]api.Object{external, selinuxProfile("disabled")})); len(issues) != 0 {
		t.Errorf("external over a disabled profile refuses: %+v", issues)
	}
}
