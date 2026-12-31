package addon_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
)

func (w *world) remove(ctx context.Context) (map[string]any, error) {
	return nil, w.run().Remove(ctx, w.keeper())
}

// Proves: ADDONS-29, ADDONS-43
func TestRemove(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.mustApply()
	w.put("ConfigMap", "platform", "other", nil)
	w.api.Writes, w.calls = nil, nil
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	// A step removes in reverse order. The Namespace, which three steps have, goes with the first of them.
	want := []string{"delete Sample/sample in sample", "delete ConfigMap/extra in sample", "delete Secret/token in sample", "delete ConfigMap/settings in sample",
		"delete CustomResourceDefinition/samples.example.test", "delete Secret/login in sample", "delete Namespace/sample"}
	if !slices.Equal(w.calls, []string{"remove"}) || !slices.Equal(w.api.Writes, want) {
		t.Errorf("%s\nprograms: %v", strings.Join(w.api.Writes, "\n"), w.calls)
	}
	if len(w.record.Objects) > 0 {
		t.Errorf("the record still has %+v", w.record.Objects)
	}
	if got := names(w.state()); got != "ConfigMap/made-by-the-cluster in platform, ConfigMap/other in platform, Namespace/platform" {
		t.Errorf("the cluster has %s", got)
	}
}

// Proves: ADDONS-43
func TestRemoveOnlyTheRecorded(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.mustApply()
	settings := kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "sample", Name: "settings"}
	w.api.Remove(settings)
	w.put("ConfigMap", "sample", "settings", map[string]any{"channel": "of somebody else"})
	w.record.Objects = slices.DeleteFunc(w.record.Objects, func(o store.Object) bool { return o.Kind == "Namespace" })
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.api.Get(settings) == nil {
		t.Error("a new object with the old name was deleted")
	}
}

// Proves: ADDONS-43
func TestInterruptRemoval(t *testing.T) {
	t.Parallel()
	whole := newWorld(t)
	whole.mustApply()
	whole.effects = 0
	if _, err := whole.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	want, effects := whole.state(), whole.effects
	for n := 1; n <= effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.mustApply()
			w.cutRun(n, w.remove)
			if _, err := w.remove(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(want, w.state()) || len(w.record.Objects) > 0 {
				t.Errorf("the cluster has %s, the record %+v", names(w.state()), w.record.Objects)
			}
		})
	}
}

// A run that was cut before anything had a UID is removed by its mark.
//
// Proves: ADDONS-34, ADDONS-43
func TestRemoveWithoutUID(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cutRun(2, w.apply) // the namespace is made, and its UID is not in the record
	if len(w.record.Objects) == 0 || w.record.Objects[0].UID != "" || w.api.Get(kube.Ref{Kind: "Namespace", Name: "sample"}) == nil {
		t.Fatalf("%+v, %v", w.record.Objects, w.api.Names())
	}
	if _, err := w.remove(t.Context()); err != nil || w.api.Get(kube.Ref{Kind: "Namespace", Name: "sample"}) != nil {
		t.Errorf("%v, %v", err, w.api.Names())
	}
}

// The record names an object that was never made, and somebody else makes one with this name.
//
// Proves: ADDONS-43, SAFETY-2
func TestRemoveNeverMade(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cutRun(1, w.apply)
	foreign := w.put("Namespace", "", "sample", nil)
	if _, err := w.remove(t.Context()); err != nil || w.api.Get(kube.RefOf(foreign)) == nil || len(w.record.Objects) > 0 {
		t.Errorf("%v, %v, %+v", err, w.api.Names(), w.record.Objects)
	}
}

