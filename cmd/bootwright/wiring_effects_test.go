//go:build linux && amd64

package main

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// inputOnly names why each kind that is neither effect-bearing nor carried
// by an input-carrier binding bears no effect.
var inputOnly = map[api.Kind]string{
	api.Environment:           "the controller-prerequisites step reads it as the environment's input",
	api.Entitlement:           "the registering steps read it as subscription input",
	api.TrustedSigner:         "the release fill binds its public key into the request it freezes",
	api.MachineImage:          "the machine and installation steps read it as input",
	api.MachineInstallProfile: "the installation step reads it as input",
	api.NetworkConfig:         "the machine and host steps read it as input",
	api.ClusterAddon:          "its ClusterAddonBinding realizes it",
	api.ClusterAddonProfile:   "the add-on instance reads it as input",
	api.OIDCProvider:          "the cluster steps read it as identity provider input",
	api.LDAPServer:            "the cluster steps read it as identity provider input",
	api.Secret:                "custody binds its material, which no step realizes",
}

// carriedKinds names every kind an input-carrier binding's contract carries.
func carriedKinds(resolver capabilityResolver) []api.Kind {
	var carried []api.Kind
	for _, bound := range resolver {
		if contract := bound.capability.Contract(); contract.Role == capability.InputCarrier {
			for _, kind := range contract.Carried {
				carried = append(carried, api.Kind(kind))
			}
		}
	}
	return carried
}

// Every registered kind either bears an effect, by exactly one domain's
// predicate (a managed infrastructure service by its own), or is carried by
// an input-carrier binding, or says why it bears none. A new kind fails until
// its domain decides.
func TestEveryKindIsEffectBearingByExactlyOneDomainOrCarriedOrInputOnly(t *testing.T) {
	t.Parallel()
	carried := carriedKinds(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}))
	if !slices.Contains(carried, api.Network) {
		t.Fatalf("no input-carrier binding carries Network: %v", carried)
	}
	bearing := api.MapValue(
		api.FieldValue{Name: "management", Value: api.StringValue("managed")},
		api.FieldValue{Name: "enabled", Value: api.BoolValue(true)},
		api.FieldValue{Name: "os", Value: api.MapValue(api.FieldValue{Name: "install", Value: api.MapValue(api.FieldValue{Name: "profileRef", Value: api.StringValue("profile")})})},
	)
	for _, kind := range api.Kinds() {
		object := api.NewObject(kind, "probe", api.Value{}, bearing)
		holders := 0
		if _, bears := infrastructureservices.EffectBearing(object); bears {
			holders++
		}
		for _, predicate := range domainEffects() {
			if _, bears := predicate(object); bears {
				holders++
			}
		}
		_, composed := effectBearing(object)
		reason, input := inputOnly[kind]
		none := input || slices.Contains(carried, kind)
		switch {
		case input && slices.Contains(carried, kind):
			t.Errorf("%s is carried by an input-carrier binding and also says it bears none: %s", kind, reason)
		case input && reason == "":
			t.Errorf("%s bears no effect without saying why", kind)
		case none && (holders != 0 || composed):
			t.Errorf("%s bears no effect, but %d domains claim it", kind, holders)
		case !none && (holders != 1 || !composed):
			t.Errorf("%s bears an effect by %d domains; exactly one owns it", kind, holders)
		}
	}
}
