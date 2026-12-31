package addon_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/yamltext"
)

func step(t testing.TB, r *addon.Run, name string) *definition.Step {
	t.Helper()
	for _, s := range r.Addon.Flow {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("there is no step %s", name)
	return nil
}

// Proves: ADDONS-23
func TestFiles(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	r := w.run()
	files, err := r.Files(step(t, r, "base"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"sample/clusters/west/base/kustomization.yaml": `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - inputs.yaml

components:
  - ../../../common/base
`,
		"sample/clusters/west/base/inputs.yaml": `apiVersion: v1
kind: ConfigMap
metadata:
  name: inputs

  annotations:
    config.kubernetes.io/local-config: "true"

data:
  appsDomain: apps.west.example.test
  channel: stable
`,
		"sample/common/base/settings.yaml": string(w.build["addons/sample/k8s/base/settings.yaml"].Data),
	} {
		if string(files[name]) != want {
			t.Errorf("%s is\n%s", name, files[name])
		}
	}
	if len(files) != 5 {
		t.Errorf("%d files", len(files))
	}
	r.Values["replicas"] = int64(3)
	files, err = r.Files(step(t, r, "instance"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"sample/clusters/west/instance/Chart.yaml": `apiVersion: v2
name: instance
version: 0.0.0

dependencies:
  - name: sample-instance
    version: 0.3.0
    repository: file://../../../common/instance
`,
		"sample/clusters/west/instance/values.yaml": `sample-instance:
  extra: more
  replicas: 3

  target:
    appsDomain: apps.west.example.test
`,
	} {
		if string(files[name]) != want {
			t.Errorf("%s is\n%s", name, files[name])
		}
	}
}

// Proves: ADDONS-24
func TestFilesOfTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	r := w.run()
	own := func(name, text string) {
		w.input["gitops-repos/base/sample/"+name] = &fstest.MapFile{Data: []byte(text)}
	}
	own("clusters/west/instance/Chart.yaml", "apiVersion: v2\nname: mine\nversion: 1.0.0\n\ndependencies:\n  - name: sample-instance\n    version: 0.3.0\n    repository: file://../../../common/instance\n")
	own("clusters/west/instance/values.yaml", "sample-instance:\n  replicas: 7\n\n  target:\n    appsDomain: mine.example.test\n")
	files, err := r.Files(step(t, r, "instance"), nil)
	if err != nil || !strings.Contains(string(files["sample/clusters/west/instance/values.yaml"]), "replicas: 7") || files["sample/common/instance/Chart.yaml"] == nil {
		t.Errorf("%v, %v", files, err)
	}
	w.change("addons/sample/addon.yaml", "valueFrom: replicas", "values:\n              - \"7\"")
	w.mustApply()
	sample := w.api.Get(kube.Ref{APIVersion: "example.test/v1", Kind: "Sample", Namespace: "sample", Name: "sample"})
	if kube.Text(sample, "spec.replicas") != "7" || kube.Text(sample, "spec.host") != "sample.mine.example.test" {
		t.Errorf("got %v", sample["spec"])
	}
}

// Proves: ADDONS-25, ADDONS-27, ENGINE-62
func TestRefusedResults(t *testing.T) {
	t.Parallel()
	settings, instance := "addons/sample/k8s/base/settings.yaml", "addons/sample/k8s/instance/templates/sample.yaml"
	more := func(name, text string) func(*world) {
		return func(w *world) {
			w.build[name] = &fstest.MapFile{Data: append(slices.Clone(w.build[name].Data), "\n---\n"+text...)}
		}
	}
	yaml := func(kind, name, rest string) string {
		return "apiVersion: v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n" + rest
	}
	kustomization := func(field, value string) func(*world) {
		return func(w *world) {
			name := "addons/sample/k8s/base/kustomization.yaml"
			if strings.Contains(string(w.build[name].Data), "\n"+field+":\n") {
				w.change(name, field+":\n", field+":\n  - "+value+"\n")
			} else {
				w.change(name, "resources:\n", field+":\n  - "+value+"\n\nresources:\n")
			}
		}
	}
	outside := func(name string) func(*world) {
		return func(w *world) {
			folder := filepath.Join(w.tools.Work, "outside")
			for name, text := range map[string]string{"kustomization.yaml": "resources: [x.yaml]\n", "x.yaml": yaml("ConfigMap", "x", "  namespace: sample\n")} {
				if err := errors.Join(os.MkdirAll(folder, 0o700), os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600)); err != nil {
					w.t.Error(err)
				}
			}
			kustomization("resources", name)(w)
		}
	}
	var fetched atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetched.Add(1)
		fmt.Fprint(w, yaml("ConfigMap", "x", "  namespace: sample\n"))
	}))
	t.Cleanup(func() {
		web.Close()
		if fetched.Load() > 0 {
			t.Error("a tool reached the network")
		}
	})
	for name, one := range map[string]struct {
		change func(*world)
		code   string
		words  []string
	}{
		"a Secret":                          {more(settings, yaml("Secret", "x", "  namespace: sample\n")), "addons.render", []string{"`base`", "Secret/x in sample"}},
		"a hook":                            {more(instance, yaml("ConfigMap", "x", "  namespace: sample\n  annotations:\n    helm.sh/hook: pre-install\n")), "addons.render", []string{"`instance`", "ConfigMap/x in sample"}},
		"twice":                             {more(instance, yaml("ConfigMap", "extra", "  namespace: sample\n")), "addons.render", []string{"ConfigMap/extra in sample is there twice"}},
		"no namespace":                      {more(instance, yaml("ConfigMap", "x", "")), "addons.render", []string{"ConfigMap/x has no namespace"}},
		"of an own CRD":                     {more(settings, "apiVersion: example.test/v1\nkind: Sample\nmetadata:\n  name: x\n"), "addons.render", []string{"Sample/x has no namespace"}},
		"a list":                            {more(instance, "apiVersion: v1\nkind: List\nitems: []\n"), "addons.render", []string{"`instance`", "no single object"}},
		"a remote base":                     {kustomization("resources", web.URL+"/x.yaml"), "addons.render", []string{"`base`"}},
		"a path outside":                    {kustomization("components", "../instance"), "addons.render", []string{"`base`", "no network"}},
		"a folder of the host":              {outside(`../../../../../outside`), "addons.render", []string{"`base`", "outside of the repository"}},
		"a folder of the host with escapes": {outside(`"\x2e\x2e/\x2e\x2e/\x2e\x2e/\x2e\x2e/\x2e\x2e/outside"`), "addons.render", []string{"`base`", "outside of the repository"}},
		"a folder of the host with escaped slashes": {outside(`"..\x2f..\x2f..\x2f..\x2f..\x2foutside"`), "addons.render", []string{"`base`", "outside of the repository"}},
		"a folder of the host as Base64": {func(w *world) { // `validate` looks only at the first file
			outside("more")(w)
			w.build["addons/sample/k8s/base/more/kustomization.yaml"] = &fstest.MapFile{Data: []byte("resources: [!!binary Li4vLi4vLi4vLi4vLi4vLi4vb3V0c2lkZQ==]\n")}
		}, "addons.render", []string{"`base`", "outside of the repository"}},
		"a remote chart": {func(w *world) {
			w.build["addons/sample/k8s/instance/Chart.yaml"].Data = []byte("apiVersion: v2\nname: sample-instance\nversion: 0.3.0\ndependencies:\n  - name: other\n    version: 1.0.0\n    repository: https://127.0.0.1:1/\n")
		}, "addons.render", []string{"`instance`", "other"}},
		"a plugin": {func(w *world) {
			w.build["addons/sample/k8s/base/plugin.yaml"] = &fstest.MapFile{Data: []byte("apiVersion: x\nkind: X\nmetadata:\n  name: x\n  annotations:\n    config.kubernetes.io/function: |\n      exec:\n        path: /bin/true\n")}
			kustomization("transformers", "plugin.yaml")(w)
		}, "addons.render", []string{"`base`"}},
		"a wrong template":  {more(instance, "{{ fail \"the words of the chart\" }}"), "addons.render", []string{"`instance`", "the words of the chart"}},
		"another namespace": {func(w *world) { limits(w, "sample") }, "engine.not-allowed", []string{"ConfigMap/made-by-the-cluster in platform", "CustomResourceDefinition/samples.example.test", "Namespace/sample"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			one.change(w)
			w.api.Writes = nil
			_, err := w.apply(t.Context())
			wantCode(t, err, one.code, one.words...)
			if len(w.api.Writes) > 0 || w.record.Objects != nil {
				t.Errorf("there was an effect: %v, %v", w.api.Writes, w.record.Objects)
			}
			if fail := err.Error(); strings.Contains(fail, w.tools.Work) {
				t.Errorf("the error names the copy: %s", fail)
			}
		})
	}
}

