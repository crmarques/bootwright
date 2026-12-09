package installation

import (
	"context"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func latestCatalog() api.Catalog {
	return labCatalog(declaring(registeringProfile(), "toLatest", "9"), rhelEntitlement())
}

func TestAnUpdateToLatestAdmitsAnyMinorOfItsMajorInEveryImageRole(t *testing.T) {
	hosted := latestCatalog()
	cdrom := labCatalog(withoutPackageSource(declaring(registeringProfile(), "toLatest", "9")), rhelEntitlement(), checksummedImage(bootDigest))
	subscription := subscriptionSourceCatalog(declaring(subscriptionSourceProfile(), "toLatest", "9"))
	for _, version := range []string{"9.0", "9.8", "9.9", "9.10"} {
		records := recordsOf(version)
		if _, err := planWith(&fixtureMedia{records: records}, hosted); err != nil {
			t.Fatalf("%s: a hosted tree installation refused: %v", version, diagnostics.Of(err))
		}
		if err := treePlan(hosted, records); err != nil {
			t.Fatalf("%s: the hosted tree publication refused: %v", version, diagnostics.Of(err))
		}
		if _, err := planWith(&fixtureMedia{records: records}, cdrom); err != nil {
			t.Fatalf("%s: a boot DVD installation refused: %v", version, diagnostics.Of(err))
		}
		if err := RefusedReleases(subscription, pinnedRequest(t, subscription), records); err != nil {
			t.Fatalf("%s: a subscription boot image refused: %v", version, diagnostics.Of(err))
		}
		request, _ := onlyRequest(t, cdrom)
		if _, err := PinDiscoveryBootMedia(cdrom, request, records); err != nil {
			t.Fatalf("%s: a disk-discovery boot image refused: %v", version, diagnostics.Of(err))
		}
	}
}

func TestAnUpdateToLatestRefusesAnotherMajor(t *testing.T) {
	const profile = "MachineInstallProfile/rhel-9-8"
	catalog := labCatalog(withoutPackageSource(declaring(registeringProfile(), "toLatest", "9")), rhelEntitlement())
	request, _ := onlyRequest(t, catalog)
	for _, found := range []string{"8.10", "10.0", "99.1"} {
		reported := onlyDiagnostic(t, RefusedReleases(catalog, request, recordsOf(found)))
		if reported.Code != "install.media-unusable" ||
			reported.Message != bootImageName+" holds release "+found+" and "+profile+" declares spec.os.version 9, and spec.updates.policy toLatest admits only a release of that major" ||
			reported.Remediation != "set spec.os.version on "+profile+" to the major of "+found+", or import a 9 image" {
			t.Fatalf("%s: refusal = %+v", found, reported)
		}
	}
}

func TestAnUpdateToLatestFreezesItsMajorAndWritesItAsTheReleaseVariable(t *testing.T) {
	updating := plannedRequest(t, &fixtureMedia{records: recordsOf("9.8")}, latestCatalog())
	if updating.Update == nil || updating.Update.Policy != "toLatest" || updating.ExpectedRelease != "9" {
		t.Fatalf("update = %+v", updating.Update)
	}
	canonical, err := updating.Canonical()
	if err != nil || !strings.Contains(string(canonical), `"update":{"policy":"toLatest"}`) || !strings.Contains(string(canonical), `"expectedRelease":"9"`) {
		t.Fatalf("the canonical request = %s (%v)", canonical, err)
	}
	if !strings.Contains(updating.Kickstart, "printf '%s\\n' '9' > "+ReleaseVariablePath) {
		t.Fatalf("the %%post does not write the declared major:\n%s", updating.Kickstart)
	}
	if !strings.Contains(stepText(updating), "update packages to the newest release of the declared major") {
		t.Fatalf("the update step does not name an update to the newest release: %q", stepText(updating))
	}
	decoded, err := DecodeRequest(canonical)
	if err != nil || *decoded.Update != *updating.Update {
		t.Fatalf("the frozen toLatest request does not decode: %+v (%v)", decoded.Update, diagnostics.Of(err))
	}
}

func TestAnUpdateAcceptsAMajorOnlyReleaseOnlyUnderToLatest(t *testing.T) {
	const profile = "MachineInstallProfile/rhel-9-8"
	for _, policy := range []string{"withinRelease", "toRelease"} {
		_, _, err := releaseFor(declaring(registeringProfile(), policy, "9"))
		reported := onlyDiagnostic(t, err)
		if reported.Code != "install.unsupported" || !strings.Contains(reported.Message, "which is not a <major>.<minor> release such as 9.8") {
			t.Errorf("%s with a major: refusal = %+v", policy, reported)
		}
	}
	release, update, err := releaseFor(declaring(registeringProfile(), "toLatest", "9"))
	if err != nil || update == nil || update.Policy != "toLatest" || release != "9" {
		t.Fatalf("toLatest with a major = %+v (%v)", update, diagnostics.Of(err))
	}
	_, _, err = releaseFor(declaring(registeringProfile(), "toLatest", "9.8"))
	reported := onlyDiagnostic(t, err)
	if reported.Code != "install.unsupported" || reported.Message != profile+" updates to the newest release of 9.8, which is not a <major> such as 9" {
		t.Fatalf("toLatest with a minor: refusal = %+v", reported)
	}
}

func latestEvidence(t *testing.T, request Request, update UpdateEvidence, system OSEvidence) []byte {
	t.Helper()
	marker, _ := MarkerFor(request, fixtureDigest)
	return updateEvidence(t, request, string(marker), update, func(evidence *Evidence) { evidence.OS = system })
}

func TestAnUpdateToLatestCompletesOnlyOnARealizedMinorOfItsMajorUnderTheMajorPin(t *testing.T) {
	request := plannedRequest(t, &fixtureMedia{records: recordsOf("9.8")}, latestCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	kernel := "5.14.0-611.5.1.el9_7.x86_64"
	complete := UpdateEvidence{Kernel: KernelVersion(kernel), Packages: 212, Pin: pinMajor, Rebooted: true, Release: "9.10", State: updateComplete, Transaction: 3}
	system := OSEvidence{ID: "rhel", VersionID: "9.10"}
	if err := ValidatePresence(latestEvidence(t, request, complete, system), request, fixtureDigest, string(marker)); err != nil {
		t.Fatalf("a complete update to the newest release with OS evidence was refused: %v", diagnostics.Of(err))
	}
	const unmet = "the installed machine has not completed its update to the newest release of 9"
	for name, test := range map[string]struct {
		update  UpdateEvidence
		system  OSEvidence
		message string
	}{
		"another major":     {complete, OSEvidence{ID: "rhel", VersionID: "10.0"}, "Machine/rhel-01 reports VERSION_ID 10.0, and its installation declares the newest release of 9"},
		"an earlier major":  {complete, OSEvidence{ID: "rhel", VersionID: "8.10"}, "Machine/rhel-01 reports VERSION_ID 8.10, and its installation declares the newest release of 9"},
		"no guest release":  {complete, OSEvidence{}, "the installation did not prove the guest is RHEL"},
		"a stale receipt":   {complete, OSEvidence{ID: "rhel", VersionID: "9.9"}, "the installed release contradicts the completed update"},
		"an upgraded state": {UpdateEvidence{Kernel: KernelVersion(kernel), Packages: 212, Pin: pinMajor, Release: "9.10", State: updateUpgraded, Transaction: 3}, system, unmet},
		"a pending state":   {UpdateEvidence{Kernel: KernelVersion(kernel), Pin: pinMajor, Release: "9.10", State: updatePending}, system, unmet},
		"a release pin":     {UpdateEvidence{Kernel: KernelVersion(kernel), Packages: 212, Pin: pinRelease, Rebooted: true, Release: "9.10", State: updateComplete, Transaction: 3}, system, "the installed machine's update to the newest release of 9 names a pin its registration does not hold"},
	} {
		reported := diagnostics.Of(ValidatePresence(latestEvidence(t, request, test.update, test.system), request, fixtureDigest, string(marker)))
		if len(reported) != 1 || reported[0].Message != test.message {
			t.Errorf("%s: refusal = %#v", name, reported)
		}
	}
	for _, update := range []UpdateEvidence{{Kernel: KernelVersion(kernel), Pin: pinMajor, Release: "9", State: updatePending}, {Kernel: KernelVersion(kernel), Pin: pinMajor, Release: "9.x", State: updatePending}} {
		if _, err := decodeEvidence(latestEvidence(t, request, update, system), fixtureDigest); err == nil {
			t.Errorf("evidence recording the unrealized release %q decodes", update.Release)
		}
	}
}

func TestAnUpdateToLatestStillOnItsEarlierMinorIsAPositivePartial(t *testing.T) {
	request := plannedRequest(t, &fixtureMedia{records: recordsOf("9.8")}, latestCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	kernel := "5.14.0-611.5.1.el9_7.x86_64"
	for _, update := range []UpdateEvidence{{State: updateAbsent}, {Kernel: KernelVersion(kernel), Pin: pinMajor, Release: "9.10", State: updatePending},
		{Kernel: KernelVersion(kernel), Packages: 412, Pin: pinMajor, Release: "9.10", State: updateUpgraded, Transaction: 7}} {
		evidence := updateEvidence(t, request, string(marker), update, func(evidence *Evidence) {
			unfinished(evidence)
			evidence.OS.VersionID = "9.8"
		})
		if effect, err := installationEffect(reconciliation.Apply, evidence, request, fixtureDigest, string(marker)); effect != reconciliation.EffectPartial {
			t.Fatalf("%+v: effect = %s (%v)", update, effect, diagnostics.Of(err))
		}
	}
}

func TestApplyWordsEveryRefusalOfAnUpdateToTheNewestRelease(t *testing.T) {
	catalog := latestCatalog()
	request, err := PinMedia(catalog, plannedRequest(t, &fixtureMedia{records: recordsOf("9.8")}, catalog), labRecords())
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	runner := &fakeRunner{}
	_, _ = New(runner).Apply(context.Background(), registrationExecution(t, request, []byte("org"), []byte("key")))
	if len(runner.requests) != 1 {
		t.Fatal("apply did not reach the adapter")
	}
	refusals := runner.requests[0].Refusals
	machine, profile := "Machine/rhel-01", "MachineInstallProfile/rhel-9-8"
	const again = "then run bootwright destroy --context lab and apply again"
	for _, test := range []struct{ reason, detail, message, remediation string }{
		{"update-release-mismatch", "10.0", machine + " reports VERSION_ID 10.0, and its installation declares the newest release of 9",
			"run bootwright destroy --context lab, make the update sources of " + profile + " offer releases of 9 alone, and apply again"},
		{"update-release-drift", "9.7@rhel-9-for-x86_64-baseos-rpms", "the update of " + machine + " would move redhat-release to 9.7 from repository rhel-9-for-x86_64-baseos-rpms, which is not the newest release of 9 its update sources offer",
			"disable repository rhel-9-for-x86_64-baseos-rpms of " + profile + " or make it serve the releases of 9 its other update sources serve, " + again},
		{"update-unavailable", "metadata", "a repository did not answer while " + machine + " updated to the newest release of 9: metadata",
			"restore the route from " + machine + " to its update sources, then run bootwright apply --context lab again"},
		{"update-failed", "resolution", "the package transaction of " + machine + " failed while it updated to the newest release of 9: resolution",
			"run bootwright apply --context lab again once the update sources of " + profile + " offer a consistent transaction, or run bootwright destroy --context lab and set spec.updates.policy to none"},
	} {
		named, ok := refusals[test.reason]
		if !ok {
			t.Fatalf("apply names no %s refusal", test.reason)
		}
		reported := diagnostics.Of(named.(interface{ WithDetail(string) error }).WithDetail(test.detail))
		if len(reported) != 1 || reported[0].Message != test.message || reported[0].Remediation != test.remediation {
			t.Errorf("%s with %q = %#v", test.reason, test.detail, reported)
		}
	}
	none := diagnostics.Of(refusals["update-no-repository"])
	if len(none) != 1 || none[0].Message != machine+" has no enabled repository to update the newest release of 9 from" {
		t.Errorf("update-no-repository = %#v", none)
	}
}

func TestAnUpdateToLatestProjectsTheMajorAndNamesTheReleaseTheMachineRuns(t *testing.T) {
	catalog := latestCatalog()
	request := pinnedRequest(t, catalog)
	digest := strings.Repeat("1", 64)
	for version, notes := range map[string][]string{
		"9.8":  {"rhel-01: kernel " + releaseKernel, "rhel-01: runs RHEL 9.8"},
		"9.10": {"rhel-01: kernel " + releaseKernel, "rhel-01: runs RHEL 9.10"},
	} {
		got, err := New(nil).Project(catalog, releaseBlock(t, request, "rhel-01", digest), releaseEvidence(t, request, digest, OSEvidence{ID: "rhel", Kernel: releaseKernel, VersionID: OSToken(version)}), nil)
		if err != nil {
			t.Fatalf("%s: project = %v", version, diagnostics.Of(err))
		}
		requireRelease(t, got, "rhel-01", versionFragment("9"), notes...)
	}
	got, err := New(nil).Project(catalog, releaseBlock(t, request, "rhel-01", digest), releaseEvidence(t, request, digest, OSEvidence{ID: "rhel", Kernel: releaseKernel, VersionID: "9"}), nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	requireRelease(t, got, "rhel-01", api.MapValue(), "rhel-01: kernel "+releaseKernel, "rhel-01: /etc/os-release VERSION_ID 9 is not <major>.<minor>")
}
