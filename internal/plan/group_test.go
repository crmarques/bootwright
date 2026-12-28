package plan

import (
	"slices"
	"strings"
	"testing"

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
