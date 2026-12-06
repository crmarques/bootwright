package power

import (
	"context"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/registeredpower"
)

// RegisteredRequest binds a transition to the original Machine proof and
// placement.
func RegisteredRequest(proof lifecycle.BlockEvidence, verb Verb, realizer registeredpower.RegisteredPower) (Request, machine.HardwareIdentity, error) {
	block := proof.Block
	if realizer == nil || proof.Verb != reconciliation.Apply || proof.State != reconciliation.BlockDone || proof.Operation == "" ||
		proof.Kind != string(api.Machine) || block.Kind != proof.Kind || block.Object != proof.Object ||
		proof.Implementation != block.Implementation || verb != Start && verb != Stop {
		return Request{}, machine.HardwareIdentity{}, UnprovedRegisteredMachine()
	}
	target, pin, found, err := realizer.RegisteredMachine(proof)
	if err != nil {
		return Request{}, machine.HardwareIdentity{}, err
	}
	contextName, valid := api.ParseContextName(target.Context)
	if !found || !valid || target.Object != block.Object || target.Block != block.ID || !pin.Present() {
		return Request{}, machine.HardwareIdentity{}, UnprovedRegisteredMachine()
	}
	controller := target.Controller
	return Request{
		Arm: target.Arm, Placement: target.Placement, Version: RequestVersion, Verb: verb,
		Identity: Identity{Context: contextName, Object: target.Object},
		Controller: Access{Endpoint: controller.Endpoint, CredentialsRef: controller.CredentialsRef, HostCluster: controller.HostCluster,
			TLSVerification: controller.TLSVerification, TLSVerify: controller.TLSVerify, TrustBundleRef: controller.TrustBundleRef},
		MachinePort: substrate.NewMachinePort(target.Arm, controller, ""),
	}, pin, nil
}

// DriveRegistered uses the registered attempt’s runtime, logs and bound material.
func DriveRegistered(ctx context.Context, runner Runner, lender RegisteredLender, execution lifecycle.Execution, frozen Request, pin machine.HardwareIdentity, host HostIdentity) error {
	if runner == nil || lifecycle.ReadOnlyRun(execution) || execution.Operation == "" || execution.Block.ID == "" ||
		execution.Context != string(frozen.Identity.Context) || frozen.Identity.Object == "" ||
		frozen.Force || frozen.Verb != Start && frozen.Verb != Stop || frozen.Version != RequestVersion ||
		!slices.Contains(substrate.Realized(), frozen.Arm) || frozen.Controller.HostCluster != "" && (lender == nil || execution.LendProduced == nil || frozen.Verb != Stop) {
		return powerRequestInvalid.Fail("this attempt cannot drive the requested machine power transition", "")
	}
	physical := substrate.PhysicalController(frozen.Arm)
	if !pin.Present() || physical && strings.TrimSpace(host.UUID) == "" && len(host.MACs) == 0 {
		return powerIdentityChanged.Fail("the power transition lacks its original Machine identity or its controller host proof",
			"check the recorded operation with bootwright status --context "+execution.Context+" and follow its recovery command")
	}
	canonical, err := frozen.Canonical()
	if err != nil {
		return err
	}
	digest, err := reconciliation.RequestDigest(reconciliation.BlockDefinition{
		Kind: "Machine", Object: frozen.Identity.Object, Implementation: Implementation, ContentDigest: ContentDigest(), Request: canonical,
	})
	if err != nil {
		return err
	}
	bounds, _ := substrate.MachineBoundsFor(frozen.Arm)
	deadline := powerDeadline(frozen.Arm, frozen.Verb) + bounds.PreBoot
	if frozen.Controller.HostCluster != "" {
		lent, back, err := lender.LendHostAccess(ctx, execution, frozen.Controller.HostCluster, hostedNamespace(frozen.Controller), frozen.Placement, deadline)
		if err != nil {
			return err
		}
		defer back()
		execution.Material = maps.Clone(execution.Material)
		if execution.Material == nil {
			execution.Material = map[string]secrets.Material{}
		}
		execution.Material[lentKubeconfig] = lent
	}
	request := lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: Implementation, Operation: Operation, Variable: Variable, Canonical: canonical,
		Placement: frozen.Placement, Materials: driveMaterials(frozen), Values: pinValues(pin),
		Deadline: deadline,
	})
	if frozen.Arm == substrate.ArmBaremetal {
		request.TransportRefusals = []string{lifecycle.RefusalAdapterTransport}
	}
	request.Digest = digest
	if request.MaterialValues == nil {
		request.MaterialValues = map[string]string{}
	}
	request.Refusals = map[string]error{
		identityMismatch: identityRefusal(frozen, request.OutputRemediation, machine.Standing{Unavailable: true}, execution.Continuation),
	}
	physicalProofs(&request, target{frozen: frozen, physical: physical, pin: pin, host: host})
	request.MaterialValues["lifecyclePower"] = "true"
	if substrate.EmulatedBMC(frozen.Arm) {
		request.MaterialValues["proveControllerSystem"] = "true"
	}
	result, err := runner.Run(ctx, request)
	defer lifecycle.ClearProduced(result.Produced)
	if err != nil {
		return err
	}
	_, err = validate(result.Evidence, frozen, digest)
	return err
}
