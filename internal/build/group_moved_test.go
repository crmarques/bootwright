package build

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

const app = "member-moving-agent" // the application of the workload

// roots names the clusters whose engine has the root of the group or an application of it, or where a hub placed the root.
func (w *world) roots() (on []string) {
	for _, cluster := range []string{"hub", "west"} {
		engine := w.Thing("engine/" + cluster)
		if len(asMap(engine["groups"])) > 0 || asMap(engine["applications"])[app] != nil || w.Thing(byHub+cluster) != nil {
			on = append(on, cluster)
		}
	}
	return on
}

// carried gives the workload as it stands on a cluster now, with the root of the group. puts brings it to another cluster, as a
// person does with the tools of the vendor, and leaves takes it away from the first one. A cluster without an engine gets no root.
func (w *world) carried(from string) (puts func(to string), leaves func()) {
	w.Helper()
	engine, data, root := w.Thing("engine/"+from), w.member(moving), w.Thing(byHub+from)
	one := asMap(engine["applications"])[app]
	if len(asMap(engine["groups"])) == 0 && root == nil || one == nil || data == nil {
		w.Fatalf("%s does not have the workload: %v", from, engine)
	}
	var objects []kube.Object
	for _, o := range w.record(moving).Objects {
		if o.Step == "agent" {
			live := w.APIs[from].Get(kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name})
			delete(live["metadata"].(in), "uid")
			objects = append(objects, live)
		}
	}
	puts = func(to string) {
		for _, o := range objects {
			w.APIs[to].Put(o)
		}
		w.Put("member/"+moving, mapped(data, in{"on": "cluster/" + to}))
		if there := w.Thing("engine/" + to); there != nil {
			w.Change("engine/"+to, in{"groups": engine["groups"], "applications": mapped(asMap(there["applications"]), in{app: one})})
		}
		if root != nil {
			w.Put(byHub+to, mapped(root, in{"on": "cluster/" + to}))
		}
	}
	return puts, func() {
		for _, o := range objects {
			w.APIs[from].Remove(kube.RefOf(o))
		}
		w.uproot(from)
	}
}

func mapped(of, more in) in {
	all := in{}
	maps.Copy(all, of)
	maps.Copy(all, more)
	return all
}

// leaves takes the add-on that names the group away from its cluster. So something has work, and nothing else is new.
func (w *world) leaves(unit, cluster string) {
	w.Helper()
	w.Lose("member/" + unit)
	for _, name := range []string{"member", "member-keys"} {
		w.APIs[cluster].Remove(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: name})
	}
	w.forget(unit)
	w.must(os.Remove(w.path("last", strings.NewReplacer("/", "_", " ", "_").Replace(unit)))) // what the made-up product remembers of its calls
}

// held says that `plan` and `apply` stop the group with this message: these units do not start, and each engine is asked once,
// or twice by `apply`, which looks again after its question.
func (w *world) held(code, about string, units ...string) {
	w.Helper()
	before, on := w.record(moving), w.roots()
	for looks, command := range []string{"plan", "apply"} {
		w.fresh("calls")
		w.fresh("effects")
		r := w.run(w.Context(), command)
		for _, unit := range units {
			found := r.noted(code)[unit]
			if at := slices.IndexFunc(r.Outcomes, func(o Outcome) bool { return o.Unit == unit }); command == "apply" && at >= 0 && r.code(unit) == code {
				found = r.Outcomes[at].Err
			}
			if found == nil || !strings.Contains(found.Message+strings.Join(found.Detail, " "), about) || found.Next == "" {
				w.Errorf("`%s` of %s ends with `%s`: %v\n%s", command, unit, r.code(unit), found, r.failures())
			}
		}
		for _, engine := range []string{engineOnHub, engineOnWest} {
			if !slices.Contains(units, engine) {
				continue
			}
			if reads := slices.DeleteFunc(w.called(engine), func(line string) bool { return line != engine+" read" }); len(reads) > looks+1 {
				w.Errorf("`%s` asks %s %d times: %q", command, engine, len(reads), w.called(engine))
			}
		}
		for _, effect := range w.lines("effects") {
			if slices.ContainsFunc(units, func(unit string) bool { return strings.HasPrefix(effect, unit) }) {
				w.Errorf("`%s` works on the group: %s", command, effect)
			}
		}
	}
	if now := w.record(moving); !reflect.DeepEqual(now, before) || !slices.Equal(w.roots(), on) {
		w.Errorf("the record was %+v\nand is %+v, and the root was on %q and is on %q", before, now, on, w.roots())
	}
}

