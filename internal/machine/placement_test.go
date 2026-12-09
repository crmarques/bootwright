package machine

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// placementCatalog names "services" as a managed Proxy's host, "hypervisor" as
// a libvirt provider's host and "node" only as a cluster node.
func placementCatalog(machine api.Object) api.Catalog {
	return api.NewCatalog([]api.Object{
		object(api.Environment, "env", m("domains", m("base", "example.test"), "remoteMachinesAccessKey", m("keyRef", "fleet-key"))),
		object(api.Secret, "fleet-key", m("type", "sshKeyPair")),
		object(api.Proxy, "egress", m("management", "managed", "implementation", "squid", "machineRef", "services")),
		object(api.InfraProvider, "lab", m("libvirt", m("machineRef", "hypervisor", "uri", "qemu:///system"))),
		object(api.OpenShiftCluster, "cluster", m("nodes", list(m("name", "master", "role", "master", "machineRef", "node")))),
		machine,
	})
}

func admitPlacementHost(machine api.Object) []api.Issue {
	normalized, _ := Normalize(machine, placementCatalog(machine))
	return Validate(normalized, placementCatalog(normalized))
}

func providedHost(name string, ssh api.Value) api.Object {
	return object(api.Machine, name, m("os", m("provided", m()), "access", m("ssh", ssh)))
}

func TestDedicatedLifecycleLoginPreservesSessionAccess(t *testing.T) {
	host := providedHost("services", m("user", "ops", "auth", m("passwordRef", "session-password")))
	host = host.WithSpec(host.Spec().WithPath(list(m("name", "ssh", "address", "192.0.2.10")), "network", "addresses").
		WithPath(m("user", "automation", "privilege", "sudo", "privateKeyRef", "automation-key", "knownHostsRef", "host-pin"), "access", "lifecycle"))
	normalized, _ := Normalize(host, placementCatalog(host))
	if issues := privilegeInvariants(Validate(normalized, placementCatalog(normalized))); len(issues) != 0 {
		t.Fatalf("privilege issues: %v", issues)
	}
	session, ok := SSH(normalized)
	if !ok || session.User != "ops" || session.PasswordRef != "session-password" {
		t.Fatalf("session = %+v", session)
	}
	place, err := PlacementFor(normalized, "controller")
	if err != nil || !place.PinnedSSH() || !place.Sudo() || place.User != "automation" ||
		place.Address != session.Address || !slices.Equal(place.SecretReferences(), []string{"automation-key", "host-pin"}) {
		t.Fatalf("placement = %+v, err = %v", place, err)
	}
	refused := normalized.WithSpec(normalized.Spec().WithPath(api.StringValue("direct"), "access", "lifecycle", "privilege"))
	if _, err := PlacementFor(refused, "controller"); err == nil {
		t.Fatal("a non-root lifecycle user with direct privileges was admitted")
	}
	if issues := validatePlacementHost(refused, placementCatalog(refused)); len(issues) != 1 || issues[0].Field != "$.spec.access.lifecycle" {
		t.Fatalf("validation accepted an invalid lifecycle privilege: %v", issues)
	}
	unused := normalized.WithSpec(normalized.Spec().WithPath(list(m("name", "ssh", "address", "192.0.2.10")), "network", "addresses"))
	if issues := validatePlacementHost(unused, api.NewCatalog([]api.Object{unused})); len(issues) != 1 {
		t.Fatalf("validation accepted an unused lifecycle login: %v", issues)
	}
	named := normalized.WithSpec(normalized.Spec().WithPath(m(), "os", "provided", "hostname"))
	if issues := validatePlacementHost(named, api.NewCatalog([]api.Object{named})); len(issues) != 0 {
		t.Fatalf("validation refused a lifecycle login that sets the hostname: %v", issues)
	}
	if got, ok := LifecyclePlacement(normalized, placementCatalog(normalized)); !ok || got != place {
		t.Fatalf("inspect placement = %+v; want %+v", got, place)
	}
}

func privilegeInvariants(issues []api.Issue) []string {
	var fields []string
	for _, issue := range issues {
		if issue.Code == "api.invariant" && issue.Field == "$.spec.access.ssh.user" {
			fields = append(fields, issue.Field)
		}
	}
	return fields
}

