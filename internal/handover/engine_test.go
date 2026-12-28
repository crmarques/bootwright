package handover

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
)

// load reads the platform of the tests of the package addon.
func load(t *testing.T, change func(fstest.MapFS)) (*input.Model, fstest.MapFS) {
	t.Helper()
	build, repository := fstest.MapFS{}, fstest.MapFS{}
	add := func(into fstest.MapFS, from fs.FS, folder string) {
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
	add(build, bootwright.Files, "apis")
	add(build, os.DirFS("../input/testdata/build"), ".")
	add(build, os.DirFS("../addon/testdata"), "addons")
	add(repository, os.DirFS("../addon/testdata/platform"), ".")
	if change != nil {
		change(repository)
	}
	set, err := definition.Load(build, nil)
	if err != nil {
		t.Fatal(err)
	}
	model, err := input.Load(repository, set)
	if err != nil {
		t.Fatal(err)
	}
	return model, repository
}

func runs(t *testing.T, model *input.Model, repository fs.FS) map[string]*addon.Run {
	t.Helper()
	var tools addon.Tools
	for name, path := range map[string]*string{"kustomize": &tools.Kustomize, "helm": &tools.Helm} {
		found, err := exec.LookPath(name)
		for _, root := range []string{"../../../..", "../.."} { // of the build: the main checkout of a worktree, and this one
			own, _ := filepath.Abs(filepath.Join(root, ".cache", "render", name))
			if _, none := os.Stat(own); none == nil {
				found, err = own, nil
			}
		}
		if err != nil {
			t.Skipf("this test needs the program `%s`: run `make build` first", name)
		}
		*path = found
	}
	cluster := kubetest.Start(t).Connect(t)
	all := map[string]*addon.Run{}
	for _, one := range model.RunsOn(model.Object("KubernetesCluster", "west")) {
		r := addon.New(model, one, repository, func(string) map[string]any { return map[string]any{"appsDomain": "apps.west.example.test"} })
		r.Cluster, r.Tools = cluster, tools
		all[one.Binding.Name] = r
	}
	return all
}

// Proves: ENGINE-61, ENGINE-73, ENGINE-74
func TestApplications(t *testing.T) {
	t.Parallel()
	model, repository := load(t, func(files fstest.MapFS) {
		base := files["input-files/gitrepository-base.yaml"]
		base.Data = append(base.Data, "\n  sync:\n    prune: true\n"...)
		content := files["input-files/addon-content.yaml"]
		content.Data = []byte(strings.Replace(string(content.Data), "  gitOps:\n", "  gitOps:\n    existing:\n      - apiVersion: v1\n        kind: ConfigMap\n        namespace: operator\n        name: own\n\n", 1))
	})
	all := runs(t, model, repository)
	all["sample"].Last = store.Record{Objects: []store.Object{
		{Step: "login", APIVersion: "v1", Kind: "Secret", Namespace: "sample", Name: "login", UID: "uid-0"},
		{Step: "base", APIVersion: "v1", Kind: "Namespace", Name: "sample", UID: "uid-1"},
		{Step: "instance", APIVersion: "v1", Kind: "ConfigMap", Namespace: "sample", Name: "extra", UID: "uid-2"}}}
	needs := map[string][]string{all["forge"].ID(): {all["engine"].ID(), "KubernetesCluster/west"}, all["engine"].ID(): {all["forge"].ID()}}
	careful := Careful(model, func(id string) []string { return needs[id] })
	if want := map[string]bool{all["forge"].ID(): true, all["engine"].ID(): true}; !maps.Equal(careful, want) {
		t.Errorf("without a sync that repairs: %v", careful)
	}
	branch := fstest.MapFS{"clusters/west/sample-base.yaml": {Data: []byte("kind: Application\nspec:\n  prune: false\n")}}
	applied := func(run *addon.Run, s *definition.Step) (any, error) { return run.Applied(t.Context(), s) }
	list, err := Applications([]*addon.Run{all["content"], all["engine"], all["forge"], all["sample"]}, careful, branch, applied)
	if err != nil {
		t.Fatal(err)
	}
	object := func(version, kind, namespace, name, uid string, more ...any) kube.Object {
		metadata := map[string]any{"name": name, "uid": uid}
		if namespace != "" {
			metadata["namespace"] = namespace
		}
		o := kube.Object{"apiVersion": version, "kind": kind, "metadata": metadata}
		for i := 0; i < len(more); i += 2 {
			o[more[i].(string)] = more[i+1]
		}
		return o
	}
	space := object("v1", "Namespace", "", "sample", "uid-1")
	space["metadata"].(map[string]any)["labels"] = map[string]any{"purpose": "test"}
	want := []any{
		map[string]any{"name": "content", "repository": "base", "path": "operator", "selfHeal": true, "prune": true,
			"existing": []any{map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "namespace": "operator", "name": "own"}}},
		map[string]any{"name": "forge-server", "repository": "base", "path": "forge/clusters/west/server", "selfHeal": false, "prune": false, "objects": []any{}},
		map[string]any{"name": "sample-base", "repository": "base", "path": "sample/clusters/west/base", "selfHeal": true, "prune": true, "objects": []any{space},
			"file": map[string]any{"kind": "Application", "spec": map[string]any{"prune": false}}},
		map[string]any{"name": "sample-instance", "repository": "base", "path": "sample/clusters/west/instance", "selfHeal": true, "prune": true,
			"objects": []any{object("v1", "ConfigMap", "sample", "extra", "uid-2", "data", map[string]any{"text": "more"})}},
	}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("got\n%v\nwant\n%v", list, want)
	}
	branch["clusters/west/content.yaml"] = &fstest.MapFile{Data: []byte("a: [")}
	_, err = Applications([]*addon.Run{all["content"]}, careful, branch, applied)
	wantCode(t, err, "engine.invalid", "clusters/west/content.yaml")
}

