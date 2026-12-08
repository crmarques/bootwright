package power

import (
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/substrate"
)

func object(kind api.Kind, name string, spec api.Value) api.Object {
	return api.NewObject(kind, name, api.MapValue(), spec)
}

func m(kv ...any) api.Value {
	fields := []api.FieldValue{}
	for i := 0; i < len(kv); i += 2 {
		var value api.Value
		switch typed := kv[i+1].(type) {
		case api.Value:
			value = typed
		case string:
			value = api.StringValue(typed)
		case bool:
			value = api.BoolValue(typed)
		}
		fields = append(fields, api.FieldValue{Name: kv[i].(string), Value: value})
	}
	return api.MapValue(fields...)
}

func list(values ...api.Value) api.Value { return api.ListValue(values...) }

func addresses(value string) api.Value {
	return m("addresses", list(m("name", "ssh", "address", value)))
}

// The fixture is one libvirt provider whose host is reached over SSH, one
// guest it emulates a controller for, and one physical Machine that authors
// its own controller.
func catalog() api.Catalog {
	environment := object(api.Environment, "env", m("controller", m("machineRef", "controller")))
	controller := object(api.Machine, "controller", m("os", m("provided", m()), "network", addresses("192.0.2.5/24")))
	host := object(api.Machine, "host", m("os", m("provided", m()), "network", addresses("192.0.2.10/24"),
		"access", m("ssh", m("addressRef", "ssh", "user", "root", "knownHostsRef", "host-key",
			"auth", m("privateKeyRef", "host-identity")))))
	provider := object(api.InfraProvider, "lab", m("libvirt", m("machineRef", "host", "uri", "qemu:///system",
		"bmcEmulation", m("certificateRef", "lab-bmc-tls", "bindAddress", "192.0.2.10", "port", api.IntegerValue("8000"),
			"auth", m("credentialsRef", "bmc")))))
	guests := object(api.NetworkConfig, "guests", m("nmstate", m("interfaces",
		list(m("name", "enp1s0", "type", "ethernet")))))
	guest := object(api.Machine, "guest", m("os", m("install", m("profileRef", "rhel")),
		"hardware", m("providerRef", "lab", "nics", list(m("name", "enp1s0"))),
		"network", addresses("192.0.2.20/24").With("configRef", api.StringValue("guests"))))
	physical := object(api.Machine, "metal", m("os", m("provided", m()), "network", addresses("192.0.2.30/24"),
		"hardware", m("bmc", m("address", "https://bmc.example.test/redfish/v1/Systems/1",
			"credentialsRef", "metal-bmc"), "nics", list(m("name", "eno1", "macAddress", "52:54:00:9A:1B:01")))))
	return api.NewCatalog([]api.Object{environment, controller, host, provider, guests, guest, physical})
}

// realizedAs answers as a current plan whose machine block of each named
// Machine reached the given state; a Machine it does not name has no block.
func realizedAs(states map[string]machine.OwnershipState) realizations {
	return func(name string) (machine.OwnershipState, bool, error) {
		state, found := states[name]
		return state, found, nil
	}
}

func realized() realizations {
	return realizedAs(map[string]machine.OwnershipState{"guest": {Verb: machine.VerbApply, State: machine.BlockDone}})
}

func code(t *testing.T, err error) string {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) == 0 {
		t.Fatalf("error carries no diagnostic: %v", err)
	}
	return reported[0].Code
}

// A request is refused for a verb the command does not take, a context name
// that is no DNS label and a Machine the catalog does not declare, and a read
// survey for a context name that is no DNS label or a realization that cannot
// be read.
var labIdentity = substrate.LibvirtIdentity{Context: "lab", OwnershipID: "ctx-cccccccccccccccccccccccccccccccc"}

func TestARequestOrSurveyNamesOnlyWhatTheCommandTakes(t *testing.T) {
	if _, _, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "guest", Verb("hibernate"), false, realized()); code(t, err) != powerRequestInvalid.Code {
		t.Fatalf("an unsupported verb = %v", err)
	}
	if _, _, _, err := requestFor(machine.Standing{}, catalog(), substrate.LibvirtIdentity{Context: "Not_A_Label"}, "guest", Start, false, realized()); code(t, err) != powerRequestInvalid.Code {
		t.Fatalf("an invalid context = %v", err)
	}
	if _, _, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "ghost", Start, false, realized()); err == nil {
		t.Fatal("an undeclared Machine was requested")
	}
	if _, err := readSurveysFor(catalog(), substrate.LibvirtIdentity{Context: "Not_A_Label"}, []string{"guest"}, realized(), nil); code(t, err) != powerRequestInvalid.Code {
		t.Fatalf("a survey of an invalid context = %v", err)
	}
	unreadable := errors.New("realization unreadable")
	failing := realizations(func(string) (machine.OwnershipState, bool, error) { return machine.OwnershipState{}, false, unreadable })
	if _, err := readSurveysFor(catalog(), labIdentity, []string{"guest"}, failing, nil); !errors.Is(err, unreadable) {
		t.Fatalf("a survey over an unreadable realization = %v", err)
	}
}

