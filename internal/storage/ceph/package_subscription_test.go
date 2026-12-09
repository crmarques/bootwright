package ceph

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

func subscribedCatalog(machines ...string) api.Catalog {
	objects := packageCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.Machine && slices.Contains(machines, object.Name()) {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue("subscribed"), "os", "install", "profileRef"))
		}
	}
	return api.NewCatalog(append(objects,
		api.NewObject(api.MachineInstallProfile, "subscribed", api.Value{}, requestMap(
			"os", requestMap("family", "rhel", "version", "9.8", "architecture", "x86_64"),
			"installer", requestMap("anaconda", requestMap("packageSource", requestMap("subscription", api.MapValue()))),
			"subscription", requestMap("entitlementRef", "satellite"),
		)),
		api.NewObject(api.Entitlement, "satellite", api.Value{}, requestMap("type", "redhatRhel", "rhsm", requestMap(
			"management", "managed", "organizationRef", "rhsm-organization", "activationKeyRef", "rhsm-activation-key",
			"satellite", requestMap("hostname", "satellite.example.test", "contentBaseURL", "https://satellite.example.test/pulp/content", "trustBundleRef", "satellite-ca"),
		))),
	))
}

func subscribedRequest(t *testing.T, catalog api.Catalog, edit func(*Request)) (Request, error) {
	t.Helper()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	r, err := baseRequest(catalog, cluster, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	r.Controller = "controller"
	if edit != nil {
		edit(&r)
		objects := catalog.Objects()
		for i, object := range objects {
			if object.Kind() == api.Machine && slices.ContainsFunc(r.Hosts, func(host Host) bool {
				return host.Machine == object.Name() && host.Provided
			}) {
				objects[i] = object.WithSpec(object.Spec().WithPath(requestMap("provided", requestMap("hostname", api.MapValue())), "os"))
			}
		}
		catalog = api.NewCatalog(objects)
	}
	r.Packages, err = packageSources(catalog, r, "synthetic", "ctx-cccccccccccccccccccccccccccccccc")
	return r, err
}

func TestSubscriptionHostsFreezeTheirSatelliteAndTreeHostsKeepTheirBytes(t *testing.T) {
	r, err := subscribedRequest(t, subscribedCatalog("node-2"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tree := packageRequest(t)
	for i, source := range r.Packages.Sources {
		if source.Host != "node-2" {
			if source != tree.Packages.Sources[i] {
				t.Fatalf("a hosted-tree host's source changed in a mixed cluster: %+v", source)
			}
			continue
		}
		want := PackageSource{Host: "node-2", Profile: "subscribed", CertificateRef: "satellite-ca",
			Subscription: &SubscriptionSource{Hostname: "satellite.example.test", ContentBaseURL: "https://satellite.example.test/pulp/content"}}
		if source.Subscription == nil || *source.Subscription != *want.Subscription || source.Media != "" || source.PublicationPath != "" || source.URL != "" ||
			source.Host != want.Host || source.Profile != want.Profile || source.CertificateRef != want.CertificateRef {
			t.Fatalf("wrong subscription source: %+v", source)
		}
	}
	for i := range r.Packages.Sources {
		if r.Packages.Sources[i].Subscription == nil {
			r.Packages.Sources[i].MediaSHA256, r.Packages.Sources[i].MediaSize = strings.Repeat("a", 64), 123456
		}
	}
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "request-packages-subscription", data, false)
	if bytes.Count(data, []byte(`"media":`)) != 2 || bytes.Count(data, []byte(`"subscription":`)) != 1 {
		t.Fatalf("a subscription source carries a DVD member: %s", data)
	}
	decoded, err := DecodeRequest(data)
	if err != nil {
		t.Fatal(err)
	}
	if roundtrip, err := decoded.Canonical(); err != nil || !bytes.Equal(data, roundtrip) {
		t.Fatal("the subscription source lost frozen fields")
	}
	if !slices.Contains(scopeOf(r).secretReferences(), "satellite-ca") || !slices.Contains(scopeOf(r).secretReferences(), "serving-tls") {
		t.Fatalf("secret references %v omit a package anchor", scopeOf(r).secretReferences())
	}
}

func TestAProvidedHostTakesTheBootstrapMachinesSatelliteOrHostedDVD(t *testing.T) {
	provided := func(r *Request) { r.Hosts[1].Provided = true }
	r, err := subscribedRequest(t, subscribedCatalog("node-1", "node-2", "node-3"), provided)
	if err != nil {
		t.Fatalf("a provided host under a subscription-sourced bootstrap refused: %+v", diagnostics.Of(err))
	}
	source := r.Packages.Sources[1]
	want := PackageSource{Host: r.Hosts[1].Name, Profile: "subscribed", CertificateRef: "satellite-ca",
		Subscription: &SubscriptionSource{Hostname: "satellite.example.test", ContentBaseURL: "https://satellite.example.test/pulp/content"}}
	if source.Subscription == nil || *source.Subscription != *want.Subscription || source.Media != "" || source.PublicationPath != "" || source.URL != "" ||
		source.Host != want.Host || source.Profile != want.Profile || source.CertificateRef != want.CertificateRef {
		t.Fatalf("the provided host did not take the bootstrap Machine's Satellite: %+v", source)
	}
	r, err = subscribedRequest(t, subscribedCatalog("node-2"), provided)
	if err != nil {
		t.Fatal(err)
	}
	if tree := packageRequest(t).Packages.Sources[1]; r.Packages.Sources[1] != tree {
		t.Fatalf("a provided host left the bootstrap Machine's hosted DVD for its own profile: %+v, want %+v", r.Packages.Sources[1], tree)
	}
}

func TestSubscriptionPackageSourceRefusals(t *testing.T) {
	refused := func(name string, err error, reason string) {
		t.Helper()
		var failure *diagnostics.Failure
		if !errors.As(err, &failure) || len(failure.Diagnostics) != 1 || failure.Diagnostics[0].Code != cephPackageSourceUnsupported.Code || !strings.Contains(failure.Diagnostics[0].Message, reason) {
			t.Fatalf("%s: refusal %v does not say %q", name, err, reason)
		}
	}
	if _, err := subscribedRequest(t, subscribedCatalog("node-1", "node-2", "node-3"), nil); err != nil {
		t.Fatalf("an all-subscription cluster refused: %v", err)
	}
	for name, test := range map[string]struct {
		edit   func(api.Value) api.Value
		reason string
	}{
		"no satellite": {func(spec api.Value) api.Value { return spec.WithPath(spec.Get("rhsm").Without("satellite"), "rhsm") }, string(managedos.OriginCDN)},
		"no bundle": {func(spec api.Value) api.Value {
			return spec.WithPath(spec.Get("rhsm", "satellite").Without("trustBundleRef"), "rhsm", "satellite")
		}, "come from the Satellite of a managed registration"},
		"external": {func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("external"), "rhsm", "management")
		}, string(managedos.OriginExternalRegistration)},
	} {
		objects := subscribedCatalog("node-1").Objects()
		for i, object := range objects {
			if object.Kind() == api.Entitlement && object.Name() == "satellite" {
				objects[i] = object.WithSpec(test.edit(object.Spec()))
			}
		}
		_, err := subscribedRequest(t, api.NewCatalog(objects), nil)
		refused(name, err, test.reason)
	}
	for _, root := range []string{"https://satellite.example.test/pulp/./content", "https://satellite.example.test/pulp/%2e%2e/content", `https://satellite.example.test/pulp/a%5Cb`} {
		objects := subscribedCatalog("node-1").Objects()
		for i, object := range objects {
			if object.Kind() == api.Entitlement && object.Name() == "satellite" {
				objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue(root), "rhsm", "satellite", "contentBaseURL"))
			}
		}
		_, err := subscribedRequest(t, api.NewCatalog(objects), nil)
		refused(root, err, "holds a '.', '..' or backslash path segment")
	}
	objects := packageCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.MachineInstallProfile {
			objects[i] = object.WithSpec(object.Spec().WithPath(requestMap("url", requestMap("url", "https://mirror.example.test/rhel")), "installer", "anaconda", "packageSource"))
		}
	}
	_, err := subscribedRequest(t, api.NewCatalog(objects), nil)
	refused("another source", err, string(managedos.OriginNone))
}

