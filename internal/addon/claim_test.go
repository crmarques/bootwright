package addon_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/kube"
)

var data = kube.Ref{APIVersion: "v1", Kind: "PersistentVolumeClaim", Namespace: "platform", Name: "data"}

// newClaims gives a world whose chart has two volume claims: one in a Namespace of others, and one in that of the run.
func newClaims(t testing.TB) *world {
	w := newWorld(t)
	w.claims()
	return w
}

func (w *world) claims() {
	const claim = "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: data\n  namespace: %s\n\nspec:\n  resources:\n    requests:\n      storage: 10Gi\n"
	w.build["addons/sample/k8s/instance/templates/claims.yaml"] = &fstest.MapFile{Data: fmt.Appendf(nil, claim+"---\n"+claim, "platform", "sample")}
}

func toClaims(w *world) []string {
	return slices.DeleteFunc(slices.Clone(w.api.Writes), func(one string) bool { return !strings.Contains(one, "PersistentVolumeClaim") })
}

func size(o kube.Object) string { return kube.Text(o, "spec.resources.requests.storage") }

// left names what the record still has. After a removal, `destroy` says that this stays.
func (w *world) left() string {
	var names []string
	for _, o := range w.record.Objects {
		names = append(names, o.Title())
	}
	return strings.Join(names, ", ")
}

// A claim is made once. Then nothing writes to it, and the removal leaves it. It goes only with its Namespace, and that is
// said before.
//
// Proves: ADDONS-48, ADDONS-43, ADDONS-45
func TestClaims(t *testing.T) {
	t.Parallel()
	w := newClaims(t)
	w.mustApply()
	w.checkRecord(true)
	made := w.api.Get(data)
	if got := toClaims(w); len(got) != 2 || size(made) != "10Gi" || strings.Contains(fmt.Sprint(made["metadata"]), "bootwright") {
		t.Fatalf("writes %v give %v", got, made)
	}
	if owners := fmt.Sprint(w.api.Owners(data)); owners != "[demo-engine]" { // so the engine takes over all fields
		t.Errorf("it belongs to %s", owners)
	}
	w.api.Writes = nil
	w.mustApply()
	if got := toClaims(w); len(got) > 0 {
		t.Errorf("the second try writes %v", got)
	}
	if lost, err := w.run().Losses(t.Context()); err != nil || texts(lost) != "PersistentVolumeClaim/data in sample" {
		t.Errorf("with it goes %s: %v", texts(lost), err)
	}
	w.api.Writes = nil
	if _, err := w.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := toClaims(w); len(got) > 0 || kube.Text(w.api.Get(data), "metadata.uid") != kube.Text(made, "metadata.uid") || w.left() != data.String() {
		t.Errorf("the removal writes %v, and leaves %v and in the record %q", got, w.api.Get(data), w.left())
	}
	w.mustApply() // and goes on with the same data
	if kube.Text(w.api.Get(data), "metadata.uid") != kube.Text(made, "metadata.uid") {
		t.Error("the next one has another claim")
	}
}

// Somebody else made a claim, also with another size. That changes nothing of it.
//
// Proves: ADDONS-48, ADDONS-28
func TestAClaimOfOthers(t *testing.T) {
	t.Parallel()
	w := newClaims(t)
	theirs := func() {
		w.api.Put(kube.Object{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]any{"name": "data", "namespace": "platform"},
			"spec": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "50Gi"}}}})
	}
	theirs()
	w.effects = 0
	w.mustApply()
	w.checkRecord(true)
	if got := toClaims(w); !slices.Equal(got, []string{"apply PersistentVolumeClaim/data in sample"}) || size(w.api.Get(data)) != "50Gi" {
		t.Errorf("writes %v leave %v", got, w.api.Get(data))
	}
	if read, err := w.run().Read(t.Context(), w.keeper()); err != nil || read.Answer != "present" {
		t.Errorf("it is %+v, %v", read, err)
	}
	// Later, somebody deletes it, and makes a new one. The record names another one, so this is not the one of the last try.
	w.api.Remove(data)
	theirs()
	read, err := w.run().Read(t.Context(), w.keeper())
	if err != nil || read.Answer != "partial" || !strings.Contains(read.Reason.Message, "PersistentVolumeClaim/data in platform is gone") {
		t.Errorf("with another one it is %+v, %v", read, err)
	}
	w.mustApply()
	w.checkRecord(true)
}

// One that is on its way out is not the one to work with, and nobody makes a new one in its place too early.
//
// Proves: ADDONS-48
func TestAClaimThatGoes(t *testing.T) {
	t.Parallel()
	w := newClaims(t)
	w.api.Put(kube.Object{"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": map[string]any{"name": "data", "namespace": "platform", "deletionTimestamp": "2026-01-01T00:00:00Z", "finalizers": []any{"kubernetes.io/pvc-protection"}}})
	w.effects = 0
	ctx, stop := context.WithTimeoutCause(t.Context(), 3*time.Second, errors.New("this test waits no longer"))
	defer stop()
	if _, err := w.apply(ctx); err == nil || !strings.Contains(err.Error(), "waits no longer") || len(toClaims(w)) > 0 {
		t.Errorf("got %v and the writes %v", err, toClaims(w))
	}
}

// The process dies after each effect. Then the next build goes on with the claim, and a removal leaves it, when it was made.
//
// Proves: ADDONS-48, ADDONS-34, ADDONS-41
func TestInterruptClaimsAnywhere(t *testing.T) {
	t.Parallel()
	whole := newClaims(t)
	whole.mustApply()
	want, effects := whole.state(), whole.effects
	for n := 1; n <= effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newClaims(t)
			w.cutRun(n, w.apply)
			w.checkRecord(false)
			first, removed := w.api.Get(data), newClaims(t)
			removed.cutRun(n, removed.apply)
			if _, err := removed.remove(t.Context()); err != nil || (removed.left() == data.String()) != (first != nil) || first == nil && removed.left() != "" {
				t.Errorf("the removal ends with %v and leaves %q, and the claim was %v", err, removed.left(), first)
			}
			w.mustApply()
			w.checkRecord(true)
			if !maps.Equal(want, w.state()) || first != nil && kube.Text(first, "metadata.uid") != kube.Text(w.api.Get(data), "metadata.uid") {
				t.Errorf("the cluster ends with %s", names(w.state()))
			}
		})
	}
}

// The removal is cut after each effect. The next one still names the claim that stays, and not the one that goes with its
// Namespace.
//
// Proves: ADDONS-48, ADDONS-43
func TestInterruptTheRemovalBesideData(t *testing.T) {
	t.Parallel()
	whole := newClaims(t)
	whole.mustApply()
	whole.effects = 0
	if _, err := whole.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= whole.effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newClaims(t)
			w.mustApply()
			w.cutRun(n, w.remove)
			if _, err := w.remove(t.Context()); err != nil || !maps.Equal(whole.state(), w.state()) || w.left() != data.String() {
				t.Errorf("the next one ends with %v and %s, and leaves %q", err, names(w.state()), w.left())
			}
		})
	}
}
