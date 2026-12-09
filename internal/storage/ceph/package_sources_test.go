package ceph

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

func packageCatalog() api.Catalog { return packageCatalogOf(3) }

func packageCatalogOf(hosts int) api.Catalog {
	objects := poolRequestCatalog(hosts, hosts).Objects()
	objects = append(objects,
		api.NewObject(api.MachineInstallProfile, "rhel", api.Value{}, requestMap(
			"os", requestMap("family", "rhel", "version", "9.8", "architecture", "x86_64"),
			"installer", requestMap("anaconda", requestMap("packageSource", requestMap("hostedTree", requestMap("fromMedia", "local-media:rhel-dvd.iso", "artifactServerEndpoint", requestMap("serverRef", "artifacts", "endpointRef", "http"))))),
		)),
		api.NewObject(api.Machine, "controller", api.Value{}, requestMap("network", requestMap("addresses", api.ListValue(requestMap("name", "ip", "address", "192.0.2.10"))))),
		api.NewObject(api.ArtifactServer, "artifacts", api.Value{}, requestMap(
			"management", "managed", "machineRef", "controller", "tls", requestMap("secretRef", "serving-tls"),
			"listeners", api.ListValue(requestMap("name", "http", "protocol", "http", "port", 8080), requestMap("name", "https", "protocol", "https", "port", 8443)),
			"endpoints", api.ListValue(requestMap("name", "http", "listenerRef", "http", "addressRef", "ip"), requestMap("name", "https", "listenerRef", "https", "addressRef", "ip")),
		)),
	)
	return api.NewCatalog(objects)
}

