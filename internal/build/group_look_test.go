package build

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
)

var space = kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "member"} // that Git has of the workload

// uproot takes the root of the group and its application away from the engine of some clusters. The content stays there.
func (w *world) uproot(clusters ...string) {
	w.Helper()
	for _, cluster := range clusters {
		apps := asMap(w.Thing("engine/" + cluster)["applications"])
		delete(apps, app)
		w.Change("engine/"+cluster, in{"groups": nil, "applications": apps})
		w.Lose(byHub + cluster)
	}
}

// runs names the clusters that have the content of the workload.
func (w *world) runs() (on []string) {
	for _, cluster := range []string{"hub", "west"} {
		if w.APIs[cluster].Get(space) != nil {
			on = append(on, cluster)
		}
	}
	return on
}

// A person is in the middle of a move: nobody has the root, and the content is on both members. So neither the old primary nor
// the new one gets the root, before one of them has the content alone. A Namespace that the workload has on every member, for
// its Secrets, does not count. A root that is not ours can be the one of the workload.
//
// Proves: GROUPS-11
func TestNobodyGetsTheRootInTheMiddleOfAMove(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const folder = "member-moving/clusters/pair/agent/"
	w.grouped(pair, nil)
	w.build()
	file := strings.ReplaceAll(w.branch(w.path("git/platform/base.git"))[folder+"kustomization.yaml"], `\n`, "\n")
	w.people("platform/base", map[string]string{
		folder + "kustomization.yaml": strings.Replace(file, "  - inputs.yaml\n", "  - inputs.yaml\n  - keys.yaml\n", 1),
		folder + "keys.yaml":          "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: member-keys\n",
	})
	w.capture("base", "platform/base")
	w.grouped(pair, nil)
	before := w.record(moving)
	puts, _ := w.carried("hub")
	puts("west")
	w.uproot("hub", "west")
	w.leaves(joined, "other")
	w.held("groups.primary", "Namespace/member on KubernetesCluster/west is there", joined)
	if e := w.run(t.Context(), "plan").noted("groups.primary")[joined]; len(e.Detail) != 1 {
		t.Errorf("it names %q", e.Detail)
	}
	w.grouped(ofWest, nil)
	w.held("groups.primary", "Namespace/member on KubernetesCluster/hub is there", moving, joined, engineOnHub, engineOnWest)
	w.APIs["hub"].Remove(space)

	owner := w.Thing("engine/hub")["owner"]
	w.Change("engine/hub", in{"owner": "somebody"})
	w.held("safety.unknown", "whether it has the root of ClusterGroup/pair", moving, joined, engineOnHub, engineOnWest)
	if e := w.run(t.Context(), "plan").noted("safety.unknown")[joined]; !strings.HasPrefix(e.Next, "Find out who made it.") {
		t.Errorf("for a root of somebody else, it says %q", e.Next)
	}
	w.Change("engine/hub", in{"owner": owner})
	w.build()
	w.inGit("west", "hub")
	w.moved(before, "west")
}

// The workload runs on the other member with its root, and the record does not say that Git owns it. Nobody builds a second one.
//
// Proves: GROUPS-10, GROUPS-11
func TestTheRecordDoesNotKnowOfTheRoot(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		from  string
		loses func(w *world)
		unit  string
	}{
		"somebody forgot it": {ofWest, func(w *world) { w.grouped(pair, nil); w.forget(moving) }, moving},
		"its cluster was destroyed, and `apply` never knew the other member": {alone, func(w *world) {
			puts, leaves := w.carried("hub")
			puts("west")
			leaves()
			w.grouped(pair, nil)
			w.removed(hub)
		}, moving},
		"it is older than the hand-over": {pair, func(w *world) {
			puts, _ := w.carried("hub")
			puts("west")
			w.uproot("hub")
			r := w.record(moving)
			r.HandedOver = time.Time{}
			w.Write(func(writer *store.Writer) error { return writer.Put(r) })
		}, engineOnHub},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(c.from, nil)
			w.build()
			c.loses(w)
			on := w.runs()
			w.held("groups.primary", "is on KubernetesCluster/west, and `primaryRef` names `hub`.", c.unit)
			if now := w.runs(); !slices.Equal(now, on) || !slices.Equal(w.roots(), []string{"west"}) {
				t.Errorf("the content was on %q and is on %q, and the root is on %q", on, now, w.roots())
			}
		})
	}
}

