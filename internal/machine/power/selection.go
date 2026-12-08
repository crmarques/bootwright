package power

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

// realizations answers the Realization port for the Machines of one context.
// A nil value answers that this context realizes nothing.
type realizations func(name string) (machine.OwnershipState, bool, error)

// requestFor derives the frozen power request for one exact Machine. Power
// always goes through the Machine's own management controller, so a virtual
// and a physical server take the same path: the realized target answers where
// that controller is and how its transport is trusted, and this package never
// learns which substrate answered. Whether the Machine is physical travels
// beside the request rather than in it: it decides whether the operation holds
// the Machine to a proved identity first, never what the adapter is asked.
func requestFor(standing machine.Standing, catalog api.Catalog, identity substrate.LibvirtIdentity, name string, verb Verb, force bool, realized realizations) (Request, bool, bool, error) {
	if !slices.Contains([]Verb{Start, Stop, Restart, EjectMedia, RestartBMC}, verb) {
		return Request{}, false, false, powerRequestInvalid.Fail("unsupported power verb", "")
	}
	contextName := identity.Context
	context, valid := api.ParseContextName(contextName)
	if !valid {
		return Request{}, false, false, powerRequestInvalid.Fail("the context name is not a lowercase DNS label", "")
	}
	if err := undeclared(catalog, contextName, []string{name}); err != nil {
		return Request{}, false, false, err
	}
	object, _ := catalog.Find(api.Machine, name)
	controllerMachine, err := lifecycle.ControllerMachine(catalog)
	if err != nil {
		return Request{}, false, false, err
	}
	if verb == RestartBMC {
		if err := physicalRedfish(catalog, object, contextName, controllerMachine); err != nil {
			return Request{}, false, false, err
		}
	}
	target, controller, placement, physical, removed, err := controllerFor(standing, catalog, object, identity, controllerMachine, realized)
	if err != nil {
		return Request{}, false, false, err
	}
	if removed && verb != Stop && verb != EjectMedia {
		label := object.Identity()
		if !substrate.EmulatedBMC(target.Port) {
			label += " as a " + substrate.ControllerName(target.Port)
		}
		exit, remedy := machine.NextStep(standing, machine.OwnershipState{Verb: machine.VerbDestroy, State: machine.BlockDone}, contextName, object.Identity())
		return Request{}, false, false, failure("access.unavailable",
			"the destroy current in this context removed the realization of "+label+", so there is nothing to "+string(verb), remedy, exit)
	}
	return Request{
		Arm: target.Port, Controller: controller, Force: force, MachinePort: target.MachinePort(""),
		Identity:  Identity{Context: context, Object: object.Name()},
		Placement: placement, Verb: verb, Version: RequestVersion,
	}, physical, removed, nil
}

func physicalRedfish(catalog api.Catalog, object api.Object, contextName, controllerMachine string) error {
	target, err := managedTarget(catalog, object, substrate.LibvirtIdentity{Context: contextName}, controllerMachine)
	if err != nil {
		return err
	}
	if target.Physical && substrate.PhysicalController(target.Port) {
		return nil
	}
	return refusedOn(object.Name(), object.Identity()+" is not a physical machine managed through Redfish, so its management controller is not restarted",
		"restart a managed Machine's controller through the substrate that realizes it; bootwright machine bmc restart reaches only a physical machine's own BMC")
}

// undeclared refuses every name the context declares no Machine for at once.
func undeclared(catalog api.Catalog, contextName string, names []string) error {
	var missing []string
	for _, name := range names {
		if _, ok := catalog.Find(api.Machine, name); !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	message := "the selected context declares no Machine named " + missing[0]
	if len(missing) > 1 {
		message = "the selected context declares no Machines named " + strings.Join(missing, ", ")
	}
	return failure("access.target", message, "list the Machines this context selects with bootwright machine list --context "+contextName)
}

// controllerFor resolves the endpoint this Machine is managed through, the
// host that reaches it, and whether the Machine is physical. A Machine the
// substrate realizes is reached through the controller that realization
// created, so it answers only while that realization stands; a physical
// Machine's controller exists without Bootwright and is never asked about.
func controllerFor(standing machine.Standing, catalog api.Catalog, object api.Object, identity substrate.LibvirtIdentity, controllerMachine string, realized realizations) (substrate.Target, Access, machine.Placement, bool, bool, error) {
	target, err := managedTarget(catalog, object, identity, controllerMachine)
	if err != nil {
		return substrate.Target{}, Access{}, machine.Placement{}, false, false, err
	}
	removed := false
	if !target.Physical {
		state, admitted, gone, err := reachable(realized, object.Name())
		if err != nil {
			return substrate.Target{}, Access{}, machine.Placement{}, false, false, err
		}
		removed = gone
		if !admitted && !removed {
			exit, remedy := machine.NextStep(standing, state, identity.Context, object.Identity())
			return substrate.Target{}, Access{}, machine.Placement{}, false, false, failure("access.unavailable",
				"this Machine's "+substrate.ControllerName(target.Port)+" is not realized", remedy, exit)
		}
	}
	access, placement, physical, err := endpointFor(target, controllerMachine)
	return target, access, placement, physical, removed, err
}

// managedTarget resolves the realized target whose controller manages a
// Machine, without asking whether that controller exists yet.
func managedTarget(catalog api.Catalog, object api.Object, identity substrate.LibvirtIdentity, controllerMachine string) (substrate.Target, error) {
	if substrate.MachineProviderRef(object) == "" && !substrate.MachineBMC(object).Present() {
		return substrate.Target{}, failure("access.unavailable",
			"this Machine has no management controller this context can reach",
			"declare "+substrate.BMCPath+" on "+object.Identity()+", or place it on a provider that emulates a management controller")
	}
	return substrate.TargetForContext(catalog, object, identity, controllerMachine)
}

// reachable reports whether the block that realizes a Machine on its provider
// stands, whatever the Machine's installation reached, and whether a removal
// proved it gone. An apply that completed it created the controller, and a removal
// that has not proved it gone has not yet taken it back, so a guest it refuses can be stopped.
func reachable(realized realizations, name string) (machine.OwnershipState, bool, bool, error) {
	if realized == nil {
		return machine.OwnershipState{}, false, false, nil
	}
	state, found, err := realized(name)
	if err != nil || !found {
		return machine.OwnershipState{}, false, false, err
	}
	removed := !state.MixedOwnership && state.Verb == machine.VerbDestroy && state.State == machine.BlockDone
	return state, state.Held(), removed, nil
}

func endpointFor(target substrate.Target, controllerMachine string) (Access, machine.Placement, bool, error) {
	placement, err := machine.PlacementFor(target.PlacementMachine, controllerMachine)
	if err != nil {
		return Access{}, machine.Placement{}, false, err
	}
	return Access{
		CredentialsRef:  target.Controller.CredentialsRef,
		Endpoint:        target.Controller.Endpoint,
		HostCluster:     target.Controller.HostCluster,
		TLSVerify:       target.Controller.TLSVerify,
		TrustBundleRef:  target.Controller.TrustBundleRef,
		TLSVerification: target.Controller.TLSVerification,
	}, placement, target.Physical, nil
}
