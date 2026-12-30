package build

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

const (
	hub    = "KubernetesCluster/hub"
	west   = "KubernetesCluster/west"
	moving = "AddonBinding/moving on ClusterGroup/pair"       // a workload
	joined = "AddonBinding/joined on KubernetesCluster/other" // an add-on that names the group
)

// These are the same platform with `hub` and `west` as a group. The machines of `west` do not stand on `hub`.
const (
	head     = "apiVersion: bootwright.io/v1alpha1\nkind: "
	pairFile = "input-files/groups/pair.yaml"
	pair     = head + "ClusterGroup\nmetadata:\n  name: pair\n\nspec:\n  clusterRefs:\n    - hub\n    - west\n\n  primaryRef: hub\n"
	workload = head + "AddonBinding\nmetadata:\n  name: moving\n\nspec:\n  addon: member\n\n  targets:\n    kind: ClusterGroup\n\n    names:\n      - pair\n\n" +
		"  gitOps:\n    repositoryRef: base\n\n  inputs:\n    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n\n    secrets:\n      seed: seed\n"
	joins = head + "AddonBinding\nmetadata:\n  name: joined\n\nspec:\n  addon: member\n\n  targets:\n    kind: KubernetesCluster\n\n    names:\n      - other\n\n" +
		"  inputs:\n    objects:\n      group: pair\n"
	seed = head + "Secret\nmetadata:\n  name: seed\n\nspec:\n  type: token\n\n  generate:\n    bytes: 24\n"
)

// repositories is the volume claim of the Git server.
var repositories = kube.Ref{APIVersion: "v1", Kind: "PersistentVolumeClaim", Namespace: "forge-system", Name: "repositories"}

// plain is the workload without what it takes from an add-on on each member.
var plain = strings.Replace(workload, "    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n\n", "", 1)

// grouped commits the platform with the group. more has files as they are then.
func (w *world) grouped(group string, more map[string]string, edits ...edit) {
	w.Helper()
	w.Input(func(files map[string]string) {
		files[pairFile], files["input-files/addons/moving.yaml"], files["input-files/addons/joined.yaml"], files["input-files/seed.yaml"] = group, workload, joins, seed
		maps.Copy(files, more)
		for _, e := range append(edits, onOther) {
			if strings.Count(files[e.file], e.old) != 1 {
				w.Fatalf("%s has %q %d times", e.file, e.old, strings.Count(files[e.file], e.old))
			}
			files[e.file] = strings.Replace(files[e.file], e.old, e.new, 1)
		}
	})
}

// secret gives the only part of a Secret on a cluster.
func (w *world) secret(cluster, namespace, name string) string {
	text := kube.Text(w.APIs[cluster].Get(kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: namespace, Name: name}), "data.token")
	value, err := base64.StdEncoding.DecodeString(text)
	w.must(err)
	return string(value)
}

// member gives what the program of a run made, with the clusters whose logins it had.
func (w *world) member(unit string) in { return w.Thing("member/" + unit) }

// joins checks a run of the program, and the Secrets that it leaves on the clusters.
func (w *world) joins(unit, on, clusters string, secrets ...string) {
	w.Helper()
	thing := w.member(unit)
	if thing["on"] != "cluster/"+on || fmt.Sprint(thing["clusters"]) != clusters {
		w.Errorf("%s works on %v, and with the logins of %v", unit, thing["on"], thing["clusters"])
	}
	token, _ := thing["token"].(string)
	for name, value := range map[string]string{"token": token, "seed": string(w.Value("Secret/seed").Parts["token"])} {
		for _, cluster := range secrets {
			if got := w.secret(cluster, "member-keys", name); (unit == moving || name == "token") && (value == "" || got != value) {
				w.Errorf("the Secret %s on %s is %q, and must be %q", name, cluster, got, value)
			}
		}
	}
}

