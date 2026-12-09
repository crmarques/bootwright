package infrastructureservices

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestDeclaredOriginsPreserveTheObjectThatAdmitsEachSource(t *testing.T) {
	registry := obj(api.Registry, "mirror", m("url", "mirror.example.test:5000"))
	environment := obj(api.Environment, "example", m("mirror", m("registry", m("registryRef", "mirror"),
		"artifacts", m("url", "https://artifacts.example.test/tools"))))
	entitlement := obj(api.Entitlement, "example", m("registry", m("url", "mirror.example.test:5000"),
		"rhsm", m("satellite", m("hostname", "registration.example.test", "contentBaseURL", "https://packages.example.test/repos/"))))
	profile := obj(api.MachineInstallProfile, "example", m("customizations", m("repositories", m("configure", list(
		m("baseURL", "https://packages.example.test/base", "gpgKeyURL", "https://packages.example.test/key"),
		m("baseURL", "file:///unpublished"))))))
	ceph := obj(api.CephCluster, "example", m("packageRepository", "https://storage.example.test/repo/"))
	openShift := obj(api.OpenShiftCluster, "example", m("install", m("registries", m("imageDigestSources", list(
		m("mirrors", list(api.StringValue("mirror.example.test:5000/release"), api.StringValue("cluster.example.test/release"))))))))
	catalog := api.NewCatalog([]api.Object{environment, registry, entitlement, profile, ceph, openShift})
	want := []DeclaredOrigin{
		{"mirror.example.test:5000", registry.Identity()}, {"artifacts.example.test", environment.Identity()},
		{"mirror.example.test:5000", entitlement.Identity()}, {"registration.example.test", entitlement.Identity()},
		{"packages.example.test", entitlement.Identity()}, {"packages.example.test", profile.Identity()},
		{"storage.example.test", ceph.Identity()}, {"mirror.example.test:5000", openShift.Identity()}, {"cluster.example.test", openShift.Identity()},
	}
	origins := DeclaredOriginObjects(catalog)
	if !slices.Equal(origins, want) {
		t.Fatalf("declared origins = %+v, want %+v", origins, want)
	}
	hosts := DeclaredOrigins(catalog)
	for _, origin := range want {
		if !hosts.Has(origin.Host) {
			t.Errorf("declared host %q was lost", origin.Host)
		}
	}
	if len(hosts.Hosts()) != 6 {
		t.Fatalf("expected six distinct declared hosts, got %v", hosts.Hosts())
	}
}
