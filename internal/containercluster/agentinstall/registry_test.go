package agentinstall

import (
	"maps"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

func mirrorCatalog(credentialType string, trust bool) api.Catalog {
	objects := singleNodeCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.OpenShiftCluster {
			sources := api.ListValue(api.MapValue(text("source", "quay.io/example/release"), field("mirrors", api.StringList("mirror.example.test/release")), text("sourcePolicy", "NeverContactSource")))
			spec := object.Spec().WithPath(api.MapValue(field("mirror", api.MapValue(text("registryRef", "mirror"))), field("imageDigestSources", sources)), "install", "registries")
			if trust {
				spec = spec.WithPath(api.StringList("mirror-ca"), "install", "additionalTrustBundleRefs")
			}
			objects[i] = object.WithSpec(spec)
		}
	}
	return api.NewCatalog(append(objects,
		api.NewObject(api.Registry, "mirror", api.Value{}, api.MapValue(text("management", "external"), text("url", "mirror.example.test"), text("credentialsRef", "mirror-credentials"), text("trustBundleRef", "mirror-ca"))),
		api.NewObject(api.Secret, "mirror-credentials", api.Value{}, api.MapValue(text("type", credentialType)))))
}

func TestRegistryMirrorGolden(t *testing.T) {
	for _, kind := range []string{"usernamePassword", "dockerConfigJson"} {
		t.Run(kind, func(t *testing.T) {
			media, _, _ := onlyRequests(t, mirrorCatalog(kind, true))
			canonical, err := media.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			matchesGolden(t, "media-request-mirror-"+kind, canonical, false)
			if _, err := DecodeMediaRequest(canonical); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(media.SecretReferences(), "mirror-credentials") {
				t.Fatal("mirror credential not frozen")
			}
		})
	}
}

func TestRegistryMirrorRequiresExplicitTrust(t *testing.T) {
	if got := Refusals(mirrorCatalog("usernamePassword", false)); len(got) != 1 {
		t.Fatalf("refusals = %v", got)
	}
	if _, _, _, err := Requests(mirrorCatalog("usernamePassword", false), "controller", testContext); err == nil {
		t.Fatal("unselected mirror trust accepted")
	}
}

func environmentMirrorCatalog(extra ...api.Object) api.Catalog {
	return underTheImageMirror(singleNodeCatalog(), extra...)
}

func underTheImageMirror(catalog api.Catalog, extra ...api.Object) api.Catalog {
	objects := catalog.Objects()
	for i, object := range objects {
		if object.Kind() == api.Environment {
			objects[i] = object.WithSpec(object.Spec().With("mirror", api.MapValue(field("registry", api.MapValue(text("registryRef", "mirror"))))))
		}
	}
	return api.NewCatalog(append(append(objects,
		api.NewObject(api.Registry, "mirror", api.Value{}, api.MapValue(text("management", "external"), text("url", "mirror.example.test/images"), text("credentialsRef", "mirror-credentials"), text("trustBundleRef", "mirror-ca"))),
		api.NewObject(api.Secret, "mirror-credentials", api.Value{}, api.MapValue(text("type", "usernamePassword")))), extra...))
}

// The Environment's image mirror is the cluster's mirror with nothing authored
// on the cluster: its credential joins the pull secret, its trust joins the
// cluster's, and both release repositories map to it, never contacting quay.io.
func TestTheEnvironmentsImageMirrorServesTheReleaseRepositories(t *testing.T) {
	media, _, _ := onlyRequests(t, environmentMirrorCatalog())
	canonical, err := media.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "media-request-environment-mirror", canonical, false)
	if media.RegistryMirror == nil || media.RegistryMirror.Host != "mirror.example.test" || !slices.Contains(media.SecretReferences(), "mirror-credentials") {
		t.Fatalf("mirror = %+v, secrets %v", media.RegistryMirror, media.SecretReferences())
	}
	if !slices.Contains(media.TrustBundleRefs, "mirror-ca") {
		t.Fatalf("trust = %v", media.TrustBundleRefs)
	}
	sources := ImageDigestSources(environmentMirrorCatalog(), clusterOf(t, environmentMirrorCatalog()))
	want := []string{"quay.io/openshift-release-dev/ocp-release", "quay.io/openshift-release-dev/ocp-v4.0-art-dev"}
	if len(sources) != len(want) {
		t.Fatalf("sources = %v", sources)
	}
	for index, source := range sources {
		entry := source.(map[string]any)
		if entry["source"] != want[index] || entry["sourcePolicy"] != "NeverContactSource" || entry["mirrors"].([]any)[0] != "mirror.example.test/images/"+want[index] {
			t.Fatalf("source %d = %v", index, entry)
		}
	}
}