// inGit says that Git owns the workload, and that the engine of the primary alone has its root and its applications. The
// engine of the other member can read its repository.
func (w *world) inGit(primary, other string) {
	w.Helper()
	if r := w.record(moving); r.State != store.Done || r.HandedOver.IsZero() || r.Offered {
		w.Errorf("Git does not own it: %+v", r)
	}
	here, there := w.Thing("engine/"+primary), w.Thing("engine/"+other)
	agent := asMap(asMap(here["applications"])["member-moving-agent"])
	if root := (in{"pair": w.Store().ID + "/ClusterGroup/pair"}); !reflect.DeepEqual(here["groups"], root) || agent["automatic"] != true || agent["path"] != "member-moving/clusters/pair/agent" {
		w.Errorf("the engine of the primary has %v", here)
	}
	if there["groups"] != nil || asMap(there["applications"])["member-moving-agent"] != nil || !slices.Contains(there["repositories"].([]any), any("base")) {
		w.Errorf("the engine of the other member has %v", there)
	}
	files := w.branch(w.path("git/platform/engines.git"))
	if files["clusters/pair/member-moving-agent.yaml"] == "" || files["clusters/"+primary+"/member-moving-agent.yaml"]+files["clusters/"+other+"/member-moving-agent.yaml"] != "" {
		w.Errorf("the repository of the engines has %q", slices.Sorted(maps.Keys(files)))
	}
	if content := w.branch(w.path("git/platform/base.git")); !slices.ContainsFunc(slices.Collect(maps.Keys(content)), func(name string) bool {
		return strings.HasPrefix(name, "member-moving/clusters/pair/agent/")
	}) {
		w.Errorf("the repository has %q", slices.Sorted(maps.Keys(content)))
	}
}

// The whole platform is built with a group, and handed over. The Git server is a workload too. Beside them, ordinary
// add-ons have their content in the same repositories.
//
// Proves: GROUPS-4, GROUPS-6, GROUPS-7, GROUPS-8, GROUPS-9, CALLS-29, CONTEXT-1, ENGINE-74, GIT-4, HANDOVER-7, SECRETS-27
func TestAWorkloadIsBuilt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	server := map[string]string{}
	w.grouped(pair, server, edit{"input-files/addons/forge.yaml", "kind: KubernetesCluster\n\n    names:\n      - hub", "kind: ClusterGroup\n\n    names:\n      - pair"})
	w.build()
	w.joins(moving, "hub", "[hub west]", "hub", "west")
	w.joins(joined, "other", "[hub other west]", "other")
	if knows := fmt.Sprint(w.member(joined)["knows"]); knows != "[ClusterGroup/pair KubernetesCluster/hub KubernetesCluster/other KubernetesCluster/west]" {
		t.Errorf("a program gets the objects %s", knows)
	}
	if names := strings.Join(w.APIs["west"].Names(), " "); strings.Contains(names, "Namespace/member ") || !strings.Contains(names, "Namespace/member-keys") || strings.Contains(names, "forge-system") {
		t.Errorf("the other member has %s", names)
	}
	r := w.record(moving)
	objects := map[string]int{}
	for _, o := range r.Objects {
		objects[o.Step+" on "+o.Cluster]++
	}
	if want := map[string]int{"seed on " + hub: 2, "seed on " + west: 2, "agent on " + hub: 1, "token on " + hub: 2, "token on " + west: 2}; r.State != store.Done || !maps.Equal(objects, want) {
		t.Errorf("the record names %v", objects)
	}
	for _, unit := range []string{moving, joined, "GitOpsEngine/engine on " + hub, "GitOpsEngine/engine on " + west} {
		if uses := w.record(unit).Uses; uses["ClusterGroup/pair"] != "hub of hub, west" {
			t.Errorf("%s uses %v", unit, uses)
		}
	}
	w.inGit("hub", "west")
	if w.marked() != store.Applied {
		t.Errorf("the commit is %s", w.marked())
	}
	for _, name := range []string{"calls", "effects"} {
		w.fresh(name)
	}
	if w.build(); len(w.called(moving, joined))+len(w.lines("effects")) > 0 {
		t.Errorf("the next `apply` makes the calls %q and the effects %q", w.called(moving, joined), w.lines("effects"))
	}
}