// moved says that the record has the workload as it stands on its primary now, and that Git owned it all the time.
func (w *world) moved(before store.Record, primary string) {
	w.Helper()
	now := w.record(moving)
	if !now.HandedOver.Equal(before.HandedOver) || now.Offered || now.State != store.Done {
		w.Errorf("the record was %+v\nand is %+v", before, now)
	}
	found := 0
	for _, o := range now.Objects {
		if o.Step != "agent" {
			continue
		}
		live := w.APIs[primary].Get(kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name})
		if found++; o.Cluster != "KubernetesCluster/"+primary || o.UID == "" || o.UID != kube.Text(live, "metadata.uid") {
			w.Errorf("the record says %+v", o)
		}
	}
	if was := len(slices.DeleteFunc(slices.Clone(before.Objects), func(o store.Object) bool { return o.Step != "agent" })); found != was || was == 0 {
		w.Errorf("the record has %d objects of the content, and had %d", found, was)
	}
}

// answers reads the workload as `capture` does.
func (w *world) answers() string {
	w.Helper()
	b, end, err := w.open("capture")
	w.must(err)
	defer end()
	s, err := present(w.Context(), b)
	w.must(err)
	found, err := b.Read(w.Context(), s.commit, s.files, s.model, plan.Find(s.model, moving))
	w.must(err)
	if found.Reason != nil {
		return found.Answer + ": " + found.Reason.Error()
	}
	return found.Answer
}

// The site of the primary is lost. Nobody builds a second workload. A person brings it to the other member and names this one,
// and then only the links are made. The lost cluster is built again and has nothing of it. At last it stands there as before
// the loss, with its old root.
//
// Proves: GROUPS-9, GROUPS-10, GROUPS-11, GROUPS-12, BUILD-21
func TestAPersonMovesTheWorkload(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(ofWest, nil) // the Git server is on the hub
	w.build()
	w.inGit("west", "hub")
	before, content := w.record(moving), w.branch(w.path("git/platform/base.git"))
	puts, _ := w.carried("west")
	old := w.Thing("engine/west")
	w.lose("west")
	w.disturb(rule{Unit: west, Operation: "create", At: "begin", Do: "fail", Always: true})
	w.held("groups.primary", "the cluster is not built", moving, joined)
	w.grouped(pair, nil)
	w.held("groups.primary", "Namespace/member on KubernetesCluster/hub is not there", moving, joined, engineOnHub)

	puts("hub")
	if got := w.answers(); got != "present" {
		t.Errorf("before the next `apply`, `capture` finds: %s", got)
	}
	w.APIs["hub"].Writes = nil
	if r := w.run(t.Context(), "apply"); r.code(west) != "demo.failed" || r.code(moving) != "" || r.code(joined) != "" || r.code(engineOnHub) != "" {
		t.Errorf("without the lost site: %s", r.failures())
	}
	w.moved(before, "hub")
	w.joins(moving, "hub", "[hub]", "hub")
	w.joins(joined, "other", "[hub other]", "other")
	if writes := w.APIs["hub"].Writes; slices.ContainsFunc(writes, func(line string) bool { return strings.HasSuffix(line, "Namespace/member") }) {
		t.Errorf("it applies the content again: %q", writes)
	}
	if now := w.branch(w.path("git/platform/base.git")); !maps.Equal(now, content) {
		t.Errorf("the content was %q and is %q", slices.Sorted(maps.Keys(content)), slices.Sorted(maps.Keys(now)))
	}

	w.disturb()
	w.build()
	w.inGit("hub", "west")
	w.moved(before, "hub")
	w.joins(moving, "hub", "[hub west]", "hub", "west")
	if got := w.answers(); got != "present" {
		t.Errorf("after it, `capture` finds: %s", got)
	}

	w.Change("engine/west", in{"groups": old["groups"], "applications": old["applications"]})
	w.leaves(joined, "other")
	w.held("groups.primary", "is on KubernetesCluster/hub and on KubernetesCluster/west", joined)
	apps := asMap(old["applications"])
	delete(apps, app)
	w.Change("engine/west", in{"groups": nil, "applications": apps})
	w.build()
	w.inGit("hub", "west")
}

