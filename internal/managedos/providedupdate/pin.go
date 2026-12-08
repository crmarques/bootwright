package providedupdate

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type TreeProof struct {
	Media string
	Path  string
}

type TreeProofs func(proofs []lifecycle.BlockEvidence, profile string) (TreeProof, error)

func releasePin(input lifecycle.PlanInput, object api.Object) (*ReleasePin, error) {
	if machine.ProvidedUpdateSubscriptionManagerPin(object) {
		return &ReleasePin{SubscriptionManager: &struct{}{}}, nil
	}
	name := machine.ProvidedUpdatePackageTree(object)
	if name == "" {
		return nil, nil
	}
	catalog := input.State.Effective()
	profile, _ := catalog.Find(api.MachineInstallProfile, name)
	lent, gap, err := artifactserver.LendTree(catalog, profile, input.Context.Name, input.Context.OwnershipID)
	switch {
	case err != nil:
		return nil, err
	case gap == artifactserver.TreeNotStoreMedia || gap == artifactserver.TreeLendable && !managedos.ValidMediaName(lent.Media):
		return nil, pinSourceUnsupported.Fail(object.Identity()+" pins its RHEL minor to "+profile.Identity()+", whose hosted DVD is not a media store image",
			"set spec.installer.anaconda.packageSource.hostedTree.fromMedia on "+profile.Identity()+" to local-media:<image> after bootwright catalog media add")
	case gap == artifactserver.TreeNoHTTPSEndpoint:
		return nil, pinSourceUnsupported.Fail(object.Identity()+" pins its RHEL minor to the hosted DVD of "+profile.Identity()+", whose artifact server has no unique HTTPS endpoint at the selected address",
			"declare exactly one HTTPS endpoint at that address on the artifact server; the host downloads packages only over verified TLS")
	case gap == artifactserver.TreeNoCertificate:
		return nil, pinSourceUnsupported.Fail(object.Identity()+" pins its RHEL minor to the hosted DVD of "+profile.Identity()+", whose artifact server declares no serving certificate",
			"set spec.tls.secretRef on the artifact server that publishes the DVD")
	}
	return &ReleasePin{PackageTree: &PackageTreePin{CertificateRef: lent.CertificateRef, Media: lent.Media, Profile: profile.Name(), PublicationPath: lent.PublicationPath, URL: lent.URL}}, nil
}

func planText(request Request) (string, []string) {
	machineName, release := request.Identity.Object, request.Release
	description := "update " + machineName + " within RHEL " + release
	impacts := []string{"update packages and reboot if changed on " + machineName}
	switch request.Policy {
	case PolicyToRelease:
		description = "update " + machineName + " to RHEL " + release
		impacts = []string{"update packages to RHEL " + release + " and reboot if changed on " + machineName}
	case PolicyToLatest:
		description = "update " + machineName + " to the newest release of RHEL " + release
		impacts = []string{"update packages to the newest release of RHEL " + release + " and reboot if changed on " + machineName}
	}
	if len(request.Repositories) != 0 {
		description += " using repositories " + strings.Join(request.Repositories, ", ")
	}
	if request.Pin == nil {
		return description, impacts
	}
	if request.Policy == PolicyToLatest {
		return "clear the RHEL release lock with Subscription Manager and " + description,
			append([]string{"clear the persistent RHEL release lock on " + machineName}, impacts...)
	}
	mechanism := "Subscription Manager"
	if request.Pin.PackageTree != nil {
		mechanism = "the hosted DVD of " + request.Pin.PackageTree.Profile
	}
	return "pin RHEL " + release + " with " + mechanism + " and " + description,
		append([]string{"set the persistent RHEL release lock on " + machineName}, impacts...)
}

func requires(request Request) []reconciliation.ObjectRef {
	refs := []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: request.Identity.Object, Family: machine.HardwareFamily}}
	if request.Pin != nil && request.Pin.PackageTree != nil {
		refs = append(refs, reconciliation.ObjectRef{Kind: string(api.MachineInstallProfile), Object: request.Pin.PackageTree.Profile, Family: machine.TreeFamily})
	}
	return refs
}

func (r Request) secretReferences() []string {
	references := r.Placement.SecretReferences()
	if r.Pin != nil && r.Pin.PackageTree != nil {
		references = append(slices.Clone(references), r.Pin.PackageTree.CertificateRef)
	}
	return references
}

func (c Capability) treeMaterials(execution lifecycle.Execution, request Request, operation string) ([]lifecycle.MaterialFile, error) {
	if operation != "apply" || request.Pin == nil || request.Pin.PackageTree == nil {
		return nil, nil
	}
	tree := request.Pin.PackageTree
	if c.trees == nil {
		return nil, requestInvalid.Fail("the hosted DVD proof reader is not bound", "")
	}
	proofs := execution.ApplyProved
	if len(proofs) == 0 {
		proofs = execution.Proved
	}
	proof, err := c.trees(proofs, tree.Profile)
	if err != nil {
		return nil, err
	}
	if proof.Media != tree.Media || proof.Path != tree.PublicationPath {
		return nil, pinSourceChanged.Fail("Machine/"+request.Identity.Object+": the hosted DVD of MachineInstallProfile/"+tree.Profile+" differs from the publication this operation froze",
			"restore the frozen hosted DVD publication, or take the context back with bootwright destroy and apply it again")
	}
	return []lifecycle.MaterialFile{{Name: "tree-ca", Secret: tree.CertificateRef, Part: secrets.CertificatePart, Variable: "treeCA"}}, nil
}
