package addon_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
)

const sampleObjects = "ConfigMap/extra in sample, ConfigMap/made-by-the-cluster in platform, ConfigMap/settings in sample, " +
	"CustomResourceDefinition/samples.example.test, Namespace/platform, Namespace/sample, Sample/sample in sample, Secret/login in sample, Secret/token in sample"

func wantCode(t testing.TB, err error, code string, words ...string) {
	t.Helper()
	if fail.Code(err) != code {
		t.Fatalf("got %v, want the code %s", err, code)
	}
	text := err.Error()
	for _, e := range fail.All(err) {
		text += strings.Join(e.Detail, "\n")
	}
	for _, word := range words {
		if !strings.Contains(text, word) {
			t.Errorf("%q does not say %q", text, word)
		}
	}
}

// Proves: ADDONS-26, ADDONS-28, ADDONS-29, ADDONS-30, ADDONS-31, ADDONS-32, ADDONS-34, ADDONS-35, ADDONS-36, ADDONS-38
func TestApply(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	outputs := w.mustApply()
	if fmt.Sprint(outputs) != "map[address:192.0.2.1 channel:stable]" {
		t.Errorf("outputs: %v", outputs)
	}
	if got := names(w.state()); got != sampleObjects {
		t.Errorf("objects: %s", got)
	}
	w.checkRecord(true)
	want := []string{"apply Namespace/sample", "apply Secret/login in sample",
		"apply Namespace/sample", "apply CustomResourceDefinition/samples.example.test", "apply ConfigMap/settings in sample", "apply ConfigMap/made-by-the-cluster in platform",
		"apply Namespace/sample", "apply Secret/token in sample", "apply ConfigMap/extra in sample", "apply Sample/sample in sample"}
	slices.Sort(want[4:6])
	got := slices.Clone(w.api.Writes)
	slices.Sort(got[4:6])
	if !slices.Equal(got, want) {
		t.Errorf("writes:\n%s", strings.Join(got, "\n"))
	}
	ref := func(kind, name string) kube.Ref {
		return kube.Ref{APIVersion: "v1", Kind: kind, Namespace: "sample", Name: name}
	}
	for name, want := range map[string]string{"login": "kubernetes.io/basic-auth map[password:c2VjcmV0LXdvcmQ= username:c29tZWJvZHk=]", "token": "Opaque map[renamed:c2VjcmV0LXRva2Vu]"} {
		o := w.api.Get(ref("Secret", name))
		if got := fmt.Sprint(o["type"], " ", o["data"]); got != want || fmt.Sprint(w.api.Owners(ref("Secret", name))) != "[bootwright]" {
			t.Errorf("the Secret %s is %s", name, got)
		}
	}
	settings, made := w.api.Get(ref("ConfigMap", "settings")), w.api.Get(kube.Ref{Kind: "ConfigMap", Namespace: "platform", Name: "made-by-the-cluster"})
	if labels := settings["metadata"].(map[string]any)["labels"]; fmt.Sprint(labels) != fmt.Sprint(map[string]any{call.OwnerLabelName: call.OwnerLabel(mark)}) {
		t.Errorf("labels %v", labels)
	}
	if fmt.Sprint(settings["data"], w.api.Owners(ref("ConfigMap", "settings"))) != "map[channel:stable] [demo-engine]" {
		t.Errorf("settings: %v", settings)
	}
	if fmt.Sprint(made["data"], made["metadata"].(map[string]any)["labels"]) != "map[domain:apps.west.example.test own:1] <nil>" {
		t.Errorf("the object of the cluster: %v", made)
	}
	sample := w.api.Get(kube.Ref{APIVersion: "example.test/v1", Kind: "Sample", Namespace: "sample", Name: "sample"})
	if got := fmt.Sprint(sample["spec"]); got != "map[host:sample.apps.west.example.test release:sample-instance replicas:2 served:true version:v1.34.2]" {
		t.Errorf("the chart gets %s", got)
	}

	// Again, with nothing to change.
	before := w.state()
	w.mustApply()
	w.checkRecord(true)
	if !maps.Equal(before, w.state()) {
		t.Error("the second run changed something")
	}
}