// The primary is lost and built again, and nobody names another one. Its engine does not start before the content is back from a
// backup. Then it gets the root as at the hand-over.
//
// Proves: GROUPS-10, GROUPS-11, GROUPS-12
func TestThePrimaryIsBuiltAgainAndRestored(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(ofWest, nil)
	w.build()
	before := w.record(moving)
	puts, _ := w.carried("west")
	w.lose("west")
	w.held("groups.primary", "the cluster is not built", moving, joined, engineOnWest)
	if w.record(west).State != store.Done || w.record(storageOnWest).State != store.Done || w.record(engineOnWest).State != "" {
		t.Errorf("the cluster waits for its group, or the engine does not: %+v", w.record(engineOnWest))
	}
	w.held("groups.primary", "Namespace/member on KubernetesCluster/west is not there", moving, joined, engineOnWest)
	puts("west")
	w.build()
	w.inGit("west", "hub")
	w.moved(before, "west")
	w.joins(moving, "west", "[hub west]", "hub", "west")
}

// Each place where the root can be, with units that have work on every member.
//
// Proves: GROUPS-6, GROUPS-10, GROUPS-11, GROUPS-12
func TestWhereTheRootIs(t *testing.T) {
	t.Parallel()
	const none = "No member has the root of ClusterGroup/pair, and KubernetesCluster/hub does not have everything of its workloads"
	all := []string{moving, joined, engineOnHub, engineOnWest}
	w := newWorld(t)
	w.grouped(ofWest, nil)
	w.build()
	before := w.record(moving)
	puts, leaves := w.carried("west")
	w.grouped(pair, nil)
	w.held("groups.primary", "is on KubernetesCluster/west, and `primaryRef` names `hub`.", all...)
	puts("hub")
	w.held("groups.primary", "is on KubernetesCluster/hub and on KubernetesCluster/west", all...)
	w.Change("engine/west", in{"groups": nil}) // an application alone counts too
	w.held("groups.primary", "is on KubernetesCluster/hub and on KubernetesCluster/west", all...)
	leaves()
	w.build()
	w.inGit("hub", "west")
	w.moved(before, "hub")
	secrets := func(r store.Record) (all []string) { // each member has its own ones, wherever the primary is
		for _, o := range r.Objects {
			if o.Step != "agent" {
				all = append(all, o.Step+" "+o.Name+" "+o.Cluster+" "+o.UID)
			}
		}
		slices.Sort(all)
		return all
	}
	if was, now := secrets(before), secrets(w.record(moving)); len(was) < 4 || !slices.Equal(now, was) {
		t.Errorf("the record had the Secrets %q and has %q", was, now)
	}

	// It goes back to a cluster that is no member any more.
	puts, leaves = w.carried("hub")
	puts("west")
	leaves()
	w.grouped(alone, nil)
	w.held("groups.primary", "is on KubernetesCluster/west, and `primaryRef` names `hub`.", moving, joined, engineOnHub)

	// Nobody has the root, and the content is not on the primary, or only a part of it.
	w.uproot("west")
	w.held("groups.primary", none, moving, joined, engineOnHub)
	r := w.run(t.Context(), "plan")
	if e := r.noted("groups.primary")[moving]; !slices.Equal(e.Detail, []string{moving + ": Namespace/member on KubernetesCluster/hub is not there"}) || !strings.Contains(e.Next, "forget --name AddonBinding/moving@pair`") {
		t.Errorf("%q %s", e.Detail, e.Next)
	}

	// The content is back, and nobody has the root. The engine of the primary gets it, and Git has everything as before.
	base, engines := w.branch(w.path("git/platform/base.git")), w.branch(w.path("git/platform/engines.git"))
	puts("hub")
	w.uproot("hub")
	w.APIs["west"].Remove(space)
	w.build()
	w.inGit("hub", "west")
	w.moved(before, "hub")
	if now := w.branch(w.path("git/platform/base.git")); !maps.Equal(now, base) || !maps.Equal(w.branch(w.path("git/platform/engines.git")), engines) {
		t.Errorf("Git had %q and has %q", slices.Sorted(maps.Keys(base)), slices.Sorted(maps.Keys(now)))
	}
	w.fresh("calls")
	if w.build(); len(w.lines("calls")) > 0 {
		t.Errorf("nothing is left, and it calls %q", w.lines("calls"))
	}

	// The former member gets the root, and only the objects of the record still name this one.
	w.Change("engine/west", in{"groups": w.Thing("engine/hub")["groups"]})
	w.leaves(joined, "other")
	w.held("groups.primary", "is on KubernetesCluster/hub and on KubernetesCluster/west", joined)
	w.uproot("west")
	w.build()

	// The same when the engine has nothing else to do.
	w.uproot("hub")
	w.leaves(joined, "other")
	if r := w.run(t.Context(), "plan"); r.action(engineOnHub) != "extend" {
		t.Errorf("`plan` calls the engine `%s`", r.action(engineOnHub))
	}
	w.build()
	w.inGit("hub", "west")
}

