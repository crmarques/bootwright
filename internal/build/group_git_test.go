package build

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store"
)

const engineOnHub = "GitOpsEngine/engine on " + hub

var (
	ofWest = strings.Replace(pair, "primaryRef: hub", "primaryRef: west", 1)
	alone  = strings.Replace(pair, "    - west\n", "", 1)
)

// handedOver says whether Git owns a run.
func (w *world) handedOver(unit string) bool {
	w.Helper()
	return !w.record(unit).HandedOver.IsZero()
}

// Each point of the hand-over at which a call fails or the command dies, and then the next `apply`.
//
// Proves: GROUPS-9, BUILD-11, HANDOVER-8, HANDOVER-9
func TestAWorkloadIsHandedOverFromEveryPoint(t *testing.T) {
	t.Parallel()
	whole, w := newWorld(t), newWorld(t)
	whole.grouped(pair, nil)
	whole.build()
	w.grouped(pair, nil)
	w.build("GitServer/forge", moving, joined)
	w.disturb(append(hurt("GitRepository/base", "GitRepository/engines", engineOnHub, engineOnWest), rule{Unit: moving, Do: "kill"})...)
	w.walk(func(int) {}, "apply")
	points := strings.Join(w.lines("disturbed"), "\n")
	for _, point := range []string{"fail " + engineOnHub + " create", "kill " + engineOnHub + " create", "kill after write: " + engineOnHub + ": working, uses what stands now true, outputs [differences]", "kill " + engineOnHub + " activate",
		"kill after write: GitRepository/engines", "secrets [moving@pair/join/token], handed over true"} {
		if !strings.Contains(points, point) {
			t.Errorf("nothing happened at `%s`:\n%s", point, points)
		}
	}
	w.disturb()
	w.inGit("hub", "west")
	w.same(unordered(w.state()), unordered(whole.state()))
}

// One member gives no answer at the hand-over. The engine of the other one goes on with what is its own: that of the primary
// also with the workload. Later the group stops while its primary is silent, because its root can be elsewhere.
//
// Proves: GROUPS-9, GROUPS-11, BUILD-9, GIT-95
func TestAMemberIsSilentAtTheHandOver(t *testing.T) {
	t.Parallel()
	for silent, other := range map[string]string{"hub": "west", "west": "hub"} {
		t.Run(silent, func(t *testing.T) {
			t.Parallel()
			const later, content = "input-files/addons/content.yaml", "AddonBinding/content on " + hub
			w := newWorld(t)
			w.grouped(pair, map[string]string{later: ""})
			w.build(moving, joined, "AddonBinding/engine-install on "+hub, "AddonBinding/engine-install on "+west, storageOnWest, consumerOnWest, forgeOnHub, "GitRepository/base", "GitRepository/engines", "GitRepository/shared")
			back := w.silent(silent)
			engine := func(cluster string) string { return "GitOpsEngine/engine on KubernetesCluster/" + cluster }
			r := w.run(t.Context(), "apply")
			if r.code(engine(other)) != "" || r.code(engine(silent)) != "safety.unknown" || w.record(engine(other)).State != store.Done {
				t.Errorf("the engine of %s: %s", other, r.failures())
			}
			if w.handedOver(moving) != (silent == "west") || w.handedOver(storageOnWest) == (silent == "west") {
				t.Errorf("handed over is %+v", w.record(moving))
			}
			if left := func(n *fail.Error) bool {
				return strings.Contains(n.Message, "The content of "+moving+" does not go to Git now")
			}; slices.ContainsFunc(r.Notes, left) != (silent == "hub") {
				t.Errorf("only the primary has the content: %v", r.notes())
			}
			back()
			w.build()
			w.inGit("hub", "west")

			// Something new for the hub, or for the other member.
			w.grouped(pair, map[string]string{later: `apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: content

spec:
  addon: content

  targets:
    kind: KubernetesCluster

    names:
      - hub
      - west

  gitOps:
    repositoryRef: base
    path: operator
`})
			back = w.silent(silent)
			r = w.run(t.Context(), "apply")
			if silent == "west" && (r.code(engineOnHub) != "" || !w.handedOver(content) || !strings.Contains(fmt.Sprint(r.Notes), "whether it has the root of ClusterGroup/pair")) {
				t.Errorf("the hub waits for the other member, or nobody names that one: %s %v", r.failures(), r.notes())
			}
			if silent == "hub" && (r.code(engineOnWest) != "safety.unknown" || w.record("AddonBinding/content on "+west).State != store.Done) {
				t.Errorf("nobody knows where the root is: %s", r.failures())
			}
			back()
			if silent == "hub" { // the cluster answers, and its engine does not
				w.disturb(rule{Unit: engineOnHub, Operation: "read", Answer: "unknown"})
				w.failed("safety.unknown", engineOnWest)
				w.disturb()
			}
			w.build()
			w.inGit("hub", "west")
		})
	}
}