// Each point at which a call fails or the command dies, and then the next `apply`. The end is that of a build without a failure.
//
// Proves: GROUPS-7, BUILD-11, BUILD-14, ADDONS-34, ADDONS-41
func TestAWorkloadGoesOnFromEveryPoint(t *testing.T) {
	t.Parallel()
	whole, w := newWorld(t), newWorld(t)
	for _, one := range []*world{whole, w} {
		one.grouped(pair, nil)
		one.build("AddonBinding/storage on "+hub, "AddonBinding/storage on "+west)
	}
	whole.build(moving, joined)
	for _, unit := range []string{moving, joined} { // apart, because a kill at a point of one ends the other between its effect and its point
		w.disturb(hurt(unit)...)
		w.walk(func(int) {}, "apply", unit)
	}
	points := strings.Join(w.lines("disturbed"), "\n")
	for _, point := range []string{"fail " + moving + " program", "kill " + moving + " program", "kill after write: " + moving, "kill " + joined + " program"} {
		if !strings.Contains(points, point) {
			t.Errorf("nothing happened at `%s`:\n%s", point, points)
		}
	}
	w.same(w.state(), whole.state())
}

// silent makes the API of a cluster give no answer, until the test calls the function.
func (w *world) silent(cluster string) (back func()) {
	alive := w.APIs[cluster].Before
	w.APIs[cluster].Before = func(string, kube.Ref) *kubetest.Refusal { return &kubetest.Refusal{Status: 503, Message: "it is dead"} }
	return func() { w.APIs[cluster].Before = alive }
}

// failed runs `apply` for a unit that must end with this code.
func (w *world) failed(code, unit string) {
	w.Helper()
	if r := w.run(w.Context(), "apply", unit); r.code(unit) != code {
		w.Errorf("%s ends with `%s` and not with `%s`: %s", unit, r.code(unit), code, r.failures())
	}
}

// One member gives no answer, or its login may not do everything. The first build of a workload then changes nothing. A finished one stands, and is connected by a
// later `apply`.
//
// Proves: GROUPS-4, BUILD-23, SAFETY-3, CLUSTERS-29
func TestAMemberIsSilent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build("AddonBinding/storage on "+hub, "AddonBinding/storage on "+west)
	back := w.silent("west")
	w.failed("safety.unknown", moving)
	back()
	w.APIs["west"].Limited = true
	w.failed("clusters.login", moving)
	w.APIs["west"].Limited = false
	if names := strings.Join(w.APIs["hub"].Names(), " "); strings.Contains(names, "member") || w.member(moving) != nil || w.record(moving).State == store.Done {
		t.Errorf("without an answer of one member, the other one has %s", names)
	}
	w.build(moving, joined)
	w.joins(moving, "hub", "[hub west]", "hub", "west")

	before := w.record(moving)
	w.Change("member/"+moving, in{"token": "another-token"}) // what is new on the primary now
	w.grouped(strings.Replace(pair, "    - west\n", "", 1), nil)
	w.build(moving)
	w.grouped(pair, nil)
	w.APIs["west"].Remove(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "member-keys"})
	back = w.silent("west")
	w.failed("safety.unknown", moving)
	r := w.record(moving)
	if r.State != store.Done || r.Error == nil || r.Error.Code != "safety.unknown" || len(r.Objects) != len(before.Objects) || r.Uses["ClusterGroup/pair"] != "hub of hub" {
		t.Errorf("the record is %+v", r)
	}
	back()
	w.build(moving)
	w.joins(moving, "hub", "[hub west]", "hub", "west")
	if r := w.record(moving); r.Error != nil || r.Uses["ClusterGroup/pair"] != "hub of hub, west" {
		t.Errorf("the record is %+v", r)
	}
}

// lose takes a cluster of the group away with its machines, and forgets them.
func (w *world) lose(cluster string) {
	w.Helper()
	var machines []string
	for _, machine := range map[string][]string{"hub": {"hub-01"}, "west": {"west-01", "west-02"}}[cluster] {
		w.Lose("machine/" + machine)
		w.Lose("disk/" + machine)
		machines = append(machines, "Machine/"+machine)
	}
	w.Lose("cluster/" + cluster)
	w.forget(machines...)
}

// nothing says that no cluster has anything of the workload any more, and that its record is gone.
func (w *world) nothing() {
	w.Helper()
	for cluster, api := range w.APIs {
		if names := strings.Join(api.Names(), " "); strings.Contains(names, "/member") {
			w.Errorf("%s still has %s", cluster, names)
		}
	}
	if r := w.record(moving); r.Unit != "" || w.member(moving) != nil {
		w.Errorf("there is still the record %+v, or %v", r, w.member(moving))
	}
}

