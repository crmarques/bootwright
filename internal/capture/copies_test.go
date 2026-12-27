package capture

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// fetch is `context fetch`, as the timer runs it. It gives the copies by name.
func (w *world) fetch() map[string]store.Copy {
	w.Helper()
	about := w.Store()
	files, err := product()
	w.Must(err)
	b, err := build.New(build.Settings{Context: about, Command: "context fetch", Files: files,
		Calls: &call.Place{Context: string(w.core), Private: w.path("private"), Large: about.CopiesWork()}})
	w.Must(err)
	defer b.Drop()
	notes, err := b.FetchCopies(w.Context(), func(*input.Model, keyring.Ring) (call.Proxy, []byte, error) { return call.Proxy{}, nil, nil })
	if w.Must(err); len(notes) > 0 {
		w.Fatal(notes)
	}
	list, err := about.Copies(w.Context())
	w.Must(err)
	all := map[string]store.Copy{}
	for _, one := range list {
		all[one.Name] = one
	}
	return all
}

func (w *world) theCopy(name string) (found store.Copy) {
	w.Helper()
	list, err := w.Store().Copies(w.Context())
	w.Must(err)
	for _, one := range list {
		if one.Name == name {
			found = one
		}
	}
	return found
}

// inGit gives the files of a project.
func (w *world) inGit(project string) map[string]string {
	w.Helper()
	folder := w.TempDir()
	buildtest.Git(w, folder, "clone", "--quiet", w.path("git", project+".git"), ".")
	w.Must(os.RemoveAll(filepath.Join(folder, ".git")))
	return tree(w, folder)
}

// silent lets the server give no answer about a project.
func (w *world) silent(project string) {
	plain := w.Web.Config.Handler
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, project+".git") {
			http.Error(answer, "it does not answer", http.StatusServiceUnavailable)
			return
		}
		plain.ServeHTTP(answer, r)
	})
	w.Cleanup(func() { w.Web.Config.Handler = plain })
}

