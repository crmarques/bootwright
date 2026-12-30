package build

import (
	"context"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

func noProxy(*input.Model, keyring.Ring) (call.Proxy, []byte, error) { return call.Proxy{}, nil, nil }

// fetch is `context fetch`, which locks nothing.
func (c core) fetch(ctx context.Context, command string, _ ...string) (r report) {
	stop := func(err error) report {
		r.Error, r.Code = err.Error(), fail.Code(err)
		return r
	}
	about, err := c.store().Open(c.name)
	if err != nil {
		return stop(err)
	}
	build, err := files()
	if err != nil {
		return stop(err)
	}
	b, err := New(Settings{Context: about, Command: command, Files: build, Calls: &call.Place{Context: c.name, Private: c.path("private"), Large: about.CopiesWork()}})
	if err != nil {
		return stop(err)
	}
	defer b.Drop()
	if r.Notes, err = b.FetchCopies(ctx, noProxy); err != nil {
		return stop(err)
	}
	return r
}

// fetched wants that a fetch gives a note with these codes, by the names of the repositories.
func (w *world) fetched(codes map[string]string) report {
	w.Helper()
	r := w.fetch(w.Context(), "context fetch")
	for _, note := range r.Notes {
		if name := strings.TrimPrefix(note.Object, "GitRepository/"); codes[name] != note.Code {
			w.Errorf("%s: %v", name, note)
		}
	}
	if r.Error != "" || len(r.Notes) != len(codes) {
		w.Errorf("%s %v, not %v", r.Error, r.notes(), codes)
	}
	return r
}

func (w *world) copy(name string) (found store.Copy) {
	w.Helper()
	list, err := w.Store().Copies(w.Context())
	w.must(err)
	for _, one := range list {
		if one.Name == name {
			found = one
		}
	}
	return found
}

func (w *world) tip(project string) string {
	return buildtest.Git(w, w.path("git", project+".git"), "rev-parse", "main")
}

// loaded names what the fetches got from the servers, and is no copy yet.
func (w *world) loaded() (folders []string) {
	entries, err := os.ReadDir(w.Store().CopiesWork())
	w.must(missing(err))
	for _, entry := range entries {
		folders = append(folders, entry.Name())
	}
	return folders
}

// private names every file below the private folder.
func (w *world) private() (files []string) {
	w.must(filepath.WalkDir(w.path("private"), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, path)
		}
		return missing(err)
	}))
	return files
}

// Proves: COPIES-1, COPIES-2, COPIES-4, SECRETS-1
func TestFetchCopies(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.disturb(rule{Unit: "GitRepository/engines", Operation: "project", At: "begin", Do: "fail"})
	if r := w.run(t.Context(), "apply", "GitRepository/engines"); r.code("GitRepository/engines") != "demo.failed" {
		t.Fatal(r.failures())
	}
	w.fetched(nil)
	if list, err := w.Store().Copies(t.Context()); err != nil || len(list) != 0 {
		t.Fatal("nothing was pushed yet:", list, err)
	}
	w.build()
	w.fresh("requests")
	records, err := w.Store().Records()
	w.must(err)
	w.fetched(nil)
	for name, project := range map[string]string{"base": "platform/base", "engines": "platform/engines", "shared": "teams/shared"} {
		if one := w.copy(name); one.Commit != w.tip(project) || one.Fetched.IsZero() || one.Failed != nil {
			t.Errorf("the copy of %s: %v", name, one)
		}
	}

	// The operator works on the files at this time, and they are broken.
	w.must(os.WriteFile(w.path("input/input-files/git/forge.yaml"), []byte("kind: ["), 0o600))
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
	w.fetched(nil)
	good := w.copy("base")
	if good.Commit != w.tip("platform/base") {
		t.Fatal(good)
	}
	content, err := w.Store().CopyFiles(t.Context(), good.Commit)
	w.must(err)
	if text, err := fs.ReadFile(content, "apps/new.yaml"); err != nil || string(text) != "a: 1\n" {
		t.Fatal(string(text), err)
	}

	// Somebody writes the history of one again, another one is emptied, and the login of the third is wrong.
	base := w.path("git/platform/base.git")
	buildtest.Git(w, base, "update-ref", "refs/heads/main", buildtest.Git(w, base, "commit-tree", "-m", "again", "main^{tree}"))
	engines := w.copy("engines")
	buildtest.Git(w, w.path("git/platform/engines.git"), "update-ref", "-d", "refs/heads/main")
	const wrong = "a-wrong-token-for-the-copies"
	w.Set(map[string]map[string]string{"outside-read": {"token": wrong}})
	plain := w.Web.Config.Handler
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		if _, password, _ := r.BasicAuth(); password == wrong {
			http.Error(answer, strings.Repeat("a line\n", 100)+strings.Repeat("long ", 1000)+"\nnobody has the token "+password, http.StatusForbidden)
			return
		}
		plain.ServeHTTP(answer, r)
	})
	r := w.fetched(map[string]string{"base": "copies.refused", "engines": "copies.refused", "shared": "git.refused"})
	if w.copy("base").Commit != good.Commit || w.copy("engines").Commit != engines.Commit || w.copy("shared").Failed == nil {
		t.Error("a copy moved:", w.copy("base"), w.copy("engines"), w.copy("shared"))
	}
	text := strings.Join(w.copy("shared").Failed.Detail, "\n")
	for _, note := range r.Notes {
		text += note.Message + strings.Join(note.Detail, "\n")
	}
	if len(text) > 2000 {
		t.Error("a server fills the disk with its text:", len(text))
	}
	if strings.Contains(text, wrong) || strings.Count(text, "nobody has the token ***") != 2 {
		t.Error(text)
	}
	w.Set(map[string]map[string]string{"outside-read": {"token": "a-token-that-reads"}})

	// The server is away.
	w.Web.Config.Handler = http.NotFoundHandler()
	w.fetched(map[string]string{"base": "git.refused", "engines": "git.refused", "shared": "git.refused"})
	if w.copy("base").Commit != good.Commit || w.copy("base").Fetched != good.Fetched {
		t.Error(w.copy("base"))
	}

	if after, err := w.Store().Records(); err != nil || len(after) != len(records) || len(w.lines("requests")) != 0 || len(w.private())+len(w.loaded()) != 0 {
		t.Error("a fetch does more than it may:", err, w.lines("requests"), w.private(), w.loaded())
	}
}