// After the hand-over a member is lost, and people have changed the content of the workload. It is not connected while the
// input does not have their change. Then the member gets the Secrets and the logins, and Git keeps all that it has.
//
// Proves: GROUPS-9, BUILD-21, BUILD-22, GIT-89, HANDOVER-9
func TestAMemberIsLostAfterTheHandOver(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build()
	since, extra := w.record(moving).HandedOver, "member-moving/clusters/pair/agent/extra.yaml"
	w.people("platform/base", map[string]string{extra: "a: 1\n"})
	w.lose("west")
	if r := w.run(t.Context(), "apply"); r.code(moving) != "git.behind" && r.Code != "git.behind" {
		t.Errorf("the content is older than Git: %s %s", r.Error, r.failures())
	}
	w.capture("base", "platform/base")
	w.grouped(pair, nil)
	engines := w.branch(w.path("git/platform/engines.git"))
	w.build()
	w.inGit("hub", "west")
	w.joins(moving, "hub", "[hub west]", "hub", "west")
	if now := w.record(moving).HandedOver; !now.Equal(since) || w.branch(w.path("git/platform/base.git"))[extra] != `a: 1\n` {
		t.Errorf("Git owns it since %s, and now since %s", since, now)
	}
	if now := w.branch(w.path("git/platform/engines.git")); !maps.Equal(now, engines) {
		t.Errorf("the engines had %q and have %q", slices.Sorted(maps.Keys(engines)), slices.Sorted(maps.Keys(now)))
	}
	if left := w.connects(); left != nil {
		t.Errorf("these still wait: %q", left)
	}
}

// The other member has the Git server, and is lost. The new server gets the folders of the workload as the copy has them,
// also what only people have changed there. Without a copy, the engine gives the files of the group again.
//
// Proves: GROUPS-8, COPIES-8, COPIES-9, COPIES-10, ENGINE-69, GIT-90
func TestTheGitServerOfAGroupIsLost(t *testing.T) {
	t.Parallel()
	for name, copies := range map[string]bool{"with the copies": true, "without a copy": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(ofWest, nil)
			w.build()
			w.inGit("west", "hub")
			base, engines, since := w.path("git/platform/base.git"), w.path("git/platform/engines.git"), w.record(moving).HandedOver
			content, files := w.branch(base), w.branch(engines)
			if copies {
				w.people("platform/base", map[string]string{"member-moving/clusters/pair/agent/extra.yaml": "a: 1\n"})
				w.fetched(nil)
				w.copied("base")
				w.grouped(ofWest, nil)
				content["member-moving/clusters/pair/agent/extra.yaml"] = `a: 1\n`
			} else {
				w.uncopied()
			}
			w.lose("hub")
			w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
			w.build()
			w.inGit("west", "hub")
			if now := w.branch(base); !maps.Equal(now, content) {
				t.Errorf("the content was %q and is %q", slices.Sorted(maps.Keys(content)), slices.Sorted(maps.Keys(now)))
			}
			if now := w.branch(engines); !maps.Equal(now, files) {
				t.Errorf("the engines had %q and have %q", slices.Sorted(maps.Keys(files)), slices.Sorted(maps.Keys(now)))
			}
			if now := w.record(moving).HandedOver; !now.Equal(since) {
				t.Errorf("Git owned it since %s, and now since %s", since, now)
			}
			w.joins(moving, "west", "[hub west]", "hub", "west")
		})
	}
}

