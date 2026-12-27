package capture

import (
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