// No fetch runs here. A copy moves with each push and each `capture`, and nothing fails without it.
//
// Proves: COPIES-1, COPIES-2, CAPTURE-5
func TestACopyIsNeverOlderThanItsRecord(t *testing.T) {
	t.Parallel()
	const later, unit = "AddonBinding/content on KubernetesCluster/hub", "GitRepository/base"
	w := newWorld(t)
	w.input(edit{file: "input-files/addons/content.yaml"})
	w.build()
	for name, project := range map[string]string{"base": "platform/base", "engines": "platform/engines", "shared": "teams/shared"} {
		if one := w.copy(name); one.Commit != w.tip(project) || one.Fetched.IsZero() || one.Commit != w.record("GitRepository/" + name).Outputs["commit"] {
			t.Errorf("the copy of %s after the push: %v", name, one)
		}
	}

	branch := func(check bool) (commit string, notes fail.List) {
		t.Helper()
		b, end, err := w.open("capture")
		w.must(err)
		defer end()
		b.Check, b.Show.Note = check, func(e *fail.Error) { notes = append(notes, e) }
		s, err := present(t.Context(), b)
		w.must(err)
		found, err := b.Branch(t.Context(), s.model, plan.Find(s.model, unit))
		w.must(err)
		if _, err := fs.Stat(found.Files, "operator/namespace.yaml"); err != nil || found.Copied != nil {
			t.Error(found.Copied, err)
		}
		return found.Commit, notes
	}
	before := w.copy("base")
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
	if commit, notes := branch(true); commit != w.tip("platform/base") || len(notes) != 0 || w.copy("base") != before {
		t.Error("`capture --check` writes something:", commit, notes, w.copy("base"))
	}
	if commit, notes := branch(false); commit != w.tip("platform/base") || len(notes) != 0 || w.copy("base").Commit != commit {
		t.Error(commit, notes, w.copy("base"))
	}

	// Somebody writes the history again. Then the copies are damaged.
	good := w.copy("base")
	base := w.path("git/platform/base.git")
	buildtest.Git(w, base, "update-ref", "refs/heads/main", buildtest.Git(w, base, "commit-tree", "-m", "again", "main^{tree}"))
	if commit, notes := branch(false); commit != w.tip("platform/base") || len(notes) != 1 || notes[0].Code != "copies.refused" || notes[0].Object != unit || w.copy("base") != good {
		t.Error(commit, notes, w.copy("base"))
	}
	buildtest.Git(w, base, "update-ref", "refs/heads/main", good.Commit)
	w.capture("base", "platform/base")
	w.input()
	w.must(os.WriteFile(w.path("store/contexts", w.name, "copies/state.json"), []byte("{"), 0o600))
	if commit, notes := branch(false); commit != good.Commit || len(notes) != 1 || !strings.Contains(notes[0].Next, "context fetch") {
		t.Error(commit, notes)
	}
	w.must(os.RemoveAll(w.path("store/contexts", w.name, "copies")))
	w.must(os.WriteFile(w.path("store/contexts", w.name, "copies"), nil, 0o600))
	r := w.run(t.Context(), "apply")
	if r.failures() != "" || w.record(later).HandedOver.IsZero() || w.record(unit).State != store.Done {
		t.Error("the platform needs the copies:", r.failures())
	}
	if !slices.ContainsFunc(r.Notes, func(e *fail.Error) bool { return e.Object == unit && strings.Contains(e.Message, "stays as it is: ") }) {
		t.Error("nothing says that the copy did not move:", r.notes())
	}
}

// The server lost the content of a repository. The next push brings the copy back, with what people changed and with the
// history, and the folder of the new run on top. Without a copy that can be read nothing is pushed there.
//
// Proves: COPIES-10, GIT-91, BUILD-14
func TestThePushBringsTheCopyBack(t *testing.T) {
	t.Parallel()
	const later, unit = "AddonBinding/content on KubernetesCluster/hub", "GitRepository/base"
	w := newWorld(t)
	w.input(edit{file: "input-files/addons/content.yaml"})
	w.build()
	w.input()
	w.build(later) // it is not in Git yet
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
	w.fetched(nil)
	copied, bare := w.copy("base").Commit, w.path("git/platform/base.git")
	buildtest.Git(w, bare, "update-ref", "-d", "refs/heads/main")

	state := w.path("store/contexts", w.name, "copies/state.json")
	kept, err := os.ReadFile(state)
	w.must(err)
	w.must(os.WriteFile(state, []byte("{"), 0o600))
	if r := w.run(t.Context(), "apply"); r.code(unit) != "context.damaged" || buildtest.Git(w, bare, "for-each-ref", "refs/heads") != "" {
		t.Error("what people changed is lost, and nothing says it:", r.failures())
	}
	w.must(os.WriteFile(state, kept, 0o600))

	// Every end between the push and the record is brought to its end.
	w.disturb(hurt(unit)...)
	w.walk(func(int) {}, "apply")
	files := w.branch(bare)
	if files["apps/new.yaml"] == "" || files["operator/namespace.yaml"] == "" || w.record(later).HandedOver.IsZero() {
		t.Error("the branch has", slices.Sorted(maps.Keys(files)))
	}
	if history := buildtest.Git(w, bare, "rev-list", "main"); !strings.Contains(history, copied) || w.copy("base").Commit != w.tip("platform/base") {
		t.Error("the history does not go on:", history, copied)
	}
}

// noted gives the notes of a command with a code, by their units.
func (r report) noted(code string) map[string]*fail.Error {
	found := map[string]*fail.Error{}
	for _, note := range r.Notes {
		if note.Code == code {
			found[note.Object] = note
		}
	}
	return found
}

// copied puts the copy of a repository into the input, as `bootwright capture` does after a loss.
func (w *world) copied(name string) {
	w.Helper()
	files, err := w.Store().CopyFiles(w.Context(), w.copy(name).Commit)
	w.must(err)
	folder := w.path("input/gitops-repos", name)
	w.must(os.RemoveAll(folder))
	w.must(os.CopyFS(folder, files))
	w.must(w.Store().InputHas(w.Context(), name, w.copy(name).Commit))
}