func updatedTreeCatalog(policy, management string, satellite bool) api.Catalog {
	objects := subscribedCatalog().Objects()
	for i, object := range objects {
		switch {
		case object.Kind() == api.MachineInstallProfile && object.Name() == "rhel":
			spec := object.Spec().WithPath(api.StringValue("satellite"), "subscription", "entitlementRef")
			if policy != "" {
				spec = spec.WithPath(api.StringValue(policy), "updates", "policy")
			}
			objects[i] = object.WithSpec(spec)
		case object.Kind() == api.Entitlement && object.Name() == "satellite":
			spec := object.Spec().WithPath(api.StringValue("redhatRhel"), "type").WithPath(api.StringValue(management), "rhsm", "management")
			if !satellite {
				spec = spec.WithPath(spec.Get("rhsm").Without("satellite"), "rhsm")
			}
			objects[i] = object.WithSpec(spec)
		}
	}
	return api.NewCatalog(objects)
}

func TestATreeHostItsSatelliteUpdatesTakesItsDependenciesFromThatSatellite(t *testing.T) {
	tree := packageRequest(t)
	for name, test := range map[string]struct {
		catalog   api.Catalog
		provided  bool
		satellite bool
	}{
		"updated by default":     {updatedTreeCatalog("", "managed", true), false, true},
		"updated within release": {updatedTreeCatalog("withinRelease", "managed", true), false, true},
		"not updated":            {updatedTreeCatalog("none", "managed", true), false, false},
		"provided host":          {updatedTreeCatalog("withinRelease", "managed", true), true, true},
	} {
		r, err := subscribedRequest(t, test.catalog, func(r *Request) { r.Hosts[1].Provided = test.provided })
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for i, source := range r.Packages.Sources {
			if !test.satellite || test.provided && i == 1 {
				if source != tree.Packages.Sources[i] {
					t.Fatalf("%s: host %s left its hosted DVD: %+v", name, source.Host, source)
				}
				continue
			}
			if source.Subscription == nil || source.Subscription.Hostname != "satellite.example.test" || source.CertificateRef != "satellite-ca" || source.Media != "" || source.URL != "" || source.Profile != "rhel" {
				t.Fatalf("%s: host %s does not take its dependencies from the Satellite that updated it: %+v", name, source.Host, source)
			}
		}
	}
}

