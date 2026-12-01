package managedos

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func updating(fields ...any) api.Object {
	o := anaconda()
	spec := o.Spec().Without("updates")
	for index := 0; index+1 < len(fields); index += 2 {
		spec = spec.With(fields[index].(string), fields[index+1].(api.Value))
	}
	return o.WithSpec(spec)
}

func updateIssues(o api.Object, c api.Catalog) []api.Issue {
	var found []api.Issue
	for _, reported := range Validate(o, c) {
		if reported.Field == "$.spec.updates.policy" || reported.Field == "$.spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds" {
			found = append(found, reported)
		}
	}
	return found
}

func TestAnOmittedUpdatePolicyNormalizesToWithinRelease(t *testing.T) {
	effective, _ := Normalize(updating(), api.Catalog{})
	if got := effective.Spec().Get("updates", "policy").Text(); got != UpdateWithinRelease || !UpdatesAtInstallation(effective) {
		t.Fatalf("an omitted policy normalizes to %q", got)
	}
	kept, _ := Normalize(updating("updates", m("policy", "none")), api.Catalog{})
	if got := kept.Spec().Get("updates", "policy").Text(); got != UpdateNone || UpdatesAtInstallation(kept) {
		t.Fatalf("a none policy normalizes to %q", got)
	}
}

func TestUpdatingWithinTheReleaseNeedsAnUpdateSource(t *testing.T) {
	managed := obj(api.Entitlement, "rhel", m("type", "redhatRhel", "rhsm", m("management", "managed", "organizationRef", "org", "activationKeyRef", "key")))
	implicit := obj(api.Entitlement, "rhel", m("type", "redhatRhel", "rhsm", m("organizationRef", "org", "activationKeyRef", "key")))
	external := obj(api.Entitlement, "rhel", m("type", "redhatRhel", "rhsm", m("management", "external")))
	subscription := m("entitlementRef", "rhel")
	repository := func(enabled ...bool) api.Value {
		entry := m("id", "mirror", "baseURL", "https://mirror.example.test/rhel/$releasever/", "gpgCheck", false)
		if len(enabled) != 0 {
			entry = entry.With("enabled", api.BoolValue(enabled[0]))
		}
		return m("repositories", m("configure", list(entry)))
	}
	refused := api.Issue{Code: "api.invariant", Field: "$.spec.updates.policy",
		Message:     "MachineInstallProfile/install updates within its release but declares no update source: no managed subscription and no enabled configured repository",
		Remediation: "set spec.updates.policy to none on MachineInstallProfile/install, or declare a managed spec.subscription or an enabled spec.customizations.repositories.configure entry"}
	for name, test := range map[string]struct {
		profile api.Object
		catalog api.Catalog
		refused bool
	}{
		"no source":                         {updating(), api.Catalog{}, true},
		"an explicit withinRelease":         {updating("updates", m("policy", "withinRelease")), api.Catalog{}, true},
		"an external entitlement alone":     {updating("subscription", subscription), api.NewCatalog([]api.Object{external}), true},
		"a disabled repository alone":       {updating("customizations", repository(false)), api.Catalog{}, true},
		"a managed entitlement":             {updating("subscription", subscription), api.NewCatalog([]api.Object{managed}), false},
		"an entitlement managed by default": {updating("subscription", subscription), api.NewCatalog([]api.Object{implicit}), false},
		"an enabled repository":             {updating("customizations", repository(true)), api.Catalog{}, false},
		"a repository enabled by default":   {updating("customizations", repository()), api.Catalog{}, false},
		"an external entitlement and a repository": {updating("subscription", subscription, "customizations", repository()),
			api.NewCatalog([]api.Object{external}), false},
		"an entitlement the graph lacks": {updating("subscription", subscription), api.Catalog{}, false},
		"policy none":                    {updating("updates", m("policy", "none")), api.Catalog{}, false},
	} {
		issues := updateIssues(test.profile, test.catalog)
		if test.refused && (len(issues) != 1 || issues[0] != refused) {
			t.Errorf("%s: refusals = %#v, want %#v", name, issues, refused)
		}
		if !test.refused && len(issues) != 0 {
			t.Errorf("%s: refused %#v", name, issues)
		}
	}
}

