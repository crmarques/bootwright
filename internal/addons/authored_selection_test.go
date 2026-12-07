package addons

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func authoredBinding(name string, addons []string, packages api.Value) api.Object {
	fields := []any{"clusterRef", s("cluster"), "addonRefs", api.StringList(addons...)}
	if packages.Present() {
		fields = append(fields, "packages", packages)
	}
	return obj(api.ClusterAddonBinding, name, m(fields...))
}

func olmPackage(name, namespace, olmPackage string) Package {
	p := olmFixture(name, Exact, "")
	p.OLM.Namespace, p.OLM.Package = namespace, olmPackage
	return p
}

func authoredWith(t *testing.T, name string, edit func(api.Value) api.Value) api.Object {
	return authoredDefinition(t, name, func(spec api.Value) api.Value {
		if edit == nil {
			return spec
		}
		return edit(spec)
	})
}

func TestAnAuthoredProviderOrdersInstancesByCapability(t *testing.T) {
	consumer := fixture("consumer")
	consumer.RequiresFor = func(Instance) []string { return []string{"nmstate"} }
	r := mustRegistry(t, consumer)
	provider := authoredWith(t, "netw", func(spec api.Value) api.Value { return spec.With("provides", api.StringList("nmstate")) })
	inert := manifestAddon("inert")
	binding := authoredBinding("binding", []string{"inert", "netw"}, m("consumer", m()))
	selected, issues := Instances(api.NewCatalog([]api.Object{binding, provider, inert}), r)
	if len(issues) != 0 || len(selected) != 2 {
		t.Fatal(selected, issues)
	}
	if selected[0].Package.Name != "netw" || selected[0].Package.Descriptor == "" || selected[0].Instance.Cluster != "cluster" || selected[0].Instance.Binding != "binding" || selected[0].Instance.Config.Get("subscription", "startingCSV").Text() != "example.v1.0.0" {
		t.Fatalf("%+v", selected[0])
	}
	if selected[1].Package.Name != "consumer" || !reflect.DeepEqual(selected[1].Providers, []Provider{{Binding: "binding", Package: "netw"}}) {
		t.Fatalf("%+v", selected[1])
	}
	requiring := authoredWith(t, "needs", func(spec api.Value) api.Value { return spec.With("requires", api.StringList("nmstate")) })
	selected, issues = Instances(api.NewCatalog([]api.Object{authoredBinding("binding", []string{"needs"}, api.Value{}), requiring, provider}), r)
	if len(selected) != 1 || len(issues) != 1 || issues[0].Issue.Field != "$.spec.addonRefs[0]" {
		t.Fatalf("%+v %+v", selected, issues)
	}
}

func TestNonExecutableAuthoredMembersKeepTheirAddonProviderAndNoInstance(t *testing.T) {
	consumer := fixture("consumer")
	consumer.RequiresFor = func(Instance) []string { return []string{"nmstate"} }
	inert := obj(api.ClusterAddon, "inert", m("manifestSet", m("manifests", manifests("manifests/a.yaml")), "provides", api.StringList("nmstate")))
	selected, issues := Instances(api.NewCatalog([]api.Object{authoredBinding("binding", []string{"inert"}, m("consumer", m())), inert}), mustRegistry(t, consumer))
	if len(issues) != 0 || len(selected) != 1 || !reflect.DeepEqual(selected[0].Providers, []Provider{{Binding: "binding", Addon: "inert"}}) {
		t.Fatalf("%+v %+v", selected, issues)
	}
}

func TestAnAuthoredAddOnNamedLikeABuiltInPackageIsRefusedAtItsSelectingEntry(t *testing.T) {
	r := mustRegistry(t, fixture("example"))
	catalog := api.NewCatalog([]api.Object{authoredBinding("binding", []string{"example"}, api.Value{}), authoredWith(t, "example", nil)})
	selected, issues := Instances(catalog, r)
	if len(selected) != 0 || len(issues) != 1 {
		t.Fatalf("%+v %+v", selected, issues)
	}
	want := SelectionIssue{Binding: "binding", Issue: api.Issue{Code: "api.invariant", Field: "$.spec.addonRefs[0]", Message: "ClusterAddon/example has the name of built-in package example", Remediation: "rename ClusterAddon/example; bootwright catalog add-ons list names the built-in packages"}}
	if issues[0] != want {
		t.Fatalf("%+v", issues[0])
	}
	if issues := ValidateWithRegistry(authoredBinding("binding", []string{"example"}, api.Value{}), catalog, r, ClusterFacts{Name: "cluster"}); !hasIssue(issues, "api.invariant", "spec.addonRefs[0]") {
		t.Fatal(issues)
	}
	if _, issues := Instances(catalog, mustRegistry(t, fixture("other"))); len(issues) != 0 {
		t.Fatal(issues)
	}
}