// A cluster leaves the group and still has the root. The workload has no Secrets there, so only its last `apply` names it.
//
// Proves: GROUPS-11
func TestTheRootIsOnAFormerMember(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	more := settingsOn("pair")
	more["input-files/addons/moving.yaml"], more["input-files/addons/joined.yaml"] = "", ""
	w.grouped(pair, more)
	w.build()
	w.Change("engine/west", in{"groups": w.Thing("engine/hub")["groups"]})
	w.grouped(alone, more)
	w.held("groups.primary", "is on KubernetesCluster/hub and on KubernetesCluster/west", "AddonBinding/settings on ClusterGroup/pair", engineOnHub)
}

// Nobody has the root, and the engine of the primary gets it once more. When this is cut, the next `apply` finds a part of the
// group there, and still goes on to the end.
//
// Proves: GROUPS-11, BUILD-11
func TestTheRootComesBackAfterACut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build()
	w.uproot("hub")
	w.leaves(joined, "other")
	w.disturb(rule{Unit: engineOnHub, Operation: "create", At: "after applications", Do: "kill"})
	w.own("apply")
	if w.disturb(); len(w.lines("disturbed")) != 1 || !slices.Equal(w.roots(), []string{"hub"}) {
		t.Fatalf("it is stopped at %q, and the root is on %q", w.lines("disturbed"), w.roots())
	}
	w.build()
	w.inGit("hub", "west")
}

// A cluster left its group and has the workload of another one now. Its engine goes with the root of this one.
//
// Proves: GROUPS-10, ENGINE-77
func TestAClusterChangesItsGroup(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(ofWest, nil)
	w.build()
	more := settingsOn("solo")
	more["input-files/groups/solo.yaml"] = strings.NewReplacer("name: pair", "name: solo", "    - west\n", "").Replace(pair)
	w.grouped(strings.Replace(ofWest, "    - hub\n", "", 1), more)
	w.build()
	if there := w.Thing("engine/hub")["groups"]; asMap(there)["solo"] == nil {
		t.Fatalf("the engine has the roots %v", there)
	}
	w.removed(engineOnHub) // the made-up engine says when a root stays
	if on := w.roots(); !slices.Equal(on, []string{"west"}) {
		t.Errorf("the root of the other group is on %q", on)
	}
}

// The root was moved, and `capture` told the record so. The content stayed on the old primary, and has the UIDs of the record.
// So it goes from there.
//
// Proves: GROUPS-10, GROUPS-12
func TestDestroyTakesWhatTheRecordNames(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	more := map[string]string{"input-files/addons/joined.yaml": ""}
	w.grouped(pair, more)
	w.build()
	puts, _ := w.carried("hub")
	puts("west")
	w.APIs["west"].Remove(space)
	w.uproot("hub")
	w.grouped(ofWest, more)
	r := w.record(moving)
	w.Write(func(writer *store.Writer) error { // as `capture` does it
		commit, _, err := writer.Input(t.Context())
		w.must(err)
		_, err = writer.MarkCapture(t.Context(), commit, nil)
		r.Known.Commit = commit
		return errors.Join(err, writer.Put(r))
	})
	if r := w.run(t.Context(), "destroy", moving, engineOnWest); r.Error+r.failures() != "" || w.runs() != nil || w.record(moving).Unit != "" {
		t.Errorf("it ends with %s %s, and the content is on %q", r.Error, r.failures(), w.runs())
	}
}

// `destroy` waits for an answer, and meanwhile the root changes its place. Then it ends before its first effect.
//
// Proves: GROUPS-10, GROUPS-11
func TestTheRootMovesBeforeTheRemoval(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		during    func(w *world)
		code, now string
	}{
		"nothing":  {func(*world) {}, "", ""},
		"it moves": {func(w *world) { puts, leaves := w.carried("hub"); puts("west"); leaves() }, "groups.primary", "Now it is found on " + west + "."},
		"both have it": {func(w *world) { puts, _ := w.carried("hub"); puts("west") }, "groups.primary",
			"Now it is found on " + hub + " and on " + west + "."},
		"it is gone":            {func(w *world) { w.uproot("hub") }, "groups.primary", "Now it is found on no member."},
		"the primary is silent": {func(w *world) { w.silent("hub") }, "safety.unknown", hub},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(pair, map[string]string{"input-files/addons/joined.yaml": ""})
			w.build()
			b, end, err := w.open("destroy")
			w.must(err)
			defer end()
			gone, err := b.LookAway(t.Context(), []string{moving, engineOnHub})
			w.must(err)
			c.during(w)
			before := w.everything()
			w.fresh("effects")
			outcomes, err := b.Destroy(t.Context(), gone)
			if c.code == "" {
				if r := (report{Outcomes: outcomes}); err != nil || r.failures() != "" || w.runs() != nil {
					t.Errorf("it ends with %v %s, and the content is on %q", err, r.failures(), w.runs())
				}
				return
			}
			if fail.Code(err) != c.code || !strings.Contains(err.Error(), c.now) || outcomes != nil {
				t.Errorf("it ends with %v, and must say: %s", err, c.now)
			}
			if w.same(w.everything(), before); len(w.lines("effects")) > 0 {
				t.Errorf("it changes %q", w.lines("effects"))
			}
		})
	}
}

