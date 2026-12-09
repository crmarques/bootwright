package installation

import (
	"context"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func declaring(profile api.Object, policy, version string) api.Object {
	updated := withPolicy(profile, policy)
	return updated.WithSpec(updated.Spec().WithPath(api.StringValue(version), "os", "version"))
}

func withoutPackageSource(profile api.Object) api.Object {
	return profile.WithSpec(profile.Spec().WithPath(profile.Spec().Get("installer", "anaconda").Without("packageSource"), "installer", "anaconda"))
}

func recordsOf(version string) map[string]MediaRecord {
	records := labRecords()
	for name, record := range records {
		record.Release = rhelRelease(version)
		records[name] = record
	}
	return records
}

func treePlan(catalog api.Catalog, records map[string]MediaRecord) error {
	input := planInput(reconciliation.Apply)
	input.State = compilation.NewState(catalog, catalog, nil)
	_, err := NewTree(nil).WithMedia(&fixtureMedia{records: records}).Plan(context.Background(), input)
	return err
}

func TestAnUpdateToReleaseAdmitsAnEarlierMinorOfItsMajorInEveryImageRole(t *testing.T) {
	hosted := labCatalog(declaring(registeringProfile(), "toRelease", "9.9"), rhelEntitlement())
	cdrom := labCatalog(withoutPackageSource(declaring(registeringProfile(), "toRelease", "9.9")), rhelEntitlement(), checksummedImage(bootDigest))
	subscription := subscriptionSourceCatalog(declaring(subscriptionSourceProfile(), "toRelease", "9.9"))
	for _, version := range []string{"9.8", "9.0", "9.9"} {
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

func TestAnUpdateToReleaseStillRefusesALaterMinorOrAnotherMajor(t *testing.T) {
	const profile = "MachineInstallProfile/rhel-9-8"
	catalog := labCatalog(withoutPackageSource(declaring(registeringProfile(), "toRelease", "9.9")), rhelEntitlement())
	request, _ := onlyRequest(t, catalog)
	for _, found := range []string{"9.10", "10.0", "8.10"} {
		reported := onlyDiagnostic(t, RefusedReleases(catalog, request, recordsOf(found)))
		if reported.Code != "install.media-unusable" || reported.Message != bootImageName+" holds release "+found+" and "+profile+" declares spec.os.version 9.9" ||
			reported.Remediation != "set spec.os.version on "+profile+" to "+found+", or import the 9.9 image" {
			t.Fatalf("%s: refusal = %+v", found, reported)
		}
	}
	for _, policy := range []string{"withinRelease", "none"} {
		strict := labCatalog(withoutPackageSource(declaring(registeringProfile(), policy, "9.9")), rhelEntitlement())
		request, _ := onlyRequest(t, strict)
		reported := onlyDiagnostic(t, RefusedReleases(strict, request, recordsOf("9.8")))
		if reported.Message != bootImageName+" holds release 9.8 and "+profile+" declares spec.os.version 9.9" ||
			reported.Remediation != "set spec.os.version on "+profile+" to 9.8, or import the 9.9 image, or, with an update source serving 9.9, "+
				"set spec.updates.policy to toRelease on "+profile+" to update from 9.8 to 9.9 during installation" {
			t.Fatalf("%s: refusal = %+v", policy, reported)
		}
	}
}

func TestAHostedDVDThatPinsAProvidedMinorHoldsExactlyItsReleaseUnderToRelease(t *testing.T) {
	const profile = "MachineInstallProfile/rhel-9-8"
	updates := api.MapValue(text("policy", "toRelease"), text("release", "9.9"),
		field("pin", api.MapValue(field("packageTree", api.MapValue(text("profileRef", "rhel-9-8"))))))
	provided := api.NewObject(api.Machine, "rhel-01", api.Value{}, api.MapValue(field("os", api.MapValue(field("provided", api.MapValue(field("updates", updates)))))))
	catalog := labCatalog(provided, declaring(registeringProfile(), "toRelease", "9.9"), rhelEntitlement())
	reported := onlyDiagnostic(t, treePlan(catalog, recordsOf("9.8")))
	if reported.Code != "install.media-unusable" ||
		reported.Message != dvdImageName+" holds release 9.8 and "+profile+" declares spec.os.version 9.9, and a hosted DVD that pins a provided Machine's RHEL minor holds exactly that release under any spec.updates.policy" ||
		reported.Remediation != "import the 9.9 DVD with bootwright catalog media add and select it in spec.installer.anaconda.packageSource.hostedTree.fromMedia on "+profile {
		t.Fatalf("an earlier DVD serving a pin = %+v", reported)
	}
	if err := treePlan(catalog, recordsOf("9.9")); err != nil {
		t.Fatalf("the pin's own DVD refused: %v", diagnostics.Of(err))
	}
}

func TestAnUpdateToReleaseFreezesItsPolicyAndWritesTheDeclaredReleaseVariable(t *testing.T) {
	updating := plannedRequest(t, &fixtureMedia{records: recordsOf("9.8")}, labCatalog(declaring(registeringProfile(), "toRelease", "9.9"), rhelEntitlement()))
	if updating.Update == nil || updating.Update.Policy != "toRelease" || updating.ExpectedRelease != "9.9" {
		t.Fatalf("update = %+v", updating.Update)
	}
	canonical, err := updating.Canonical()
	if err != nil || !strings.Contains(string(canonical), `"update":{"policy":"toRelease"}`) || !strings.Contains(string(canonical), `"expectedRelease":"9.9"`) {
		t.Fatalf("the canonical request = %s (%v)", canonical, err)
	}
	if !strings.Contains(updating.Kickstart, "printf '%s\\n' '9.9' > "+ReleaseVariablePath) {
		t.Fatalf("the %%post does not write the declared release:\n%s", updating.Kickstart)
	}
	if !strings.Contains(stepText(updating), "update packages to the declared release") {
		t.Fatalf("the update step does not name an update to the release: %q", stepText(updating))
	}
	decoded, err := DecodeRequest(canonical)
	if err != nil || *decoded.Update != *updating.Update {
		t.Fatalf("the frozen toRelease request does not decode: %+v (%v)", decoded.Update, diagnostics.Of(err))
	}
}

func stepText(request Request) string {
	var steps []string
	for _, group := range groups(reconciliation.Apply, request) {
		steps = append(steps, group.Description)
	}
	return strings.Join(steps, "\n")
}

func TestAnUpdateToReleaseStillOnItsEarlierMinorIsAPositivePartialAndCompletesOnlyAtTheRelease(t *testing.T) {
	request := plannedRequest(t, &fixtureMedia{records: recordsOf("9.8")}, labCatalog(declaring(registeringProfile(), "toRelease", "9.9"), rhelEntitlement()))
	marker, _ := MarkerFor(request, fixtureDigest)
	earlier := func(evidence *Evidence) {
		unfinished(evidence)
		evidence.OS.VersionID = "9.8"
	}
	kernel := "5.14.0-611.5.1.el9_7.x86_64"
	for _, update := range []UpdateEvidence{{State: updateAbsent}, {Kernel: KernelVersion(kernel), Pin: pinRelease, Release: "9.9", State: updatePending},
		{Kernel: KernelVersion(kernel), Packages: 412, Pin: pinRelease, Release: "9.9", State: updateUpgraded, Transaction: 7}} {
		evidence := updateEvidence(t, request, string(marker), update, earlier)
		if effect, err := installationEffect(reconciliation.Apply, evidence, request, fixtureDigest, string(marker)); effect != reconciliation.EffectPartial {
			t.Fatalf("%+v: effect = %s (%v)", update, effect, diagnostics.Of(err))
		}
		for _, change := range []func(*Evidence){nil, func(evidence *Evidence) { evidence.OS.VersionID = "9.8" }} {
			err := ValidatePresence(updateEvidence(t, request, string(marker), update, change), request, fixtureDigest, string(marker))
			if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Message != "the installed machine has not completed its update to release 9.9" {
				t.Fatalf("%+v: refusal = %#v", update, reported)
			}
		}
	}
	if err := ValidatePresence(updateEvidence(t, request, string(marker), completedUpdate(request), nil), request, fixtureDigest, string(marker)); err != nil {
		t.Fatalf("a complete update to the release refused: %v", diagnostics.Of(err))
	}
}

func TestApplyNamesAnUnofferedReleaseAndWordsAnUpdateToTheRelease(t *testing.T) {
	catalog := labCatalog(declaring(registeringProfile(), "toRelease", "9.9"), rhelEntitlement())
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
	for _, test := range []struct{ reason, detail, message, remediation string }{
		{"update-release-unoffered", "9.8", "the update sources of " + machine + " offer no redhat-release 9.9 to update from 9.8",
			"make the update sources of " + profile + " serve release 9.9, or import 9.9 media and set spec.updates.policy to withinRelease, then run bootwright destroy --context lab and apply again"},
		{"update-release-unoffered", "9 8", "the update sources of " + machine + " offer no redhat-release 9.9 to update from unknown",
			"make the update sources of " + profile + " serve release 9.9, or import 9.9 media and set spec.updates.policy to withinRelease, then run bootwright destroy --context lab and apply again"},
		{"update-unavailable", "metadata", "a repository did not answer while " + machine + " updated to release 9.9: metadata",
			"restore the route from " + machine + " to its update sources, then run bootwright apply --context lab again"},
		{"update-failed", "resolution", "the package transaction of " + machine + " failed while it updated to release 9.9: resolution",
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
	if code := diagnostics.Of(refusals["update-release-unoffered"])[0].Code; code != "install.update-refused" {
		t.Fatalf("update-release-unoffered stops as %s", code)
	}
}
