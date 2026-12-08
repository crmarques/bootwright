package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/acquisition/listing"
	"github.com/crmarques/bootwright/internal/addons"
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller/tooltable"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
)

func TestTheAcquisitionListNamesWhatEachOwnerAcquiresWithItsOrigin(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-compact-df"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	find := func(kind, artifact string, classes ...string) cli.Acquisition {
		t.Helper()
		index := slices.IndexFunc(acquired, func(item cli.Acquisition) bool {
			return item.Kind == kind && item.Artifact == artifact && (len(classes) == 0 || item.Class == classes[0])
		})
		if index < 0 {
			t.Fatalf("the list names no %s %s", kind, artifact)
		}
		return acquired[index]
	}
	helm, _, err := tooltable.PinOf("helm")
	if err != nil {
		t.Fatal(err)
	}
	if row := find("client", "helm"); row.SHA256 != helm.Default.SHA256 || row.Class != string(acquisition.ClassPublic) || !slices.Equal(row.Machines, []string{"controller"}) {
		t.Errorf("helm: %+v", row)
	}
	if row := find("client", "openshift-install"); row.Class != string(acquisition.ClassVendor) || row.SHA256 != "" {
		t.Errorf("the installer, read from its vendor by the publisher's checksum, is %+v", row)
	}
	if row := find("client release metadata", "openshift-install"); row.Origin != "mirror.openshift.com" || row.Class != string(acquisition.ClassVendor) {
		t.Errorf("the installer's checksum read from its publisher is %+v", row)
	}
	if slices.ContainsFunc(acquired, func(item cli.Acquisition) bool { return item.Artifact == "helm" && item.Kind != "client" }) {
		t.Error("the pinned helm names a publisher contact it never makes")
	}
	if row := find("host package", "lorax"); row.Class != "host repositories" {
		t.Errorf("lorax: %+v", row)
	}
	if row := find("service image", "docker.io/ubuntu/squid"); row.Class != string(acquisition.ClassPublic) || len(row.SHA256) != 64 || row.Consumer != "Proxy/lab-proxy" {
		t.Errorf("the proxy image: %+v", row)
	}
	if row := find("emulated BMC image", "quay.io/metal3-io/sushy-tools"); row.Class != string(acquisition.ClassPublic) {
		t.Errorf("the emulated BMC image: %+v", row)
	}
	for _, repository := range []string{infrastructureservices.OpenShiftReleaseRepository, infrastructureservices.OpenShiftComponentRepository} {
		if row := find("release", repository); row.Class != string(acquisition.ClassPublic) || !slices.Contains(row.Machines, "controller") || len(row.Machines) < 2 {
			t.Errorf("the release repository %s: %+v", repository, row)
		}
	}
	if row := find("storage image", "cp.icr.io/cp/ibm-ceph/ceph-9-rhel10"); row.Class != string(acquisition.ClassVendor) || !slices.Contains(row.Machines, "rhel-01") {
		t.Errorf("the Ceph image: %+v", row)
	}
	if row := find("storage packages", "cephadm and its packages"); row.Class != string(acquisition.ClassVendor) || !strings.HasPrefix(row.Origin, "https://public.dhe.ibm.com/") {
		t.Errorf("the Ceph packages: %+v", row)
	}
	catalogImage := "icr.io/cpopen/isf-data-foundation-catalog"
	if row := find("add-on catalog image", catalogImage); row.Class != string(acquisition.ClassVendor) || row.Consumer != "ClusterAddonBinding/compact-data-foundation" || row.Version != "sha256:"+strings.Repeat("2", 64) || !slices.Equal(row.Machines, []string{"compact-01", "compact-02", "compact-03"}) {
		t.Errorf("the add-on catalog image: %+v", row)
	}
	for _, name := range addons.DefaultCatalogs() {
		repository := listing.DefaultCatalogRepository(name)
		if repository == "" {
			t.Fatalf("the default catalog %s names no index repository", name)
		}
		if row := find("default catalog image", repository); row.Class != string(acquisition.ClassVendor) || row.Version != "v4.21" || row.Consumer != "OpenShiftCluster/compact" || slices.Contains(row.Machines, "controller") {
			t.Errorf("the default catalog %s: %+v", repository, row)
		}
	}
	if row := find("update service", "the cluster's update graph"); row.Origin != listing.UpdateServiceURL || row.Class != string(acquisition.ClassVendor) || row.Version != "stable-4.21" {
		t.Errorf("the update service: %+v", row)
	}
	if row := find("machine repository", "ibm-storage-ceph-9"); row.Class != string(acquisition.ClassVendor) || row.Consumer != "MachineInstallProfile/rhel-9-8" || !slices.Equal(row.Machines, []string{"rhel-01", "rhel-02", "rhel-03"}) {
		t.Errorf("the Machines' configured repository: %+v", row)
	}
	if row := find("registry token service", "auth.docker.io"); row.Class != string(acquisition.ClassPublic) || !slices.Contains(row.Machines, "controller") || !strings.Contains(row.Consumer, "Proxy/lab-proxy") {
		t.Errorf("the Docker Hub token service: %+v", row)
	}
	if row := find("registry blob host", "cdn01.quay.io", string(acquisition.ClassPublic)); row.Class != string(acquisition.ClassPublic) || !strings.Contains(row.Consumer, "OpenShiftCluster/compact") || !slices.Contains(row.Machines, "compact-01") {
		t.Errorf("a quay.io blob host: %+v", row)
	}
	if row := find("registry blob host", "dd2.icr.io"); row.Class != string(acquisition.ClassVendor) || row.Consumer != "ClusterAddonBinding/compact-data-foundation" {
		t.Errorf("an icr.io blob host: %+v", row)
	}
	for _, item := range acquired {
		if item.Class == "" || item.Kind == "" || item.Artifact == "" {
			t.Errorf("a row names no kind, artifact or class: %+v", item)
		}
	}
}

