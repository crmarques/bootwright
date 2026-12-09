package listing

import (
	"net/url"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/machine"
)

const (
	HostedRegistrationHost = "https://subscription.rhsm.redhat.com"
	HostedContentHost      = "https://cdn.redhat.com"
)

func machineRepositoryAcquisitions(catalog api.Catalog, declared acquisition.Declared) []acquisition.Fact {
	installed := map[string][]string{}
	for _, machine := range catalog.Machines() {
		if profile := machine.InstallProfileRef; profile != "" {
			installed[profile] = append(installed[profile], machine.Object.Name())
		}
	}
	var rows []acquisition.Fact
	for _, host := range catalog.OfKind(api.Machine) {
		if api.MachineProvided(host) && machine.ManagesFirewall(catalog, host.Name()) {
			for _, pkg := range machine.FirewallPackages() {
				rows = append(rows, acquisition.Fact{Kind: "host package", Artifact: pkg, Origin: "the provided host's dnf repositories", Class: acquisition.ClassHostRepositories,
					Route: acquisition.RouteHostRepositories, Verification: acquisition.VerifyPackageSigner, Machines: []string{host.Name()}, Consumer: host.Identity()})
			}
		}
	}
	for _, profile := range catalog.OfKind(api.MachineInstallProfile) {
		machines := installed[profile.Name()]
		if len(machines) == 0 {
			continue
		}
		spec := profile.Spec()
		version := spec.Get("os", "version").Text()
		if entitlement, found := catalog.Find(api.Entitlement, spec.Get("subscription", "entitlementRef").Text()); found {
			rows = append(rows, registrationAcquisitions(entitlement, version, machines, profile.Identity(), declared)...)
		}
		for _, repository := range spec.Get("customizations", "repositories", "configure").Items() {
			if enabled := repository.Get("enabled"); enabled.Present() && !enabled.Bool() {
				continue
			}
			id, source := repository.Get("id").Text(), repository.Get("baseURL").Text()
			verification := acquisition.VerifyTLS
			if repository.Get("gpgCheck").Bool() {
				verification = acquisition.VerifyPackageSigner
			}
			rows = append(rows, acquisition.Fact{Kind: "machine repository", Artifact: id, Version: version, Origin: source, Class: acquisition.ClassifyLocation(source, declared),
				Route: acquisition.RouteHostRepositories, Verification: verification, Machines: machines, Consumer: profile.Identity()})
			if key := repository.Get("gpgKeyURL").Text(); key != "" && repository.Get("gpgCheck").Bool() && remoteLocation(key) {
				rows = append(rows, acquisition.Fact{Kind: "machine repository key", Artifact: id, Origin: redactedLocation(key), Class: acquisition.ClassifyLocation(key, declared),
					Route: acquisition.RouteDirect, Verification: acquisition.VerifyTLS, Machines: machines, Consumer: profile.Identity()})
			}
		}
	}
	return rows
}

func registrationAcquisitions(entitlement api.Object, version string, machines []string, consumer string, declared acquisition.Declared) []acquisition.Fact {
	rhsm := entitlement.Spec().Get("rhsm")
	if entitlement.Spec().Get("type").Text() != "redhatRhel" || rhsm.Get("management").Text() != "managed" {
		return nil
	}
	registration, content := HostedRegistrationHost, HostedContentHost
	if satellite := rhsm.Get("satellite"); satellite.Present() {
		registration, content = "https://"+satellite.Get("hostname").Text(), satellite.Get("contentBaseURL").Text()
	}
	return []acquisition.Fact{
		{Kind: "machine registration", Artifact: "subscription registration", Origin: registration, Class: acquisition.ClassifyLocation(registration, declared),
			Route: acquisition.RouteDirect, Verification: acquisition.VerifyTLS, Machines: machines, Consumer: consumer},
		{Kind: "machine repositories", Artifact: "subscription repositories", Version: version, Origin: content, Class: acquisition.ClassifyLocation(content, declared),
			Route: acquisition.RouteHostRepositories, Verification: acquisition.VerifyPackageSigner, Machines: machines, Consumer: consumer},
	}
}

func redactedLocation(location string) string {
	parsed, err := url.Parse(location)
	if err != nil {
		return ""
	}
	parsed.User, parsed.RawQuery, parsed.Fragment = nil, "", ""
	return parsed.String()
}

func remoteLocation(location string) bool {
	parsed, err := url.Parse(location)
	return err == nil && parsed.Host != "" && parsed.Scheme != "file"
}