// Proves: COPIES-7, COPIES-9, CAPTURE-5
func TestWhatOnlyTheCopyHas(t *testing.T) {
	t.Parallel()
	const unit, file = "GitRepository/shared", "gitops-repos/shared/apps/new.yaml"
	w, restore := builtWorld(t, nil)
	plain := w.Web.Config.Handler
	run := func(name string, test func(t *testing.T, copied store.Copy)) {
		t.Run(name, func(t *testing.T) {
			restore()
			w.Web.Config.Handler = plain
			w.push("teams/shared", func(folder string) { write(w, folder, "apps/new.yaml", "a: 1\n") })
			test(t, w.fetch()["shared"])
		})
	}
	drop := func() { w.Write(func(writer *store.Writer) error { return writer.Drop(unit) }) }
	// taken captures twice, and wants the content of the copy the first time.
	taken := func(t *testing.T, copied store.Copy, silent int) {
		t.Helper()
		for i, change := range []func(){nil, yes, yes} {
			found, err := w.capture(t.Context(), change)
			w.Must(err)
			if len(found.Copies) != 1 || found.Copies[0].Repository != unit || found.Copies[0].Commit != copied.Commit ||
				found.Copies[0].Fetched.Before(copied.Fetched) || silent > 0 && !found.Copies[0].Fetched.Equal(copied.Fetched) {
				t.Errorf("look %d does not say how old the content is: %+v, not %+v", i, found.Copies, copied)
			}
			if found.Writes() != (i < 2) || i < 2 && !slices.Equal(found.Branches[0].Files, []string{"+ apps/new.yaml"}) || len(found.NoAnswer) != silent {
				t.Errorf("look %d finds %+v", i, found)
			}
		}
		if got := tree(t, w.path("input"))[file]; got != "a: 1\n" || w.theCopy("shared").Input != copied.Commit {
			t.Errorf("the input has %q, and the copy says %+v", got, w.theCopy("shared"))
		}
	}
	bare := w.path("git/teams/shared.git")

	run("the server does not answer", func(t *testing.T, copied store.Copy) {
		w.silent("teams/shared")
		taken(t, copied, 1)
		if !slices.Contains(build.Pushed(w.records()[unit]), copied.Commit) {
			t.Error("the next `apply` does not know the commit of the copy")
		}
	})
	run("no record", func(t *testing.T, copied store.Copy) {
		drop()
		taken(t, copied, 0)
		if r, is := w.records()[unit]; is {
			t.Errorf("a capture makes a record: %+v", r)
		}
	})
	run("a try that never came to its push", func(t *testing.T, copied store.Copy) {
		r := w.records()[unit]
		r.State, r.Outputs = store.Working, nil
		w.Write(func(writer *store.Writer) error { return writer.Put(r) })
		taken(t, copied, 0)
		if pushed := build.Pushed(w.records()[unit]); len(pushed) > 0 {
			t.Error("the record says that this try pushed", pushed)
		}
	})
	outputs := func(change func(outputs in)) {
		r := w.records()[unit]
		r.Outputs = maps.Clone(r.Outputs)
		change(r.Outputs)
		w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	}
	run("a push that never arrived", func(t *testing.T, copied store.Copy) {
		w.silent("teams/shared")
		outputs(func(o in) { o["commits"] = append(slices.Clone(o["commits"].([]any)), strings.Repeat("1", 40)) })
		taken(t, copied, 1)
	})
	run("the server goes on without a record", func(t *testing.T, copied store.Copy) {
		drop()
		w.push("teams/shared", func(folder string) { write(w, folder, "apps/other.yaml", "a: 1\n") })
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if now := w.theCopy("shared"); now.Commit == copied.Commit || len(found.Copies) != 1 || found.Copies[0].Commit != now.Commit || len(found.Branches[0].Files) != 2 {
			t.Errorf("it is not asked once more: %+v %+v", found.Copies, found.Branches)
		}
	})
	run("no record, and the server does not answer", func(t *testing.T, copied store.Copy) {
		drop()
		w.silent("teams/shared")
		taken(t, copied, 1)
	})
	byHand := func(t *testing.T, copied store.Copy) { // Proves: COPIES-9
		drop()
		write(w, w.path("input"), file, "a: 1\n")
		for name, text := range w.inGit("teams/shared") {
			write(w, w.path("input"), "gitops-repos/shared/"+name, text)
		}
		w.Commit()
		head := w.Head()
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if !found.Writes() || len(found.Branches[0].Files) > 0 || w.Head() != head || w.theCopy("shared").Input != copied.Commit {
			t.Errorf("nobody notes that the input has it: %+v, %+v", found.Branches, w.theCopy("shared"))
		}
		if found, err = w.capture(t.Context(), nil); err != nil || found.Differs() {
			t.Error("something is left to capture:", err, found.Branches)
		}
	}
	run("the input has it by hand", byHand)
	run("the input has it by hand, and the server does not answer", func(t *testing.T, copied store.Copy) {
		w.silent("teams/shared")
		byHand(t, copied)
	})
	run("the branch is gone", func(t *testing.T, copied store.Copy) { // Proves: GIT-91, COPIES-10
		buildtest.Git(w, bare, "update-ref", "-d", "refs/heads/main")
		taken(t, copied, 0)
		found, err := w.capture(t.Context(), nil)
		w.Must(err)
		w.wantLeft(found, "gone "+unit+" spec.branch")
		if !strings.Contains(found.Left[0].About, "`bootwright forget --name "+unit+"`") {
			t.Errorf("nothing says how the branch comes back: %+v", found.Left)
		}
		w.forget(unit)
		_, err = w.apply(t.Context())
		w.Must(err)
		buildtest.Git(w, bare, "merge-base", "--is-ancestor", copied.Commit, "main")
		if w.inGit("teams/shared")["apps/new.yaml"] != "a: 1\n" {
			t.Error("the content of the copy did not come back")
		}
	})
	run("a server from an old backup", func(t *testing.T, copied store.Copy) { // Proves: GIT-89
		buildtest.Git(w, bare, "update-ref", "refs/heads/main", "main~1")
		input := tree(t, w.path("input"))
		for _, before := range []func(){func() {}, drop} {
			before()
			found, err := w.capture(t.Context(), yes)
			w.Must(err)
			if found.Writes() || len(found.Copies) > 0 || len(found.NoAnswer) != 1 || found.NoAnswer[0].Code != "git.behind" || found.NoAnswer[0].Object != unit {
				t.Fatalf("it takes something from the old branch: %+v", found)
			}
			if next := found.NoAnswer[0].Next; !strings.Contains(next, " push ") || !strings.Contains(next, " tag -d shared`") {
				t.Error("nothing says what to do:", next)
			}
		}
		if !maps.Equal(input, tree(t, w.path("input"))) || w.theCopy("shared").Commit != copied.Commit {
			t.Error("the input or the copy is another one")
		}
	})
	run("a server from an old backup is right, and then it is lost", func(t *testing.T, copied store.Copy) {
		_, err := w.capture(t.Context(), yes)
		w.Must(err)
		outputs(func(o in) { o["commit"] = copied.Commit }) // the last push found it there
		buildtest.Git(w, bare, "update-ref", "refs/heads/main", "main~1")
		buildtest.Git(w, w.path("store/contexts", string(w.core), "copies/repository.git"), "tag", "-d", "shared")
		_, err = w.capture(t.Context(), yes)
		w.Must(err)
		if tree(t, w.path("input"))[file] != "" {
			t.Fatal("the server is right, and the input has more")
		}
		w.push("teams/shared", func(folder string) { write(w, folder, "apps/new.yaml", "a: 1\n") })
		copied = w.fetch()["shared"]
		w.silent("teams/shared")
		taken(t, copied, 1)
	})
	run("the server has another history, and it is right", func(t *testing.T, _ store.Copy) { // Proves: HANDOVER-4
		drop()
		buildtest.Git(w, bare, "update-ref", "refs/heads/main", buildtest.Git(w, bare, "commit-tree", "-m", "theirs", "main~1^{tree}"))
		_, err := w.capture(t.Context(), yes)
		w.Must(err)
		_, err = w.apply(t.Context())
		_, command, found := strings.Cut(everything(err), "delete the copy with `sudo git ")
		if command, _, _ = strings.Cut(command, "`"); !found || !strings.Contains(everything(err), "handover.not-empty") {
			t.Fatal("nothing says how to delete the copy:", everything(err))
		}
		buildtest.Git(w, w.path(), strings.Fields(command)...)
		_, err = w.capture(t.Context(), yes)
		w.Must(err)
		_, err = w.apply(t.Context())
		w.Must(err)
		if history := buildtest.Git(w, bare, "log", "--format=%s", "main"); !strings.HasSuffix(history, "theirs") || w.inGit("teams/shared")["apps/new.yaml"] != "" {
			t.Errorf("the server is right, and its history is %q", history)
		}
	})
	run("the copy is older than the record", func(t *testing.T, _ store.Copy) {
		w.silent("teams/shared")
		nothing := func(answers int) {
			t.Helper()
			found, err := w.capture(t.Context(), yes)
			w.Must(err)
			if len(found.Copies)+len(found.Branches) > 0 || len(found.NoAnswer) != answers {
				t.Errorf("it takes something old: %+v", found)
			}
		}
		outputs(func(o in) { o["commit"] = strings.Repeat("1", 40) })
		nothing(1)
		drop()
		w.Must(w.Store().InputHas(t.Context(), "shared", strings.Repeat("1", 40))) // `capture` took it, and the copy could not move
		nothing(1)
	})
	run("a link", func(t *testing.T, _ store.Copy) { // Proves: CAPTURE-4
		w.push("teams/shared", func(folder string) { w.Must(os.Symlink("new.yaml", filepath.Join(folder, "apps/link"))) })
		w.fetch()
		drop()
		head := w.Head()
		if _, err := w.capture(t.Context(), yes); fail.Code(err) != "capture.invalid" || !strings.Contains(everything(err), "gitops-repos/shared/apps/link") || w.Head() != head {
			t.Error(everything(err))
		}
	})
	run("a damaged copy", func(t *testing.T, _ store.Copy) { // Proves: COPIES-8
		drop()
		w.Must(os.Remove(w.path("store/contexts", string(w.core), "copies/repository.git/HEAD")))
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if len(found.NoAnswer) != 1 || found.NoAnswer[0].Object != unit || found.Writes() {
			t.Errorf("nobody learns that the copy cannot be read: %+v", found)
		}
		things := tree(t, w.path("things"))
		if _, err := w.apply(t.Context()); fail.Code(err) != "context.damaged" || !maps.Equal(things, tree(t, w.path("things"))) {
			t.Error("it builds without a look at the copy:", everything(err))
		}
	})
	run("nothing was ever there", func(t *testing.T, _ store.Copy) {
		drop()
		buildtest.Git(w, w.path("store/contexts", string(w.core), "copies/repository.git"), "tag", "-d", "shared")
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		w.wantLeft(found, "notBuilt "+unit)
		if len(found.Copies) > 0 || found.Writes() || found.Differs() {
			t.Errorf("%+v", found)
		}
	})
}

