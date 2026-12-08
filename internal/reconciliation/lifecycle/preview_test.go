package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/trust"
)

// A fresh plan previews the very decision a fresh apply registers. A preview
// that succeeds is followed by an apply that registers exactly the plan it
// showed, and a preview that refuses reports the refusal apply makes before it
// registers anything, with the same code, message and remedy. Either way the
// preview writes, binds and locks nothing a read does not.
func TestFreshPlanAndApplyShareOneDecision(t *testing.T) {
	t.Parallel()
	controlled := append([]reconciliation.BlockDefinition{
		stagedDefinition("controller-prerequisites", reconciliation.StageController),
	}, nestedDefinitions()...)
	cases := []struct {
		name        string
		definitions []reconciliation.BlockDefinition
		prepare     func(*harness)
		stages      []string
		// refusal is the code both verbs report, or empty for a plan both
		// accept.
		refusal string
	}{
		{name: "a valid plan", definitions: nestedDefinitions()},
		{name: "a valid selection", definitions: nestedDefinitions(), stages: []string{"substrates"}},
		{
			name: "an unsupported shape", definitions: nestedDefinitions(), refusal: "plan.object-unsupported",
			prepare: func(h *harness) {
				h.capability.unsupported = []Refusal{{Kind: "OpenShiftCluster", Name: "sno", Reason: "unsupported"}}
			},
		},
		{
			name: "an unclaimed kind", definitions: nestedDefinitions(), refusal: "plan.object-unsupported",
			prepare: func(h *harness) {
				h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: withEnabledPlaybook()} })
			},
		},
		{name: "a zero-block plan", refusal: "engine.request-defect"},
		{name: "a stage boundary", definitions: controlled, stages: []string{"infrastructure-services"}, refusal: "apply.stage-empty"},
		{
			name: "its own sockets in conflict", definitions: nestedDefinitions(), refusal: "plan.socket-conflict",
			prepare: func(h *harness) { h.capability.reservations = conflictingSockets() },
		},
		{
			name: "a wildcard beside its own endpoint socket", definitions: nestedDefinitions(),
			prepare: func(h *harness) {
				h.capability.reservations = append(reservationOf("alpha"), infrastructureservices.HostReservation{
					Context: testContextName, Kind: "proxy", Service: "beta", Keys: []string{"socket:0.0.0.0:3128", "socket:192.0.2.1:3128"},
				})
			},
		},
		{
			name: "its own sockets in conflict on one SSH host", definitions: nestedDefinitions(), refusal: "plan.socket-conflict",
			prepare: func(h *harness) { h.capability.sshClaims = sshSockets("services", "services") },
		},
		{
			name: "one socket on two SSH hosts", definitions: nestedDefinitions(),
			prepare: func(h *harness) { h.capability.sshClaims = sshSockets("services", "storage") },
		},
		{
			name: "its own sockets in conflict through two Machines on one SSH host", definitions: nestedDefinitions(), refusal: "plan.socket-conflict",
			prepare: func(h *harness) { h.capability.sshClaims = sshSockets("services", "alias") },
		},
		{
			name: "one socket at one SSH address and two ports", definitions: nestedDefinitions(),
			prepare: func(h *harness) { h.capability.sshClaims = sshSockets("services", "forwarded") },
		},
		{
			name: "an SSH host's socket that the controller also claims", definitions: nestedDefinitions(),
			prepare: func(h *harness) {
				h.capability.reservations = reservationOf("alpha")
				h.capability.sshClaims = []SSHReservation{sshClaim("services", reservationOf("beta")[0])}
			},
		},
		{
			name: "a controller socket claimed again through loopback SSH", definitions: nestedDefinitions(), refusal: "plan.socket-conflict",
			prepare: func(h *harness) {
				h.capability.reservations = reservationOf("alpha")
				h.capability.sshClaims = []SSHReservation{sshClaim("loopback", reservationOf("beta")[0])}
			},
		},
		{
			name: "a controller socket claimed again through the controller's own address", definitions: nestedDefinitions(), refusal: "plan.socket-conflict",
			prepare: func(h *harness) {
				h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: withControllerAddress()} })
				h.capability.reservations = reservationOf("alpha")
				h.capability.sshClaims = []SSHReservation{sshClaim("declared", reservationOf("beta")[0])}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newPlannedHarness(t, tc.definitions)
			if tc.prepare != nil {
				tc.prepare(h)
			}
			before := countWrites(h)
			preview, previewErr := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab", Stages: tc.stages})
			assertNothingWritten(t, h, before)
			result, applyErr := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true, Stages: tc.stages})
			if tc.refusal != "" {
				agreeOnRefusal(t, h, tc.refusal, previewErr, applyErr)
				return
			}
			if previewErr != nil || applyErr != nil {
				t.Fatalf("preview = %v, apply = %v", previewErr, applyErr)
			}
			agreeOnPlan(t, h, preview, result)
		})
	}
}

// conflictingSockets is two of one context's own services on one port, one of
// them bound to a wildcard, so they could never both listen.
func conflictingSockets() []infrastructureservices.HostReservation {
	return append(reservationOf("alpha"), infrastructureservices.HostReservation{
		Context: testContextName, Kind: "proxy", Service: "beta", Keys: []string{"socket::::8443", "socket:fd00::1:8443"},
	})
}

// Two of one context's own blocks whose controller sockets conflict are
// refused while the context plans, naming both and the socket each claims,
// rather than failing at run time when the second one starts listening.
func TestAPlanWhoseOwnSocketsConflictNamesBoth(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.reservations = conflictingSockets()
	_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "plan.socket-conflict" ||
		reported[0].Message != "this context's artifact-server alpha at 192.0.2.1:8443 and proxy beta at [::]:8443 cannot both listen on the controller" ||
		reported[0].Remediation != "give one of them another bind address or port" {
		t.Fatalf("refusal = %+v (%v)", reported, err)
	}
}

// sshEndpoints is the SSH address and port each test Machine's placement
// reaches: services and storage are two hosts, alias reaches the host services
// does, forwarded reaches services' address at another port, loopback reaches
// the controller, and declared reaches the address withControllerAddress
// gives the controller.
var sshEndpoints = map[string]struct {
	address string
	port    int
}{
	"services": {"192.0.2.10", 22}, "storage": {"192.0.2.20", 22}, "alias": {"192.0.2.10", 22},
	"forwarded": {"192.0.2.10", 2222}, "loopback": {"127.0.0.1", 22}, "declared": {"192.0.2.1", 22},
	"ipv6": {"fd00::10", 22},
}