func TestATreeHostUpdatedToItsReleaseNeverLendsItsHostedDVD(t *testing.T) {
	r, err := subscribedRequest(t, updatedTreeCatalog("toRelease", "managed", true), nil)
	if err != nil {
		t.Fatalf("a toRelease tree host its Satellite updates refused: %+v", diagnostics.Of(err))
	}
	for _, source := range r.Packages.Sources {
		if source.Subscription == nil || source.Subscription.Hostname != "satellite.example.test" || source.Media != "" || source.URL != "" {
			t.Fatalf("host %s updated to its release from a Satellite does not take that Satellite: %+v", source.Host, source)
		}
	}
	for name, test := range map[string]struct {
		catalog  api.Catalog
		provided bool
		reason   string
	}{
		"registered to the CDN": {updatedTreeCatalog("toRelease", "managed", false), false, string(managedos.OriginCDN)},
		"external registration": {updatedTreeCatalog("toRelease", "external", true), false, string(managedos.OriginExternalRegistration)},
		"provided host":         {updatedTreeCatalog("toRelease", "managed", true), true, string(managedos.OriginNone)},
	} {
		_, err := subscribedRequest(t, test.catalog, func(r *Request) { r.Hosts[1].Provided = test.provided })
		var failure *diagnostics.Failure
		if !errors.As(err, &failure) || len(failure.Diagnostics) != 1 || failure.Diagnostics[0].Code != cephPackageSourceUnsupported.Code ||
			!strings.Contains(failure.Diagnostics[0].Message, test.reason) ||
			!strings.Contains(failure.Diagnostics[0].Remediation, "set spec.updates.policy to none") {
			t.Fatalf("%s: refusal %v does not say %q", name, err, test.reason)
		}
	}
}