// The records of a repository and of a run are forgotten, and people had changed the content. Nothing is built from the
// old folder, neither the repository nor a run of it.
//
// Proves: COPIES-8, COPIES-10, BUILD-2, GIT-91
func TestNothingTakesBackWhatPeopleChanged(t *testing.T) {
	t.Parallel()
	const unit, run, engine = "GitRepository/shared", "AddonBinding/consumer on KubernetesCluster/west", "GitOpsEngine/engine on KubernetesCluster/west"
	w := newWorld(t)
	w.build()
	refused := func(command string, units ...string) {
		t.Helper()
		w.fresh("effects")
		r := w.run(t.Context(), command, units...)
		if r.Code != "git.behind" || !strings.Contains(r.Error, unit) || !strings.Contains(r.Error, "gitops-repos/shared/") || len(r.Outcomes) > 0 || len(w.fresh("effects")) > 0 {
			t.Errorf("`%s` of %v: %s", command, units, r.failures())
		}
	}

	// The command was killed between the push and the record, and the timer has fetched since. That is our own commit.
	w.works("destroy", run, engine)
	record := w.record(unit)
	pushed := record.Outputs["commit"]
	record.State = store.Working
	delete(record.Outputs, "commit")
	w.Write(func(writer *store.Writer) error { return writer.Put(record) })
	if r := w.run(t.Context(), "plan"); r.Error != "" || w.copy("shared").Commit != pushed {
		t.Error("nobody else changed anything:", r.failures())
	}

	// People change the branch, and the timer fetches it, after `apply` has looked.
	builder, end, err := w.open("apply")
	w.must(err)
	work, err := look(t.Context(), builder)
	w.must(err)
	w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 1\n"})
	w.fetched(nil)
	var late report
	late.Outcomes, err = builder.Apply(t.Context(), work)
	end()
	w.must(err)
	if late.code(unit) != "git.behind" || late.code(run) != "git.behind" || w.tip("teams/shared") != w.copy("shared").Commit {
		t.Error("it builds from the old folder:", late.failures())
	}
	refused("plan")

	w.works("destroy", unit, run, engine)
	refused("plan")
	refused("apply")
	refused("apply", unit)
	refused("apply", run) // it does not name the repository, but would install the old content
	if r := w.run(t.Context(), "plan", "Machine/tools-01"); r.Error != "" {
		t.Error("what does not use the repository waits for it:", r.failures())
	}

	// The operator brings the content back. The server has another history now, and the message says what helps.
	copied, bare := w.copy("shared").Commit, w.path("git/teams/shared.git")
	buildtest.Git(w, bare, "update-ref", "refs/heads/main", buildtest.Git(w, bare, "commit-tree", "-m", "theirs", "main~1^{tree}"))
	w.copied("shared")
	w.input()
	r := w.run(t.Context(), "apply")
	at := slices.IndexFunc(r.Outcomes, func(o Outcome) bool { return o.Unit == unit })
	if e := r.Outcomes[at].Err; e == nil || e.Code != "handover.not-empty" || !strings.Contains(e.Next, "delete the branch on the server") ||
		!strings.Contains(e.Next, "`"+w.Store().OnCopies("tag -d shared")+"`") {
		t.Error("the operator does not know what to do:", r.failures(), e)
	}
	buildtest.Git(w, bare, "update-ref", "-d", "refs/heads/main")
	w.build()
	if w.tip("teams/shared") != copied || w.record(run).HandedOver.IsZero() {
		t.Errorf("the branch is at %s, and the copy was at %s", w.tip("teams/shared"), copied)
	}
	w.fresh("requests")
	w.build()
	if calls := w.fresh("requests"); len(calls) > 0 {
		t.Error("a second `apply` makes calls:", calls)
	}
}

// People commit, and then the repository gets its push again, which has nothing to add. So the record takes their commit
// as the last one of the branch, but the input still lacks it. The same holds when the push brings the copy back.
//
// Proves: COPIES-8, COPIES-9, GIT-89, GIT-91
func TestACommitOfPeopleStaysTheirs(t *testing.T) {
	t.Parallel()
	const unit, run, engine = "GitRepository/shared", "AddonBinding/consumer on KubernetesCluster/west", "GitOpsEngine/engine on KubernetesCluster/west"
	w := newWorld(t)
	w.build()
	w.works("destroy", run, engine)
	for name, before := range map[string]func(){
		"the branch":        func() {},
		"the copy put back": func() { buildtest.Git(w, w.path("git/teams/shared.git"), "update-ref", "-d", "refs/heads/main") },
	} {
		w.people("teams/shared", map[string]string{"apps/new.yaml": name + "\n"})
		w.fetched(nil)
		known, theirs := w.copy("shared").Input, w.copy("shared").Commit
		before()
		record := w.record(unit)
		record.State = store.Working // `apply` was killed
		w.Write(func(writer *store.Writer) error { return writer.Put(record) })
		w.build(unit)
		w.fetched(nil)
		if w.tip("teams/shared") != theirs || w.record(unit).Outputs["commit"] != theirs || w.copy("shared").Input != known {
			t.Errorf("%s: the input lacks %s, and the copy says %+v", name, theirs, w.copy("shared"))
		}
		w.refused("git.behind", "apply", run)
	}
	w.forget(unit)
	w.refused("git.behind", "plan", unit)
	w.copied("shared")
	w.input()
	w.build()
}

