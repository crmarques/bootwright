package listing

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/addons"
	addonpackages "github.com/crmarques/bootwright/internal/addons/packages"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

func ListedOrigins(catalog api.Catalog) acquisition.Declared {
	return acquisition.NewDeclared(append(infrastructureservices.DeclaredOrigins(catalog).Hosts(), imageReferenceHosts(catalog)...)...)
}

func imageReferenceHosts(catalog api.Catalog) []string {
	var references []string
	for _, kind := range api.Kinds() {
		for _, object := range catalog.OfKind(kind) {
			references = append(references, object.Spec().Get("image", "local").Text(), object.Spec().Get("image", "public").Text())
		}
	}
	for _, cluster := range catalog.OfKind(api.OpenShiftCluster) {
		references = append(references, cluster.Spec().Get("distribution", "release", "image").Text())
	}
	for _, cluster := range catalog.OfKind(api.CephCluster) {
		references = append(references, cluster.Spec().Get("image", "base").Text())
		for _, image := range cluster.Spec().Get("images").Fields() {
			references = append(references, image.Value.Get("base").Text())
		}
	}
	selected, _ := addons.Instances(catalog, addonpackages.Builtin())
	for _, member := range selected {
		references = append(references, member.Instance.Config.Get("subscription", "catalogSource", "image").Text())
	}
	var hosts []string
	for _, reference := range references {
		if host := acquisition.LocationHost(reference); reference != "" && host != "" {
			hosts = append(hosts, host)
		}
	}
	return hosts
}
