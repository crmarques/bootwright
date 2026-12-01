package managedos

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/substrate"
)

func Normalize(o api.Object, c api.Catalog) (api.Object, []api.Issue) {
	if o.Kind() == api.Entitlement && o.Spec().Get("type").Text() == "redhatRhel" {
		return NormalizeRHSM(o), nil
	}
	if o.Kind() == api.MachineImage {
		s := o.Spec()
		if s.Has("checksum") {
			digest := strings.TrimSpace(s.Get("checksum").Text())
			digest = strings.TrimPrefix(strings.ToLower(digest), "sha256:")
			s = s.With("checksum", api.StringValue(digest))
		}
		return o.WithSpec(s), nil
	}
	if o.Kind() != api.MachineInstallProfile {
		return o, nil
	}
	s := o.Spec()
	if strings.EqualFold(s.Get("os", "family").Text(), "rhel") {
		s = s.WithPath(api.StringValue("rhel"), "os", "family")
	}
	custom := s.Get("customizations")
	if loc := custom.Get("localization"); loc.Present() {
		loc = loc.Default("formats", loc.Get("language"))
		custom = custom.With("localization", loc)
	}
	repos := custom.Get("repositories", "configure").Items()
	for i, repo := range repos {
		repos[i] = repo.Default("displayName", repo.Get("id"))
	}
	if custom.Has("repositories", "configure") {
		custom = custom.WithPath(api.ListValue(repos...), "repositories", "configure")
	}
	if tpm := custom.Get("security", "diskEncryption", "unlock", "tpm2"); tpm.Has("pcrIds") {
		custom = custom.WithPath(tpm.Default("pcrBank", api.StringValue("sha256")), "security", "diskEncryption", "unlock", "tpm2")
	}
	if len(consumers(o, c)) != 0 {
		services := custom.Get("services")
		enabled := services.Get("enabled").Strings()
		if !slices.Contains(enabled, "sshd") {
			enabled = append(enabled, "sshd")
		}
		custom = custom.With("services", services.With("enabled", api.StringList(enabled...)))
	}
	if custom.Present() {
		s = s.With("customizations", custom)
	}
	s = s.With("updates", s.Get("updates").Default("policy", api.StringValue(UpdateWithinRelease)))
	s = s.With("proxy", infrastructureservices.NormalizeProxy(s.Get("proxy"), c))
	if s.Has("ntp") {
		s = s.With("ntp", infrastructureservices.NormalizeServerSelections(s.Get("ntp"), c, api.NTPServer))
	}
	return o.WithSpec(s), nil
}

func ValidateAuthored(o api.Object, c api.Catalog) []api.Issue {
	if o.Kind() == api.Entitlement && o.Spec().Get("type").Text() == "redhatRhel" {
		return ValidateRHSM(o, true)
	}
	if o.Kind() != api.MachineInstallProfile {
		return nil
	}
	issues := validateCloneCustomizations(o)
	return api.AppendIssues(issues, infrastructureservices.ValidateProxyChoice(o.Spec().Get("proxy"), "$.spec.proxy")...)
}

func Validate(o api.Object, c api.Catalog) []api.Issue {
	if o.Kind() == api.Machine {
		return validateProvidedSubscription(o, c)
	}
	if o.Kind() == api.Entitlement && o.Spec().Get("type").Text() == "redhatRhel" {
		return ValidateRHSM(o, false)
	}
	if o.Kind() == api.MachineImage {
		return validateImage(o)
	}
	if o.Kind() != api.MachineInstallProfile {
		return nil
	}
	s := o.Spec()
	custom := s.Get("customizations")
	issues := validateCloneCustomizations(o)
	issues = api.AppendIssues(issues, infrastructureservices.ValidateProxy(s.Get("proxy"), c, "$.spec.proxy", true)...)
	issues = api.AppendIssues(issues, infrastructureservices.ValidateServerSelections(s.Get("ntp"), c, api.NTPServer, "$.spec.ntp")...)
	if family := s.Get("os", "family"); family.Present() && !strings.EqualFold(family.Text(), "rhel") {
		issues = api.AppendIssues(issues, issue("$.spec.os.family", "machine installation supports the rhel OS family", "set spec.os.family to rhel"))
	}
	issues = api.AppendIssues(issues, validateCustomizationEntries(custom)...)
	issues = api.AppendIssues(issues, validateSubscription(s, c)...)
	issues = api.AppendIssues(issues, validateUpdates(o, c)...)
	issues = api.AppendIssues(issues, validateServiceChoices(custom, len(consumers(o, c)) != 0)...)
	issues = api.AppendIssues(issues, validateInstallerSources(o, c)...)
	issues = api.AppendIssues(issues, validateSubscriptionSource(o, c)...)
	issues = api.AppendIssues(issues, validateServedNames(o, c)...)
	return api.AppendIssues(issues, validateConsumers(o, c)...)
}

