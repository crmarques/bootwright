package addons

import (
	"reflect"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func fixture(name string) Package {
	return Package{Name: name, Summary: "fixture package", Budget: time.Minute, Render: func(Instance) (Rendered, error) { return Rendered{}, nil }}
}
func packageBinding(name string, configs api.Value) api.Object {
	return obj(api.ClusterAddonBinding, name, m("clusterRef", s("cluster"), "packages", configs))
}
func TestRegistrySelectionDependencyOrderAndPurity(t *testing.T) {
	first := fixture("first")
	first.Provides = []string{"nmstate"}
	second := fixture("second")
	second.RequiresFor = func(Instance) []string { return []string{"nmstate"} }
	last := fixture("last")
	last.Last = true
	registry, err := NewRegistry([]Package{last, second, first})
	if err != nil {
		t.Fatal(err)
	}
	b := packageBinding("binding", m("second", m(), "last", m(), "first", m()))
	b, _ = NormalizePackages(b, registry)
	again, _ := NormalizePackages(b, registry)
	if !b.Value().Equal(again.Value()) {
		t.Fatal("normalization not idempotent")
	}
	selected, issues := Instances(api.NewCatalog([]api.Object{b}), registry)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	names := []string{}
	for _, i := range selected {
		names = append(names, i.Package.Name)
	}
	if !reflect.DeepEqual(names, []string{"first", "second", "last"}) {
		t.Fatal(names)
	}
	if selected[1].Providers[0].Package != "first" {
		t.Fatal(selected[1])
	}
	missing := b.WithSpec(b.Spec().With("packages", b.Spec().Get("packages").Without("first")))
	_, issues = Instances(api.NewCatalog([]api.Object{missing}), registry)
	if len(issues) != 1 || issues[0].Issue.Field != "$.spec.packages.second" || !strings.Contains(issues[0].Issue.Message, "nmstate") {
		t.Fatal(issues)
	}
}
func TestRegistryDuplicateLastAndCycleDiagnostics(t *testing.T) {
	a := fixture("a")
	a.Provides = []string{"nmstate"}
	a.Requires = []string{"metallb"}
	b := fixture("b")
	b.Provides = []string{"metallb"}
	b.Requires = []string{"nmstate"}
	r, err := NewRegistry([]Package{a, b})
	if err != nil {
		t.Fatal(err)
	}
	one := packageBinding("one", m("a", m()))
	two := packageBinding("two", m("b", m()))
	_, issues := Instances(api.NewCatalog([]api.Object{two, one}), r)
	if len(issues) != 1 || issues[0].Binding != "one" || issues[0].Issue.Code != "api.invariant" {
		t.Fatal(issues)
	}
	duplicate := packageBinding("two", m("a", m()))
	_, issues = Instances(api.NewCatalog([]api.Object{duplicate, one}), r)
	if !strings.Contains(issues[0].Issue.Message, "ClusterAddonBinding/one") || issues[0].Binding != "two" {
		t.Fatal(issues)
	}
	if issues[0].Issue.Code != "api.duplicate" || issues[0].Issue.Remediation != "select package a for cluster in one ClusterAddonBinding only" {
		t.Fatal(issues)
	}
	a = fixture("a")
	b = fixture("b")
	a.Last = true
	b.Last = true
	r, _ = NewRegistry([]Package{a, b})
	_, issues = Instances(api.NewCatalog([]api.Object{one, two}), r)
	if len(issues) < 1 || !strings.Contains(issues[0].Issue.Message, "both run last") {
		t.Fatal(issues)
	}
}
func TestSeveralMissingCapabilitiesRemainDistinct(t *testing.T) {
	a := manifestAddon("consumer").WithSpec(m("requires", api.StringList("alpha", "beta")))
	b := obj(api.ClusterAddonBinding, "binding", m("clusterRef", s("cluster"), "addonRefs", api.StringList("consumer")))
	issues := Validate(b, api.NewCatalog([]api.Object{a, b}))
	if len(issues) != 2 {
		t.Fatal(issues)
	}
	seen := map[string]bool{}
	for _, i := range issues {
		if seen[i.Message] || i.Remediation == "" {
			t.Fatal(issues)
		}
		seen[i.Message] = true
		if i.Field != "$.spec.addonRefs[0]" {
			t.Fatal(i)
		}
	}
}
func TestPackageAdmissionIndexedHookAndTimeout(t *testing.T) {
	p := fixture("fixture")
	p.Admit = func(Instance, ClusterFacts) []api.Issue {
		return []api.Issue{{Code: "api.invariant", Field: "items[1]", Message: "invalid item", Remediation: "choose another item"}}
	}
	r, _ := NewRegistry([]Package{p})
	b := packageBinding("binding", m("fixture", m("timeout", s("6h"))))
	issues := ValidateWithRegistry(b, api.NewCatalog([]api.Object{b}), r, ClusterFacts{Name: "cluster"})
	if len(issues) != 2 || issues[1].Field != "$.spec.packages.fixture.items[1]" {
		t.Fatal(issues)
	}
}

func TestRegistryRefusesAnInvalidSummary(t *testing.T) {
	for name, summary := range map[string]string{"empty": "", "overlong": strings.Repeat("x", MaxSummaryBytes+1), "control character": "two\nlines", "escape": "bell\x07"} {
		t.Run(name, func(t *testing.T) {
			p := fixture("alpha")
			p.Summary = summary
			if _, err := NewRegistry([]Package{p}); err == nil {
				t.Fatalf("summary %q admitted", summary)
			}
		})
	}
	p := fixture("alpha")
	p.Summary = strings.Repeat("x", MaxSummaryBytes)
	if _, err := NewRegistry([]Package{p}); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryConformance(t *testing.T) {
	unread := fixture("unread")
	unread.Provides = []string{"no-reader"}
	if _, err := NewRegistry([]Package{unread}); err == nil {
		t.Fatal("unread token admitted")
	}
	last := fixture("last")
	last.Last = true
	last.Provides = []string{"nmstate"}
	if _, err := NewRegistry([]Package{last}); err == nil {
		t.Fatal("last package providing capability admitted")
	}
	provider := fixture("provider")
	provider.Provides = []string{"custom"}
	consumer := fixture("consumer")
	consumer.Requires = []string{"custom"}
	if _, err := NewRegistry([]Package{provider, consumer}); err != nil {
		t.Fatal(err)
	}
}
func TestCycleDiagnosticExcludesBlockedDependents(t *testing.T) {
	a := fixture("a")
	a.Provides = []string{"nmstate"}
	a.Requires = []string{"metallb"}
	b := fixture("b")
	b.Provides = []string{"metallb"}
	b.Requires = []string{"nmstate"}
	downstream := fixture("down")
	downstream.Requires = []string{"nmstate"}
	r, _ := NewRegistry([]Package{a, b, downstream})
	binding := packageBinding("binding", m("a", m(), "b", m(), "down", m()))
	_, issues := Instances(api.NewCatalog([]api.Object{binding}), r)
	if len(issues) != 1 || strings.Contains(issues[0].Issue.Message, "down") {
		t.Fatal(issues)
	}
}

func TestRegistryDynamicReaderExamplesAndDuplicateOLMPackage(t *testing.T) {
	provider := fixture("provider")
	provider.Provides = []string{"conditional"}
	consumer := fixture("consumer")
	consumer.RequiresFor = func(i Instance) []string {
		if i.Config.Get("enabled").Bool() {
			return []string{"conditional"}
		}
		return nil
	}
	if _, err := NewRegistry([]Package{provider, consumer}); err == nil {
		t.Fatal("unproved dynamic reader admitted")
	}
	r, err := NewRegistryWithExamples([]Package{provider, consumer}, map[string][]api.Value{"consumer": {m("enabled", api.BoolValue(true))}})
	if err != nil {
		t.Fatal(err)
	}
	unread := fixture("unread")
	unread.Provides = []string{"unrelated"}
	if _, err := NewRegistryWithExamples([]Package{provider, consumer, unread}, map[string][]api.Value{"consumer": {m("enabled", api.BoolValue(true))}}); err == nil {
		t.Fatal("unrelated unread token admitted")
	}
	b := packageBinding("binding", m("consumer", m("enabled", api.BoolValue(true)), "provider", m()))
	instances, issues := Instances(api.NewCatalog([]api.Object{b}), r)
	if len(issues) != 0 || len(instances) != 2 || instances[0].Package.Name != "provider" {
		t.Fatal(instances, issues)
	}
	b = b.WithSpec(b.Spec().With("packages", b.Spec().Get("packages").Without("provider")))
	_, issues = Instances(api.NewCatalog([]api.Object{b}), r)
	if len(issues) != 1 || !strings.Contains(issues[0].Issue.Message, "conditional") {
		t.Fatal(issues)
	}
	a := fixture("a")
	a.OLM = &OLM{Namespace: "namespace-a", Package: "same-operator"}
	bPackage := fixture("b")
	bPackage.OLM = &OLM{Namespace: "namespace-b", Package: "same-operator"}
	if _, err := NewRegistry([]Package{a, bPackage}); err == nil {
		t.Fatal("duplicate OLM package admitted")
	}
}

func orderingBinding(name, cluster string, packages api.Value, after ...string) api.Object {
	spec := m("clusterRef", s(cluster), "packages", packages)
	if len(after) > 0 {
		spec = spec.With("afterRefs", api.StringList(after...))
	}
	return obj(api.ClusterAddonBinding, name, spec)
}

func TestAuthoredAfterRefsOrderInstancesBesideDerivedEdges(t *testing.T) {
	r, err := NewRegistry([]Package{fixture("alpha"), fixture("beta"), fixture("gamma")})
	if err != nil {
		t.Fatal(err)
	}
	first := orderingBinding("a-first", "cluster", m("beta", m()), "b-second")
	second := orderingBinding("b-second", "cluster", m("alpha", m(), "gamma", m()))
	selected, issues := Instances(api.NewCatalog([]api.Object{first, second}), r)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	names := []string{}
	for _, i := range selected {
		names = append(names, i.Package.Name)
	}
	if !reflect.DeepEqual(names, []string{"alpha", "gamma", "beta"}) {
		t.Fatal(names)
	}
	providers := selected[2].Providers
	if !reflect.DeepEqual(providers, []Provider{{Binding: "b-second", Package: "alpha"}, {Binding: "b-second", Package: "gamma"}}) {
		t.Fatal(providers)
	}
}

func TestAuthoredAfterRefsRefuseCyclesAndOtherClusters(t *testing.T) {
	last := fixture("last")
	last.Last = true
	r, err := NewRegistry([]Package{fixture("alpha"), fixture("beta"), last})
	if err != nil {
		t.Fatal(err)
	}
	self := orderingBinding("one", "cluster", m("alpha", m()), "one")
	_, issues := Instances(api.NewCatalog([]api.Object{self}), r)
	if len(issues) != 1 || issues[0].Binding != "one" || issues[0].Issue.Field != "$.spec.afterRefs[0]" || issues[0].Issue.Message != "spec.afterRefs of the bindings of OpenShiftCluster/cluster form a cycle through ClusterAddonBinding/one" {
		t.Fatal(issues)
	}
	one := orderingBinding("one", "cluster", m("alpha", m()), "two")
	two := orderingBinding("two", "cluster", m("beta", m()), "one")
	_, issues = Instances(api.NewCatalog([]api.Object{two, one}), r)
	if len(issues) != 1 || issues[0].Binding != "one" || issues[0].Issue.Code != "api.invariant" || !strings.Contains(issues[0].Issue.Message, "through ClusterAddonBinding/one, ClusterAddonBinding/two") {
		t.Fatal(issues)
	}
	before := orderingBinding("one", "cluster", m("alpha", m()), "two")
	closing := orderingBinding("two", "cluster", m("last", m()))
	_, issues = Instances(api.NewCatalog([]api.Object{before, closing}), r)
	if len(issues) != 1 || issues[0].Binding != "one" || issues[0].Issue.Field != "$.spec.afterRefs[0]" || issues[0].Issue.Message != "ordering of the packages and add-ons selected for OpenShiftCluster/cluster forms a cycle through package alpha, package last once spec.afterRefs applies" {
		t.Fatal(issues)
	}
	elsewhere := orderingBinding("two", "other", m("beta", m()))
	crossing, _ := NormalizePackages(orderingBinding("one", "cluster", m("alpha", m()), "two"), r)
	catalog := api.NewCatalog([]api.Object{crossing, elsewhere})
	if _, issues := Instances(catalog, r); len(issues) != 0 {
		t.Fatal(issues)
	}
	refused := ValidateWithRegistry(crossing, catalog, r, ClusterFacts{Name: "cluster"})
	if len(refused) != 1 || refused[0].Code != "api.invariant" || refused[0].Field != "$.spec.afterRefs[0]" || refused[0].Message != "spec.afterRefs names ClusterAddonBinding/two, which binds OpenShiftCluster/other, not OpenShiftCluster/cluster" || refused[0].Remediation == "" {
		t.Fatal(refused)
	}
}

func TestBothCatalogPathsRefuseTheSameBounds(t *testing.T) {
	p := fixture("fixture")
	p.OLM = &OLM{Namespace: "fixture-operators", Package: "fixture-operator", Approval: Exact}
	registry, err := NewRegistry([]Package{p})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ priority, poll, field string }{
		{"-100", "1m", ".priority"},
		{"0", "1m", ".priority"},
		{"100", "1m", ".priority"},
		{"2147483648", "1m", ".priority"},
		{"-2147483649", "1m", ".priority"},
		{"-110", "5s", ".pollInterval"},
		{"-101", "1m", ""},
		{"-2147483648", "2m", ""},
	} {
		t.Run(test.priority+"/"+test.poll, func(t *testing.T) {
			catalog := m("name", s("independent-operators"), "priority", api.IntegerValue(test.priority), "pollInterval", s(test.poll))
			subscription := m("source", s("independent-operators"), "sourceNamespace", s("openshift-marketplace"))
			addon := obj(api.ClusterAddon, "fixture-addon", m("olm", m("namespace", m("name", s("fixture-operators")),
				"catalogSource", catalog, "subscription", subscription)))
			binding := packageBinding("fixture", m("fixture", m("timeout", s("30m"), "subscription", subscription.With("catalogSource", catalog))))
			authored := ValidatePartial(addon, api.NewCatalog(nil))
			packaged := ValidatePackages(binding, api.NewCatalog([]api.Object{binding}), registry, ClusterFacts{Name: "cluster"})

			message := ""
			for _, path := range []struct {
				base   string
				issues []api.Issue
			}{
				{"$.spec.olm.catalogSource", authored},
				{"$.spec.packages.fixture.subscription.catalogSource", packaged},
			} {
				var found []api.Issue
				for _, issue := range path.issues {
					if strings.HasPrefix(issue.Field, path.base) {
						found = append(found, issue)
					}
				}
				if test.field == "" {
					if len(found) != 0 {
						t.Errorf("%s rejected admitted catalog bounds: %+v", path.base, found)
					}
					continue
				}
				if len(found) != 1 || found[0].Code != "api.value" || found[0].Field != path.base+test.field {
					t.Errorf("%s catalog refusal = %+v", path.base, found)
					continue
				}
				if message != "" && message != found[0].Message {
					t.Errorf("catalog paths reported different messages: %q and %q", message, found[0].Message)
				}
				message = found[0].Message
			}
		})
	}
}
