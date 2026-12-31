package build

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

const (
	placing = "AddonBinding/placing on KubernetesCluster/other" // it is a hub, and places the root of the group
	byHub   = "root/pair on "                                   // this root, with the name of a cluster after it
	group   = "ClusterGroup/pair"
)

// places has the binding of the hub.
var places = map[string]string{"input-files/addons/placing.yaml": head + "AddonBinding\nmetadata:\n  name: placing\n\nspec:\n  addon: mover\n\n" +
	"  targets:\n    kind: KubernetesCluster\n\n    names:\n      - other\n\n  inputs:\n    objects:\n      group: pair\n"}

// placed says that Git owns the workload, and that the root of the hub is on the primary alone. No engine wrote one.
func (w *world) placed(primary, other string) {
	w.Helper()
	if r := w.record(moving); r.State != store.Done || r.HandedOver.IsZero() || r.Offered {
		w.Errorf("Git does not own it: %+v", r)
	}
	here, there := w.Thing("engine/"+primary), w.Thing("engine/"+other)
	if len(asMap(here["groups"])) > 0 || len(asMap(there["groups"])) > 0 || w.Thing(byHub+primary) == nil || w.Thing(byHub+other) != nil {
		w.Errorf("the root is %v and %v, and the engines have %v and %v", w.Thing(byHub+primary), w.Thing(byHub+other), here["groups"], there["groups"])
	}
	if one := asMap(asMap(here["applications"])[app]); one["automatic"] != true || asMap(there["applications"])[app] != nil {
		w.Errorf("the applications are %v and %v", here["applications"], there["applications"])
	}
	if file := w.branch(w.path("git/platform/engines.git"))["clusters/pair/"+app+".yaml"]; !strings.Contains(file, "goes: with the root") {
		w.Errorf("the engine file is %q", file)
	}
}

// stopped gives the groups that `capture` leaves out now, and why.
func (w *world) stopped() map[string]*fail.Error {
	w.Helper()
	b, end, err := w.open("capture")
	w.must(err)
	defer end()
	s, err := present(w.Context(), b)
	w.must(err)
	all, err := b.Stopped(w.Context(), s.commit, s.files, s.model, []*plan.Unit{plan.Find(s.model, moving)})
	w.must(err)
	stopped := map[string]*fail.Error{}
	for _, e := range all {
		stopped[e.Object] = e
	}
	return stopped
}

// Something on a third cluster places the root. It comes after the workloads and before the engines, which wait for its root and
// write none. A new workload connects it again, and `forget` of everything else does not.
//
// Proves: GROUPS-9, GROUPS-13, ADDONS-47, CONTEXT-1
func TestAPlacedGroupIsBuilt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, places)
	w.build()
	w.placed("hub", "west")
	calls := w.lines("calls")
	first := func(call string) int { return slices.Index(calls, call) }
	if at := first(placing + " program"); at < first(moving+" program") || at < 0 || at > first(engineOnHub+" create") || at > first(engineOnWest+" create") {
		t.Errorf("the order is %q", calls)
	}
	reads := asMap(w.APIs["other"].Get(kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "kube-system", Name: "root-pair"})["data"])
	if want := (in{"repository": w.record("GitRepository/engines").Outputs["address"], "branch": "main", "path": "clusters/pair"}); !reflect.DeepEqual(reads, want) {
		t.Errorf("the chart got %v, and must have %v", reads, want)
	}
	if hub := w.Thing("mover/" + placing); hub["mark"] != w.Store().ID+"/"+group || fmt.Sprint(hub["objects"]) != "[Namespace/member]" {
		t.Errorf("the program got %v", hub)
	}
	if r := w.record(placing); r.Places != group || r.Uses[group] != "hub of hub, west with moving" {
		t.Errorf("the record is %+v", r)
	}
	w.fresh("calls")
	if w.build(); len(w.lines("calls")) > 0 {
		t.Errorf("the next `apply` calls %q", w.lines("calls"))
	}

	more := settingsOn("pair")
	maps.Copy(more, places)
	w.grouped(pair, more)
	w.build()
	w.placed("hub", "west")
	if hub := w.Thing("mover/" + placing); fmt.Sprint(hub["objects"]) != "[Namespace/member Namespace/settings]" {
		t.Errorf("with a new workload, the program got %v", hub)
	}
}