func TestAnAuthoredAddOnSharesNoNamespacePackageOrCatalogOnItsCluster(t *testing.T) {
	builtinConfig := func(catalog string) api.Value {
		if catalog == "" {
			return m()
		}
		return m("subscription", m("catalogSource", m("name", s(catalog))))
	}
	for name, test := range map[string]struct {
		pkg     Package
		config  api.Value
		message string
		remedy  string
	}{
		"namespace": {olmPackage("other", "example-operator", "other"), m(), "ClusterAddon/example uses namespace example-operator, which package other also uses on OpenShiftCluster/cluster", "set olm.namespace.name of ClusterAddon/example to a namespace that no other package or add-on selected for the cluster uses"},
		"placement": {func() Package {
			p := olmPackage("other", "other-ns", "other")
			p.PlacementNamespaces = []string{"example-operator"}
			return p
		}(), m(), "ClusterAddon/example uses namespace example-operator, which package other also uses on OpenShiftCluster/cluster", "set olm.namespace.name of ClusterAddon/example to a namespace that no other package or add-on selected for the cluster uses"},
		"package": {olmPackage("other", "other-ns", "example"), m(), "ClusterAddon/example uses OLM package example, which package other also uses on OpenShiftCluster/cluster", "select one of ClusterAddon/example and package other for the cluster, because OLM package example installs once"},
		"catalog": {olmPackage("other", "other-ns", "other"), builtinConfig("example-catalog"), "ClusterAddon/example uses CatalogSource example-catalog, which package other also uses on OpenShiftCluster/cluster", "set olm.catalogSource.name of ClusterAddon/example to a CatalogSource name that no other package or add-on selected for the cluster uses"},
	} {
		t.Run(name, func(t *testing.T) {
			r := mustRegistry(t, test.pkg)
			catalog := api.NewCatalog([]api.Object{
				authoredBinding("binding", []string{"example"}, api.Value{}),
				packageBinding("before", m("other", test.config)),
				authoredWith(t, "example", nil),
			})
			_, issues := Instances(catalog, r)
			if len(issues) != 1 || issues[0].Binding != "binding" || issues[0].Issue.Code != "api.invariant" || issues[0].Issue.Field != "$.spec.addonRefs[0]" || issues[0].Issue.Message != test.message || issues[0].Issue.Remediation != test.remedy {
				t.Fatalf("%+v", issues)
			}
		})
	}
	r := mustRegistry(t, olmPackage("other", "other-ns", "other"))
	if _, issues := Instances(api.NewCatalog([]api.Object{authoredBinding("binding", []string{"example"}, m("other", m())), authoredWith(t, "example", nil)}), r); len(issues) != 0 {
		t.Fatal(issues)
	}
}

func TestTwoAuthoredAddOnsReportASharedIdentityOnTheLaterOne(t *testing.T) {
	first, second := authoredWith(t, "first", nil), authoredWith(t, "second", nil)
	catalog := api.NewCatalog([]api.Object{authoredBinding("binding", []string{"first", "second"}, api.Value{}), first, second})
	_, issues := Instances(catalog, mustRegistry(t, fixture("builtin")))
	fields := []string{}
	for _, issue := range issues {
		fields = append(fields, issue.Issue.Field+" "+issue.Issue.Message)
	}
	want := []string{
		"$.spec.addonRefs[1] ClusterAddon/second uses namespace example-operator, which ClusterAddon/first also uses on OpenShiftCluster/cluster",
		"$.spec.addonRefs[1] ClusterAddon/second uses OLM package example, which ClusterAddon/first also uses on OpenShiftCluster/cluster",
		"$.spec.addonRefs[1] ClusterAddon/second uses CatalogSource example-catalog, which ClusterAddon/first also uses on OpenShiftCluster/cluster",
	}
	if !slices.Equal(fields, want) {
		t.Fatalf("%q", fields)
	}
	for _, issue := range issues {
		if strings.Contains(issue.Issue.Message, "first uses") {
			t.Fatal("the earlier member reported the shared identity too")
		}
	}
}