func TestAManagedArtifactMirrorIsFilledFromThePublisherOnItsHostAndReadByTheController(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-sno-mirror-host"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"helm"} {
		pin, _, err := tooltable.PinOf(kind)
		if err != nil {
			t.Fatal(err)
		}
		client := slices.IndexFunc(acquired, func(item cli.Acquisition) bool { return item.Kind == "client" && item.Artifact == kind })
		fill := slices.IndexFunc(acquired, func(item cli.Acquisition) bool { return item.Kind == "mirror file" && item.Artifact == kind })
		if client < 0 || fill < 0 {
			t.Fatalf("%s: the list names no client or mirror file row: %+v", kind, acquired)
		}
		read, filled := acquired[client], acquired[fill]
		if !strings.HasPrefix(read.Origin, "https://203.0.113.20/mirror/lab-sno-mirror-host/"+kind+"/") || !slices.Equal(read.Machines, []string{"controller"}) || read.SHA256 != pin.Default.SHA256 {
			t.Errorf("the controller reads %s from %+v, not the managed mirror", kind, read)
		}
		if filled.Class != string(acquisition.ClassPublic) || strings.Contains(filled.Origin, "203.0.113.20") || !slices.Equal(filled.Machines, []string{"mirror"}) ||
			filled.Consumer != "ArtifactServer/mirror-artifacts" || filled.SHA256 != pin.Default.SHA256 || filled.Bytes != pin.Default.Bytes {
			t.Errorf("the mirror host fills %s from %+v, not its publisher", kind, filled)
		}
	}
	if slices.ContainsFunc(acquired, func(item cli.Acquisition) bool {
		return item.Kind == "mirror file" && strings.HasPrefix(item.Artifact, "openshift")
	}) {
		t.Error("a vendor client is filled into the mirror, which serves public origins alone")
	}
}