// A person moved the workload away and back, and no `apply` ran since. `destroy` does not take away what its record does not
// name, and says so. The next `apply` connects the workload, and then `destroy` takes everything.
//
// Proves: GROUPS-10, GROUPS-12, SAFETY-1
func TestAWorkloadThatCameBackIsDestroyed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, map[string]string{"input-files/addons/joined.yaml": ""})
	w.build()
	puts, leaves := w.carried("hub")
	puts("west")
	leaves()
	puts, leaves = w.carried("west")
	puts("hub")
	leaves()
	if r := w.run(t.Context(), "plan", moving); r.action(moving) != "skip" {
		t.Errorf("`plan` finds work: %s", r.action(moving))
	}
	for range 2 {
		w.fresh("effects")
		r := w.run(t.Context(), "destroy", moving, engineOnHub)
		if r.Code != "groups.primary" || !strings.Contains(r.Error, moving) || len(w.lines("effects")) > 0 || !slices.Equal(w.runs(), []string{"hub"}) || !slices.Equal(w.roots(), []string{"hub"}) {
			t.Errorf("it ends with %s, and changes %q", r.Error, w.lines("effects"))
		}
	}
	w.build()
	w.inGit("hub", "west")
	if r := w.run(t.Context(), "destroy", moving, engineOnHub); r.Error+r.failures() != "" || w.runs() != nil || w.member(moving) != nil || w.record(moving).Unit != "" {
		t.Errorf("it ends with %s %s, and the content is on %q", r.Error, r.failures(), w.runs())
	}
}

// anew gives an object another UID, as when an engine or a person makes it again.
func (w *world) anew(cluster string, ref kube.Ref) {
	w.Helper()
	live := w.APIs[cluster].Get(ref)
	delete(live["metadata"].(in), "uid")
	w.APIs[cluster].Remove(ref)
	w.APIs[cluster].Put(live)
}

// `apply` started the workload again after a `destroy` that was cut, and this try failed too. Then the engine made the content
// again. `destroy` is refused, and the next `apply` builds the workload, so the record needs no note for it.
//
// Proves: GROUPS-12, BUILD-15
func TestAnUnfinishedWorkloadHasOtherContent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, map[string]string{"input-files/addons/joined.yaml": ""})
	w.build()
	w.disturb(rule{Unit: west, Operation: "remove", At: "begin", Do: "fail", Always: true})
	w.run(t.Context(), "destroy", hub, west)
	w.disturb(rule{Unit: moving, Operation: "program", At: "begin", Do: "fail", Always: true})
	w.Lose("member/" + moving)
	w.run(t.Context(), "apply")
	w.disturb()
	w.anew("hub", space)
	before := w.record(moving)
	if before.State != store.Failed || !owned(before) {
		t.Fatalf("the record is %+v", before)
	}
	if r := w.run(t.Context(), "destroy", moving, engineOnHub); r.Code != "groups.primary" || !reflect.DeepEqual(w.record(moving), before) {
		t.Errorf("it ends with %s, and the record is %+v", r.Error, w.record(moving))
	}
	w.build()
	w.inGit("hub", "west")

	// Something makes the object anew all the time. Without it, nothing holds `destroy` up, also with no `apply` before.
	w.anew("hub", space)
	if r := w.run(t.Context(), "destroy", moving, engineOnHub); r.Code != "groups.primary" || !strings.Contains(r.Next, "take it out of Git") {
		t.Errorf("it ends with %s, and says %q", r.Error, r.Next)
	}
	w.APIs["hub"].Remove(space)
	if r := w.run(t.Context(), "destroy", moving, engineOnHub); r.Error+r.failures() != "" || w.runs() != nil {
		t.Errorf("it ends with %s %s, and the content is on %q", r.Error, r.failures(), w.runs())
	}
}