// Proves: ADDONS-34, ADDONS-41
func TestInterruptAnywhere(t *testing.T) {
	t.Parallel()
	whole := newWorld(t)
	whole.mustApply()
	want, effects := whole.state(), whole.effects
	if effects < 20 {
		t.Fatalf("only %d effects", effects)
	}
	for n := 1; n <= effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.cutRun(n, w.apply)
			w.checkRecord(false)
			if n%2 == 0 { // the second try is cut too
				w.cutRun(n/2, w.apply)
				w.checkRecord(false)
			}
			w.mustApply()
			w.checkRecord(true)
			if !maps.Equal(want, w.state()) {
				t.Errorf("the cluster ends with %s", names(w.state()))
			}
		})
	}
}

// The second try has other content: an object less, one with another name, and one in another step.
//
// Proves: ADDONS-41
func TestNewContent(t *testing.T) {
	t.Parallel()
	changed := func(w *world) *world {
		w.change("input-files/addon-sample.yaml", "      extra: more\n", "")
		w.change("addons/sample/k8s/base/settings.yaml", "name: settings", "name: renamed")
		w.change("addons/sample/k8s/base/kustomization.yaml", "name: settings", "name: renamed")
		w.change("addons/sample/addon.yaml", "name: settings", "name: renamed")
		w.change("addons/sample/addon.yaml", "    - name: token\n      secrets", "    - name: other-token\n      secrets")
		return w
	}
	fresh := changed(newWorld(t))
	fresh.mustApply()
	want := fresh.state()
	for n := range 13 { // the deletions come first, and what follows is no other than in the test above
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.mustApply()
			changed(w)
			if n > 0 {
				w.cutRun(n, w.apply)
				w.checkRecord(false)
			}
			w.mustApply()
			w.checkRecord(true)
			if !maps.Equal(want, w.state()) {
				t.Errorf("the cluster ends with %s", names(w.state()))
			}
			for _, o := range w.record.Objects {
				if o.Step == "token" {
					t.Errorf("the record still has the step `token`: %+v", o)
				}
			}
		})
	}
}

// Proves: ADDONS-28, SAFETY-2
func TestForeign(t *testing.T) {
	t.Parallel()
	for _, one := range []struct{ kind, space, name string }{
		{"ConfigMap", "sample", "settings"}, {"Namespace", "", "sample"}, {"Secret", "sample", "login"}, {"ConfigMap", "sample", "extra"},
	} {
		t.Run(one.kind+"-"+one.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.put("Namespace", "", "sample", nil)
			foreign := w.put(one.kind, one.space, one.name, nil)
			writes := len(w.api.Writes)
			_, err := w.apply(t.Context())
			if one.name == "extra" { // the second object of a step whose first one is new
				w.api.Remove(kube.Ref{Kind: "Namespace", Name: "sample"})
				w.mustApply()
				w.api.Remove(kube.Ref{Kind: "ConfigMap", Namespace: "sample", Name: "extra"})
				w.api.Remove(kube.Ref{APIVersion: "example.test/v1", Kind: "Sample", Namespace: "sample", Name: "sample"})
				foreign = w.put(one.kind, one.space, one.name, nil)
				_, err = w.apply(t.Context())
				if w.api.Get(kube.Ref{APIVersion: "example.test/v1", Kind: "Sample", Namespace: "sample", Name: "sample"}) != nil {
					t.Error("something of the step was applied")
				}
			}
			wantCode(t, err, "safety.foreign", one.kind+"/"+one.name)
			live := w.api.Get(kube.RefOf(foreign))
			if fmt.Sprint(live) != fmt.Sprint(foreign) {
				t.Errorf("the foreign object was changed: %v, %v", live, w.api.Writes[writes:])
			}
			for _, o := range w.record.Objects {
				if o.UID == kube.Text(foreign, "metadata.uid") {
					t.Error("the foreign object is in the record")
				}
			}
			if err := w.run().Remove(t.Context(), w.keeper()); err != nil {
				t.Fatal(err)
			}
			if live := w.api.Get(kube.RefOf(foreign)); one.name != "extra" && fmt.Sprint(live) != fmt.Sprint(foreign) {
				t.Errorf("the removal changed the foreign object: %v", live)
			}
		})
	}
}