// A run that is built again compares the branch with the record. When the server is silent, the copy says what is there.
//
// Proves: GIT-89, GIT-91, BUILD-2
func TestTheCopyStandsForASilentServer(t *testing.T) {
	t.Parallel()
	const run, engine = "AddonBinding/consumer on KubernetesCluster/west", "GitOpsEngine/engine on KubernetesCluster/west"
	w := newWorld(t)
	w.build()
	again := func() { t.Helper(); w.works("destroy", run, engine) }
	plain := w.Web.Config.Handler
	silent := func(is bool) {
		w.Web.Config.Handler = plain
		if is {
			w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "teams/shared.git") {
					http.Error(answer, "it does not answer", http.StatusServiceUnavailable)
					return
				}
				plain.ServeHTTP(answer, r)
			})
		}
	}
	again()
	silent(true)
	r := w.run(t.Context(), "plan")
	note := r.noted("git.refused")["GitRepository/shared"]
	if note == nil || !strings.Contains(note.Message, "the copy of "+w.copy("shared").Fetched.Format(time.RFC3339)) || len(r.noted("git.behind")) != 0 {
		t.Error("nothing says that the copy stands for the branch:", r.Error, r.notes())
	}
	if r := w.run(t.Context(), "apply", run); r.failures() != "" || r.noted("git.refused")["GitRepository/shared"] == nil {
		t.Error("nobody moved the branch:", r.failures(), r.notes())
	}

	silent(false)
	w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 1\n"})
	w.fetched(nil)
	for _, is := range []bool{true, false} {
		again()
		silent(is)
		if r := w.run(t.Context(), "plan"); r.Error != "" || r.noted("git.behind")[run] == nil {
			t.Error("`plan` does not say that the branch moved:", is, r.failures(), r.notes())
		}
		w.refused("git.behind", "apply", run)
	}
	w.capture("shared", "teams/shared")
	w.input()
	silent(true)
	if r := w.run(t.Context(), "apply", run); r.failures() != "" {
		t.Error("the operator has captured it:", r.failures())
	}

	// The branch is gone, and so is what somebody else could have put there.
	silent(false)
	again()
	bare := w.path("git/teams/shared.git")
	buildtest.Git(w, bare, "update-ref", "-d", "refs/heads/main")
	r = w.run(t.Context(), "plan")
	if note := r.noted("copies.refused")["GitRepository/shared"]; note == nil || !strings.Contains(note.Message, "takes the place") || len(r.noted("git.behind")) != 0 {
		t.Error("the server has no branch, and `plan` says that somebody moved it:", r.Error, r.notes())
	}
	copied := w.copy("shared").Commit
	if r := w.run(t.Context(), "apply", run); r.failures() != "" {
		t.Error("the copy does not stand for the branch:", r.failures())
	}
	if w.build(); w.tip("teams/shared") != copied || w.record(run).HandedOver.IsZero() {
		t.Error("the push does not bring the copy back:", w.tip("teams/shared"), copied)
	}

	// Without a copy nobody has the content of the other runs, and a push would only have this one.
	again()
	buildtest.Git(w, bare, "update-ref", "-d", "refs/heads/main")
	w.uncopied()
	w.works("apply", run)
	r = w.run(t.Context(), "apply")
	if at := slices.IndexFunc(r.Outcomes, func(o Outcome) bool { return o.Unit == "GitRepository/shared" }); r.code("GitRepository/shared") != "git.refused" ||
		!strings.Contains(r.Outcomes[at].Err.Next, "`bootwright forget --name GitRepository/shared`") {
		t.Error("it makes a branch without the old content:", r.failures())
	}
	w.forget("GitRepository/shared")
	if w.build(); w.record(run).HandedOver.IsZero() {
		t.Error("`forget` and `apply` do not help")
	}
}

// A person or a restore put the branch back. The copy is newer, so nothing is built from the input and nothing is pushed on
// top, until a person has said which one is right. The timer can fetch at every moment, and makes no server look old.
//
// Proves: GIT-89, GIT-91, COPIES-8
func TestAServerFromAnOldBackup(t *testing.T) {
	t.Parallel()
	const later, unit, shared = "AddonBinding/content on KubernetesCluster/hub", "GitRepository/base", "GitRepository/shared"
	const run, engine = "AddonBinding/consumer on KubernetesCluster/west", "GitOpsEngine/engine on KubernetesCluster/west"
	w := newWorld(t)
	w.input(edit{file: "input-files/addons/content.yaml"})
	w.build()
	bare := w.path("git/platform/base.git")
	old := w.tip("platform/base")
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
	w.fetched(nil)
	w.capture("base", "platform/base")
	w.input()
	copied := w.copy("base").Commit
	restore := func() { buildtest.Git(w, bare, "update-ref", "refs/heads/main", old) }
	// commands gives the two that the message shows, as this test can run them.
	commands := func(e *fail.Error) (push, drop []string) {
		t.Helper()
		if e == nil {
			t.Fatal("nothing says that the server is older")
		}
		parts := strings.Split(e.Next, "`")
		if len(parts) != 11 || !strings.HasPrefix(parts[1], "sudo git ") || !strings.HasPrefix(parts[3], "sudo git ") || parts[5] != "bootwright capture" || !strings.HasPrefix(parts[7], "-c http.sslCAInfo=") {
			t.Fatal(e.Next)
		}
		push, drop = strings.Fields(parts[1])[2:], strings.Fields(parts[3])[2:]
		for i, one := range push {
			if strings.HasPrefix(one, "https://127.0.0.1:") && strings.HasSuffix(one, "/platform/base.git") {
				push[i] = bare
			}
		}
		return push, drop
	}

	restore()
	r := w.run(t.Context(), "plan", later)
	push, drop := commands(r.noted("git.behind")[later])
	if r.Error != "" || !slices.Contains(push, bare) {
		t.Error("`plan`:", r.failures(), push)
	}
	w.refused("git.behind", "apply", later)

	// It happens after the run was built, and before its push.
	buildtest.Git(w, bare, "update-ref", "refs/heads/main", copied)
	w.build(later)
	restore()
	r = w.run(t.Context(), "apply")
	if r.code(unit) != "git.behind" || buildtest.Git(w, bare, "rev-parse", "main") != old || w.copy("base").Commit != copied {
		t.Error("it pushes on top of the old branch:", r.failures())
	}
	buildtest.Git(w, w.path(), push...) // the copy is right
	if w.build(); w.record(later).HandedOver.IsZero() || w.branch(bare)["apps/new.yaml"] == "" {
		t.Error("the copy was pushed, and `apply` does not go on:", w.record(later))
	}

	// The server is right.
	restore()
	w.works("destroy", probeOnWest, engine)
	w.refused("git.behind", "apply", probeOnWest)
	buildtest.Git(w, w.path(), drop...)
	if w.build(); w.branch(bare)["apps/new.yaml"] != "" || w.copy("base").Commit != w.tip("platform/base") {
		t.Error("the server is right, and `apply` brings the copy back:", w.copy("base"))
	}

	// The same without a record.
	w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 1\n"})
	w.fetched(nil)
	w.capture("shared", "teams/shared")
	w.input()
	w.works("destroy", run, engine)
	w.forget(shared)
	theirs := w.path("git/teams/shared.git")
	buildtest.Git(w, theirs, "update-ref", "refs/heads/main", "main~1")
	if r := w.run(t.Context(), "plan"); r.Code != "git.behind" || !strings.Contains(r.Error, "restored from a backup") {
		t.Error("`plan` without a record:", r.failures())
	}
	// `sudo` drops the variables for the proxy, so the push needs it as an option. Its password never shows.
	b, end, err := w.open("plan")
	w.must(err)
	s, err := present(t.Context(), b)
	w.must(err)
	b.Calls.Proxy = call.Proxy{HTTPS: "http://a&b:hidden@proxy.example.test:3128"}
	of := b.try(s, plan.Find(s.model, shared))
	newer, copies, _ := of.copyOf(t.Context(), "shared")
	next := fail.All(of.restored(t.Context(), of.Object, newer, copies, w.tip("teams/shared")))[0].Next
	if !strings.Contains(next, "`-c http.proxy='http://a&b@proxy.example.test:3128'`") || strings.Contains(next, "hidden") {
		t.Error("through a proxy:", next)
	}
	b.Calls.Proxy.Exceptions = "localhost"
	if next = fail.All(of.restored(t.Context(), of.Object, newer, copies, w.tip("teams/shared")))[0].Next; strings.Contains(next, "http.proxy") {
		t.Error("without a proxy on the way:", next)
	}
	end()
	buildtest.Git(w, theirs, "update-ref", "refs/heads/main", w.copy("shared").Commit)
	w.build()

	// People push, and the timer fetches it, right after the server has answered the comparison.
	w.works("destroy", run, engine)
	plain := w.Web.Config.Handler
	var answers atomic.Int64
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		plain.ServeHTTP(answer, r)
		if strings.HasSuffix(r.URL.Path, "teams/shared.git/git-upload-pack") && answers.Add(1) == 3 { // two for where the branch is
			w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 2\n"})
			w.fetched(nil)
		}
	})
	r = w.run(t.Context(), "plan", run)
	if answers.Load() < 4 || r.Error != "" || len(r.noted("git.behind")) > 0 || w.copy("shared").Commit != w.tip("teams/shared") {
		t.Error("a fetch in between makes the server look old:", answers.Load(), r.failures(), r.notes())
	}
}