// sshClaim is one claim placed through a test Machine's SSH access.
func sshClaim(machine string, reservation infrastructureservices.HostReservation) SSHReservation {
	endpoint := sshEndpoints[machine]
	return SSHReservation{Machine: machine, Address: endpoint.address, Port: endpoint.port, KnownHostsRef: machine + "-known-hosts", Reservation: reservation}
}

// sshHostKeys is the host key each test Machine's known-hosts Secret pins:
// services and alias reach one host, so they pin one key.
var sshHostKeys = map[string]byte{"services": 1, "alias": 1, "storage": 2, "forwarded": 3, "loopback": 4, "declared": 5, "ipv6": 6}

// testHostKey is an ed25519 public key blob, in base64, named by one byte.
func testHostKey(seed byte) string {
	blob := binary.BigEndian.AppendUint32(nil, uint32(len("ssh-ed25519")))
	blob = append(blob, "ssh-ed25519"...)
	blob = binary.BigEndian.AppendUint32(blob, 32)
	blob = append(blob, bytes.Repeat([]byte{seed}, 32)...)
	return base64.StdEncoding.EncodeToString(blob)
}

// pinnedQualifier is the host-key qualifier of what a test Machine pins: the
// SHA-256 digest of its key blob in unpadded URL-safe base64 (D188).
func pinnedQualifier(machine string) string {
	blob, _ := base64.StdEncoding.DecodeString(testHostKey(sshHostKeys[machine]))
	digest := sha256.Sum256(blob)
	return "sshkey/SHA256:" + base64.RawURLEncoding.EncodeToString(digest[:]) + "/"
}

// pinnedHostMaterial is each test Machine's bound known-hosts entry.
func pinnedHostMaterial() map[string]secrets.Material {
	material := map[string]secrets.Material{}
	for machine, endpoint := range sshEndpoints {
		line := trust.HostToken(endpoint.address, endpoint.port) + " ssh-ed25519 " + testHostKey(sshHostKeys[machine]) + "\n"
		material[machine+"-known-hosts"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(line)})
	}
	return material
}

// sshSockets is two of one context's own services at one port, the first bound
// to a wildcard, each placed on the SSH host its Machine reaches.
func sshSockets(first, second string) []SSHReservation {
	return []SSHReservation{
		sshClaim(first, infrastructureservices.HostReservation{Context: testContextName, Kind: "proxy", Service: "gamma", Keys: []string{"socket:0.0.0.0:3128"}}),
		sshClaim(second, infrastructureservices.HostReservation{Context: testContextName, Kind: "dns", Service: "delta", Keys: []string{"socket:192.0.2.9:3128"}}),
	}
}

func testPinnedMachine(name, ref string) api.Object {
	endpoint := sshEndpoints[name]
	return api.NewObject(api.Machine, name, api.Value{}, api.MapValue(
		api.FieldValue{Name: "network", Value: api.MapValue(api.FieldValue{Name: "addresses", Value: api.ListValue(api.MapValue(
			api.FieldValue{Name: "name", Value: api.StringValue("primary")}, api.FieldValue{Name: "address", Value: api.StringValue(endpoint.address)},
		))})},
		api.FieldValue{Name: "access", Value: api.MapValue(api.FieldValue{Name: "ssh", Value: api.MapValue(
			api.FieldValue{Name: "addressRef", Value: api.StringValue("primary")}, api.FieldValue{Name: "knownHostsRef", Value: api.StringValue(ref)},
		)})},
	))
}

func proveDistinctHostKeysAdmitted(t *testing.T) {
	h := newPlannedHarness(t, nestedDefinitions())
	base := withControllerAddress().Effective().Objects()
	h.binder.versions = map[string]string{}
	h.binder.versionMaterial = map[string]secrets.Material{}
	for _, name := range []string{"services", "storage"} {
		endpoint := sshEndpoints[name]
		ref := name + "-known-hosts"
		h.binder.versions[ref] = name + "-initial"
		h.binder.versionMaterial[name+"-initial"] = secrets.NewMaterial(map[secrets.Part][]byte{
			secrets.ValuePart: []byte(trust.HostToken(endpoint.address, endpoint.port) + " ssh-ed25519 " + testHostKey(1) + " " + name + "\n"),
		})
		base = append(base, testPinnedMachine(name, ref))
	}
	catalog := api.NewCatalog(base)
	h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: compilation.NewState(catalog, catalog, nil)} })
	h.capability.sshClaims = sshSockets("services", "storage")
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != apiHostKeyShared.Code ||
		reported[0].Message != "Machine/services and Machine/storage bind the same SSH host key" {
		t.Fatalf("refusal = %+v (%v)", reported, err)
	}
	if len(h.workspace.reservations) != 0 || currentOperation(t, h) != "" {
		t.Fatal("a conflicting key reached registration or reservation")
	}
	endpoint := sshEndpoints["storage"]
	h.binder.versions["storage-known-hosts"] = "storage-distinct"
	h.binder.versionMaterial["storage-distinct"] = secrets.NewMaterial(map[secrets.Part][]byte{
		secrets.ValuePart: []byte(trust.HostToken(endpoint.address, endpoint.port) + " ssh-ed25519 " + testHostKey(2) + "\n"),
	})
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil || currentOperation(t, h) == "" {
		t.Fatalf("distinct host keys were not admitted: %+v (%v)", diagnostics.Of(err), err)
	}
}