// `forget` took the record away, or a former export of the context has another one.
//
// Proves: ADDONS-28, SAFETY-83
func TestMarkWithoutRecord(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*world){
		"no record": func(w *world) { w.record.Objects = nil },
		"another UID": func(w *world) {
			for i := range w.record.Objects {
				w.record.Objects[i].UID = "other"
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.mustApply()
			change(w)
			before := w.state()
			w.api.Writes = nil
			_, err := w.apply(t.Context())
			wantCode(t, err, "safety.foreign", "Secret/login in sample", "with the mark of this context")
			if next := fail.All(err)[0].Next; !strings.HasPrefix(next, "Look whether a former export") || !strings.Contains(next, "Only when nobody needs the object") {
				t.Errorf("the way out is %q", next)
			}
			if _, err := w.remove(t.Context()); err != nil {
				t.Error(err)
			}
			if len(w.api.Writes) > 0 || !maps.Equal(before, w.state()) {
				t.Errorf("there was an effect: %v", w.api.Writes)
			}
		})
	}
}

// product changes the add-on: when the step `base` is applied, some product makes a Namespace and a ConfigMap in it. The
// step `token` uses this Namespace, and the step `instance` has both.
func (w *world) product() *world {
	w.change("addons/sample/addon.yaml", "output: token\n          namespace: sample", "output: token\n          namespace: product")
	w.change("addons/sample/addon.yaml", "          - appsDomain\n      ready:\n", `          - appsDomain

        existing:
          - apiVersion: v1
            kind: Namespace
            name: product
            fromRun: true

          - apiVersion: v1
            kind: ConfigMap
            namespace: product
            name: defaults
            fromRun: true
      ready:
`)
	w.change("addons/sample/k8s/instance/templates/sample.yaml", "{{- with .Values.extra }}\n", `---
apiVersion: v1
kind: Namespace
metadata:
  name: product
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: defaults
  namespace: product

data:
  color: blue
{{- with .Values.extra }}
`)
	w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		if verb == "apply" && ref.Name == "settings" {
			after := w.api.After
			w.api.After = nil // what the product does is no effect of the run
			for _, o := range []kube.Object{object("Namespace", "", "product", nil), object("ConfigMap", "product", "defaults", map[string]any{"own": "1"})} {
				if w.api.Get(kube.RefOf(o)) == nil {
					w.api.Put(o)
				}
			}
			w.api.After = after
		}
		return nil
	}
	return w
}

const withoutRun = "ConfigMap/made-by-the-cluster in platform, Namespace/platform"

