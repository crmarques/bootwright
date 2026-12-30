package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

const (
	pair   = " on ClusterGroup/pair"
	forge  = "AddonBinding/forge" + pair
	moving = "AddonBinding/moving" + pair
	joined = "AddonBinding/joined on KubernetesCluster/other"
)

// grouped gives the platform with its two clusters as a group: the Git server and one more add-on are workloads of it, and an
// add-on on a third cluster names the group.
func grouped(t *testing.T, edits ...[3]string) *input.Model {
	t.Helper()
	const head = "apiVersion: bootwright.io/v1alpha1\nkind: "
	return platform(t, slices.Concat([][3]string{
		{"groups/pair.yaml", "", head + "ClusterGroup\nmetadata:\n  name: pair\nspec:\n  clusterRefs: [hub, west]\n  primaryRef: hub\n"},
		{"addons/forge.yaml", "    kind: KubernetesCluster\n\n    names:\n      - hub\n", "    kind: ClusterGroup\n    names: [pair]\n"},
		{"addons/moving.yaml", "", head + "AddonBinding\nmetadata:\n  name: moving\nspec:\n  addon: member\n  targets:\n    kind: ClusterGroup\n    names: [pair]\n" +
			"  gitOps:\n    repositoryRef: shared\n  inputs:\n    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n" +
			"  dependsOn: [engine-install, forge]\n"},
		{"addons/joined.yaml", "", head + "AddonBinding\nmetadata:\n  name: joined\nspec:\n  addon: member\n  targets:\n    kind: KubernetesCluster\n    names: [other]\n" +
			"  inputs:\n    objects:\n      group: pair\n"},
	}, edits)...)
}

func unit(t *testing.T, p *Plan, id string) *Unit {
	t.Helper()
	at := slices.IndexFunc(p.Units, func(u *Unit) bool { return u.ID == id })
	if at < 0 {
		t.Fatalf("%s is no unit", id)
	}
	return p.Units[at]
}

