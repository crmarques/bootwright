package build

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/kube"
)

var space = kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "member"} // that Git has of the workload

// uproot takes the root of the group and its application away from the engine of some clusters. The content stays there.
func (w *world) uproot(clusters ...string) {
	w.Helper()
	for _, cluster := range clusters {
		apps := asMap(w.Thing("engine/" + cluster)["applications"])
		delete(apps, app)
		w.Change("engine/"+cluster, in{"groups": nil, "applications": apps})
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
	w.Change("engine/hub", in{"owner": owner})
	w.build()
	w.inGit("west", "hub")
	w.moved(before, "west")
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
