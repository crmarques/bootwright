package renderer

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestOfflineBoundary(t *testing.T) {
	access := api.ProjectAccess{Namespaces: []string{"apps"}, Kinds: []api.ResourceKind{{Group: "core", Kind: "ConfigMap"}}}
	for _, bad := range []string{"https://example.test/tree", "../../../../etc/passwd", "git@example.test:tree", "/tmp/secret"} {
		if err := localReferences("folder/kustomization.yaml", []byte("resources:\n  - "+bad+"\n")); err == nil {
			t.Fatal(bad)
		}
	}
	const content = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: sample\n"
	for _, test := range []struct {
		input string
		ok    bool
	}{{content, true}, {content + "  namespace: another\n", false}, {content + "---\n" + content, false}, {content + "  uid: stolen\n", false}} {
		objects, err := Manifests([]byte(test.input), access)
		if (err == nil) != test.ok {
			t.Fatal(test.input, err)
		}
		if test.ok && objects[0]["metadata"].(map[string]any)["namespace"] != "apps" {
			t.Fatal("default namespace")
		}
	}
}

func TestRenderRequiresNoBootwrightAPI(t *testing.T) {
	admin := true
	access := api.ProjectAccess{Admin: &admin}
	for _, input := range []string{
		"apiVersion: bootwright.io/v1alpha1\nkind: Machine\nmetadata:\n  name: host\n",
		"apiVersion: v1\nkind: List\nmetadata:\n  name: wrapped\n\nitems:\n  - apiVersion: bootwright.io/v1alpha1\n    kind: Machine\n",
		"apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: jobs.tasks.bootwright.io\n\nspec:\n  group: tasks.bootwright.io\n",
		"apiVersion: apiregistration.k8s.io/v1\nkind: APIService\nmetadata:\n  name: v1.bootwright.io\n\nspec:\n  group: bootwright.io\n",
	} {
		if _, err := Manifests([]byte(input), access); err == nil {
			t.Errorf("accepted runtime dependency %s", input)
		}
	}
	const marked = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: native\n\n  annotations:\n    bootwright.io/owner: test\n"
	if _, err := Manifests([]byte(marked), access); err != nil {
		t.Fatal(err)
	}
}

// PACKAGES-5. An administrative grant cannot bypass Secret placement.
func TestNoRenderedSecret(t *testing.T) {
	admin := true
	data := []byte("apiVersion: v1\nkind: Secret\nmetadata:\n  name: sample\n\nstringData:\n  key: synthetic\n")
	if _, err := Manifests(data, api.ProjectAccess{Admin: &admin}); err == nil {
		t.Fatal("accepted a Secret in rendered content")
	}
}