// Somebody deletes an object while the run works. It is made again, and the run is cut before the new UID is in the
// record.
//
// Proves: ADDONS-34, ADDONS-43
func TestRemoveMadeAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.mustApply()
	login := kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "sample", Name: "login"}
	old := kube.Text(w.api.Get(login), "metadata.uid")
	w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		if verb == "apply" && ref.Kind == "Namespace" {
			w.api.Remove(login)
		}
		if verb == "apply" && ref == login {
			w.cutAt = w.effects + 1
		}
		return nil
	}
	w.cutRun(0, w.apply)
	if now := kube.Text(w.api.Get(login), "metadata.uid"); now == "" || now == old {
		t.Fatalf("the UID is %q", now)
	}
	w.api.Before = nil
	w.record.Objects = slices.DeleteFunc(w.record.Objects, func(o store.Object) bool { return o.Kind == "Namespace" })
	if _, err := w.remove(t.Context()); err != nil || w.api.Get(login) != nil {
		t.Errorf("%v, %v", err, w.api.Names())
	}
}

// Proves: ADDONS-43
func TestFinalizer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.change("addons/sample/addon.yaml", "valueFrom: replicas\n", "valueFrom: replicas\n      timeout: 2s\n")
	w.mustApply()
	extra := kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "extra", "namespace": "sample", "finalizers": []any{"example.test/slow"}}}
	w.api.Put(extra)
	_, err := w.remove(t.Context())
	wantCode(t, err, "addons.not-ready", "ConfigMap/extra in sample", "example.test/slow")
	if w.api.Get(kube.Ref{Kind: "Secret", Namespace: "sample", Name: "token"}) == nil {
		t.Error("the step before did not wait")
	}
	w.api.Remove(kube.RefOf(extra))
	if _, err := w.remove(t.Context()); err != nil {
		t.Error(err)
	}
}

// Proves: ADDONS-44
func TestNotRemovable(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.mustApply()
	w.change("addons/sample/programs/check.py", "def remove(call)", "def other(call)")
	w.api.Writes = nil
	_, err := w.remove(t.Context())
	wantCode(t, err, "destroy.not-removable", "`check`", "`sample`")
	if len(w.api.Writes) > 0 {
		t.Errorf("there was an effect: %v", w.api.Writes)
	}
	w.build["extensions/demo-kube/programs/check.py"] = &fstest.MapFile{Data: []byte("def program(call):\n    pass\n\n\ndef remove(call):\n    pass\n")}
	w.change("addons/sample/addon.yaml", "path: check.py\n", "path: check.py\n        extension: demo-kube\n")
	if err := w.run().Removable(); err != nil {
		t.Error(err)
	}
}