// An emulated controller is reached at its own allocated port, from the host
// that runs it, and the request names the credential rather than any material.
func TestAnEmulatedControllerIsReachedFromItsProviderHost(t *testing.T) {
	request, physical, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "guest", Stop, false, realized())
	if err != nil {
		t.Fatal(err)
	}
	if physical {
		t.Fatal("a Machine whose controller its provider emulates was resolved as physical")
	}
	want := "https://192.0.2.10:8000/redfish/v1/Systems/" + labIdentity.DomainUUID("guest")
	if request.Controller.Endpoint != want {
		t.Fatalf("endpoint = %q, want %q", request.Controller.Endpoint, want)
	}
	if request.Controller.CredentialsRef != "bmc" {
		t.Fatalf("credential = %q", request.Controller.CredentialsRef)
	}
	if request.Placement.Machine != "host" || request.Placement.Local() {
		t.Fatalf("placement = %+v", request.Placement)
	}
	if request.Verb != Stop || request.Force || request.Version != RequestVersion {
		t.Fatalf("request = %+v", request)
	}
	if canonical, err := request.Canonical(); err != nil || strings.Contains(string(canonical), "bmc-password") {
		t.Fatalf("canonical request: %v %s", err, canonical)
	}
}

// An authored controller belongs to the machine itself, so it is reached from
// the controller host and needs no realization of its own.
func TestAnAuthoredControllerIsReachedFromTheControllerHost(t *testing.T) {
	request, physical, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "metal", Start, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !physical {
		t.Fatal("a Machine that authors its own controller was not resolved as physical")
	}
	if request.Controller.Endpoint != "https://bmc.example.test/redfish/v1/Systems/1" {
		t.Fatalf("endpoint = %q", request.Controller.Endpoint)
	}
	if request.Controller.CredentialsRef != "metal-bmc" || !request.Placement.Local() {
		t.Fatalf("request = %+v", request)
	}
}

