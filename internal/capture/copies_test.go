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

// Proves: COPIES-7, CAPTURE-5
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
			if len(found.Copies) != 1 || found.Copies[0].Repository != unit || found.Copies[0].Commit != copied.Commit || !found.Copies[0].Fetched.Equal(copied.Fetched) {
				t.Errorf("look %d does not say how old the content is: %+v, not %+v", i, found.Copies, copied)
			}
			if found.Writes() != (i < 2) || i < 2 && !slices.Equal(found.Branches[0].Files, []string{"+ apps/new.yaml"}) || len(found.NoAnswer) != silent {
				t.Errorf("look %d finds %+v", i, found)
			}
		}
		if got := tree(t, w.path("input"))[file]; got != "a: 1\n" {
			t.Errorf("the input has %q", got)
		}
	}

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
	run("the record knows more than the copy", func(t *testing.T, _ store.Copy) {
		w.silent("teams/shared")
		r := w.records()[unit]
		r.Outputs = maps.Clone(r.Outputs)
		r.Outputs["commits"] = append(slices.Clone(r.Outputs["commits"].([]any)), strings.Repeat("1", 40))
		w.Write(func(writer *store.Writer) error { return writer.Put(r) })
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if len(found.Copies)+len(found.Branches) > 0 || len(found.NoAnswer) != 1 || found.NoAnswer[0].Object != unit {
			t.Errorf("it takes something old: %+v", found)
		}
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