func TestATreeHostUpdatedToTheNewestReleaseNeverLendsItsHostedDVD(t *testing.T) {
	r, err := subscribedRequest(t, updatedTreeCatalog("toLatest", "managed", true), nil)
	if err != nil {
		t.Fatalf("a toLatest tree host its Satellite updates refused: %+v", diagnostics.Of(err))
	}
	for _, source := range r.Packages.Sources {
		if source.Subscription == nil || source.Subscription.Hostname != "satellite.example.test" || source.Media != "" || source.URL != "" {
			t.Fatalf("host %s updated to the newest release from a Satellite does not take that Satellite: %+v", source.Host, source)
		}
	}
	for name, test := range map[string]struct {
		catalog  api.Catalog
		provided bool
		message  string
	}{
		"registered to the CDN": {updatedTreeCatalog("toLatest", "managed", false), false,
			string(managedos.OriginCDN)},
		"external registration": {updatedTreeCatalog("toLatest", "external", true), false,
			string(managedos.OriginExternalRegistration)},
		"provided host": {updatedTreeCatalog("toLatest", "managed", true), true,
			string(managedos.OriginNone)},
	} {
		_, err := subscribedRequest(t, test.catalog, func(r *Request) { r.Hosts[1].Provided = test.provided })
		var failure *diagnostics.Failure
		if !errors.As(err, &failure) || len(failure.Diagnostics) != 1 || failure.Diagnostics[0].Code != cephPackageSourceUnsupported.Code ||
			!strings.Contains(failure.Diagnostics[0].Message, test.message) || !strings.Contains(failure.Diagnostics[0].Remediation, "set spec.updates.policy to none") {
			t.Fatalf("%s: refusal %+v does not say %q", name, diagnostics.Of(err), test.message)
		}
	}
}

func TestSubscriptionSourceBindsWithoutATreeProofAndLendsItsBundle(t *testing.T) {
	r, err := subscribedRequest(t, subscribedCatalog("node-1", "node-2", "node-3"), nil)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := bindPackageSources(lifecycle.Execution{}, r.Packages, packageProofs{})
	if err != nil || !slices.EqualFunc(bound.Sources, r.Packages.Sources, func(a, b PackageSource) bool { return a.Subscription == b.Subscription && a.MediaSHA256 == "" }) {
		t.Fatalf("a subscription source needed or took a tree proof: %v", err)
	}
	for i := range r.Hosts {
		r.Hosts[i].HostKeyRef = "host-key"
	}
	e := withMaterial(executionFor(t, r), r)
	e.Material["satellite-ca"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte("satellite-ca-certificate")})
	for _, host := range r.Hosts {
		request := HostRequest{Version: HostVersion, Cluster: scopeOf(r), Host: host.Name}
		_, files, cleanup, err := hostMaterial(e, request, "apply", dependencyProofs{})
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		index, _ := request.source()
		if !slices.ContainsFunc(files, func(file lifecycle.MaterialFile) bool {
			return file.Secret == "satellite-ca" && file.Part == secrets.CertificatePart && file.Variable == packageCertificateVariable(index)
		}) {
			t.Fatalf("%s: the Satellite CA bundle is not lent as its package certificate", host.Name)
		}
	}
}

func hostBlockRequirements(t *testing.T, catalog api.Catalog, realized ...string) ([]reconciliation.ObjectRef, error) {
	t.Helper()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	objects := catalog.Objects()
	for i := range objects {
		if objects[i].Identity() == cluster.Identity() {
			objects[i] = cluster.WithSpec(cluster.Spec().WithPath(api.StringValue(PinnedTransport), "cephadm", "clusterSSH", "transport"))
		}
	}
	catalog = api.NewCatalog(objects)
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
	var definitions []reconciliation.BlockDefinition
	var requires []reconciliation.ObjectRef
	for _, capability := range []lifecycle.Capability{NewImage(&recordingRunner{}), NewHost(&recordingRunner{})} {
		plan, err := capability.Plan(context.Background(), input)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		for _, definition := range plan.Definitions {
			if definition.Implementation == HostImplementation {
				requires = append(requires, definition.Requires...)
			}
		}
		definitions = append(definitions, plan.Definitions...)
	}
	for _, block := range append([]string{"Machine/node-1", "Machine/node-2", "Machine/node-3"}, realized...) {
		kind, name, _ := strings.Cut(block, "/")
		definitions = append(definitions, reconciliation.BlockDefinition{ID: strings.ToLower(kind) + "-" + name, Description: "synthetic " + name, Stage: reconciliation.StageMachines, Kind: kind, Object: name, Implementation: "synthetic", ContentDigest: strings.Repeat("f", 64), Request: json.RawMessage(`{}`)})
	}
	_, err := familyPlan(reconciliation.Apply, definitions)
	return requires, err
}