func TestAClusterMirrorBesideTheEnvironmentsRefusesAndAnAuthoredSourceStays(t *testing.T) {
	catalog := environmentMirrorCatalog(api.NewObject(api.Registry, "other", api.Value{}, api.MapValue(text("management", "external"), text("url", "other.example.test"))))
	objects := catalog.Objects()
	for i, object := range objects {
		if object.Kind() == api.OpenShiftCluster {
			authored := api.ListValue(api.MapValue(text("source", "quay.io/openshift-release-dev/ocp-release"), field("mirrors", api.StringList("other.example.test/release"))))
			objects[i] = object.WithSpec(object.Spec().WithPath(api.MapValue(field("mirror", api.MapValue(text("registryRef", "other"))), field("imageDigestSources", authored)), "install", "registries"))
		}
	}
	other := api.NewCatalog(objects)
	if _, _, _, err := Requests(other, "controller", testContext); err == nil || len(diagnostics.Of(err)) == 0 || !strings.Contains(diagnostics.Of(err)[0].Message, "beside the Environment's image mirror") {
		t.Fatalf("a second mirror was accepted: %v", err)
	}
	sources := ImageDigestSources(other, clusterOf(t, other))
	if len(sources) != 2 || sources[0].(map[string]any)["mirrors"].([]any)[0] != "other.example.test/release" {
		t.Fatalf("an authored source was replaced: %v", sources)
	}
}

func clusterOf(t *testing.T, catalog api.Catalog) api.Object {
	t.Helper()
	clusters := catalog.OfKind(api.OpenShiftCluster)
	if len(clusters) != 1 {
		t.Fatalf("clusters = %v", clusters)
	}
	return clusters[0]
}

func TestABroaderAuthoredSourceKeepsTheReleaseRepositoriesItMaps(t *testing.T) {
	objects := environmentMirrorCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.OpenShiftCluster {
			authored := api.ListValue(api.MapValue(text("source", "quay.io/openshift-release-dev"), field("mirrors", api.StringList("mirror.example.test/images/ocp")), text("sourcePolicy", "NeverContactSource")))
			objects[i] = object.WithSpec(object.Spec().WithPath(authored, "install", "registries", "imageDigestSources"))
		}
	}
	catalog := api.NewCatalog(objects)
	cluster := clusterOf(t, catalog)
	if sources := ImageDigestSources(catalog, cluster); len(sources) != 1 {
		t.Fatalf("a derived entry overrode a broader authored one: %v", sources)
	}
	if !NeverContacted(catalog, cluster, "quay.io/openshift-release-dev/ocp-v4.0-art-dev") || NeverContacted(catalog, cluster, "quay.io/openshift-release-devx/ocp") {
		t.Fatal("the never-contacted test does not respect path boundaries")
	}
}

