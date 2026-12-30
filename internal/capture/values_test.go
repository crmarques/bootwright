package capture

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

const (
	cacheFile   = "input-files/addons/cache.yaml"
	cacheOnHub  = "AddonBinding/cache on KubernetesCluster/hub"
	cacheOnWest = "AddonBinding/cache on KubernetesCluster/west"
)

// withCache binds the add-on `cache` to two clusters. Its content goes to the repository `base`.
func withCache(files map[string]string) {
	files[cacheFile] = `apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: cache

spec:
  addon: cache

  targets:
    kind: KubernetesCluster

    names:
      - hub
      - west

  gitOps:
    repositoryRef: base

  inputs:
    values:
      # Tested in March.
      version: "4.20" # with the vendor
      replicas: 3

      zones:
        - name: a # the old one
        - name: b
          weight: 20
`
}

// inBranch changes a text in files of the branch of `base`, each given with the old and the new text.
func (w *world) inBranch(edits ...[3]string) string {
	w.Helper()
	return w.push("platform/base", func(folder string) {
		for _, e := range edits {
			path := filepath.Join(folder, e[0])
			data, err := os.ReadFile(path)
			w.Must(err)
			if strings.Count(string(data), e[1]) != 1 {
				w.Fatalf("%s has %q %d times:\n%s", e[0], e[1], strings.Count(string(data), e[1]), data)
			}
			w.Must(os.WriteFile(path, []byte(strings.Replace(string(data), e[1], e[2], 1)), 0o644))
		}
	})
}

// upgrade does what people do for a new version: they change Git, and the cluster follows.
func (w *world) upgrade(cluster, old, now string) {
	w.Helper()
	w.inBranch([3]string{"cache/clusters/" + cluster + "/operator/inputs.yaml", old, now}, [3]string{"cache/clusters/" + cluster + "/instance/values.yaml", old, now})
	values := w.Thing("cache/" + cluster)["values"].(in)
	w.Change("cache/"+cluster, in{"values": merged(values, in{"version": now})})
}

func merged(old, now in) in {
	all := maps.Clone(old)
	maps.Copy(all, now)
	return all
}