// A connect is cut after it gave a member its Secrets: one that was built again, and one that the first build did not know.
// The record says so, and the removal finds them there.
//
// Proves: BUILD-23, DESTROY-85, GROUPS-6, SAFETY-3
func TestAConnectIsCut(t *testing.T) {
	t.Parallel()
	cut := func(w *world, member string) {
		w.disturb(rule{Unit: moving, Operation: "program", At: "begin", Do: "fail"})
		w.failed("demo.failed", moving)
		w.disturb()
		if r := w.record(moving); w.secret(member, "member-keys", "seed") == "" || r.State != store.Done || r.Uses["KubernetesCluster/"+member] != "" {
			t.Errorf("%s got nothing, or the record is %+v", member, r)
		}
		w.removed(moving)
		w.nothing()
	}
	t.Run("built again", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.grouped(pair, nil)
		w.build(moving)
		w.lose("west")
		w.build(west, "AddonBinding/storage on "+west)
		alive := w.APIs["west"].Before
		w.APIs["west"].Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
			if ref.Name == "member-keys" {
				return &kubetest.Refusal{Status: 403, Message: "not yet"}
			}
			return alive(verb, ref)
		}
		w.failed("addons.refused", moving)
		w.APIs["west"].Before = alive
		if slices.ContainsFunc(w.record(moving).Objects, func(o store.Object) bool { return o.Cluster == west }) {
			t.Errorf("the record still names what the lost cluster had: %+v", w.record(moving))
		}
		cut(w, "west")
	})
	t.Run("declared later", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		with := func(members string, edit func(files map[string]string)) {
			w.Input(func(files map[string]string) {
				files[pairFile], files["input-files/addons/moving.yaml"], files["input-files/seed.yaml"] = strings.Replace(pair, "    - west\n", members, 1), plain, seed
				edit(files)
			})
		}
		with("", func(files map[string]string) {
			files["input-files/clusters/other.yaml"], files["input-files/addons/elsewhere.yaml"] = "", ""
		})
		w.build(moving)
		with("    - other\n", func(files map[string]string) {
			const engine = "input-files/addons/engine.yaml"
			files[engine] = strings.Replace(files[engine], "      - west\n", "      - west\n      - other\n", 1)
		})
		cut(w, "other")
	})
}

// The group has another primary, and the add-on that names it is connected. Its removal needs no login of the old one, which is lost.
//
// Proves: BUILD-21, DESTROY-85, GROUPS-6
func TestARemovalKnowsTheGroupOfNow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build(joined, "AddonBinding/storage on "+hub, "AddonBinding/storage on "+west)
	w.lose("hub")
	w.grouped(strings.Replace(pair, "primaryRef: hub", "primaryRef: west", 1), nil)
	w.build(joined)
	w.removed(joined)
}

// The primary goes, and the workload goes before it. A former member that still has Secrets of it waits too.
//
// Proves: DESTROY-81, DESTROY-82, GROUPS-6, GROUPS-10
func TestThePrimaryIsDestroyed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build(moving)
	w.removed(hub, "Machine/hub-01")
	w.nothing()

	w.build(moving)
	w.grouped(strings.Replace(pair, "    - west\n", "", 1), nil)
	w.build(moving)
	if r := w.run(t.Context(), "destroy"); r.failures() != "" || r.Error != "" {
		t.Errorf("the removal of everything ends with %s %s", r.failures(), r.Error)
	}
	if w.record(moving).Unit != "" || w.member(moving) != nil { // it went with both clusters, so nobody called them for it
		t.Errorf("there is still %+v", w.record(moving))
	}
}

// The primary is lost before Git owns the workload. That went with it, and the next build is a first one, on the same cluster
// or on the other member. Once Git owns it, its record stays: it can be on another member.
//
// Proves: DESTROY-86, GROUPS-6, GROUPS-10
func TestThePrimaryIsLost(t *testing.T) {
	t.Parallel()
	for _, primary := range []string{"hub", "west"} {
		t.Run(primary, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(pair, nil)
			w.build(moving)
			w.lose("hub")
			if r := w.record(moving); r.Unit != "" {
				t.Errorf("the record is still %+v", r)
			}
			w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
			w.grouped(strings.Replace(pair, "primaryRef: hub", "primaryRef: "+primary, 1), nil)
			w.build(moving)
			w.joins(moving, primary, "[hub west]", "hub", "west")
			w.Write(func(writer *store.Writer) error {
				r := w.record(moving)
				r.HandedOver = r.Ended
				return writer.Put(r)
			})
			w.lose(primary)
			if w.record(moving).State != store.Done {
				t.Error("Git owns it, and its record is gone")
			}
		})
	}
}

