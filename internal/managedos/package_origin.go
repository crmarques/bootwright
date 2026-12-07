package managedos

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
)

type Origin string

const (
	OriginDVD                  Origin = "the hosted DVD"
	OriginSatellite            Origin = "its managed Satellite"
	OriginCDN                  Origin = "the Red Hat CDN"
	OriginExternalRegistration Origin = "an external registration"
	OriginConfiguredRepository Origin = "a configured RHEL repository"
	OriginMixed                Origin = "multiple RHEL update sources"
	OriginNone                 Origin = "no proved RHEL package source"
)

// PackageOrigin derives package source from installation and updates, excluding a consumer's own repository IDs.
func PackageOrigin(host, profile api.Object, catalog api.Catalog, applicationRepositories []string) Origin {
	spec := profile.Spec()
	registration := spec.Get("subscription", "entitlementRef").Text()
	packages := spec.Get("installer", "anaconda", "packageSource")
	subscription := packages.Has("subscription")
	if api.MachineProvided(host) {
		// A provided host's repository ID proves neither content nor signer.
		configured := len(machine.ProvidedUpdateRepositories(host)) != 0
		pin := machine.ProvidedUpdatePackageTree(host)
		policy := machine.ProvidedUpdatePolicy(host)
		if own := machine.ProvidedSubscription(host); own != "" {
			origin := registrationOrigin(catalog, own)
			if pin != "" && origin != OriginNone {
				return OriginMixed
			}
			return withRepositories(origin, configured)
		}
		if configured {
			return OriginConfiguredRepository
		}
		if subscription && policy == "" {
			return registrationOrigin(catalog, registration)
		}
		if !packages.Has("hostedTree") || UpdatesToRelease(profile) || UpdatesToLatest(profile) {
			return OriginNone
		}
		switch policy {
		case "":
			return OriginDVD
		case UpdateWithinRelease, UpdateToRelease:
			if pin == profile.Name() && machine.ProvidedUpdateRelease(host) == spec.Get("os", "version").Text() {
				return OriginDVD
			}
		}
		return OriginNone
	}
	if !subscription && !packages.Has("hostedTree") {
		return OriginNone
	}
	origin := registrationOrigin(catalog, registration)
	if !UpdatesAtInstallation(profile) {
		if subscription {
			return origin
		}
		return OriginDVD
	}
	configured := slices.ContainsFunc(spec.Get("customizations", "repositories", "configure").Items(), func(repo api.Value) bool {
		return (!repo.Has("enabled") || repo.Get("enabled").Bool()) &&
			!slices.Contains(applicationRepositories, repo.Get("id").Text())
	})
	origin = withRepositories(origin, configured)
	if !subscription && origin == OriginNone && UpdatePolicy(profile) == UpdateWithinRelease {
		return OriginDVD
	}
	return origin
}

func withRepositories(registration Origin, configured bool) Origin {
	switch {
	case !configured:
		return registration
	case registration == OriginNone:
		return OriginConfiguredRepository
	default:
		return OriginMixed
	}
}

func registrationOrigin(catalog api.Catalog, reference string) Origin {
	entitlement, found := catalog.Find(api.Entitlement, reference)
	if !found || entitlement.Spec().Get("type").Text() != "redhatRhel" {
		return OriginNone
	}
	rhsm := entitlement.Spec().Get("rhsm")
	switch {
	case rhsm.Get("management").Text() == "external":
		return OriginExternalRegistration
	case rhsm.Has("satellite"):
		return OriginSatellite
	default:
		return OriginCDN
	}
}