func limits(w *world, spaces ...string) {
	w.change("input-files/gitrepository-base.yaml", "    admin: true\n",
		"    namespaces:\n      - "+strings.Join(spaces, "\n      - ")+"\n\n    kinds:\n      - group: core\n        kind: ConfigMap\n\n      - group: example.test\n        kind: Sample\n")
}

// Every add-on of the build renders for each step, and every fact and value that it reads is there.
//
// Proves: ADDONS-25, ADDONS-26, ADDONS-27, CLUSTER-ADDONS-21
func TestShippedAddons(t *testing.T) {
	t.Parallel()
	apis := fstest.MapFS{} // whether each descriptor is right is a test of the package definition
	copyTo(t, apis, bootwright.Files, "apis")
	set, err := definition.Load(apis, bootwright.Files)
	if err != nil {
		t.Fatal(err)
	}
	programs := tools(t)
	if len(set.Addons) < 14 {
		t.Errorf("only %d add-ons", len(set.Addons))
	}
	for name, about := range set.Addons {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := shipped(t, set, about, programs)
			given := cases(t, r)
			for _, in := range about.Inputs.Values {
				if r.Values[in.Name] = in.Default; in.Default == nil {
					r.Values[in.Name] = example(in.Schema)
				}
				if value := given[in.Name]; value != nil {
					r.Values[in.Name] = value
				}
			}
			for _, in := range about.Inputs.Secrets {
				r.Inputs[in.Name] = &input.Input{Group: "secrets"}
			}
			for _, s := range about.Flow {
				if s.K8s == nil || s.K8s.Source == "repository" {
					continue
				}
				for _, fact := range s.K8s.Facts {
					if r.Facts[fact] == nil {
						t.Errorf("the test has no fact `%s`", fact)
					}
				}
				value := func(definition.PlacedSecret) (map[string][]byte, error) {
					return map[string][]byte{"ca.crt": []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")}, nil
				}
				objects, err := r.Content(t.Context(), s, value)
				if err != nil || len(objects) == 0 {
					t.Errorf("%s: %d objects, %v", s.Name, len(objects), err)
				}
				for _, o := range objects {
					keepsRules(t, name, o)
				}
				if bridges, _ := r.Values["bridges"].([]any); bridges != nil {
					r.Values["bridges"] = append(bridges, bridges[0])
					_, err := r.Content(t.Context(), s, value)
					wantCode(t, err, "addons.render", "two mappings for the bridge")
				}
			}
		})
	}
}