// Proves: ENGINE-78
func TestAdded(t *testing.T) {
	t.Parallel()
	model, _ := load(t, nil)
	cluster := model.Object("KubernetesCluster", "west")
	if list, _, err := Added(model, cluster, fstest.MapFS{}); err != nil || list == nil || len(list) > 0 {
		t.Errorf("a new branch: %v, %v", list, err)
	}
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	branch := fstest.MapFS{
		"clusters/west/sample-base.yaml": file("a: 1\n"), "clusters/west/sample-instance.yaml": file("a: 1\n"), "clusters/west/forge-server.yaml": file("a: 1\n"), // of runs
		"clusters/west/content.yaml": file("a: 1\n"), "clusters/west/README.md": file("# West\n"), "clusters/west/more/deep.yaml": file("a: 1\n"),
		"clusters/west/folder.yaml/x.txt": file(""), "clusters/east/other.yaml": file("a: 1\n"), "other.yaml": file("a: 1\n"),
		"clusters/west/tool-more.yaml": file("n: 2\n"), "clusters/west/tool.yaml": file("---\nkind: Application\nspec: {n: 1}\n"),
		"clusters/west/.tool-source.yaml": file("n: 3\n"), "clusters/west/sample.yaml": file("n: 4\n"),
	}
	list, _, err := Added(model, cluster, branch)
	want := []any{
		map[string]any{"name": ".tool-source", "file": map[string]any{"n": int64(3)}},
		map[string]any{"name": "sample", "file": map[string]any{"n": int64(4)}},
		map[string]any{"name": "tool", "file": map[string]any{"kind": "Application", "spec": map[string]any{"n": int64(1)}}},
		map[string]any{"name": "tool-more", "file": map[string]any{"n": int64(2)}},
	}
	if err != nil || !reflect.DeepEqual(list, want) {
		t.Errorf("got %v, %v", list, err)
	}
	for name, text := range map[string]string{"empty": "", "only a comment": "# nothing\n", "a list": "- a: 1\n", "a text": "hello\n", "no YAML": "a: [", "two": "a: 1\n---\nb: 2\n",
		"a broken second one": "a: 1\n---\nb: [", "a key that is no text": "a:\n  1: x\n"} {
		branch["clusters/west/wrong.yaml"] = file(text)
		_, _, err := Added(model, cluster, branch)
		if wantCode(t, err, "engine.invalid", "clusters/west/wrong.yaml"); fail.All(err)[0].File != "clusters/west/wrong.yaml" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The Git server is a workload of a group, so the engine of the primary has two folders. That of the other member reads both.
//
// Proves: GROUPS-8, GROUPS-9, ENGINE-74, ENGINE-78
func TestTheFolderOfAGroup(t *testing.T) {
	t.Parallel()
	model, repository := load(t, func(files fstest.MapFS) {
		change := func(name, old, now string) {
			one := files["input-files/"+name]
			one.Data = []byte(strings.Replace(string(one.Data), old, now, 1))
		}
		files["input-files/pair.yaml"] = &fstest.MapFile{Data: []byte("apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: pair\n\nspec:\n  clusterRefs:\n    - east\n    - west\n\n  primaryRef: west\n")}
		files["input-files/east.yaml"] = &fstest.MapFile{Data: bytes.Replace(files["input-files/kubernetescluster-west.yaml"].Data, []byte("name: west"), []byte("name: east"), 1)}
		change("addon-forge.yaml", "kind: KubernetesCluster\n\n    names:\n      - west", "kind: ClusterGroup\n\n    names:\n      - pair")
		change("addon-engine.yaml", "      - west", "      - west\n      - east")
		change("addon-sample.yaml", "      - west", "      - west\n      - east")
	})
	const forge = "AddonBinding/forge on ClusterGroup/pair"
	needs := map[string][]string{forge: {"AddonBinding/engine on KubernetesCluster/east", "KubernetesCluster/west"}}
	careful := Careful(model, func(id string) []string { return needs[id] })
	if want := map[string]bool{forge: true, "AddonBinding/engine on KubernetesCluster/east": true}; !maps.Equal(careful, want) {
		t.Errorf("without a sync that repairs: %v", careful)
	}
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	branch := fstest.MapFS{"clusters/pair/forge-server.yaml": file("n: 1\n"), "clusters/pair/tool.yaml": file("n: 2\n"), "clusters/west/more.yaml": file("n: 3\n"),
		"clusters/west/content.yaml": file("n: 4\n"), "clusters/east/other.yaml": file("n: 5\n")}
	run := addon.New(model, model.Runs[slices.IndexFunc(model.Runs, func(run *input.Run) bool { return run.ID() == forge })], repository, func(string) map[string]any { return nil })
	list, err := Applications([]*addon.Run{run}, careful, branch, func(*addon.Run, *definition.Step) (any, error) { return []any{}, nil })
	if want := []any{map[string]any{"name": "forge-server", "group": "pair", "repository": "base", "path": "forge/clusters/pair/server", "selfHeal": false, "prune": false,
		"objects": []any{}, "file": map[string]any{"n": int64(1)}}}; err != nil || !reflect.DeepEqual(list, want) {
		t.Errorf("got %v, %v", list, err)
	}
	ofGroup := map[string]any{"name": "tool", "group": "pair", "file": map[string]any{"n": int64(2)}}
	for cluster, want := range map[string][]any{
		"west": {map[string]any{"name": "more", "file": map[string]any{"n": int64(3)}}, ofGroup},
		"east": {map[string]any{"name": "other", "file": map[string]any{"n": int64(5)}}},
	} {
		list, others, err := Added(model, model.Object("KubernetesCluster", cluster), branch)
		if err != nil || !reflect.DeepEqual(list, want) || cluster == "west" && len(others) > 0 || cluster == "east" && !reflect.DeepEqual(others, []any{ofGroup}) {
			t.Errorf("only Git has for %s %v, and others have %v, %v", cluster, list, others, err)
		}
	}
	// One name is one application of an engine, so it is only in one of the folders, for every member.
	for name, cluster := range map[string]string{"clusters/west/tool.yaml": "west", "clusters/west/forge-server.yaml": "west", "clusters/pair/content.yaml": "west",
		"clusters/east/tool.yaml": "east", "clusters/east/forge-server.yaml": "east"} {
		both := maps.Clone(branch)
		both[name] = file("n: 6\n")
		_, _, err := Added(model, model.Object("KubernetesCluster", cluster), both)
		wantCode(t, err, "engine.invalid", strings.TrimSuffix(filepath.Base(name), ".yaml"))
	}
}

// Proves: GIT-85, GIT-90
func TestParts(t *testing.T) {
	t.Parallel()
	model, repository := load(t, func(files fstest.MapFS) {
		files["gitops-repos/base/sample/clusters/west/instance/values.yaml"] = &fstest.MapFile{Data: []byte("mine: true\n")}
	})
	all := runs(t, model, repository)
	parts, err := Parts(all["sample"])
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(parts)); !slices.Equal(got, []string{"sample/clusters/west/base", "sample/clusters/west/instance", "sample/common/base", "sample/common/instance"}) {
		t.Errorf("got %v", got)
	}
	if own := parts["sample/clusters/west/instance"]; len(own) != 1 || string(own["sample/clusters/west/instance/values.yaml"]) != "mine: true\n" {
		t.Errorf("got %v", own)
	}
	if parts, err = Parts(all["content"]); err != nil || len(parts["operator"]) != 1 {
		t.Errorf("%v, %v", parts, err)
	}
	if parts, err = Parts(all["engine"]); err != nil || len(parts) > 0 {
		t.Errorf("the engine itself never goes to Git: %v, %v", parts, err)
	}
	r := New(model, model.Object("GitRepository", "base"))
	if r.URL != "https://git.example.test/platform/base.git" || r.Branch != "main" || !strings.HasPrefix(r.host(), "git.") {
		t.Errorf("got %+v", r)
	}
	r.Read, r.Trust = Login{"git", "/run/private"}, []byte("PEM")
	want := map[string]any{"name": "base", "url": r.URL, "branch": "main", "engine": false, "access": map[string]any{"admin": true}, "trustBundle": "PEM",
		"login": map[string]any{"username": "git", "password": "/run/private"}}
	if got := r.Input(false); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}