// kickstartGrammar is the grammar of one class of authored value the Kickstart
// carries, the message that states it and a value it admits.
type kickstartGrammar struct {
	rule             api.LexicalRule
	message, example string
}

var (
	localeGrammar = kickstartGrammar{api.LexicalKickstartToken,
		"a localization value is one Kickstart token: printable ASCII with no whitespace, quote, backslash, '#' or comma, not starting with '%'", "en_US.UTF-8"}
	packageGrammar = kickstartGrammar{api.LexicalPackageSpec,
		"a package entry is a package name, glob or @group: letters, digits and _.+*?@:~^/[]-, not starting with '%' or '-'", "chrony"}
	serviceGrammar = kickstartGrammar{api.LexicalSystemdUnit,
		"a service is a systemd unit name: letters, digits and :_.@-, starting with a letter or digit, at most 255 bytes", "chronyd"}
	repositoryGrammar = kickstartGrammar{"",
		"a repository ID is what dnf accepts in one: 1 to 239 ASCII letters, digits, '-', '_', '.' or ':', and neither '.' nor '..'", "extras"}
)

const subscriptionRepositoryRule = api.LexicalKickstartToken

var repositoryIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,239}$`)

// RepositoryID reports whether s is a repository ID dnf accepts: ASCII letters,
// digits and "-_.:" (dnf's _REPOID_CHARS and libdnf's Repo::verifyId). The ID
// also names /etc/yum.repos.d/bootwright-<id>.repo, whose base name is at most
// 255 bytes, so the ID is at most 239 bytes, and neither "." nor "..".
func RepositoryID(s string) bool {
	return repositoryIDPattern.MatchString(s) && s != "." && s != ".."
}

func validateCustomizationEntries(custom api.Value) []api.Issue {
	issues := validateKickstartValues(custom)
	for i, repo := range custom.Get("repositories", "configure").Items() {
		path := fmt.Sprintf("$.spec.customizations.repositories.configure[%d]", i)
		if !RepositoryID(repo.Get("id").Text()) {
			issues = api.AppendIssues(issues, grammarIssue(path+".id", repositoryGrammar))
		}
		entry := strings.TrimPrefix(path, "$.")
		gpg := !repo.Has("gpgCheck") || repo.Get("gpgCheck").Bool()
		if gpg && !repo.Has("gpgKeyURL") {
			issues = api.AppendIssues(issues, issue(path+".gpgKeyURL", "GPG checking requires a key URL", "set "+entry+".gpgKeyURL, or set "+entry+".gpgCheck to false"))
		}
		if key := repo.Get("gpgKeyURL"); key.Present() && (!validMediaURL(key.Text(), true) || strings.ContainsAny(key.Text(), "\"'\\#")) {
			issues = api.AppendIssues(issues, issue(path+".gpgKeyURL", "GPG key URL must use HTTP(S) or an absolute file URI, with no quote, backslash or '#'",
				"set "+entry+".gpgKeyURL to an https://, http:// or file:/// URL"))
		}
		if name := repo.Get("displayName"); name.Present() && (!utf8.ValidString(name.Text()) || strings.IndexFunc(name.Text(), lineBreak) >= 0) {
			issues = api.AppendIssues(issues, issue(path+".displayName", "a repository display name is one line of UTF-8 text with no control character",
				"correct "+entry+".displayName to one line of text"))
		}
	}
	return issues
}

// validateKickstartValues gives every localization, package and service value
// its grammar, so each reaches the Kickstart as one token.
func validateKickstartValues(custom api.Value) []api.Issue {
	var issues []api.Issue
	for _, field := range []string{"language", "formats", "keyboard", "timezone"} {
		if v := custom.Get("localization", field); v.Present() && !api.ValidLexical(localeGrammar.rule, v.Text()) {
			issues = api.AppendIssues(issues, grammarIssue("$.spec.customizations.localization."+field, localeGrammar))
		}
	}
	for _, group := range []struct {
		path    []string
		grammar kickstartGrammar
	}{
		{[]string{"localization", "additionalLocales"}, localeGrammar},
		{[]string{"packages", "install"}, packageGrammar},
		{[]string{"services", "enabled"}, serviceGrammar},
		{[]string{"services", "disabled"}, serviceGrammar},
	} {
		for i, v := range custom.Get(group.path...).Items() {
			if !api.ValidLexical(group.grammar.rule, v.Text()) {
				issues = api.AppendIssues(issues, grammarIssue(fmt.Sprintf("$.spec.customizations.%s[%d]", strings.Join(group.path, "."), i), group.grammar))
			}
		}
	}
	return issues
}

func grammarIssue(field string, grammar kickstartGrammar) api.Issue {
	return api.Issue{Code: "api.value", Field: field, Message: grammar.message,
		Remediation: "correct " + strings.TrimPrefix(field, "$.") + " to a value such as " + grammar.example}
}

func validateSubscription(s api.Value, c api.Catalog) []api.Issue {
	var issues []api.Issue
	subscription := s.Get("subscription")
	if ref := subscription.Get("entitlementRef"); ref.Present() {
		if entitlement, ok := c.Find(api.Entitlement, ref.Text()); ok && entitlement.Spec().Get("type").Text() != "redhatRhel" {
			issues = api.AppendIssues(issues, api.ReferenceIssue("$.spec.subscription.entitlementRef", "OS registration requires a redhatRhel Entitlement",
				"select an Entitlement of type redhatRhel in spec.subscription.entitlementRef"))
		}
	}
	subRepos := s.Get("customizations", "repositories", "subscription")
	if subRepos.Present() {
		enable, disable := subRepos.Get("enable").Strings(), subRepos.Get("disable").Strings()
		if len(enable)+len(disable) == 0 {
			issues = api.AppendIssues(issues, issue("$.spec.customizations.repositories.subscription", "subscription repositories require enable or disable entries",
				"add enable or disable entries, or remove spec.customizations.repositories.subscription"))
		}
		if !subscription.Present() {
			issues = api.AppendIssues(issues, issue("$.spec.customizations.repositories.subscription", "subscription repositories require a registration entitlement",
				"set spec.subscription, or remove spec.customizations.repositories.subscription"))
		}
		for _, id := range enable {
			if id == "*" || !subscriptionRepositoryID(id) {
				issues = api.AppendIssues(issues, issue("$.spec.customizations.repositories.subscription.enable", "enabled repository IDs are not the wildcard and are printable ASCII with no whitespace, quote, slash, backslash, '#' or comma, not starting with '%'",
					"correct that entry of spec.customizations.repositories.subscription.enable"))
			}
			if slices.Contains(disable, id) {
				issues = api.AppendIssues(issues, issue("$.spec.customizations.repositories.subscription", "enabled and disabled repository IDs must be disjoint",
					"remove the ID from spec.customizations.repositories.subscription.enable or from its disable list"))
			}
		}
		for _, id := range disable {
			if id != "*" && !subscriptionRepositoryID(id) {
				issues = api.AppendIssues(issues, issue("$.spec.customizations.repositories.subscription.disable", "disabled repository IDs must be identifiers or wildcard",
					"correct that entry of spec.customizations.repositories.subscription.disable"))
			}
		}
	}
	return issues
}

const (
	UpdateWithinRelease = "withinRelease"
	UpdateToRelease     = "toRelease"
	UpdateToLatest      = "toLatest"
	UpdateNone          = "none"
)

func UpdatesAtInstallation(profile api.Object) bool {
	return profile.Spec().Get("updates", "policy").Text() != UpdateNone
}

func UpdatePolicy(profile api.Object) string {
	if policy := profile.Spec().Get("updates", "policy").Text(); policy != "" {
		return policy
	}
	return UpdateWithinRelease
}

func UpdatesToRelease(profile api.Object) bool {
	return UpdatePolicy(profile) == UpdateToRelease
}

func UpdatesToLatest(profile api.Object) bool {
	return UpdatePolicy(profile) == UpdateToLatest
}

func MajorOnly(version string) bool {
	return version != "" && !strings.Contains(version, ".")
}

func UpdatePhrase(policy, article string) string {
	switch policy {
	case UpdateToRelease:
		return "to " + article + " release"
	case UpdateToLatest:
		return "to the newest release of " + article + " major"
	}
	return "within " + article + " release"
}

var sealedBootPCRs = []string{"4", "8", "9"}

func validateLatestPolicy(o api.Object) []api.Issue {
	profile := o.Identity()
	version := o.Spec().Get("os", "version").Text()
	var issues []api.Issue
	switch {
	case MajorOnly(version) && !UpdatesToLatest(o):
		issues = api.AppendIssues(issues, issue("$.spec.os.version",
			profile+" declares spec.os.version "+version+" with no minor, which only spec.updates.policy toLatest admits",
			"set spec.updates.policy to toLatest on "+profile+", or set spec.os.version on "+profile+" to the exact <major>.<minor> release such as "+version+".8"))
	case UpdatesToLatest(o) && version != "" && !MajorOnly(version):
		issues = api.AppendIssues(issues, issue("$.spec.updates.policy",
			profile+" updates "+UpdatePhrase(UpdateToLatest, "its")+" but declares spec.os.version "+version+" with a minor, which toLatest leaves to its update sources",
			"set spec.os.version on "+profile+" to the major alone such as "+strings.SplitN(version, ".", 2)[0]+", or set spec.updates.policy to toRelease on "+profile+" to update to exactly "+version))
	}
	if UpdatesToLatest(o) && o.Spec().Has("installer", "templateClone") {
		issues = api.AppendIssues(issues, issue("$.spec.updates.policy",
			profile+" clones a template, whose VERSION_ID is proved before any update, so it cannot update "+UpdatePhrase(UpdateToLatest, "its"),
			"set spec.updates.policy to withinRelease or none and spec.os.version to the template's exact <major>.<minor> release on "+profile+", or select spec.installer.anaconda"))
	}
	return issues
}

func validateUpdates(o api.Object, c api.Catalog) []api.Issue {
	issues := validateLatestPolicy(o)
	if !UpdatesAtInstallation(o) {
		return issues
	}
	s := o.Spec()
	profile := o.Identity()
	policy := UpdatePolicy(o)
	if !declaresUpdateSource(s, c) {
		issues = api.AppendIssues(issues, issue("$.spec.updates.policy",
			profile+" updates "+UpdatePhrase(policy, "its")+" but declares no update source: no managed subscription and no enabled configured repository",
			"set spec.updates.policy to none on "+profile+", or declare a managed spec.subscription or an enabled spec.customizations.repositories.configure entry"))
	}
	pcrs := s.Get("customizations", "security", "diskEncryption", "unlock", "tpm2", "pcrIds").Items()
	if slices.ContainsFunc(pcrs, func(pcr api.Value) bool { return slices.Contains(sealedBootPCRs, pcr.Text()) }) {
		issues = api.AppendIssues(issues, issue("$.spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds",
			profile+" seals its root disk to PCR 4, 8 or 9, which measure the boot loader, its commands and the kernel an update "+UpdatePhrase(policy, "the")+" replaces, so the disk would not unlock after the update's reboot",
			"remove 4, 8 and 9 from spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds on "+profile+", or set spec.updates.policy to none on "+profile))
	}
	return issues
}

// An Entitlement missing from the graph or of another type is refused by its own reference check.
func declaresUpdateSource(s api.Value, c api.Catalog) bool {
	for _, repo := range s.Get("customizations", "repositories", "configure").Items() {
		if !repo.Has("enabled") || repo.Get("enabled").Bool() {
			return true
		}
	}
	reference := s.Get("subscription", "entitlementRef")
	if !reference.Present() {
		return false
	}
	entitlement, found := c.Find(api.Entitlement, reference.Text())
	if !found || entitlement.Spec().Get("type").Text() != "redhatRhel" {
		return true
	}
	return entitlement.Spec().Get("rhsm", "management").Text() != "external"
}

// serviceOverlap refuses a service both enabled and disabled, which partial and
// complete validation both report.
func serviceOverlap() api.Issue {
	return issue("$.spec.customizations.services", "enabled and disabled services must be disjoint",
		"remove the service from spec.customizations.services.enabled or from spec.customizations.services.disabled")
}

func validateServiceChoices(custom api.Value, consumed bool) []api.Issue {
	var issues []api.Issue
	enabled, disabled := custom.Get("services", "enabled").Strings(), custom.Get("services", "disabled").Strings()
	for _, service := range enabled {
		switch {
		case slices.Contains(disabled, service) && service == "sshd" && consumed:
			issues = api.AppendIssues(issues, issue("$.spec.customizations.services", "a profile a Machine installs keeps sshd enabled",
				"remove sshd from spec.customizations.services.disabled"))
		case slices.Contains(disabled, service):
			issues = api.AppendIssues(issues, serviceOverlap())
		}
	}
	if custom.Get("security", "firewall", "enabled").Bool() && (!slices.Contains(custom.Get("packages", "install").Strings(), "firewalld") || !slices.Contains(enabled, "firewalld")) {
		issues = api.AppendIssues(issues, issue("$.spec.customizations.security.firewall.enabled", "enabled firewall requires the firewalld package and enabled service",
			"add firewalld to spec.customizations.packages.install and spec.customizations.services.enabled, or disable spec.customizations.security.firewall"))
	}
	if tpm := custom.Get("security", "diskEncryption", "unlock", "tpm2"); tpm.Has("pcrBank") && !tpm.Has("pcrIds") {
		issues = api.AppendIssues(issues, issue("$.spec.customizations.security.diskEncryption.unlock.tpm2.pcrBank", "PCR bank requires selected PCR IDs",
			"set spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds, or remove its pcrBank"))
	}
	return issues
}

func validateInstallerSources(o api.Object, c api.Catalog) []api.Issue {
	var issues []api.Issue
	anaconda := o.Spec().Get("installer", "anaconda")
	for _, selection := range []struct {
		value api.Value
		path  string
	}{{anaconda.Get("redfishVirtualMedia", "artifactServerEndpoint"), "$.spec.installer.anaconda.redfishVirtualMedia.artifactServerEndpoint"}, {anaconda.Get("packageSource", "hostedTree", "artifactServerEndpoint"), "$.spec.installer.anaconda.packageSource.hostedTree.artifactServerEndpoint"}} {
		issues = api.AppendIssues(issues, infrastructureservices.ValidateArtifactEndpoint(selection.value, c, selection.path, false)...)
		if server, ok := infrastructureservices.ArtifactEndpoint(selection.value, c); ok && server.Spec().Get("management").Text() == "managed" {
			for _, machine := range consumers(o, c) {
				if bootwrightInstalled(machine) && server.Spec().Get("machineRef").Text() == machine.Name() {
					issues = api.AppendIssues(issues, issue(selection.path+".serverRef",
						"an installation cannot publish through an artifact server placed on the Machine it installs, because that server cannot serve until the installation completes",
						"place "+server.Identity()+" on the controller Machine, or select a server placed there"))
					break
				}
			}
		}
	}
	if hosted := anaconda.Get("packageSource", "hostedTree"); hosted.Present() {
		if !storeMediaReference(hosted.Get("fromMedia").Text()) {
			issues = api.AppendIssues(issues, storeMediaIssue("spec.installer.anaconda.packageSource.hostedTree.fromMedia",
				"hosted package content is local-media:<filename.iso> naming a DVD image of the host media store", o))
		}
		if image, ok := c.Find(api.MachineImage, anaconda.Get("imageRef").Text()); ok && image.Spec().Get("bootMedia").Equal(hosted.Get("fromMedia")) {
			issues = api.AppendIssues(issues, issue("$.spec.installer.anaconda.packageSource.hostedTree.fromMedia", "hosted content media must differ from the boot image",
				"select the DVD image in spec.installer.anaconda.packageSource.hostedTree.fromMedia on "+o.Identity()+" and the boot image in spec.bootMedia on "+image.Identity()))
		}
	}
	return issues
}

func validateSubscriptionSource(o api.Object, c api.Catalog) []api.Issue {
	if !o.Spec().Has("installer", "anaconda", "packageSource", "subscription") {
		return nil
	}
	const path = "$.spec.installer.anaconda.packageSource.subscription"
	profile := o.Identity()
	other := ", or select another package source on " + profile
	reference := o.Spec().Get("subscription", "entitlementRef")
	if !reference.Present() {
		return []api.Issue{issue(path, profile+" installs from its subscription but declares no registration",
			"set spec.subscription.entitlementRef on "+profile+" to a managed redhatRhel Entitlement that declares spec.rhsm.satellite"+other)}
	}
	entitlement, found := c.Find(api.Entitlement, reference.Text())
	if !found || entitlement.Spec().Get("type").Text() != "redhatRhel" {
		return nil
	}
	rhsm := entitlement.Spec().Get("rhsm")
	if rhsm.Get("management").Text() == "external" || !rhsm.Has("satellite") {
		return []api.Issue{issue(path, profile+" installs from its subscription, which is the content of a Satellite this executable registers with, and "+entitlement.Identity()+" declares none",
			"declare spec.rhsm.satellite with managed registration on "+entitlement.Identity()+other)}
	}
	if rhsm.Has("satellite", "contentView") || rhsm.Has("satellite", "lifecycleEnvironment") {
		return []api.Issue{issue(path, "the installer registers with the activation key alone, whose own content view it installs from, and "+entitlement.Identity()+" selects a content view explicitly",
			"remove spec.rhsm.satellite.contentView and spec.rhsm.satellite.lifecycleEnvironment from "+entitlement.Identity()+" and give its activation key that view"+other)}
	}
	if strings.ContainsAny(rhsm.Get("satellite", "contentBaseURL").Text(), "\"'\\#") {
		return []api.Issue{issue(path, "the installer's registration command carries the content root of "+entitlement.Identity()+" as one token, and it holds a quote, a backslash or '#'",
			"set spec.rhsm.satellite.contentBaseURL on "+entitlement.Identity()+" to a URL without those characters"+other)}
	}
	return nil
}

func validateProvidedSubscription(o api.Object, c api.Catalog) []api.Issue {
	reference := o.Spec().Get("os", "provided", "subscription", "entitlementRef")
	if !reference.Present() {
		return nil
	}
	const path = "$.spec.os.provided.subscription.entitlementRef"
	entitlement, found := c.Find(api.Entitlement, reference.Text())
	if !found {
		return nil
	}
	rhsm := entitlement.Spec().Get("rhsm")
	if entitlement.Spec().Get("type").Text() != "redhatRhel" || rhsm.Get("management").Text() == "external" || !rhsm.Has("satellite", "trustBundleRef") {
		return []api.Issue{issue(path, o.Identity()+" converges its registration onto the Satellite of "+entitlement.Identity()+", which must be a managed redhatRhel Entitlement declaring spec.rhsm.satellite with its trustBundleRef",
			"name a managed redhatRhel Entitlement that declares spec.rhsm.satellite with its trustBundleRef in spec.os.provided.subscription.entitlementRef on "+o.Identity()+", or remove spec.os.provided.subscription")}
	}
	return nil
}

// validateServedNames refuses a profile whose package tree would be published
// in the directory a same-named Machine's installer image is published in:
// both are os/<name>/ on their server, and the Machine's inverse removes that
// directory whole, tree included.
func validateServedNames(o api.Object, c api.Catalog) []api.Issue {
	server, ok := infrastructureservices.ArtifactEndpoint(o.Spec().Get("installer", "anaconda", "packageSource", "hostedTree", "artifactServerEndpoint"), c)
	if !ok || !slices.ContainsFunc(consumers(o, c), bootwrightInstalled) {
		return nil
	}
	machine, ok := c.Find(api.Machine, o.Name())
	if !ok || !bootwrightInstalled(machine) {
		return nil
	}
	profile := o
	if selected := api.MachineInstallProfileRef(machine); selected != o.Name() {
		if profile, ok = c.Find(api.MachineInstallProfile, selected); !ok {
			return nil
		}
	}
	imageServer, ok := infrastructureservices.ArtifactEndpoint(profile.Spec().Get("installer", "anaconda", "redfishVirtualMedia", "artifactServerEndpoint"), c)
	if !ok || imageServer.Name() != server.Name() {
		return nil
	}
	return []api.Issue{issue("$.spec.installer.anaconda.packageSource.hostedTree.artifactServerEndpoint.serverRef",
		"the package tree of this profile and the installer image of "+machine.Identity()+" would both be published beneath os/"+o.Name()+"/ on "+server.Identity()+", and removing that Machine's installation would remove the tree with it",
		"rename "+machine.Identity()+" or "+o.Identity()+", or publish the tree through another artifact server")}
}

func validateConsumers(o api.Object, c api.Catalog) []api.Issue {
	var issues []api.Issue
	s := o.Spec()
	anaconda := s.Get("installer", "anaconda")
	custom := s.Get("customizations")
	if anaconda.Present() && !anaconda.Has("redfishVirtualMedia", "artifactServerEndpoint") && slices.ContainsFunc(consumers(o, c), bootwrightInstalled) {
		issues = api.AppendIssues(issues, issue("$.spec.installer.anaconda.redfishVirtualMedia.artifactServerEndpoint",
			"a Bootwright-installed Machine boots its installer through Redfish virtual media, so the profile it selects names the artifact server endpoint its installer image is published through",
			"set spec.installer.anaconda.redfishVirtualMedia.artifactServerEndpoint on "+o.Identity()))
	}
	for _, machine := range consumers(o, c) {
		provider, ok := c.Find(api.InfraProvider, api.MachineProviderRef(machine))
		if !ok {
			continue
		}
		variant := substrate.Variant(provider)
		profileName := substrate.MachineProfileRef(machine)
		profile, profileOK := provider.Spec().Get(string(variant), "machineProfiles").Named("name", profileName)
		if s.Has("installer", "templateClone") {
			sourceField := substrate.TemplateSourceField(variant)
			if sourceField == "" {
				issues = api.AppendIssues(issues, issue("$.spec.installer.templateClone", machine.Identity()+" uses a provider with no template source",
					"select a provider profile with a template source, or select spec.installer.anaconda on "+o.Identity()))
			} else if profileOK && !profile.Has(sourceField) {
				issues = api.AppendIssues(issues, issue("$.spec.installer.templateClone", machine.Identity()+" selects machine profile "+profileName+" of "+provider.Identity()+" without "+sourceField,
					"set "+sourceField+" on machine profile "+profileName+" of "+provider.Identity()))
			}
		}
		if custom.Has("security", "diskEncryption") && variant != substrate.ArmBaremetal && profileOK && !profile.Has("tpm") {
			issues = api.AppendIssues(issues, issue("$.spec.customizations.security.diskEncryption", "virtual disk encryption requires TPM support in every consuming provider profile",
				"declare tpm on machine profile "+profileName+" of "+provider.Identity()+", or remove spec.customizations.security.diskEncryption"))
		}
	}
	return issues
}

// NormalizeRHSM supplies declared registration defaults for either Red Hat entitlement.
func NormalizeRHSM(o api.Object) api.Object {
	if o.Kind() != api.Entitlement || !slices.Contains([]string{"redhatRhel", "redhatCeph"}, o.Spec().Get("type").Text()) || !o.Spec().Has("rhsm") {
		return o
	}
	s := o.Spec()
	rhsm := s.Get("rhsm").Default("management", api.StringValue("managed"))
	if rhsm.Get("management").Text() == "managed" {
		satellite := rhsm.Get("satellite")
		if satellite.Present() && satellite.Has("hostname") && !satellite.Has("contentBaseURL") {
			host := satellite.Get("hostname").Text()
			if addr, err := netip.ParseAddr(host); err == nil && addr.Is6() {
				host = "[" + host + "]"
			}
			satellite = satellite.With("contentBaseURL", api.StringValue("https://"+host+"/pulp/content"))
			rhsm = rhsm.With("satellite", satellite)
		}
	}
	return o.WithSpec(s.With("rhsm", rhsm))
}

// ValidateRHSM checks declared RHSM intent without resolving or reading Secret material.
func ValidateRHSM(o api.Object, authored bool) []api.Issue {
	if o.Kind() != api.Entitlement || !slices.Contains([]string{"redhatRhel", "redhatCeph"}, o.Spec().Get("type").Text()) {
		return nil
	}
	rhsm := o.Spec().Get("rhsm")
	if !rhsm.Present() {
		return []api.Issue{issue("$.spec.rhsm", "Red Hat entitlements require RHSM intent", "set spec.rhsm on "+o.Identity())}
	}
	issues := []api.Issue{}
	management := rhsm.Get("management").Text()
	if management == "" {
		management = "managed"
	}
	if management == "external" {
		for _, key := range []string{"organizationRef", "activationKeyRef", "satellite"} {
			if rhsm.Has(key) {
				issues = api.AppendIssues(issues, externalRHSMField(key))
			}
		}
	} else if management == "managed" {
		for _, key := range []string{"organizationRef", "activationKeyRef"} {
			if !rhsm.Has(key) {
				issues = api.AppendIssues(issues, issue("$.spec.rhsm."+key, "managed RHSM requires organization and activation-key references",
					"set spec.rhsm.organizationRef and spec.rhsm.activationKeyRef"))
			}
		}
		if !authored && rhsm.Has("satellite") {
			issues = api.AppendIssues(issues, validateSatelliteSelection(o, rhsm.Get("satellite"))...)
		}
		if !authored && o.Spec().Get("type").Text() == "redhatRhel" && rhsm.Has("satellite") {
			issues = api.AppendIssues(issues, validateSatellite(o, rhsm.Get("satellite"))...)
		}
	}
	return issues
}

func validateSatellite(o api.Object, satellite api.Value) []api.Issue {
	var issues []api.Issue
	if !satellite.Has("trustBundleRef") {
		issues = api.AppendIssues(issues, issue("$.spec.rhsm.satellite.trustBundleRef",
			"a registration with a Satellite or Capsule verifies its certificate against a declared CA bundle, and "+o.Identity()+" names none",
			"set spec.rhsm.satellite.trustBundleRef on "+o.Identity()+" to the caBundle Secret holding the CA that signs the certificate of "+
				satellite.Get("hostname").Text()+", such as the Satellite's katello-server-ca.crt"))
	}
	if raw := satellite.Get("contentBaseURL").Text(); raw != "" && !satelliteContentRoot(raw) {
		issues = api.AppendIssues(issues, issue("$.spec.rhsm.satellite.contentBaseURL",
			"the content root of a Satellite is an https URL of at most 2048 printable ASCII characters with a host and no query, fragment or user information",
			"set spec.rhsm.satellite.contentBaseURL on "+o.Identity()+" to an https URL such as https://"+satellite.Get("hostname").Text()+
				"/pulp/content, or remove it to take that default"))
	}
	return issues
}

func satelliteContentRoot(raw string) bool {
	if len(raw) > maxSatelliteContentRoot || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && len(parsed.Host) <= 255 && parsed.Hostname() != "" &&
		parsed.User == nil && parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == "" &&
		!strings.ContainsAny(raw, "#?") && !strings.ContainsAny(parsed.Host, "@\\")
}

const maxSatelliteContentRoot = 2048

// externalRHSMField refuses registration detail on an externally managed
// registration, which partial and complete validation both report.
func externalRHSMField(key string) api.Issue {
	return issue("$.spec.rhsm."+key, "external RHSM permits only management", "remove spec.rhsm."+key)
}

// validateImage admits only an image of the host media store, because that is
// the only boot media the installation reads.
func validateImage(o api.Object) []api.Issue {
	if raw := o.Spec().Get("bootMedia").Text(); raw != "" && !storeMediaReference(raw) {
		return []api.Issue{storeMediaIssue("spec.bootMedia", "boot media is local-media:<filename.iso> naming an image of the host media store", o)}
	}
	return nil
}

// storeMediaReference holds for local-media:<name> naming a valid entry of the
// host media store, the one media source the installation reads.
func storeMediaReference(raw string) bool {
	name, local := strings.CutPrefix(raw, "local-media:")
	return local && ValidMediaName(name)
}

func storeMediaIssue(field, message string, owner api.Object) api.Issue {
	return api.Issue{Code: "api.value", Field: "$." + field, Message: message,
		Remediation: "import the image with bootwright catalog media add --name <filename.iso> and set " + field + " to local-media:<filename.iso> on " + owner.Identity()}
}

func validateCloneCustomizations(o api.Object) []api.Issue {
	if !o.Spec().Has("installer", "templateClone") {
		return nil
	}
	custom := o.Spec().Get("customizations")
	issues := []api.Issue{}
	for _, path := range [][]string{{"localization"}, {"packages"}, {"security", "selinux"}, {"security", "firewall"}, {"security", "fips"}, {"security", "diskEncryption"}} {
		if custom.Get(path...).Present() {
			field := "spec.customizations." + strings.Join(path, ".")
			issues = api.AppendIssues(issues, issue("$."+field, "template clone forbids Anaconda-only customization", "remove "+field))
		}
	}
	return issues
}

func validMediaURL(raw string, file bool) bool {
	if hasSpace(raw) {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if u.Scheme == "file" {
		return file && u.Host == "" && strings.HasPrefix(raw, "file:///") && len(u.Path) > 1 && u.RawQuery == ""
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// bootwrightInstalled holds for a Machine whose operating system this
// installation lays down rather than one the operator provides.
func bootwrightInstalled(machine api.Object) bool {
	return api.MachineInstalled(machine) || api.MachineClusterInstalled(machine)
}

func consumers(o api.Object, c api.Catalog) []api.Object {
	out := []api.Object{}
	for _, machine := range c.OfKind(api.Machine) {
		if api.MachineInstallProfileRef(machine) == o.Name() {
			out = append(out, machine)
		}
	}
	return out
}
func subscriptionRepositoryID(s string) bool {
	return api.ValidLexical(subscriptionRepositoryRule, s) && !strings.Contains(s, "/")
}

// lineBreak is any rune that ends or has no meaning in a line of the .repo file
// the installation writes: every control character and the Unicode line and
// paragraph separators.
func lineBreak(r rune) bool  { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }
func hasSpace(s string) bool { return strings.IndexFunc(s, unicode.IsSpace) >= 0 }

// issue states one refusal with the exact change that clears it, naming the
// field or object to change.
func issue(field, message, remediation string) api.Issue {
	return api.Issue{Code: "api.invariant", Field: field, Message: message, Remediation: remediation}
}

var satelliteLabel = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

func validateSatelliteSelection(o api.Object, satellite api.Value) []api.Issue {
	var issues []api.Issue
	for _, key := range []string{"contentView", "lifecycleEnvironment"} {
		if satellite.Has(key) && !satelliteLabel.MatchString(satellite.Get(key).Text()) {
			issues = api.AppendIssues(issues, issue("$.spec.rhsm.satellite."+key,
				"a Satellite content selection uses labels of 1 to 255 ASCII letters, digits, underscores or hyphens",
				"set spec.rhsm.satellite."+key+" on "+o.Identity()+" to the Satellite label, rather than its display name"))
		}
		other := "contentView"
		if key == other {
			other = "lifecycleEnvironment"
		}
		if satellite.Has(key) && !satellite.Has(other) {
			issues = api.AppendIssues(issues, issue("$.spec.rhsm.satellite."+other,
				"an explicit Satellite content view requires its lifecycle environment, and vice versa",
				"set both spec.rhsm.satellite.contentView and spec.rhsm.satellite.lifecycleEnvironment on "+o.Identity()+", or omit both to use the activation key's selection"))
		}
	}
	return issues
}