// underTheManagedImageMirror places the Environment's image mirror on a
// managed Registry of an SSH Machine, its anchor the issuer of its serving
// certificate, and gives the cluster an authored release image.
func underTheManagedImageMirror(catalog api.Catalog, image string) api.Catalog {
	objects := catalog.Objects()
	for i, object := range objects {
		switch object.Kind() {
		case api.Environment:
			objects[i] = object.WithSpec(object.Spec().With("mirror", api.MapValue(field("registry", api.MapValue(text("registryRef", "mirror"), text("endpointRef", "ip"))))))
		case api.OpenShiftCluster:
			if image != "" {
				objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue(image), "distribution", "release", "image"))
			}
		}
	}
	return api.NewCatalog(append(objects,
		api.NewObject(api.Machine, "mirror", api.Value{}, api.MapValue(
			field("network", api.MapValue(field("addresses", api.ListValue(api.MapValue(text("name", "ip"), text("address", "203.0.113.20")))))),
			field("access", api.MapValue(field("ssh", api.MapValue(text("addressRef", "ip"), text("knownHostsRef", "mirror-known-hosts"),
				field("auth", api.MapValue(text("privateKeyRef", "mirror-access-key"))))))))),
		api.NewObject(api.Registry, "mirror", api.Value{}, api.MapValue(text("management", "managed"), text("machineRef", "mirror"),
			field("port", api.IntegerValue("5000")), field("tls", api.MapValue(text("secretRef", "mirror-tls"))), text("credentialsRef", "mirror-credentials"),
			field("endpoints", api.ListValue(api.MapValue(text("name", "ip"), text("addressRef", "ip")))))),
		api.NewObject(api.Secret, "mirror-credentials", api.Value{}, api.MapValue(text("type", "usernamePassword"))),
		api.NewObject(api.Secret, "mirror-ca", api.Value{}, api.MapValue(text("type", "caBundle"))),
		api.NewObject(api.Secret, "mirror-tls", api.Value{}, api.MapValue(text("type", "tlsCertificate"),
			field("source", api.MapValue(field("generated", api.MapValue(text("issuerRef", "mirror-ca")))))))))
}

// A managed Registry that is the Environment's image mirror is the cluster's
// mirror: its credential joins the pull secret for its endpoint, the issuer
// of its certificate joins the cluster's trust, both release repositories map
// beneath it, and the image build waits for the release its host copies, the
// installation after it, while the request shapes stay those an external
// mirror freezes.
func TestTheManagedImageMirrorIsTheClustersMirrorOnceItsHostCopiesTheRelease(t *testing.T) {
	catalog := underTheManagedImageMirror(singleNodeCatalog(), "")
	media, _, needs := onlyRequests(t, catalog)
	if media.RegistryMirror == nil || *media.RegistryMirror != (RegistryMirror{CredentialsRef: "mirror-credentials", CredentialsType: "usernamePassword", Host: "203.0.113.20:5000"}) {
		t.Fatalf("mirror = %+v", media.RegistryMirror)
	}
	if !slices.Contains(media.TrustBundleRefs, "mirror-ca") {
		t.Fatalf("trust = %v", media.TrustBundleRefs)
	}
	for index, source := range ImageDigestSources(catalog, clusterOf(t, catalog)) {
		entry := source.(map[string]any)
		if entry["mirrors"].([]any)[0] != "203.0.113.20:5000/"+releaseRepositories["openshift"][index] || entry["sourcePolicy"] != "NeverContactSource" {
			t.Fatalf("source %d = %v", index, entry)
		}
	}
	want := reconciliation.ObjectRef{Kind: "OpenShiftCluster", Object: "sno", Family: "mirror-fill"}
	if needs.MirroredRelease != "sno" || !slices.Contains(mediaRequires(needs), want) || slices.Contains(installRequires(needs), want) {
		t.Fatalf("requirements = %+v", needs)
	}
	if digest, managed := MirroredRelease(catalog, clusterOf(t, catalog)); !managed || digest != "" {
		t.Fatalf("mirrored release = %q, %v", digest, managed)
	}
	pinned := "sha256:" + strings.Repeat("ab", 32)
	for _, image := range []string{"quay.io/openshift-release-dev/ocp-release@" + pinned, "quay.io/openshift-release-dev/ocp-release:4.21.15-x86_64@" + pinned} {
		authored := underTheManagedImageMirror(singleNodeCatalog(), image)
		if digest, managed := MirroredRelease(authored, clusterOf(t, authored)); !managed || digest != pinned {
			t.Fatalf("%s: mirrored release = %q, %v", image, digest, managed)
		}
	}
	if _, _, needs := onlyRequests(t, underTheImageMirror(singleNodeCatalog())); needs.MirroredRelease != "" || len(releaseRequires(needs)) != 0 {
		t.Fatalf("an external mirror waits for a release copy: %+v", needs)
	}
}

