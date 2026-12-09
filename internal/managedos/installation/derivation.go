package installation

import (
	"net/url"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/substrate"
)

// guestAgent is installed on a Machine whose identity channel reads through it,
// because that channel is how completion is proved. A machine proved another
// way does not need it and does not get it.
const guestAgent = "qemu-guest-agent"

// InstallationFor derives the complete unattended installation from effective
// state alone. It resolves every service the guest uses while installing, and
// records each managed one as a requirement so those blocks complete first.
func InstallationFor(catalog api.Catalog, machine, profile api.Object, request Request, needs *Requirements) (Installation, error) {
	template, err := substrate.NetworkTemplate(catalog, machine)
	if err != nil {
		return Installation{}, err
	}
	address, prefix, iface, err := installAddress(catalog, machine)
	if err != nil {
		return Installation{}, err
	}
	if reason, remediation := installInterfaceRefusal(catalog, machine, template, iface, hostOfRequest(request.Target)); reason != "" {
		return Installation{}, installUnsupported.Fail(reason, remediation)
	}
	hostname, err := machineHostname(machine)
	if err != nil {
		return Installation{}, err
	}
	nameservers, err := resolverAddresses(catalog, machine, needs)
	if err != nil {
		return Installation{}, err
	}
	timeSources, err := timeAddresses(catalog, machine, profile, needs)
	if err != nil {
		return Installation{}, err
	}
	customizations := profile.Spec().Get("customizations")
	source, err := packageSource(request)
	if err != nil {
		return Installation{}, err
	}
	language := orDefault(customizations.Get("localization", "language").Text(), "en_US.UTF-8")
	formats := customizations.Get("localization", "formats").Text()
	langpacks, err := formatsLangpack(language, formats)
	if err != nil {
		return Installation{}, err
	}
	if reason, remediation := refusedProxy(catalog, machine, profile); reason != "" {
		return Installation{}, installUnsupported.Fail(reason, remediation)
	}
	repositories := repositoriesFor(customizations)
	_, gateway := installGatewayRoute(template, iface)
	route := proxyRouteFor(catalog, machine, profile)
	for index := range repositories {
		repositories[index].Proxy = route.proxyFor(repositories[index].BaseURL, request)
	}
	installation := Installation{
		Address:          address,
		AdditionalLocale: customizations.Get("localization", "additionalLocales").Strings(),
		DisabledServices: SortedUnique(customizations.Get("services", "disabled").Strings()),
		EnabledServices:  SortedUnique(append(customizations.Get("services", "enabled").Strings(), "sshd")),
		ExcludeDocs:      customizations.Get("packages", "excludeDocs").Bool(),
		Firewall:         firewallChoice(customizations),
		Formats:          formats,
		Gateway:          gateway,
		Hostname:         hostname,
		HomePartition:    profile.Spec().Get("installer", "anaconda", "partitioning", "home").Text(),
		Interface:        iface,
		Keyboard:         orDefault(customizations.Get("localization", "keyboard").Text(), "us"),
		Language:         language,
		HostKeyPath:      HostKeyPath,
		MarkerPath:       MarkerPath,
		Nameservers:      nameservers,
		NTPServers:       timeSources,
		Packages:         SortedUnique(append(append(customizations.Get("packages", "install").Strings(), identityPackages(request.Target)...), append(langpacks, networkPackages()...)...)),
		PackageSource:    source,
		PackageTLS:       request.Tree != nil && strings.HasPrefix(request.Tree.URL, "https://"),
		Prefix:           prefix,
		Repositories:     repositories,
		RootDevice:       substrate.RootDevicePath(catalog, machine),
		SELinux:          selinuxMode(catalog, machine, customizations),
		Timezone:         orDefault(customizations.Get("localization", "timezone").Text(), "UTC"),
		User:             installUser,
		WeakDeps:         weakDepsChoice(customizations),
	}
	installation.Channel, installation.Physical = request.Target.Channel, request.Target.Physical
	topology := readInstallTopology(template, iface)
	installation.InterfaceType, installation.VLANBase, installation.VLANID = topology.Type, topology.VLANBase, topology.VLANID
	installation.BondPorts, installation.BondOptions = topology.Ports, topology.Options
	installation.HostKeyType, installation.Subscription = request.Target.HostKeyType, kickstartSubscriptionFor(request, profile)
	if request.Update != nil && !satelliteRegistration(request) {
		installation.Release = request.ExpectedRelease
	}
	if installation.DiskEncryption = kickstartEncryptionFor(profile); installation.DiskEncryption != nil {
		installation.Packages = SortedUnique(append(installation.Packages, encryptionPackages...))
	}
	if request.Registration != nil {
		installation.Packages = SortedUnique(append(installation.Packages, registrationPackages...))
	}
	if request.Target.Hardware != nil {
		for _, declared := range request.Target.Hardware.Interfaces {
			installation.ExpectedMACs = append(installation.ExpectedMACs, declared.MACAddress)
		}
		installation.ExpectedMACs = SortedUnique(installation.ExpectedMACs)
		installation.RootDevice = request.Target.Hardware.RootDevice
		installation.RootSerial, installation.RootWWN = request.Target.Hardware.SerialNumber, request.Target.Hardware.WWN
		installation.RootSizeBytes = request.Target.Hardware.SizeBytes
		installation.RootVolume = request.Target.Hardware.RootVolumeRef != nil
		installation.ClearTargets = request.Target.Hardware.ClearOnInstall
	}
	return installation, nil
}