// Proves: ADDONS-40, SAFETY-3
func TestRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	expect := func(want ...string) {
		t.Helper()
		result, err := w.run().Read(t.Context(), w.keeper())
		if err != nil {
			t.Fatal(err)
		}
		got := result.Answer
		if result.Reason != nil {
			got += " " + result.Reason.Code + " " + result.Reason.Message + strings.Join(result.Reason.Detail, "; ")
		}
		if result.Answer != want[0] {
			t.Errorf("got %q, want %q", got, want[0])
		}
		for _, word := range want[1:] {
			if !strings.Contains(got, word) {
				t.Errorf("got %q, want %q", got, word)
			}
		}
	}
	w.answer = "absent"
	expect("absent") // before the first try
	w.mustApply()
	expect("partial", "the program of the step `check` finds nothing")
	w.answer = "partial"
	expect("partial", "the step `check`: It is not ready.")
	if result, _ := w.run().Read(t.Context(), w.keeper()); strings.HasSuffix(result.Reason.Message, "..") {
		t.Errorf("the sentence ends twice: %q", result.Reason.Message)
	}
	w.answer = "present"
	expect("present")
	steps := w.record.Steps
	w.record.Steps = steps[:3]
	expect("partial", "the step `instance` did not end")
	w.record.Steps = nil // also after a removal: then this is all that is wrong
	expect("partial", "the step `check` did not end, and its program finds something")
	w.record.Steps = steps

	sample := kube.Ref{APIVersion: "example.test/v1", Kind: "Sample", Namespace: "sample", Name: "sample"}
	after := w.api.After
	w.api.After = nil
	w.api.Put(kube.Object{"apiVersion": "example.test/v1", "kind": "Sample", "metadata": map[string]any{"name": "sample", "namespace": "sample"},
		"status": map[string]any{"replicas": 1}})
	expect("partial", "`status.replicas` is `1`")
	w.api.After = after

	w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		if verb == "get" && ref.Name == "settings" {
			return &kubetest.Refusal{Status: 403, Reason: "Forbidden", Message: "no"}
		}
		return nil
	}
	expect("unknown", "safety.unknown", "ConfigMap/settings in sample")
	w.api.Before = nil

	uid := kube.Text(w.api.Get(sample), "metadata.uid")
	w.api.Remove(sample)
	expect("partial", "Sample/sample in sample is gone")
	w.api.Put(kube.Object{"apiVersion": "example.test/v1", "kind": "Sample", "metadata": map[string]any{"name": "sample", "namespace": "sample"}, "spec": map[string]any{}})
	if uid == kube.Text(w.api.Get(sample), "metadata.uid") {
		t.Fatal("the same UID")
	}
	expect("partial", "Sample/sample in sample is gone")

	w.api.Remove(kube.Ref{Kind: "Namespace", Name: "sample"})
	w.api.Remove(kube.Ref{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition", Name: "samples.example.test"})
	expect("partial")
	w.answer = "absent"
	expect("absent") // the object of the cluster does not count
	w.answer = "unknown"
	expect("unknown")
}

// A program has a limit of its own. So the time that it needs is not taken from that of the questions to the cluster.
// Proves: ADDONS-40, SAFETY-3
func TestReadInTime(t *testing.T) {
	usual := *addon.Patience
	t.Cleanup(func() { *addon.Patience = usual })
	w := newWorld(t)
	w.mustApply()
	*addon.Patience = 300 * time.Millisecond
	k := w.keeper()
	program := k.Program
	k.Program = func(ctx context.Context, p addon.Program) (*call.Result, error) {
		time.Sleep(2 * *addon.Patience)
		return program(ctx, p)
	}
	if result, err := w.run().Read(t.Context(), k); err != nil || result.Answer != "present" {
		t.Errorf("got %+v and %v", result, err)
	}

	w.api.Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		time.Sleep(2 * *addon.Patience)
		return nil
	}
	result, err := w.run().Read(t.Context(), k)
	if err != nil || result.Answer != "unknown" || result.Reason.Code != "safety.unknown" || result.Reason.Message != "The cluster did not answer within 300ms." {
		t.Errorf("got %+v and %v", result, err)
	}
}

// Proves: ADDONS-45
func TestLosses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.mustApply()
	owned := func(o kube.Object) kube.Object {
		o["metadata"].(map[string]any)["ownerReferences"] = []any{map[string]any{"kind": "Sample", "name": "sample"}}
		return o
	}
	w.put("PersistentVolumeClaim", "sample", "data", nil)
	w.api.Put(owned(object("PersistentVolumeClaim", "sample", "of-the-operator", nil)))
	w.put("ConfigMap", "sample", "of-somebody", nil)
	w.put("ConfigMap", "sample", "kube-root-ca.crt", nil)
	w.put("ServiceAccount", "sample", "default", nil)
	w.put("Event", "sample", "something", nil)
	w.api.Put(owned(object("Service", "sample", "made", nil)))
	w.put("ConfigMap", "platform", "elsewhere", nil)
	w.api.Remove(kube.Ref{Kind: "ConfigMap", Namespace: "sample", Name: "settings"})
	w.put("ConfigMap", "sample", "settings", nil) // of somebody else, with the name of ours
	own := w.put("PersistentVolumeClaim", "sample", "own", nil)
	w.record.Objects = append(w.record.Objects, store.Object{Step: "instance", APIVersion: "v1", Kind: "PersistentVolumeClaim", Namespace: "sample", Name: "own", UID: kube.Text(own, "metadata.uid")})
	for _, space := range []string{"platform", "sample"} {
		w.api.Put(kube.Object{"apiVersion": "example.test/v1", "kind": "Sample", "metadata": map[string]any{"name": "other", "namespace": space}, "spec": map[string]any{}})
	}
	lost, err := w.run().Losses(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := "ConfigMap/of-somebody in sample, ConfigMap/settings in sample, PersistentVolumeClaim/data in sample, PersistentVolumeClaim/of-the-operator in sample, " +
		"PersistentVolumeClaim/own in sample, Sample/other in platform, Sample/other in sample"
	if got := texts(lost); got != want {
		t.Errorf("got %s", got)
	}
}

