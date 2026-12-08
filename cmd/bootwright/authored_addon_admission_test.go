package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/addons/instance"
	addonpackages "github.com/crmarques/bootwright/internal/addons/packages"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
)

const authoredAddon = `apiVersion: bootwright.io/v1alpha1
kind: ClusterAddon
metadata:
  name: widgets
spec:
  olm:
    namespace:
      name: widgets-operator
    catalogSource:
      name: widgets-catalog
      image: registry.example.test/widgets/catalog:v1
      priority: -200
    subscription:
      package: widgets
      channel: example-channel
      startingCSV: widgets.v0.0.0
    customResources:
      - gate:
          - resourceExists:
              apiVersion: apiextensions.k8s.io/v1
              kind: CustomResourceDefinition
              name: widgets.example.test
        resource:
          apiVersion: example.test/v1
          kind: Widget
          metadata:
            name: widgets
            namespace: widgets-operator
`

func authoredAddonSources(t *testing.T, document string) desiredstate.Sources {
	t.Helper()
	sources := exampleDirectory(t, "lab-sno")
	sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(sources.Roots[0], "widgets.yaml"), []byte(document)))
	return sources
}

func TestPackageCatalogDefaultsUseOwnedBounds(t *testing.T) {
	for _, test := range []struct{ priority, poll, field string }{
		{"100", "1m", "priority"},
		{"-110", "5s", "pollInterval"},
		{"-110", "0", "pollInterval"},
	} {
		t.Run(test.priority+"/"+test.poll, func(t *testing.T) {
			env := serviceEnvironment + fmt.Sprintf(`  defaults:
    ClusterAddonBinding:
      packages:
        fdf:
          subscription:
            catalogSource: {priority: %s, pollInterval: %q}
`, test.priority, test.poll)
			_, _, err := wireCompiler().Compile(t.Context(), controllerInputs(env, serviceHost))
			want := "$.spec.defaults.ClusterAddonBinding.packages.fdf.subscription.catalogSource." + test.field
			assertOneCatalogValueDiagnostic(t, err, want)
		})
	}
}

func TestNonpositiveAuthoredCatalogPollProducesOneDiagnostic(t *testing.T) {
	document := strings.Replace(authoredAddon, "priority: -200", "priority: -200\n      pollInterval: \"0s\"", 1)
	_, _, err := wireCompiler().Compile(t.Context(), authoredAddonSources(t, document))
	assertOneCatalogValueDiagnostic(t, err, "$.spec.olm.catalogSource.pollInterval")
}

func assertOneCatalogValueDiagnostic(t *testing.T, err error, field string) {
	t.Helper()
	var found []diagnostics.Diagnostic
	for _, diagnostic := range diagnostics.Of(err) {
		if diagnostic.Field == field {
			found = append(found, diagnostic)
		}
	}
	if len(found) != 1 || found[0].Code != "api.value" {
		t.Fatalf("diagnostics for %s = %+v, want one api.value (all %v)", field, found, diagnostics.Of(err))
	}
}

func TestAuthoredExecutableAddonAdmission(t *testing.T) {
	t.Parallel()
	if _, _, err := wireCompiler().Compile(context.Background(), authoredAddonSources(t, authoredAddon)); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for _, test := range []struct{ name, from, to, field string }{
		{"reserved namespace", "name: widgets-operator\n    catalog", "name: openshift-operators\n    catalog", "$.spec.olm.namespace.name"},
		{"openshift-prefixed namespace", "name: widgets-operator\n    catalog", "name: openshift-config\n    catalog", "$.spec.olm.namespace.name"},
		{"reserved namespace label", "      name: widgets-operator\n    catalog", "      name: widgets-operator\n      labels: {kubernetes.io/metadata.name: widgets}\n    catalog", "$.spec.olm.namespace.labels"},
		{"catalog priority above redhat-operators", "priority: -200", "priority: 100", "$.spec.olm.catalogSource.priority"},
		{"catalog polled every second", "priority: -200\n", "priority: -200\n      pollInterval: 1s\n", "$.spec.olm.catalogSource.pollInterval"},
		{"default catalog name", "name: widgets-catalog", "name: community-operators", "$.spec.olm.catalogSource.name"},
		{"foreign source namespace", "      package: widgets\n", "      package: widgets\n      sourceNamespace: widgets-operator\n", "$.spec.olm.subscription.sourceNamespace"},
		{"reserved group", "apiVersion: example.test/v1", "apiVersion: operators.coreos.com/v1", "$.spec.olm.customResources[0].resource.apiVersion"},
		{"argoproj group", "apiVersion: example.test/v1", "apiVersion: argoproj.io/v1alpha1", "$.spec.olm.customResources[0].resource.apiVersion"},
		{"lowercase secret", "kind: Widget", "kind: secret", "$.spec.olm.customResources[0].resource.kind"},
		{"other namespace", "namespace: widgets-operator\n", "namespace: elsewhere\n", "$.spec.olm.customResources[0].resource.metadata.namespace"},
		{"missing CRD gate", "name: widgets.example.test", "name: widgets.other.test", "$.spec.olm.customResources[0].gate"},
		{"unknown condition status", "          - resourceExists:", "          - condition: {apiVersion: apps/v1, kind: Deployment, name: x, namespace: widgets-operator, condition: {type: Available, status: Maybe}}\n          - resourceExists:", "$.spec.olm.customResources[0].gate[0].condition.condition.status"},
		{"foreign CSV check", "spec:\n  olm:", "spec:\n  readiness:\n    checks: [{csvSucceeded: {namespace: elsewhere, subscription: widgets}}]\n  olm:", "$.spec.readiness.checks[0].csvSucceeded"},
	} {
		t.Run(test.name, func(t *testing.T) {
			document := strings.Replace(authoredAddon, test.from, test.to, 1)
			if document == authoredAddon {
				t.Fatal("the edit did not apply")
			}
			_, _, err := wireCompiler().Compile(context.Background(), authoredAddonSources(t, document))
			if err == nil {
				t.Fatal("invalid add-on admitted")
			}
			count := 0
			for _, issue := range diagnostics.Of(err) {
				if issue.Field == test.field {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("want one diagnostic at %s, got %v", test.field, diagnostics.Of(err))
			}
		})
	}
}

const authoredAddonBinding = `apiVersion: bootwright.io/v1alpha1
kind: ClusterAddonBinding
metadata:
  name: widgets
spec:
  clusterRef: sno
  addonRefs: [widgets]
`

func TestAuthoredExecutableAddonSelectionAdmission(t *testing.T) {
	t.Parallel()
	compile := func(document, selected string) error {
		sources := authoredAddonSources(t, document)
		binding := strings.Replace(authoredAddonBinding, "addonRefs: [widgets]", "addonRefs: ["+selected+"]", 1)
		sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(sources.Roots[0], "widgets-binding.yaml"), []byte(binding)))
		_, _, err := wireCompiler().Compile(context.Background(), sources)
		return err
	}
	executable := strings.Replace(authoredAddon, "    catalogSource:", "    operatorGroup: {}\n    catalogSource:", 1)
	if err := compile(executable, "widgets"); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	err := compile(strings.Replace(executable, "name: widgets\nspec:", "name: nmstate\nspec:", 1), "nmstate")
	if err == nil {
		t.Fatal("an authored add-on named like a built-in package was selected")
	}
	for _, issue := range diagnostics.Of(err) {
		if issue.Field == "$.spec.addonRefs[0]" && strings.Contains(issue.Message, "ClusterAddon/nmstate has the name of built-in package nmstate") {
			return
		}
	}
	t.Fatal(diagnostics.Of(err))
}