// The root is on a cluster that is new in the group, so no record of a workload names it yet.
//
// Proves: GROUPS-11, GROUPS-12
func TestTheRootIsOnANewMember(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(alone, nil)
	w.build()
	before := w.record(moving)
	puts, leaves := w.carried("hub")
	puts("west")
	leaves()
	w.grouped(pair, nil)
	w.held("groups.primary", "is on KubernetesCluster/west, and `primaryRef` names `hub`.", moving, joined, engineOnHub, engineOnWest)
	w.grouped(ofWest, nil)
	w.build()
	w.inGit("west", "hub")
	w.moved(before, "west")
	w.joins(moving, "west", "[hub west]", "hub", "west")
}

// everything gives the platform and what the context knows, also what state leaves out.
func (w *world) everything() []string {
	w.Helper()
	records, err := w.Store().Records()
	w.must(err)
	states, err := w.Store().States(w.Context())
	w.must(err)
	data, err := json.Marshal([]any{records, states})
	w.must(err)
	return append(w.state(), string(data))
}

// The command waits for an answer, and meanwhile the root changes its place, or a member gives no answer any more. When the
// result is another one, `apply` ends before its first effect.
//
// Proves: GROUPS-11, BUILD-2
func TestTheRootMovesDuringTheQuestion(t *testing.T) {
	t.Parallel()
	const stops = ", and the group stops"
	none := func(*world) {}
	noRoot := func(w *world) (during func()) { w.uproot("hub"); return nil }
	silent := func(w *world) (back func()) { return w.silent("west") }
	both := func(w *world) { puts, _ := w.carried("hub"); puts("west") }
	for name, c := range map[string]struct {
		before   func(w *world) (back func()) // what it gives runs at the beginning of during
		during   func(w *world)
		was, now string // empty when the command goes on
	}{
		"nothing":                           {nil, none, "", ""},
		"it moves":                          {nil, func(w *world) { puts, leaves := w.carried("hub"); puts("west"); leaves() }, "on " + hub, "on " + west + stops},
		"both have it":                      {nil, both, "on " + hub, "on " + hub + " and on " + west + stops},
		"another is silent":                 {nil, func(w *world) { w.silent("west") }, "", ""},
		"another was silent before":         {func(w *world) func() { w.silent("west"); return nil }, none, "", ""},
		"another was silent and has it too": {silent, both, "on " + hub, "on " + hub + " and on " + west + stops},
		"the primary is silent":             {nil, func(w *world) { w.silent("hub") }, "on " + hub, "on no member" + stops},
		"the root comes":                    {noRoot, func(w *world) { w.Change("engine/hub", in{"groups": in{"pair": w.Store().ID + "/ClusterGroup/pair"}}) }, "on no member", "on " + hub},
		"the content is gone":               {noRoot, func(w *world) { w.APIs["hub"].Remove(space) }, "on no member", "on no member" + stops},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			const later, content = "input-files/addons/content.yaml", "AddonBinding/content on " + hub
			w.grouped(pair, map[string]string{later: "", "input-files/addons/joined.yaml": ""})
			w.build()
			w.grouped(pair, map[string]string{"input-files/addons/joined.yaml": ""}) // `content` on the hub is new
			var back func()
			if c.before != nil {
				back = c.before(w)
			}
			b, end, err := w.open("apply")
			w.must(err)
			defer end()
			var notes fail.List
			b.Show.Note = func(e *fail.Error) { notes = append(notes, e) }
			work, err := look(t.Context(), b)
			w.must(err)
			if back != nil {
				back()
			}
			c.during(w)
			before := w.everything()
			w.fresh("calls")
			w.fresh("effects")
			for _, api := range w.APIs {
				api.Writes = nil
			}
			outcomes, err := b.Apply(t.Context(), work)
			if c.was == "" {
				r := report{Outcomes: outcomes, Notes: notes}
				if err != nil || r.code(content) != "" || !w.handedOver(content) || r.failures() != "" {
					t.Errorf("the group does not go on: %v %s", err, r.failures())
				}
				if note := r.noted("safety.unknown")[west]; (note != nil) != (name == "another is silent") {
					t.Errorf("about the silent member, it says %v", note)
				}
				return
			}
			if want := "Before, the root was found " + c.was + ". Now it is found " + c.now + "."; fail.Code(err) != "groups.primary" || outcomes != nil || !strings.Contains(err.Error(), want) {
				t.Errorf("it ends with %v, and not with: %s", err, want)
			} else if e := fail.All(err)[0]; !strings.Contains(e.Next, "again") || (e.Detail != nil) != strings.HasSuffix(c.now, stops) {
				t.Errorf("it says %q %s", e.Detail, e.Next)
			}
			w.same(w.everything(), before)
			for _, line := range w.lines("calls") {
				if !strings.HasSuffix(line, " read") {
					t.Errorf("it calls %s", line)
				}
			}
			for name, api := range w.APIs {
				if len(api.Writes)+len(w.lines("effects")) > 0 {
					t.Errorf("it changes %q on %s, and %q", api.Writes, name, w.lines("effects"))
				}
			}
		})
	}
}