func TestAnAdditiveApplyComparesAPinHeldByARetainedSSHConsumer(t *testing.T) {
	t.Parallel()
	const retained = "services-known-hosts"
	objects := []api.Object{
		testPinnedMachine("services", retained), testPinnedMachine("storage", addonSecret), secretObject(retained, "file:retained"),
		secretObject(addonSecret, "file:added"),
	}
	f := newAdditiveFixture(t, objects...)
	f.harness.capability.definitions[0].Request = []byte(`{"knownHostsRef":"services-known-hosts"}`)
	f.harness.capability.secrets = []string{retained}
	f.binder.versions = map[string]string{retained: "kept-version", addonSecret: "new-version"}
	f.binder.versionMaterial = map[string]secrets.Material{}
	for host, version := range map[string]string{"services": "kept-version", "storage": "new-version"} {
		endpoint := sshEndpoints[host]
		line := trust.HostToken(endpoint.address, endpoint.port) + " ssh-ed25519 " + testHostKey(1) + " " + host + "\n"
		f.binder.versionMaterial[version] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(line)})
	}
	root := f.root(t)
	if len(root.Bindings) != 1 || f.binder.pins[root.Bindings[0]][retained] != "kept-version" || len(f.binder.pins[root.Bindings[0]]) != 1 {
		t.Fatal("the first apply did not bind only the retained SSH consumer's host key")
	}
	// Saving a newer version of the retained Secret does not rebind the host.
	endpoint := sshEndpoints["services"]
	f.binder.versions[retained] = "not-bound"
	f.binder.versionMaterial["not-bound"] = secrets.NewMaterial(map[secrets.Part][]byte{
		secrets.ValuePart: []byte(trust.HostToken(endpoint.address, endpoint.port) + " ssh-ed25519 " + testHostKey(2) + "\n"),
	})
	before := len(f.harness.capability.applies)
	f.publish("rev-two", append(objects, addonBinding("cluster", "nmstate"))...)
	_, err := apply(f.harness)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != apiHostKeyShared.Code || !strings.Contains(reported[0].Message, "Machine/services") ||
		!strings.Contains(reported[0].Message, "Machine/storage") || strings.Contains(reported[0].Message, testHostKey(1)) {
		t.Fatalf("refusal = %+v (%v)", reported, err)
	}
	if len(f.binder.binds) != 2 || !slices.Equal(f.binder.binds[1].Names, []string{addonSecret}) {
		t.Fatal("the added block did not bind only its own host key")
	}
	if head, _ := durableOperation(t, f.harness); head.ID != root.ID || len(f.harness.capability.applies) != before || slices.Contains(f.binder.released, root.Bindings[0]) {
		t.Fatal("the rejected addition changed the retained operation or ran an effect")
	}
}

// withControllerAddress is the harness's Environment with its controller
// Machine, which declares 192.0.2.1 among its addresses.
func withControllerAddress() *compilation.State {
	catalog := api.NewCatalog([]api.Object{
		api.NewObject(api.Environment, "lab", api.Value{}, api.MapValue(
			api.FieldValue{Name: "controller", Value: api.MapValue(api.FieldValue{Name: "machineRef", Value: api.StringValue("controller")})},
		)),
		api.NewObject(api.Machine, "controller", api.Value{}, api.MapValue(
			api.FieldValue{Name: "network", Value: api.MapValue(api.FieldValue{Name: "addresses", Value: api.ListValue(
				api.MapValue(api.FieldValue{Name: "name", Value: api.StringValue("fqdn")}, api.FieldValue{Name: "address", Value: api.StringValue("controller.lab.example.test")}),
				api.MapValue(api.FieldValue{Name: "name", Value: api.StringValue("lab")}, api.FieldValue{Name: "address", Value: api.StringValue("192.0.2.1")}),
			)})},
		)),
	})
	return compilation.NewState(catalog, catalog, nil)
}

// Two Machines whose SSH access reaches one address and port are one host, so
// their blocks' conflicting sockets refuse while the context plans, naming
// that host and both Machines, as they would under one Machine's name.
func TestTwoMachinesReachingOneSSHHostConflictThere(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.sshClaims = sshSockets("services", "alias")
	_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "plan.socket-conflict" ||
		reported[0].Message != "this context's proxy gamma at 0.0.0.0:3128 and dns delta at 192.0.2.9:3128 cannot both listen on the SSH host at 192.0.2.10:22, which Machine/alias and Machine/services both reach" ||
		reported[0].Remediation != "give one of them another bind address or port" {
		t.Fatalf("refusal = %+v (%v)", reported, err)
	}
}

// A Machine whose SSH access reaches the controller, over loopback or at an
// address the controller Machine declares, places its blocks on the
// controller, so a socket it claims that the controller's own blocks or
// another such Machine's also claim refuses while the context plans, naming
// the controller and each Machine that reaches it.
func TestAMachineReachingTheControllerConflictsThere(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		reservations []infrastructureservices.HostReservation
		claims       []SSHReservation
		host         string
	}{
		"over loopback beside the controller's own": {
			reservations: reservationOf("alpha"), claims: []SSHReservation{sshClaim("loopback", reservationOf("beta")[0])},
			host: "the controller, which Machine/loopback reaches over SSH",
		},
		"at a declared address beside the controller's own": {
			reservations: reservationOf("alpha"), claims: []SSHReservation{sshClaim("declared", reservationOf("beta")[0])},
			host: "the controller, which Machine/declared reaches over SSH",
		},
		"through two Machines": {
			claims: []SSHReservation{sshClaim("loopback", reservationOf("alpha")[0]), sshClaim("declared", reservationOf("beta")[0])},
			host:   "the controller, which Machine/declared and Machine/loopback both reach over SSH",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, nestedDefinitions())
			h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: withControllerAddress()} })
			h.capability.reservations, h.capability.sshClaims = tc.reservations, tc.claims
			_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
			reported := diagnostics.Of(err)
			want := "this context's artifact-server alpha at 192.0.2.1:8443 and artifact-server beta at 192.0.2.1:8443 cannot both listen on " + tc.host
			if len(reported) != 1 || reported[0].Code != "plan.socket-conflict" || reported[0].Message != want {
				t.Fatalf("refusal = %+v (%v), want %q", reported, err, want)
			}
		})
	}
}

// Two of one context's own blocks placed on one SSH host whose sockets
// conflict are refused while the context plans, naming both, the socket each
// claims and that host, and a plan with conflicts on two hosts names the first
// host in name order.
func TestAPlanWhoseOwnSocketsConflictOnAnSSHHostNamesTheHost(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.sshClaims = append(sshSockets("storage", "storage"), sshSockets("services", "services")...)
	_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "plan.socket-conflict" ||
		reported[0].Message != "this context's proxy gamma at 0.0.0.0:3128 and dns delta at 192.0.2.9:3128 cannot both listen on the SSH host Machine/services" ||
		reported[0].Remediation != "give one of them another bind address or port" {
		t.Fatalf("refusal = %+v (%v)", reported, err)
	}
}