// A member is lost, and cannot be built again now. What names the group goes on without it. The `apply` that builds the member
// also connects them.
//
// Proves: GROUPS-4, GROUPS-7, BUILD-21, BUILD-22, BUILD-23
func TestAMemberIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build(moving, joined)
	w.lose("west")
	w.disturb(rule{Unit: west, Operation: "create", At: "begin", Do: "fail", Always: true})
	w.fresh("calls")
	w.APIs["hub"].Writes = nil
	r := w.run(t.Context(), "apply", west, moving, joined)
	if r.code(west) != "demo.failed" || r.code(moving) != "" || r.code(joined) != "" {
		t.Errorf("without one member: %s", r.failures())
	}
	w.joins(moving, "hub", "[hub]", "hub")
	if w.record(west).State == store.Done {
		t.Error("the member is there, so the test proves nothing")
	}
	w.joins(joined, "other", "[hub other]", "other")
	if slices.ContainsFunc(w.APIs["hub"].Writes, func(line string) bool { return !strings.Contains(line, "Secret/") }) {
		t.Errorf("it writes %q", w.APIs["hub"].Writes)
	}
	record := w.record(moving)
	if record.State != store.Done || record.Uses[west] != "" || slices.ContainsFunc(record.Objects, func(o store.Object) bool { return o.Cluster == west }) {
		t.Errorf("the record is %+v", record)
	}
	w.disturb()
	w.build(west, moving, joined)
	w.joins(moving, "hub", "[hub west]", "hub", "west")
	w.joins(joined, "other", "[hub other west]", "other")
}

// A member leaves the group. A finished workload is connected without it, and leaves its Secrets there until its removal. One
// whose last try failed starts again, and takes them away.
//
// Proves: GROUPS-6, ADDONS-41, BUILD-22
func TestAMemberLeaves(t *testing.T) {
	t.Parallel()
	onWest := func(o store.Object) bool { return o.Cluster == west }
	w := newWorld(t)
	w.grouped(pair, nil)
	w.disturb(rule{Unit: moving, Operation: "program", At: "begin", Do: "fail"})
	w.failed("demo.failed", moving)
	w.disturb()
	if w.secret("west", "member-keys", "seed") == "" {
		t.Error("the first step gives the other member nothing")
	}
	w.grouped(alone, nil)
	w.build(moving)
	if names := strings.Join(w.APIs["west"].Names(), " "); strings.Contains(names, "member-keys") || slices.ContainsFunc(w.record(moving).Objects, onWest) {
		t.Errorf("the former member still has %s", names)
	}
	w.grouped(pair, nil)
	w.build(moving)
	w.joins(moving, "hub", "[hub west]", "hub", "west")
	w.grouped(alone, nil)
	w.build(moving)
	w.joins(moving, "hub", "[hub]", "hub", "west")
	if !slices.ContainsFunc(w.record(moving).Objects, onWest) {
		t.Error("the record does not name what is still on the former member")
	}

	// It comes back, and counts as new. So it gets every Secret, and the other one keeps what an administrator changed since.
	ref := kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "member-keys", Name: "seed"}
	for _, cluster := range []string{"hub", "west"} {
		changed := w.APIs[cluster].Get(ref)
		changed["data"].(in)["token"] = base64.StdEncoding.EncodeToString([]byte("of the administrator"))
		w.APIs[cluster].Put(changed)
	}
	w.grouped(pair, nil)
	w.build(moving)
	if w.joins(moving, "hub", "[hub west]", "west"); w.secret("hub", "member-keys", "seed") != "of the administrator" {
		t.Error("the member that is not new gets a Secret without news")
	}
	w.grouped(alone, nil)
	w.build(moving)
	w.removed(moving)
	if names := strings.Join(slices.Concat(w.APIs["hub"].Names(), w.APIs["west"].Names()), " "); strings.Contains(names, "member") {
		t.Errorf("after the removal there is %s", names)
	}
}