// An emulated controller is an effect of the block that realizes its Machine
// on the provider, so power follows that block alone: the Machine's
// installation may have failed, be unproved or still run, and the controller
// still answers. It exists from the apply that completed the block until a
// removal proves the block gone, so a guest a removal refuses can be stopped;
// one the removal proved gone is removed, which a stop reads as off.
func TestPowerFollowsTheMachineBlockNotTheInstallation(t *testing.T) {
	for _, test := range []struct {
		name     string
		state    machine.OwnershipState
		found    bool
		admitted bool
	}{
		{"applied", machine.OwnershipState{Verb: machine.VerbApply, State: machine.BlockDone}, true, true},
		{"removal pending", machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockPending}, true, true},
		{"removal failed", machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockFailed}, true, true},
		{"removal unproved", machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockUnknown}, true, true},
		{"removal running", machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockRunning}, true, true},
		{"apply pending", machine.OwnershipState{Verb: machine.VerbApply, State: machine.BlockPending}, true, false},
		{"apply running", machine.OwnershipState{Verb: machine.VerbApply, State: machine.BlockRunning}, true, false},
		{"apply failed", machine.OwnershipState{Verb: machine.VerbApply, State: machine.BlockFailed}, true, false},
		{"apply unproved", machine.OwnershipState{Verb: machine.VerbApply, State: machine.BlockUnknown}, true, false},
		{"removed", machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockDone}, true, false},
		{"not planned", machine.OwnershipState{}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var asked []string
			realized := func(name string) (machine.OwnershipState, bool, error) {
				asked = append(asked, name)
				return test.state, test.found, nil
			}
			standing := machine.Standing{Held: test.found, Verb: test.state.Verb, State: test.state.State}
			_, _, removed, err := requestFor(standing, catalog(), labIdentity, "guest", Stop, false, realized)
			if strings.Join(asked, ",") != "guest" {
				t.Fatalf("the realization was asked about %v", asked)
			}
			if removed != (test.name == "removed") {
				t.Fatalf("removed = %t", removed)
			}
			if test.name == "removed" {
				if err != nil {
					t.Fatalf("the stop of a removed guest was refused: %v", err)
				}
				_, _, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "guest", Start, false, realized)
				reported := diagnostics.Of(err)
				if len(reported) != 1 || reported[0].Code != "access.unavailable" ||
					reported[0].Message != "the destroy current in this context removed the realization of Machine/guest, so there is nothing to start" {
					t.Fatalf("the start of a removed guest = %+v", reported)
				}
				return
			}
			if test.admitted {
				if err != nil {
					t.Fatalf("a standing realization was refused: %v", err)
				}
				return
			}
			reported := diagnostics.Of(err)
			remedy := "bootwright apply --context lab realizes Machine/guest and proves its identity again"
			if test.found {
				remedy = "bootwright apply --context lab continues the apply that realizes Machine/guest"
			}
			if len(reported) != 1 || reported[0].Code != "access.unavailable" ||
				reported[0].Message != "this Machine's emulated management controller is not realized" ||
				reported[0].Remediation != remedy {
				t.Fatalf("refusal = %+v", reported)
			}
		})
	}
	unread := errors.New("the current operation cannot be read")
	if _, _, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "guest", Stop, false, func(string) (machine.OwnershipState, bool, error) {
		return machine.OwnershipState{}, false, unread
	}); !errors.Is(err, unread) {
		t.Fatalf("an unreadable realization reported %v", err)
	}
	if _, _, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "metal", Stop, false, func(name string) (machine.OwnershipState, bool, error) {
		t.Fatalf("a physical Machine asked about the realization of %s", name)
		return machine.OwnershipState{}, false, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnresolvableTargetOrVerbRefuses(t *testing.T) {
	_, _, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "absent", Start, false, realized())
	if code(t, err) != "access.target" {
		t.Fatalf("unknown Machine: %v", err)
	}
	if remedy := diagnostics.Of(err)[0].Remediation; remedy != "list the Machines this context selects with bootwright machine list --context lab" {
		t.Fatalf("unknown Machine remedy = %q", remedy)
	}
	_, _, _, err = requestFor(machine.Standing{}, catalog(), labIdentity, "controller", Start, false, realized())
	if code(t, err) != "access.unavailable" {
		t.Fatalf("a Machine with no controller at all: %v", err)
	}
	if remedy := diagnostics.Of(err)[0].Remediation; remedy != "declare spec.hardware.bmc on Machine/controller, or place it on a provider that emulates a management controller" {
		t.Fatalf("a Machine with no controller remedy = %q", remedy)
	}
	if _, _, _, err := requestFor(machine.Standing{}, catalog(), labIdentity, "guest", "suspend", false, realized()); code(t, err) != "power.request-invalid" {
		t.Fatalf("unsupported verb: %v", err)
	}
}

func TestARemovedOrUnrealizedTargetNamesItsArmsController(t *testing.T) {
	vsphere := api.NewCatalog([]api.Object{
		object(api.Environment, "lab", m("controller", m("machineRef", "controller"))),
		object(api.Machine, "controller", m("os", m("provided", m()), "access", m("local", m()))),
		object(api.Machine, "guest", m("os", m("provided", m()), "hardware",
			m("providerRef", "vc", "profileRef", "small", "nics", list(m("name", "lan"))))),
		object(api.InfraProvider, "vc", m("vsphere", m(
			"vcenters", list(m("server", "vcenter.example.test", "credentialsRef", "vc-login")),
			"placements", list(m("name", "placement", "server", "vcenter.example.test", "datacenter", "/example", "datastore", "/example/datastore")),
			"machineProfiles", list(m("name", "small", "placementRef", "placement"))))),
	})
	for _, test := range []struct {
		substrate, name, controller string
		catalog                     api.Catalog
	}{
		{"kubevirt", "node-0", "VirtualMachine on its host cluster", kubevirtCatalog()},
		{"vsphere", "guest", "VM on its vCenter", vsphere},
	} {
		t.Run(test.substrate, func(t *testing.T) {
			for _, state := range []realizations{nil, realizedAs(map[string]machine.OwnershipState{
				test.name: {Verb: machine.VerbDestroy, State: machine.BlockDone},
			})} {
				request, _, _, err := requestFor(machine.Standing{}, test.catalog, labIdentity, test.name, Start, false, state)
				got := diagnostics.Of(err)
				if len(got) != 1 || got[0].Code != "access.unavailable" || !strings.Contains(got[0].Message, test.controller) ||
					!strings.Contains(got[0].Remediation, "bootwright apply --context lab realizes Machine/"+test.name) ||
					request.Controller.Endpoint != "" {
					t.Fatalf("request = %+v, refusal = %+v, want a refusal naming %s", request, got, test.controller)
				}
			}
		})
	}
}
