package build

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
)

// Here `hub` and `west` are two hubs and a group of their own. The run that places the root of the other group is a workload of
// theirs. The members of the other group are two clusters that others run. `west` is the active hub, and the Git server is on `hub`.
const (
	byHubs     = "AddonBinding/placing on ClusterGroup/hubs"
	hubsApp    = "mover-root"                                                                                                     // the application of the run that places the group
	bothHubs   = head + "ClusterGroup\nmetadata:\n  name: hubs\n\nspec:\n  clusterRefs:\n    - hub\n    - west\n\n  primaryRef: " // here comes the active one
	placedPair = head + "ClusterGroup\nmetadata:\n  name: pair\n\nspec:\n  clusterRefs:\n    - other\n    - east\n\n  primaryRef: other\n"
	onHubs     = head + "AddonBinding\nmetadata:\n  name: placing\n\nspec:\n  addon: mover\n\n  targets:\n    kind: ClusterGroup\n\n    names:\n      - hubs\n\n" +
		"  gitOps:\n    repositoryRef: base\n\n  inputs:\n    objects:\n      group: pair\n"
	engineOnOther = "GitOpsEngine/engine on KubernetesCluster/other"
	engineOnEast  = "GitOpsEngine/engine on KubernetesCluster/east"
)

var rootOfPair = kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "kube-system", Name: "root-pair"} // what the hub places

// hubs commits the platform with both groups and this active hub. The first time, it makes the fourth cluster.
func (w *world) hubs(active string) {
	w.Helper()
	if w.APIs["east"] == nil {
		w.another("east")
		w.Put("cluster/east", in{"owner": nil, "id": buildtest.ID(), "members": []string{}, "labels": nil})
		w.Arrive("east")
		w.Set(map[string]map[string]string{"east-login": {"kubeconfig": string(w.APIs["east"].Kubeconfig)}})
	}
	w.Input(func(files map[string]string) {
		all := func(name string) string { // an add-on for all four clusters
			return strings.Replace(files[name], "      - west\n", "      - west\n      - other\n      - east\n", 1)
		}
		files["input-files/addons/engine.yaml"], files["input-files/addons/storage.yaml"] = all("input-files/addons/engine.yaml"), all("input-files/addons/storage.yaml")
		files["input-files/addons/elsewhere.yaml"] = ""
		files["input-files/clusters/east.yaml"] = strings.ReplaceAll(files["input-files/clusters/other.yaml"], "other", "east")
		files["input-files/seed.yaml"] = seed + "---\n" + head + "Secret\nmetadata:\n  name: east-login\n\nspec:\n  type: opaque\n\n  parts:\n    - kubeconfig\n"
		files[pairFile], files["input-files/groups/hubs.yaml"] = placedPair, bothHubs+active+"\n"
		files["input-files/addons/moving.yaml"], files["input-files/addons/placing.yaml"] = workload, onHubs
		files[onOther.file] = strings.Replace(files[onOther.file], onOther.old, onOther.new, 1)
	})
}

// placedBy says that this hub places the group and the other one does not, and that the root of the group is on `other` alone.
func (w *world) placedBy(active, passive string) {
	w.Helper()
	r, thing := w.record(byHubs), w.Thing("mover/"+byHubs)
	if r.Places != group || r.HandedOver.IsZero() || r.State != store.Done || r.Uses[group] != "other of east, other with moving" || thing["on"] != "cluster/"+active {
		w.Errorf("the record is %+v, and the hub has %v", r, thing)
	}
	for hub, wants := range map[string]bool{active: true, passive: false} {
		engine, root := w.Thing("engine/"+hub), w.APIs[hub].Get(rootOfPair)
		if has := asMap(engine["applications"])[hubsApp] != nil; has != wants || (len(asMap(engine["groups"])) > 0) != wants || (root != nil) != wants {
			w.Errorf("%s has %v and %v", hub, root, engine)
		}
	}
	for _, one := range []string{"other", "east"} {
		engine := w.Thing("engine/" + one)
		if here := one == "other"; (w.Thing(byHub+one) != nil) != here || (asMap(engine["applications"])[app] != nil) != here || len(asMap(engine["groups"])) > 0 {
			w.Errorf("%s has %v and %v", one, w.Thing(byHub+one), engine)
		}
	}
}

// takesOver gives a hub what the other one had of the group of the hubs, as a restored backup does.
func (w *world) takesOver(from in, content kube.Object, to string) {
	w.Helper()
	delete(content["metadata"].(in), "uid")
	w.APIs[to].Put(content)
	w.Change("engine/"+to, in{"groups": from["groups"], "applications": mapped(asMap(w.Thing("engine/" + to)["applications"]), in{hubsApp: asMap(from["applications"])[hubsApp]})})
}