func TestALifecyclePlacementHostConnectsAsRoot(t *testing.T) {
	key := m("privateKeyRef", "services-key")
	for name, tc := range map[string]struct {
		machine api.Object
		field   string
	}{
		"managed service host as another account":  {providedHost("services", m("user", "operator", "auth", key)), "$.spec.access.ssh.user"},
		"libvirt provider host as another account": {providedHost("hypervisor", m("user", "operator", "auth", key)), "$.spec.access.ssh.user"},
		"operator identity as another account":     {providedHost("services", m("user", "operator", "auth", m("operatorIdentity", m()))), "$.spec.access.ssh.user"},
		"installed host of a libvirt provider":     {object(api.Machine, "hypervisor", m("os", m("install", m("profileRef", "rhel")))), "$.spec.access.ssh.user"},
	} {
		t.Run(name, func(t *testing.T) {
			if issues := admitPlacementHost(tc.machine); !slices.Equal(privilegeInvariants(issues), []string{tc.field}) {
				t.Fatalf("a placement host that cannot connect as root without escalation was admitted: %v", issues)
			}
		})
	}
	for name, machine := range map[string]api.Object{
		"cluster node as another account": providedHost("node", m("user", "operator", "auth", key)),
		"operator identity with no user":  providedHost("services", m("auth", m("operatorIdentity", m()))),
		"root host":                       providedHost("services", m("user", "root", "auth", key, "knownHostsRef", "services-host-key")),
	} {
		t.Run(name, func(t *testing.T) {
			if issues := admitPlacementHost(machine); len(issues) != 0 {
				t.Fatalf("issues = %v", issues)
			}
		})
	}
	if issues := admitPlacementHost(object(api.Machine, "services", m("os", m("install", m("profileRef", "rhel"))))); len(privilegeInvariants(issues)) != 0 {
		t.Fatalf("an installed host of a managed service, whose services escalate as its installation configured, was refused its account: %v", issues)
	}
	host := func(ssh api.Value) api.Object {
		return object(api.Machine, "services", m("os", m("provided", m()), "network", m("addresses", list(m("name", "ip", "address", "192.0.2.2"))), "access", m("ssh", ssh)))
	}
	root := m("addressRef", "ip", "auth", key, "knownHostsRef", "services-host-key")
	for _, ssh := range []api.Value{root, root.With("user", api.StringValue("root"))} {
		if placement, err := PlacementFor(host(ssh), "controller"); err != nil || placement.User != "root" {
			t.Fatalf("placement = %+v (%v)", placement, err)
		}
	}
	for name, ssh := range map[string]api.Value{
		"another account": root.With("user", api.StringValue("operator")),
	} {
		t.Run("placement refuses "+name, func(t *testing.T) {
			_, err := PlacementFor(host(ssh), "controller")
			if reported := diagnostics.Of(err); err == nil || len(reported) != 1 || reported[0].Code != machinePlacementEscalates.Code {
				t.Fatalf("placement = %v", reported)
			}
		})
	}
}

// A placement binds its SSH identity and host key and names no escalation
// Secret, so one frozen by a build that still recorded it does not read as a
// placement, and the request carrying it refuses rather than decoding a field
// nothing uses.
func TestAPlacementNeverBindsAnEscalationSecret(t *testing.T) {
	decoder := json.NewDecoder(strings.NewReader(`{"address":"192.0.2.2","connection":"ssh","knownHostsRef":"services-host-key",` +
		`"machine":"services","port":22,"privateKeyRef":"services-key","sudoPasswordRef":"services-sudo","user":"root"}`))
	decoder.DisallowUnknownFields()
	var escalating Placement
	if err := decoder.Decode(&escalating); err == nil {
		t.Fatalf("a placement naming an escalation Secret was read: %+v", escalating)
	}
	frozen := Placement{
		Address: "192.0.2.2", Connection: ConnectionSSH, KnownHostsRef: "services-host-key", Machine: "services",
		Port: 22, PrivateKeyRef: "services-key", User: "root",
	}
	if got := frozen.SecretReferences(); !slices.Equal(got, []string{"services-key", "services-host-key"}) {
		t.Fatalf("secret references = %v", got)
	}
}