// Proves: ADDONS-29, ADDONS-40, ADDONS-43, ADDONS-45
func TestFromRun(t *testing.T) {
	t.Parallel()
	whole := newWorld(t).product()
	whole.mustApply()
	whole.checkRecord(true)
	want, effects := whole.state(), whole.effects
	made := map[string]kube.Object{"Namespace": whole.api.Get(kube.Ref{Kind: "Namespace", Name: "product"}), "ConfigMap": whole.api.Get(kube.Ref{Kind: "ConfigMap", Namespace: "product", Name: "defaults"})}
	for kind, o := range made {
		if o["metadata"].(map[string]any)["labels"] != nil {
			t.Errorf("the %s of the product got a mark: %v", kind, o)
		}
		if !slices.ContainsFunc(whole.record.Objects, func(one store.Object) bool {
			return one.Step == "instance" && one.Kind == kind && one.UID == kube.Text(o, "metadata.uid") && !one.Existing
		}) {
			t.Errorf("the record does not name the %s: %+v", kind, whole.record.Objects)
		}
	}
	if got := fmt.Sprint(made["ConfigMap"]["data"]); got != "map[color:blue own:1]" {
		t.Errorf("the object of the product has %s", got)
	}
	if result, err := whole.run().Read(t.Context(), whole.keeper()); err != nil || result.Answer != "present" {
		t.Errorf("%+v, %v", result, err)
	}
	whole.put("PersistentVolumeClaim", "product", "data", nil)
	if lost, err := whole.run().Losses(t.Context()); err != nil || texts(lost) != "PersistentVolumeClaim/data in product" {
		t.Errorf("losses: %v, %v", lost, err)
	}
	for n := 1; n <= effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t).product()
			w.cutRun(n, w.apply)
			if _, err := w.remove(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := names(w.state()); got != withoutRun || len(w.record.Objects) > 0 {
				t.Errorf("the removal after the cut leaves %s", got)
			}

			w = newWorld(t).product()
			w.cutRun(n, w.apply)
			w.mustApply()
			w.checkRecord(true)
			if !maps.Equal(want, w.state()) {
				t.Errorf("the cluster ends with %s", names(w.state()))
			}
			w.api.Writes = nil
			if _, err := w.remove(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := names(w.state()); got != withoutRun {
				t.Errorf("the removal leaves %s", got)
			}
			if order := []string{"delete Sample/sample in sample", "delete ConfigMap/defaults in product", "delete Namespace/product", "delete ConfigMap/settings in sample"}; !slices.Equal(order,
				slices.DeleteFunc(w.api.Writes, func(one string) bool { return !slices.Contains(order, one) })) {
				t.Errorf("the removal deletes %v", w.api.Writes)
			}
		})
	}
}

// The product has made its objects when a later step fails, and the step that names them was never reached.
//
// Proves: ADDONS-29, ADDONS-43
func TestFromRunAfterFailure(t *testing.T) {
	t.Parallel()
	w := newWorld(t).product()
	product := w.api.Before
	w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		if verb == "apply" && ref.Name == "token" {
			return &kubetest.Refusal{Status: 422, Reason: "Invalid", Message: "no"}
		}
		return product(verb, ref)
	}
	_, err := w.apply(t.Context())
	wantCode(t, err, "addons.refused", "Secret/token in product")
	for _, o := range w.record.Objects {
		if o.Step == "instance" && o.UID == "" {
			t.Errorf("the record does not have the UID of %+v", o)
		}
	}
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := names(w.state()); got != withoutRun {
		t.Errorf("the removal leaves %s", got)
	}
}

// The process is killed when the product has made its objects and the record knows no UID of them. Then the next command
// records the UIDs first.
//
// Proves: ADDONS-29, ADDONS-43
func TestFromRunAfterKill(t *testing.T) {
	t.Parallel()
	w := newWorld(t).product()
	space, defaults := kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "product"}, kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "product", Name: "defaults"}
	uids := func() (all []string) {
		for _, o := range w.record.Objects {
			if o.Step == "instance" {
				all = append(all, o.UID)
			}
		}
		return all
	}
	product := w.api.Before
	w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		defer func() {
			if verb == "apply" && ref.Name == "settings" {
				w.cutAt = w.effects + 1
			}
		}()
		return product(verb, ref)
	}
	w.cutRun(0, w.apply)
	if got := uids(); !slices.Equal(got, []string{"", ""}) || w.api.Get(defaults) == nil {
		t.Fatalf("UIDs %q, %s", got, names(w.state()))
	}
	w.api.Before = nil
	w.put("PersistentVolumeClaim", "product", "data", nil)
	if lost, err := w.run().Losses(t.Context()); err != nil || texts(lost) != "PersistentVolumeClaim/data in product" {
		t.Errorf("losses: %v, %v", lost, err)
	}
	want := []string{kube.Text(w.api.Get(space), "metadata.uid"), kube.Text(w.api.Get(defaults), "metadata.uid")}
	w.cutRun(1, w.apply)
	if got := uids(); !slices.Equal(got, []string{want[0], ""}) {
		t.Errorf("the start of the next try records %q, want the first of %q", got, want)
	}
	w.cutRun(1, w.remove)
	if got := uids(); !slices.Equal(got, want) {
		t.Errorf("the start of the removal records %q, want %q", got, want)
	}
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := names(w.state()); got != withoutRun {
		t.Errorf("the removal leaves %s", got)
	}
}