// Everything goes, and the Git server goes with the first or the last member. What goes with the other member too was copied
// before that, so nothing more gets lost, and `destroy` does not stop between the members.
//
// Proves: GIT-97, GROUPS-10, SAFETY-88
func TestTheGitServerGoesWithOneMember(t *testing.T) {
	t.Parallel()
	for on, group := range map[string]string{"hub": pair, "west": ofWest} {
		t.Run("on "+on, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(group, nil, edit{"input-files/addons/forge.yaml", "kind: KubernetesCluster\n\n    names:\n      - hub", "kind: ClusterGroup\n\n    names:\n      - pair"})
			w.build()
			w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
			last, plain := w.tip("platform/base"), w.Web.Config.Handler
			w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
				if w.Thing("cluster/"+on) == nil {
					http.Error(answer, "it went with its cluster", http.StatusServiceUnavailable)
					return
				}
				plain.ServeHTTP(answer, r)
			})
			if r := w.run(t.Context(), "destroy"); r.failures() != "" || w.record("GitRepository/base").Unit != "" {
				t.Errorf("not everything is gone: %s", r.failures())
			}
			if w.copy("base").Commit != last {
				t.Errorf("the last change of the people is lost: %+v, not %s", w.copy("base"), last)
			}
		})
	}
}

// Git owns the workload, and then the group gets another member, and loses one. Nothing in Git changes for that. Then the
// engine of the primary is built again, with what only Git has in the folder of the group.
//
// Proves: GROUPS-6, GROUPS-9, BUILD-21, ENGINE-77, ENGINE-78
func TestTheGroupChangesAfterTheHandOver(t *testing.T) {
	t.Parallel()
	const engines, added = "platform/engines", "clusters/pair/added.yaml"
	w := newWorld(t)
	more := map[string]string{"input-files/addons/moving.yaml": plain, "input-files/addons/joined.yaml": ""}
	w.grouped(pair, more)
	w.build()
	since := w.record(moving).HandedOver
	stays := func(clusters string, secrets ...string) {
		t.Helper()
		w.build()
		w.inGit("hub", "west")
		w.joins(moving, "hub", clusters, secrets...)
		if now := w.record(moving).HandedOver; !now.Equal(since) {
			t.Errorf("Git owned it since %s, and now since %s", since, now)
		}
	}
	engine := edit{"input-files/addons/engine.yaml", "      - west\n", "      - west\n      - other\n"}
	w.grouped(strings.Replace(pair, "    - west\n", "    - west\n    - other\n", 1), more, engine)
	stays("[hub other west]", "hub", "west", "other")
	if there := w.Thing("engine/other"); there["groups"] != nil || !slices.Contains(there["repositories"].([]any), any("base")) {
		t.Errorf("the engine of the new member has %v", there)
	}
	w.grouped(alone, more, engine)
	stays("[hub]", "hub", "west", "other")

	file := w.branch(w.path("git/" + engines + ".git"))["clusters/pair/member-moving-agent.yaml"]
	w.people(engines, map[string]string{added: strings.NewReplacer("member-moving/clusters/pair/agent", "operator", `\n`, "\n").Replace(file)})
	w.capture("engines", engines)
	w.grouped(alone, more, engine)
	w.removed(engineOnHub)
	if r := w.record(moving); !r.HandedOver.Equal(since) || !r.Offered || r.State != store.Done {
		t.Errorf("without its engine, the record is %+v", r)
	}
	stays("[hub]", "hub", "west", "other")
	if one := asMap(asMap(w.Thing("engine/hub")["applications"])["added"]); one["group"] != "pair" || one["automatic"] != true || one["path"] != "operator" {
		t.Errorf("the application that only Git has is %v", one)
	}
}