// The Git server is lost, and with it the hand-over in the record. In the same step, a person names the member that was lost
// as primary, but the workload is still on the other one. Everything that does not belong to the group goes on.
//
// Proves: GROUPS-10, GROUPS-11, GIT-90
func TestTheGitServerIsLostAndThePrimaryChanges(t *testing.T) {
	t.Parallel()
	for name, copies := range map[string]bool{"with the copies": true, "without a copy": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.grouped(ofWest, nil)
			w.build()
			since := w.record(moving).HandedOver
			if !copies {
				w.uncopied()
			}
			w.lose("hub")
			w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
			w.grouped(pair, nil)
			for range 3 { // later ones too: the record alone does not say where the workload is
				r := w.run(t.Context(), "apply")
				if on := w.roots(); !slices.Equal(on, []string{"west"}) || r.Code != "" || r.code(moving) != "groups.primary" {
					t.Errorf("the root is on %q: %s", on, r.failures())
				}
			}
			for _, unit := range []string{hub, forgeOnHub, "GitServer/forge", storageOnWest} {
				if w.record(unit).State != store.Done {
					t.Errorf("%s waits for the group", unit)
				}
			}
			w.grouped(ofWest, nil)
			w.build()
			w.inGit("west", "hub")
			w.joins(moving, "west", "[hub west]", "hub", "west")
			if now := w.record(moving).HandedOver; !now.Equal(since) {
				t.Errorf("Git owned it since %s, and now since %s", since, now)
			}

			// It is given up, and the Git server is lost once more. The primary stands, so its engine removes what the first push lacks.
			w.fetched(nil)
			w.lose("hub")
			w.forget(moving)
			note := w.run(t.Context(), "plan").noted("copies.replaced")["GitRepository/base"]
			if note == nil || !slices.Contains(note.Detail, "takes away `member-moving/`") {
				t.Errorf("nobody says that the content goes: %v", note)
			}
		})
	}
}

// A person has moved the workload. Then the engine of one member goes, and later the other one. The first takes nothing of the
// workload away. The second takes the root, and the workload stands on.
//
// Proves: GROUPS-10, GROUPS-11, ENGINE-77
func TestTheEnginesOfTheMembersGo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build()
	before := w.record(moving)
	puts, leaves := w.carried("hub")
	puts("west")
	leaves()
	w.removed(engineOnHub)
	w.held("groups.primary", "is on KubernetesCluster/west, and `primaryRef` names `hub`.", engineOnHub)
	w.removed(engineOnWest)
	if on := w.roots(); on != nil || w.member(moving) == nil || w.APIs["west"].Get(space) == nil {
		t.Errorf("the root is on %q, and the workload is %v", on, w.member(moving))
	}
	w.held("groups.primary", "Namespace/member on KubernetesCluster/hub is not there", engineOnHub, engineOnWest)
	w.grouped(ofWest, nil)
	w.build()
	w.inGit("west", "hub")
	w.moved(before, "west")
}