// shipped gives a run of a shipped add-on that has no values yet.
func shipped(t *testing.T, set *definition.Set, about *definition.Addon, programs addon.Tools) *addon.Run {
	return &addon.Run{Run: &input.Run{Addon: about, Inputs: map[string]*input.Input{}, Target: &input.Object{Kind: set.Kinds[about.Target.Kind], Name: "hub"},
		Binding: &input.Object{Kind: set.Kinds["AddonBinding"], Name: about.Name, Spec: map[string]any{"addon": about.Name, "gitOps": map[string]any{"repositoryRef": "base"}}}},
		Git: &input.Object{Kind: set.Kinds["GitRepository"], Name: "base", Spec: map[string]any{"access": map[string]any{"admin": true}}}, Repository: fstest.MapFS{},
		Values: map[string]any{}, Mark: mark, Cluster: kubetest.Start(t).Connect(t), Tools: programs,
		Facts: map[string]any{"appsDomain": "apps.hub.example.test", "apiURL": "https://api.hub.example.test:6443", "clusterID": "5d2c", "releaseVersion": "4.20.3",
			"kubernetesVersion": "v1.33.2", "kubeSystemUID": "8f1e", "name": "hub"},
		Root: map[string]any{"name": "production", "repository": "https://git.example.test/platform/engines.git", "branch": "main", "path": "clusters/production"}}
}

// cases renders the values in `tests/render.yaml` of an add-on, and compares the objects of the step with those there.
// With `only`, it compares just the objects that are named there as `Kind/name`. With `refused`, the schema of a value or
// the chart must refuse the values, with this text. It gives the values of the first case that is not refused.
//
// Proves: CLUSTER-ADDONS-26, CLUSTER-ADDONS-29, CLUSTER-ADDONS-30, CLUSTER-ADDONS-31, CLUSTER-ADDONS-33, CLUSTER-ADDONS-39,
// CLUSTER-ADDONS-58, CLUSTER-ADDONS-59, CLUSTER-ADDONS-64, DATA-FOUNDATION-24
func cases(t *testing.T, r *addon.Run) (first map[string]any) {
	data, err := fs.ReadFile(r.Addon.Files, "tests/render.yaml")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	docs, err := yamltext.Parse("render.yaml", data)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range docs[0].Root.Value().([]any) {
		one := one.(map[string]any)
		values, refused, wrong := one["values"].(map[string]any), "", 0
		run := *r
		run.Values = map[string]any{}
		for _, in := range r.Addon.Inputs.Values {
			value := values[in.Name]
			if delete(values, in.Name); value == nil {
				value = in.Default
			}
			if value != nil {
				run.Values[in.Name] = in.Schema.Complete(value)
				for _, p := range in.Schema.Check(in.Name, run.Values[in.Name]) {
					refused, wrong = refused+p.Path+": "+p.Message+"\n", wrong+1
				}
			}
		}
		if len(values) > 0 {
			t.Errorf("%s: there are no inputs %v", one["case"], values)
		}
		var objects []kube.Object
		if wrong == 0 {
			if objects, err = run.Content(t.Context(), step(t, r, one["step"].(string)), nil); err != nil {
				refused, wrong = err.Error(), 1
			}
		}
		if want, _ := one["refused"].(string); (want != "") != (wrong > 0) || !strings.Contains(refused, want) {
			t.Errorf("%s: it is refused with %q", one["case"], refused)
			continue
		} else if want != "" {
			continue
		}
		if first == nil {
			first = run.Values
		}
		if only, _ := one["only"].([]any); only != nil {
			objects = slices.DeleteFunc(objects, func(o kube.Object) bool {
				about, _ := o["metadata"].(map[string]any)
				return !slices.Contains(only, any(fmt.Sprintf("%s/%s", o["kind"], about["name"])))
			})
		}
		got, _ := json.MarshalIndent(objects, "", "  ")
		if want, _ := json.MarshalIndent(one["objects"], "", "  "); string(got) != string(want) {
			t.Errorf("%s: got\n%s\nwant\n%s", one["case"], got, want)
		}
	}
	return first
}

