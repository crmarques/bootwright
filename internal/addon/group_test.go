package addon_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
)

const (
	west = "KubernetesCluster/west"
	east = "KubernetesCluster/east"
)

// newPair gives a world whose run is a workload of `west`, the primary, and `east`.
func newPair(t testing.TB) *world {
	w := newWorld(t)
	w.east = kubetest.Start(t)
	w.east.After = func(kube.Object) { w.effect() }
	w.east.Put(object("Namespace", "", "platform", nil))
	w.effects = 0
	cluster := w.input["input-files/kubernetescluster-west.yaml"].Data
	w.input["input-files/kubernetescluster-east.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(string(cluster), "name: west", "name: east", 1))}
	w.input["input-files/pair.yaml"] = &fstest.MapFile{Data: []byte("apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: pair\n\nspec:\n  clusterRefs:\n    - west\n    - east\n\n  primaryRef: west\n")}
	w.change("input-files/addon-engine.yaml", "      - west\n", "      - west\n      - east\n")
	w.change("input-files/addon-sample.yaml", "kind: KubernetesCluster\n\n    names:\n      - west", "kind: ClusterGroup\n\n    names:\n      - pair")
	const facts = "\n        facts:\n          - appsDomain\n" // Git holds one content for both (GROUPS-3)
	w.change("addons/sample/addon.yaml", facts, "")
	w.change("addons/sample/addon.yaml", facts, "")
	w.change("addons/sample/k8s/base/kustomization.yaml", "fieldPath: data.appsDomain", "fieldPath: data.channel")
	w.change("addons/sample/k8s/instance/templates/sample.yaml", "{{ .Values.target.appsDomain }}", "example.test")
	return w
}

// onEast is what the second member has of the workload: its Secrets, with their namespace.
const onEast = "Namespace/platform, Namespace/sample, Secret/login in sample, Secret/token in sample"

func secret(name string) kube.Ref {
	return kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "sample", Name: name}
}

// Every member gets the same Secrets. The content and the program are only for the primary. A removal takes both away.
//
// Proves: GROUPS-7, ADDONS-28, ADDONS-34, ADDONS-43
func TestAWorkloadIsOnThePrimary(t *testing.T) {
	t.Parallel()
	w := newPair(t)
	w.mustApply()
	w.checkRecord(true)
	if got := names(stateOf(w.api)); got != sampleObjects {
		t.Errorf("the primary has %s", got)
	}
	if owners := fmt.Sprint(w.api.Owners(kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "sample", Name: "settings"})); owners != "[demo-engine]" {
		t.Errorf("the content belongs to %s", owners)
	}
	if got := names(stateOf(w.east)); got != onEast || !slices.Equal(w.calls, []string{"program"}) {
		t.Errorf("the other member has %s, and the calls are %v", got, w.calls)
	}
	for _, name := range []string{"login", "token"} {
		here, there := w.api.Get(secret(name)), w.east.Get(secret(name))
		if fmt.Sprint(here["type"], here["data"]) != fmt.Sprint(there["type"], there["data"]) || len(here["data"].(map[string]any)) == 0 {
			t.Errorf("the Secret %s is %v on one member, and %v on the other", name, here["data"], there["data"])
		}
	}
	if read, err := w.run().Read(t.Context(), w.keeper()); err != nil || read.Answer != "present" {
		t.Errorf("it is %+v, %v", read, err)
	}
	w.east.Put(object("PersistentVolumeClaim", "sample", "data", nil))
	w.put("PersistentVolumeClaim", "sample", "data", nil)
	if lost, err := w.run().Losses(t.Context()); err != nil || texts(lost) != "PersistentVolumeClaim/data in sample on "+east+", PersistentVolumeClaim/data in sample on "+west {
		t.Errorf("with it goes %s: %v", texts(lost), err)
	}
	w.east.Remove(secret("token"))
	read, err := w.run().Read(t.Context(), w.keeper())
	if err != nil || read.Answer != "partial" || !strings.Contains(read.Reason.Message, "Secret/token in sample on "+east+" is gone") {
		t.Errorf("without a Secret on one member it is %+v, %v", read, err)
	}
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := names(w.state()); got != withoutRun+", Namespace/platform on "+east || len(w.record.Objects) > 0 {
		t.Errorf("the removal leaves %s, and the record names %v", got, w.record.Objects)
	}
}

