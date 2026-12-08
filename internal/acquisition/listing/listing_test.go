package listing

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

func TestAShortImageNameIsClassedByTheRegistryItResolvesTo(t *testing.T) {
	t.Parallel()
	row := imageAcquisition("service image", "ubuntu/squid@sha256:"+strings.Repeat("a", 64), []string{"controller"}, "Proxy/egress", acquisition.Declared{}, acquisition.RouteDirect)
	if row.Artifact != "docker.io/ubuntu/squid" || row.Class != acquisition.ClassPublic {
		t.Fatalf("a short name: %+v", row)
	}
	if row := imageAcquisition("service image", "registry.example.test:5000/squid@sha256:"+strings.Repeat("a", 64), nil, "", acquisition.NewDeclared("registry.example.test"), acquisition.RouteDirect); row.Class != acquisition.ClassDeclared {
		t.Fatalf("an enterprise registry: %+v", row)
	}
}

func TestEveryFactNamingARegistryGetsItsCompanionsWhateverItsKind(t *testing.T) {
	t.Parallel()
	rows := withRegistryHosts([]acquisition.Fact{
		{Kind: "mirror image", Artifact: "docker.io/ubuntu/squid", Registry: "docker.io", Machines: []string{"mirror"}, Consumer: "Registry/mirror"},
		{Kind: "a kind no list names", Artifact: "quay.io/org/image", Registry: "quay.io", Machines: []string{"mirror"}, Consumer: "Registry/mirror"},
	}, acquisition.Declared{})
	hosts := map[string]bool{}
	for _, row := range rows[2:] {
		hosts[row.Artifact] = slices.Contains(row.Machines, "mirror")
	}
	for _, host := range []string{"production.cloudfront.docker.com", "auth.docker.io", "registry-1.docker.io", "cdn.quay.io", "cdn06.quay.io"} {
		if !hosts[host] {
			t.Errorf("%s is not named on the mirror Machine: %+v", host, rows[2:])
		}
	}
}

func TestOnlyARegistryTheListKnowsGetsItsTokenAndDeliveryHosts(t *testing.T) {
	t.Parallel()
	rows := withRegistryHosts([]acquisition.Fact{
		{Kind: "service image", Artifact: "docker.io/ubuntu/squid", Origin: "docker.io/ubuntu/squid", Registry: "docker.io", Machines: []string{"b"}, Consumer: "Proxy/two"},
		{Kind: "service image", Artifact: "docker.io/4km3/dnsmasq", Origin: "docker.io/4km3/dnsmasq", Registry: "docker.io", Machines: []string{"a"}, Consumer: "DNSServer/one"},
		{Kind: "service image", Artifact: "registry.example.test/squid", Origin: "registry.example.test/squid", Registry: "registry.example.test", Machines: []string{"c"}, Consumer: "Proxy/three"},
		{Kind: "client", Artifact: "helm", Origin: "https://quay.io/helm", Machines: []string{"d"}, Consumer: "Environment/lab"},
	}, acquisition.Declared{})
	got := map[string]acquisition.Fact{}
	for _, row := range rows[4:] {
		got[row.Artifact] = row
	}
	if len(got) != 3 || len(rows) != 7 {
		t.Fatalf("only the Docker Hub image names companion hosts: %+v", rows[4:])
	}
	if row := got["auth.docker.io"]; row.Kind != "registry token service" || row.Class != acquisition.ClassPublic || row.Consumer != "DNSServer/one, Proxy/two" || !slices.Equal(row.Machines, []string{"b", "a"}) {
		t.Errorf("the token service merges its consumers: %+v", row)
	}
	if got["registry-1.docker.io"].Kind != "registry endpoint" || got["production.cloudfront.docker.com"].Kind != "registry blob host" {
		t.Errorf("the endpoint and blob host: %+v", got)
	}
}

func TestAnImageNamedByTagKeepsTheTagAsItsVersion(t *testing.T) {
	t.Parallel()
	row := imageAcquisition("add-on catalog image", "registry.example.test:5000/team/catalog:v1.2", nil, "", acquisition.Declared{}, acquisition.RouteDirect)
	if row.Artifact != "registry.example.test:5000/team/catalog" || row.Version != "v1.2" || row.SHA256 != "" {
		t.Fatalf("a tagged reference: %+v", row)
	}
	if row := imageAcquisition("add-on catalog image", "registry.example.test:5000/team/catalog", nil, "", acquisition.Declared{}, acquisition.RouteDirect); row.Artifact != "registry.example.test:5000/team/catalog" || row.Version != "" {
		t.Fatalf("a port is not a tag: %+v", row)
	}
}

func TestARepositoryKeyURLIsListedWithoutItsCredentialOrQuery(t *testing.T) {
	t.Parallel()
	if got := redactedLocation("https://user:secret@keys.example.test/RPM-GPG-KEY?token=abc#frag"); got != "https://keys.example.test/RPM-GPG-KEY" {
		t.Fatalf("a credentialed key URL is listed as %s", got)
	}
}