// `destroy` of both clusters fails at one of them, and `apply` builds that one again. The workload is complete after all, and the
// new member gets its Secrets in the same command.
//
// Proves: BUILD-19, BUILD-21, GROUPS-7
func TestAMemberIsNewForACompleteWorkload(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build()
	w.disturb(rule{Unit: west, Operation: "remove", At: "begin", Do: "fail", Always: true})
	w.run(t.Context(), "destroy", hub, west)
	w.disturb()
	if r := w.record(moving); !r.Destroying || w.record(hub).Unit == "" {
		t.Fatalf("the record is %+v", r)
	}
	w.build()
	w.inGit("hub", "west")
	w.fresh("calls")
	if w.build(); len(w.lines("calls")) > 0 {
		t.Errorf("the next `apply` makes calls: %q", w.lines("calls"))
	}
}

// `apply` starts a workload again and dies after its last step. So its record does not say what it uses, but Git owns it, and
// it is complete. The next `apply` connects it, and then its record says that like any other, for the next loss.
//
// Proves: BUILD-19, BUILD-21, GROUPS-10
func TestAWorkloadIsCompleteAndNobodyKnowsWhatItUses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build()
	before := w.record(moving)
	cut := before
	cut.State, cut.Uses, cut.Offered = store.Working, nil, true
	w.Write(func(writer *store.Writer) error { return writer.Put(cut) })
	w.build()
	if after := w.record(moving); !owned(after) || !slices.Equal(slices.Sorted(maps.Keys(after.Uses)), slices.Sorted(maps.Keys(before.Uses))) {
		t.Errorf("the record is %+v", after)
	}
	w.inGit("hub", "west")
	w.fresh("calls")
	if w.build(); len(w.lines("calls")) > 0 {
		t.Errorf("the next `apply` makes calls: %q", w.lines("calls"))
	}
}

const settings = "AddonBinding/settings on ClusterGroup/pair"

var product = kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "product"} // that a product makes on each cluster

// onProduct gives a second workload, whose content also changes the Namespace of the product.
func onProduct() map[string]string {
	more := settingsOn("pair")
	const file, step = "addons/settings/addon.yaml", "    - name: place\n      k8s:\n"
	more[file] = strings.Replace(more[file], step, step+"        existing:\n          - apiVersion: v1\n            kind: Namespace\n            name: product\n\n", 1)
	more["addons/settings/k8s/place/place.yaml"] += "\n---\napiVersion: v1\nkind: Namespace\nmetadata:\n  name: product\n  labels:\n    demo: \"yes\"\n"
	return more
}

// products builds the clusters, and the product makes its Namespace on each.
func (w *world) products() {
	w.Helper()
	w.build(hub, west)
	for _, cluster := range []string{"hub", "west"} {
		w.Arrive(cluster)
		w.APIs[cluster].Put(kube.Object{"apiVersion": "v1", "kind": "Namespace", "metadata": in{"name": "product"}})
	}
}

// A product makes its Namespace again. `destroy` never removes that one, so it goes on.
//
// Proves: GROUPS-12
func TestAProductMakesItsObjectAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, onProduct())
	w.products()
	w.build()
	w.anew("hub", product)
	w.removed(settings, moving, joined, engineOnHub)
	if w.APIs["hub"].Get(product) == nil || w.APIs["hub"].Get(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "settings"}) != nil {
		t.Errorf("the cluster has %q", w.APIs["hub"].Names())
	}
}

// Nobody has the root, and the primary has everything. On the other member, a product, the `secrets` step of another workload
// or an add-on of this cluster made an object with the same name. That is no second copy, so the root comes back.
//
// Proves: GROUPS-11
func TestAnotherUnitHasTheSameObject(t *testing.T) {
	t.Parallel()
	const file, place = "input-files/addons/settings.yaml", "addons/settings/k8s/place/place.yaml"
	namespace := func(name string) string { return "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: " + name + "\n" }
	secrets, ofWest := settingsOn("pair"), settingsOn("west")
	secrets[place] = namespace("member-keys")
	ofWest[place], ofWest[file] = namespace("member"), strings.Replace(ofWest[file], "kind: ClusterGroup", "kind: KubernetesCluster", 1)
	for name, more := range map[string]map[string]string{"a product": onProduct(), "a `secrets` step": secrets, "an add-on of the member": ofWest} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(pair, more)
			w.products()
			w.build()
			w.Change("engine/hub", in{"groups": nil, "applications": in{}})
			w.leaves(joined, "other")
			if w.build(); !slices.Equal(w.roots(), []string{"hub"}) {
				t.Errorf("the root is on %q", w.roots())
			}
		})
	}
}