// The other member has a volume claim of the content: that can be the newer data, so it counts like everything else. What the
// workload has on every member does not count.
//
// Proves: GROUPS-11, ADDONS-48
func TestWhatIsNotOnThePrimaryAlone(t *testing.T) {
	t.Parallel()
	w := newPair(t)
	w.claims()
	w.mustApply()
	misplaced := func() string {
		found, err := w.run().Misplaced(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(found, ", ")
	}
	if got := misplaced(); got != "" {
		t.Errorf("all is well, and it names %s", got)
	}
	w.east.Put(object("PersistentVolumeClaim", "platform", "data", nil))
	w.east.Put(object("ConfigMap", "sample", "settings", nil))
	w.api.Remove(kube.Ref{APIVersion: "v1", Kind: "PersistentVolumeClaim", Namespace: "sample", Name: "data"})
	for _, one := range []string{"ConfigMap/settings in sample on " + east + " is there", "PersistentVolumeClaim/data in platform on " + east + " is there",
		"PersistentVolumeClaim/data in sample on " + west + " is not there"} {
		if got := misplaced(); !strings.Contains(got, one) || strings.Count(got, " there") != 3 {
			t.Errorf("it does not name %s: %s", one, got)
		}
	}
}

// The process dies after each effect on one of the members, in the record and in a program.
//
// Proves: GROUPS-7, ADDONS-34, ADDONS-41
func TestInterruptAWorkloadAnywhere(t *testing.T) {
	t.Parallel()
	whole := newPair(t)
	whole.mustApply()
	want, effects := whole.state(), whole.effects
	for n := 1; n <= effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newPair(t)
			w.cutRun(n, w.apply)
			w.checkRecord(false)
			w.mustApply()
			w.checkRecord(true)
			if !maps.Equal(want, w.state()) {
				t.Errorf("the clusters end with %s", names(w.state()))
			}
		})
	}
}

// Somebody else has a Secret on one member. So nothing of the step is written on any of them.
//
// Proves: GROUPS-7, ADDONS-28
func TestASecretOfOthersOnOneMember(t *testing.T) {
	t.Parallel()
	w := newPair(t)
	w.east.Put(object("Namespace", "", "sample", nil))
	w.east.Put(object("Secret", "sample", "login", nil))
	_, err := w.apply(t.Context())
	wantCode(t, err, "safety.foreign", "Secret/login in sample on "+east)
	if len(w.api.Writes)+len(w.east.Writes) > 0 || len(w.record.Objects) > 0 {
		t.Errorf("it wrote %v and %v", w.api.Writes, w.east.Writes)
	}
}

// The record of a workload can go with its primary. Its Secrets stand on the other member, and are taken up again, also by a
// step that has their namespace in its content. Anything else with the mark stays foreign, and so do the Secrets of an
// add-on on one cluster.
//
// Proves: SAFETY-83
func TestSecretsAreTakenUpAgain(t *testing.T) {
	t.Parallel()
	w := newPair(t)
	w.mustApply()
	w.record = store.Record{}
	for _, ref := range []kube.Ref{{Kind: "Sample", APIVersion: "example.test/v1", Namespace: "sample", Name: "sample"}, {Kind: "ConfigMap", Namespace: "sample", Name: "extra"},
		{Kind: "ConfigMap", Namespace: "sample", Name: "settings"}} {
		w.api.Remove(ref)
	}
	_, err := w.apply(t.Context())
	wantCode(t, err, "safety.foreign", "CustomResourceDefinition/samples.example.test")
	w.api.Remove(kube.Ref{Kind: "CustomResourceDefinition", APIVersion: "apiextensions.k8s.io/v1", Name: "samples.example.test"})
	w.mustApply()
	w.checkRecord(true)
	w.record.Objects = slices.DeleteFunc(w.record.Objects, func(o store.Object) bool { return o.Cluster == east }) // somebody forgot this cluster
	w.news = []string{east}
	if _, err = w.connect(t.Context()); err != nil {
		t.Error(err)
	}
	w.checkRecord(true)

	alone := newWorld(t)
	alone.mustApply()
	alone.record = store.Record{}
	_, err = alone.apply(t.Context())
	wantCode(t, err, "safety.foreign", "Secret/login in sample")
}