// InventoryNetworkFor derives the existing RAM worker's single static
// address and link topology without requiring an installed OS or OS profile.
func InventoryNetworkFor(catalog api.Catalog, machine api.Object, target substrate.Target, needs *Requirements) (Installation, error) {
	template, err := substrate.NetworkTemplate(catalog, machine)
	if err != nil {
		return Installation{}, err
	}
	address, prefix, iface, err := installAddress(catalog, machine)
	if err != nil {
		return Installation{}, err
	}
	if reason, remediation := installInterfaceRefusal(catalog, machine, template, iface, hostOfTarget(target, true)); reason != "" {
		return Installation{}, installUnsupported.Fail(reason, remediation)
	}
	resolvers, err := resolverAddresses(catalog, machine, needs)
	if err != nil {
		return Installation{}, err
	}
	topology := readInstallTopology(template, iface)
	_, gateway := installGatewayRoute(template, iface)
	return Installation{Address: address, Prefix: prefix, Interface: iface, Gateway: gateway, Nameservers: resolvers,
		InterfaceType: topology.Type, VLANBase: topology.VLANBase, VLANID: topology.VLANID, BondPorts: topology.Ports, BondOptions: topology.Options}, nil
}

// identityPackages are what the machine needs installed for its own identity
// channel to answer afterwards.
func identityPackages(target Target) []string {
	if target.Channel == substrate.ChannelGuestAgent {
		return []string{guestAgent}
	}
	return nil
}

func networkPackages() []string {
	return []string{"nmstate"}
}

// packageSource is what Anaconda installs from: the boot media itself, the tree
// this block publishes, or the registration command its %pre writes.
func packageSource(request Request) (string, error) {
	if request.subscriptionSourced() {
		return subscriptionSource, nil
	}
	if request.Tree == nil {
		return "cdrom", nil
	}
	if request.Tree.URL == "" {
		return "", installRequestInvalid.Fail("the hosted package tree has no published URL", "")
	}
	if strings.HasPrefix(request.Tree.URL, "https://") {
		if request.Tree.CertificateRef == "" {
			return "", installInputInvalid.Fail("the HTTPS package tree has no bound serving certificate", "select a managed HTTPS artifact endpoint with a serving certificate")
		}
		return "url --url=" + request.Tree.URL + " --sslcacert=" + packageTrustPath, nil
	}
	return "url --url=" + request.Tree.URL, nil
}

// installAddress reads the one static assignment the installer applies, from
// the Machine's own selected install address and the prefix of its Network.
func installAddress(catalog api.Catalog, machine api.Object) (string, int, string, error) {
	network := machine.Spec().Get("network")
	reference := network.Get("installAddressRef").Text()
	entry, found := network.Get("addresses").Named("name", reference)
	if !found {
		return "", 0, "", refusal("api.reference", "the Machine's install address does not resolve", "set spec.network.installAddressRef on "+machine.Identity())
	}
	iface := entry.Get("interface").Text()
	if iface == "" {
		return "", 0, "", refusal("api.value", "the Machine's install address names no interface", "set the interface of that address on "+machine.Identity())
	}
	prefix, ok := machineref.AssignedPrefix(machine, catalog, entry)
	if !ok {
		return "", 0, "", refusal("api.reference", "the Machine's install address lies in no declared Network", "declare the Network that holds the install address of "+machine.Identity())
	}
	return prefix.Addr().String(), prefix.Bits(), iface, nil
}