// A person has done everything by hand, and Git owns the workload. The records are those of `apply`. When another engine than
// that of the primary would have to prove the workload, or this one does not have the root, there is no record.
//
// Proves: GROUPS-9, CONTEXT-21, DESTROY-84
func TestAWorkloadInGitIsTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build()
	w.refused("destroy.in-git", "destroy", moving)
	records := func() []string {
		return plainly(slices.DeleteFunc(w.state(), func(line string) bool { return !strings.HasPrefix(line, "record ") }))
	}
	want := records()
	root, objects := w.Thing("engine/hub")["groups"], w.record(moving).Objects
	file := w.forgotten()
	w.Change("engine/hub", in{"groups": in{}})
	r := w.takes(file, nil)
	if r.code(moving) != "" || r.code(engineOnHub) == "" || r.code(engineOnWest) != "" || w.handedOver(moving) || !w.handedOver(storageOnWest) {
		t.Errorf("without the root of the group: %s", r.failures())
	}
	w.forgotten()
	w.Change("engine/hub", in{"groups": root})
	// An engine can take our mark away. Then only the one on the primary proves that the object is ours.
	w.relabel("hub", objects[slices.IndexFunc(objects, func(o store.Object) bool { return o.Step == "agent" })], "")
	if r := w.takes(file, nil); r.failures() != "" {
		t.Fatal(r.failures())
	}
	w.inGit("hub", "west")
	w.same(unordered(records()), unordered(want))
	w.fresh("effects")
	if w.build(); len(w.lines("effects")) > 0 {
		t.Errorf("the next `apply` does %q", w.lines("effects"))
	}
}

// Another workload comes later, in a repository that only the engine of the primary reads so far. That one takes it over
// alone. The other engine gets its login with the next `apply`, and nothing else is new there.
//
// Proves: GROUPS-9, BUILD-20
func TestAWorkloadThatComesLater(t *testing.T) {
	t.Parallel()
	const later = "AddonBinding/later on ClusterGroup/pair"
	w := newWorld(t)
	w.grouped(ofWest, nil)
	w.build()
	reads := func() bool { return slices.Contains(w.Thing("engine/hub")["repositories"].([]any), any("shared")) }
	if reads() {
		t.Fatal("the hub reads it already, so the test proves nothing")
	}
	w.grouped(ofWest, map[string]string{
		"input-files/addons/later.yaml": head + "AddonBinding\nmetadata:\n  name: later\n\nspec:\n  addon: later\n\n  targets:\n    kind: ClusterGroup\n\n    names:\n      - pair\n\n  gitOps:\n    repositoryRef: shared\n",
		"addons/later/addon.yaml": head + "Addon\nmetadata:\n  name: later\n\nspec:\n  description: One more.\n\n  target:\n    kind: KubernetesCluster\n\n" +
			"  flow:\n    - name: space\n      k8s: {}\n",
		"addons/later/README.md":                    "# later\n",
		"addons/later/k8s/space/kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1alpha1\nkind: Component\n\nresources:\n  - space.yaml\n",
		"addons/later/k8s/space/space.yaml":         "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: later\n",
	})
	w.build(later, "GitRepository/shared", "GitRepository/engines", engineOnWest)
	if !w.handedOver(later) || reads() {
		t.Errorf("the record is %+v", w.record(later))
	}
	w.build()
	if !reads() || asMap(w.Thing("engine/hub")["applications"])["later-space"] != nil {
		t.Errorf("the engine of the hub has %v", w.Thing("engine/hub"))
	}
	w.inGit("west", "hub")
}

// An engine sees the groups before anything is built, for the names that it gives because of them.
//
// Proves: INPUT-8, GROUPS-9
func TestAnEngineSeesTheGroups(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, map[string]string{"input-files/addons/moving.yaml": strings.Replace(plain, "name: moving", "name: root-pair", 1)})
	b, end, err := w.open("plan")
	w.must(err)
	defer end()
	files := os.DirFS(w.path("input"))
	set, err := definition.Load(b.Files, files)
	w.must(err)
	_, err = input.Load(files, set, Validate(t.Context(), b.Calls))
	if found := fail.All(err); len(found) != 1 || found[0].Code != "demo.invalid" || found[0].Object != "AddonBinding/root-pair" {
		t.Errorf("it finds: %v", err)
	}
}
