package build

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// people pushes files to a project, as those who work with it do.
func (w *world) people(project string, files map[string]string) {
	w.Helper()
	folder := w.path("people")
	w.must(os.RemoveAll(folder))
	buildtest.Git(w, w.path(), "clone", "--quiet", w.path("git", project+".git"), folder)
	for name, text := range files {
		w.must(os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755))
		w.must(os.WriteFile(filepath.Join(folder, name), []byte(text), 0o644))
	}
	buildtest.Git(w, folder, "add", "--all")
	buildtest.Git(w, folder, "commit", "--quiet", "--message", "of others")
	buildtest.Git(w, folder, "push", "--quiet")
}

// marked gives the state of the newest commit.
func (w *world) marked() string {
	w.Helper()
	states, err := w.Store().States(w.Context())
	w.must(err)
	return states[0].Name
}

// An add-on of `west` fails, and later the API there is dead. The other cluster goes to Git all the same, also with an
// add-on that comes later. When `west` answers again, the next `apply` does the rest.
//
// Proves: BUILD-9, BUILD-20, CONTEXT-11, GIT-95, HANDOVER-1, HANDOVER-2
func TestAClusterThatFailsHoldsUpNoOther(t *testing.T) {
	t.Parallel()
	const probe, west, hub = "AddonBinding/probe on KubernetesCluster/west", "GitOpsEngine/engine on KubernetesCluster/west", "GitOpsEngine/engine on KubernetesCluster/hub"
	const storage, content = "AddonBinding/storage on KubernetesCluster/", "AddonBinding/content on KubernetesCluster/hub"
	w := newWorld(t)
	handedOver := func(unit string) bool { return !w.record(unit).HandedOver.IsZero() }
	w.input(edit{file: "input-files/addons/content.yaml"})
	w.disturb(rule{Unit: probe, Operation: "program", At: "begin", Do: "fail"})
	r := w.run(t.Context(), "apply")
	if r.code(probe) != "demo.failed" || r.code(west) != "build.waits" || w.record(west).State != "" || handedOver(storage+"west") || !handedOver(storage+"hub") || w.record(hub).State != store.Done {
		t.Errorf("the hand-over of hub waits for west: %s", r.failures())
	}
	alive := w.APIs["west"].Before
	w.APIs["west"].Before = func(string, kube.Ref) *kubetest.Refusal { return &kubetest.Refusal{Status: 503, Message: "it is dead"} }
	w.input()
	r = w.run(t.Context(), "apply")
	if r.code(probe) != "safety.unknown" || r.code("GitRepository/base") != "" || !handedOver(content) || w.marked() != store.Incomplete {
		t.Errorf("the new add-on on hub waits for west: %s", r.failures())
	}
	told := func(n *fail.Error) bool {
		return n.Code == "safety.unknown" && strings.Contains(n.Message, "The content of "+storage+"west ")
	}
	if !slices.ContainsFunc(r.Notes, told) {
		t.Errorf("nothing says which content is not in Git: %v", r.notes())
	}
	w.APIs["west"].Before = alive
	w.build()
	if undisturbed(t); w.marked() != store.Applied {
		t.Errorf("the commit is %s", w.marked())
	}
	w.same(w.state(), reference.built)
}