func machineHostname(machine api.Object) (string, error) {
	entry, found := machine.Spec().Get("network", "addresses").Named("name", "fqdn")
	if !found || entry.Get("address").Text() == "" {
		return "", refusal("api.required", "the Machine declares no fully qualified name", "declare an fqdn address on "+machine.Identity())
	}
	return entry.Get("address").Text(), nil
}

// resolverAddresses derives the name servers the guest resolves through while
// installing, from the network configuration's own selections: a managed
// server's endpoint address, or an external server's declared one.
func resolverAddresses(catalog api.Catalog, machine api.Object, needs *Requirements) ([]string, error) {
	spec, err := substrate.NetworkSpec(catalog, machine)
	if err != nil {
		return nil, err
	}
	var addresses []string
	for _, selection := range spec.Get("dns").Items() {
		address, name, err := infrastructureservices.ServiceEndpoint(catalog, api.DNSServer, selection, machine.Identity())
		if err != nil {
			return nil, err
		}
		if name != "" {
			needs.DNSServers = append(needs.DNSServers, name)
		}
		if !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	return addresses, nil
}

// timeAddresses derives the time sources the guest uses, from the Machine's own
// override when it has one and the profile's selections otherwise.
func timeAddresses(catalog api.Catalog, machine, profile api.Object, needs *Requirements) ([]string, error) {
	selections := profile.Spec().Get("ntp")
	if override := machine.Spec().Get("os", "install", "ntp"); override.Present() {
		selections = override
	}
	var addresses []string
	for _, selection := range selections.Items() {
		address, name, err := infrastructureservices.ServiceEndpoint(catalog, api.NTPServer, selection, machine.Identity())
		if err != nil {
			return nil, err
		}
		if name != "" {
			needs.NTPServers = append(needs.NTPServers, name)
		}
		if !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	return addresses, nil
}

// formatsLangpack is the glibc langpack the formats locale needs beyond the
// language's own: none when formats is the language, a C or POSIX locale or a
// locale of the language's own code.
func formatsLangpack(language, formats string) ([]string, error) {
	if formats == "" || formats == language {
		return nil, nil
	}
	code := localeCode(formats)
	if code == "c" || code == "posix" || code == localeCode(language) {
		return nil, nil
	}
	if len(code) < 2 || len(code) > 3 || strings.IndexFunc(code, func(r rune) bool { return r < 'a' || r > 'z' }) >= 0 {
		return nil, refusal("api.value", "the formats locale names no language a glibc langpack provides",
			"correct spec.customizations.localization.formats of the install profile")
	}
	return []string{"glibc-langpack-" + code}, nil
}

// localeCode is a locale's language code: everything before its territory,
// codeset or modifier, lowercased.
func localeCode(locale string) string {
	if index := strings.IndexAny(locale, "_.@"); index >= 0 {
		locale = locale[:index]
	}
	return strings.ToLower(locale)
}

func repositoriesFor(customizations api.Value) []Repository {
	var repositories []Repository
	for _, entry := range customizations.Get("repositories", "configure").Items() {
		enabled, gpgCheck := true, true
		if value := entry.Get("enabled"); value.Type() == api.Boolean {
			enabled = value.Bool()
		}
		if value := entry.Get("gpgCheck"); value.Type() == api.Boolean {
			gpgCheck = value.Bool()
		}
		id := entry.Get("id").Text()
		repositories = append(repositories, Repository{
			BaseURL: entry.Get("baseURL").Text(), Enabled: enabled, GPGCheck: gpgCheck,
			GPGKeyURL: entry.Get("gpgKeyURL").Text(), ID: id, Name: orDefault(entry.Get("displayName").Text(), id),
		})
	}
	slices.SortFunc(repositories, func(x, y Repository) int { return strings.Compare(x.ID, y.ID) })
	return repositories
}

// firewallChoice and weakDepsChoice keep an absent declaration distinct from a
// declared false, because the operating system's own default is not the same
// answer as an explicit one.
func firewallChoice(customizations api.Value) string {
	value := customizations.Get("security", "firewall", "enabled")
	if value.Type() != api.Boolean {
		return ""
	}
	if value.Bool() {
		return "enabled"
	}
	return "disabled"
}

func weakDepsChoice(customizations api.Value) string {
	value := customizations.Get("packages", "installWeakDeps")
	if value.Type() != api.Boolean || value.Bool() {
		return ""
	}
	return "--exclude-weakdeps"
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// effectiveProxy is the proxy choice a Machine's installed system uses: its own
// spec.proxy, or the profile's when it declares none, which is what admission
// normalizes it to.
func effectiveProxy(machine, profile api.Object) api.Value {
	if choice := machine.Spec().Get("proxy"); choice.Present() {
		return choice
	}
	return profile.Spec().Get("proxy")
}

// refusedProxy says why the installed system's repositories cannot be given
// the proxy its Machine selects, or nothing when they can. A .repo file
// carries a proxy URL and nothing else, so a Proxy that needs a credential or
// a private trust anchor, or that declares no URL, is refused while a
// repository would use it; with no repository it carries nothing.
func refusedProxy(catalog api.Catalog, machine, profile api.Object) (reason, remediation string) {
	if len(profile.Spec().Get("customizations", "repositories", "configure").Items()) == 0 {
		return "", ""
	}
	choice := effectiveProxy(machine, profile)
	proxy, found := catalog.Find(api.Proxy, choice.Get("proxyRef").Text())
	if choice.Has("direct") || !found {
		return "", ""
	}
	remediation = "select direct: {} or an external Proxy without spec.connection.auth and spec.connection.trustBundleRef in spec.proxy of " +
		machine.Identity() + " or of " + profile.Identity()
	connection := proxy.Spec().Get("connection")
	if connection.Has("auth", "proxyAuthRef") || connection.Has("trustBundleRef") {
		return "the installed system's repositories would reach " + proxy.Identity() +
			" through a credential or private trust anchor, which an installation cannot carry", remediation
	}
	if connection.Get("httpProxy").Text() == "" && connection.Get("httpsProxy").Text() == "" {
		return "the installed system's repositories would be reached through " + proxy.Identity() +
				", which declares no proxy URL, as a managed Proxy never does, so it cannot serve an installed system's repositories",
			"select direct: {} or an external Proxy that declares spec.connection.httpProxy or spec.connection.httpsProxy, without spec.connection.auth and spec.connection.trustBundleRef, in spec.proxy of " +
				machine.Identity() + " or of " + profile.Identity()
	}
	return "", ""
}

// proxyRoute is the credential-free proxy the installed system's repositories
// are reached through, and the entries that bypass it.
type proxyRoute struct {
	httpProxy, httpsProxy string
	noProxy               []string
}

// proxyRouteFor reads the Machine's effective proxy choice: direct access, an
// absent choice or an unresolved Proxy route nothing.
func proxyRouteFor(catalog api.Catalog, machine, profile api.Object) proxyRoute {
	choice := effectiveProxy(machine, profile)
	proxy, found := catalog.Find(api.Proxy, choice.Get("proxyRef").Text())
	if choice.Has("direct") || !found {
		return proxyRoute{}
	}
	connection := proxy.Spec().Get("connection")
	return proxyRoute{
		httpProxy:  connection.Get("httpProxy").Text(),
		httpsProxy: connection.Get("httpsProxy").Text(),
		noProxy:    choice.Get("noProxy").Strings(),
	}
}

// proxyFor is the proxy one repository's base URL is fetched through. The
// installation's own artifact endpoints are exempt, as is every host a
// noProxy entry matches; otherwise the scheme's proxy is used, or the other
// one when the Proxy declares only that.
func (r proxyRoute) proxyFor(baseURL string, request Request) string {
	if r.httpProxy == "" && r.httpsProxy == "" {
		return ""
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	for _, artifact := range artifactURLs(request) {
		if endpoint, err := url.Parse(artifact); err == nil && strings.ToLower(endpoint.Hostname()) == host {
			return ""
		}
	}
	for _, entry := range r.noProxy {
		if rule, ok := infrastructureservices.ParseProxyBypass(entry); ok && rule.Matches(parsed) {
			return ""
		}
	}
	if parsed.Scheme == "https" {
		return orDefault(r.httpsProxy, r.httpProxy)
	}
	return orDefault(r.httpProxy, r.httpsProxy)
}

func artifactURLs(request Request) []string {
	urls := []string{request.installerImage().URL}
	if request.Tree != nil {
		urls = append(urls, request.Tree.URL)
	}
	return urls
}

func selinuxMode(catalog api.Catalog, machine api.Object, customizations api.Value) string {
	if mode := customizations.Get("security", "selinux", "mode").Text(); mode != "" || machineref.SELinuxManagement(machine, catalog) != machineref.SELinuxManaged {
		return mode
	}
	return "enforcing"
}