// The first step is a program that installs the product. The process is killed before any object of a step was written.
//
// Proves: ADDONS-29, ADDONS-41
func TestFromRunOfProgram(t *testing.T) {
	t.Parallel()
	w := newWorld(t).product()
	file := w.build["addons/sample/addon.yaml"]
	before, rest, _ := strings.Cut(string(file.Data), "    - name: check\n")
	program, after, _ := strings.Cut(rest, "      ready:\n")
	_, after, _ = strings.Cut(after, "    - name: token\n")
	file.Data = []byte(strings.Replace(before, "  flow:\n", "  flow:\n    - name: check\n"+program+"\n", 1) + "    - name: token\n" + after)
	w.cutRun(0, func(ctx context.Context) (map[string]any, error) {
		k := w.keeper()
		end := k.Program
		k.Program = func(ctx context.Context, p addon.Program) (*call.Result, error) {
			w.put("Namespace", "", "product", nil)
			w.put("ConfigMap", "product", "defaults", nil)
			w.cutAt = w.effects + 1
			return end(ctx, p)
		}
		return w.run().Apply(ctx, k)
	})
	if got := names(w.state()); got != "ConfigMap/defaults in product, ConfigMap/made-by-the-cluster in platform, Namespace/platform, Namespace/product" {
		t.Fatalf("the cluster has %s", got)
	}
	w.mustApply()
	w.checkRecord(true)
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := names(w.state()); got != withoutRun {
		t.Errorf("the removal leaves %s", got)
	}
}

// The product is there before the run, because somebody else uses it.
//
// Proves: ADDONS-29, SAFETY-2
func TestFromRunOfOthers(t *testing.T) {
	t.Parallel()
	w := newWorld(t).product()
	w.put("Namespace", "", "product", nil)
	w.put("ConfigMap", "product", "defaults", map[string]any{"color": "red"})
	before := w.state()
	w.api.Writes = nil
	_, err := w.apply(t.Context())
	wantCode(t, err, "safety.foreign", "`instance`", "Namespace/product", "ConfigMap/defaults in product")
	if len(w.api.Writes) > 0 || !maps.Equal(before, w.state()) || w.record.Objects != nil {
		t.Errorf("there was an effect: %v, %+v", w.api.Writes, w.record.Objects)
	}

	// An add-on names the objects of the product only in a second try: nothing proves that they were not there before.
	w = newWorld(t)
	w.mustApply()
	w.product()
	w.put("Namespace", "", "product", nil)
	before, record := w.state(), slices.Clone(w.record.Objects)
	w.api.Writes = nil
	_, err = w.apply(t.Context())
	wantCode(t, err, "safety.foreign", "`instance`", "Namespace/product")
	if len(w.api.Writes) > 0 || !maps.Equal(before, w.state()) || !slices.Equal(record, w.record.Objects) {
		t.Errorf("there was an effect: %v, %+v", w.api.Writes, w.record.Objects)
	}
}