// An SSH host's claims are published beside the controller's (Q96): a claim on
// an SSH host with every key qualified by that host's address and port, and
// again by the host key its Machine pins (D188), so two contexts targeting one
// SSH host conflict there, and a claim on an SSH host that is the controller
// as the controller's own.
func TestAnApplyPublishesItsSSHClaimsQualifiedByTheirHost(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: withControllerAddress()} })
	h.capability.reservations = reservationOf("alpha")
	h.capability.sshClaims = append(sshSockets("services", "storage"),
		sshClaim("declared", infrastructureservices.HostReservation{Context: testContextName, Kind: "ntp", Service: "epsilon", Keys: []string{"path:/srv/ntp", "socket:192.0.2.1:123"}}),
		sshClaim("forwarded", infrastructureservices.HostReservation{Context: testContextName, Kind: "proxy", Service: "zeta", Keys: []string{"socket:0.0.0.0:3128", "unit:bootwright-zeta"}}))
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	want := append(reservationOf("alpha"),
		infrastructureservices.HostReservation{Context: testContextName, Kind: "dns", Service: "delta", Keys: []string{
			"ssh/192.0.2.20:22/socket:192.0.2.9:3128", pinnedQualifier("storage") + "socket:192.0.2.9:3128"}},
		infrastructureservices.HostReservation{Context: testContextName, Kind: "ntp", Service: "epsilon", Keys: []string{"path:/srv/ntp", "socket:192.0.2.1:123"}},
		infrastructureservices.HostReservation{Context: testContextName, Kind: "proxy", Service: "gamma", Keys: []string{
			"ssh/192.0.2.10:22/socket:0.0.0.0:3128", pinnedQualifier("services") + "socket:0.0.0.0:3128"}},
		infrastructureservices.HostReservation{Context: testContextName, Kind: "proxy", Service: "zeta", Keys: []string{
			"ssh/192.0.2.10:2222/socket:0.0.0.0:3128", "ssh/192.0.2.10:2222/unit:bootwright-zeta",
			pinnedQualifier("forwarded") + "socket:0.0.0.0:3128", pinnedQualifier("forwarded") + "unit:bootwright-zeta"}},
	)
	if !reflect.DeepEqual(h.workspace.reservations, want) {
		t.Fatalf("published %+v, want %+v", h.workspace.reservations, want)
	}
}

// A qualified key that would pass the record's key bound refuses while the
// context plans, naming the Machine whose address makes it long.
func TestAnSSHAddressTooLongToQualifyItsClaimsRefuses(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	long := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + ".example"
	h.capability.sshClaims = []SSHReservation{{Machine: "services", Address: long, Port: 22,
		Reservation: infrastructureservices.HostReservation{Context: testContextName, Kind: "proxy", Service: "gamma", Keys: []string{"path:/srv/bootwright/proxies/gamma/" + strings.Repeat("d", 24)}}}}
	_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "plan.reservation-key-too-long" || !strings.Contains(reported[0].Message, "of Machine/services is too long") {
		t.Fatalf("refusal = %+v (%v)", reported, err)
	}
}

// A host-key qualified key that would pass the record's key bound refuses while
// the context plans, naming the claim and the Machine it is placed on.
func TestAClaimTooLongToKeyByItsHostKeyRefuses(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.sshClaims = []SSHReservation{sshClaim("services", infrastructureservices.HostReservation{Context: testContextName, Kind: "proxy", Service: "gamma",
		Keys: []string{"path:/srv/" + strings.Repeat("d", 256-infrastructureservices.SSHHostKeyQualifierBytes-len("path:/srv/")+1)}})}
	_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "plan.reservation-key-too-long" ||
		!strings.Contains(reported[0].Message, "of proxy gamma, placed on Machine/services, is too long to be keyed by that host's SSH host key") {
		t.Fatalf("refusal = %+v (%v)", reported, err)
	}
}

// An SSH-placed claim is keyed by the host key its Machine pins before it is
// published, so a known-hosts Secret that binds no readable key for the
// address refuses the apply before anything is reserved or registered (B844).
func TestAnSSHClaimWhosePinnedHostKeyCannotBeReadRefusesBeforeItIsPublished(t *testing.T) {
	t.Parallel()
	for name, material := range map[string]secrets.Material{
		"no material":  secrets.NewMaterial(nil),
		"another host": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("192.0.2.99 ssh-ed25519 " + testHostKey(1) + "\n")}),
		"no key":       secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("192.0.2.10 ssh-ed25519 AAAA\n")}),
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, nestedDefinitions())
			h.capability.sshClaims = sshSockets("services", "storage")
			h.binder.material["services-known-hosts"] = material
			_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "plan.host-key-unreadable" ||
				!strings.HasPrefix(reported[0].Message, "the SSH host key Secret services-known-hosts of Machine/services binds no readable host key") ||
				reported[0].Remediation != "author access.ssh.knownHostsRef on Machine/services as one known-hosts entry for 192.0.2.10:22" {
				t.Fatalf("refusal = %+v (%v)", reported, err)
			}
			if len(h.workspace.reservations) != 0 || currentOperation(t, h) != "" {
				t.Fatalf("the refused apply published %+v or registered %s", h.workspace.reservations, currentOperation(t, h))
			}
		})
	}
}

type controllerKeys []byte

func (k controllerKeys) SSHHostKeys(context.Context) ([]trust.HostKey, error) {
	var keys []trust.HostKey
	for _, seed := range k {
		keys = append(keys, trust.HostKey{Type: "ssh-ed25519", PublicKey: testHostKey(seed)})
	}
	return keys, nil
}