func subscribeOnly(t *testing.T, name, source string) api.Object {
	return authoredWith(t, name, func(spec api.Value) api.Value {
		olm := spec.Get("olm").Without("catalogSource")
		olm = olm.WithPath(s(name+"-operator"), "namespace", "name").WithPath(s(name), "subscription", "package")
		olm = olm.WithPath(s(source), "subscription", "source").WithPath(s("openshift-marketplace"), "subscription", "sourceNamespace")
		return spec.With("olm", olm)
	})
}

func TestACatalogCollisionIsReportedOnTheLaterAddOnWhicheverSideOnlySubscribes(t *testing.T) {
	owner := authoredWith(t, "alpha", nil)
	later := subscribeOnly(t, "beta", "example-catalog")
	_, issues := Instances(api.NewCatalog([]api.Object{authoredBinding("binding", []string{"alpha", "beta"}, api.Value{}), owner, later}), mustRegistry(t, fixture("builtin")))
	if len(issues) != 1 || issues[0].Issue.Field != "$.spec.addonRefs[1]" || issues[0].Issue.Message != "ClusterAddon/beta uses CatalogSource example-catalog, which ClusterAddon/alpha also uses on OpenShiftCluster/cluster" || issues[0].Issue.Remediation != "set olm.subscription.source of ClusterAddon/beta to a catalog that no other add-on selected for the cluster owns" {
		t.Fatalf("subscribe-only after the owner: %+v", issues)
	}
	earlier := subscribeOnly(t, "alpha", "example-catalog")
	later = authoredWith(t, "beta", func(spec api.Value) api.Value {
		return spec.WithPath(s("beta-operator"), "olm", "namespace", "name").WithPath(s("beta"), "olm", "subscription", "package")
	})
	_, issues = Instances(api.NewCatalog([]api.Object{authoredBinding("binding", []string{"alpha", "beta"}, api.Value{}), earlier, later}), mustRegistry(t, fixture("builtin")))
	if len(issues) != 1 || issues[0].Issue.Field != "$.spec.addonRefs[1]" || issues[0].Issue.Message != "ClusterAddon/beta uses CatalogSource example-catalog, which ClusterAddon/alpha also uses on OpenShiftCluster/cluster" || !strings.Contains(issues[0].Issue.Remediation, "olm.catalogSource.name of ClusterAddon/beta") {
		t.Fatalf("owner after the subscribe-only: %+v", issues)
	}
	unrelated := subscribeOnly(t, "gamma", "redhat-operators")
	if _, issues := Instances(api.NewCatalog([]api.Object{authoredBinding("binding", []string{"alpha", "gamma"}, api.Value{}), owner, unrelated}), mustRegistry(t, fixture("builtin"))); len(issues) != 0 {
		t.Fatal(issues)
	}
}

func TestAShadowingAddOnIsReportedAtTheProfileEntryThatSelectsIt(t *testing.T) {
	profile := obj(api.ClusterAddonProfile, "profile", m("addonRefs", api.StringList("example")))
	binding := obj(api.ClusterAddonBinding, "binding", m("clusterRef", s("cluster"), "profileRefs", api.StringList("profile")))
	_, issues := Instances(api.NewCatalog([]api.Object{binding, profile, authoredWith(t, "example", nil)}), mustRegistry(t, fixture("example")))
	if len(issues) != 1 || issues[0].Issue.Field != "$.spec.profileRefs[0]" || issues[0].Issue.Message != "ClusterAddon/example has the name of built-in package example" {
		t.Fatalf("%+v", issues)
	}
}

