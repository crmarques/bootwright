package machine

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestProvidedUpdateRequiresARemotePinnedPlacement(t *testing.T) {
	environment := object(api.Environment, "example", m("controller", m("machineRef", "controller")))
	provided := m("os", m("provided", m("updates", m("policy", "withinRelease", "release", "9.8"))))
	contacts := m("addresses", list(m("name", "ssh", "address", "192.0.2.234")))
	access := m("ssh", m("addressRef", "ssh", "auth", m("operatorIdentity", m())),
		"lifecycle", m("user", "maintenance", "privilege", "sudo", "privateKeyRef", "update-admin", "knownHostsRef", "host-key"))
	remote := object(api.Machine, "remote", provided.WithPath(contacts, "network").WithPath(access, "access"))
	catalog := api.NewCatalog([]api.Object{environment, remote})
	if got := validateProvidedUpdate(remote, catalog); len(got) != 0 {
		t.Fatal(got)
	}
	hosts, err := HardwareHosts(catalog, "controller")
	if err != nil || len(hosts) != 1 || !hosts[0].PinnedSSH() || !hosts[0].Sudo() {
		t.Fatalf("hardware claims = %+v, %v", hosts, err)
	}
	for _, test := range []struct {
		machine api.Object
		message string
	}{
		{object(api.Machine, "controller", provided), "cannot reboot the controller"},
		{object(api.Machine, "unpinned", provided.WithPath(contacts, "network")), "require pinned lifecycle SSH access"},
	} {
		issues := validateProvidedUpdate(test.machine, catalog)
		if len(issues) != 1 || !strings.Contains(issues[0].Message, test.message) {
			t.Errorf("%s issues = %+v, want %q", test.machine.Name(), issues, test.message)
		}
	}
}

func TestPackageTreePinRefusesAProfileThatUpdatesToTheNewestRelease(t *testing.T) {
	environment := object(api.Environment, "example", m("controller", m("machineRef", "controller")))
	latest := object(api.MachineInstallProfile, "dvd-9", m("os", m("family", "rhel", "version", "9", "architecture", "x86_64"),
		"installer", m("anaconda", m("packageSource", m("hostedTree", m("fromMedia", "local-media:rhel-9-x86_64-dvd.iso")))),
		"updates", m("policy", "toLatest")))
	catalog := api.NewCatalog([]api.Object{environment, latest})
	updates := m("policy", "toRelease", "release", "9.8", "pin", m("packageTree", m("profileRef", "dvd-9")))
	remote := object(api.Machine, "remote", m("os", m("provided", m("updates", updates))))
	issues := validateProvidedUpdate(remote, catalog)
	if len(issues) != 1 || issues[0].Field != "$.spec.os.provided.updates.pin.packageTree.profileRef" ||
		issues[0].Message != "MachineInstallProfile/dvd-9 declares spec.updates.policy toLatest and no minor, so its hosted DVD cannot pin RHEL 9.8" ||
		issues[0].Remediation != "select a hosted DVD profile that declares spec.os.version 9.8 under another spec.updates.policy" {
		t.Fatalf("a toLatest profile pinning a provided minor: %+v", issues)
	}
}

func TestPackageTreePinRequiresAHostedRHELDVDOfTheRelease(t *testing.T) {
	environment := object(api.Environment, "example", m("controller", m("machineRef", "controller")))
	tree := m("hostedTree", m("fromMedia", "local-media:rhel-9.8-x86_64-dvd.iso"))
	profile := func(name, family, version string, source api.Value) api.Object {
		return object(api.MachineInstallProfile, name, m("os", m("family", family, "version", version, "architecture", "x86_64"),
			"installer", m("anaconda", m("packageSource", source))))
	}
	catalog := api.NewCatalog([]api.Object{environment,
		profile("dvd-9-8", "rhel", "9.8", tree), profile("dvd-9-6", "rhel", "9.6", tree),
		profile("subscribed", "rhel", "9.8", m("subscription", m())), profile("other", "centos", "9.8", tree)})
	contacts := m("addresses", list(m("name", "ssh", "address", "192.0.2.234")))
	access := m("ssh", m("addressRef", "ssh", "auth", m("operatorIdentity", m())),
		"lifecycle", m("user", "maintenance", "privilege", "sudo", "privateKeyRef", "update-admin", "knownHostsRef", "host-key"))
	pinned := func(profile string) api.Object {
		updates := m("policy", "toRelease", "release", "9.8", "pin", m("packageTree", m("profileRef", profile)))
		return object(api.Machine, "remote", m("os", m("provided", m("updates", updates))).WithPath(contacts, "network").WithPath(access, "access"))
	}
	if got := validateProvidedUpdate(pinned("dvd-9-8"), catalog); len(got) != 0 {
		t.Fatal(got)
	}
	for profile, message := range map[string]string{
		"dvd-9-6":    "declares RHEL 9.6 and spec.os.provided.updates.release is 9.8",
		"subscribed": "declares no hosted RHEL DVD",
		"other":      "declares no hosted RHEL DVD",
	} {
		issues := validateProvidedUpdate(pinned(profile), catalog)
		if len(issues) != 1 || issues[0].Field != "$.spec.os.provided.updates.pin.packageTree.profileRef" || !strings.Contains(issues[0].Message, message) {
			t.Errorf("%s issues = %+v, want %q", profile, issues, message)
		}
	}
}
