package installation

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/substrate"
)

func TestForeignInstallationRefusalNamesTheMachineAndSafeRecovery(t *testing.T) {
	request := Request{Identity: Identity{Object: "node-a"}}
	found := diagnostics.Of(foreignInstallation("example", request))
	if len(found) != 1 || found[0].Code != "install.foreign-installation" || found[0].Object == nil || found[0].Object.Name != "node-a" {
		t.Fatalf("refusal = %#v", found)
	}
	for _, text := range []string{"another installation", "no installer was booted"} {
		if !strings.Contains(found[0].Message, text) {
			t.Fatalf("message = %s", found[0].Message)
		}
	}
	if !strings.Contains(found[0].Remediation, "does not replace another installation in place") || !strings.Contains(found[0].Remediation, "bootwright context update --name example") ||
		!strings.Contains(found[0].Remediation, "bootwright destroy --context example, whose plan names any disk it erases or deletes and erases a physical Machine's disks only when an earlier attempt may have booted an installer or an earlier erase may have begun on them") {
		t.Fatalf("remedy = %s", found[0].Remediation)
	}
}

// Every stop that proves an attempt refused before its installer booted is one
// this installation or its substrate's pre-boot proof raises, and the unknown
// unanswered read is none of them.
func TestEveryRefusalBeforeBootIsAStopOfTheInstallationOrItsPreBootProof(t *testing.T) {
	known := map[string]bool{}
	for _, stop := range slices.Concat(Stops(), substrate.Stops()) {
		known[stop.Code] = true
	}
	for _, code := range refusedBeforeBoot {
		if !known[code] {
			t.Fatalf("%s is no stop of the installation or its pre-boot proof", code)
		}
	}
	for _, code := range []string{"preboot.target-unanswered", "install.no-outcome", "install.registration-rejected", "install.update-refused", "install.guest-policy-unmet", ""} {
		if RefusedBeforeBoot(code) {
			t.Fatalf("%q reads as a refusal before boot", code)
		}
	}
}