// A managed image mirror is filled on its host from each public origin a
// consumer off that host pulls, the consumer reads the mirror's copy at the
// same digest, and the mirror host's own services read their origins.
func TestAManagedImageMirrorIsFilledFromThePublicOriginsOnItsHostAndReadByItsConsumers(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-rhel-mirror-host"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	images, err := listing.MirrorImages(state.Effective())
	if err != nil || len(images) == 0 {
		t.Fatalf("the fill copies %+v (%v)", images, err)
	}
	for _, image := range images {
		filled := slices.IndexFunc(acquired, func(item cli.Acquisition) bool {
			return item.Kind == "mirror image" && item.Artifact == image.Repository
		})
		if filled < 0 || acquired[filled].Class != string(acquisition.ClassPublic) || !slices.Equal(acquired[filled].Machines, []string{"mirror"}) ||
			acquired[filled].Consumer != "Registry/mirror-registry" || "sha256:"+acquired[filled].SHA256 != image.Digest {
			t.Errorf("the mirror host fills %s from %+v", image.Source, acquired)
		}
		if !slices.ContainsFunc(acquired, func(item cli.Acquisition) bool {
			return item.Kind != "mirror image" && item.Artifact == "203.0.113.20:5000/"+image.Repository && !slices.Contains(item.Machines, "mirror")
		}) {
			t.Errorf("no consumer off the mirror host reads %s from the mirror", image.Repository)
		}
	}
	own := slices.IndexFunc(acquired, func(item cli.Acquisition) bool {
		return item.Consumer == "Registry/mirror-registry" && item.Kind == "service image"
	})
	if own < 0 || acquired[own].Artifact != "docker.io/library/registry" || slices.ContainsFunc(images, func(image mirrorfill.Image) bool { return image.Repository == "docker.io/library/registry" }) {
		t.Errorf("the mirror's own image is read through itself: %+v", acquired[own])
	}
}

func TestAnInstalledMachineNamesItsHostedSubscriptionAndItsConfiguredRepositories(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "libvirt-3-nodes-ceph-host-variants"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"machine registration": "https://subscription.rhsm.redhat.com", "machine repositories": "https://cdn.redhat.com"}
	for kind, origin := range want {
		index := slices.IndexFunc(acquired, func(item cli.Acquisition) bool { return item.Kind == kind })
		if index < 0 {
			t.Fatalf("the list names no %s", kind)
		}
		if row := acquired[index]; row.Origin != origin || row.Class != string(acquisition.ClassVendor) || row.Consumer != "MachineInstallProfile/rhel-9-8" || !slices.Equal(row.Machines, []string{"rhel-01", "rhel-02", "rhel-03"}) {
			t.Errorf("%s: %+v", kind, row)
		}
	}
	if !slices.ContainsFunc(acquired, func(item cli.Acquisition) bool {
		return item.Kind == "machine repository key" && item.Artifact == "ibm-storage-ceph-9" && strings.HasPrefix(item.Origin, "https://public.dhe.ibm.com/")
	}) {
		t.Error("the configured repository's key URL is not listed")
	}
}

func TestAMachineRegisteringWithASatelliteNamesTheSatelliteAndItsContentRoot(t *testing.T) {
	t.Parallel()
	sources := exampleDirectory(t, "libvirt-3-nodes-ceph-host-variants")
	satellite := "    activationKeyRef: rhsm-key\n\n    satellite:\n      hostname: satellite.example.test\n      trustBundleRef: satellite-ca\n"
	bundle := "apiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata:\n  name: satellite-ca\n\nspec:\n  type: caBundle\n\n  source:\n    contextStore: {}\n"
	for index, file := range sources.Files {
		if strings.Contains(string(file.Bytes()), "name: rhel-rhsm\n") {
			sources.Files[index] = desiredstate.NewSourceFile(file.Path(), []byte(mustReplaceOnce(t, file.Path(), string(file.Bytes()), "    activationKeyRef: rhsm-key\n", satellite)))
		}
	}
	sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(sources.Roots[0], "satellite-ca.yaml"), []byte(bundle)))
	state, _ := compileAcceptance(t, sources)
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	want := map[string]string{"machine registration": "https://satellite.example.test", "machine repositories": "https://satellite.example.test/pulp/content"}
	for kind, origin := range want {
		index := slices.IndexFunc(acquired, func(item cli.Acquisition) bool { return item.Kind == kind })
		if index < 0 {
			t.Fatalf("the list names no %s", kind)
		}
		if row := acquired[index]; row.Origin != origin || row.Class != string(acquisition.ClassDeclared) || !slices.Equal(row.Machines, []string{"rhel-01", "rhel-02", "rhel-03"}) {
			t.Errorf("%s: %+v", kind, row)
		}
	}
	if slices.ContainsFunc(acquired, func(item cli.Acquisition) bool {
		return item.Origin == listing.HostedRegistrationHost || item.Origin == listing.HostedContentHost
	}) {
		t.Error("a Machine registering with a Satellite is listed as reaching the hosted service")
	}
}

