package addon_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/kube"
)

func (w *world) connect(ctx context.Context) (map[string]any, error) {
	return w.run().Connect(ctx, w.keeper())
}

// A finished add-on runs its programs again, and places the Secrets with a new value. All else belongs to Git, or to a
// person, by now.
//
// Proves: ADDONS-34, BUILD-22, BUILD-23
func TestConnect(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	outputs := w.mustApply()
	ref := func(kind, name string) kube.Ref {
		return kube.Ref{APIVersion: "v1", Kind: kind, Namespace: "sample", Name: name}
	}
	space := kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "sample"}
	// Git owns the content: the marks of Bootwright are gone, and somebody has changed it and added an object.
	for _, one := range []kube.Ref{space, ref("ConfigMap", "settings")} {
		o := w.api.Get(one)
		delete(o["metadata"].(map[string]any), "labels")
		if one.Kind == "ConfigMap" {
			o["data"] = map[string]any{"channel": "of the people"}
		}
		w.api.Put(o)
	}
	w.api.Remove(ref("ConfigMap", "extra"))
	old := w.api.Get(ref("Secret", "login"))
	old["data"] = map[string]any{"username": "b2xk", "password": "b2xk"}
	w.api.Put(old)
	w.put("ConfigMap", "sample", "later", nil)
	before, record := w.state(), fmt.Sprint(w.record)

	w.api.Writes, w.calls = nil, nil
	again, err := w.connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(again) != fmt.Sprint(outputs) || !slices.Equal(w.calls, []string{"program"}) || !slices.Equal(w.api.Writes, []string{"apply Secret/token in sample"}) {
		t.Errorf("without a new login: outputs %v, calls %v, writes %v", again, w.calls, w.api.Writes)
	}
	if fmt.Sprint(w.record) != record || !maps.Equal(before, w.state()) {
		t.Errorf("without a new login, the record is %v and the cluster has %v", w.record, w.state())
	}

	w.api.Writes, w.calls, w.news = nil, nil, []string{"login"}
	if again, err = w.connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(again) != fmt.Sprint(outputs) || !slices.Equal(w.calls, []string{"program"}) || !slices.Equal(w.api.Writes, []string{"apply Secret/login in sample", "apply Secret/token in sample"}) {
		t.Errorf("outputs %v, calls %v, writes %v", again, w.calls, w.api.Writes)
	}
	if fmt.Sprint(w.record) != record {
		t.Errorf("the record was %s\nand is %v", record, w.record)
	}
	after := w.state()
	if text := after["Secret/login in sample"]; !strings.Contains(text, "c2VjcmV0LXdvcmQ=") {
		t.Errorf("the login is %s", text)
	}
	delete(before, "Secret/login in sample")
	delete(after, "Secret/login in sample")
	if !maps.Equal(before, after) {
		t.Errorf("it changed more than the login:\n%v\n%v", before, after)
	}

	// A Secret goes nowhere before the step in front of it is ready, also when nothing is applied there.
	w.api.Remove(ref("ConfigMap", "settings"))
	w.api.Remove(ref("Secret", "token"))
	short, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if _, err := w.connect(short); err == nil || w.api.Get(ref("Secret", "token")) != nil || w.api.Get(ref("ConfigMap", "settings")) != nil {
		t.Errorf("it goes on without a step that is not ready: %v", err)
	}

	// Somebody else has a Secret with this name now.
	w.put("ConfigMap", "sample", "settings", nil)
	w.put("Secret", "sample", "token", nil)
	_, err = w.connect(t.Context())
	wantCode(t, err, "safety.foreign", "Secret/token in sample")
}

// Proves: ADDONS-34, BUILD-23
func TestInterruptConnectAnywhere(t *testing.T) {
	t.Parallel()
	whole := newWorld(t)
	whole.mustApply()
	whole.effects, whole.news = 0, []string{"login"}
	if _, err := whole.connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	want, effects := whole.state(), whole.effects
	if effects < 3 {
		t.Fatalf("only %d effects", effects)
	}
	for n := 1; n <= effects; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.mustApply()
			w.news = whole.news
			w.api.Remove(kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "sample", Name: "token"})
			w.cutRun(n, w.connect)
			if _, err := w.connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.checkRecord(true)
			if !maps.Equal(want, w.state()) || len(w.record.Steps) != 5 {
				t.Errorf("the cluster ends with %s, the record with %v", names(w.state()), w.record.Steps)
			}
			if err := w.runOf("sample").Remove(t.Context(), w.keeper()); err != nil || len(w.record.Objects) > 0 {
				t.Errorf("a removal does not take it away: %v, %v", err, w.record.Objects)
			}
		})
	}
}