// The last try failed, and then a member leaves the group. While the input does not say where this cluster is, nobody can
// take away what is there. Once it is lost, that went with it.
//
// Proves: GROUPS-6, ADDONS-41, SAFETY-3
func TestAFormerMemberIsGone(t *testing.T) {
	t.Parallel()
	const gone = "KubernetesCluster/gone"
	w := newWorld(t)
	w.grouped(pair, nil)
	w.disturb(rule{Unit: moving, Operation: "program", At: "begin", Do: "fail"})
	w.failed("demo.failed", moving)
	w.disturb()
	w.grouped(strings.Replace(pair, "    - west\n", "", 1), nil)
	failed, cluster := w.record(moving), w.record(west)
	w.Write(func(writer *store.Writer) error {
		undeclared := failed
		undeclared.Objects = slices.Clone(failed.Objects)
		undeclared.Objects[slices.IndexFunc(undeclared.Objects, func(o store.Object) bool { return o.Cluster == west })].Cluster = gone
		cluster.Unit = gone
		return errors.Join(writer.Put(undeclared), writer.Put(cluster))
	})
	w.failed("safety.unknown", moving)
	w.Write(func(writer *store.Writer) error { return errors.Join(writer.Put(failed), writer.Drop(gone)) })
	w.forget("Machine/west-01", "Machine/west-02")
	w.build(moving)
	w.joins(moving, "hub", "[hub]", "hub")
	if slices.ContainsFunc(w.record(moving).Objects, func(o store.Object) bool { return o.Cluster == west }) {
		t.Error("the record names what went with the cluster")
	}
}

// The group gets another primary. A workload that failed is first taken away from the old one. One that is done stays there.
//
// Proves: GROUPS-6, BUILD-2, BUILD-6, BUILD-15
func TestThePrimaryChanges(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.disturb(rule{Unit: moving, Operation: "program", At: "after member", Do: "fail"})
	w.failed("demo.failed", moving)
	w.disturb()
	if w.member(moving)["on"] != "cluster/hub" {
		t.Fatalf("the first try made %v", w.member(moving))
	}
	w.grouped(ofWest, nil)
	w.fresh("effects")
	w.build(moving)
	if effects := w.fresh("effects"); !slices.Equal(effects, []string{moving + " remove: no member", moving + " program: member"}) {
		t.Errorf("the effects are %q", effects)
	}
	w.joins(moving, "west", "[hub west]", "hub", "west")
	if on := func(cluster string) bool { return slices.Contains(w.APIs[cluster].Names(), "Namespace/member") }; on("hub") || !on("west") {
		t.Error("the content is not on the new primary alone")
	}

	w.grouped(pair, nil)
	if r := w.run(t.Context(), "apply", moving); r.Code != "build.locked" {
		t.Errorf("a workload that nobody has moved ends with `%s`: %s", r.Code, r.failures())
	}
}

// The first hand-over of a workload is cut, and then `primaryRef` changes. The old value finishes it. When the old primary is
// lost, `forget` of that cluster is enough, and the workload is built on the new one.
//
// Proves: GROUPS-6, GROUPS-10, BUILD-6, DESTROY-84
func TestThePrimaryChangesAfterACutHandOver(t *testing.T) {
	t.Parallel()
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprint("lost: ", lost), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(ofWest, nil)
			w.disturb(rule{Unit: engineOnWest, Operation: "activate", At: "begin", Do: "fail"})
			w.run(t.Context(), "apply")
			w.disturb()
			if r := w.record(moving); !r.Offered || !r.HandedOver.IsZero() {
				t.Fatalf("the record is %+v", r)
			}
			w.grouped(pair, nil)
			if r := w.run(t.Context(), "apply"); r.Code != "build.locked" || !strings.Contains(r.Next, "Then run `bootwright apply`: the engine of its cluster was not finished") ||
				!strings.Contains(r.Next, "`bootwright forget` for this cluster") {
				t.Errorf("it ends with %s, and says %q", r.Error, r.Next)
			}
			w.refused("destroy.in-git", "destroy", moving)
			if lost {
				w.lose("west")
				w.build()
				w.inGit("hub", "west")
				return
			}
			w.grouped(ofWest, nil)
			w.build()
			w.inGit("west", "hub")
		})
	}
}