// The controller reached both ways (B868): a placement whose pinned host key
// is one of the controller's own sshd keys must reach it at port 22 on an
// address the controller Machine declares, where its claims are the
// controller's own; by any other address it refuses before anything is
// reserved or registered, naming the declared addresses. A controller with no
// readable sshd key refuses nothing.
func TestTheControllerReachedByAnUndeclaredAddressRefusesBeforeReservation(t *testing.T) {
	t.Parallel()
	claim := infrastructureservices.HostReservation{Context: testContextName, Kind: "ntp", Service: "epsilon", Keys: []string{"socket:192.0.2.1:123"}}
	for name, tc := range map[string]struct {
		machine string
		keys    controllerKeys
		want    []infrastructureservices.HostReservation
		refused string
		remedy  string
	}{
		"at a declared address": {machine: "declared", keys: controllerKeys{5}, want: []infrastructureservices.HostReservation{claim}},
		"by an undeclared address": {machine: "services", keys: controllerKeys{9, 1},
			refused: "Machine/services reaches the controller, whose SSH host key its access.ssh.knownHostsRef pins, at 192.0.2.10:22, which is not port 22 at an address the controller Machine/controller declares (it declares controller.lab.example.test, 192.0.2.1), so its claims would not meet the controller's own",
			remedy:  "reach Machine/controller at port 22 on an address it declares, declare 192.0.2.10 on Machine/controller, place the work on Machine/controller, or give Machine/services its own SSH host keys"},
		"by an undeclared IPv6 address": {machine: "ipv6", keys: controllerKeys{6},
			refused: "Machine/ipv6 reaches the controller, whose SSH host key its access.ssh.knownHostsRef pins, at [fd00::10]:22, which is not port 22 at an address the controller Machine/controller declares (it declares controller.lab.example.test, 192.0.2.1), so its claims would not meet the controller's own",
			remedy:  "reach Machine/controller at port 22 on an address it declares, declare fd00::10 on Machine/controller, place the work on Machine/controller, or give Machine/ipv6 its own SSH host keys"},
		"at a forwarded port": {machine: "forwarded", keys: controllerKeys{3},
			refused: "Machine/forwarded reaches the controller, whose SSH host key its access.ssh.knownHostsRef pins, at 192.0.2.10:2222, which is not port 22 at an address the controller Machine/controller declares (it declares controller.lab.example.test, 192.0.2.1), so its claims would not meet the controller's own",
			remedy:  "reach Machine/controller at port 22 on an address it declares, place the work on Machine/controller, or give Machine/forwarded its own SSH host keys"},
		"by an undeclared address of a controller with no sshd key": {machine: "services", want: []infrastructureservices.HostReservation{{
			Context: testContextName, Kind: "ntp", Service: "epsilon", Keys: []string{"ssh/192.0.2.10:22/socket:192.0.2.1:123", pinnedQualifier("services") + "socket:192.0.2.1:123"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, nestedDefinitions())
			h.reconfigure(func(c *TestConfig) {
				c.Compiler = testCompiler{state: withControllerAddress()}
				c.Options.HostKeys = tc.keys
			})
			h.capability.sshClaims = []SSHReservation{sshClaim(tc.machine, claim)}
			_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			if tc.refused == "" {
				if err != nil || !reflect.DeepEqual(h.workspace.reservations, tc.want) {
					t.Fatalf("published %+v (%v), want %+v", h.workspace.reservations, err, tc.want)
				}
				return
			}
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "plan.host-key-unbound" || reported[0].Message != tc.refused ||
				reported[0].Remediation != tc.remedy {
				t.Fatalf("refusal = %+v (%v)", reported, err)
			}
			if len(h.workspace.reservations) != 0 || currentOperation(t, h) != "" {
				t.Fatalf("the refused apply published %+v or registered %s", h.workspace.reservations, currentOperation(t, h))
			}
		})
	}
}

// A completed destroy leaves the context where the next plan is fresh again,
// so the preview it offers is the same decision the next apply takes.
func TestAFreshPlanAfterADestroyRefusesAsItsApplyDoes(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.unsupported = []Refusal{{Kind: "Machine", Name: "guest", Reason: "unsupported"}}
	mutations, files := h.workspace.mutations, len(h.workspace.area.files)
	_, previewErr := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	if h.workspace.mutations != mutations || len(h.workspace.area.files) != files {
		t.Fatal("the preview wrote durable state")
	}
	_, applyErr := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(previewErr); code != "plan.object-unsupported" {
		t.Fatalf("preview after a destroy = %q (%v)", code, previewErr)
	}
	if !reflect.DeepEqual(diagnostics.Of(previewErr), diagnostics.Of(applyErr)) {
		t.Fatalf("preview reported %+v, apply reported %+v", diagnostics.Of(previewErr), diagnostics.Of(applyErr))
	}
}

// previewCase is one durable state, the service over it, and the verb its
// preview decides as, run with the stages the row selects and the tokens its
// plan consumes.
type previewCase struct {
	service   Service
	workspace *testWorkspace
	presenter *testPresenter
	verb      reconciliation.Verb
	stages    []string
	tokens    []string
}

func (c previewCase) run(ctx context.Context) (*OperationResult, error) {
	if c.verb == reconciliation.Destroy {
		return c.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, Authorizations: c.tokens, SkipConfirmation: true})
	}
	return c.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Authorizations: c.tokens, SkipConfirmation: true, Stages: c.stages})
}

// harnessCase passes the token only where the capability consumes it, since a
// token the plan does not consume refuses.
func harnessCase(h *harness, verb reconciliation.Verb, stages ...string) previewCase {
	var tokens []string
	if len(h.capability.consumes) != 0 {
		tokens = dataLoss()
	}
	return previewCase{service: h.service, workspace: h.workspace, presenter: h.presenter, verb: verb, stages: stages, tokens: tokens}
}

func killedCase(run killedRun, verb reconciliation.Verb) previewCase {
	service, _ := run.repairing()
	return previewCase{service: service, workspace: run.snapshot.workspace, presenter: run.rig.harness.presenter, verb: verb, tokens: dataLoss()}
}

// previewRow is one state a preview decides over, and what its verb then does:
// refuses with refusal (and message and remedy, where the row names them),
// settles after only a finalization, or presents the plan of shown. A
// continuation names the receipt's next action; a fresh plan names none. fails
// is the code a verb that presented its plan then fails with.
type previewRow struct {
	name             string
	prepare          func(t *testing.T) previewCase
	refusal, message string
	remedy           string
	settles          bool
	shown            reconciliation.Verb
	next, fails      string
}

// Every preview is the decision of the verb it previews. It refuses where that
// verb refuses, with the same diagnostics; it says so where that verb only
// completes an interrupted finalization and settles; and otherwise it shows the
// very plan that verb then presents. It writes, binds and locks nothing.
func TestEveryPreviewDecidesAsItsVerbDoes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, row := range previewRows(ctx) {
		t.Run(row.name, func(t *testing.T) {
			c := row.prepare(t)
			current := currentIn(t, c.service)
			records, evidence, mutations := c.workspace.area.clone(), slices.Clone(c.workspace.evidence), c.workspace.mutations
			preview, previewErr := c.service.Plan(ctx, PlanRequest{Verb: c.verb, ContextName: testContextName, Stages: c.stages})
			if !sameFiles(c.workspace.area, records) || !bytes.Equal(c.workspace.evidence, evidence) || c.workspace.mutations != mutations {
				t.Fatal("the preview wrote durable state or took the exclusive lock")
			}
			presented := len(c.presenter.presented)
			result, verbErr := c.run(ctx)
			switch {
			case row.refusal != "":
				reported := diagnostics.Of(previewErr)
				if firstCode(previewErr) != row.refusal || (row.message != "" && reported[0].Message != row.message) ||
					(row.remedy != "" && reported[0].Remediation != row.remedy) || !reflect.DeepEqual(reported, diagnostics.Of(verbErr)) {
					t.Fatalf("preview = %+v (%v), %s = %+v (%v)", reported, previewErr, c.verb, diagnostics.Of(verbErr), verbErr)
				}
			case row.settles:
				want := Receipt{Operation: current, Verb: "plan", State: "preview", Next: "continue-" + string(c.verb)}
				if previewErr != nil || verbErr != nil || !preview.Finalizes || !preview.Continuation || preview.Receipt != want ||
					preview.Verb != string(c.verb) || !result.Settled || result.Recovered != RecoveredFinalization ||
					result.Receipt.Operation != current || len(c.presenter.presented) != presented {
					t.Fatalf("preview = %+v (%v), %s = %+v (%v)", preview, previewErr, c.verb, result, verbErr)
				}
			default:
				agreeOnPresentation(t, row, c, current, preview, previewErr, verbErr, presented)
			}
		})
	}
}

