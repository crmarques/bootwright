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