// A service on a Machine Bootwright installs takes the installed arm: its
// install address on port 22 as the account and fleet key its effective access
// names, with no host-key Secret, while an OS-ready Machine and the controller
// keep PlacementFor's arms and a consumer's PlacementFor still refuses it.
func TestAServiceOnAnInstalledMachineTakesTheInstalledArm(t *testing.T) {
	addresses := list(m("name", "fqdn", "address", "mirror.example.test"), m("name", "ip", "address", "198.51.100.20"))
	installed := func(ssh api.Value) api.Object {
		spec := m("os", m("install", m("profileRef", "rhel")), "network", m("installAddressRef", "ip", "addresses", addresses))
		if ssh.Present() {
			spec = spec.With("access", m("ssh", ssh))
		}
		return object(api.Machine, "mirror", spec)
	}
	effective := m("addressRef", "ip", "port", api.IntegerValue("22"), "user", "bootwright", "auth", m("privateKeyRef", "fleet-key"))
	placement, err := ServicePlacementFor(installed(effective), "controller")
	want := Placement{Address: "198.51.100.20", Connection: ConnectionInstalled, Machine: "mirror", Port: 22, PrivateKeyRef: "fleet-key", User: "bootwright"}
	if err != nil || placement != want || !placement.Installed() || len(placement.SecretReferences()) != 1 {
		t.Fatalf("placement = %+v (%v)", placement, err)
	}
	for name, ssh := range map[string]api.Value{
		"another address": effective.With("addressRef", api.StringValue("fqdn")),
		"another port":    effective.With("port", api.IntegerValue("2222")),
		"no key":          effective.With("auth", m("operatorIdentity", m())),
		"no access":       {},
	} {
		if _, err := ServicePlacementFor(installed(ssh), "controller"); err == nil {
			t.Fatalf("a service on an installed Machine reached by %s was placed", name)
		}
	}
	if _, err := PlacementFor(installed(effective), "controller"); err == nil {
		t.Fatal("a consumer's placement reached a Machine Bootwright installs")
	}
	if placement, err := ServicePlacementFor(installed(effective), "mirror"); err != nil || !placement.Local() {
		t.Fatalf("the controller Machine was placed %+v (%v)", placement, err)
	}
	provided := providedHost("services", m("addressRef", "ip", "auth", m("privateKeyRef", "services-key"), "knownHostsRef", "services-host-key"))
	provided = provided.WithSpec(provided.Spec().With("network", m("addresses", addresses)))
	if placement, err := ServicePlacementFor(provided, "controller"); err != nil || placement.Connection != ConnectionSSH {
		t.Fatalf("an OS-ready Machine was placed %+v (%v)", placement, err)
	}
}

func TestBootstrapUsesOneExplicitPrivilegeAndCredentialForItsOwnUser(t *testing.T) {
	for _, test := range []struct {
		bootstrap Bootstrap
		want      bool
	}{
		{Bootstrap{Auth: "operatorIdentity", Sudo: true}, true},
		{Bootstrap{User: "operator", Auth: "passwordRef", AuthRef: "login", Sudo: true, SudoRef: "sudo"}, true},
		{Bootstrap{User: "root", Auth: "privateKeyRef", AuthRef: "root-key"}, true},
		{Bootstrap{User: "root", Auth: "askPassword", Sudo: true, SudoPrompt: true}, false},
		{Bootstrap{User: "automation", Auth: "askPassword", Sudo: true}, false},
		{Bootstrap{Auth: "passwordRef", AuthRef: "login", Sudo: true}, false},
		{Bootstrap{User: "operator", Auth: "askPassword", Sudo: true, SudoPrompt: true, SudoRef: "sudo"}, false},
		{Bootstrap{User: "operator", Auth: "other", Sudo: true}, false},
	} {
		if got := test.bootstrap.Valid("automation"); got != test.want {
			t.Errorf("%+v qualified = %t, want %t", test.bootstrap, got, test.want)
		}
	}
}

// A placement's arm and fields agree: a local placement carries no SSH
// access, and an SSH one pins its endpoint, identity and host key.
func TestPlacementCheckRefusesSSHMaterialOnALocalPlacement(t *testing.T) {
	t.Parallel()
	local := Placement{Connection: ConnectionLocal, Machine: "controller"}
	ssh := Placement{Connection: ConnectionSSH, Machine: "host", Address: "192.0.2.10", Port: 22, User: "root", PrivateKeyRef: "key", KnownHostsRef: "pin"}
	for name, placement := range map[string]Placement{"local": local, "ssh": ssh} {
		if err := placement.Check(); err != nil {
			t.Errorf("the %s placement refuses: %v", name, err)
		}
	}
	refused := map[string]Placement{"unnamed": {Connection: ConnectionLocal}, "unpinned ssh": {Connection: ConnectionSSH, Machine: "host", Address: "192.0.2.10", Port: 22, User: "root", PrivateKeyRef: "key"}}
	for field, set := range map[string]func(*Placement){
		"address": func(p *Placement) { p.Address = "192.0.2.10" }, "port": func(p *Placement) { p.Port = 22 }, "user": func(p *Placement) { p.User = "root" },
		"identity": func(p *Placement) { p.PrivateKeyRef = "key" }, "host key": func(p *Placement) { p.KnownHostsRef = "pin" },
	} {
		placement := local
		set(&placement)
		refused["local with "+field] = placement
	}
	for name, placement := range refused {
		if placement.Check() == nil {
			t.Errorf("the %s placement passes its check", name)
		}
	}
}
