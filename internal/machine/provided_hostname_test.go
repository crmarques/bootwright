package machine

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestProvidedHostnameSelectsARemotePinnedProvidedMachineWithAnFQDN(t *testing.T) {
	provided := m("os", m("provided", m("hostname", m())))
	contacts := m("addresses", list(m("name", "ssh", "address", "192.0.2.234"), m("name", "fqdn", "address", "witness.example.test")))
	access := m("ssh", m("addressRef", "ssh", "auth", m("privateKeyRef", "witness-admin"), "knownHostsRef", "witness-host-key"))
	remote := provided.WithPath(contacts, "network").WithPath(access, "access")
	noFQDN := provided.WithPath(m("addresses", list(m("name", "ssh", "address", "192.0.2.234"))), "network").WithPath(access, "access")
	for _, test := range []struct {
		name   string
		object api.Object
		want   string
	}{
		{"remote", object(api.Machine, "witness", remote), "witness.example.test"},
		{"controller", object(api.Machine, "controller", remote), ""},
		{"unpinned", object(api.Machine, "witness", provided.WithPath(contacts, "network")), ""},
		{"no fqdn", object(api.Machine, "witness", noFQDN), ""},
		{"installed", object(api.Machine, "witness", m("os", m("install", m()), "access", access).WithPath(contacts, "network")), ""},
		{"not requested", object(api.Machine, "witness", m("os", m("provided", m())).WithPath(contacts, "network").WithPath(access, "access")), ""},
	} {
		if got := ProvidedHostname(test.object, "controller"); got != test.want {
			t.Errorf("%s hostname = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestTheControllerRefusesAProvidedHostnameOptIn(t *testing.T) {
	environment := object(api.Environment, "example", m("controller", m("machineRef", "controller")))
	spec := m("os", m("provided", m("hostname", m())), "network", m("addresses", list(m("name", "ssh", "address", "192.0.2.234"), m("name", "fqdn", "address", "witness.example.test"))),
		"access", m("ssh", m("addressRef", "ssh", "auth", m("privateKeyRef", "witness-admin"), "knownHostsRef", "witness-host-key")))
	remote := object(api.Machine, "witness", spec)
	catalog := api.NewCatalog([]api.Object{environment, remote})
	if issues := validateProvidedHostname(remote, catalog); len(issues) != 0 {
		t.Fatalf("a pinned provided Machine asking for its hostname refused: %+v", issues)
	}
	for _, test := range []struct {
		machine api.Object
		message string
	}{
		{object(api.Machine, "controller", spec), "the controller keeps its own hostname"},
		{object(api.Machine, "unpinned", spec.WithPath(m("ssh", m("addressRef", "ssh")), "access")), "requires pinned lifecycle SSH access"},
		{object(api.Machine, "nameless", spec.WithPath(list(m("name", "ssh", "address", "192.0.2.234")), "network", "addresses")), "has none"},
	} {
		issues := validateProvidedHostname(test.machine, catalog)
		if len(issues) != 1 || issues[0].Field != "$.spec.os.provided.hostname" || !strings.Contains(issues[0].Message, test.message) {
			t.Errorf("%s issues = %+v, want %q", test.machine.Name(), issues, test.message)
		}
		if got := ProvidedHostname(test.machine, "controller"); got != "" {
			t.Errorf("%s selected the hostname %q", test.machine.Name(), got)
		}
	}
}