// Proves: BUILD-20, CONTEXT-11, GIT-89, GIT-95, ENGINE-67, ENGINE-68, ENGINE-72, HANDOVER-7, HANDOVER-8, HANDOVER-10
func TestAnAddOnThatComesLater(t *testing.T) {
	t.Parallel()
	const engine, later = "GitOpsEngine/engine on KubernetesCluster/", "AddonBinding/content on KubernetesCluster/hub"
	const probe, consumer = "AddonBinding/probe on KubernetesCluster/west", "AddonBinding/consumer on KubernetesCluster/west"
	w := newWorld(t)
	w.input(edit{file: "input-files/addons/content.yaml"})
	w.disturb(rule{Unit: engine + "west", Operation: "compare", Outputs: in{"differences": []any{in{"application": "probe-base", "object": "ConfigMap/settings", "message": "it differs"}}}})
	r := w.run(t.Context(), "apply")
	if r.code(engine+"west") != "handover.differs" || !strings.Contains(r.failures(), "probe-base: ConfigMap/settings: it differs") {
		t.Errorf("the engine that would change something: %s", r.failures())
	}
	handedOver := func(unit string) bool { return !w.record(unit).HandedOver.IsZero() }
	if handedOver(probe) || !handedOver("AddonBinding/storage on KubernetesCluster/hub") {
		t.Error("only the runs on the other cluster belong to Git now")
	}
	for name := range w.branch(w.path("git/platform/engines.git")) {
		if strings.HasPrefix(name, "clusters/west/") {
			t.Errorf("the engine that is refused has the file %s", name)
		}
	}
	w.disturb(rule{Unit: probe, Operation: "read", Answer: "partial", Instead: "present"}) // it falls over when the engine has it
	if r := w.run(t.Context(), "apply"); r.code(engine+"west") != "handover.not-ready" || handedOver(probe) || handedOver(consumer) {
		t.Errorf("an add-on that does not stand any more: %s", r.failures())
	}
	w.disturb()
	forgotten := func() { // somebody removes the engine by hand
		w.must(os.Remove(w.path(buildtest.File("engine/west"))))
		w.Write(func(writer *store.Writer) error { return writer.Drop(engine + "west") })
	}
	forgotten()
	w.refused("destroy.in-git", "destroy", probe) // its file is in Git, although nothing was handed over
	// Something restarts when the engine has it: the API at the first look at the engine and at the first add-on, and then a
	// program of this one.
	w.fresh("disturbed")
	w.disturb(rule{Unit: probe, Operation: "read", At: "begin", Do: "fail"})
	w.fresh("calls")
	alive, looks := w.APIs["west"].Before, 0
	w.APIs["west"].Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		if ref.Name == "kube-system" && slices.Contains(w.lines("calls"), engine+"west activate") {
			if looks++; looks == 1 || looks == 3 {
				return &kubetest.Refusal{Status: 503, Message: "it starts again"}
			}
		}
		return alive(verb, ref)
	}
	w.build()
	w.APIs["west"].Before = alive
	if w.disturb(); len(w.fresh("disturbed")) != 1 || looks < 5 || !handedOver(probe) || !handedOver(consumer) {
		t.Errorf("no look failed among the %d, or not all of west is of Git now", looks)
	}

	w.input()
	if w.build(later); w.marked() != store.Incomplete || handedOver(later) {
		t.Errorf("everything is done, but Git does not have the new run, and the commit is %s", w.marked())
	}
	w.fresh("calls")
	w.build() // nobody else moved the branch, so nothing must be captured before
	for _, call := range w.fresh("calls") {
		if !strings.HasPrefix(call, engine+"hub ") && !strings.HasSuffix(call, " read") {
			t.Errorf("a new add-on on hub needs no such call: %s", call)
		}
	}
	if !handedOver(later) || w.marked() != store.Applied {
		t.Errorf("the new run does not belong to Git, or the commit is %s", w.marked())
	}
	undisturbed(t)
	w.same(w.state(), reference.built)

	forgotten() // The next one gets every run.
	w.build()
	w.same(w.state(), reference.built)

	// Somebody changes the content in Git, and that is captured. A run that is built again comes from there.
	const shared = "teams/shared"
	var name, text string
	for name, text = range w.branch(w.path("git", shared+".git")) {
		if strings.HasPrefix(name, "consumer/") && strings.HasSuffix(name, "/place.yaml") {
			break
		}
	}
	w.people(shared, map[string]string{name: strings.ReplaceAll(text, "\\n", "\n") + "  note: from Git\n"})
	if r := w.run(t.Context(), "destroy", consumer, engine+"west"); r.failures() != "" {
		t.Fatal(r.failures())
	}
	w.refused("git.behind", "apply", consumer)
	w.capture("shared", shared)
	w.input()
	w.build()
	place := w.APIs["west"].Get(kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "consumer", Name: "place"})
	if kube.Text(place, "data.note") != "from Git" || !handedOver(consumer) {
		t.Errorf("it was not built from `gitops-repos/`: %v", place)
	}
}