func packageRequest(t *testing.T) Request {
	t.Helper()
	catalog := packageCatalog()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	r, err := baseRequest(catalog, cluster, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	r.Controller = "controller"
	r.Packages, err = packageSources(catalog, r, "synthetic", "ctx-cccccccccccccccccccccccccccccccc")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPackageSourcesUseOwnedDVDAndDeclaredVerifiedListener(t *testing.T) {
	r := packageRequest(t)
	for _, source := range r.Packages.Sources {
		if source.URL != "https://192.0.2.10:8443/os/trees/rhel/ctx-cccccccccccccccccccccccccccccccc/tree" || source.Media != "rhel-dvd.iso" || source.Profile != "rhel" || source.CertificateRef != "serving-tls" || source.MediaSHA256 != "" {
			t.Fatalf("wrong frozen source: %+v", source)
		}
	}
	catalog := packageCatalog()
	profile, _ := catalog.Find(api.MachineInstallProfile, "rhel")
	server, _ := catalog.Find(api.ArtifactServer, "artifacts")
	entitlement, _ := catalog.Find(api.Entitlement, "ibm")
	for _, replacement := range []api.Object{
		entitlement.WithSpec(entitlement.Spec().WithPath(api.BoolValue(false), "license", "accept")),
		profile.WithSpec(profile.Spec().WithPath(api.StringValue("https://other.example.test/dvd.iso"), "installer", "anaconda", "packageSource", "hostedTree", "fromMedia")),
		server.WithSpec(server.Spec().WithPath(api.ListValue(requestMap("name", "http", "listenerRef", "http", "addressRef", "ip")), "endpoints")),
		server.WithSpec(server.Spec().WithPath(api.StringValue(""), "tls", "secretRef")),
	} {
		objects := catalog.Objects()
		for i, object := range objects {
			if object.Identity() == replacement.Identity() {
				objects[i] = replacement
			}
		}
		if _, err := packageSources(api.NewCatalog(objects), r, "synthetic", "ctx-cccccccccccccccccccccccccccccccc"); err == nil {
			t.Fatalf("accepted incompatible/unauthenticated source %s", replacement.Identity())
		}
	}
}

type packageProofs struct {
	dependencyProofs
	tree PackageTree
}

func (p packageProofs) PackageTree([]lifecycle.BlockEvidence, string) (PackageTree, error) {
	return p.tree, nil
}

func TestPackageSourceBindingUsesOriginalApplyPinWithoutAliasing(t *testing.T) {
	r := packageRequest(t)
	original := r.Packages
	source := r.Packages.Sources[0]
	proof := packageProofs{tree: PackageTree{Context: "synthetic", Media: source.Media, MediaSHA256: strings.Repeat("a", 64), MediaSize: 123456, Path: source.PublicationPath}}
	bound, err := bindPackageSources(lifecycle.Execution{Context: "renamed"}, r.Packages, proof)
	if err != nil {
		t.Fatal(err)
	}
	if original.Sources[0].MediaSHA256 != "" || bound.Sources[0].MediaSHA256 != proof.tree.MediaSHA256 {
		t.Fatal("binding aliased the frozen plan or lost its original pin")
	}
	proof.tree.Path += "/another"
	if _, err := bindPackageSources(lifecycle.Execution{}, bound, proof); err == nil {
		t.Fatal("accepted another DVD publication")
	}
	if _, err := bindPackageSources(lifecycle.Execution{}, bound, nil); err == nil {
		t.Fatal("accepted absent evidence owner")
	}
	if _, err := bindPackageSources(lifecycle.Execution{}, nil, proof); err == nil {
		t.Fatal("accepted absent package source")
	}
}

func TestPackageMaterialLendsOnlyServingCertificate(t *testing.T) {
	cluster := packageRequest(t)
	for i := range cluster.Hosts {
		cluster.Hosts[i].HostKeyRef = "host-key"
	}
	e := withMaterial(executionFor(t, cluster), cluster)
	e.Material["serving-tls"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte("public-certificate"), secrets.PrivateKeyPart: []byte("private-tls-key")})
	if _, files, cleanup, err := boundMaterial(e, cluster, "apply", dependencyProofs{}); err != nil {
		t.Fatal(err)
	} else {
		cleanup()
		for _, file := range files {
			if file.Secret == "serving-tls" {
				t.Fatal("the cluster block still lends package certificates")
			}
		}
	}
	for _, host := range cluster.Hosts {
		r := HostRequest{Version: HostVersion, Cluster: scopeOf(cluster), Host: host.Name}
		_, files, cleanup, err := hostMaterial(e, r, "apply", dependencyProofs{})
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		index, _ := r.source()
		found := 0
		for _, file := range files {
			if file.Secret == "serving-tls" {
				found++
				if file.Part != secrets.CertificatePart || file.Variable != packageCertificateVariable(index) {
					t.Fatal("lent private serving key or another host's certificate slot")
				}
			}
		}
		if found != 1 {
			t.Fatalf("%s: package certificate missing", host.Name)
		}
	}
}

func TestPackageRequestGolden(t *testing.T) {
	r := packageRequest(t)
	for i := range r.Packages.Sources {
		r.Packages.Sources[i].MediaSHA256 = strings.Repeat("a", 64)
		r.Packages.Sources[i].MediaSize = 123456
	}
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "request-packages", data, false)
	decoded, err := DecodeRequest(data)
	if err != nil {
		t.Fatal(err)
	}
	roundtrip, err := decoded.Canonical()
	if err != nil || !bytes.Equal(data, roundtrip) {
		t.Fatal("package request lost frozen fields")
	}
}

func TestPackageRequestFreezesTheRepositoryTrustBundle(t *testing.T) {
	objects := packageCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.CephCluster {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue("https://packages.example.test/ceph"), "packageRepository").WithPath(api.StringValue("repository-ca"), "packageRepositoryTrustBundleRef"))
		}
	}
	catalog := api.NewCatalog(objects)
	cluster, _ := catalog.Find(api.CephCluster, "example")
	r, err := baseRequest(catalog, cluster, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	r.Controller = "controller"
	if r.Packages, err = packageSources(catalog, r, "synthetic", "ctx-cccccccccccccccccccccccccccccccc"); err != nil || r.Packages.PackageRepositoryTrustBundleRef != "repository-ca" {
		t.Fatalf("package request %+v %v", r.Packages, err)
	}
	for i := range r.Packages.Sources {
		r.Packages.Sources[i].MediaSHA256 = strings.Repeat("a", 64)
		r.Packages.Sources[i].MediaSize = 123456
	}
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "request-packages-trust-bundle", data, false)
	decoded, err := DecodeRequest(data)
	if err != nil {
		t.Fatal(err)
	}
	if roundtrip, err := decoded.Canonical(); err != nil || !bytes.Equal(data, roundtrip) {
		t.Fatal("package request lost its repository trust bundle")
	}
	plain, err := packageRequest(t).Canonical()
	if err != nil || bytes.Contains(plain, []byte("packageRepositoryTrustBundleRef")) {
		t.Fatalf("a request without a bundle carries its key: %v", err)
	}
}