func TestAnAuthoredAddOnNamesItsCatalogImageAloneOnTheRegistryItsAuthorChose(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-sno-authored"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	index := slices.IndexFunc(acquired, func(item cli.Acquisition) bool { return item.Kind == "add-on catalog image" })
	if index < 0 {
		t.Fatal("the list names no add-on catalog image")
	}
	if row := acquired[index]; row.Artifact != "registry.example.test/example-operator/catalog" || row.Class != string(acquisition.ClassDeclared) || row.Consumer != "ClusterAddonBinding/widgets" || !slices.Equal(row.Machines, []string{"sno-01"}) {
		t.Errorf("the authored catalog: %+v", row)
	}
}

// An image authored by tag and digest is copied by its digest alone into its
// repository, which a consumer's tagged reference resolves within.
func TestAMirroredImageNamedByTagAndDigestIsCopiedByItsDigest(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-rhel-mirror-host"))
	digest := strings.Repeat("c", 64)
	catalog := state.Effective()
	proxy, _ := catalog.Find(api.Proxy, "lab-proxy")
	tagged := api.NewCatalog(append(slices.DeleteFunc(catalog.Objects(), func(object api.Object) bool { return object.Identity() == proxy.Identity() }),
		proxy.WithSpec(proxy.Spec().With("image", api.MapValue(api.FieldValue{Name: "public", Value: api.StringValue("quay.io/example/squid:6.1@sha256:" + digest)})))))
	images, err := listing.MirrorImages(tagged)
	if err != nil || !slices.Contains(images, mirrorfill.Image{Digest: "sha256:" + digest, Repository: "quay.io/example/squid", Source: "quay.io/example/squid@sha256:" + digest}) {
		t.Fatalf("images = %+v (%v)", images, err)
	}
}

// A cluster under a managed image mirror reads both release repositories from
// the mirror alone, while the mirror host reads them from quay.io with its
// CDN, and the release's own oc and its publisher's checksum list from the
// source the controller stage reads that client from.
func TestAReleaseCopiedIntoAManagedImageMirrorIsReadFromQuayOnItsHostAlone(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-sno-release-mirror"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	for _, repository := range []string{infrastructureservices.OpenShiftReleaseRepository, infrastructureservices.OpenShiftComponentRepository} {
		copied := slices.IndexFunc(acquired, func(item cli.Acquisition) bool { return item.Kind == "mirror release" && item.Artifact == repository })
		if copied < 0 || acquired[copied].Class != string(acquisition.ClassPublic) || !slices.Equal(acquired[copied].Machines, []string{"mirror"}) ||
			acquired[copied].Consumer != "OpenShiftCluster/sno" || acquired[copied].Version != "4.21.15" {
			t.Errorf("the mirror host copies %s as %+v", repository, acquired)
		}
		if slices.ContainsFunc(acquired, func(item cli.Acquisition) bool { return item.Kind == "release" && item.Artifact == repository }) {
			t.Errorf("the cluster still reads %s from its origin", repository)
		}
		if !slices.ContainsFunc(acquired, func(item cli.Acquisition) bool {
			return item.Kind == "release mirror" && item.Artifact == repository && item.Origin == "203.0.113.20:5000/"+repository
		}) {
			t.Errorf("the cluster reads %s from no managed mirror", repository)
		}
	}
	for kind, origin := range map[string]string{
		"mirror release client":           "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.21.15/openshift-client-linux-4.21.15.tar.gz",
		"mirror release client checksums": "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.21.15/sha256sum.txt",
		"mirror release signatures":       "quay.io/openshift-release-dev/ocp-release",
	} {
		if !slices.ContainsFunc(acquired, func(item cli.Acquisition) bool {
			return item.Kind == kind && item.Origin == origin && slices.Equal(item.Machines, []string{"mirror"})
		}) {
			t.Errorf("the mirror host reads no %s from %s", kind, origin)
		}
	}
	for _, item := range acquired {
		if item.Kind == "mirror release signatures" && item.Verification != string(acquisition.VerifyPublisherSignature) {
			t.Errorf("the release signatures read from %s are labelled %q, though each verifies with a declared signer's key", item.Origin, item.Verification)
		}
	}
	if !slices.ContainsFunc(acquired, func(item cli.Acquisition) bool {
		return item.Kind == "registry blob host" && item.Artifact == "cdn.quay.io" && slices.Contains(item.Machines, "mirror")
	}) {
		t.Error("the mirror host's quay.io delivery hosts are not listed")
	}
}