// The first `apply` finds the root already: a hub that outlived the rest placed it. It is none of ours, and without the
// binding of the hub, nobody goes on.
//
// Proves: GROUPS-9, GROUPS-11, GROUPS-13
func TestTheRootIsThereBeforeTheFirstBuild(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build("GitServer/forge", moving, joined)
	root := in{"owner": "somebody", "on": "cluster/hub"}
	w.Put(byHub+"hub", root)
	r := w.run(t.Context(), "apply")
	if r.code(engineOnHub) != "safety.foreign" || !slices.Equal(w.roots(), []string{"hub"}) || len(asMap(w.Thing("engine/hub")["groups"])) > 0 {
		t.Errorf("without the hub, it ends with %s, and the engine has %v", r.failures(), w.Thing("engine/hub"))
	}
	w.grouped(pair, places)
	w.build()
	w.placed("hub", "west")
	if !reflect.DeepEqual(w.Thing(byHub+"hub"), root) {
		t.Errorf("the root was changed to %v", w.Thing(byHub+"hub"))
	}
}

// Each place where the hub can have brought the root, with units that have work on every member. As long as the hub works on it,
// everybody waits, and no text tells a person to delete anything.
//
// Proves: GROUPS-6, GROUPS-10, GROUPS-11, GROUPS-13
func TestWhereAHubBringsTheRoot(t *testing.T) {
	t.Parallel()
	all := []string{moving, joined, placing, engineOnHub, engineOnWest}
	w := newWorld(t)
	w.grouped(pair, places)
	w.build()
	before := w.record(moving)
	waits := func(about string) {
		t.Helper()
		w.held("groups.primary", about, all...)
		for _, command := range []string{"plan", "capture"} {
			why := w.run(t.Context(), "plan").noted("groups.primary")[moving]
			if command == "capture" {
				why = w.stopped()[group]
			}
			if why == nil || !strings.HasPrefix(why.Next, "Look at KubernetesCluster/other: ") || !strings.Contains(why.Next, "delete nothing on a member") || strings.Contains(why.Next, "forget") {
				t.Errorf("`%s` says %+v", command, why)
			}
		}
		if r := w.run(t.Context(), "destroy", joined, moving, placing, engineOnHub); !strings.Contains(r.Error, about) || !strings.Contains(r.Next, "delete nothing on a member") || r.Code != "groups.primary" || len(r.Outcomes) > 0 {
			t.Errorf("`destroy` ends with %+v", r)
		}
	}
	puts, leaves := w.carried("hub")
	w.grouped(ofWest, places) // so that everybody has work
	puts("west")
	waits("is on KubernetesCluster/hub and on KubernetesCluster/west.")
	w.Change(byHub+"hub", in{"leaves": true})
	waits("is on KubernetesCluster/hub and on KubernetesCluster/west, and KubernetesCluster/hub deletes it.")
	leaves()
	w.uproot("west")
	waits("is on no member.")
	back := w.silent("hub")
	w.failed("safety.unknown", moving)
	back()
	puts("west")
	w.Change(byHub+"west", in{"leaves": true})
	waits("is on KubernetesCluster/west, and KubernetesCluster/west deletes it.")

	// The hub is done. The next `apply` only makes the links: no program moves anything.
	w.Change(byHub+"west", in{"leaves": nil})
	w.fresh("effects")
	w.build()
	w.placed("west", "hub")
	w.moved(before, "west")
	w.joins(moving, "west", "[hub west]", "hub", "west")
	if effects := strings.Join(w.lines("effects"), "\n"); strings.Contains(effects, "root") {
		t.Errorf("it moves something:\n%s", effects)
	}

	// The input names the old member again.
	w.grouped(pair, places)
	w.held("groups.primary", "is on KubernetesCluster/west, and `primaryRef` names `hub`.", all...)
}