// What `destroy` takes of a group depends on where its root is.
//
// Proves: GROUPS-10, DESTROY-81, DESTROY-84, DESTROY-90, ENGINE-77
func TestAMemberIsDestroyedAfterTheHandOver(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	more := map[string]string{"input-files/addons/joined.yaml": ""}
	w.grouped(pair, more)
	w.build()
	w.refused("destroy.member", "destroy", west)
	back := w.silent("hub") // nobody else has the root, so it can be there
	w.refused("safety.unknown", "destroy", west)
	back()
	puts, leaves := w.carried("hub")
	puts("west")
	leaves()
	w.refused("destroy.member", "destroy", hub)
	w.refused("groups.primary", "destroy", west)
	w.grouped(ofWest, more)
	w.build()
	w.inGit("west", "hub")

	// The root is on this cluster, so the workload goes with it, and leaves nothing on the other one.
	if r := w.run(t.Context(), "destroy", west); r.failures() != "" || r.Error != "" {
		t.Fatalf("%s %s", r.Error, r.failures())
	}
	w.nothing()
	if on := w.roots(); on != nil || w.record(engineOnHub).State != store.Done {
		t.Errorf("the root is on %q, and the other engine is %+v", on, w.record(engineOnHub))
	}
	w.build()
	w.inGit("west", "hub")

	// Its engine goes, and then its own removal is cut. Git does not own it any more, so the next `apply` builds it again.
	alive := w.APIs["west"].Before
	w.APIs["west"].Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		if verb == "delete" && ref.Name == "seed" {
			return &kubetest.Refusal{Status: 403, Reason: "Forbidden", Message: "not now"}
		}
		return alive(verb, ref)
	}
	if r := w.run(t.Context(), "destroy", moving, engineOnWest); r.code(moving) == "" || w.APIs["west"].Get(space) != nil {
		t.Errorf("the removal is not cut after the content: %s", r.failures())
	}
	w.APIs["west"].Before = alive
	w.build()
	w.inGit("west", "hub")
	if r := w.run(t.Context(), "destroy"); r.failures() != "" || r.Error != "" || w.record(moving).Unit != "" {
		t.Errorf("the removal of everything ends with %s %s", r.failures(), r.Error)
	}
}

// A member is lost, and its next build fails. A person then corrects its machines. The command that the refusal names takes the
// cluster and these machines, and leaves the workload, which was never on the new cluster.
//
// Proves: BUILD-6, DESTROY-90, GROUPS-10
func TestAMemberFailsAfterItsLoss(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.grouped(pair, nil)
	w.build()
	before := w.record(moving)
	w.lose("west")
	w.disturb(rule{Unit: west, Operation: "create", At: "begin", Do: "fail"})
	w.run(t.Context(), "apply")
	w.disturb()
	w.grouped(pair, nil, edit{"input-files/machines/west-01.yaml", "192.0.2.22", "192.0.2.24"}, edit{"input-files/machines/west-02.yaml", "192.0.2.23", "192.0.2.25"})
	r := w.run(t.Context(), "apply")
	if r.Code != "build.locked" || !strings.Contains(r.Next, "`bootwright destroy --name KubernetesCluster/west,Machine/west-01,Machine/west-02`") {
		t.Fatalf("it ends with %s, and says %q", r.Error, r.Next)
	}
	w.removed(west, "Machine/west-01", "Machine/west-02")
	w.moved(before, "hub")
	w.build()
	w.inGit("hub", "west")
}