// forget drops the records of units and of what stands in them, as `bootwright forget` does. It gives what it dropped.
func (w *world) forget(units ...string) (dropped []string) {
	w.Helper()
	w.Must(w.do(w.Context(), "forget", func(o *work) error {
		gone, unknown := plan.Forget(build.Known(w.records()), units, func(commit string) (*input.Model, error) { return o.Former(w.Context(), commit) })
		if len(unknown) > 0 {
			return fmt.Errorf("nobody knows where these stand: %q", unknown)
		}
		for _, g := range gone {
			if err := o.Writer.Drop(g.ID); err != nil {
				return err
			}
			dropped = append(dropped, g.ID)
		}
		return nil
	}))
	return dropped
}

// People change Git, nobody captures it, and the timer fetches it. Then the cluster with the Git server burns down, and
// another cluster survives with its engine, which applies and prunes what the new server gives it.
//
// Proves: COPIES-1, COPIES-7, COPIES-8, COPIES-10, GIT-90, GIT-91, HANDOVER-5, HANDOVER-10
func TestAfterTheLossOfTheGitServer(t *testing.T) {
	t.Parallel()
	const base, engines, engineOnWest = "GitRepository/base", "GitRepository/engines", "GitOpsEngine/engine on KubernetesCluster/west"
	const note, old = "probe/clusters/west/base/note.yaml", "apps/old.yaml"
	w := newWorld(t)
	w.edit("input-files/machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n") // west needs nothing of hub
	write(w, w.path("input"), "gitops-repos/base/"+old, "a: 1\n")
	w.Commit()
	_, err := w.apply(t.Context())
	w.Must(err)
	w.push("platform/base", func(folder string) {
		write(w, folder, note, "of: the people\n")
		w.Must(os.Remove(filepath.Join(folder, old)))
	})
	w.inBranch([3]string{"forge/common/server/server.yaml", "size: small", "size: large"})
	tip := func(project string) string {
		return buildtest.Git(w, w.path("git", project+".git"), "rev-parse", "main")
	}
	before := map[string]string{"base": tip("platform/base"), "engines": tip("platform/engines")}
	copies := w.fetch()
	if copies["base"].Commit != before["base"] || copies["engines"].Commit != before["engines"] {
		t.Fatal(copies)
	}

	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil}) // new hardware
	w.Must(os.RemoveAll(w.path("git/platform")))
	engine := w.records()[engineOnWest]
	lost := w.forget("Machine/hub-01")
	for _, id := range []string{"KubernetesCluster/hub", "GitServer/forge", base, engines} {
		if !slices.Contains(lost, id) {
			t.Fatalf("only %q went", lost)
		}
	}

	known := func() string { // the logins that the engine of west has
		data, err := os.ReadFile(w.path("logins-west"))
		w.Must(err)
		return string(data)
	}
	things, logins := tree(t, w.path("things")), known()
	w.APIs["west"].Writes = nil
	for _, only := range [][]string{nil, {engineOnWest}, {base}} { // the engine that survived must not get the old folder either
		if _, err := w.apply(t.Context(), only...); fail.Code(err) != "git.behind" || !strings.Contains(everything(err), base) {
			t.Fatalf("`apply` of %q builds from the old folder: %s", only, everything(err))
		}
	}
	if !maps.Equal(things, tree(t, w.path("things"))) || logins != known() || len(w.APIs["west"].Writes) > 0 {
		t.Fatal("a refused `apply` changes something:", w.APIs["west"].Writes)
	}

	found, err := w.capture(t.Context(), yes)
	w.Must(err)
	if len(found.Copies) != 2 || found.Copies[0].Commit != before["base"] || found.Copies[1].Commit != before["engines"] {
		t.Errorf("the content came from %+v", found.Copies)
	}
	built, err := w.apply(t.Context())
	w.Must(err)
	for _, id := range lost {
		if !slices.Contains(built, id) {
			t.Error("it does not build", id)
		}
	}
	for name, was := range before { // so at no time the engine of west saw a branch without what people did
		bare := w.path("git/platform/" + name + ".git")
		if changes := buildtest.Git(w, bare, "log", "--format=", "--name-status", "--diff-filter=a", was+"..main"); changes != "" {
			t.Errorf("the new history of %s takes something back: %s", name, changes)
		}
		buildtest.Git(w, bare, "merge-base", "--is-ancestor", was, "main")
	}
	folder := w.TempDir()
	buildtest.Git(w, folder, "clone", "--quiet", w.path("git/platform/base.git"), ".")
	if got := tree(t, folder); got[note] != "of: the people\n" || got[old] != "" || !strings.Contains(got["forge/common/server/server.yaml"], "size: large") {
		t.Errorf("the changes of the people are lost: %q", got)
	}
	server := w.APIs["hub"].Get(kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "forge-system", Name: "server"})
	if server == nil || server["data"].(map[string]any)["size"] != "large" {
		t.Error("the new cluster has the old content:", server)
	}
	if now := w.records()[engineOnWest]; now.State != store.Done || now.Made == engine.Made || logins == known() || len(w.APIs["west"].Writes) > 0 {
		t.Errorf("the engine of west is not connected to the new server, or something of west changes: %+v %q", now, w.APIs["west"].Writes)
	}

	things = tree(t, w.path("things"))
	again, err := w.apply(t.Context())
	w.Must(err)
	if len(again) > 0 || !maps.Equal(things, tree(t, w.path("things"))) {
		t.Errorf("a second apply builds %q", again)
	}
	copies = w.fetch() // nothing is refused: the new server goes on where the old one ended
	if copies["base"].Commit != tip("platform/base") || copies["engines"].Commit != tip("platform/engines") {
		t.Error("the copies do not follow the new server:", copies)
	}
	found, err = w.capture(t.Context(), nil)
	w.Must(err)
	if found.Differs() || len(found.Copies)+len(found.NoAnswer) > 0 {
		t.Errorf("something is left to capture: %+v", found)
	}
}