func texts(lost []string) string { return strings.Join(slices.Sorted(slices.Values(lost)), ", ") }

// The second try has another Namespace, and somebody has a volume in the old one.
//
// Proves: ADDONS-41, ADDONS-45, SAFETY-88
func TestDrops(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	drops := func() string {
		t.Helper()
		lost, err := w.run().Drops(t.Context(), w.keeper())
		if err != nil {
			t.Fatal(err)
		}
		w.agreed = lost
		return texts(lost)
	}
	if got := drops(); got != "" {
		t.Errorf("the first try takes away %s", got)
	}
	w.mustApply()
	w.put("PersistentVolumeClaim", "sample", "data", nil)
	if got := drops(); got != "" || len(w.lost) != 1 || len(w.lost[0]) > 0 {
		t.Errorf("the same content takes away %q, and the first try said %v", got, w.lost)
	}
	for _, name := range []string{"addon.yaml", "k8s/base/settings.yaml", "k8s/instance/templates/sample.yaml"} {
		file := w.build["addons/sample/"+name]
		file.Data = []byte(strings.NewReplacer("namespace: sample", "namespace: moved", "kind: Namespace\nmetadata:\n  name: sample", "kind: Namespace\nmetadata:\n  name: moved").Replace(string(file.Data)))
	}
	before, record := w.state(), slices.Clone(w.record.Objects)
	if got := drops(); got != "PersistentVolumeClaim/data in sample" {
		t.Errorf("got %q", got)
	}
	later := w.put("PersistentVolumeClaim", "sample", "later", nil) // after the question
	w.api.Writes = nil
	_, err := w.apply(t.Context())
	wantCode(t, err, "safety.no-consent", "PersistentVolumeClaim/later in sample")
	w.api.Remove(kube.RefOf(later))
	if len(w.api.Writes) > 0 || !maps.Equal(before, w.state()) || !slices.Equal(record, w.record.Objects) {
		t.Errorf("there was an effect: %v", w.api.Writes)
	}
	w.mustApply()
	w.checkRecord(true)
	if got := names(w.state()); strings.Contains(got, "in sample") || !strings.Contains(got, "ConfigMap/settings in moved") {
		t.Errorf("the cluster has %s", got)
	}
}

// Proves: ENGINE-61
func TestApplied(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.mustApply()
	w.record.Objects = append(w.record.Objects, store.Object{Step: "instance", APIVersion: "v1", Kind: "ConfigMap", Namespace: "sample", Name: "no-longer-rendered", UID: "uid-x"},
		store.Object{Step: "instance", APIVersion: "v1", Kind: "ConfigMap", Namespace: "sample", Name: "never-applied"})
	r := w.run()
	var steps []string
	for _, s := range r.InGit() {
		steps = append(steps, s.Name)
	}
	if !slices.Equal(steps, []string{"base", "instance"}) {
		t.Errorf("steps for Git: %v", steps)
	}
	objects, err := r.Applied(t.Context(), step(t, r, "instance"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, o := range objects {
		got[kube.Text(o, "metadata.name")] = kube.Text(o, "metadata.uid") + " " + kube.Text(o, "spec.replicas") + kube.Text(o, "data.text")
	}
	uid := func(kind, version, name string) string {
		return kube.Text(w.api.Get(kube.Ref{APIVersion: version, Kind: kind, Namespace: "sample", Name: name}), "metadata.uid")
	}
	want := map[string]string{"sample": uid("Sample", "example.test/v1", "sample") + " 2", "extra": uid("ConfigMap", "v1", "extra") + " more", "no-longer-rendered": "uid-x "}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