// A shared CDN remains public for public registry pulls; only a vendor
// registry's delivery edge is an approved fetch-only exception.
func TestSharedCDNRowsKeepVendorDeliverySeparateFromPublicPulls(t *testing.T) {
	t.Parallel()
	rows := withRegistryHosts([]acquisition.Fact{
		{Kind: "default catalog image", Origin: "registry.redhat.io/redhat/catalog", Registry: "registry.redhat.io", Machines: []string{"node"}, Consumer: "OpenShiftCluster/vendor"},
		{Kind: "mirror release", Origin: "quay.io/openshift-release-dev/ocp-release", Registry: "quay.io", Machines: []string{"mirror"}, Consumer: "Registry/mirror"},
	}, acquisition.Declared{})
	vendor, public := 0, 0
	for _, row := range rows[2:] {
		if row.Kind != "registry blob host" {
			t.Fatalf("unexpected companion: %+v", row)
		}
		switch row.Class {
		case "vendor delivery":
			vendor++
			if !slices.Equal(row.Machines, []string{"node"}) || row.Consumer != "OpenShiftCluster/vendor" {
				t.Errorf("the vendor edge merged a public pull: %+v", row)
			}
		case acquisition.ClassPublic:
			public++
			if !slices.Equal(row.Machines, []string{"mirror"}) || row.Consumer != "Registry/mirror" {
				t.Errorf("the public edge merged a vendor pull: %+v", row)
			}
		default:
			t.Errorf("unexpected shared-host class: %+v", row)
		}
		if class, _ := acquisition.Classify(row.Origin, acquisition.Declared{}); class != acquisition.ClassPublic {
			t.Errorf("the exception reclassified shared host %s globally", row.Origin)
		}
	}
	if vendor != len(quayDeliveryHosts) || public != len(quayDeliveryHosts) {
		t.Fatalf("got %d vendor and %d public delivery rows, want %d of each", vendor, public, len(quayDeliveryHosts))
	}
}

func TestCatalogSelectionReplacesOnlyTheNamedToolsFillOrigins(t *testing.T) {
	field := func(name string, content api.Value) api.FieldValue { return api.FieldValue{Name: name, Value: content} }
	source := func(name string) api.Value { return api.MapValue(field("catalogArtifact", api.StringValue(name))) }
	artifacts := api.MapValue(field("toolSources", api.MapValue(field("helm", source("approved-helm")), field("virtctl", source("approved-virtctl")))))
	spec := api.MapValue(field("mirror", api.MapValue(field("artifacts", artifacts))))
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.Environment, "lab", api.Value{}, spec)})
	clients := []MirroredClient{
		{Tool: "helm 4.3.1", Location: "https://mirror.example.test/helm", Source: "https://publisher.example.test/helm", SHA256: "helm-pin"},
		{Tool: "govc 1.0.0", Source: "https://publisher.example.test/govc"},
		{Tool: "virtctl 1.10.0", Location: "https://mirror.example.test/virtctl", Source: "https://github.example.test/virtctl", SHA256: "virtctl-pin"},
	}
	other := clients[1]
	applyCatalogSources(catalog, clients)
	if client := clients[0]; client.CatalogArtifact != "approved-helm" || client.Source != "" ||
		client.Location != "https://mirror.example.test/helm" || client.SHA256 != "helm-pin" {
		t.Fatalf("catalog selection produced %+v", client)
	}
	if client := clients[2]; client.CatalogArtifact != "approved-virtctl" || client.Source != "" ||
		client.Location != "https://mirror.example.test/virtctl" || client.SHA256 != "virtctl-pin" {
		t.Fatalf("catalog selection produced %+v", client)
	}
	if clients[1] != other {
		t.Fatalf("catalog selection changed a tool it names no source for: %+v", clients[1])
	}
}

func TestAHostAnImageReferenceNamesIsDeclaredForTheListingAlone(t *testing.T) {
	release := api.MapValue(api.FieldValue{Name: "distribution", Value: api.MapValue(api.FieldValue{Name: "release", Value: api.MapValue(
		api.FieldValue{Name: "image", Value: api.StringValue("registry.example.test/own/release@sha256:" + strings.Repeat("a", 64))})})})
	quay := api.MapValue(api.FieldValue{Name: "distribution", Value: api.MapValue(api.FieldValue{Name: "release", Value: api.MapValue(
		api.FieldValue{Name: "image", Value: api.StringValue("quay.io/own/release@sha256:" + strings.Repeat("a", 64))})})})
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.OpenShiftCluster, "own", api.Value{}, release), api.NewObject(api.OpenShiftCluster, "quay", api.Value{}, quay)})
	listed := ListedOrigins(catalog)
	if class, _ := acquisition.Classify("registry.example.test", listed); class != acquisition.ClassDeclared {
		t.Fatalf("a private registry an image reference names is classed %s", class)
	}
	if class, _ := acquisition.Classify("quay.io", listed); class != acquisition.ClassPublic {
		t.Fatalf("a public registry an image reference names is classed %s", class)
	}
	if infrastructureservices.DeclaredOrigins(catalog).Has("registry.example.test") {
		t.Fatal("an image reference declared an origin the routes read")
	}
}