func TestAnAuthoredKubeVirtProviderOrdersTheHostClusterButDoesNotOwnItsAccess(t *testing.T) {
	t.Parallel()
	document := strings.Replace(authoredAddon, "spec:\n  olm:", "spec:\n  provides: [kubevirt]\n  olm:", 1)
	document = strings.Replace(document, "    catalogSource:", "    operatorGroup: {}\n    catalogSource:", 1)
	sources := authoredAddonSources(t, document)
	sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(sources.Roots[0], "widgets-binding.yaml"), []byte(authoredAddonBinding)))
	state, _, err := wireCompiler().Compile(context.Background(), sources)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	requires, provided := kubevirtHostRequirements(addonpackages.Builtin())(state.Effective(), "sno")
	if provided || len(requires) != 1 || requires[0] != (reconciliation.ObjectRef{Kind: instance.Kind, Object: "sno.widgets", Family: "addon-instance"}) {
		t.Fatalf("%v %v", requires, provided)
	}
	if authored := kubevirtAuthoredProviders(addonpackages.Builtin())(state.Effective(), "sno"); !slices.Equal(authored, []string{"widgets"}) {
		t.Fatalf("authored providers %v", authored)
	}
}

func TestAnAuthoredKubeVirtAddOnIsNotAHostedProvidersAccessOwner(t *testing.T) {
	t.Parallel()
	registry := addonpackages.Builtin()
	hostCapability := kubevirt.NewHost(nil, kubevirtHostRequirements(registry)).WithAuthoredProviders(kubevirtAuthoredProviders(registry))
	kubevirtRefusals := func(sources desiredstate.Sources) []string {
		state, _, err := wireCompiler().Compile(context.Background(), sources)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		var reasons []string
		for _, refused := range hostCapability.Unsupported(state) {
			if strings.Contains(refused.Reason, "provides kubevirt") {
				reasons = append(reasons, refused.Reason)
			}
		}
		return reasons
	}
	if reasons := kubevirtRefusals(exampleDirectory(t, "lab-kubevirt-nested")); len(reasons) != 0 {
		t.Fatalf("the built-in package was refused: %v", reasons)
	}
	sources := exampleDirectory(t, "lab-kubevirt-nested")
	for index, file := range sources.Files {
		if filepath.Base(file.Path()) == "binding.yaml" && filepath.Base(filepath.Dir(file.Path())) == "add-ons" {
			bound := strings.Replace(string(file.Bytes()), "\n    kubevirt:\n      subscription:\n        channel: example-channel\n        startingCSV: kubevirt-hyperconverged-operator.v0.0.0\n", "\n  addonRefs: [widgets]\n", 1)
			if bound == string(file.Bytes()) {
				t.Fatal("the binding edit did not apply")
			}
			sources.Files[index] = desiredstate.NewSourceFile(file.Path(), []byte(bound))
		}
	}
	document := strings.Replace(authoredAddon, "spec:\n  olm:", "spec:\n  provides: [kubevirt]\n  olm:", 1)
	document = strings.Replace(document, "    catalogSource:", "    operatorGroup: {}\n    catalogSource:", 1)
	sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(sources.Roots[0], "widgets.yaml"), []byte(document)))
	reasons := kubevirtRefusals(sources)
	if len(reasons) != 1 || !strings.Contains(reasons[0], "ClusterAddon/widgets that provides kubevirt does not") {
		t.Fatalf("an authored provider was not refused by name: %v", reasons)
	}
}