func TestAHostBlockWaitsOnlyForTheProfilesThatPublishATree(t *testing.T) {
	tree := reconciliation.ObjectRef{Kind: string(api.MachineInstallProfile), Object: "rhel", Family: machine.TreeFamily}
	subscribed := reconciliation.ObjectRef{Kind: string(api.MachineInstallProfile), Object: "subscribed", Family: machine.TreeFamily}
	for name, test := range map[string]struct {
		catalog  api.Catalog
		realized []string
		tree     bool
	}{
		"every host installs from a subscription": {subscribedCatalog("node-1", "node-2", "node-3"), nil, false},
		"a mixed cluster":                         {subscribedCatalog("node-2"), []string{"MachineInstallProfile/rhel"}, true},
		"a hosted tree its Satellite updates":     {updatedTreeCatalog("withinRelease", "managed", true), []string{"MachineInstallProfile/rhel"}, true},
	} {
		requires, err := hostBlockRequirements(t, test.catalog, test.realized...)
		if err != nil {
			t.Fatalf("%s: the plan refuses: %v", name, diagnostics.Of(err))
		}
		if slices.Contains(requires, subscribed) || slices.Contains(requires, tree) != test.tree {
			t.Fatalf("%s: host blocks require %+v", name, requires)
		}
	}
}

func TestAProvidedHostUpdatedToTheNewestReleaseRefusesTheBootstrapHostedDVD(t *testing.T) {
	latest := func(own string) func(machine, cluster api.Value) (api.Value, api.Value) {
		return func(m, c api.Value) (api.Value, api.Value) {
			m = m.WithPath(requestMap("policy", "toLatest", "release", "9"), "os", "provided", "updates")
			if own != "" {
				m = m.WithPath(api.StringValue(own), "os", "provided", "subscription", "entitlementRef")
			}
			return m, c
		}
	}
	catalog, cluster := tiebreakerCatalog(latest(""))
	r, err := boundTiebreaker(catalog, cluster)
	if err != nil {
		t.Fatal(err)
	}
	_, err = packageSources(catalog, r, "synthetic", "ctx-cccccccccccccccccccccccccccccccc")
	var failure *diagnostics.Failure
	if !errors.As(err, &failure) || len(failure.Diagnostics) != 1 || failure.Diagnostics[0].Code != cephPackageSourceUnsupported.Code ||
		!strings.Contains(failure.Diagnostics[0].Message, "Machine/tie uses MachineInstallProfile/rhel for Ceph package selection and its RHEL package origin is "+string(managedos.OriginNone)) ||
		!strings.Contains(failure.Diagnostics[0].Remediation, "declare its own spec.os.provided.subscription with a managed Satellite") {
		t.Fatalf("a toLatest provided host on the bootstrap hosted DVD: %+v", diagnostics.Of(err))
	}
	catalog, _ = tiebreakerCatalog(latest("tie-satellite"))
	catalog = api.NewCatalog(append(catalog.Objects(), api.NewObject(api.Entitlement, "tie-satellite", api.Value{}, requestMap("type", "redhatRhel", "rhsm", requestMap(
		"management", "managed", "organizationRef", "rhsm-organization", "activationKeyRef", "rhsm-activation-key",
		"satellite", requestMap("hostname", "tie.satellite.example.test", "contentBaseURL", "https://tie.satellite.example.test/pulp/content", "trustBundleRef", "tie-satellite-ca"),
	)))))
	cluster, _ = catalog.Find(api.CephCluster, "example")
	if r, err = boundTiebreaker(catalog, cluster); err != nil {
		t.Fatal(err)
	}
	packages, err := packageSources(catalog, r, "synthetic", "ctx-cccccccccccccccccccccccccccccccc")
	if err != nil {
		t.Fatalf("a toLatest provided host with its own Satellite refused: %+v", diagnostics.Of(err))
	}
	for _, source := range packages.Sources {
		if source.Host == "tie" && (source.Subscription == nil || source.Subscription.Hostname != "tie.satellite.example.test" || source.Media != "") {
			t.Fatalf("the toLatest provided host did not take its own Satellite: %+v", source)
		}
	}
}

