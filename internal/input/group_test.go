package input

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
)

// group declares a ClusterGroup. Its members stand with commas between them.
func group(name, members, primary string) []string {
	text := "apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: " + name + "\nspec:\n  clusterRefs: [" + members + "]\n"
	if primary != "" {
		text += "  primaryRef: " + primary + "\n"
	}
	return []string{"groups/" + name, "", text}
}

// binding declares an AddonBinding for one target, with more of its `spec`.
func binding(name, addon, kind, targets, more string) []string {
	return []string{"addons/" + name, "", "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: " + name + "\nspec:\n  addon: " + addon +
		"\n  targets:\n    kind: " + kind + "\n    names: [" + targets + "]\n" + more}
}

const (
	inGit  = "  gitOps:\n    repositoryRef: base\n"
	toHub  = "  inputs:\n    objects:\n      hub: pair\n"
	source = "  inputs:\n    from:\n      upstream:\n        bindingRef: back\n        outputRef: address\n"
)

// pair makes a group of the two built clusters, with the Git server as its workload.
func pair(more ...[]string) []string {
	all := slices.Concat(group("pair", "hub, west", "west"),
		[]string{"addons/forge", "kind: KubernetesCluster\n\n    names:\n      - hub\n", "kind: ClusterGroup\n\n    names:\n      - pair\n\n" + inGit})
	return slices.Concat(all, slices.Concat(more...))
}