func TestTwoBuiltInsOnOneOwnedCatalogSourceRefuse(t *testing.T) {
	registry := mustRegistry(t, olmPackage("alpha", "alpha-ns", "operator-alpha"), olmPackage("bravo", "bravo-ns", "operator-bravo"))
	owned := m("subscription", m("source", s("mirror-index"), "catalogSource", m("name", s("mirror-index"))))
	earlier := packageBinding("a", m("alpha", owned))
	later := packageBinding("b", m("bravo", owned))
	_, issues := Instances(api.NewCatalog([]api.Object{later, earlier}), registry)
	if len(issues) != 1 || issues[0].Binding != "b" || issues[0].Issue.Code != "api.invariant" ||
		issues[0].Issue.Field != "$.spec.packages.bravo" ||
		issues[0].Issue.Message != "package bravo uses CatalogSource mirror-index, which package alpha also uses on OpenShiftCluster/cluster" ||
		!strings.Contains(issues[0].Issue.Remediation, "spec.packages.bravo.subscription.catalogSource.name of ClusterAddonBinding/b") {
		t.Fatalf("the later owner was not identified: %+v", issues)
	}
}

func TestABuiltInWithoutOLMIsCompared(t *testing.T) {
	plain := fixture("bravo")
	plain.PlacementNamespaces = []string{"shared"}
	registry := mustRegistry(t, olmPackage("alpha", "shared", "operator-alpha"), plain)
	config := m("subscription", m("source", s("mirror-index"), "catalogSource", m("name", s("mirror-index"))))
	binding := packageBinding("binding", m("alpha", config, "bravo", config))
	_, issues := Instances(api.NewCatalog([]api.Object{binding}), registry)
	if len(issues) != 1 || issues[0].Issue.Field != "$.spec.packages.bravo" ||
		issues[0].Issue.Message != "package bravo uses namespace shared, which package alpha also uses on OpenShiftCluster/cluster" {
		t.Fatalf("placement namespace collision = %+v", issues)
	}
}

func TestRepeatedSelectionsReportOnlyOneCatalogConflict(t *testing.T) {
	registry := mustRegistry(t, olmPackage("alpha", "alpha-ns", "operator-alpha"), olmPackage("bravo", "bravo-ns", "operator-bravo"))
	owned := m("subscription", m("source", s("mirror-index"), "catalogSource", m("name", s("mirror-index"))))
	first := packageBinding("a", m("alpha", owned, "bravo", owned))
	repeated := packageBinding("b", m("alpha", owned, "bravo", owned))
	_, issues := Instances(api.NewCatalog([]api.Object{repeated, first}), registry)
	if len(issues) != 3 || issues[0].Issue.Code != "api.duplicate" || issues[1].Issue.Code != "api.duplicate" ||
		issues[2].Binding != "a" || issues[2].Issue.Field != "$.spec.packages.bravo" || issues[2].Issue.Code != "api.invariant" {
		t.Fatalf("expected two duplicate selections and one catalog conflict: %+v", issues)
	}
}

func TestOneCatalogNameOnTwoClustersIsAdmitted(t *testing.T) {
	registry := mustRegistry(t, olmPackage("alpha", "alpha-ns", "operator-alpha"))
	owned := m("subscription", m("source", s("mirror-index"), "catalogSource", m("name", s("mirror-index"))))
	first := packageBinding("a", m("alpha", owned))
	second := packageBinding("b", m("alpha", owned))
	second = second.WithSpec(second.Spec().With("clusterRef", s("other")))
	instances, issues := Instances(api.NewCatalog([]api.Object{first, second}), registry)
	if len(issues) != 0 || len(instances) != 2 {
		t.Fatalf("cross-cluster catalog names yielded %d instances and %+v", len(instances), issues)
	}
}

func TestASecondBuiltInCanSubscribeToAnOwnedCatalog(t *testing.T) {
	registry := mustRegistry(t, olmPackage("alpha", "alpha-ns", "operator-alpha"), olmPackage("bravo", "bravo-ns", "operator-bravo"))
	owned := m("subscription", m("source", s("mirror-index"), "catalogSource", m("name", s("mirror-index"))))
	subscriber := m("subscription", m("source", s("mirror-index")))
	binding := packageBinding("binding", m("alpha", owned, "bravo", subscriber))
	instances, issues := Instances(api.NewCatalog([]api.Object{binding}), registry)
	if len(issues) != 0 || len(instances) != 2 {
		t.Fatalf("one built-in catalog owner and subscriber yielded %d instances and %+v", len(instances), issues)
	}
}