// A managed Registry is no cluster's mirror outside the Environment's image
// mirror, and under it the mirror host copies only quay.io's release
// repository, by digest or by the version's tag.
func TestAReleaseTheMirrorHostCannotCopyRefuses(t *testing.T) {
	for name, catalog := range map[string]api.Catalog{
		"a managed Registry is a cluster's mirror only as the Environment's image mirror": managedSelection(),
		"copies a release only from quay.io/openshift-release-dev/ocp-release":            underTheManagedImageMirror(singleNodeCatalog(), "quay.io/example/release@sha256:"+strings.Repeat("ab", 32)),
		"by its digest or by its version's x86_64 tag alone":                              underTheManagedImageMirror(singleNodeCatalog(), "quay.io/openshift-release-dev/ocp-release:4.21.14-x86_64"),
		"by its digest or by its version's x86_64 tag alone; a tag beside the digest": underTheManagedImageMirror(singleNodeCatalog(),
			"quay.io/openshift-release-dev/ocp-release:4.21.14-x86_64@sha256:"+strings.Repeat("ab", 32)),
	} {
		if _, _, _, err := Requests(catalog, "controller", testContext); err == nil || !strings.Contains(diagnostics.Of(err)[0].Message, strings.Split(name, ";")[0]) {
			t.Errorf("%s: %v", name, diagnostics.Of(err))
		}
		if _, managed := MirroredRelease(catalog, clusterOf(t, catalog)); managed {
			t.Errorf("%s: a refused cluster names a release to copy", name)
		}
	}
	if _, _, _, err := Requests(underTheManagedImageMirror(singleNodeCatalog(), "quay.io/openshift-release-dev/ocp-release:4.21.15-x86_64"), "controller", testContext); err != nil {
		t.Fatalf("the version's own tag refused: %v", diagnostics.Of(err))
	}
}

func credentialCatalog(catalog api.Catalog, declared ...[2]string) api.Catalog {
	objects := catalog.Objects()
	var entries []api.Value
	for _, entry := range declared {
		entries = append(entries, api.MapValue(text("registry", entry[0]), text("credentialsRef", entry[1])))
	}
	for i, object := range objects {
		if object.Kind() == api.OpenShiftCluster {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.ListValue(entries...), "install", "registries", "credentials"))
		}
	}
	return api.NewCatalog(objects)
}

func withSecrets(catalog api.Catalog, types map[string]string) api.Catalog {
	objects := catalog.Objects()
	for _, name := range slices.Sorted(maps.Keys(types)) {
		objects = append(objects, api.NewObject(api.Secret, name, api.Value{}, api.MapValue(text("type", types[name]))))
	}
	return api.NewCatalog(objects)
}

func TestRegistryCredentialsJoinTheRequestSortedByHostBesideTheMirror(t *testing.T) {
	catalog := withSecrets(credentialCatalog(mirrorCatalog("usernamePassword", true), [2]string{"quay.example.test", "quay-login"}, [2]string{"cp.icr.io", "ibm-login"}),
		map[string]string{"ibm-login": "usernamePassword", "quay-login": "dockerConfigJson"})
	media, _, _ := onlyRequests(t, catalog)
	want := []RegistryCredential{
		{CredentialsRef: "ibm-login", CredentialsType: "usernamePassword", Host: "cp.icr.io"},
		{CredentialsRef: "quay-login", CredentialsType: "dockerConfigJson", Host: "quay.example.test"},
	}
	if !slices.Equal(media.RegistryCredentials, want) {
		t.Fatalf("credentials = %+v", media.RegistryCredentials)
	}
	canonical, err := media.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "media-request-registry-credentials", canonical, false)
	if _, err := DecodeMediaRequest(canonical); err != nil {
		t.Fatal(err)
	}
	references := media.SecretReferences()
	for _, name := range []string{"ibm-login", "quay-login", "mirror-credentials"} {
		if !slices.Contains(references, name) {
			t.Fatalf("%s not frozen: %v", name, references)
		}
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: canonical}}
	classes, err := (MediaCapability{}).SecretClasses(block)
	if err != nil {
		t.Fatal(err)
	}
	effect := classes.Named(secrets.EffectMaterial)
	if !slices.Contains(effect, "ibm-login") || !slices.Contains(effect, "quay-login") {
		t.Fatalf("effect material = %v", effect)
	}
}