// Proves: GROUPS-1, GROUPS-2, GROUPS-3, GROUPS-4, GROUPS-5, BINDINGS-3, BINDINGS-5, BINDINGS-9, BINDINGS-12, BINDINGS-14, BINDINGS-15, BINDINGS-37
// Proves: GIT-4, GIT-37, ENGINE-6, NETWORKS-47
func TestWrongGroups(t *testing.T) {
	const invalid = "groups.invalid AddonBinding/"
	second := []string{"new", "", "apiVersion: bootwright.io/v1alpha1\nkind: GitOpsEngine\nmetadata:\n  name: second\nspec:\n  extension: demo-engine\n"}
	engine := func(more string) []string { return []string{second[0], "", second[2] + more} }
	pool := lan("pool", "pair", "ranges: [192.0.2.240/30]")
	pool[2] = strings.Replace(pool[2], "kind: KubernetesCluster", "kind: ClusterGroup", 1) + inGit
	check(t, []wrong{
		{"GROUPS-1 name of a cluster", group("store", "hub", ""),
			[]string{"groups.invalid ClusterGroup/store metadata.name: `StorageCluster/store` has the same name"}},
		{"GROUPS-1 foreign primary", group("pair", "hub, west", "other"),
			[]string{"groups.invalid ClusterGroup/pair spec.primaryRef: `KubernetesCluster/other` is no member of this group"}},
		{"GROUPS-1 two groups", slices.Concat(group("first", "hub", ""), group("second", "west, hub", "")),
			[]string{"groups.invalid ClusterGroup/second spec.clusterRefs[1]: `KubernetesCluster/hub` is already a member of `ClusterGroup/first`"}},

		{"GROUPS-3 no primary", pair([]string{"groups/pair", "  primaryRef: west\n", ""}),
			[]string{"groups.invalid ClusterGroup/pair spec.primaryRef: `AddonBinding/forge` has this group as its target"}},
		{"GROUPS-3 no gitOps", pair([]string{"addons/forge", inGit, ""}),
			[]string{invalid + "forge spec.gitOps: the content for a group must go to Git"}},
		{"GROUPS-3 nothing for Git", slices.Concat(group("alone", "west", "west"),
			binding("cert", "place", "ClusterGroup", "alone", "  inputs:\n    secrets:\n      certificate: media-tls\n")),
			[]string{invalid + "cert spec.targets: nothing of the add-on `place` goes to Git"}},
		{"GROUPS-3 fact", pair(binding("messages", "broker", "ClusterGroup", "pair", inGit), binding("agent", "member", "ClusterGroup", "pair", inGit+toHub)),
			[]string{invalid + "agent spec.targets: the step `agent` of the add-on `member` takes a fact of its cluster"}},
		{"member without an engine", pair([]string{"addons/engine", "      - west\n", ""}),
			[]string{invalid + "forge spec.targets: `KubernetesCluster/west` gets no `GitOpsEngine`",
				"bindings.invalid AddonBinding/ingress spec.gitOps: `KubernetesCluster/west` gets no", "bindings.invalid AddonBinding/storage spec.gitOps: `KubernetesCluster/west` gets no"}},
		{"GROUPS-3 two repositories of engines", pair([]string{"addons/engine", "      - west\n", ""}, binding("engine-west", "engine", "KubernetesCluster", "west", ""),
			engine("  addonBindingRef: engine-west\n  repositoryRef: engines-west\n"),
			[]string{"git/engines-west", "", "apiVersion: bootwright.io/v1alpha1\nkind: GitRepository\nmetadata:\n  name: engines-west\nspec:\n  serverRef: forge\n  project: x/y\n"}),
			[]string{invalid + "forge spec.targets: the engines of the members have different repositories: `engines`, `engines-west`"}},

		{"member of another extension", pair(binding("cert", "place", "ClusterGroup", "pair", "  inputs:\n    secrets:\n      certificate: media-tls\n")),
			[]string{"bindings.invalid AddonBinding/cert spec.targets: the add-on `place` is for the extension `demo-kube-plus`, and `KubernetesCluster/hub` does not have it"}},
		{"add-on on the group and on a member", pair(binding("more", "forge", "KubernetesCluster", "hub", "")),
			[]string{"bindings.invalid AddonBinding/more spec.targets: `KubernetesCluster/hub` already gets the add-on `forge` from `AddonBinding/forge on ClusterGroup/pair`"}},
		{"add-on on a member and on the group", pair(binding("early", "forge", "KubernetesCluster", "west", "")),
			[]string{"bindings.invalid AddonBinding/forge spec.targets: `KubernetesCluster/west` already gets the add-on `forge` from `AddonBinding/early on KubernetesCluster/west`"}},
		{"group of another extension in an input", pair(binding("messages", "broker", "ClusterGroup", "pair", inGit), binding("agent", "member", "KubernetesCluster", "hub", toHub+"      twins: pair\n")),
			[]string{"bindings.invalid AddonBinding/agent spec.inputs.objects.twins: the add-on needs a `ClusterGroup` of the extension `demo-kube-plus`, and `hub` does not have it"}},
		{"override for a member", pair([]string{"addons/forge", "  gitOps:", "  overrides:\n    - targets:\n        names: [hub]\n      inputs: {}\n  gitOps:"}),
			[]string{"bindings.invalid AddonBinding/forge spec.overrides[0].targets.names[0]: this binding does not select `ClusterGroup/hub`"}},
		{"from a binding that lacks a member", pair(binding("back", "broker", "KubernetesCluster", "west", ""), binding("front", "broker", "ClusterGroup", "pair", inGit+source)),
			[]string{"bindings.invalid AddonBinding/front spec.inputs.from.upstream.bindingRef: `AddonBinding/back` does not select `ClusterGroup/pair` or each of its members"}},
		{"dependsOn a binding that lacks a member", pair([]string{"addons/forge", "  gitOps:", "  dependsOn:\n    - content\n  gitOps:"}),
			[]string{"bindings.invalid AddonBinding/forge spec.dependsOn[0]: `AddonBinding/content` does not select `ClusterGroup/pair` or each of its members"}},
		{"dependsOn a workload", pair([]string{"addons/content", "  gitOps:", "  dependsOn:\n    - forge\n  gitOps:"}),
			[]string{"bindings.invalid AddonBinding/content spec.dependsOn[0]: `AddonBinding/forge` does not select `KubernetesCluster/hub`"}},

		{"capability that a member lacks", slices.Concat(group("pair", "hub, other", "hub"), binding("messages", "broker", "ClusterGroup", "pair", inGit)),
			[]string{"bindings.not-delivered AddonBinding/messages spec.targets: no add-on delivers `volumes` on `KubernetesCluster/other`",
				invalid + "messages spec.targets: `KubernetesCluster/other` gets no `GitOpsEngine`"}},
		{"capability that a member of an input lacks", pair(binding("messages", "broker", "KubernetesCluster", "hub", ""), binding("agent", "member", "KubernetesCluster", "hub, west", toHub)),
			[]string{"bindings.not-delivered AddonBinding/agent spec.inputs.objects.hub: no add-on delivers `broker` on `KubernetesCluster/west`"}},
		{"capability that no member of an input has", pair(binding("agent", "member", "KubernetesCluster", "hub, west", toHub)),
			[]string{"bindings.not-delivered AddonBinding/agent spec.inputs.objects.hub: no add-on delivers `broker` on `KubernetesCluster/west` and `KubernetesCluster/hub`"}},
		{"capability that a cluster of an input lacks", pair(binding("messages", "broker", "ClusterGroup", "pair", inGit), binding("agent", "member", "KubernetesCluster", "hub", toHub+"      near: other\n")),
			[]string{"bindings.not-delivered AddonBinding/agent spec.inputs.objects.near: no add-on delivers `volumes` on `KubernetesCluster/other`"}},

		{"GIT-37 group and member", pair([]string{"addons/content", "name: content", "name: forge-server"}),
			[]string{"git.invalid AddonBinding/forge-server metadata.name: the application `forge-server` on `KubernetesCluster/hub` also comes from `AddonBinding/forge`"}},
		{"engine with a group", pair(engine("  addonBindingRef: forge\n  repositoryRef: engines\n")),
			[]string{"engine.invalid GitOpsEngine/second spec.addonBindingRef: the add-on of `AddonBinding/forge` does not deliver `gitOpsEngine`",
				"engine.invalid GitOpsEngine/second spec.addonBindingRef: `KubernetesCluster/west` already gets the engine `engine`",
				"engine.invalid GitOpsEngine/second spec.addonBindingRef: `KubernetesCluster/hub` already gets the engine `engine`"}},
		{"NETWORKS-47 group and member", pair(lan("lan", "hub", "ranges: [192.0.2.243/32]"), pool),
			[]string{"networks.invalid AddonBinding/pool spec.inputs.values.pools[0].ranges[0]: the range overlaps `192.0.2.243/32` of `AddonBinding/lan on KubernetesCluster/hub`"}},
	})

	own := fstest.MapFS{"addons/mine/README.md": {Data: []byte("# mine\n")}, "addons/mine/programs/a.py": {}, "addons/mine/addon.yaml": {Data: []byte(
		"apiVersion: bootwright.io/v1alpha1\nkind: Addon\nmetadata:\n  name: mine\nspec:\n  description: For a machine.\n  target:\n    kind: Machine\n" +
			"  flow:\n    - name: a\n      program:\n        path: a.py\n")}}
	_, err := Load(platform(t, pair(binding("mine", "mine", "ClusterGroup", "pair", ""))...), build(t, own))
	if found := fail.All(err); len(found) != 1 || !strings.Contains(found[0].Error(), "the add-on `mine` is for a `Machine` (bindings.invalid)") {
		t.Errorf("an add-on for a machine on a group: %v", err)
	}
}