// Only the records are gone, and the server still stands. So it is asked once more, and a person who was faster than the
// timer is seen. A server that this command has still to build is not asked.
//
// Proves: COPIES-1, COPIES-7, COPIES-8
func TestTheServerIsAskedWithoutARecord(t *testing.T) {
	t.Parallel()
	const base, shared = "GitRepository/base", "GitRepository/shared"
	w := newWorld(t)
	w.build()
	w.forget(shared)
	w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 1\n"})
	before := w.copy("shared")
	b, end, err := w.open("capture")
	w.must(err)
	b.Check = true
	s, err := present(t.Context(), b)
	w.must(err)
	found, err := b.Branch(t.Context(), s.model, plan.Find(s.model, shared))
	w.must(err)
	if end(); found.Commit != w.tip("teams/shared") || !found.New || !found.News || found.Copied == nil || found.Copied.Commit != found.Commit || w.copy("shared") != before {
		t.Errorf("`capture --check` finds %+v, and the copy is %+v", found, w.copy("shared"))
	}
	for _, command := range []string{"plan", "apply"} {
		if r := w.run(t.Context(), command); r.Code != "git.behind" || !strings.Contains(r.Error, "apps/new.yaml") || w.copy("shared").Commit != w.tip("teams/shared") {
			t.Errorf("`%s` does not see what people pushed: %s", command, r.failures())
		}
	}
	w.copied("shared")
	w.input()
	var asked atomic.Int64
	plain := w.Web.Config.Handler
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Error(answer, "it does not answer", http.StatusServiceUnavailable)
	})
	r := w.run(t.Context(), "plan")
	if note := r.noted("git.refused")[shared]; r.Error != "" || note == nil || !strings.Contains(note.Message, "takes the place") {
		t.Error("the copy does not stand for the server:", r.failures(), r.notes())
	}
	w.Web.Config.Handler = plain
	w.build()

	// The login of a project goes with its record. So people are only seen as soon as the project has a new one.
	w.forget(base)
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
	if r := w.run(t.Context(), "apply"); r.code(base) != "git.behind" || w.copy("base").Commit != w.tip("platform/base") {
		t.Error("it pushes on top of what people changed:", r.failures(), w.copy("base"))
	}
	w.copied("base")
	w.input()
	w.build()

	for unit, state := range map[string]string{"GitServer/forge": store.Failed, base: store.Working} {
		r := w.record(unit)
		if r.State, r.Error = state, nil; state == store.Failed {
			r.Error = &store.Failure{Code: "demo.failed", Message: "It failed."}
		}
		delete(r.Outputs, "commit")
		w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	}
	asked.Store(0)
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/platform/base.git") {
			asked.Add(1)
		}
		plain.ServeHTTP(answer, r)
	})
	if r := w.run(t.Context(), "plan"); r.Error != "" || asked.Load() > 0 {
		t.Errorf("a server that is not built yet gets %d requests: %s", asked.Load(), r.failures())
	}
}

// Another unit of the same `apply` pushes right after a run began to look at the branch. That is no change of people.
//
// Proves: GIT-89
func TestAPushWhileARunLooks(t *testing.T) {
	t.Parallel()
	const unit = "GitRepository/shared"
	w := newWorld(t)
	w.build()
	b, end, err := w.open("apply")
	w.must(err)
	defer end()
	s, err := present(t.Context(), b)
	w.must(err)
	one, plain := b.try(s, plan.Find(s.model, unit)), w.Web.Config.Handler
	var once sync.Once
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 1\n"})
			w.must(one.change(unit, func(r *store.Record) {
				r.Outputs["commits"] = append(slices.Clone(r.Outputs["commits"].([]any)), w.tip("teams/shared"))
			}))
		})
		plain.ServeHTTP(answer, r)
	})
	if _, err := one.behind(t.Context(), one.Object); err != nil {
		t.Error("it takes a push of this command for one of people:", err)
	}
}