// agreeOnPresentation proves the verb presented exactly the plan its preview
// showed, under the receipt the row names.
func agreeOnPresentation(t *testing.T, row previewRow, c previewCase, current string, preview *PlanResult, previewErr, verbErr error, presented int) {
	t.Helper()
	if previewErr != nil || (verbErr != nil && !codeIs(firstCode(verbErr), row.fails)) || (verbErr == nil && row.fails != "") {
		t.Fatalf("preview = %v, %s = %v", previewErr, c.verb, verbErr)
	}
	if preview.Finalizes || len(c.presenter.presented) != presented+1 {
		t.Fatalf("preview = %+v, the %s presented %d plans", preview, c.verb, len(c.presenter.presented)-presented)
	}
	shown, previewed := c.presenter.presented[presented], *preview
	shown.Context, shown.Receipt, previewed.Context, previewed.Receipt = ContextIdentity{}, Receipt{}, ContextIdentity{}, Receipt{}
	if !reflect.DeepEqual(shown, previewed) {
		t.Fatalf("the %s presented %+v, the preview showed %+v", c.verb, shown, previewed)
	}
	want := Receipt{Operation: "none", Verb: "plan", State: "preview", Next: string(row.shown)}
	if row.next != "" {
		want = Receipt{Operation: current, Verb: "plan", State: "preview", Next: row.next}
	}
	if preview.Receipt != want || preview.Verb != string(row.shown) || preview.Context.Name != testContextName {
		t.Fatalf("preview receipt = %+v verb %s, want %+v verb %s", preview.Receipt, preview.Verb, want, row.shown)
	}
}

func currentIn(t *testing.T, service Service) string {
	t.Helper()
	status, err := service.Status(context.Background(), StatusRequest{ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	if status.Lifecycle == nil {
		return ""
	}
	return status.Lifecycle.Operation
}

func previewRows(ctx context.Context) []previewRow {
	applied := []reconciliation.Verb{reconciliation.Apply}
	destroyed := func(t *testing.T, h *harness) {
		t.Helper()
		completeApply(t, h)
		if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
	}
	paused := func(t *testing.T, stages string) previewCase {
		h := newPlannedHarness(t, nestedDefinitions())
		if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Stages: []string{"infrastructure-services"}}); err != nil {
			t.Fatal(err)
		}
		return harnessCase(h, reconciliation.Apply, stages)
	}
	removalOutcome := func(t *testing.T, h *harness, outcome reconciliation.Outcome) {
		t.Helper()
		completeApply(t, h)
		h.capability.outcomes = []Result{{Outcome: outcome}}
		if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
			t.Fatalf("a removal whose block reported %s reported success", outcome)
		}
	}
	return []previewRow{
		{name: "a destroy of a completed apply", shown: reconciliation.Destroy, prepare: func(t *testing.T) previewCase {
			h := newHarness(t, "alpha", "bravo")
			completeApply(t, h)
			return harnessCase(h, reconciliation.Destroy)
		}},
		{name: "a destroy of a completed apply whose finalization is due", shown: reconciliation.Destroy, prepare: func(t *testing.T) previewCase {
			h := newHarness(t, "alpha", "bravo")
			completeApply(t, h)
			h.workspace.evidence = evidenceBytes(t, reconciliation.Apply, reconciliation.OperationRunning)
			return harnessCase(h, reconciliation.Destroy)
		}},
		{name: "a destroy of a completed apply with a lost block record", shown: reconciliation.Destroy, prepare: func(t *testing.T) previewCase {
			h := newHarness(t, "alpha", "bravo", "charlie")
			current := completeApply(t, h)
			h.workspace.area.mutex.Lock()
			delete(h.workspace.area.files, path.Join(current, "blocks", "bravo", "state.json"))
			h.workspace.area.mutex.Unlock()
			return harnessCase(h, reconciliation.Destroy)
		}},
		{name: "a fresh apply after a completed destroy", shown: reconciliation.Apply, prepare: func(t *testing.T) previewCase {
			h := newHarness(t, "alpha", "bravo")
			destroyed(t, h)
			return harnessCase(h, reconciliation.Apply)
		}},
		{name: "a fresh apply after a completed destroy whose finalization is due", shown: reconciliation.Apply, prepare: func(t *testing.T) previewCase {
			h := newHarness(t, "alpha", "bravo")
			destroyed(t, h)
			h.workspace.evidence = evidenceBytes(t, reconciliation.Destroy, reconciliation.OperationRunning)
			return harnessCase(h, reconciliation.Apply)
		}},
		{
			name: "a continuation whose selection admits nothing", refusal: "apply.stage-empty", message: "the selected stages have nothing to start",
			remedy:  "repeat bootwright apply --context lab --stage substrates,clusters",
			prepare: func(t *testing.T) previewCase { return paused(t, "clusters") },
		},
		{
			name: "a continuation whose selection excludes the failed block", refusal: "apply.stage-excludes-retry",
			message: "the block this operation must retry is outside the selected stages",
			remedy:  "repeat bootwright apply --context lab --stage infrastructure-services,machines",
			prepare: func(t *testing.T) previewCase {
				h := newHarness(t, "alpha")
				failApply(t, h, "alpha")
				return harnessCase(h, reconciliation.Apply, "machines")
			},
		},
		{
			name: "a continuation whose selection admits work", shown: reconciliation.Apply, next: "continue-apply",
			prepare: func(t *testing.T) previewCase { return paused(t, "substrates") },
		},
		{name: "a running apply whose blocks are all done", settles: true, prepare: func(t *testing.T) previewCase {
			return killedCase(killedAt(ctx, t, nil, reconciliation.Apply, "replace <op>/status.json#1"), reconciliation.Apply)
		}},
		{
			name: "a running apply whose blocks are all done over a changed input", refusal: "apply.input-changed",
			message: "the desired state changed after this apply completed",
			prepare: func(t *testing.T) previewCase {
				c := killedCase(killedAt(ctx, t, nil, reconciliation.Apply, "replace <op>/status.json#1"), reconciliation.Apply)
				c.workspace.inputs = desiredstate.Sources{Roots: []string{"/synthetic"}, Files: []desiredstate.SourceFile{
					desiredstate.NewSourceFile("/synthetic/environment.yaml", []byte("kind: Environment\n# edited\n")),
				}}
				return c
			},
		},
		{name: "a running destroy whose blocks are all done", settles: true, prepare: func(t *testing.T) previewCase {
			return killedCase(killedAt(ctx, t, applied, reconciliation.Destroy, "replace <op>/status.json#1"), reconciliation.Destroy)
		}},
		{name: "an unknown apply whose blocks are all done", settles: true, prepare: func(t *testing.T) previewCase {
			return harnessCase(unknownApplyWithEveryBlockDone(t), reconciliation.Apply)
		}},
		{name: "an unknown destroy whose blocks are all done", settles: true, prepare: func(t *testing.T) previewCase {
			return harnessCase(unknownDestroyWithEveryBlockDone(t), reconciliation.Destroy)
		}},
		{name: "a failed destroy", shown: reconciliation.Destroy, prepare: func(t *testing.T) previewCase {
			h := newHarness(t, "alpha", "bravo")
			removalOutcome(t, h, reconciliation.OutcomeFailed)
			return harnessCase(h, reconciliation.Destroy)
		}},
		{name: "a failed destroy whose blocks are all done", settles: true, prepare: func(t *testing.T) previewCase {
			h := newHarness(t, "alpha")
			removalOutcome(t, h, reconciliation.OutcomeFailed)
			rewriteState(t, h, path.Join(currentOperation(t, h), "blocks", "alpha", "state.json"), string(reconciliation.BlockDone))
			return harnessCase(h, reconciliation.Destroy)
		}},
		{
			// The harness answers an unscripted observation as still unknown,
			// so the repeated destroy presents its plan and then fails again.
			name: "an unknown destroy that still holds an unresolved block", shown: reconciliation.Destroy, next: "resolve", fails: anyUnproved,
			prepare: func(t *testing.T) previewCase {
				h := newHarness(t, "alpha", "bravo")
				removalOutcome(t, h, reconciliation.OutcomeUnknown)
				return harnessCase(h, reconciliation.Destroy)
			},
		},
	}
}

