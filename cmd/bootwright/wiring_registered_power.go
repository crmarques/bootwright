package main

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/registeredpower"
)

func requestForRegisteredMachine(resolver lifecycle.CapabilityResolver, proof lifecycle.BlockEvidence, verb power.Verb) (power.Request, machine.HardwareIdentity, error) {
	bound, offered := resolver.Resolve(proof.Kind, proof.Implementation)
	realizer, supported := bound.(registeredpower.RegisteredPower)
	if !offered || !supported || bound.Contract().Role != capability.RealizesMachine {
		return power.Request{}, machine.HardwareIdentity{}, power.UnprovedRegisteredMachine()
	}
	return power.RegisteredRequest(proof, verb, realizer)
}

func registeredMachineDriver(resolver lifecycle.CapabilityResolver, runner power.Runner, lender power.RegisteredLender) func(context.Context, lifecycle.Execution, lifecycle.BlockEvidence, bool) error {
	return func(ctx context.Context, e lifecycle.Execution, proof lifecycle.BlockEvidence, on bool) error {
		verb := power.Stop
		if on {
			verb = power.Start
		}
		request, pin, err := requestForRegisteredMachine(resolver, proof, verb)
		if err != nil {
			return err
		}
		// The native endpoint and identity stay frozen across context rename.
		request.Identity.Context = api.ContextName(e.Context)
		var host power.HostIdentity
		if substrate.PhysicalController(request.Arm) {
			host, err = (machineIdentities{}).ControllerHost(ctx)
			if err != nil {
				return err
			}
		}
		return power.DriveRegistered(ctx, runner, lender, e, request, pin, host)
	}
}