// The whole platform is removed, and people still change Git: before that without a fetch of the timer, and after it on the
// server of others. The next build takes nothing of it back.
//
// Proves: COPIES-7, COPIES-8, COPIES-9, COPIES-10, GIT-97
func TestPeopleChangeGitWhileThePlatformIsGone(t *testing.T) {
	t.Parallel()
	const base, shared = "GitRepository/base", "GitRepository/shared"
	w, _ := builtWorld(t, withCache)
	w.push("platform/base", func(folder string) { write(w, folder, "apps/new.yaml", "a: 1\n") })
	w.Must(w.destroy(t.Context()))
	if w.theCopy("base").Commit != buildtest.Git(w, w.path("git/platform/base.git"), "rev-parse", "main") {
		t.Fatal("`destroy` does not fetch the last change:", w.theCopy("base"))
	}
	theirs := w.push("teams/shared", func(folder string) { write(w, folder, "apps/new.yaml", "a: 2\n") })
	w.edit(cacheFile, "replicas: 3", "replicas: 4")
	w.Commit()
	things := tree(t, w.path("things"))
	_, err := w.apply(t.Context())
	if text := everything(err); fail.Code(err) != "git.behind" || !strings.Contains(text, base) || !strings.Contains(text, shared) || !maps.Equal(things, tree(t, w.path("things"))) {
		t.Fatal("it builds from the old folders:", text)
	}
	before := map[string]string{"platform/base": w.theCopy("base").Commit, "teams/shared": w.theCopy("shared").Commit}
	if before["teams/shared"] != theirs {
		t.Error("the server was not asked once more")
	}
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	_, err = w.apply(t.Context())
	w.Must(err)
	for project, text := range map[string]string{"platform/base": "a: 1\n", "teams/shared": "a: 2\n"} {
		if got := w.inGit(project)["apps/new.yaml"]; got != text {
			t.Errorf("%s has %q", project, got)
		}
		buildtest.Git(w, w.path("git", project+".git"), "merge-base", "--is-ancestor", before[project], "main")
	}
	if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
		t.Errorf("a second apply builds %q: %v", again, err)
	}
	if found, err := w.capture(t.Context(), nil); err != nil || found.Differs() {
		t.Errorf("something is left to capture: %v, %+v", err, found)
	}
}

