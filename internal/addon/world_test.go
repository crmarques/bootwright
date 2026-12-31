package addon_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
)

const mark = "123e4567-e89b-42d3-a456-426614174000/demo/AddonBinding/sample@KubernetesCluster/west"

// program finds a tool: the one of the build when `make build` made it, else that of this host. The tests that need it
// say so and stop when there is none.
func program(t testing.TB, name string) string {
	t.Helper()
	for _, root := range []string{"../..", "../../../.."} { // this checkout, and the main one of a worktree
		path, _ := filepath.Abs(filepath.Join(root, ".cache", "render", name))
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("this test needs the program `%s`: run `make build` first", name)
	}
	return path
}

func tools(t testing.TB) addon.Tools {
	return addon.Tools{Kustomize: program(t, "kustomize"), Helm: program(t, "helm"), Work: t.TempDir()}
}

func copyTo(t testing.TB, into fstest.MapFS, from fs.FS, folder string) {
	t.Helper()
	err := fs.WalkDir(from, folder, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(from, name)
		into[name] = &fstest.MapFile{Data: data}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// world is one run of the add-on `sample` on a cluster, with the record that a caller keeps for it.
type world struct {
	t      testing.TB
	api    *kubetest.Server
	tools  addon.Tools
	build  fstest.MapFS
	input  fstest.MapFS
	record store.Record
	calls  []string         // of programs
	answer string           // of `read` of the program
	agreed []string         // what the operator accepted to lose
	lost   [][]string       // what a run said that it takes away
	news   []string         // the secret inputs with a value of a new unit, and the new clusters
	east   *kubetest.Server // the second member of a group, when the run is a workload

	effects int // so far: writes to the cluster and to the record, and calls of programs
	cutAt   int // the process dies right after this effect, before it knows how it ended
	stop    context.CancelCauseFunc
	dead    bool
}

var errCut = errors.New("the process was killed")

func newWorld(t testing.TB) *world {
	w := &world{t: t, api: kubetest.Start(t), tools: tools(t), build: fstest.MapFS{}, input: fstest.MapFS{}, answer: "present"}
	copyTo(t, w.build, bootwright.Files, "apis")
	copyTo(t, w.build, os.DirFS("../input/testdata/build"), ".")
	copyTo(t, w.build, os.DirFS("testdata"), "addons")
	copyTo(t, w.input, os.DirFS("testdata/platform"), ".")
	w.api.Late = 2
	w.api.After = func(o kube.Object) {
		if o["kind"] == "Sample" {
			o["status"] = map[string]any{"replicas": o["spec"].(map[string]any)["replicas"], "observedGeneration": o["metadata"].(map[string]any)["generation"],
				"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}
		}
		w.effect()
	}
	w.put("Namespace", "", "platform", nil)
	w.put("ConfigMap", "platform", "made-by-the-cluster", map[string]any{"own": "1"})
	w.effects = 0
	return w
}

// effect counts, and says whether the process dies here.
func (w *world) effect() bool {
	w.effects++
	if w.stop == nil || w.effects != w.cutAt {
		return false
	}
	w.dead = true
	w.stop(errCut)
	return true
}

func (w *world) put(kind, namespace, name string, data map[string]any) kube.Object {
	return w.api.Put(object(kind, namespace, name, data))
}

func object(kind, namespace, name string, data map[string]any) kube.Object {
	o := kube.Object{"apiVersion": "v1", "kind": kind, "metadata": map[string]any{"name": name}}
	if namespace != "" {
		o["metadata"].(map[string]any)["namespace"] = namespace
	}
	if data != nil {
		o["data"] = data
	}
	return o
}

// change replaces a text in a file of the build or of the input.
func (w *world) change(name, old, new string) {
	w.t.Helper()
	for _, files := range []fstest.MapFS{w.build, w.input} {
		if file := files[name]; file != nil {
			if !strings.Contains(string(file.Data), old) {
				w.t.Fatalf("%s does not hold %q", name, old)
			}
			files[name] = &fstest.MapFile{Data: []byte(strings.Replace(string(file.Data), old, new, 1))}
			return
		}
	}
	w.t.Fatalf("there is no file %s", name)
}

func (w *world) run() *addon.Run { return w.runOf("sample") }

func (w *world) runOf(name string) *addon.Run {
	w.t.Helper()
	set, err := definition.Load(w.build, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	model, err := input.Load(w.input, set)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, one := range model.Runs {
		if one.Binding.Name == name && one.On(model.Object("KubernetesCluster", "west")) {
			r := addon.New(model, one, w.input, func(id string) map[string]any {
				return map[string]map[string]any{"KubernetesCluster/west": {"appsDomain": "apps.west.example.test", "apiURL": "https://api.west.example.test:6443"}}[id]
			})
			r.Build, r.Mark, r.Cluster, r.Tools, r.Last = w.build, mark, w.api.Connect(w.t), w.tools, w.record
			if w.east != nil {
				r.Members = map[string]*kube.Cluster{west: r.Cluster, east: w.east.Connect(w.t)}
			}
			return r
		}
	}
	w.t.Fatal("the run is missing")
	return nil
}

func (w *world) keeper() addon.Keeper {
	act := func(work func()) error {
		if !w.dead {
			work()
		}
		if w.dead || w.effect() {
			return errCut
		}
		return nil
	}
	return addon.Keeper{
		Step: func(string) {},
		Objects: func(all []store.Object) error {
			return act(func() { w.record.Objects = all })
		},
		Lost: func(lost []string) error {
			w.lost = append(w.lost, lost)
			for _, text := range lost {
				if !slices.Contains(w.agreed, text) {
					return fail.New("safety.no-consent", "More would be lost than the question showed: %s.", text)
				}
			}
			return nil
		},
		Done: func(step string) error {
			return act(func() { w.record.Steps = append(w.record.Steps, step) })
		},
		Program: func(_ context.Context, p addon.Program) (*call.Result, error) {
			result := &call.Result{Answer: w.answer}
			if w.answer == "partial" {
				result.Reason = fail.New("build.failed", "It is not ready.")
			}
			return result, act(func() {
				w.calls = append(w.calls, p.Operation)
				if p.Operation == "program" {
					result.Answer, result.Outputs = "", map[string]any{"address": "192.0.2.1"}
				}
				target := "KubernetesCluster/west"
				if w.east != nil {
					target = "ClusterGroup/pair"
				}
				if fmt.Sprint(p.Inputs["objects"], p.Inputs["config"], p.Inputs["target"]) != "map[server:GitServer/forge] map[size:small]"+target || p.Limit <= 0 {
					w.t.Errorf("a program gets %v", p.Inputs)
				}
			})
		},
		Secret: func(from definition.PlacedSecret) (map[string][]byte, error) {
			switch {
			case from.Input == "login":
				return map[string][]byte{"username": []byte("somebody"), "password": []byte("secret-word")}, nil
			case from.Step == "check" && from.Output == "token" && slices.Contains(w.calls, "program"):
				return map[string][]byte{"token": []byte("secret-token")}, nil
			}
			return nil, fmt.Errorf("nobody has the secret %+v", from)
		},
		New: func(input, cluster string) bool {
			return slices.Contains(w.news, input) || slices.Contains(w.news, cluster)
		},
	}
}

func (w *world) apply(ctx context.Context) (map[string]any, error) {
	r, k := w.run(), w.keeper()
	w.record.Steps = nil
	return r.Apply(ctx, k)
}

func (w *world) mustApply() map[string]any {
	w.t.Helper()
	outputs, err := w.apply(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	return outputs
}

// cutRun runs until the effect n.
func (w *world) cutRun(n int, work func(context.Context) (map[string]any, error)) {
	w.t.Helper()
	ctx, stop := context.WithCancelCause(w.t.Context())
	defer stop(nil)
	w.effects, w.cutAt, w.stop, w.dead = 0, n, stop, false
	_, err := work(ctx)
	w.stop = nil
	if !w.dead || !errors.Is(err, errCut) {
		w.t.Errorf("the cut at effect %d gives %v", n, err)
	}
	w.dead = false
}

// state gives every object of the cluster without what differs from one run to another. Those of the second member have its
// name.
func (w *world) state() map[string]string {
	state := stateOf(w.api)
	if w.east != nil {
		for name, text := range stateOf(w.east) {
			state[name+" on "+east] = text
		}
	}
	return state
}

func stateOf(api *kubetest.Server) map[string]string {
	state := map[string]string{}
	for _, name := range api.Names() {
		var ref kube.Ref
		what, space, _ := strings.Cut(name, " in ")
		ref.Kind, ref.Name, _ = strings.Cut(what, "/")
		ref.Namespace, ref.APIVersion = space, map[string]string{"Sample": "example.test/v1", "CustomResourceDefinition": "apiextensions.k8s.io/v1"}[ref.Kind]
		o := api.Get(ref)
		metadata := o["metadata"].(map[string]any)
		delete(metadata, "uid")
		delete(metadata, "generation")
		if status, ok := o["status"].(map[string]any); ok {
			delete(status, "observedGeneration")
		}
		state[name] = fmt.Sprint(o)
	}
	return state
}

// checkRecord compares the record with the cluster (ADDONS-34).
func (w *world) checkRecord(finished bool) {
	w.t.Helper()
	named := map[string]bool{}
	for _, o := range w.record.Objects {
		ref := kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name}
		api, name := w.api, ref.String()
		if o.Cluster == east {
			api, name = w.east, name+" on "+east
		}
		if (o.Cluster == "") != (w.east == nil) {
			w.t.Errorf("the record has %s on %q", ref, o.Cluster)
		}
		named[name] = true
		if live := api.Get(ref); finished && (live == nil || kube.Text(live, "metadata.uid") != o.UID) {
			w.t.Errorf("the record has the UID %q for %s, the cluster has %q", o.UID, ref, kube.Text(live, "metadata.uid"))
		}
	}
	for name, text := range w.state() {
		if strings.Contains(text, call.OwnerLabelName) && !named[name] {
			w.t.Errorf("%s has our mark and is not in the record", name)
		}
	}
}

func names(m map[string]string) string { return strings.Join(slices.Sorted(maps.Keys(m)), ", ") }