// The login with which the engines read stays the same. A push is refused after it was made, and the next `apply` goes on
// with it: then `project` gives none. Later the operator renews it, as renew-git-reader.md says, and the repository gets
// more content, also when a push of it fails. When the new login has ended, only the operator can give another one.
// The new add-on names also another cluster. Its repository and its engine are built alone, and still have the programs of
// both.
//
// Proves: BUILD-14, BUILD-20, CALLS-17, CONTROLLER-84, SECRETS-111, SECRETS-114, SECRETS-117
func TestTheLoginOfTheEngines(t *testing.T) {
	t.Parallel()
	const unit, server, project, login = "GitRepository/base", "git/forge", "project/platform/base", "GitRepository/base/readCredentials"
	w := newWorld(t)
	consumer, probe := edit{file: "input-files/addons/consumer.yaml"}, edit{file: "input-files/addons/probe.yaml"}
	w.input(edit{file: "input-files/addons/content.yaml"}, consumer, probe)
	w.build("GitServer/forge")
	writer := w.Thing(server)["writer"]
	w.disturb(rule{Unit: unit, Operation: "project", At: "after login", Do: "change", Thing: server, Fields: in{"writer": "a token of others"}})
	r := w.run(t.Context(), "apply")
	first, _ := w.Thing(project)["reader"].(string)
	if r.code(unit) == "" || w.record(unit).State != store.Failed || first == "" {
		t.Fatalf("no push is refused: %s", r.failures())
	}
	w.disturb()
	w.Change(server, in{"writer": writer})
	w.build() // an engine refuses a login that does not read the project
	if v := w.Value(login); string(v.Parts["token"]) != first || w.Thing(project)["reader"] != first {
		t.Errorf("the project has another login now, and the keyring has %+v", v)
	}
	var token string
	renew := func(text string) {
		token = text
		w.Change(project, in{"reader": token})
		w.Ring(func(ring keyring.Ring) error {
			return ring.Set(login, keyring.Spec{Type: "token"}, map[string][]byte{"token": []byte(token)})
		})
	}
	stays := func(run string) {
		t.Helper()
		if v := w.Value(login); string(v.Parts["token"]) != token || v.From != keyring.Operator || w.Thing(project)["reader"] != token {
			t.Errorf("the login of the operator does not stay: %+v", v)
		}
		if w.record(run).HandedOver.IsZero() {
			t.Error("the new run does not belong to Git: ", run)
		}
	}
	content := edit{"input-files/addons/content.yaml", "  gitOps:", "  inputs:\n    objects:\n      other: west\n\n  gitOps:"}
	more := func(edits ...edit) {
		t.Helper()
		w.input(append(edits, content)...)
		w.Change(server, in{"writer": "a token of others"})
		if r := w.run(t.Context(), "apply"); r.code(unit) == "" || w.record(unit).State != store.Failed {
			t.Fatalf("no push of new content is refused: %s", r.failures())
		}
		w.Change(server, in{"writer": writer})
	}
	renew("a-token-of-the-operator")
	w.input(consumer, probe, content)
	w.fresh("calls")
	w.build(unit)
	w.build("GitOpsEngine/engine on KubernetesCluster/hub")
	calls := w.fresh("calls")
	for _, call := range calls {
		if strings.HasSuffix(call, " project") {
			t.Errorf("a new add-on needs no such call: %s", call)
		}
	}
	if !slices.Contains(calls, "KubernetesCluster/west read") {
		t.Error("the other cluster does not prove itself")
	}
	stays("AddonBinding/content on KubernetesCluster/hub")

	more()
	w.build()
	stays("AddonBinding/probe on KubernetesCluster/west")

	more(edit{"input-files/addons/probe.yaml", "      - west\n", "      - west\n      - hub\n"})
	w.Change(project, in{"reader": "the token has ended"})
	r = w.run(t.Context(), "apply")
	at := slices.IndexFunc(r.Outcomes, func(o Outcome) bool { return o.Unit == unit && o.Err != nil })
	if at < 0 || r.Outcomes[at].Err.Code != "secrets.value-invalid" || !strings.Contains(r.Outcomes[at].Err.Next, "`bootwright secret set --name "+login+"`") {
		t.Errorf("it does not say how to give another login: %s", r.failures())
	}
	renew("another-token-of-the-operator")
	w.build()
	stays("AddonBinding/probe on KubernetesCluster/hub")
}