// The operator has copied by hand what people changed. The first push then dies at each of its steps, and what Bootwright
// pushed itself is no change of people. A fetch of the timer can also be faster than this push.
//
// Proves: COPIES-8, COPIES-9, COPIES-10, GIT-91
func TestTheInputHasItByHand(t *testing.T) {
	t.Parallel()
	const unit, engine = "GitRepository/shared", "GitOpsEngine/engine on KubernetesCluster/west"
	w := newWorld(t)
	w.input(edit{file: "input-files/addons/consumer.yaml"})
	w.build()
	people := func(text string) {
		t.Helper()
		w.people("teams/shared", map[string]string{"apps/new.yaml": text})
		w.fetched(nil)
	}
	people("a: 1\n")
	w.works("destroy", unit)
	files, err := w.Store().CopyFiles(t.Context(), w.copy("shared").Commit)
	w.must(err)
	folder := w.path("input/gitops-repos/shared")
	w.must(os.MkdirAll(folder+"/apps", 0o755))
	w.must(os.WriteFile(folder+"/apps/new.yaml", []byte("a: 0\n"), 0o644))
	w.input() // the consumer is new
	if r := w.run(t.Context(), "plan"); r.Code != "git.behind" {
		t.Fatal("the folder is not the content of the copy yet:", r.failures())
	}
	w.must(os.RemoveAll(folder))
	w.must(os.CopyFS(folder, files))
	w.input()
	w.disturb(hurt(unit)...)
	state, saved := w.path("store/contexts", w.name, "copies/state.json"), []byte(nil)
	w.walk(func(int) {
		if w.record(unit).Outputs["commit"] == nil {
			saved, err = os.ReadFile(state)
			w.must(err)
		}
	}, "apply")
	w.disturb()
	if one := w.copy("shared"); one.Input != one.Commit || one.Commit != w.tip("teams/shared") || w.branch(w.path("git/teams/shared.git"))["apps/new.yaml"] == "" {
		t.Errorf("the copy is %+v, and the server is at %s", one, w.tip("teams/shared"))
	}
	r := w.record(unit) // the push arrived, and the command died before it could note that
	r.State = store.Working
	delete(r.Outputs, "commit")
	w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	w.must(os.WriteFile(state, saved, 0o600))
	if again := w.run(t.Context(), "plan"); again.Error != "" {
		t.Error("it takes its own push for a change of people:", again.failures())
	}
	w.build()

	// `destroy` was cut in the middle of a run. It does not stand any more, so its old folder goes.
	r = w.record(consumerOnWest)
	r.State, r.Offered, r.HandedOver, r.Error = store.Failed, true, time.Time{}, &store.Failure{Code: "demo.failed", Message: "It failed."}
	w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	w.must(os.RemoveAll(folder + "/consumer"))
	w.forget(unit)
	w.input()
	w.works("apply", unit)
	for name := range w.branch(w.path("git/teams/shared.git")) {
		if strings.HasPrefix(name, "consumer/") {
			t.Errorf("%s stays", name)
		}
	}
	w.build()

	// People push and the timer fetches it, after the last look at the copy.
	w.works("destroy", consumerOnWest, engine)
	r = w.record(unit)
	r.State, r.Outputs = store.Working, in{"commits": []any{strings.Repeat("1", 40)}} // the push of a first try never arrived
	w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	b, end, err := w.open("apply")
	w.must(err)
	defer end()
	work, err := look(t.Context(), b)
	w.must(err)
	one := b.try(work.source, plan.Find(work.source.model, unit))
	copied, stands, err := one.first(t.Context())
	w.must(err)
	people("a: 2\n")
	last := w.tip("teams/shared")
	if _, err = one.push(t.Context(), one.Object, handover.Push{Copy: copied, Stands: stands}); fail.Code(err) != "git.behind" || w.tip("teams/shared") != last {
		t.Error("it takes back what people have just pushed:", err)
	}
}

// The whole platform is removed, and the operator wants it once more with another value and without one run. Nobody has
// changed anything in Git, so nothing asks for `capture`. The command dies at each step of the new pushes.
//
// Proves: COPIES-8, COPIES-9, COPIES-10, GIT-90, GIT-91, GIT-93, BUILD-14
func TestAnotherValueAfterDestroy(t *testing.T) {
	t.Parallel()
	edits := []edit{{file: "input-files/addons/consumer.yaml"},
		{"input-files/addons/probe.yaml", "    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n", "    values:\n      class: slow\n"}}
	fresh := newWorld(t)
	fresh.input(edits...)
	fresh.build()
	w := newWorld(t)
	w.build()
	projects, before := []string{"platform/base", "platform/engines", "teams/shared"}, map[string]string{}
	for _, project := range projects {
		before[project] = w.tip(project)
	}
	if len(w.branch(w.path("git/teams/shared.git"))) == 0 {
		t.Fatal("the removed run has no content")
	}
	w.works("destroy")
	replaced := func() map[string]*fail.Error {
		t.Helper()
		r := w.run(t.Context(), "plan")
		if r.Error != "" {
			t.Fatal(r.Error)
		}
		return r.noted("copies.replaced")
	}
	if notes := replaced(); len(notes) > 0 { // everything comes back as it was
		t.Error("nothing differs, and `plan` says", notes)
	}
	w.input(edits...)
	if notes := replaced(); len(notes) != 2 || !slices.Equal(notes["GitRepository/shared"].Detail, []string{"takes away `consumer/`"}) ||
		!slices.Equal(notes["GitRepository/engines"].Detail, []string{"takes away `clusters/west/consumer-place.yaml`"}) {
		t.Error("`plan` does not say that the content of the removed run goes:", notes)
	}
	w.disturb(hurt("GitRepository/base", "GitRepository/engines", "GitRepository/shared")...)
	w.walk(func(int) {}, "apply")
	points := strings.Join(w.lines("disturbed"), "\n")
	if strings.Count(points, "kill after write: GitRepository/") < 6 {
		t.Error("it was not killed at the pushes:", points)
	}
	w.disturb()
	if class := kube.Text(w.APIs["west"].Get(kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "probe", Name: "settings"}), "data.class"); class != "slow" {
		t.Errorf("the class is %q", class)
	}
	w.same(w.state(), fresh.state())
	for name, project := range map[string]string{"base": projects[0], "engines": projects[1], "shared": projects[2]} {
		bare := w.path("git", project+".git")
		is, want := w.branch(bare), fresh.branch(fresh.path("git", project+".git"))
		for file, text := range want { // each world has its own port
			want[file] = strings.ReplaceAll(text, fresh.Web.URL[strings.LastIndex(fresh.Web.URL, ":"):], w.Web.URL[strings.LastIndex(w.Web.URL, ":"):])
		}
		if !maps.Equal(is, want) {
			t.Errorf("%s has %q\nand not %q", project, is, want)
		}
		if history := buildtest.Git(w, bare, "rev-list", "main"); !strings.Contains(history, before[project]) {
			t.Errorf("the history of %s does not go on from %s: %s", project, before[project], history)
		}
		if one := w.copy(name); one.Commit != w.tip(project) || one.Input != one.Commit {
			t.Errorf("the copy of %s does not know what the input has: %+v", name, one)
		}
	}
	w.fresh("requests")
	if w.build(); len(w.lines("requests")) > 0 {
		t.Error("a second `apply` makes calls:", w.lines("requests"))
	}
}