// The hub was there once, and now no member has the root. So only the hub knows where the group is and brings it back, also
// when nothing knows the workload any more. A second one on the primary would work beside it.
//
// Proves: GROUPS-10, GROUPS-11
func TestOnlyTheHubKnowsWhereTheGroupIs(t *testing.T) {
	t.Parallel()
	for name, lost := range map[string]func(w *world, puts func(string), leaves func()){
		"in the middle of a move": func(w *world, _ func(string), leaves func()) {
			leaves()
			w.forget(moving)
			const waits = "is on no member. So something moves the group now"
			w.held("groups.primary", waits, moving)
			w.lose("west") // also when one member is new: the other one can still have the data
			w.held("groups.primary", waits, moving)
		},
		"in the middle of a move, after a removal that failed": func(w *world, _ func(string), leaves func()) {
			w.disturb(rule{Unit: placing, Operation: "remove", At: "begin", Do: "fail", Always: true})
			w.run(w.Context(), "destroy", placing)
			w.disturb()
			if r := w.record(placing); r.State == store.Done || !r.Removing || w.Thing("mover/"+placing) == nil {
				w.Fatalf("the hub has let go already: %+v", r)
			}
			leaves()
			w.forget(moving)
			w.held("groups.primary", "is on no member. So something moves the group now", moving)
		},
		"on a member without an answer": func(w *world, puts func(string), leaves func()) {
			leaves()
			puts("west")
			w.forget(moving)
			back := w.silent("west")
			w.held("safety.unknown", "KubernetesCluster/west: Nobody knows whether it has the root", moving)
			back()
		},
		"all members were lost, and are new": func(w *world, puts func(string), _ func()) {
			w.lose("west")
			w.disturb(rule{Unit: "Machine/west-01", Operation: "create", At: "begin", Do: "fail", Always: true}) // so it is left out
			w.run(w.Context(), "apply")
			w.disturb()
			if made, known := w.record(placing).Uses[west]; made != "" || !known || w.record(west).Unit != "" {
				w.Errorf("what places the root does not go on without the first one: %+v", w.record(placing))
			}
			w.lose("hub")
			w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
			const anew = "is on no member. Each member is new, or its record was forgotten."
			w.held("groups.primary", anew, moving, joined, placing)
			if w.record(hub).State != store.Done || w.record(west).State != store.Done {
				w.Error("the members wait for the root of their group")
			}
			w.held("groups.primary", anew, moving, joined, placing) // the run knew nothing of `west` when it was connected
			back := w.silent("west")
			w.held("safety.unknown", "KubernetesCluster/west: Nobody knows whether it has the root", moving) // so nobody destroys anything
			back()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(pair, places)
			w.build()
			puts, leaves := w.carried("hub")
			lost(w, puts, leaves)
			if on := w.runs(); w.record(moving).Unit != "" || slices.Contains(on, "hub") {
				t.Errorf("the workload runs on %q, and its record is %+v", on, w.record(moving))
			}
		})
	}
}

// `destroy` of everything fails right after the only member is gone. The run that places the root goes together with its own
// cluster, so its record is not `done` any more, and nobody waits for it when all is built again.
//
// Proves: GROUPS-10, GROUPS-11, DESTROY-83
func TestARemovalOfEverythingWasCutAndAllIsBuiltAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const byWest = "AddonBinding/placing on " + west
	w.grouped(strings.Replace(pair, "    - west\n", "", 1), map[string]string{"input-files/addons/joined.yaml": "",
		"input-files/addons/placing.yaml": strings.Replace(places["input-files/addons/placing.yaml"], "- other", "- west", 1)})
	w.build()
	w.disturb(rule{Unit: hub, Operation: "remove", At: "after no cluster", Do: "fail"})
	w.run(t.Context(), "destroy")
	if r := w.record(byWest); !r.Destroying || r.Uses[group] == "" || w.Thing("cluster/hub") != nil || w.record(moving).Unit == "" {
		t.Fatalf("the removal was not cut where it must be: %+v", r)
	}
	w.disturb()
	w.Lose(byHub + "hub")
	for range 2 { // before the clusters are built, and after
		r := w.run(t.Context(), "apply")
		if e := r.noted("groups.primary")[moving]; e == nil || !strings.Contains(e.Next, "and its data is lost too, run `bootwright forget --name AddonBinding/moving@pair`") {
			t.Errorf("`apply` ends with %s and says %+v", r.failures(), e)
		}
	}
	w.forget(moving)
	w.build()
	if on := w.roots(); w.record(byWest).State != store.Done || !inGit(w.record(moving)) || !slices.Equal(on, []string{"hub"}) || w.Thing(byHub+"hub") == nil {
		t.Errorf("the root is on %q, and the records are %+v and %+v", on, w.record(byWest), w.record(moving))
	}
}

// Nobody waits for ever: the root comes a moment after the first build of the hub. And before the hub was ever done, nothing
// can have moved the group.
//
// Proves: GROUPS-11, GROUPS-13
func TestTheRootComesLater(t *testing.T) {
	t.Parallel()
	fails := func(unit, operation string) rule {
		return rule{Unit: unit, Operation: operation, At: "begin", Do: "fail", Always: true}
	}
	t.Run("after the first build", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.grouped(pair, places)
		w.disturb(fails(engineOnHub, "create"), fails(engineOnWest, "create"))
		if r := w.run(t.Context(), "apply"); r.code(engineOnHub) != "demo.failed" || w.record(placing).State != store.Done {
			t.Fatalf("it ends with %s", r.failures())
		}
		w.disturb()
		root := w.Thing(byHub + "hub")
		w.Lose(byHub + "hub")
		w.held("groups.primary", "is on no member.", engineOnHub, engineOnWest)
		w.Put(byHub+"hub", root)
		w.build()
		w.placed("hub", "west")
	})
	t.Run("before the first build", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.grouped(pair, nil)
		w.build()
		w.uproot("hub") // of our own engine
		w.grouped(pair, places)
		w.disturb(fails(placing, "program"))
		if r := w.run(t.Context(), "apply"); r.code(placing) != "demo.failed" {
			t.Fatalf("it ends with %s", r.failures())
		}
		w.disturb()
		w.build()
		if on := w.roots(); !slices.Equal(on, []string{"hub"}) || w.Thing(byHub+"hub") == nil || !inGit(w.record(moving)) {
			t.Errorf("the root is on %q, and the record is %+v", on, w.record(moving))
		}
	})
}