func TestEveryCapabilityDeadlineCoversItsFrozenBudgets(t *testing.T) {
	r := packageRequest(t)
	hosts := len(r.Hosts)
	const native = 660 * time.Second
	const convergence = 900 * time.Second
	const margin = 60 * time.Second
	for _, action := range []string{"cluster", "pool", "client"} {
		r.Action = action
		for _, operation := range []string{"apply", "observe", "destroy"} {
			minimum := time.Duration(1+hosts)*native + margin
			if operation == "destroy" {
				minimum += native
			}
			if operation == "apply" {
				minimum = time.Duration(hosts+2)*native + convergence + margin
				if action == "cluster" {
					minimum = time.Duration(16+hosts)*native + 1860*time.Second + 2*convergence + margin
				}
			}
			deadline, err := cephDeadline(r, operation)
			if err != nil || deadline < minimum || deadline > lifecycle.MaxDeadline {
				t.Fatalf("%s %s deadline %s does not cover %s within %s: %v", action, operation, deadline, minimum, lifecycle.MaxDeadline, err)
			}
		}
	}
	r.Action = "cluster"
	r.Hosts = slices.Repeat(r.Hosts[:1], 12)
	if bound, err := coreBound(r, "apply"); err != nil || bound.Deadline() <= lifecycle.MaxDeadline || bound.Count != 12 {
		t.Fatalf("clamped or refused a bound beyond the run ceiling: %+v (%v)", bound, err)
	}
	r.Hosts = r.Hosts[:3]
	frozen, _ := cephDeadline(r, "apply")
	r.Budgets.NativeCallSeconds++
	if moved, err := cephDeadline(r, "apply"); err != nil || moved != frozen+19*time.Second {
		t.Fatalf("the deadline %s does not derive from the frozen native call budget (%s before, %v)", moved, frozen, err)
	}
	r.Budgets = Budgets{}
	if _, err := cephDeadline(r, "apply"); err == nil {
		t.Fatal("a request with no frozen budgets derived a deadline")
	}
}

// Every Ceph capability that runs an adapter offers the engine the bound its
// run passes, derived from the budgets its frozen request carries.
func TestEveryCephCapabilityBoundsItsFrozenRequest(t *testing.T) {
	var _ = []lifecycle.Bounded{New(api.CephCluster, nil), NewHost(nil), NewConsumer(nil), NewImage(nil), NewSMB(nil), NewSignOn(nil), NewReplication(nil)}
	for golden, capability := range map[string]lifecycle.Bounded{
		"request-cluster.golden":            New(api.CephCluster, nil),
		"request-filesystem.golden":         New(api.CephFilesystem, nil),
		"request-gateway.golden":            New(api.CephObjectGateway, nil),
		"request-host-stretch.golden":       NewHost(nil),
		"request-export.golden":             NewConsumer(nil),
		"request-smb-share.golden":          NewSMB(nil),
		"request-replication.golden":        NewReplication(nil),
		"request-nfs-export.golden":         New(api.CephNFSExport, nil),
		"request-object-bucket.golden":      New(api.CephObjectBucket, nil),
		"request-image-trust-bundle.golden": NewImage(nil),
	} {
		data, err := os.ReadFile(filepath.Join("testdata", golden))
		if err != nil {
			t.Fatal(err)
		}
		var canonical bytes.Buffer
		if err := json.Compact(&canonical, data); err != nil {
			t.Fatal(err)
		}
		bound, err := capability.RunBound(reconciliation.BlockDefinition{ID: "block", Request: canonical.Bytes()})
		uncapped := golden == "request-cluster.golden" || golden == "request-filesystem.golden"
		if err != nil || bound.Uncapped != uncapped || bound.Deadline() <= 0 || bound.Count < 1 || bound.Unit == "" ||
			!bound.Uncapped && (bound.Ceiling != lifecycle.MaxDeadline || bound.Deadline() > bound.Ceiling) {
			t.Errorf("%s bounds its run with %+v (%v)", golden, bound, diagnostics.Of(err))
		}
	}
}