func TestUpdatingWithinTheReleaseRefusesASealedBootMeasurement(t *testing.T) {
	sealed := func(pcrs ...string) api.Value {
		values := make([]api.Value, len(pcrs))
		for index, pcr := range pcrs {
			values[index] = api.IntegerValue(pcr)
		}
		return m("repositories", m("configure", list(m("id", "mirror", "baseURL", "https://mirror.example.test/rhel/", "gpgCheck", false))),
			"security", m("diskEncryption", m("unlock", m("tpm2", m("pcrIds", list(values...))), "recoveryPassphraseRef", "recovery")))
	}
	refused := api.Issue{Code: "api.invariant", Field: "$.spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds",
		Message: "MachineInstallProfile/install seals its root disk to PCR 4, 8 or 9, which measure the boot loader, its commands and the kernel " +
			"an update within the release replaces, so the disk would not unlock after the update's reboot",
		Remediation: "remove 4, 8 and 9 from spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds on MachineInstallProfile/install, " +
			"or set spec.updates.policy to none on MachineInstallProfile/install"}
	for _, pcrs := range [][]string{{"4"}, {"7", "8"}, {"9"}, {"0", "4", "7", "8", "9"}} {
		if issues := updateIssues(updating("customizations", sealed(pcrs...)), api.Catalog{}); len(issues) != 1 || issues[0] != refused {
			t.Errorf("PCRs %v: refusals = %#v", pcrs, issues)
		}
		if issues := updateIssues(updating("customizations", sealed(pcrs...), "updates", m("policy", "none")), api.Catalog{}); len(issues) != 0 {
			t.Errorf("PCRs %v with policy none refused %#v", pcrs, issues)
		}
	}
	for _, pcrs := range [][]string{{"7"}, {"0", "1", "7"}, {"14", "23"}} {
		if issues := updateIssues(updating("customizations", sealed(pcrs...)), api.Catalog{}); len(issues) != 0 {
			t.Errorf("PCRs %v refused %#v", pcrs, issues)
		}
	}
}

func TestUpdatingToTheReleaseNeedsAnUpdateSourceAndRefusesASealedBootMeasurement(t *testing.T) {
	toRelease := m("policy", "toRelease")
	refused := api.Issue{Code: "api.invariant", Field: "$.spec.updates.policy",
		Message:     "MachineInstallProfile/install updates to its release but declares no update source: no managed subscription and no enabled configured repository",
		Remediation: "set spec.updates.policy to none on MachineInstallProfile/install, or declare a managed spec.subscription or an enabled spec.customizations.repositories.configure entry"}
	if issues := updateIssues(updating("updates", toRelease), api.Catalog{}); len(issues) != 1 || issues[0] != refused {
		t.Fatalf("toRelease with no source: refusals = %#v", issues)
	}
	mirror := m("id", "mirror", "baseURL", "https://mirror.example.test/rhel/", "gpgCheck", false)
	if issues := updateIssues(updating("updates", toRelease, "customizations", m("repositories", m("configure", list(mirror)))), api.Catalog{}); len(issues) != 0 {
		t.Fatalf("toRelease with a repository refused %#v", issues)
	}
	sealed := m("repositories", m("configure", list(mirror)),
		"security", m("diskEncryption", m("unlock", m("tpm2", m("pcrIds", list(api.IntegerValue("8")))), "recoveryPassphraseRef", "recovery")))
	issues := updateIssues(updating("updates", toRelease, "customizations", sealed), api.Catalog{})
	if len(issues) != 1 || issues[0].Message != "MachineInstallProfile/install seals its root disk to PCR 4, 8 or 9, which measure the boot loader, its commands and the kernel "+
		"an update to the release replaces, so the disk would not unlock after the update's reboot" {
		t.Fatalf("toRelease sealed to PCR 8: refusals = %#v", issues)
	}
	effective, _ := Normalize(updating("updates", toRelease), api.Catalog{})
	if !UpdatesAtInstallation(effective) || !UpdatesToRelease(effective) || UpdatePolicy(effective) != UpdateToRelease {
		t.Fatalf("toRelease normalizes to %q", UpdatePolicy(effective))
	}
}

func TestUpdatingToTheNewestReleaseNeedsAMajorOnlyVersionAnUpdateSourceAndNoSealedBootMeasurement(t *testing.T) {
	toLatest := m("policy", "toLatest")
	mirror := m("id", "mirror", "baseURL", "https://mirror.example.test/rhel/", "gpgCheck", false)
	repositories := m("repositories", m("configure", list(mirror)))
	latest := func(fields ...any) api.Object {
		o := updating(fields...)
		return o.WithSpec(o.Spec().WithPath(api.StringValue("9"), "os", "version"))
	}
	refused := api.Issue{Code: "api.invariant", Field: "$.spec.updates.policy",
		Message:     "MachineInstallProfile/install updates to the newest release of its major but declares no update source: no managed subscription and no enabled configured repository",
		Remediation: "set spec.updates.policy to none on MachineInstallProfile/install, or declare a managed spec.subscription or an enabled spec.customizations.repositories.configure entry"}
	if issues := updateIssues(latest("updates", toLatest), api.Catalog{}); len(issues) != 1 || issues[0] != refused {
		t.Fatalf("toLatest with no source: refusals = %#v", issues)
	}
	if issues := updateIssues(latest("updates", toLatest, "customizations", repositories), api.Catalog{}); len(issues) != 0 {
		t.Fatalf("toLatest with a repository refused %#v", issues)
	}
	sealed := m("repositories", m("configure", list(mirror)),
		"security", m("diskEncryption", m("unlock", m("tpm2", m("pcrIds", list(api.IntegerValue("4")))), "recoveryPassphraseRef", "recovery")))
	issues := updateIssues(latest("updates", toLatest, "customizations", sealed), api.Catalog{})
	if len(issues) != 1 || issues[0].Message != "MachineInstallProfile/install seals its root disk to PCR 4, 8 or 9, which measure the boot loader, its commands and the kernel "+
		"an update to the newest release of the major replaces, so the disk would not unlock after the update's reboot" {
		t.Fatalf("toLatest sealed to PCR 4: refusals = %#v", issues)
	}
	effective, _ := Normalize(latest("updates", toLatest), api.Catalog{})
	if !UpdatesAtInstallation(effective) || !UpdatesToLatest(effective) || UpdatePolicy(effective) != UpdateToLatest || UpdatesToRelease(effective) {
		t.Fatalf("toLatest normalizes to %q", UpdatePolicy(effective))
	}
}