func TestTheReleaseMirrorProfileAdmitsVendorDeliveryAndDeniesPublicRegistries(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-sno-release-mirror"))
	catalog := state.Effective()
	proxy, found := catalog.Find(api.Proxy, "lab-proxy")
	if !found {
		t.Fatal("the profile has no proxy")
	}
	allowed := proxy.Spec().Get("allowedDestinations").Strings()
	acquired, err := listAcquisitions(catalog)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, row := range acquired {
		if row.Class == string(acquisition.ClassVendorDelivery) && slices.Contains(row.Machines, "sno-01") {
			want[row.Origin+":443"] = true
		}
	}
	if len(want) != len(listing.CompanionHosts("quay.io")) {
		t.Fatalf("the profile lists %d vendor delivery hosts, want %d", len(want), len(listing.CompanionHosts("quay.io")))
	}
	for destination := range want {
		if !slices.Contains(allowed, destination) {
			t.Errorf("the profile omits vendor delivery destination %s", destination)
		}
	}
	declared := infrastructureservices.DeclaredOrigins(catalog)
	for _, destination := range allowed {
		if class, _ := acquisition.Classify(destination, declared); class == acquisition.ClassPublic && !want[destination] {
			t.Errorf("the profile admits public destination %s without a vendor delivery edge", destination)
		}
	}
	for _, host := range []string{"quay.io", "github.com", "docker.io", "auth.docker.io", "production.cloudfront.docker.com"} {
		if slices.Contains(allowed, host) || slices.Contains(allowed, host+":443") {
			t.Errorf("the profile admits public registry destination %s", host)
		}
	}
	cluster, _ := catalog.Find(api.OpenShiftCluster, "sno")
	selected := cluster.Spec().Get("install", "proxy")
	if selected.Get("proxyRef").Text() != proxy.Name() || !slices.Contains(selected.Get("noProxy").Strings(), "203.0.113.20") {
		t.Fatalf("the cluster does not select the restricted proxy and bypass its internal mirror: %v", selected)
	}
}

func TestDisconnectedCephInventoryNamesBothMediaAndTheMirroredPackages(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "libvirt-3-nodes-ceph-disconnected"))
	acquired, err := listAcquisitions(state.Effective())
	if err != nil {
		t.Fatal(err)
	}
	media := map[string]bool{}
	packages, keys := false, 0
	for _, item := range acquired {
		if item.Kind == "installation media" {
			media[item.Artifact] = slices.Equal(item.Machines, []string{"controller"})
		}
		if item.Kind == "storage packages" {
			packages = strings.HasPrefix(item.Origin, "https://mirror.lab.example.test/") && item.Verification == string(acquisition.VerifyPackageSigner) && len(item.Machines) == 3
		}
		if strings.Contains(item.Kind, "key") {
			keys++
		}
	}
	if len(media) != 2 || !media["local-media:rhel-9.8-x86_64-boot.iso"] || !media["local-media:rhel-9.8-x86_64-dvd.iso"] || !packages || keys != 0 {
		t.Fatalf("installation media = %v, mirrored packages listed = %v, downloaded keys = %d", media, packages, keys)
	}
}