// A person makes the other hub the active one, and the placed group stays where it is. `destroy` of everything calls what places
// the group while its members are still there. Each command goes on from every point.
//
// Proves: GROUPS-9, GROUPS-11, GROUPS-12, GROUPS-13, GROUPS-14, DESTROY-83
func TestTwoHubsPlaceAGroup(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.hubs("west")
	w.disturb(hurt(byHubs, engineOnOther)...)
	w.walk(func(int) {}, "apply")
	w.disturb()
	w.placedBy("west", "hub")

	was, content := w.Thing("engine/west"), w.APIs["west"].Get(rootOfPair)
	w.takesOver(was, content, "hub")
	w.hubs("hub")
	r := w.run(t.Context(), "plan")
	if e := r.noted("groups.primary")[byHubs]; e == nil || !strings.Contains(e.Message, "is on KubernetesCluster/hub and on KubernetesCluster/west") {
		t.Errorf("with two active hubs, `plan` says %+v", r.Notes)
	}
	w.APIs["west"].Remove(rootOfPair)
	apps := asMap(was["applications"])
	delete(apps, hubsApp)
	w.Change("engine/west", in{"groups": nil, "applications": apps})
	w.fresh("effects")
	w.build()
	w.placedBy("hub", "west")
	if effects := strings.Join(w.lines("effects"), "\n"); strings.Contains(effects, "root") {
		t.Errorf("the group was moved:\n%s", effects)
	}

	w.fresh("calls")
	w.disturb(hurt(byHubs, engineOnOther)...)
	w.walk(func(int) {}, "destroy")
	w.nothing()
	calls := slices.DeleteFunc(w.lines("calls"), func(line string) bool { return !strings.HasSuffix(line, " remove") })
	first := func(unit string) int { return slices.Index(calls, unit+" remove") }
	if at := first(byHubs); at < first(engineOnHub) || at > first(engineOnOther) || at > first(engineOnEast) || at > first(hub) {
		t.Errorf("the order is %q", calls)
	}
	if left := w.things(); slices.ContainsFunc(left, func(thing string) bool {
		return strings.Contains(thing, "mover") || strings.Contains(thing, "root_") || strings.Contains(thing, "engine")
	}) {
		t.Errorf("there is still %q", left)
	}
}

// Both members of the placed group are lost at once, and one hub with them. The active hub lives. It brings the root as soon as
// it knows a new member, and the next `apply` builds the rest. When it brings nothing, `destroy` of what places the group clears
// the way.
//
// Proves: GROUPS-11
func TestEveryMemberIsNew(t *testing.T) {
	t.Parallel()
	for name, goesOn := range map[string]func(w *world, root in){
		"the hub brings the root": func(w *world, root in) { w.Put(byHub+"other", root) },
		"the hub brings nothing": func(w *world, _ in) {
			w.refused("destroy.in-git", "destroy", byHubs)
			w.removed(byHubs, engineOnHub)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.hubs("hub")
			w.build()
			root := w.Thing(byHub + "other")
			for _, one := range []string{"other", "east"} {
				w.Lose("cluster/" + one)
				w.Put("cluster/"+one, in{"owner": nil, "id": buildtest.ID(), "members": []string{}, "labels": nil})
			}
			w.forget("KubernetesCluster/other", "KubernetesCluster/east")
			for range 2 { // before `apply` has connected them, and after
				r := w.run(t.Context(), "apply")
				e := r.noted("groups.primary")[moving]
				if e == nil || !strings.Contains(e.Message, "is on no member. Each member is new, or its record was forgotten.") || !strings.HasPrefix(e.Next, "First make sure that no forgotten member still runs.") ||
					!strings.Contains(e.Next, "ClusterGroup/hubs brings it") || !strings.Contains(e.Next, "delete nothing there") || !strings.Contains(e.Next, "together with the engine of its cluster") {
					t.Fatalf("`apply` ends with %s and says %+v", r.failures(), e)
				}
				for _, one := range []string{"storage on KubernetesCluster/other", "engine-install on KubernetesCluster/east"} { // what joins a hub goes on like these
					if w.record("AddonBinding/"+one).State != store.Done {
						t.Errorf("%s waits for the root: %s", one, r.failures())
					}
				}
			}
			goesOn(w, root)
			w.build()
			w.placedBy("hub", "west")
		})
	}
}

// The active hub is lost. The placed group stays where it is, and only what stands on the hubs waits for the other one. Later
// this other one moves the group, and the record of the run still says that only the hub knows where it is.
//
// Proves: GROUPS-9, GROUPS-10, GROUPS-11, GROUPS-12, GROUPS-13
func TestTheActiveHubIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.hubs("west")
	w.build()
	was, content := w.Thing("engine/west"), w.APIs["west"].Get(rootOfPair)
	w.lose("west")
	w.disturb(rule{Unit: west, Operation: "create", At: "begin", Do: "fail", Always: true})
	r := w.run(t.Context(), "apply")
	if e := r.noted("groups.primary")[byHubs]; e == nil || r.code(moving) != "" || r.code(engineOnOther) != "" {
		t.Errorf("without an active hub, `apply` ends with %s and says %+v", r.failures(), r.Notes)
	}
	w.takesOver(was, content, "hub")
	w.hubs("hub")
	w.fresh("effects")
	if r := w.run(t.Context(), "apply"); r.code(west) != "demo.failed" || r.code(byHubs) != "" || r.code(moving) != "" {
		t.Errorf("without the lost hub, `apply` ends with %s", r.failures())
	}
	w.disturb()
	w.build()
	w.placedBy("hub", "west")
	if effects := strings.Join(w.lines("effects"), "\n"); strings.Contains(effects, "root") {
		t.Errorf("the group was moved:\n%s", effects)
	}

	w.uproot("other")
	w.APIs["other"].Remove(space)
	w.forget(moving)
	r = w.run(t.Context(), "apply", moving)
	if e := r.noted("groups.primary")[moving]; e == nil || !strings.Contains(e.Message, "is on no member") || w.APIs["other"].Get(space) != nil {
		t.Errorf("in the middle of a move, `apply` ends with %s and says %+v", r.failures(), r.Notes)
	}
}
