package installation

import (
	"slices"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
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

var installerLastAnswer = map[string]string{
	"on":    "its management controller last answered power On",
	"other": "its management controller last answered a power state other than On or Off",
}

func installerUnfinished(contextName, continuation string, request Request) error {
	machine := "Machine/" + request.Identity.Object
	if continuation == "" {
		continuation = "bootwright apply --context " + contextName
	}
	budget := strconv.Itoa(request.Budgets.Installer.Attempts) + " attempts " + strconv.Itoa(request.Budgets.Installer.DelaySeconds) + " seconds apart"
	return lifecycle.DetailRefusal{Render: func(detail string) error {
		answer, known := installerLastAnswer[detail]
		if !known {
			answer = "its management controller did not answer the last power read"
		}
		message := "the installer did not power " + machine + " off within its budget of " + budget + "; " + answer
		remedy := "read the installer's stop on the console of " + machine + ", correct its cause"
		if request.subscriptionSourced() {
			message += "; an installer that installs from its subscription stops, with its reason on that console, when its %pre cannot fetch one of its files," +
				" cannot read back one of its settings or refuses the organization or activation key, or when the Satellite refuses the organization or" +
				" activation key, presents a certificate its CA bundle does not verify, cannot be resolved or reached from the install network, serves no" +
				" BaseOS and AppStream repositories for the release in the content view of the activation key, or already holds a host with the hardware" +
				" identity of " + machine
			remedy += " at the Machine or its Satellite, removing there any host an earlier installation left with its hardware identity"
		}
		return failOn(installInstallerUnfinished, diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: request.Identity.Object},
			message, remedy+", then run "+continuation)
	}}
}