// Proves: GROUPS-4, GROUPS-5, GROUPS-9, BINDINGS-1
func TestWhatWaitsForAGroup(t *testing.T) {
	p, err := Make(grouped(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	const clusters, storage = "KubernetesCluster/hub\nKubernetesCluster/west", "AddonBinding/storage" + hub + "\nAddonBinding/storage" + west
	for id, want := range map[string]string{
		forge:             storage + "\n" + clusters,
		moving:            "AddonBinding/engine-install" + hub + "\nAddonBinding/engine-install" + west + "\n" + forge + "\n" + storage + "\n" + clusters,
		joined:            storage + "\nKubernetesCluster/hub\nKubernetesCluster/other\nKubernetesCluster/west",
		"GitServer/forge": forge,
		engine + hub:      "AddonBinding/engine-install" + hub + "\nGitRepository/base\nGitRepository/engines\nGitRepository/shared",
		engine + west:     "AddonBinding/engine-install" + west + "\nGitRepository/base\nGitRepository/engines\nGitRepository/shared",
	} {
		compare(t, strings.Join(unit(t, p, id).Needs, "\n"), want)
	}
	for _, id := range []string{engine + hub, engine + west} {
		if u := unit(t, p, id); !slices.Contains(u.Awaits, forge) || !slices.Contains(u.Awaits, moving) || slices.Contains(u.Awaits, joined) {
			t.Errorf("%s only takes over when these are done: %q", id, u.Awaits)
		}
	}
	for _, id := range []string{"GitRepository/base", "GitRepository/shared", "GitRepository/engines"} {
		if u := unit(t, p, id); !slices.Contains(u.After, forge) || !slices.Contains(u.After, moving) {
			t.Errorf("%s only comes after %q", id, u.After)
		}
	}
	if len(unit(t, p, joined).Input) != 1 || Find(grouped(t), forge) == nil || Find(grouped(t), "AddonBinding/forge"+hub) != nil {
		t.Error("a group is no part of what names it, and a workload is one unit")
	}
}

// The members of a group and its primary can change. Only a workload that Git does not own yet stays as it is.
//
// Proves: GROUPS-6, BUILD-6
func TestAnotherPrimary(t *testing.T) {
	records, old := built(t, grouped(t))
	after := grouped(t, [3]string{"groups/pair.yaml", "primaryRef: hub", "primaryRef: west"})
	compare(t, refused(t, after, records, old), "")
	change(records, moving, func(r *Record) { r.HandedOver = false })
	compare(t, refused(t, after, records, old), "build.locked "+moving+": ClusterGroup/pair spec.primaryRef: it was `hub` and is `west`")
	compare(t, refused(t, grouped(t, [3]string{"groups/pair.yaml", "[hub, west]", "[west, hub]"}), records, old), "")
	change(records, moving, func(r *Record) { r.Done = false })
	compare(t, refused(t, after, records, old), "")

	// Everything else of a workload that Git owns stays locked.
	after = grouped(t, [3]string{"groups/pair.yaml", "primaryRef: hub", "primaryRef: west"}, [3]string{"addons/forge.yaml", "repositoryRef: base", "repositoryRef: shared"})
	compare(t, refused(t, after, records, old), "build.locked "+forge+": "+forge+" spec.gitOps.repositoryRef: it was `base` and is `shared`")
}

// Every engine of the group gets what a workload needs, so that it can take it over.
//
// Proves: GROUPS-9, BUILD-6, BUILD-20
func TestAWorkloadThatComesLater(t *testing.T) {
	m := grouped(t)
	records, old := built(t, m)
	delete(records, moving)
	p, err := Make(m, records, old)
	if err != nil {
		t.Fatal(err)
	}
	compare(t, actions(p), "build "+moving+"\nextend GitRepository/shared\nextend "+engine+hub+"\nextend "+engine+west)

	// Of all that Git owns, only this workload uses the engine that failed.
	records, old = built(t, m)
	for id := range records {
		change(records, id, func(r *Record) { r.HandedOver = id == moving })
	}
	change(records, engine+west, func(r *Record) { r.Done, r.Commit, r.Digest = false, "lost", "of another input" })
	if locked := refused(t, m, records, old); !strings.HasPrefix(locked, "build.locked "+engine+west+": ") {
		t.Errorf("the engine of a member is not locked: %q", locked)
	}
	change(records, moving, func(r *Record) { r.HandedOver = false })
	compare(t, refused(t, m, records, old), "")
}

// The members of a group or its primary change, or a member is lost. What names the group is connected again, and so is the
// engine of each member. A member that is lost holds nothing up, but the primary does.
//
// Proves: GROUPS-4, GROUPS-6, BUILD-5, BUILD-21
func TestAnotherGroupIsConnected(t *testing.T) {
	const because = " because of ClusterGroup/pair"
	const runs = "connect " + forge + because + "\nconnect " + moving + " because of " + forge + ", ClusterGroup/pair\nconnect " + joined + because + "\n"
	before := grouped(t)
	records, old := built(t, before)
	plan := func(m *input.Model) *Plan {
		t.Helper()
		p, err := Make(m, records, old)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	news := func(p *Plan) string {
		text := ""
		for _, u := range p.Units {
			if u.Action != Skip {
				text += string(u.Action) + " " + u.ID
				if u.New != nil {
					text += " because of " + strings.Join(u.New, ", ")
				}
				text += "\n"
			}
		}
		return sorted(text)
	}
	compare(t, news(plan(before)), "")
	for _, members := range []string{"hub, west", "west, hub"} { // their order says nothing, also without a primary
		m := platform(t, [3]string{"pair.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: pair\nspec:\n  clusterRefs: [" + members + "]\n"})
		compare(t, Find(m, engine+hub).Groups(m)["ClusterGroup/pair"], "of hub, west")
	}
	noPrimary := platform(t, [3]string{"pair.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: pair\nspec:\n  clusterRefs: [hub, west]\n"},
		[3]string{"addons/joined.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: joined\nspec:\n  addon: member\n" +
			"  targets:\n    kind: KubernetesCluster\n    names: [other]\n  inputs:\n    objects:\n      group: pair\n"})
	u := Find(noPrimary, joined) // each member can be the lost one
	u.Action, u.Needs = Connect, []string{"KubernetesCluster/hub", "KubernetesCluster/other", "KubernetesCluster/west"}
	compare(t, strings.Join(u.Must(), " "), "KubernetesCluster/other")
	compare(t, news(plan(grouped(t, [3]string{"groups/pair.yaml", "primaryRef: hub", "primaryRef: west"}))),
		sorted(runs+"connect "+engine+hub+because+"\nconnect "+engine+west+because))
	if again := Connects(records, nil); len(again) > 0 {
		t.Errorf("without an input, the records alone connect %v", again)
	}

	// The cluster of one engine was in a group that is gone, and that of the other one is in the group now.
	for _, id := range []string{forge, moving, joined} {
		delete(records, id)
	}
	records[engine+hub].Uses["ClusterGroup/former"] = "hub of hub, west"
	delete(records[engine+west].Uses, "ClusterGroup/pair")
	again := Connects(records, before)
	if !slices.Equal(again[engine+hub], []string{"ClusterGroup/former"}) || !slices.Equal(again[engine+west], []string{"ClusterGroup/pair"}) || len(again) != 2 {
		t.Errorf("the engines are connected because of %v", again)
	}

	// The member is lost, with all that stood on it.
	records, _ = built(t, before)
	lost := func() {
		for id := range records {
			if id == "KubernetesCluster/west" || strings.HasSuffix(id, west) {
				delete(records, id)
			}
		}
	}
	lost()
	p := plan(before)
	for id, waits := range map[string]string{forge: "KubernetesCluster/hub", moving: "AddonBinding/engine-install" + hub, joined: "KubernetesCluster/other"} {
		u := unit(t, p, id)
		if must := u.Must(); u.Action != Connect || !slices.Contains(must, waits) || slices.ContainsFunc(must, func(id string) bool { return strings.HasSuffix(id, "KubernetesCluster/west") }) {
			t.Errorf("%s: %s, and it waits for %q", id, u.Action, must)
		}
	}
	if p.Only([]string{forge}); strings.Contains(names(p), "KubernetesCluster/west") {
		t.Errorf("one workload takes the lost member with it:\n%s", names(p))
	}

	// Connected without the member, it still waits for that one, and gets it as soon as it is there again.
	for _, id := range []string{forge, moving, joined} {
		for need := range records[id].Uses {
			if strings.HasSuffix(need, "KubernetesCluster/west") {
				records[id].Uses[need] = ""
			}
		}
	}
	for _, now := range []Record{{}, {Done: true, Made: "again"}} {
		if records["KubernetesCluster/west"] = now; !slices.Contains(Connects(records, before)[forge], "KubernetesCluster/west") {
			t.Errorf("the member is %+v, and the workload counts as connected", now)
		}
	}

	// A new run needs every member, and so does one that has a member as its target, or names it itself.
	records, _ = built(t, before)
	p = plan(grouped(t, [3]string{"addons/joined.yaml", "names: [other]", "names: [west]"}))
	if u := unit(t, p, "AddonBinding/joined"+west); !slices.Contains(u.Must(), "KubernetesCluster/west") || u.Run.Spares("KubernetesCluster/west") || u.Run.Spares("KubernetesCluster/hub") {
		t.Errorf("a new run waits for %q", u.Must())
	}
	records, _ = built(t, before)
	lost()
	delete(records, moving)
	if u := unit(t, plan(before), moving); u.Action == Connect || !slices.Contains(u.Must(), "KubernetesCluster/west") {
		t.Errorf("%s: the first build waits for %q", u.Action, u.Must())
	}
}

// The last try of a workload did not end well, and then the group gets another primary. The content of that try is on the old
// one, so its removal comes first. For one that Git owns, a person has moved it.
//
// Proves: GROUPS-6, BUILD-15
func TestAFailedWorkloadWithAnotherPrimary(t *testing.T) {
	before, after := grouped(t), grouped(t, [3]string{"groups/pair.yaml", "primaryRef: hub", "primaryRef: west"})
	was, now := Find(before, moving), Find(after, moving)
	if !was.Repeats(was) || now.Repeats(now.Was(before, false)) || !now.Repeats(now.Was(before, true)) || now.Was(before, true) != now {
		t.Error("the content that is on the old primary would stay there")
	}
	if other := Find(grouped(t, [3]string{"addons/moving.yaml", "repositoryRef: shared", "repositoryRef: base"}), moving); now.Was(before, true) != now || other.Was(before, true) == other {
		t.Error("another difference than the primary counts also when Git owns it")
	}
}

const (
	placing = "AddonBinding/placing on KubernetesCluster/other"
	theirs  = "apiVersion: bootwright.io/v1alpha1\nkind: KubernetesCluster\nmetadata:\n  name: west\nspec:\n  managed: false\n  extension: demo\n" + // others run it
		"  version: \"1.0\"\n  kubeconfigRef: other-login\n"
)

// placed gives the same platform with an add-on on the third cluster that places the root of the group.
func placed(t *testing.T, edits ...[3]string) *input.Model {
	t.Helper()
	return grouped(t, append([][3]string{{"addons/placing.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: placing\nspec:\n  addon: mover\n" +
		"  targets:\n    kind: KubernetesCluster\n    names: [other]\n  inputs:\n    objects:\n      group: pair\n"}}, edits...)...)
}

// What places the root of a group waits for its workloads, and the engines of the members wait for it. A new workload connects it
// again. As long as the input or a record has it, the group is placed.
//
// Proves: GROUPS-13, BUILD-9, BUILD-21
func TestWhatPlacesAGroup(t *testing.T) {
	m := placed(t)
	p, err := Make(m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	compare(t, strings.Join(unit(t, p, placing).Needs, "\n"), forge+"\n"+moving+"\nKubernetesCluster/hub\nKubernetesCluster/other\nKubernetesCluster/west")
	for _, id := range []string{engine + hub, engine + west} {
		if u := unit(t, p, id); !slices.Contains(u.Awaits, placing) || slices.Contains(u.Needs, placing) {
			t.Errorf("%s waits for %q", id, u.Awaits)
		}
	}
	compare(t, Find(m, placing).Groups(m)["ClusterGroup/pair"], "hub of hub, west with forge, moving")
	compare(t, Find(m, moving).Groups(m)["ClusterGroup/pair"], "hub of hub, west")

	records, old := built(t, m)
	delete(records, moving)
	change(records, placing, func(r *Record) {
		delete(r.Uses, moving)
		r.Uses["ClusterGroup/pair"] = "hub of hub, west with forge"
	})
	if p, err = Make(m, records, old); err != nil {
		t.Fatal(err)
	}
	if u := unit(t, p, placing); u.Action != Connect || !slices.Equal(u.New, []string{"ClusterGroup/pair"}) {
		t.Errorf("after a new workload: %s because of %q", u.Action, u.New)
	}

	const group = "ClusterGroup/pair"
	if got := Placing(m, nil, group); got != placing {
		t.Errorf("the input says that %q places it", got)
	}
	change(records, placing, func(r *Record) { r.Done, r.Uses = false, nil }) // its first try failed
	if got := Placing(grouped(t), records, group); got != placing {
		t.Errorf("without the input, its record says that %q places it", got)
	}
	delete(records, placing)
	if got := Placing(grouped(t), records, group); got != "" {
		t.Errorf("without both, %q places it", got)
	}
}

// What places a group would bring back what is taken away under it, or lose its data. So a workload that Git owns, and the
// engine of a member, go only behind it. And it does not go with its cluster as long as a member stays, also one that others
// run: that one would lose everything some time later.
//
// Proves: GROUPS-10, GROUPS-14, DESTROY-82, DESTROY-83
func TestWhatDestroyTakesOfAPlacedGroup(t *testing.T) {
	const first, second, third = "KubernetesCluster/hub", "KubernetesCluster/west", "KubernetesCluster/other"
	apart := [3]string{"machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n"}
	records, old := built(t, placed(t, apart))
	roots, asked := func(string) []string { return []string{first} }, []string{}
	remove := func(ids ...string) ([]*Removal, error) {
		asked = nil
		return Remove(records, ids, old, func(id string) ([]string, error) { asked = append(asked, id); return roots(id), nil })
	}
	all := func() []string { return slices.Sorted(maps.Keys(records)) }
	refused := func(of []string, ids ...string) {
		t.Helper()
		_, err := remove(ids...)
		var about []string
		for _, e := range fail.All(err) {
			if about = append(about, e.Object); e.Code != "groups.placed" || !strings.Contains(e.Message, placing+" places the root of ClusterGroup/pair, this root comes back") || !strings.Contains(e.Next, "AddonBinding/placing@other") {
				t.Errorf("%v: %v, and then: %s", ids, e, e.Next)
			}
		}
		if !slices.Equal(about, of) {
			t.Errorf("%v is refused because of %q", ids, about)
		}
	}
	// goes checks what the run that places the group goes with, and which of the units are behind it.
	goes := func(unit, with string, behind []string, ids ...string) {
		t.Helper()
		gone, err := remove(ids...)
		if err != nil {
			t.Fatalf("%v: %v", ids, err)
		}
		at := func(id string) int { return slices.IndexFunc(gone, func(g *Removal) bool { return g.ID == id }) }
		if at(unit) < 0 || strings.Join(gone[at(unit)].With, " ") != with {
			t.Errorf("%v: %s does not go with `%s`: %+v", ids, unit, with, gone)
		}
		for _, id := range behind {
			if !slices.Contains(gone[at(id)].Behind, unit) || at(id) < at(unit) {
				t.Errorf("%v: %s only waits for %q", ids, id, gone[at(id)].Behind)
			}
		}
	}
	refused([]string{moving, engine + hub}, moving, engine+hub)
	refused([]string{engine + west}, engine+west)
	refused([]string{forge, moving, engine + hub, engine + west}, first, second)
	goes(placing, "", nil, placing)
	goes(placing, "", []string{moving, engine + hub}, moving, engine+hub, placing)
	goes(placing, "", []string{moving, forge, engine + hub, engine + west, first, second}, first, second, placing)
	change(records, moving, func(r *Record) { r.HandedOver = false })
	if _, err := remove(moving); err != nil {
		t.Errorf("nothing brings back a workload that Git does not own: %v", err)
	}

	// The run is on a cluster of Bootwright, beside a group of one member.
	on := "AddonBinding/placing" + hub
	records, old = built(t, placed(t, apart, [3]string{"groups/pair.yaml", "[hub, west]\n  primaryRef: hub", "[west]\n  primaryRef: west"}, [3]string{"addons/placing.yaml", "names: [other]", "names: [hub]"}))
	goes(on, "", []string{first}, first)
	goes(on, first+" "+second, nil, first, second)
	delete(records, second) // it is lost and forgotten
	goes(on, first, nil, first)
	delete(records, first) // `destroy` was cut after the hub was gone
	records[second] = Record{Done: true, Commit: "first", Made: second}
	goes(on, second, nil, all()...)

	// Others run the member. So only its record goes, and it keeps what was placed there.
	records, old = built(t, placed(t, apart, [3]string{"groups/pair.yaml", "[hub, west]\n  primaryRef: hub", "[west]\n  primaryRef: west"}, [3]string{"addons/placing.yaml", "names: [other]", "names: [hub]"},
		[3]string{"clusters/west.yaml", "", theirs}, [3]string{"machines/west-01.yaml"}, [3]string{"machines/west-02.yaml"}))
	records[second] = Record{Done: true, Commit: "first", Made: second}
	roots = func(string) []string { return []string{second} }
	goes(on, "", []string{moving, forge, engine + west, first}, all()...)
	delete(records, second)
	roots = func(string) []string { return nil }
	goes(on, first, nil, all()...)

	// Two hubs are a group too. What places the other group is a workload of theirs, and is taken away on the active one.
	two := "AddonBinding/placing on ClusterGroup/hubs"
	records, old = built(t, placed(t, apart, [3]string{"groups/pair.yaml", "[hub, west]\n  primaryRef: hub", "[other]\n  primaryRef: other"},
		[3]string{"groups/hubs.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: hubs\nspec:\n  clusterRefs: [hub, west]\n  primaryRef: hub\n"},
		[3]string{"addons/placing.yaml", "kind: KubernetesCluster\n    names: [other]\n", "kind: ClusterGroup\n    names: [hubs]\n  gitOps:\n    repositoryRef: shared\n"},
		[3]string{"addons/engine.yaml", "      - west\n", "      - west\n      - other\n"}, [3]string{"addons/storage.yaml", "      - west\n", "      - west\n      - other\n"}, [3]string{"addons/elsewhere.yaml"}))
	active := first
	roots = func(id string) []string {
		if id == two {
			return []string{active}
		}
		return []string{third}
	}
	goes(two, "", []string{moving, forge, engine + " on " + third, first, second}, all()...)
	goes(engine+hub, "", []string{two}, all()...)
	active = second
	if _, err := remove(all()...); fail.Code(err) != "groups.primary" || fail.All(err)[0].Object != two {
		t.Errorf("the other hub is the active one now: %v", err)
	}
	delete(records, third)
	roots = func(string) []string { return nil }
	if goes(two, first+" "+second, nil, all()...); slices.Contains(asked, two) {
		t.Error("it looks for the root of the hubs, although everything goes with them")
	}
}

// Where the root of a group is decides what goes with a cluster, and what must be gone before a workload.
//
// Proves: GROUPS-10, DESTROY-81, DESTROY-82, DESTROY-83, DESTROY-84, DESTROY-86, DESTROY-90
func TestWhatDestroyTakesOfAGroup(t *testing.T) {
	const first, second = "KubernetesCluster/hub", "KubernetesCluster/west"
	m := grouped(t, [3]string{"machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n"})
	records, old := built(t, m)
	all := slices.Sorted(maps.Keys(records))
	asked := 0
	remove := func(on []string, ids ...string) ([]*Removal, error) {
		asked = 0
		return Remove(records, ids, old, func(string) ([]string, error) { asked++; return on, nil })
	}
	refused := func(want string, on []string, ids ...string) {
		t.Helper()
		if _, err := remove(on, ids...); fail.Code(err) != want || fail.All(err)[0].Next == "" {
			t.Errorf("%v with the root on %v: %v", ids, on, err)
		}
	}
	// goes checks one unit: what it goes with, and which ones are gone before it.
	goes := func(on []string, ids []string, unit, with string, before ...string) {
		t.Helper()
		gone, err := remove(on, ids...)
		at := func(id string) int { return slices.IndexFunc(gone, func(g *Removal) bool { return g.ID == id }) }
		if err != nil || at(unit) < 0 {
			t.Fatalf("%v with the root on %v: %v", ids, on, err)
		}
		if got := strings.Join(gone[at(unit)].With, " "); got != with {
			t.Errorf("%s goes with `%s`", unit, got)
		}
		for _, id := range before {
			if at(id) < 0 || at(id) > at(unit) || gone[at(id)].With != nil {
				t.Errorf("%s is not removed before %s", id, unit)
			}
		}
	}
	// The root is on the primary, so the workload goes with this cluster. The other member has Secrets of it, which need a call.
	goes([]string{first}, []string{"Machine/hub-01"}, moving, "", engine+hub)
	goes([]string{first}, []string{"Machine/hub-01"}, first, "", moving)
	refused("destroy.member", []string{first}, second)
	if _, err := remove([]string{first}, second); !strings.Contains(fmt.Sprint(err), "it is a member of ClusterGroup/pair, and "+moving+" stays") || !strings.Contains(fail.All(err)[0].Next, "`primaryRef`") {
		t.Errorf("nobody says how the cluster leaves the group: %v", err)
	}
	// The other member was lost and is built anew. As long as that is not finished, it has nothing of the workload.
	saved := records[second]
	change(records, second, func(r *Record) { r.Done = false })
	refused("destroy.member", []string{first}, second)
	change(records, second, func(r *Record) { r.Made = "anew" })
	goes([]string{first}, []string{second, "Machine/west-01"}, second, "")
	change(records, second, func(r *Record) { r.Done = true }) // the next `apply` connects it, or did it and was cut
	refused("destroy.member", []string{first}, second)
	records[second] = saved
	refused("destroy.in-git", []string{first}, moving)
	goes([]string{first}, []string{moving, engine + hub}, moving, "", engine+hub)
	// It is on another member than the record says.
	refused("destroy.member", []string{second}, first)
	refused("groups.primary", []string{second}, second)
	refused("groups.primary", []string{second}, moving, engine+hub, engine+west)
	refused("destroy.member", []string{first, second}, first)
	refused("groups.primary", []string{first, second}, moving, engine+hub, engine+west)
	// Nobody has it. So nothing brings the content back, which is still on the primary.
	goes(nil, []string{moving}, moving, "")
	goes(nil, []string{first}, moving, "")
	refused("destroy.member", nil, second)
	// Everything goes, and nobody is asked.
	goes([]string{second}, all, moving, first+" "+second)
	if asked > 0 {
		t.Error("it looks for the root although everything goes")
	}
	change(records, moving, func(r *Record) { r.On = []string{first, "KubernetesCluster/other"} }) // one that has left the group, and that others run
	goes([]string{first}, all, moving, "")
	if _, err := Remove(records, []string{first}, old, func(string) ([]string, error) { return nil, fail.New("safety.unknown", "silent") }); fail.Code(err) != "safety.unknown" {
		t.Errorf("a member is silent: %v", err)
	}

	names := func(gone []*Removal, _ []string) (all []string) {
		for _, g := range gone {
			all = append(all, g.ID)
		}
		return all
	}
	if slices.Contains(names(Forget(records, []string{first}, old)), moving) || !slices.Contains(names(Forget(records, []string{first, second}, old)), moving) {
		t.Error("`forget` takes a workload only with all members")
	}
	change(records, moving, func(r *Record) { r.On, r.HandedOver = nil, false })
	change(records, forge, func(r *Record) { r.HandedOver = false })
	refused("destroy.member", nil, second) // it has Secrets there
	goes(nil, []string{first}, moving, "")
	if asked > 0 {
		t.Error("it looks for the root of what Git does not own")
	}

	// The primary is forgotten. When the other member goes too, nothing is left of the workload.
	records, old = built(t, m)
	for _, g := range names(Forget(records, []string{"Machine/hub-01"}, old)) {
		delete(records, g)
	}
	if _, known := records[moving]; !known {
		t.Fatal("the record of the workload is gone")
	}
	goes(nil, []string{second}, moving, second)
	refused("groups.primary", []string{second}, moving, engine+west)

	// Others run one member. So the workload is taken away there, and its root must be gone before.
	records, old = built(t, grouped(t, [3]string{"clusters/west.yaml", "", theirs}, [3]string{"machines/west-01.yaml"}, [3]string{"machines/west-02.yaml"}))
	records[second] = Record{Done: true, Commit: "first", Made: second}
	all = slices.Sorted(maps.Keys(records))
	goes([]string{first}, all, moving, "", engine+hub)
	refused("groups.primary", []string{second}, all...)
}

// The engine of a workload is lost, or its Git server. Git owns it on, but it goes through the hand-over once more. So its
// repository and its engine run again, and an engine that failed there can still be corrected.
//
// Proves: GROUPS-10, ENGINE-72, GIT-95, BUILD-6
func TestAWorkloadIsHandedOverOnceMore(t *testing.T) {
	m := grouped(t)
	records, old := built(t, m)
	change(records, moving, func(r *Record) { r.Offered = true })
	p, err := Make(m, records, old)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]Action{engine + hub: Extend, "GitRepository/shared": Extend, engine + west: Extend, "GitRepository/base": Skip, moving: Skip} {
		if u := unit(t, p, id); u.Action != want {
			t.Errorf("%s: the plan has `%s`", id, u.Action)
		}
	}
	if !usedByGit(records)[engine+hub] { // it has the other workload
		t.Error("an engine with a workload can change")
	}
	change(records, forge, func(r *Record) { r.Offered = true })
	for id := range records {
		if strings.HasSuffix(id, hub) {
			change(records, id, func(r *Record) { r.HandedOver = false })
		}
	}
	if usedByGit(records)[engine+hub] {
		t.Error("nobody can correct the engine that failed")
	}
}