// keepsRules looks at an object that an add-on brings.
//
// Proves: CLUSTER-ADDONS-1, CLUSTER-ADDONS-2, CLUSTER-ADDONS-24, CLUSTER-ADDONS-25, PACKAGES-48, HANDOVER-11
func keepsRules(t *testing.T, name string, o kube.Object) {
	spec, _ := o["spec"].(map[string]any)
	want := func(what string, got, wanted any) {
		if g, w := fmt.Sprint(got), fmt.Sprint(wanted); g != w {
			t.Errorf("%s/%s: %s is %s, and not %s", o["kind"], kube.Text(o, "metadata.name"), what, g, w)
		}
	}
	if strings.HasPrefix(kube.Text(o, "apiVersion"), "bootwright.io/") {
		t.Errorf("%s is an object of Bootwright", o["kind"])
	}
	switch o["kind"] {
	case "NodeNetworkConfigurationPolicy": // no interface, no address and no route
		want("its content", spec, map[string]any{"maxUnavailable": 1, "desiredState": map[string]any{"ovn": map[string]any{
			"bridge-mappings": []any{map[string]any{"localnet": "example", "bridge": "example", "state": "present"}}}}})
	case "ClusterUserDefinedNetwork":
		selector, _ := spec["namespaceSelector"].(map[string]any)
		if labels, _ := selector["matchLabels"].(map[string]any); len(labels) == 0 || len(selector) != 1 {
			t.Errorf("%s chooses the namespaces with %v, and not only with labels", kube.Text(o, "metadata.name"), selector)
		}
	case "Namespace":
		if name == "guest-bridge" { // the engine never deletes it
			options := strings.Contains(fmt.Sprint(o["metadata"].(map[string]any)["annotations"]), "/sync-options:Prune=false,Delete=false]")
			want("its protection", options, true)
		}
	}
}

// example gives a value that fits a schema, with every field.
func example(schema *definition.Schema) any {
	switch {
	case schema.Default != nil:
		return schema.Default
	case len(schema.Enum) > 0:
		return schema.Enum[0]
	case schema.Properties != nil:
		all := map[string]any{}
		for name, inner := range schema.Properties {
			all[name] = example(inner)
		}
		return all
	case schema.Items != nil:
		return []any{example(schema.Items)}
	case schema.Additional != nil:
		return map[string]any{"example": example(schema.Additional)}
	case schema.Type == "integer":
		return int64(1)
	case schema.Type == "boolean":
		return true
	case schema.Type == "array":
		return []any{"example"}
	case schema.Type == "object":
		return map[string]any{"example": "example"}
	}
	return "example"
}

func TestCopyStaysPrivate(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.mustApply()
	left, err := os.ReadDir(w.tools.Work)
	if err != nil || len(left) > 0 {
		t.Errorf("%v, %v", left, err)
	}
}

// Kubernetes, Helm and Kustomize read YAML 1.1, also in a key.
//
// Proves: ADDONS-26
func TestParse(t *testing.T) {
	t.Parallel()
	objects, err := addon.Parse([]byte(`# only a comment
---
a: &same
  on: yes
  mode: 0644
b: Off
c: "yes"
d: 2026-01-02
e: 1
f:
  <<: *same
  1: x
---
`))
	if err != nil || len(objects) != 1 {
		t.Fatalf("%v, %v", objects, err)
	}
	data, err := json.Marshal(objects[0])
	if want := `{"a":{"mode":420,"true":true},"b":false,"c":"yes","d":"2026-01-02","e":1,"f":{"1":"x","mode":420,"true":true}}`; err != nil || string(data) != want {
		t.Errorf("got %s, want %s", data, want)
	}
}