// moves is the run of an add-on that places the root of a group. Its target can be `other` too.
func moves(target, group, more string) []string {
	return slices.Concat([]string{"addons/engine", "      - west\n", "      - west\n      - other\n"},
		binding("moves", "mover", "KubernetesCluster", target, more+"  inputs:\n    objects:\n      group: "+group+"\n"))
}

// Proves: GROUPS-13, ADDONS-47
func TestAPlacedGroup(t *testing.T) {
	const invalid = "groups.invalid AddonBinding/moves spec.inputs.objects.group: "
	namespaces := []string{"git/limited", "", "apiVersion: bootwright.io/v1alpha1\nkind: GitRepository\nmetadata:\n  name: limited\nspec:\n  serverRef: forge\n  project: x/y\n" +
		"  access:\n    namespaces: [demo]\n    kinds:\n      - group: core\n        kind: ConfigMap\n"}
	check(t, []wrong{
		{"GROUPS-13 no workload", slices.Concat(group("pair", "hub, west", "west"), moves("other", "pair", inGit)),
			[]string{invalid + "no add-on has `ClusterGroup/pair` as its target, so there is nothing to place"}},
		{"on a member", pair(moves("hub", "pair", inGit)),
			[]string{invalid + "`KubernetesCluster/hub` is a member of this group, and what places it must stand beside it"}},
		{"on the group", pair(moves("pair", "pair", inGit), []string{"addons/moves", "kind: KubernetesCluster\n", "kind: ClusterGroup\n"}),
			[]string{invalid + "`KubernetesCluster/west` is a member of this group, and what places it must stand beside it"}},
		{"placed twice", slices.Concat(group("alone", "west", "west"), binding("messages", "broker", "ClusterGroup", "alone", inGit), moves("hub, other", "alone", inGit)),
			[]string{invalid + "`AddonBinding/moves on KubernetesCluster/hub` places this group too"}},
		{"a repository with limits", pair(moves("other", "pair", strings.Replace(inGit, "base", "limited", 1)), namespaces),
			[]string{"groups.invalid AddonBinding/moves spec.gitOps.repositoryRef: this content can start applications, so the repository needs `access.admin: true`"}},
	})

	m := load(t, build(t, nil), pair(moves("other", "pair", inGit))...)
	run, workload := m.Run(object(t, m, "AddonBinding/moves"), object(t, m, "KubernetesCluster/other")), m.Run(object(t, m, "AddonBinding/forge"), object(t, m, "ClusterGroup/pair"))
	if run.Places() != object(t, m, "ClusterGroup/pair") || workload.Places() != nil {
		t.Errorf("it places %v, and the workload %v", run.Places(), workload.Places())
	}
	want := map[string]any{"name": "pair", "repository": "https://git.example.test/platform/engines.git", "branch": "main", "path": "clusters/pair"}
	if got := m.RootOf(run.Places()); !reflect.DeepEqual(got, want) {
		t.Errorf("the root reads %v", got)
	}
}