// twoMachines is two Machines and their installations, each installation
// waiting only for its own Machine, as an Environment of two guests plans them.
func twoMachines() []reconciliation.BlockDefinition {
	return []reconciliation.BlockDefinition{
		stagedDefinition("machine-rhel-01", reconciliation.StageMachines),
		stagedDefinition("machine-rhel-02", reconciliation.StageMachines),
		stagedDefinition("os-install-rhel-01", reconciliation.StageMachines, "machine-rhel-01"),
		stagedDefinition("os-install-rhel-02", reconciliation.StageMachines, "machine-rhel-02"),
	}
}

// A stage preview marks what the next apply admits first, as its scheduler
// decides it: an unproved block it resolves holds back every other ready block,
// which is deferred behind it, while every failed block it retries starts
// beside every ready block that waits on none of them, and the set the preview
// marks is the set that apply then works.
func TestAStagePreviewMarksWhatTheNextApplyAdmits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	failed := map[string]error{"os-install-rhel-01": errors.New("the installation failed")}
	cases := []struct {
		name        string
		definitions []reconciliation.BlockDefinition
		stage       string
		prepare     func(*harness)
		marks       map[string]string
		waits       map[string]string
		startable   int
		deferred    int
		// admitted is every attempt and observation the next apply makes,
		// and completes whether that apply ends done.
		admitted  []string
		completes bool
	}{
		{
			name: "a failed installation of one of two Machines", definitions: twoMachines(), stage: "machines",
			prepare:   func(h *harness) { h.capability.errorFor = failed },
			marks:     map[string]string{"os-install-rhel-01": StepRetry, "os-install-rhel-02": StepStart},
			startable: 2, admitted: []string{"apply:os-install-rhel-01", "apply:os-install-rhel-02"},
		},
		{
			name: "three failed blocks beside a pending one", stage: "infrastructure-services",
			definitions: []reconciliation.BlockDefinition{
				definition("alpha"), definition("bravo"), definition("charlie"), definition("delta"), dependent("echo", "alpha"),
			},
			// Three at a time leaves delta pending behind the failures.
			prepare: func(h *harness) {
				h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 3 })
				h.capability.errorFor = map[string]error{
					"alpha":   errors.New("alpha could not be served"),
					"bravo":   errors.New("bravo could not be served"),
					"charlie": errors.New("charlie could not be served"),
				}
			},
			marks: map[string]string{
				"alpha": StepRetry, "bravo": StepRetry, "charlie": StepRetry, "delta": StepStart, "echo": StepWaiting,
			},
			waits:     map[string]string{"echo": "alpha"},
			startable: 4, deferred: 1, admitted: []string{"apply:alpha", "apply:bravo", "apply:charlie", "apply:delta"},
		},
		{
			name: "an unknown installation of one of two Machines", definitions: twoMachines(), stage: "machines",
			prepare: func(h *harness) {
				h.capability.outcomeFor = map[string]Result{"os-install-rhel-01": {Outcome: reconciliation.OutcomeUnknown}}
			},
			marks:     map[string]string{"os-install-rhel-01": StepResolve, "os-install-rhel-02": StepWaiting},
			waits:     map[string]string{"os-install-rhel-02": "os-install-rhel-01"},
			startable: 1, deferred: 1, admitted: []string{"observe:os-install-rhel-01"},
		},
		{
			name: "a lone failed block", definitions: []reconciliation.BlockDefinition{definition("alpha")}, stage: "infrastructure-services",
			prepare: func(h *harness) {
				h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeFailed}}
			},
			marks:     map[string]string{"alpha": StepRetry},
			startable: 1, admitted: []string{"apply:alpha"}, completes: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newPlannedHarness(t, tc.definitions)
			tc.prepare(h)
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
				t.Fatal("the first apply reported success")
			}
			h.capability.outcomeFor, h.capability.calls = nil, nil
			h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 0 })
			preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName, Stages: []string{tc.stage}})
			if err != nil {
				t.Fatal(err)
			}
			marks, waits, marked := map[string]string{}, map[string]string{}, []string{}
			for _, step := range preview.Steps {
				if step.Selection != "" {
					marks[step.ID] = step.Selection
				}
				if step.WaitsOn != "" {
					waits[step.ID] = step.WaitsOn
				}
				switch step.Selection {
				case StepStart, StepRetry:
					marked = append(marked, "apply:"+step.ID)
				case StepResolve:
					marked = append(marked, "observe:"+step.ID)
				}
			}
			if tc.waits == nil {
				tc.waits = map[string]string{}
			}
			if !reflect.DeepEqual(marks, tc.marks) || !reflect.DeepEqual(waits, tc.waits) ||
				preview.Startable != tc.startable || preview.Deferred != tc.deferred {
				t.Fatalf("the preview marked %v waiting on %v, starting %d and deferring %d", marks, waits, preview.Startable, preview.Deferred)
			}
			// A retry of the installation fails again and a resolution proves
			// nothing, so the next apply works what it admits first and no more.
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Stages: []string{tc.stage}, SkipConfirmation: true}); (err == nil) != tc.completes {
				t.Fatalf("the next apply = %v", err)
			}
			// Blocks admitted together reach their adapters in no fixed order.
			worked := slices.Sorted(slices.Values(h.capability.calls))
			slices.Sort(marked)
			if !slices.Equal(worked, tc.admitted) || !slices.Equal(worked, marked) {
				t.Fatalf("the preview marked %v, the next apply worked %v", marked, h.capability.calls)
			}
			shown, previewed := h.presenter.presented[len(h.presenter.presented)-1], *preview
			shown.Context, shown.Receipt, previewed.Context, previewed.Receipt = ContextIdentity{}, Receipt{}, ContextIdentity{}, Receipt{}
			if !reflect.DeepEqual(shown, previewed) {
				t.Fatalf("the apply presented %+v, the preview showed %+v", shown, previewed)
			}
		})
	}
}