// Git has more than the input knows: what others added, and the engine file of a binding that is not declared any more.
// A cluster that is built again gets it, held and compared like the rest, and the report names it.
//
// Proves: ENGINE-66, ENGINE-68, ENGINE-69, ENGINE-78, HANDOVER-7, GIT-90, GIT-91
func TestWhatOnlyGitHas(t *testing.T) {
	t.Parallel()
	const west, engine, thing = "KubernetesCluster/west", "GitOpsEngine/engine on KubernetesCluster/west", "engine/west"
	w := newWorld(t)
	w.build()
	url := "https://localhost" + w.Web.URL[strings.LastIndex(w.Web.URL, ":"):] + "/"
	application := func(name string) in { return asMap(asMap(w.Thing(thing)["applications"])[name]) }
	added := func(r report) string {
		for _, n := range r.Notes {
			if n.Code == "engine.added" {
				return strings.Join(n.Detail, " ")
			}
		}
		return ""
	}

	// The engine is built again. Its run does not use the repository `shared` for this file, and still gets its login.
	w.people("teams/shared", map[string]string{"added/thing.yaml": "of others"})
	w.people("platform/engines", map[string]string{"clusters/west/added.yaml": "path: added\nurl: " + url + "teams/shared.git\n"})
	w.input(edit{file: "input-files/addons/consumer.yaml"})
	again := func(units ...string) report {
		t.Helper()
		if r := w.run(t.Context(), "destroy", units...); r.failures() != "" {
			t.Fatal(r.failures())
		}
		return w.run(t.Context(), "apply")
	}
	r := again(engine, "AddonBinding/consumer on "+west)
	if one := application("added"); r.failures() != "" || added(r) != "added consumer-place" || one["repository"] != "shared" || one["automatic"] != true {
		t.Errorf("%s; it names `%s`, and the application is %v", r.failures(), added(r), one)
	}

	// Also a file whose name begins with a dot counts. The engine finds nothing at its source, so nothing is handed over.
	before := w.branch(w.path("git/platform/engines.git"))
	w.people("platform/engines", map[string]string{"clusters/west/.source.yaml": "path: nowhere\nurl: " + url + "teams/shared.git\n"})
	r = again(engine)
	if one := application(".source"); r.code(engine) != "handover.differs" || one == nil || one["automatic"] != false || application("probe-base")["automatic"] != false {
		t.Errorf("%s; the application is %v", r.failures(), one)
	}
	if now := w.branch(w.path("git/platform/engines.git")); len(now) != len(before)+1 || w.record("AddonBinding/probe on "+west).Offered {
		t.Errorf("a refused hand-over pushes: %v", now)
	}

	// The whole cluster is built again from what was captured, now without that file.
	buildtest.Git(w, w.path("people"), "rm", "--quiet", "clusters/west/.source.yaml")
	buildtest.Git(w, w.path("people"), "commit", "--quiet", "--message", "of others")
	buildtest.Git(w, w.path("people"), "push", "--quiet")
	for name, project := range map[string]string{"base": "platform/base", "engines": "platform/engines", "shared": "teams/shared"} {
		w.capture(name, project)
	}
	w.input(edit{file: "input-files/addons/consumer.yaml"}, edit{file: "input-files/addons/probe.yaml"})
	r = again(west)
	if r.failures() != "" || added(r) != "added consumer-place probe-base" || application("probe-base")["automatic"] != true || w.record(engine).State != store.Done {
		t.Errorf("%s; it names `%s`, and the applications are %v", r.failures(), added(r), w.Thing(thing))
	}
}