// Proves: GROUPS-4, GROUPS-5, GROUPS-6, BINDINGS-1, BINDINGS-5, BINDINGS-11, BINDINGS-36, GIT-4
func TestGroups(t *testing.T) {
	all := pair(binding("back", "broker", "KubernetesCluster", "hub, west", ""), binding("front", "broker", "ClusterGroup", "pair", inGit+source),
		binding("agent", "member", "KubernetesCluster", "other", toHub), binding("last", "broker", "ClusterGroup", "pair", inGit+strings.Replace(source, "back", "front", 1)))
	m := load(t, build(t, nil), all...)
	pair, west, hub, other := object(t, m, "ClusterGroup/pair"), object(t, m, "KubernetesCluster/west"), object(t, m, "KubernetesCluster/hub"), object(t, m, "KubernetesCluster/other")
	if !reflect.DeepEqual(pair.StandsFor(), []*Object{west, hub}) || !reflect.DeepEqual(hub.StandsFor(), []*Object{hub}) {
		t.Error("the primary does not come first, or a member is missing")
	}
	back, front, last := object(t, m, "AddonBinding/back"), object(t, m, "AddonBinding/front"), object(t, m, "AddonBinding/last")
	run := m.Run(front, pair)
	if run == nil || !reflect.DeepEqual(m.Targets(front), []*Object{pair}) || Short(run.ID()) != "AddonBinding/front@pair" || !run.On(west) || !run.On(hub) || run.On(other) {
		t.Fatalf("not one run for the group: %v", m.Targets(front))
	}
	if from := run.Inputs["upstream"].From; from != m.Run(back, west) || !reflect.DeepEqual(m.RunsFor(back, pair), []*Run{m.Run(back, west), m.Run(back, hub)}) {
		t.Errorf("it takes from %v", from)
	}
	if from := m.Run(last, pair).Inputs["upstream"].From; from != run || !reflect.DeepEqual(m.RunsFor(front, pair), []*Run{run}) || m.RunsFor(front, west) != nil {
		t.Errorf("it takes from %v", from)
	}

	// What a group holds locks nobody but its workloads, and these only until Git owns them.
	all[2] = group("pair", "hub", "hub")[2]
	after := load(t, build(t, nil), slices.Concat(all, []string{"addons/back", "[hub, west]", "[hub]"})...)
	agent, now := m.Run(object(t, m, "AddonBinding/agent"), other), after.Run(object(t, after, "AddonBinding/agent"), object(t, after, "KubernetesCluster/other"))
	if form := agent.Input(); len(form) != 1 || definition.Digest(form) != definition.Digest(now.Input()) {
		t.Errorf("another group is another input of a run that names it: %v", form)
	}
	changes := Changes(run.Input(), after.Run(object(t, after, "AddonBinding/front"), object(t, after, "ClusterGroup/pair")).Input())
	want := []Change{{"ClusterGroup/pair", definition.Difference{Path: "spec.primaryRef", Old: "west", New: "hub"}}}
	if !reflect.DeepEqual(changes, want) || len(WithoutPrimary(changes)) != 0 {
		t.Errorf("got %+v", changes)
	}
}