// A destroy accepts no stage selection, so a preview of one refuses any
// selection, over a completed apply and over a failed destroy alike, and
// writes nothing.
func TestADestroyPreviewRefusesAStageSelection(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(t *testing.T, h *harness){
		"a completed apply": func(t *testing.T, h *harness) { completeApply(t, h) },
		"a failed destroy": func(t *testing.T, h *harness) {
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
			if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
				t.Fatal("a failed removal reported success")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "alpha")
			prepare(t, h)
			records, evidence, mutations := h.workspace.area.clone(), slices.Clone(h.workspace.evidence), h.workspace.mutations
			_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName, Stages: []string{"infrastructure-services"}})
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "destroy.stage-selected" || reported[0].Remediation != "repeat bootwright destroy --dry-run --context lab without --stage" {
				t.Fatalf("preview = %+v (%v)", reported, err)
			}
			if !sameFiles(h.workspace.area, records) || !bytes.Equal(h.workspace.evidence, evidence) || h.workspace.mutations != mutations {
				t.Fatal("the refused preview wrote durable state")
			}
		})
	}
}

// agreeOnRefusal proves both verbs refused with identical diagnostics and that
// the apply refused before it presented, locked or registered anything.
func agreeOnRefusal(t *testing.T, h *harness, code string, previewErr, applyErr error) {
	t.Helper()
	if firstCode(applyErr) != code {
		t.Fatalf("apply refusal = %q (%+v)", firstCode(applyErr), diagnostics.Of(applyErr))
	}
	if !reflect.DeepEqual(diagnostics.Of(previewErr), diagnostics.Of(applyErr)) {
		t.Fatalf("preview reported %+v (%v), apply reported %+v", diagnostics.Of(previewErr), previewErr, diagnostics.Of(applyErr))
	}
	if len(h.presenter.presented) != 0 || h.workspace.mutations != 0 || len(h.workspace.area.files) != 0 || len(h.binder.bound) != 0 {
		t.Fatal("the refused apply presented, bound or registered")
	}
}

// agreeOnPlan proves the apply presented exactly the preview and froze exactly
// the blocks it showed.
func agreeOnPlan(t *testing.T, h *harness, preview *PlanResult, result *OperationResult) {
	t.Helper()
	if preview.Receipt != (Receipt{Operation: "none", Verb: "plan", State: "preview", Next: "apply"}) || preview.Verb != "apply" {
		t.Fatalf("preview = %+v", preview)
	}
	if len(h.presenter.presented) != 1 {
		t.Fatalf("apply presented %d plans", len(h.presenter.presented))
	}
	presented, shown := h.presenter.presented[0], *preview
	presented.Context, presented.Receipt, shown.Context, shown.Receipt = ContextIdentity{}, Receipt{}, ContextIdentity{}, Receipt{}
	if !reflect.DeepEqual(presented, shown) {
		t.Fatalf("apply presented %+v, plan previewed %+v", presented, shown)
	}
	store := operationstore.New(h.workspace.area, h.workspace.logArea, time.Now)
	frozen, err := store.ReadPlan(context.Background(), result.Receipt.Operation)
	if err != nil {
		t.Fatal(err)
	}
	registered := steps(frozen, nil)
	unmarked := make([]PlanStep, len(preview.Steps))
	for index, step := range preview.Steps {
		step.Selection, step.WaitsOn = "", ""
		unmarked[index] = step
	}
	if !reflect.DeepEqual(registered, unmarked) {
		t.Fatalf("apply registered %+v, plan previewed %+v", registered, unmarked)
	}
}

// withEnabledPlaybook is the harness's Environment with an enabled
// CustomPlaybook, an object no capability realizes.
func withEnabledPlaybook() *compilation.State {
	catalog := api.NewCatalog([]api.Object{
		api.NewObject(api.Environment, "lab", api.Value{}, api.MapValue(
			api.FieldValue{Name: "controller", Value: api.MapValue(api.FieldValue{Name: "machineRef", Value: api.StringValue("controller")})},
		)),
		api.NewObject(api.CustomPlaybook, "tune", api.Value{}, api.MapValue(
			api.FieldValue{Name: "enabled", Value: api.BoolValue(true)},
		)),
	})
	return compilation.NewState(catalog, catalog, nil)
}

func TestReadinessPreviewChecksHostAndPreservesTheFrozenDecision(t *testing.T) {
	h := newPlannedHarness(t, nestedDefinitions())
	request := PlanRequest{Verb: reconciliation.Apply, ContextName: "lab", Readiness: true}
	plan, err := h.service.Plan(t.Context(), request)
	if err != nil || plan == nil || len(plan.Steps) == 0 || h.workspace.mutations != 0 {
		t.Fatalf("readiness preview = %+v (%v)", plan, err)
	}

	h.workspace.controller.Prepared = false
	blocked, err := h.service.Plan(t.Context(), request)
	if err == nil || blocked == nil || !reflect.DeepEqual(blocked.Steps, plan.Steps) || h.workspace.mutations != 0 {
		t.Fatalf("blocked preview = %+v (%v)", blocked, err)
	}
}