func TestAClusterDeclaringNoRegistryCredentialFreezesNoField(t *testing.T) {
	media, _, _ := onlyRequests(t, singleNodeCatalog())
	canonical, err := media.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(canonical), "registryCredentials") || media.RegistryCredentials != nil {
		t.Fatalf("an undeclared credential reached the request: %s", canonical)
	}
}

func TestALoginForTheMirrorHostRefusesOnlyWhenTheMirrorBringsOne(t *testing.T) {
	withMirror := func(url, credentials string) api.Catalog {
		objects := credentialCatalog(mirrorCatalog("usernamePassword", true), [2]string{"mirror.example.test", "extra-login"}).Objects()
		for i, object := range objects {
			if object.Kind() == api.Registry {
				spec := object.Spec().WithPath(api.StringValue(url), "url")
				if credentials == "" {
					spec = spec.Without("credentialsRef")
				}
				objects[i] = object.WithSpec(spec)
			}
		}
		return withSecrets(api.NewCatalog(objects), map[string]string{"extra-login": "usernamePassword"})
	}
	cluster := clusterOf(t, withMirror("Mirror.Example.Test", "mirror-credentials"))
	mirror, err := registryMirror(withMirror("Mirror.Example.Test", "mirror-credentials"), cluster)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registryCredentials(withMirror("Mirror.Example.Test", "mirror-credentials"), cluster, mirror); err == nil || diagnostics.Of(err)[0].Code != "api.duplicate" {
		t.Fatalf("a login for the mirror's host in another case = %v", err)
	}
	bare := withMirror("mirror.example.test", "")
	cluster = clusterOf(t, bare)
	if mirror, err = registryMirror(bare, cluster); err != nil || mirror.CredentialsRef != "" {
		t.Fatal(mirror, err)
	}
	credentials, err := registryCredentials(bare, cluster, mirror)
	if err != nil || len(credentials) != 1 || credentials[0].Host != "mirror.example.test" {
		t.Fatalf("the login a mirror without one needs = %+v, %v", credentials, err)
	}
}

func TestARegistryCredentialTheClusterCannotUseRefuses(t *testing.T) {
	for _, test := range []struct {
		name    string
		catalog api.Catalog
		code    string
		message string
		remedy  string
	}{
		{"absent Secret", credentialCatalog(singleNodeCatalog(), [2]string{"cp.icr.io", "ibm-login"}), "api.reference",
			"the registry credential Secret for cp.icr.io is absent", "declare Secret ibm-login"},
		{"unsupported type", withSecrets(credentialCatalog(singleNodeCatalog(), [2]string{"cp.icr.io", "ibm-login"}), map[string]string{"ibm-login": "caBundle"}), "api.value",
			"the registry credential Secret for cp.icr.io has an unsupported type", "select a usernamePassword or dockerConfigJson Secret"},
		{"the mirror's own host", withSecrets(credentialCatalog(mirrorCatalog("usernamePassword", true), [2]string{"mirror.example.test", "extra-login"}), map[string]string{"extra-login": "usernamePassword"}), "api.duplicate",
			"the registry credential for mirror.example.test repeats the selected registry mirror, whose credentialsRef already joins the install pull secret", "remove the mirror.example.test entry from install.registries.credentials on OpenShiftCluster/sno"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cluster := clusterOf(t, test.catalog)
			mirror, err := registryMirror(test.catalog, cluster)
			if err != nil {
				t.Fatal(err)
			}
			_, err = registryCredentials(test.catalog, cluster, mirror)
			reported := diagnostics.Of(err)
			if len(reported) == 0 || reported[0].Code != test.code || reported[0].Message != test.message || reported[0].Remediation != test.remedy {
				t.Fatalf("refusal = %+v", reported)
			}
			if _, _, _, err := Requests(test.catalog, "controller", testContext); err == nil {
				t.Fatal("a refused credential reached a request")
			}
			if got := Refusals(test.catalog); len(got) != 1 || got[0].Reason != test.message || got[0].Remediation != test.remedy {
				t.Fatalf("unsupported = %+v", got)
			}
		})
	}
}