// A chart gives other objects as soon as an earlier step served its API: one more in the first run, and one less in the
// next.
//
// Proves: ADDONS-34, ADDONS-41, ADDONS-43
func TestContentChangesInTheRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	file := w.build["addons/sample/k8s/instance/templates/sample.yaml"]
	file.Data = append(file.Data, `
---
apiVersion: v1
{{- if .Capabilities.APIVersions.Has "example.test/v1/Sample" }}
kind: ConfigMap
metadata:
  name: late
  namespace: platform
{{- else }}
kind: Namespace
metadata:
  name: early
{{- end }}
`...)
	w.mustApply()
	w.checkRecord(true)
	late := w.api.Get(kube.Ref{Kind: "ConfigMap", Namespace: "platform", Name: "late"})
	r := w.run()
	objects, err := r.Applied(t.Context(), step(t, r, "instance"))
	if late == nil || err != nil || !slices.ContainsFunc(objects, func(o kube.Object) bool { return kube.Text(o, "metadata.uid") == kube.Text(late, "metadata.uid") }) {
		t.Errorf("%v, %v, %v", late, objects, err)
	}

	// A try from a time when the API was not served left the other object, and the API is gone again.
	early := object("Namespace", "", "early", nil)
	early["metadata"].(map[string]any)["labels"] = map[string]any{call.OwnerLabelName: call.OwnerLabel(mark)}
	w.record.Objects = append(w.record.Objects, store.Object{Step: "instance", APIVersion: "v1", Kind: "Namespace", Name: "early", UID: kube.Text(w.api.Put(early), "metadata.uid")})
	data := w.put("PersistentVolumeClaim", "early", "data", nil)
	w.api.Remove(kube.Ref{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition", Name: "samples.example.test"})
	w.lost = nil
	_, err = w.apply(t.Context())
	wantCode(t, err, "safety.no-consent", "PersistentVolumeClaim/data in early")
	if len(w.lost) != 2 || len(w.lost[0]) > 0 || w.api.Get(kube.RefOf(data)) == nil {
		t.Errorf("%v, %s", w.lost, names(w.state()))
	}
	w.api.Remove(kube.Ref{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition", Name: "samples.example.test"})
	w.agreed = []string{kube.RefOf(data).String()}
	w.mustApply()
	w.checkRecord(true)
	if w.api.Get(kube.RefOf(early)) != nil {
		t.Error("the object that the chart does not give any more is still there")
	}
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := names(w.state()); got != withoutRun {
		t.Errorf("the removal leaves %s", got)
	}
}

// Proves: ADDONS-28, SAFETY-1
func TestForeignInBetween(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]string{"after the look at all": "samples.example.test", "right before the write": "settings", "right before it is made": "settings"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			if name != "right before it is made" {
				w.mustApply()
			}
			var foreign kube.Object
			var once sync.Once
			w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
				if verb == "apply" && ref.Name == before {
					once.Do(func() {
						w.api.Remove(kube.Ref{Kind: "ConfigMap", Namespace: "sample", Name: "settings"})
						foreign = w.put("ConfigMap", "sample", "settings", map[string]any{"channel": "mine"})
					})
				}
				return nil
			}
			_, err := w.apply(t.Context())
			wantCode(t, err, "safety.foreign", "ConfigMap/settings in sample")
			if live := w.api.Get(kube.RefOf(foreign)); fmt.Sprint(live) != fmt.Sprint(foreign) {
				t.Errorf("the foreign object was changed: %v", live)
			}
		})
	}
}

// Proves: ADDONS-46
func TestSecretWithTheNameOfAnInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.change("addons/sample/addon.yaml", "namespace: sample\n          name: login", "namespace: sample\n          nameFrom: channel")
	w.mustApply()
	w.checkRecord(true)
	if o := w.api.Get(kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "sample", Name: "stable"}); o["type"] != "kubernetes.io/basic-auth" {
		t.Errorf("got %s", names(w.state()))
	}
	if _, err := w.remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if o := w.api.Get(kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "sample", Name: "stable"}); o != nil {
		t.Errorf("the removal leaves %v", o)
	}
}

// Proves: ADDONS-36
func TestNamespaceOfOthers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.change("addons/sample/addon.yaml", "namespace: sample\n          name: login", "namespace: platform\n          name: login")
	space := w.api.Get(kube.Ref{Kind: "Namespace", Name: "platform"})
	w.mustApply()
	if got := w.api.Get(kube.Ref{Kind: "Namespace", Name: "platform"}); fmt.Sprint(got) != fmt.Sprint(space) {
		t.Errorf("the namespace was changed: %v", got)
	}
}