// The cluster with the Git server is lost, and the operator wants another version there. The cluster beside it stands, and
// its engine reads the new branch. Its folders are byte for byte those of the copy, whatever the input says of them.
//
// Proves: COPIES-10, GIT-90
func TestASurvivorKeepsItsFolders(t *testing.T) {
	t.Parallel()
	const note = "cache/clusters/west/operator/note.yaml"
	w := newWorld(t)
	w.Input(withCache)
	w.edit("input-files/machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n") // west needs nothing of hub
	w.Commit()
	_, err := w.apply(t.Context())
	w.Must(err)
	w.push("platform/base", func(folder string) { write(w, folder, note, "of: the people\n") })
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	before := map[string]map[string]string{"platform/base": w.inGit("platform/base"), "platform/engines": w.inGit("platform/engines")}
	tips := map[string]string{"platform/base": w.theCopy("base").Commit, "platform/engines": w.theCopy("engines").Commit}

	w.Must(os.RemoveAll(w.path("input/gitops-repos/base/cache"))) // so that the version of the binding counts again
	w.Must(os.RemoveAll(w.path("input/gitops-repos/engines")))
	w.edit(cacheFile, "\n  inputs:\n", "\n  overrides:\n    - targets:\n        names:\n          - hub\n      inputs:\n        values:\n          version: \"4.21\"\n\n  inputs:\n")
	w.Commit()
	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil}) // new hardware
	w.Must(os.RemoveAll(w.path("git/platform")))
	w.forget("Machine/hub-01")
	w.APIs["west"].Writes = nil
	_, err = w.apply(t.Context())
	w.Must(err)

	for project, was := range before {
		now := w.inGit(project)
		for _, files := range []map[string]string{was, now} {
			for name := range files {
				if strings.Contains(name, "clusters/west/") && was[name] != now[name] {
					t.Errorf("%s: %s was %q and is %q", project, name, was[name], now[name])
				}
			}
		}
		buildtest.Git(w, w.path("git", project+".git"), "merge-base", "--is-ancestor", tips[project], "main")
	}
	if now := w.inGit("platform/base"); now[note] == "" || !strings.Contains(now["cache/clusters/hub/operator/inputs.yaml"], "4.21") {
		t.Errorf("Git has %q", now)
	}
	if version := w.Thing("cache/hub")["values"].(in)["version"]; version != "4.21" || w.Thing("cache/west")["values"].(in)["version"] != "4.20" || len(w.APIs["west"].Writes) > 0 {
		t.Errorf("hub has the version %v, and in west changes %q", version, w.APIs["west"].Writes)
	}
}