// inputDiff gives the changed lines of `input-files/` in the last commit.
func (w *world) inputDiff() string {
	w.Helper()
	var lines []string
	for _, line := range strings.Split(buildtest.Git(w, w.path("input"), "diff", "--unified=0", "HEAD^", "HEAD", "--", "input-files"), "\n") {
		if (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) && !strings.HasPrefix(line, "+++") && !strings.HasPrefix(line, "---") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// Proves: CAPTURE-10, CAPTURE-5, CAPTURE-7
func TestAnUpgradeInGitComesBackAfterALoss(t *testing.T) {
	t.Parallel()
	w, _ := builtWorld(t, withCache)
	built := w.Head()

	w.upgrade("west", "4.20", "4.21")
	found, err := w.capture(t.Context(), nil)
	w.Must(err)
	if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.version="4.21"`}) || !found.Differs() || w.Head() != built {
		t.Fatal(got)
	}
	if v := found.Values[0]; v.Old != "4.20" || v.File != cacheFile {
		t.Errorf("%+v", v)
	}
	w.wantLeft(found)
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	if got := w.inputDiff(); got != `+
+  overrides:
+    - targets:
+        names:
+          - west
+      inputs:
+        values:
+          version: "4.21"` {
		t.Error(got)
	}
	r := w.records()
	if r[cacheOnWest].Known.Commit != w.Head() || r[cacheOnWest].Known.Digest == r[cacheOnWest].Built.Digest || r[cacheOnHub].Known.Digest != r[cacheOnHub].Built.Digest {
		t.Errorf("the records are %+v and %+v", r[cacheOnWest], r[cacheOnHub])
	}
	if west, hub := r[cacheOnWest].Facts["installed"], r[cacheOnHub].Facts["installed"]; west != "4.21" || hub != "4.20" { // they repeat an input
		t.Errorf("they give others the versions %v and %v", west, hub)
	}

	// Nothing is left to do for `capture` and `apply`.
	quiet := func() {
		t.Helper()
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if found.Differs() || found.Writes() {
			t.Errorf("a second look finds %s", text(found))
		}
		if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
			t.Errorf("apply builds %q: %s", again, everything(err))
		}
	}
	quiet()

	// The last cluster follows, so the shared value is the new one. The override stays.
	w.upgrade("hub", "4.20", "4.21")
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	if got := w.inputDiff(); got != "-      version: \"4.20\" # with the vendor\n+      version: \"4.21\" # with the vendor" {
		t.Error(got)
	}
	quiet()

	// The disaster: the programs of the add-on get the version that Git has.
	w.Must(w.destroy(t.Context()))
	_, err = w.apply(t.Context())
	w.Must(err)
	for _, cluster := range []string{"hub", "west"} {
		if got := w.Thing("cache/" + cluster)["values"].(in)["version"]; got != "4.21" {
			t.Errorf("the program on %s got %v", cluster, got)
		}
	}
	quiet()
}

func TestWhatGitHasForAnAddOn(t *testing.T) {
	t.Parallel()
	w, restore := builtWorld(t, withCache)
	before := w.known()
	run := func(name string, test func(t *testing.T)) {
		t.Run(name, func(t *testing.T) {
			restore()
			test(t)
		})
	}
	const west = "cache/clusters/west/"

	run("every cluster has the new version", func(t *testing.T) { // Proves: CAPTURE-10
		w.upgrade("west", "4.20", "4.21")
		w.upgrade("hub", "4.20", "4.21")
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if len(found.Values) != 2 || w.inputDiff() != "-      version: \"4.20\" # with the vendor\n+      version: \"4.21\" # with the vendor" {
			t.Error(changed(found), w.inputDiff())
		}
		if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
			t.Errorf("apply builds %q: %s", again, everything(err))
		}
	})

	run("the cluster does not run it yet", func(t *testing.T) { // Proves: CAPTURE-10
		w.upgrade("west", "4.20", "4.21")
		w.Change("cache/west", in{"values": in{"version": "4.20"}})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		w.wantLeft(found, "incomplete "+cacheOnWest)
		if len(found.Left) == 1 && !strings.Contains(found.Left[0].About, "The version is 4.20, not 4.21.") || len(found.Values) != 1 {
			t.Error(text(found))
		}
	})

	run("the cluster gives no answer, or its add-on is gone", func(t *testing.T) { // Proves: CAPTURE-10
		w.upgrade("west", "4.20", "4.21")
		w.upgrade("hub", "4.20", "4.21")
		w.answers(in{"unit": cacheOnWest, "answer": "unknown"})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if got := changed(found); !slices.Equal(got, []string{cacheOnHub + ` spec.inputs.version="4.21"`}) || len(found.NoAnswer) != 1 {
			t.Error(got, found.NoAnswer)
		}
		if w.known()[cacheOnWest] != before[cacheOnWest] {
			t.Error("the record takes a value that nothing proves")
		}
		if got := w.inputDiff(); !strings.Contains(got, "+          - hub\n") || strings.Contains(got, "west") {
			t.Error(got)
		}
	})

	run("only one cluster is asked", func(t *testing.T) { // Proves: CAPTURE-10, CAPTURE-9
		w.upgrade("west", "4.20", "4.21")
		w.upgrade("hub", "4.20", "4.21")
		found, err := w.capture(t.Context(), yes, cacheOnWest)
		w.Must(err)
		if len(found.Values)+len(found.Branches) > 0 { // the branch is not asked either
			t.Error(changed(found), found.Branches)
		}
		found, err = w.capture(t.Context(), yes, "GitRepository/base", cacheOnWest)
		w.Must(err)
		if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.version="4.21"`}) || w.known()[cacheOnHub] != before[cacheOnHub] {
			t.Error(got)
		}
	})

	run("a branch that came without its values", func(t *testing.T) { // Proves: CAPTURE-10
		w.upgrade("west", "4.20", "4.21")
		_, err := w.capture(t.Context(), yes, "GitRepository/base")
		w.Must(err)
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.version="4.21"`}) || len(found.Branches) > 0 {
			t.Error(got, found.Branches)
		}
	})

	run("a number, a boolean and a default", func(t *testing.T) { // Proves: CAPTURE-10
		w.inBranch([3]string{west + "operator/inputs.yaml", `replicas: "3"`, `replicas: "5"`}, [3]string{west + "operator/inputs.yaml", `debug: "false"`, `debug: "true"`})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.replicas=5`, cacheOnWest + ` spec.inputs.debug=true`}) {
			t.Error(got)
		}
		if got := w.inputDiff(); !strings.HasSuffix(got, "+        values:\n+          replicas: 5\n+          debug: true") {
			t.Error(got)
		}
	})

	run("a chart has a list", func(t *testing.T) { // Proves: CAPTURE-10
		w.inBranch([3]string{west + "instance/values.yaml", "weight: 10", "weight: 15"})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.zones=[{"name":"a","weight":15},{"name":"b","weight":20}]`}) {
			t.Error(got)
		}
		if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
			t.Errorf("apply builds %q: %s", again, everything(err))
		}
	})

	run("two steps do not have the same", func(t *testing.T) { // Proves: CAPTURE-10
		w.inBranch([3]string{west + "instance/values.yaml", "4.20", "4.21"}, [3]string{west + "operator/inputs.yaml", `"3"`, `"4"`})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		w.wantLeft(found, "disputed "+cacheOnWest+" spec.inputs.version")
		if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.replicas=4`}) || strings.Contains(w.inputDiff(), "version") {
			t.Error(got, w.inputDiff())
		}
	})

	run("the operator has corrected the binding", func(t *testing.T) { // Proves: CAPTURE-10, CAPTURE-5
		w.upgrade("west", "4.20", "4.21")
		w.upgrade("hub", "4.20", "4.21")
		w.edit(cacheFile, "4.20", "4.21")
		w.Commit()
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if len(found.Values) > 0 || len(found.Edited) != 2 || !found.Edited[0].Proved || !found.Edited[1].Proved {
			t.Error(changed(found), found.Edited)
		}
		if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
			t.Errorf("apply builds %q: %s", again, everything(err))
		}
	})

	run("what the binding does not give", func(t *testing.T) { // Proves: CAPTURE-10
		w.push("teams/shared", func(folder string) {
			file := filepath.Join(folder, "consumer/clusters/west/place/inputs.yaml")
			data, err := os.ReadFile(file)
			w.Must(err)
			w.Must(os.WriteFile(file, []byte(strings.Replace(string(data), "192.0.2.99", "192.0.2.98", 1)), 0o644))
		})
		w.inBranch([3]string{west + "operator/inputs.yaml", "appsDomain: ", "appsDomain: other."})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		w.wantLeft(found, "notGiven "+cacheOnWest+" target.appsDomain", "notGiven AddonBinding/consumer on KubernetesCluster/west spec.inputs.server")
		if len(found.Values) > 0 || w.inputDiff() != "" || !found.Differs() {
			t.Error(changed(found), w.inputDiff())
		}
	})

	run("a value of the keyring", func(t *testing.T) { // Proves: CAPTURE-10, CAPTURE-8
		// It is in the input already, and must not go to one more place.
		w.edit("gitops-repos/base/"+west+"operator/inputs.yaml", "4.20", "a-password-of-the-hardware")
		head := w.Commit()
		_, err := w.capture(t.Context(), yes, cacheOnWest)
		if fail.Code(err) != "capture.invalid" || !strings.Contains(everything(err), "Secret/hardware") || strings.Contains(everything(err), "a-password") || w.Head() != head {
			t.Error(everything(err))
		}
	})

	run("a file that cannot be read stops nothing", func(t *testing.T) { // Proves: CAPTURE-10
		w.upgrade("hub", "4.20", "4.21")
		w.inBranch([3]string{west + "operator/inputs.yaml", "\ndata:\n", "\ndata: &all\n"})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		w.wantLeft(found, "unreadable "+cacheOnWest)
		if got := changed(found); !slices.Equal(got, []string{cacheOnHub + ` spec.inputs.version="4.21"`}) || len(found.Left) == 1 && !strings.Contains(found.Left[0].About, "gitops-repos/base/"+west+"operator/inputs.yaml:") {
			t.Error(got, found.Left)
		}
	})

	// The last one, because nobody brings the objects of a cluster back.
	run("the run has no record after a loss", func(t *testing.T) { // Proves: CAPTURE-10
		w.upgrade("west", "4.20", "4.21")
		w.Write(func(writer *store.Writer) error { return writer.Drop(cacheOnWest) })
		w.Must(os.Remove(w.path(buildtest.File("cache/west"))))
		w.APIs["west"].Remove(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "cache"})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		w.wantLeft(found, "notBuilt "+cacheOnWest)
		if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.version="4.21"`}) {
			t.Error(got)
		}
		again, err := w.apply(t.Context())
		w.Must(err)
		if got := w.Thing("cache/west")["values"].(in)["version"]; got != "4.21" || !slices.Contains(again, cacheOnWest) {
			t.Error("the program got", got, again)
		}
	})
}

const (
	head     = "apiVersion: bootwright.io/v1alpha1\nkind: "
	workload = head + "AddonBinding\nmetadata:\n  name: moving\nspec:\n  addon: member\n  targets:\n    kind: ClusterGroup\n    names: [pair]\n" +
		"  gitOps:\n    repositoryRef: base\n  inputs:\n    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n"
)

func group(members, primary string) string {
	return head + "ClusterGroup\nmetadata:\n  name: pair\nspec:\n  clusterRefs: [" + members + "]\n  primaryRef: " + primary + "\n"
}

// Nobody has moved a workload that Git does not own yet. So a capture with another primary leaves its record as it was, and
// `apply` is still refused.
//
// Proves: CAPTURE-7, GROUPS-6, BUILD-6
func TestACaptureMovesNoWorkload(t *testing.T) {
	t.Parallel()
	const moving = "AddonBinding/moving on ClusterGroup/pair"
	w := newWorld(t)
	grouped := func(primary string) {
		w.Input(func(files map[string]string) {
			const cloud = "input-files/machines/cloud.yaml"
			files[cloud] = strings.Replace(files[cloud], "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n", 1)
			files["input-files/pair.yaml"], files["input-files/addons/moving.yaml"] = group("hub, west", primary), workload
		})
	}
	grouped("hub")
	_, err := w.apply(t.Context(), moving)
	w.Must(err)
	was := w.records()[moving]
	grouped("west")
	found, err := w.capture(t.Context(), yes)
	w.Must(err)
	if !slices.ContainsFunc(found.Edited, func(one Edited) bool { return one.Unit == moving }) {
		t.Errorf("nobody is told about it: %+v", found.Edited)
	}
	if now := w.records()[moving]; !reflect.DeepEqual(now, was) {
		t.Errorf("the record was\n%+v\nand is\n%+v", was, now)
	}
	if _, err := w.apply(t.Context(), moving); err == nil || fail.All(err)[0].Code != "build.locked" {
		t.Errorf("`apply` ends with %v", err)
	}
}

// People change a value in the folder of the group. It comes back into the binding, also when another member is silent, and
// the next `apply` has nothing to build.
//
// Proves: GROUPS-7, GROUPS-8, GROUPS-12, CAPTURE-10
func TestWhatGitHasForAWorkload(t *testing.T) {
	t.Parallel()
	const moving, file = "AddonBinding/moving on ClusterGroup/pair", "input-files/addons/moving.yaml"
	w := newWorld(t)
	w.Input(func(files map[string]string) {
		const cloud = "input-files/machines/cloud.yaml"
		files[cloud] = strings.Replace(files[cloud], "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n", 1)
		files["input-files/pair.yaml"] = group("hub, west", "hub")
		before, _, _ := strings.Cut(workload, "  inputs:\n")
		files[file] = before + "  inputs:\n    values:\n      class: standard\n"
	})
	_, err := w.apply(t.Context())
	w.Must(err)
	since := w.records()[moving].HandedOver
	w.inBranch([3]string{"member-moving/clusters/pair/agent/inputs.yaml", "standard", "fast"})
	alive := w.APIs["west"].Before
	w.APIs["west"].Before = func(string, kube.Ref) *kubetest.Refusal { return &kubetest.Refusal{Status: 503, Message: "it is dead"} }
	found, err := w.capture(t.Context(), yes)
	w.Must(err)
	w.APIs["west"].Before = alive
	if got := changed(found); since.IsZero() || !slices.Equal(got, []string{moving + ` spec.inputs.class="fast"`}) || w.inputDiff() != "-      class: standard\n+      class: fast" {
		t.Errorf("handed over at %s, there is %q, and the input has\n%s", since, got, w.inputDiff())
	}
	if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
		t.Errorf("apply builds %q: %s", again, everything(err))
	}
	if r := w.records()[moving]; !r.HandedOver.Equal(since) || r.Known.Commit != w.Head() {
		t.Errorf("the record is %+v", r)
	}

	// A person has moved it, and names the new primary. It is found there, also before the next `apply`.
	for _, o := range w.records()[moving].Objects {
		if ref := (kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name}); o.Step == "agent" {
			live := w.APIs["hub"].Get(ref)
			w.APIs["hub"].Remove(ref)
			delete(live["metadata"].(map[string]any), "uid")
			w.APIs["west"].Put(live)
		}
	}
	hub, west := w.Thing("engine/hub"), w.Thing("engine/west")
	apps, theirs := hub["applications"].(map[string]any), west["applications"].(map[string]any)
	theirs["member-moving-agent"] = apps["member-moving-agent"]
	delete(apps, "member-moving-agent")
	w.Change("engine/west", map[string]any{"groups": hub["groups"], "applications": theirs})
	w.Change("engine/hub", map[string]any{"groups": nil, "applications": apps})
	w.Change("member/"+moving, map[string]any{"on": "cluster/west"})
	w.edit("input-files/pair.yaml", "primaryRef: hub", "primaryRef: west")
	w.Commit()
	w.inBranch([3]string{"member-moving/clusters/pair/agent/inputs.yaml", "fast", "slow"})
	found, err = w.capture(t.Context(), yes)
	w.Must(err)
	if got := changed(found); !slices.Equal(got, []string{moving + ` spec.inputs.class="slow"`}) || len(found.NoAnswer)+len(found.Left) > 0 {
		t.Errorf("there is %q, and %+v", got, found)
	}
	_, err = w.apply(t.Context())
	w.Must(err)
	if r := w.records()[moving]; !r.HandedOver.Equal(since) || r.Uses["ClusterGroup/pair"] != "west of hub, west" {
		t.Errorf("the record is %+v", r)
	}
}

// Both members have the root, and `apply` has nothing to do. `capture` names them, and takes everything that does not name the
// group. Without the second root, it takes the rest too.
//
// Proves: GROUPS-11, CAPTURE-5, CAPTURE-9
func TestACaptureFindsASecondRoot(t *testing.T) {
	t.Parallel()
	const moving, file = "AddonBinding/moving on ClusterGroup/pair", "input-files/addons/moving.yaml"
	w := newWorld(t)
	w.Input(func(files map[string]string) {
		const cloud = "input-files/machines/cloud.yaml"
		files[cloud] = strings.Replace(files[cloud], "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n", 1)
		files["input-files/pair.yaml"] = group("hub, west", "hub")
		before, _, _ := strings.Cut(workload, "  inputs:\n")
		files[file] = before + "  inputs:\n    values:\n      class: standard\n"
	})
	_, err := w.apply(t.Context())
	w.Must(err)
	was := w.records()
	west := w.Thing("engine/west")
	w.Change("engine/west", map[string]any{"groups": w.Thing("engine/hub")["groups"]})
	if built, err := w.apply(t.Context()); err != nil || built != nil {
		t.Fatalf("`apply` has work: %q %v", built, err)
	}
	w.inBranch([3]string{"member-moving/clusters/pair/agent/inputs.yaml", "standard", "fast"})
	found, err := w.capture(t.Context(), yes, "GitRepository/engines")
	if w.Must(err); len(found.NoAnswer) > 0 {
		t.Errorf("no unit names the group, and it says %v", found.NoAnswer)
	}
	found, err = w.capture(t.Context(), yes)
	w.Must(err)
	if len(found.NoAnswer) != 1 || found.NoAnswer[0].Object != "ClusterGroup/pair" || found.NoAnswer[0].Code != "groups.primary" ||
		!strings.Contains(found.NoAnswer[0].Message, "on KubernetesCluster/hub and on KubernetesCluster/west") {
		t.Errorf("it says %v", found.NoAnswer)
	}
	if got := changed(found); len(got)+len(found.Left) > 0 || !slices.ContainsFunc(found.Branches, func(b Branch) bool { return b.Repository == "GitRepository/base" }) {
		t.Errorf("there is %q, and %+v", got, found)
	}
	now := w.records()
	for _, unit := range []string{moving, "GitOpsEngine/engine on KubernetesCluster/hub", "GitOpsEngine/engine on KubernetesCluster/west"} {
		if !reflect.DeepEqual(now[unit], was[unit]) {
			t.Errorf("the record was\n%+v\nand is\n%+v", was[unit], now[unit])
		}
	}
	if one := "KubernetesCluster/west"; now[one].Known.Commit != w.Head() || was[one].Known.Commit == w.Head() {
		t.Errorf("the record of the cluster is %+v", now[one])
	}
	w.Change("engine/west", map[string]any{"groups": west["groups"]})

	// Nobody has the root, and nobody can say what the workload is.
	hub := w.Thing("engine/hub")
	w.Change("engine/hub", map[string]any{"groups": nil, "applications": map[string]any{}})
	const broken = "member-moving/clusters/pair/agent/kustomization.yaml"
	w.inBranch([3]string{broken, "  - inputs.yaml", "  - nothing.yaml"})
	found, err = w.capture(t.Context(), nil)
	if w.Must(err); len(found.NoAnswer) != 1 || found.NoAnswer[0].Object != "ClusterGroup/pair" || !strings.HasPrefix(found.NoAnswer[0].Message, moving+": ") || len(changed(found)) > 0 {
		t.Errorf("without a root, it says %v, and there is %q", found.NoAnswer, changed(found))
	}
	w.inBranch([3]string{broken, "  - nothing.yaml", "  - inputs.yaml"})
	w.Change("engine/hub", map[string]any{"groups": hub["groups"], "applications": hub["applications"]})
	found, err = w.capture(t.Context(), yes)
	w.Must(err)
	if got := changed(found); !slices.Equal(got, []string{moving + ` spec.inputs.class="fast"`}) || len(found.NoAnswer) > 0 {
		t.Errorf("without the second root there is %q, and %v", got, found.NoAnswer)
	}
}

// The group has another primary. Of a workload that Git owns, this is no part of the input. Of another one it is.
//
// Proves: GROUPS-6, BUILD-21, CAPTURE-5, CAPTURE-7
func TestAGroupChangedBeforeTheCapture(t *testing.T) {
	w, primaries := newWorld(t), map[string]*input.Model{}
	for primary, members := range map[string]string{"hub": "hub, west", "west": "hub, west", "alone": "hub"} {
		w.Input(func(files map[string]string) {
			files["input-files/pair.yaml"], files["input-files/addons/moving.yaml"] = group(members, strings.Replace(primary, "alone", "hub", 1)), workload
		})
		w.Must(w.do(t.Context(), "capture", func(w *work) error { primaries[primary] = w.in.Model; return nil }))
	}
	for _, handedOver := range []time.Time{{}, time.Now()} {
		l := &look{Found: &Found{}, former: func(context.Context, string) (*input.Model, error) { return primaries["hub"], nil }}
		u := &unit{Unit: plan.Find(primaries["west"], "AddonBinding/moving on ClusterGroup/pair"), real: &build.Real{Answer: "present"},
			record: store.Record{HandedOver: handedOver}}
		if w.Must(l.edited(t.Context(), u)); (len(l.Edited) == 0) == handedOver.IsZero() || u.moved != handedOver.IsZero() {
			t.Errorf("handed over at %s, there is %+v, and the record stays: %t", handedOver, l.Edited, u.moved)
		}
	}

	// It gets a new member. `apply` still has to connect it with this group, and to give the member its Secrets.
	const hub, west, volumes, group = "KubernetesCluster/hub", "KubernetesCluster/west", "AddonBinding/storage on KubernetesCluster/west", "ClusterGroup/pair"
	u := plan.Find(primaries["hub"], "AddonBinding/moving on ClusterGroup/pair")
	u.Needs = []string{hub, west, volumes}
	records := map[string]store.Record{hub: {Made: "new"}, west: {Made: "one"}, volumes: {Made: "two"}}
	was := plan.Find(primaries["alone"], u.ID).Groups(primaries["alone"])[group]
	want := map[string]string{hub: "old", volumes: "two", group: was}
	if got := uses(store.Record{Uses: map[string]string{hub: "old", group: was, "Machine/gone": "x"}}, u, records); !maps.Equal(got, want) {
		t.Errorf("it uses %v", got)
	}
	again := plan.Connects(map[string]plan.Record{u.ID: {Done: true, Needs: u.Needs, Uses: want}, hub: {Done: true, Made: "old"}, volumes: {Done: true, Made: "two"}}, primaries["hub"])
	if !slices.Equal(again[u.ID], []string{group}) {
		t.Errorf("`apply` connects it because of %q", again[u.ID])
	}
	if got := uses(store.Record{}, &plan.Unit{Object: u.Object, Needs: []string{volumes}}, records); !maps.Equal(got, map[string]string{volumes: "two"}) {
		t.Errorf("a unit without a group uses %v", got)
	}
}