// Proves: ADDONS-33, ADDONS-38
func TestTrouble(t *testing.T) {
	t.Parallel()
	short := func(w *world) *world {
		w.change("addons/sample/addon.yaml", "path: status.replicas\n            valueFrom: replicas", "path: status.replicas\n            valueFrom: replicas\n      timeout: 2s")
		return w
	}
	refuse := func(w *world, name string, no kubetest.Refusal) {
		w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
			if verb == "apply" && ref.Name == name {
				return &no
			}
			return nil
		}
	}
	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		refuse(w, "sample", kubetest.Refusal{Status: 422, Reason: "Invalid", Message: "spec.replicas: Invalid value"})
		_, err := w.apply(t.Context())
		wantCode(t, err, "addons.refused", "Namespace/sample", "spec.replicas: Invalid value")
	})
	t.Run("a webhook that never answers", func(t *testing.T) {
		t.Parallel()
		w := short(newWorld(t))
		refuse(w, "extra", kubetest.Refusal{Status: 500, Reason: "InternalError", Message: "failed calling webhook"})
		_, err := w.apply(t.Context())
		wantCode(t, err, "addons.refused", "ConfigMap/extra in sample", "failed calling webhook")
	})
	t.Run("a cluster that does not answer any more", func(t *testing.T) {
		t.Parallel()
		w := short(newWorld(t))
		refuse(w, "extra", kubetest.Refusal{})
		_, err := w.apply(t.Context())
		wantCode(t, err, "safety.unknown", "ConfigMap/extra in sample", "does not answer")
	})
	t.Run("not ready", func(t *testing.T) {
		t.Parallel()
		w := short(newWorld(t))
		w.api.After = func(o kube.Object) {
			if o["kind"] == "Sample" {
				o["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False", "reason": "Waiting", "message": "for a volume"}}}
			}
		}
		_, err := w.apply(t.Context())
		wantCode(t, err, "addons.not-ready", "`instance`", "2s", "`Ready` is `False`: Waiting: for a volume", "`status.replicas` is not there")
		if slices.Contains(w.record.Steps, "instance") || !slices.Contains(w.record.Steps, "token") {
			t.Errorf("steps %v", w.record.Steps)
		}
	})
	t.Run("the object of the cluster never comes", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.api.Remove(kube.Ref{Kind: "ConfigMap", Namespace: "platform", Name: "made-by-the-cluster"})
		w.change("addons/sample/addon.yaml", "    - name: check\n", "      timeout: 2s\n\n    - name: check\n")
		_, err := w.apply(t.Context())
		wantCode(t, err, "addons.not-ready", "ConfigMap/made-by-the-cluster in platform")
	})
	t.Run("the object of the cluster comes late", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.api.Remove(kube.Ref{Kind: "ConfigMap", Namespace: "platform", Name: "made-by-the-cluster"})
		done := make(chan bool)
		go func() {
			time.Sleep(500 * time.Millisecond)
			w.put("ConfigMap", "platform", "made-by-the-cluster", map[string]any{"own": "2"})
			close(done)
		}()
		w.mustApply()
		<-done
	})
}

// Proves: ADDONS-42
func TestOwnContent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	writes := len(w.api.Writes)
	if _, err := w.runOf("content").Apply(t.Context(), w.keeper()); err != nil {
		t.Fatal(err)
	}
	if len(w.api.Writes) > writes || len(w.record.Objects) > 0 || !slices.Equal(w.record.Steps, []string{"content"}) {
		t.Errorf("%v, %+v", w.api.Writes, w.record)
	}
	r := w.runOf("content")
	delete(w.input, "gitops-repos/base/operator/namespace.yaml")
	_, err := r.Apply(t.Context(), w.keeper())
	wantCode(t, err, "git.invalid", "gitops-repos/base/operator/")
}