func TestAMajorOnlyVersionAndTheToLatestPolicyAdmitOnlyEachOther(t *testing.T) {
	mirror := m("id", "mirror", "baseURL", "https://mirror.example.test/rhel/", "gpgCheck", false)
	repositories := m("repositories", m("configure", list(mirror)))
	versioned := func(version string, policy string) api.Object {
		o := updating("updates", m("policy", policy), "customizations", repositories)
		return o.WithSpec(o.Spec().WithPath(api.StringValue(version), "os", "version"))
	}
	fields := func(o api.Object) []api.Issue {
		var found []api.Issue
		for _, reported := range Validate(o, api.Catalog{}) {
			if reported.Field == "$.spec.os.version" || reported.Field == "$.spec.updates.policy" {
				found = append(found, reported)
			}
		}
		return found
	}
	for _, policy := range []string{"withinRelease", "toRelease", "none"} {
		issues := fields(versioned("9", policy))
		want := api.Issue{Code: "api.invariant", Field: "$.spec.os.version",
			Message:     "MachineInstallProfile/install declares spec.os.version 9 with no minor, which only spec.updates.policy toLatest admits",
			Remediation: "set spec.updates.policy to toLatest on MachineInstallProfile/install, or set spec.os.version on MachineInstallProfile/install to the exact <major>.<minor> release such as 9.8"}
		if len(issues) != 1 || issues[0] != want {
			t.Errorf("%s with a major-only version: refusals = %#v", policy, issues)
		}
	}
	issues := fields(versioned("9.8", "toLatest"))
	want := api.Issue{Code: "api.invariant", Field: "$.spec.updates.policy",
		Message:     "MachineInstallProfile/install updates to the newest release of its major but declares spec.os.version 9.8 with a minor, which toLatest leaves to its update sources",
		Remediation: "set spec.os.version on MachineInstallProfile/install to the major alone such as 9, or set spec.updates.policy to toRelease on MachineInstallProfile/install to update to exactly 9.8"}
	if len(issues) != 1 || issues[0] != want {
		t.Errorf("toLatest with a minor: refusals = %#v", issues)
	}
	if issues := fields(versioned("9", "toLatest")); len(issues) != 0 {
		t.Errorf("toLatest with a major-only version refused %#v", issues)
	}
	if issues := fields(versioned("9.8", "toRelease")); len(issues) != 0 {
		t.Errorf("toRelease with an exact release refused %#v", issues)
	}
}

func TestUpdatingToTheNewestReleaseRefusesAClonedTemplate(t *testing.T) {
	clone := obj(api.MachineInstallProfile, "clone", m("os", m("family", "rhel", "version", "9", "architecture", "x86_64"),
		"installer", m("templateClone", m("seed", m("cloudInit", m("growRootFilesystem", true)))),
		"customizations", m("services", m("enabled", api.StringList("sshd")), "repositories", m("configure", list(m("id", "mirror", "baseURL", "https://mirror.example.test/rhel/", "gpgCheck", false)))),
		"updates", m("policy", "toLatest")))
	issues := updateIssues(clone, api.Catalog{})
	want := api.Issue{Code: "api.invariant", Field: "$.spec.updates.policy",
		Message:     "MachineInstallProfile/clone clones a template, whose VERSION_ID is proved before any update, so it cannot update to the newest release of its major",
		Remediation: "set spec.updates.policy to withinRelease or none and spec.os.version to the template's exact <major>.<minor> release on MachineInstallProfile/clone, or select spec.installer.anaconda"}
	if len(issues) != 1 || issues[0] != want {
		t.Fatalf("a cloned template updating to the newest release: refusals = %#v", issues)
	}
}