// An add-on on each member gives a workload what it takes. The first try finds two secret values, and then two plain ones.
//
// Proves: GROUPS-5, GROUPS-7, CONTEXT-21
func TestTheMembersGiveOtherValues(t *testing.T) {
	t.Parallel()
	const probe, consumer = "input-files/addons/probe.yaml", "AddonBinding/consumer on ClusterGroup/pair"
	const hubs, wests = "AddonBinding/probe on " + hub, "AddonBinding/probe on " + west
	w := newWorld(t)
	w.grouped(pair, nil, edit{probe, "      - west\n", "      - hub\n      - west\n"},
		edit{"input-files/addons/consumer.yaml", "    kind: KubernetesCluster\n\n    names:\n      - west\n", "    kind: ClusterGroup\n\n    names:\n      - pair\n"})
	differs := func(input, output string, details ...string) {
		t.Helper()
		r := w.run(t.Context(), "apply", consumer)
		at := slices.IndexFunc(r.Outcomes, func(o Outcome) bool { return o.Unit == consumer })
		if at < 0 || r.Outcomes[at].Err == nil || r.Outcomes[at].Err.Code != "groups.differs" {
			t.Fatalf("it ends with `%s`: %s", r.code(consumer), r.failures())
		}
		e := r.Outcomes[at].Err
		if !strings.Contains(e.Message, "`"+input+"` takes `"+output+"` of AddonBinding/probe,") || !slices.Equal(e.Detail, details) || e.Next == "" {
			t.Errorf("%s\n%q", e.Message, e.Detail)
		}
		if names := strings.Join(slices.Concat(w.APIs["hub"].Names(), w.APIs["west"].Names()), " "); strings.Contains(names, "consumer") {
			t.Errorf("it begins all the same: %s", names)
		}
	}
	differs("login", "pass", "on "+hub+": a secret value", "on "+west+": a secret value")
	w.Ring(func(ring keyring.Ring) error {
		one := ring["probe@west/check/token"]
		one.Parts = ring["probe@hub/check/token"].Parts
		ring["probe@west/check/token"] = one
		return nil
	})
	w.Write(func(writer *store.Writer) error {
		r := w.record(wests)
		r.Facts["endpoint"] = "192.0.2.100"
		return writer.Put(r)
	})
	differs("server", "endpoint", "on "+hub+": `192.0.2.99`", "on "+west+": `192.0.2.100`")
	w.Write(func(writer *store.Writer) error {
		r := w.record(wests)
		r.Facts["endpoint"] = w.record(hubs).Facts["endpoint"]
		return writer.Put(r)
	})
	w.build()
	for _, cluster := range []string{"hub", "west"} {
		if got := w.secret(cluster, "consumer", "token"); got == "" || got != w.Thing("probe/" + hub)["token"] {
			t.Errorf("the token on %s is %q", cluster, got)
		}
	}

	// The same holds for what a person built, and each member has what the file names there.
	file := w.forgotten()
	r := w.takes(file, func(_, units in) { units[wests].(in)["outputs"].(in)["check/address"] = "192.0.2.100" })
	if r.code(consumer) != "groups.differs" {
		t.Errorf("a person gave the members other values: %s", r.failures())
	}
	w.forgotten()
	r = w.takes(file, func(_, units in) {
		objects := units[consumer].(in)["objects"].(in)
		var all []in
		w.must(json.Unmarshal([]byte(objects["token"].(string)), &all))
		data, err := json.Marshal(slices.DeleteFunc(all, func(one in) bool { return one["cluster"] == west }))
		w.must(err)
		objects["token"] = string(data)
	})
	if !strings.Contains(r.failures(), "The file does not name") || !strings.Contains(r.failures(), "on "+west) {
		t.Errorf("the file does not name what is on one member: %s", r.failures())
	}
	w.forgotten()
	r = w.takes(file, func(_, units in) {
		objects := units[consumer].(in)["objects"].(in)
		objects["token"] = strings.ReplaceAll(objects["token"].(string), west, "KubernetesCluster/other")
	})
	if !strings.Contains(r.failures(), "on `KubernetesCluster/other`, where this step applies nothing") {
		t.Errorf("the file names a cluster that is no member: %s", r.failures())
	}
	w.forgotten()
	if r = w.takes(file, nil); r.failures() != "" || w.record(consumer).State != store.Done {
		t.Errorf("a right file: %s", r.failures())
	}
}

