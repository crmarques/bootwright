package installation

import (
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type EraseBoot struct {
	Placement   machineref.Placement
	Publication Publication
	Server      string
	ServedRoot  string
}

func EraseBootOn(catalog api.Catalog, selection api.Value, controller, contextName, ownershipID, machine, owner string) (EraseBoot, error) {
	consumer, object, err := publicationSubtree(erasePublications, machine, ownershipID)
	if err != nil {
		return EraseBoot{}, err
	}
	server, private, certificate, err := privatePublication(catalog, selection, contextName, consumer, object, owner)
	if err != nil {
		return EraseBoot{}, err
	}
	placement, err := artifactserver.PlacementFor(catalog, server, controller)
	if err != nil {
		return EraseBoot{}, err
	}
	private.CertificateRef = certificate
	return EraseBoot{Placement: placement, Publication: *private, Server: server.Name(), ServedRoot: artifactserver.ServedRoot(contextName, server.Name())}, nil
}

func ProfileEraseSelection(catalog api.Catalog, machine api.Object) (api.Value, string, error) {
	profile, ok := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	if !ok {
		return api.Value{}, "", installRequestInvalid.Fail(machine.Identity()+" names no install profile for its erase publication", "")
	}
	return profile.Spec().Get("installer", "anaconda", "redfishVirtualMedia", "artifactServerEndpoint"), profile.Identity(), nil
}

func PinEraseImage(catalog api.Catalog, reference, owner string, records map[string]MediaRecord) (Media, error) {
	return pinRHELImage(catalog, reference, owner, records, "physical erase")
}

func FleetKeyRef(catalog api.Catalog) string { return fleetKeyRef(catalog) }

func TargetFor(catalog api.Catalog, machine api.Object, context lifecycle.ContextIdentity, controllerMachine string) (Target, error) {
	return targetFor(catalog, machine, context, controllerMachine)
}

func InstallerArgumentsFor(catalog api.Catalog, machine api.Object, target Target, identity Identity) ([]string, error) {
	return installerArguments(catalog, machine, Request{Target: target, Identity: identity})
}

func FleetAuthorizedKey(execution lifecycle.Execution, fleetKeyRef string) (string, error) {
	return AuthorizedKey(execution, Request{FleetKeyRef: fleetKeyRef})
}

func ControllerCredentialClass(target substrate.Arm) secrets.Class {
	return controllerCredentialClass(target)
}