// Every point at which a call fails or the command dies, first in `apply` and then in `destroy` with everything that has to go
// with the hub. A root that the hub let go is one of ours again, and goes with its engine.
//
// Proves: GROUPS-13, GROUPS-14, BUILD-11, BUILD-14, DESTROY-82, DESTROY-83
func TestAPlacedGroupGoesOnFromEveryPoint(t *testing.T) {
	t.Parallel()
	whole, w := newWorld(t), newWorld(t)
	for _, one := range []*world{whole, w} {
		one.grouped(pair, places)
		one.build("GitServer/forge", moving, joined)
	}
	whole.build()
	w.disturb(hurt(placing, engineOnHub, engineOnWest)...)
	w.walk(func(int) {}, "apply")
	w.disturb()
	w.placed("hub", "west")
	w.same(unordered(w.state()), unordered(whole.state()))

	w.refused("groups.placed", "destroy", moving)
	w.refused("groups.placed", "destroy", engineOnWest)
	w.unscarred()
	w.disturb(hurt(placing, engineOnHub)...)
	w.walk(func(int) {}, "destroy", joined, moving, engineOnHub, placing)
	w.nothing()
	if w.record(placing).Unit != "" || w.Thing("mover/"+placing) != nil || len(w.roots()) > 0 || w.Thing("engine/hub") != nil {
		t.Errorf("there is still %+v, and the root is on %q", w.record(placing), w.roots())
	}
}

// Only the protection goes. The hub lets go of everything where it is, and the engine has a root of ours. The next `apply` brings
// the hub back, and changes nothing for the workload.
//
// Proves: GROUPS-13, GROUPS-14
func TestOnlyTheHubGoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, places)
	w.build()
	before := w.record(moving)
	w.removed(placing)
	w.inGit("hub", "west")
	w.fresh("effects")
	w.build()
	w.moved(before, "hub")
	if effects := w.lines("effects"); !slices.Equal(effects, []string{placing + " program: hub", placing + " program: root"}) {
		t.Errorf("the effects are %q", effects)
	}
}

// A person built it all with the runbook. The records that `context take` makes know that the hub places the group.
//
// Proves: CONTEXT-21, GROUPS-13, GROUPS-14
func TestTakeAPlacedGroup(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, places)
	w.build()
	want := w.record(placing)
	if r := w.takes(w.forgotten(), nil); r.Error+r.failures() != "" {
		t.Fatal(r.Error, r.failures())
	}
	if r := w.record(placing); r.Places != group || r.Uses[group] != want.Uses[group] {
		t.Errorf("the record was %+v\nand is %+v", want, r)
	}
	w.refused("groups.placed", "destroy", moving)
	w.build()
	w.placed("hub", "west")
}

// An engine has to start again under a placed root, because its input was corrected. Its clean-up leaves alone what the hub
// brought.
//
// Proves: GROUPS-13, ENGINE-77
func TestTheCleanUpOfAnEngineLeavesAPlacedRoot(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, places)
	w.disturb(rule{Unit: engineOnHub, Operation: "activate", At: "begin", Do: "fail", Always: true}, rule{Unit: engineOnWest, Operation: "create", At: "begin", Do: "fail", Always: true})
	if r := w.run(t.Context(), "apply"); r.code(engineOnHub) != "demo.failed" || w.Thing(byHub+"hub") == nil {
		t.Fatalf("the first try ends with %s", r.failures())
	}
	w.disturb()
	more := maps.Clone(places)
	more["input-files/git/later.yaml"] = head + "GitRepository\nmetadata:\n  name: later\n\nspec:\n  serverRef: forge\n  project: platform/later\n  branch: main\n"
	w.grouped(pair, more, edit{"input-files/git/engine.yaml", "repositoryRef: engines", "repositoryRef: later"})
	w.fresh("effects")
	w.build()
	if effects := w.lines("effects"); !slices.Contains(effects, engineOnHub+" remove: no engine") || slices.ContainsFunc(effects, func(line string) bool { return strings.Contains(line, "root") }) {
		t.Errorf("the effects are %q", effects)
	}
	w.placed("hub", "west")
}
