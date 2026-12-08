package main

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/acquisition/listing"
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/tooltable"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
)

// For every tracked example the listing, the managed services' image route and
// the controller's tool route take one classifier's answer.
func TestTheListingMirroredImageAndToolRouteAgree(t *testing.T) {
	t.Parallel()
	for name := range exampleDirectories(t) {
		if name == refusedExample {
			continue
		}
		state, _ := compileAcceptance(t, exampleDirectory(t, name))
		catalog := state.Effective()
		declared := infrastructureservices.DeclaredOrigins(catalog)
		facts, err := acquisitionTools().List(catalog)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, fact := range facts {
			if fact.Class == "" || fact.Route == "" || fact.Verification == "" {
				t.Errorf("%s: an incomplete fact %+v", name, fact)
			}
		}
		pulls, err := listing.ImagePulls(catalog)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, pull := range pulls {
			origin := acquisition.ParseImageReference(pull.Origin).Qualified().Repository
			if listing.PullRoute(pull) == acquisition.RouteImageMirror && acquisition.ClassifyLocation(origin, declared) != acquisition.ClassPublic {
				t.Errorf("%s: %s takes the image mirror from a %s origin", name, pull.Origin, acquisition.ClassifyLocation(origin, declared))
			}
		}
		tools, err := controller.SelectTools(catalog)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		mirror, mirrored := infrastructureservices.ArtifactMirrorOf(catalog)
		for _, tool := range tools {
			want := mirrored && mirror.URL != "" && tooltable.PublicSource(tool, declared)
			if (tool.Mirror != "") != want || (listing.ToolRoute(tool) == acquisition.RouteArtifactMirror) != want {
				t.Errorf("%s: %s takes route %s with mirror %q, the classifier says mirrored %v", name, tool.Kind, listing.ToolRoute(tool), tool.Mirror, want)
			}
			row := slices.IndexFunc(facts, func(fact acquisition.Fact) bool {
				return fact.Kind == "client" && fact.Artifact == tool.Kind && fact.Version == strings.TrimPrefix(tool.Version, "v")
			})
			if row < 0 || facts[row].Route != listing.ToolRoute(tool) {
				t.Errorf("%s: the listing's %s route disagrees with its request", name, tool.Kind)
			}
		}
	}
}

func TestAMirrorImageRowNamesItsRegistryDeliveryHosts(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-rhel-mirror-host"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"production.cloudfront.docker.com", "cdn.quay.io"} {
		if !slices.ContainsFunc(acquired, func(row cli.Acquisition) bool {
			return row.Artifact == host && row.Class == string(acquisition.ClassPublic) && slices.Contains(row.Machines, "mirror") && strings.Contains(row.Consumer, "Registry/mirror-registry")
		}) {
			t.Errorf("the mirror Machine reads its images' delivery host %s unlisted", host)
		}
	}
}

func TestADeclaredOriginOnAPublicHostIsClassedPublicAndThePlanSaysSo(t *testing.T) {
	t.Parallel()
	spec := api.MapValue(api.FieldValue{Name: "management", Value: api.StringValue("external")}, api.FieldValue{Name: "url", Value: api.StringValue("quay.io/example-org")})
	registry := api.NewObject(api.Registry, "outside", api.Value{}, spec)
	selection := api.MapValue(api.FieldValue{Name: "registry", Value: api.MapValue(api.FieldValue{Name: "registryRef", Value: api.StringValue("outside")})})
	environment := api.NewObject(api.Environment, "lab", api.Value{}, api.MapValue(api.FieldValue{Name: "mirror", Value: selection}))
	catalog := api.NewCatalog([]api.Object{registry, environment})
	rows := publicOriginChecks(catalog, nil)
	if len(rows) != 1 || rows[0].ID != publicOriginCheck || rows[0].Status != publicOriginClassed || !strings.Contains(rows[0].Summary, "quay.io, named by Registry/outside, is a public origin") ||
		!strings.HasSuffix(rows[0].Summary, "nothing this desired state acquires is read from it") {
		t.Fatalf("the plan rows %+v", rows)
	}
	if class, named := acquisition.Classify("quay.io", infrastructureservices.DeclaredOrigins(catalog)); class != acquisition.ClassPublic || !named {
		t.Fatalf("the declared quay.io is classed %s (named %v)", class, named)
	}
	image := "quay.io/metal3-io/sushy-tools@sha256:" + strings.Repeat("a", 64)
	if pulled, source := managedservice.MirroredImage(catalog, image, managedservice.ImageConsumer{Identity: "Machine/guest", Machine: "host"}); source == nil ||
		pulled != "quay.io/example-org/"+image {
		t.Fatalf("a public image under a mirror on a public host is read from %s", pulled)
	}
	private := api.NewCatalog([]api.Object{api.NewObject(api.Registry, "own", api.Value{},
		api.MapValue(api.FieldValue{Name: "management", Value: api.StringValue("external")}, api.FieldValue{Name: "url", Value: api.StringValue("registry.example.test:5000")}))})
	if rows := publicOriginChecks(private, nil); len(rows) != 0 {
		t.Fatalf("an operator's own registry printed %+v", rows)
	}
}

func TestAPublicOriginRowNamesEachConsumersRouteAndWarnsOfUnverifiedContent(t *testing.T) {
	t.Parallel()
	spec := api.MapValue(api.FieldValue{Name: "packageRepository", Value: api.StringValue("https://github.com/example-org/ceph/rpms")})
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.CephCluster, "ceph", api.Value{}, spec)})
	facts := []acquisition.Fact{
		{Kind: "storage packages", Artifact: "cephadm and its packages", Origin: "https://github.com/example-org/ceph/rpms", Route: acquisition.RouteDirect,
			Verification: acquisition.VerifyPackageSigner, Consumer: "CephCluster/ceph"},
		{Kind: "storage release notes", Artifact: "Ceph release index", Origin: "https://github.com/example-org/ceph/index.json", Route: acquisition.RouteDirect,
			Verification: acquisition.VerifyTLS, Consumer: "CephCluster/ceph"},
		{Kind: "client", Artifact: "oc", Origin: "https://mirror.openshift.com/oc.tar.gz", Route: acquisition.RouteDirect, Verification: acquisition.VerifyTLS},
	}
	rows := publicOriginChecks(catalog, facts)
	if len(rows) != 2 {
		t.Fatalf("the plan rows %+v", rows)
	}
	signed, unverified := rows[0], rows[1]
	if signed.Status != publicOriginClassed || signed.Remedy != "" ||
		!strings.HasSuffix(signed.Summary, "; CephCluster/ceph reads storage packages cephadm and its packages from it by the direct route, verified by package signer") {
		t.Fatalf("the package row %+v", signed)
	}
	if unverified.Status != publicOriginUnverified || !strings.Contains(unverified.Summary, "storage release notes Ceph release index from it by the direct route, verified by tls") ||
		!strings.HasPrefix(unverified.Remedy, "pin Ceph release index by digest") {
		t.Fatalf("the unverified row %+v", unverified)
	}
	if strings.Contains(signed.Summary, "mirror route") || strings.Contains(unverified.Summary, "mirror route") {
		t.Fatal("a row claims a mirror route its consumer does not take")
	}
}