// A finished workload is connected again. Each member gets the Secret with a value of its program. A new one gets all Secrets,
// and one that cannot be used now is left out: the record keeps what is there.
//
// Proves: GROUPS-4, GROUPS-6, GROUPS-7, BUILD-22
func TestConnectAWorkload(t *testing.T) {
	t.Parallel()
	w := newPair(t)
	w.mustApply()
	want := w.state()
	connect := func(members ...string) {
		t.Helper()
		run := w.run()
		maps.DeleteFunc(run.Members, func(id string, _ *kube.Cluster) bool { return !slices.Contains(members, id) })
		w.api.Writes, w.east.Writes, w.calls = nil, nil, nil
		if _, err := run.Connect(t.Context(), w.keeper()); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(w.calls, []string{"program"}) || !slices.Equal(w.api.Writes, []string{"apply Secret/token in sample"}) {
			t.Errorf("the calls are %v, and it writes %v", w.calls, w.api.Writes)
		}
	}
	objects := fmt.Sprint(w.record.Objects)
	w.east.Remove(secret("token"))
	if connect(west); len(w.east.Writes) > 0 || fmt.Sprint(w.record.Objects) != objects {
		t.Errorf("without the other member, it writes %v there, and the record has %v", w.east.Writes, w.record.Objects)
	}
	if connect(west, east); !slices.Equal(w.east.Writes, []string{"apply Secret/token in sample"}) {
		t.Errorf("on a member that is not new, it writes %v", w.east.Writes)
	}
	w.east.Remove(kube.Ref{Kind: "Namespace", Name: "sample"})
	w.record.Objects = slices.DeleteFunc(w.record.Objects, func(o store.Object) bool { return o.Cluster == east }) // it was built again
	w.news = []string{east}
	if connect(west, east); !slices.Equal(w.east.Writes, []string{"apply Namespace/sample", "apply Secret/login in sample", "apply Secret/token in sample"}) {
		t.Errorf("on a new member, it writes %v", w.east.Writes)
	}
	w.checkRecord(true)
	if !maps.Equal(want, w.state()) {
		t.Errorf("the clusters end with %s", names(w.state()))
	}
	if label := w.east.Get(secret("token"))["metadata"].(map[string]any)["labels"]; fmt.Sprint(label) != fmt.Sprint(map[string]any{call.OwnerLabelName: call.OwnerLabel(mark)}) {
		t.Errorf("the Secret on the new member has the labels %v", label)
	}
}

// Proves: GROUPS-7, BUILD-23
func TestInterruptConnectAWorkloadAnywhere(t *testing.T) {
	t.Parallel()
	prepared := func(t *testing.T) *world {
		w := newPair(t)
		w.mustApply()
		w.east.Remove(kube.Ref{Kind: "Namespace", Name: "sample"})
		w.record.Objects = slices.DeleteFunc(w.record.Objects, func(o store.Object) bool { return o.Cluster == east })
		w.effects, w.news = 0, []string{east}
		return w
	}
	whole := prepared(t)
	if _, err := whole.connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	want, effects := whole.state(), whole.effects
	for n := 1; n <= effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := prepared(t)
			w.cutRun(n, w.connect)
			if _, err := w.connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.checkRecord(false)
			if !maps.Equal(want, w.state()) {
				t.Errorf("the clusters end with %s", names(w.state()))
			}
			if _, err := w.remove(context.WithoutCancel(t.Context())); err != nil || names(w.state()) != withoutRun+", Namespace/platform on "+east {
				t.Errorf("a removal leaves %s: %v", names(w.state()), err)
			}
		})
	}
}