func TestHostedDVDPackageSourcesRejectUnprovedOriginsAtPlan(t *testing.T) {
	otherRepo := requestMap("id", "additional-rhel", "baseURL", "https://mirror.example.test/rhel")
	withRepository := func(catalog api.Catalog) api.Catalog {
		objects := catalog.Objects()
		for i, object := range objects {
			if object.Kind() == api.MachineInstallProfile && object.Name() == "rhel" {
				objects[i] = object.WithSpec(object.Spec().WithPath(api.ListValue(otherRepo), "customizations", "repositories", "configure"))
			}
		}
		return api.NewCatalog(objects)
	}
	for _, test := range []struct {
		name    string
		catalog api.Catalog
		origin  managedos.Origin
	}{
		{"CDN", updatedTreeCatalog("withinRelease", "managed", false), managedos.OriginCDN},
		{"external", updatedTreeCatalog("withinRelease", "external", true), managedos.OriginExternalRegistration},
		{"configured repository", withRepository(packageCatalog()), managedos.OriginConfiguredRepository},
		{"managed Satellite and configured repository", withRepository(updatedTreeCatalog("withinRelease", "managed", true)), managedos.OriginMixed},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := subscribedRequest(t, test.catalog, nil)
			got := diagnostics.Of(err)
			if len(got) != 1 || got[0].Code != cephPackageSourceUnsupported.Code ||
				!strings.Contains(got[0].Message, string(test.origin)) || !strings.Contains(got[0].Remediation, "spec.updates.policy to none") {
				t.Fatalf("origin %q produced %+v", test.origin, got)
			}
		})
	}
}

func TestOnlyTheExactFrozenCephRepositoryIsExcludedFromRHELOrigin(t *testing.T) {
	catalog := updatedTreeCatalog("withinRelease", "managed", true)
	for _, test := range []struct {
		name, base, key string
		check           bool
		satellite       bool
	}{
		{"exact Ceph repository with a trailing slash", DefaultPackageRepository + "/", "https://publisher.example.test/key", true, true},
		{"different directory on the same publisher", DefaultPackageRepository + "/different", "https://publisher.example.test/key", true, false},
		{"same URL with any key the profile names", DefaultPackageRepository, "https://publisher.example.test/another-key", true, true},
		{"same URL without GPG verification", DefaultPackageRepository, "https://publisher.example.test/key", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			objects := catalog.Objects()
			for i, object := range objects {
				if object.Kind() == api.MachineInstallProfile && object.Name() == "rhel" {
					repo := requestMap("id", "custom-ceph-repository", "baseURL", test.base, "gpgKeyURL", test.key, "gpgCheck", test.check)
					objects[i] = object.WithSpec(object.Spec().WithPath(api.ListValue(repo), "customizations", "repositories", "configure"))
				}
			}
			r, err := subscribedRequest(t, api.NewCatalog(objects), nil)
			if test.satellite {
				if err != nil || r.Packages.Sources[0].Subscription == nil {
					t.Fatalf("the exact Ceph repository altered the Satellite origin: %v", err)
				}
			} else if got := diagnostics.Of(err); len(got) != 1 || !strings.Contains(got[0].Message, string(managedos.OriginMixed)) {
				t.Fatalf("an unrelated repository went uncounted: %+v", got)
			}
		})
	}
}
