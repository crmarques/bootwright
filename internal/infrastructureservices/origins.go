package infrastructureservices

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
)

type DeclaredOrigin struct{ Host, Object string }

func DeclaredOrigins(c api.Catalog) acquisition.Declared {
	var hosts []string
	for _, origin := range DeclaredOriginObjects(c) {
		hosts = append(hosts, origin.Host)
	}
	return acquisition.NewDeclared(hosts...)
}

func DeclaredOriginObjects(c api.Catalog) []DeclaredOrigin {
	var origins []DeclaredOrigin
	add := func(object api.Object, location string) {
		if host := acquisition.LocationHost(location); location != "" && host != "" {
			origin := DeclaredOrigin{Host: host, Object: object.Identity()}
			if !slices.Contains(origins, origin) {
				origins = append(origins, origin)
			}
		}
	}
	for _, registry := range c.OfKind(api.Registry) {
		add(registry, registry.Spec().Get("url").Text())
	}
	if mirror, declared := ImageMirrorOf(c); declared {
		add(mirror.Registry, mirror.Location)
	}
	if mirror, declared := ArtifactMirrorOf(c); declared {
		for _, environment := range c.OfKind(api.Environment) {
			add(environment, mirror.URL)
		}
	}
	for _, entitlement := range c.OfKind(api.Entitlement) {
		spec := entitlement.Spec()
		add(entitlement, spec.Get("registry", "url").Text())
		add(entitlement, spec.Get("rhsm", "satellite", "hostname").Text())
		add(entitlement, spec.Get("rhsm", "satellite", "contentBaseURL").Text())
	}
	for _, profile := range c.OfKind(api.MachineInstallProfile) {
		for _, repository := range profile.Spec().Get("customizations", "repositories", "configure").Items() {
			add(profile, repository.Get("baseURL").Text())
			add(profile, repository.Get("gpgKeyURL").Text())
		}
	}
	for _, cluster := range c.OfKind(api.CephCluster) {
		add(cluster, cluster.Spec().Get("packageRepository").Text())
	}
	for _, cluster := range c.OfKind(api.OpenShiftCluster) {
		for _, source := range cluster.Spec().Get("install", "registries", "imageDigestSources").Items() {
			for _, mirror := range source.Get("mirrors").Items() {
				add(cluster, mirror.Text())
			}
		}
	}
	return origins
}
