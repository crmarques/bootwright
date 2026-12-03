package installation

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// refusedBeforeBoot are raised only before any installer image is inserted;
// an unanswered pre-boot read stays unknown and is not one of them.
var refusedBeforeBoot = []string{installForeignInstallation.Code, installSourceChanged.Code,
	"preboot.hardware-mismatch", "preboot.identity-mismatch", "preboot.machine-running", "preboot.tpm-absent",
	"preboot.firmware-mismatch", "preboot.firmware-not-applied"}

// RefusedBeforeBoot reports whether an installation attempt that stopped with
// code refused before it booted any installer, so it wrote nothing to the disks.
func RefusedBeforeBoot(code string) bool { return slices.Contains(refusedBeforeBoot, code) }

func foreignInstallation(contextName string, request Request) error {
	return failOn(installForeignInstallation, diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: request.Identity.Object},
		"Machine/"+request.Identity.Object+" answered with another installation's marker, so no installer was booted and its disks were not overwritten",
		"verify the declared Machine and its management controller; Bootwright does not replace another installation in place. Correct the declaration by taking this context back with bootwright destroy --context "+contextName+
			", whose plan names any disk it erases or deletes and erases a physical Machine's disks only when an earlier attempt may have booted an installer or an earlier erase may have begun on them; importing the corrected input with bootwright context update --name "+contextName+" --input-dir <directory>, then running bootwright apply --context "+contextName)
}