var (
	uid    = regexp.MustCompile(`,"uid":"uid-[0-9]+"`)
	object = regexp.MustCompile(`\{"apiVersion":[^{}]*\}`)
)

// unordered gives a state without the UIDs and the order of the objects in a record: the pages write to one member after
// the other.
func unordered(state []string) []string {
	state = plainly(state)
	for i, line := range state {
		line = uid.ReplaceAllString(line, "")
		all := object.FindAllString(line, -1)
		slices.Sort(all)
		state[i] = object.ReplaceAllStringFunc(line, func(string) string { next := all[0]; all = all[1:]; return next })
	}
	return state
}

// Who follows the pages gets the same platform as by `apply`, with a workload on it. A volume that somebody made bigger since
// stays as it is when a block is pasted again.
//
// Proves: GROUPS-7, GROUPS-13, RUNBOOK-3, RUNBOOK-5, RUNBOOK-7, RUNBOOK-14, ADDONS-48
func TestAWorkloadByHand(t *testing.T) {
	t.Parallel()
	for name, more := range map[string]map[string]string{"with a root of ours": nil, "with a root of a hub": places} {
		t.Run(name, func(t *testing.T) { byHandOnAGroup(t, more) })
	}
}

func byHandOnAGroup(t *testing.T, more map[string]string) {
	t.Parallel()
	built, w := newWorld(t), newWorld(t)
	forge := edit{"input-files/addons/forge.yaml", "kind: KubernetesCluster\n\n    names:\n      - hub", "kind: ClusterGroup\n\n    names:\n      - pair"}
	for _, one := range []*world{built, w} {
		one.grouped(pair, more, forge)
	}
	built.build()
	if more != nil { // a page has no records, so it does not know the objects of the workloads
		built.Change("mover/"+placing, in{"objects": []any{}})
	}
	p := w.follows()
	p.env = append(p.env, "cluster=mine") // the shell of the person has such a variable
	p.walks(0)
	again := slices.IndexFunc(p.titles, func(title string) bool { return strings.HasSuffix(title, "Apply `server`") })
	claim := w.APIs["hub"].Get(repositories)
	resize := func(size string, worlds ...*world) {
		for _, one := range worlds {
			one.APIs["hub"].Put(kube.Object{"apiVersion": "v1", "kind": repositories.Kind, "metadata": in{"name": repositories.Name, "namespace": repositories.Namespace},
				"spec": in{"resources": in{"requests": in{"storage": size}}}})
		}
	}
	resize("5Gi", w)
	if said, ok := p.pastes(p.blocks[again]); !ok {
		t.Fatal("once more: ", said)
	}
	if now := w.APIs["hub"].Get(repositories); kube.Text(now, "metadata.uid") != kube.Text(claim, "metadata.uid") || kube.Text(now, "spec.resources.requests.storage") != "5Gi" ||
		strings.Contains(fmt.Sprint(claim, now), "bootwright.io") {
		t.Errorf("it was %v, and is %v", claim, now)
	}
	resize("1Gi", w, built)
	p.at(-1, 0)
	if said, ok := p.pastes(p.last); !ok {
		t.Fatal("the last step: ", said)
	}
	if broken := w.lines("broken"); len(broken) > 0 {
		t.Fatal(broken)
	}
	w.same(unordered(w.state()), unordered(built.state()))
	for _, o := range w.record(moving).Objects {
		live := w.APIs[strings.TrimPrefix(o.Cluster, "KubernetesCluster/")].Get(kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name})
		if o.UID == "" || kube.Text(live, "metadata.uid") != o.UID {
			t.Errorf("the record has another UID for %s", o.Title())
		}
	}
	w.fresh("calls")
	if r := w.run(t.Context(), "apply"); r.failures() != "" || len(w.called(moving, joined, placing)) > 0 {
		t.Errorf("`apply` finds something to do: %s %q", r.failures(), w.called(moving, joined, placing))
	}
}