// A cluster stands with a run that the input does not declare any more, and the cluster with the Git server was lost. The
// new branch would have nothing of this run.
//
// Proves: COPIES-8
func TestARunThatNobodyDeclares(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.input(onOther)
	w.build()
	w.input(onOther, edit{file: "input-files/addons/consumer.yaml"})
	if r := w.run(t.Context(), "plan"); r.Error != "" {
		t.Error("its repository stands:", r.failures())
	}
	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
	w.forget("Machine/hub-01")
	for _, command := range []string{"plan", "apply"} { // its content is in `shared`, and its engine file in `engines`
		r := w.run(t.Context(), command)
		if r.Code != "build.undeclared" || !strings.Contains(r.Error, consumerOnWest) || !strings.Contains(r.Error, "GitRepository/engines") || strings.Contains(r.Error, "GitRepository/shared") {
			t.Errorf("`%s` builds a branch without it: %s", command, r.failures())
		}
	}
	w.forget(consumerOnWest)
	w.build()
	if files := w.branch(w.path("git/platform/engines.git")); slices.ContainsFunc(slices.Collect(maps.Keys(files)), func(name string) bool { return strings.Contains(name, "consumer") }) {
		t.Errorf("the engine files are %q", slices.Sorted(maps.Keys(files)))
	}
}

// The server refuses a push. The commit is in the record and never arrives, and the next good push takes it out.
//
// Proves: GIT-91, COPIES-7
func TestAPushThatNeverArrives(t *testing.T) {
	t.Parallel()
	const unit = "GitRepository/shared"
	w := newWorld(t)
	w.input(edit{file: "input-files/addons/consumer.yaml"})
	w.build()
	first, bare := w.tip("teams/shared"), w.path("git/teams/shared.git")
	w.input()
	w.must(os.WriteFile(bare+"/hooks/pre-receive", []byte("#!/bin/sh\nexit 1\n"), 0o755))
	if r := w.run(t.Context(), "apply"); r.code(unit) != "git.refused" || len(Pushed(w.record(unit))) < 2 {
		t.Fatal("the server refuses the push:", r.failures(), w.record(unit).Outputs)
	}
	w.must(os.Remove(bare + "/hooks/pre-receive"))
	w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 1\n"})
	w.capture("shared", "teams/shared")
	w.input()
	if w.build(); w.record(consumerOnWest).HandedOver.IsZero() {
		t.Error("it is not handed over")
	}
	history := strings.Fields(buildtest.Git(w, bare, "rev-list", "main"))
	for _, commit := range Pushed(w.record(unit)) {
		if !slices.Contains(history, commit) {
			t.Errorf("the record still has %s, and the history is %q", commit, history)
		}
	}
	if pushed := Pushed(w.record(unit)); !slices.Contains(pushed, first) || !slices.Contains(pushed, history[1]) {
		t.Errorf("the record has only %q of %q", pushed, history)
	}
}

// `destroy` takes the Git server away. Before the question and before the login goes, it fetches what people pushed. Only
// what it cannot get is lost.
//
// Proves: GIT-97, SAFETY-88
func TestDestroyFetchesOnceMore(t *testing.T) {
	t.Parallel()
	const server = "GitServer/forge"
	w := newWorld(t)
	w.build()
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
	looks := func(units ...string) (loses []string, b *Builder, gone []*plan.Removal, end func()) {
		t.Helper()
		b, end, err := w.open("destroy")
		w.must(err)
		gone, err = b.LookAway(t.Context(), append(units, server))
		w.must(err)
		for _, g := range gone {
			for _, line := range g.Loses {
				if strings.HasPrefix(line, "GitRepository/") {
					loses = append(loses, line)
				}
			}
		}
		return loses, b, gone, end
	}
	loses, _, _, end := looks()
	if end(); len(loses) > 0 || w.copy("base").Commit != w.tip("platform/base") {
		t.Errorf("the copy is at %+v, and this would be lost: %q", w.copy("base"), loses)
	}

	base, plain := w.path("git/platform/base.git"), w.Web.Config.Handler

	// The server of others stays, and the timer goes with the record. So the copy moves, but nothing is lost without that.
	const others, shared = "GitServer/outside", "GitRepository/shared"
	w.people("teams/shared", map[string]string{"apps/new.yaml": "a: 1\n"})
	loses, _, _, end = looks(others, shared)
	if end(); len(loses) > 0 || w.copy("shared").Commit != w.tip("teams/shared") {
		t.Errorf("the copy is at %+v, and this would be lost: %q", w.copy("shared"), loses)
	}
	w.Web.Config.Handler = http.NotFoundHandler()
	loses, _, _, end = looks(others, shared)
	if end(); slices.ContainsFunc(loses, func(one string) bool { return strings.HasPrefix(one, shared) }) {
		t.Errorf("the server of others does not go, and this would be lost: %q", loses)
	}
	w.Web.Config.Handler = plain

	// Somebody writes the history of one again, one answers no more, and one is older than its copy.
	good := w.tip("platform/base")
	buildtest.Git(w, base, "update-ref", "refs/heads/main", buildtest.Git(w, base, "commit-tree", "-m", "again", "main~1^{tree}"))
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "platform/engines.git") {
			http.Error(answer, "it does not answer", http.StatusServiceUnavailable)
			return
		}
		plain.ServeHTTP(answer, r)
	})
	loses, _, _, end = looks()
	if end(); len(loses) != 2 || !strings.Contains(strings.Join(loses, "\n"), "GitRepository/base: ") || !strings.Contains(strings.Join(loses, "\n"), "GitRepository/engines: ") {
		t.Errorf("this would be lost: %q", loses)
	}
	buildtest.Git(w, base, "update-ref", "refs/heads/main", good+"~1")
	w.Web.Config.Handler = plain
	loses, b, gone, end := looks()
	if len(loses) > 0 {
		t.Errorf("the copy has more than the server, and this would be lost: %q", loses)
	}

	// People go on while the question waits, and then the server is silent.
	buildtest.Git(w, base, "update-ref", "refs/heads/main", good)
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 2\n"})
	w.Web.Config.Handler = http.NotFoundHandler()
	outcomes, err := b.Destroy(t.Context(), gone)
	w.must(err)
	if end(); !slices.ContainsFunc(outcomes, func(o Outcome) bool {
		return o.Unit == "GitRepository/base" && o.Err != nil && o.Err.Code == "safety.no-consent"
	}) ||
		w.record("GitRepository/base").State != store.Done || w.record(server).State != store.Done {
		t.Errorf("more is lost than the question said: %+v", outcomes)
	}
	w.Web.Config.Handler = plain
	_, b, gone, end = looks()
	defer end()
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 3\n"})
	last := w.tip("platform/base")
	outcomes, err = b.Destroy(t.Context(), gone)
	w.must(err)
	for _, o := range outcomes {
		if o.Err != nil {
			t.Error(o.Err)
		}
	}
	if w.copy("base").Commit != last || w.record("GitRepository/base").State != "" {
		t.Errorf("the last change of the people is lost: %+v, not %s", w.copy("base"), last)
	}
}