// Only Git has an application in the folder of the group, from a repository that no workload uses. Every member can read it, so
// that the root can move. No other folder may have an application of this name.
//
// Proves: GROUPS-8, GROUPS-9, ENGINE-78
func TestOnlyGitNamesARepository(t *testing.T) {
	t.Parallel()
	const engines = "platform/engines"
	w := newWorld(t)
	more := map[string]string{"input-files/addons/moving.yaml": plain, "input-files/addons/joined.yaml": ""}
	w.grouped(ofWest, more)
	w.build()
	reads := func() bool { return slices.Contains(w.Thing("engine/hub")["repositories"].([]any), any("shared")) }
	if reads() {
		t.Fatal("the hub reads it already, so the test proves nothing")
	}
	files := w.branch(w.path("git/" + engines + ".git"))
	at := slices.IndexFunc(slices.Sorted(maps.Keys(files)), func(name string) bool {
		return strings.HasPrefix(name, "clusters/west/") && strings.Contains(files[name], "teams/shared")
	})
	file := strings.ReplaceAll(files[slices.Sorted(maps.Keys(files))[at]], `\n`, "\n")
	page := func() bool { // whether the runbook gives it to the engine of the hub
		pages := w.pages()
		maps.DeleteFunc(pages, func(name string, data []byte) bool {
			return !strings.Contains(name, "-GitOpsEngine-engine@hub/") || !strings.Contains(string(data), `"shared"`)
		})
		return len(pages) > 0
	}
	if page() {
		t.Error("a page names a repository that the engine does not read")
	}
	w.people(engines, map[string]string{"clusters/pair/added.yaml": file})
	w.capture("engines", engines)
	w.grouped(ofWest, more)
	if !page() {
		t.Error("the page does not give the repository to the other member")
	}
	w.removed(engineOnHub)
	w.build()
	w.inGit("west", "hub")
	if !reads() || asMap(w.Thing("engine/hub")["applications"])["added"] != nil {
		t.Errorf("the other member has %v", w.Thing("engine/hub"))
	}
	w.people(engines, map[string]string{"clusters/hub/added.yaml": file})
	w.capture("engines", engines)
	w.grouped(ofWest, more)
	w.removed(engineOnHub)
	w.failed("engine.invalid", engineOnHub)
}

// People changed a value in the folder of a workload, and only the content was captured. A finished workload is connected with
// the value of Git. One without a record is not built with the old one.
//
// Proves: GROUPS-8, GIT-89, BUILD-22
func TestOnlyGitHasAValueOfAWorkload(t *testing.T) {
	t.Parallel()
	const settings, folder = "AddonBinding/settings on ClusterGroup/pair", "settings/clusters/pair/place/"
	w := newWorld(t)
	more := settingsOn("pair")
	w.grouped(pair, more)
	w.build()
	version := func() any { return asMap(w.Thing("cache/pair")["values"])["version"] }
	file := strings.ReplaceAll(w.branch(w.path("git/platform/base.git"))[folder+"inputs.yaml"], `\n`, "\n")
	if version() != "4.20" || strings.Count(file, "4.20") != 1 {
		t.Fatalf("the program has %v, and Git has %q", version(), file)
	}
	w.people("platform/base", map[string]string{folder + "inputs.yaml": strings.Replace(file, "4.20", "4.21", 1)})
	w.capture("base", "platform/base")
	w.grouped(pair, more)
	w.lose("west")
	r := w.run(t.Context(), "apply")
	if r.failures() != "" || r.noted("git.behind")[settings] == nil || version() != "4.21" {
		t.Errorf("it is connected with %v: %s %v", version(), r.failures(), r.notes())
	}
	w.forget(settings)
	w.refused("git.behind", "apply", settings)
}

// settingsOn gives one more workload, on the group with this name.
func settingsOn(group string) map[string]string {
	return map[string]string{
		"input-files/addons/settings.yaml": head + "AddonBinding\nmetadata:\n  name: settings\n\nspec:\n  addon: settings\n\n  targets:\n    kind: ClusterGroup\n\n    names:\n      - " + group + "\n\n" +
			"  gitOps:\n    repositoryRef: base\n\n  inputs:\n    values:\n      version: \"4.20\"\n",
		"addons/settings/addon.yaml": head + "Addon\nmetadata:\n  name: settings\n\nspec:\n  description: Has one value.\n\n  target:\n    kind: KubernetesCluster\n\n" +
			"  inputs:\n    values:\n      - name: version\n        type: string\n        description: The version.\n\n" +
			"  flow:\n    - name: place\n      k8s:\n        values:\n          - version\n\n    - name: install\n      program:\n        path: cache.py\n        extension: demo\n",
		"addons/settings/README.md":                    "# settings\n",
		"addons/settings/k8s/place/kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1alpha1\nkind: Component\n\nresources:\n  - place.yaml\n",
		"addons/settings/k8s/place/place.yaml":         "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: settings\n",
	}
}