// A fetch that waits for the server meets every other command, and a second fetch.
//
// Proves: COPIES-3, CONTROLLER-82
func TestFetchAndOtherCommandsDoNotMeet(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})

	arrived, goOn, plain := make(chan bool), make(chan bool), w.Web.Config.Handler
	var hold atomic.Bool
	hold.Store(true)
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		if _, _, login := r.BasicAuth(); login && strings.Contains(r.URL.Path, "platform/base.git") && hold.CompareAndSwap(true, false) {
			arrived <- true
			<-goOn
		}
		plain.ServeHTTP(answer, r)
	})
	first := make(chan report)
	go func() { first <- w.fetch(t.Context(), "context fetch") }()
	<-arrived
	if files := w.private(); len(files) == 0 || len(w.loaded()) == 0 || slices.ContainsFunc(files, func(file string) bool { return filepath.Base(file) != "read" }) {
		t.Error("only the login may be in memory:", files, w.loaded())
	}
	b, end, err := w.open("apply") // it empties the private folder, and has the lock of the context
	w.must(err)
	w.fetched(nil)
	if w.copy("base").Commit != w.tip("platform/base") {
		t.Error("the second fetch waits for the first one, or for the command")
	}
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 2\n"})
	goOn <- true
	if r := <-first; r.Error != "" || len(r.Notes) != 0 {
		t.Error("the first fetch lost its login:", r.Error, r.notes())
	}
	if b.Close(); w.copy("base").Commit != w.tip("platform/base") || len(w.private()) != 0 {
		t.Error(w.copy("base"), w.private())
	}
	end()
}

// Proves: COPIES-3, CONTROLLER-82
func TestNoLoginStaysAfterAKill(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	w.people("platform/base", map[string]string{"apps/new.yaml": "a: 1\n"})
	plain := w.Web.Config.Handler
	var kill atomic.Bool
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		if _, _, login := r.BasicAuth(); login && kill.CompareAndSwap(true, false) {
			text, _ := os.ReadFile(w.path("core"))
			pid, _ := strconv.Atoi(string(text))
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		plain.ServeHTTP(answer, r)
	})
	for _, next := range []string{"plan", "context fetch"} {
		kill.Store(true)
		if r := w.begin("context fetch")(); r.Error != "killed" || !slices.ContainsFunc(w.private(), func(file string) bool { return filepath.Base(file) == "read" }) {
			t.Fatal("this test does not see what a killed fetch leaves:", r.Error, w.private())
		}
		if next == "plan" {
			w.run(t.Context(), next)
		} else {
			w.fetched(nil)
		}
		if left := w.private(); len(left) != 0 {
			t.Errorf("after `%s`: %v", next, left)
		}
	}
	if w.copy("base").Commit != w.tip("platform/base") || len(w.loaded()) != 0 {
		t.Error(w.copy("base"), w.loaded())
	}

	// The context is deleted while a fetch waits for the server.
	about := w.Store()
	b, err := New(Settings{Context: about, Command: "context fetch", Calls: &call.Place{Context: w.name, Private: w.path("private"), Large: about.CopiesWork()}})
	w.must(err)
	w.must(w.store().Delete(t.Context(), w.name, about.ID, slices.Sorted(maps.Keys(b.records)), true))
	if _, _, _, err := b.Calls.Room(); err == nil || len(w.private()) != 0 {
		t.Error("the login of a deleted context:", err, w.private())
	}
	if left, err := os.ReadDir(w.path("store/contexts")); err != nil || len(left) != 0 {
		t.Error("the deleted context comes back:", left, err)
	}
}

// The proxy is that of the last `apply` or `capture`, also when the repository is older than the proxy. What the operator
// has not applied yet does not count.
//
// Proves: COPIES-1, NETWORKS-42
func TestFetchTakesTheProxyOfTheInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	proxy := func(address string) {
		w.Input(func(files map[string]string) {
			files["input-files/services/proxy.yaml"] = "apiVersion: bootwright.io/v1alpha1\nkind: Proxy\nmetadata:\n  name: way-out\nspec:\n  httpsProxy: " + address + "\n"
		})
	}
	fetch := func(want string) (behind []string) {
		t.Helper()
		build, err := files()
		w.must(err)
		b, err := New(Settings{Context: w.Store(), Command: "context fetch", Files: build, Calls: &call.Place{Context: w.name, Private: w.path("private"), Large: w.Store().CopiesWork()}})
		w.must(err)
		defer b.Drop()
		notes, err := b.FetchCopies(t.Context(), func(m *input.Model, ring keyring.Ring) (p call.Proxy, authority []byte, err error) {
			if o := m.Object("Proxy", "way-out"); o != nil {
				p.HTTPS = o.Text("spec.httpsProxy")
			}
			if p.HTTPS != want || len(ring) == 0 {
				t.Errorf("the proxy is %q, not %q", p.HTTPS, want)
			}
			return p, nil, nil
		})
		w.must(err)
		for _, note := range notes {
			behind = append(behind, note.Object)
		}
		return behind
	}
	if behind := fetch(""); len(behind) != 0 {
		t.Error(behind)
	}
	proxy("http://127.0.0.1:1")
	if behind := fetch(""); len(behind) != 0 {
		t.Error("nobody applied it yet:", behind)
	}
	w.build()
	proxy("http://127.0.0.1:2")
	if behind := fetch("http://127.0.0.1:1"); !slices.Equal(behind, []string{"GitRepository/shared"}) {
		t.Error("only the server of others is behind the proxy:", behind)
	}
}
