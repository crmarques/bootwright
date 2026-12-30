package capture

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// newer changes the platform with the tools of its vendors.
func (w *world) newer() {
	w.Helper()
	w.Change("cluster/hub", in{"version": "1.1"})
	w.Change("cluster/west", in{"version": "1.1"})
	w.Change("storage/store", in{"release": "2"})
}

func write(t testing.TB, folder, name, text string) {
	t.Helper()
	path := filepath.Join(folder, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree gives the files of a folder without Git.
func tree(t testing.TB, folder string) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := fs.WalkDir(os.DirFS(folder), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			if name == ".git" {
				return fs.SkipDir
			}
			return err
		}
		data, err := os.ReadFile(filepath.Join(folder, name))
		all[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// Proves: CAPTURE-1, CAPTURE-3, CAPTURE-5, CAPTURE-6, CAPTURE-7, CONTEXT-11
func TestAPlatformComesBackFromWhatWasCaptured(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.edit("input-files/environment.yaml", "  domains:\n", "  # Of all clusters.\n  defaults:\n    KubernetesCluster:\n      version: \"1.0\" # the tested one\n\n  domains:\n")
	w.edit("input-files/clusters/west.yaml", "  version: \"1.0\"\n", "")
	w.edit("input-files/clusters/hub.yaml", "  version: \"1.0\"\n", "")
	w.edit("input-files/storage/store.yaml", "    release: \"1\"", "    # Tested in March.\n    release: '1'   # with the vendor")
	built := w.Commit()
	all, err := w.apply(t.Context())
	w.Must(err)

	// Life goes on: other tools change the versions, and people change the branches.
	w.newer()
	base := w.push("platform/base", func(folder string) {
		write(w, folder, "operator/namespace.yaml", "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: operator-2\n")
		write(w, folder, "new/run.sh", "#!/bin/sh\n")
		w.Must(os.Chmod(filepath.Join(folder, "new/run.sh"), 0o755))
	})
	things, records := tree(t, w.path("things")), w.records()
	found, err := w.capture(t.Context(), nil)
	w.Must(err)
	if !found.Differs() || !found.Writes() || w.Head() != built || len(w.states()) != 1 {
		t.Error("a look changes the input")
	}
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	if !maps.Equal(things, tree(t, w.path("things"))) {
		t.Error("a capture changes the platform")
	}

	head := w.Head()
	if parent := buildtest.Git(w, w.path("input"), "rev-parse", "HEAD^"); parent != built {
		t.Errorf("%s stands on %s, not on %s", head, parent, built)
	}
	if author := buildtest.Git(w, w.path("input"), "log", "-1", "--format=%an <%ae>"); author != "Operator <operator@example.test>" {
		t.Error("the commit is of", author)
	}
	if dirty := buildtest.Git(w, w.path("input"), "status", "--porcelain"); dirty != "" {
		t.Error("the folder of the operator is not as the commit:", dirty)
	}
	diff := buildtest.Git(w, w.path("input"), "diff", "--unified=0", "HEAD^", "HEAD", "--", "input-files")
	var changed []string
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
			changed = append(changed, line)
		}
	}
	if got := strings.Join(changed, "\n"); got != `--- a/input-files/environment.yaml
+++ b/input-files/environment.yaml
-      version: "1.0" # the tested one
+      version: "1.1" # the tested one
--- a/input-files/storage/store.yaml
+++ b/input-files/storage/store.yaml
-    release: '1'   # with the vendor
+    release: '2'   # with the vendor` {
		t.Error("the files change in another way:\n" + got)
	}
	branch := w.TempDir()
	buildtest.Git(w, branch, "clone", "--quiet", w.path("git/platform/base.git"), ".")
	if got := tree(t, w.path("input/gitops-repos/base")); !maps.Equal(got, tree(t, branch)) || got["new/run.sh"] == "" {
		t.Errorf("the branch is not in the input: %q", slices.Sorted(maps.Keys(got)))
	}
	if about, err := os.Stat(w.path("input/gitops-repos/base/new/run.sh")); err != nil || about.Mode()&0o100 == 0 {
		t.Error("a program is no program any more", err)
	}

	// It is clear what was never built.
	states := w.states()
	last := states[len(states)-1]
	if len(states) != 2 || last.Name != store.Captured || last.Commit != head || states[0].Name != store.Applied || states[0].Commit != built {
		t.Fatalf("%+v", states)
	}
	changed = []string{"KubernetesCluster/hub", "KubernetesCluster/west", "StorageCluster/store"}
	for id, r := range w.records() {
		was := records[id]
		if id == "KubernetesCluster/other" { // Bootwright did not build it
			continue
		}
		if r.Known.Commit != head || r.Built != was.Built || r.State != store.Done {
			t.Errorf("%s: %+v, before %+v", id, r, was)
		}
		if (r.Known.Digest == r.Built.Digest) == slices.Contains(changed, id) {
			t.Errorf("%s was built from %s, and known is %s", id, r.Built.Digest, r.Known.Digest)
		}
	}
	unbuilt := func(id string) bool {
		return slices.ContainsFunc(last.Unbuilt, func(u store.Unbuilt) bool { return u.Unit == id && u.Built == built })
	}
	for _, id := range changed {
		if !unbuilt(id) {
			t.Errorf("%s was never built like this, and is not among %v", id, last.Unbuilt)
		}
	}
	if unbuilt("ArtifactServer/media") {
		t.Error("a unit with the same input counts as never built")
	}
	if got := w.records()["GitRepository/base"].Outputs["commits"]; !slices.Contains(got.([]any), any(base)) {
		t.Errorf("%v does not have %s", got, base)
	}

	// Nothing is left to do for `capture` and `apply`.
	found, err = w.capture(t.Context(), yes)
	w.Must(err)
	if found.Differs() || found.Writes() || len(found.Left) > 0 || w.Head() != head || len(w.states()) != 2 {
		t.Errorf("a second look finds %+v", found)
	}
	again, err := w.apply(t.Context())
	w.Must(err)
	if len(again) > 0 {
		t.Errorf("apply builds %q", again)
	}

	// The disaster.
	w.Must(w.destroy(t.Context()))
	again, err = w.apply(t.Context())
	w.Must(err)
	if !slices.Equal(slices.Sorted(slices.Values(again)), slices.Sorted(slices.Values(all))) {
		t.Errorf("it builds %q, not %q", again, all)
	}
	if version := w.Thing("cluster/west")["version"]; version != "1.1" {
		t.Error("the cluster has version", version)
	}
	folder := w.TempDir()
	buildtest.Git(w, folder, "clone", "--quiet", w.path("git/platform/base.git"), ".")
	if got := tree(t, folder); !maps.Equal(got, tree(t, branch)) {
		t.Errorf("the new branch has %q", slices.Sorted(maps.Keys(got)))
	}
	states = w.states()
	if last := states[len(states)-1]; last.Name != store.Applied || last.Commit != head || len(last.Unbuilt) > 0 {
		t.Errorf("%+v", states)
	}
}

// builtWorld gives a world that is built, and a function that brings the context, the input and the Git server back.
// change edits its input before. It can be nil.
func builtWorld(t *testing.T, change func(files map[string]string)) (*world, func()) {
	t.Helper()
	w := newWorld(t)
	if change != nil {
		w.Input(change)
	}
	_, err := w.apply(t.Context())
	w.Must(err)
	built := w.records()
	_, err = w.capture(t.Context(), yes) // the first one takes what Bootwright pushed
	w.Must(err)
	for unit, r := range w.records() { // CAPTURE-7: what only a call can give stays
		if was := built[unit].Facts; !reflect.DeepEqual(r.Facts, was) {
			t.Errorf("%s gave others %v, and now %v", unit, was, r.Facts)
		}
	}
	things := tree(t, w.path("things"))
	restore := w.keep()
	return w, func() {
		w.Helper()
		restore()
		for name := range tree(t, w.path("things")) {
			w.Must(os.Remove(w.path("things", name)))
		}
		for name, data := range things {
			w.Must(os.WriteFile(w.path("things", name), []byte(data), 0o600))
		}
	}
}

// known gives what the records say about the input.
func (w *world) known() map[string]string {
	all := map[string]string{}
	for id, r := range w.records() {
		all[id] = strings.Join([]string{string(r.State), r.Known.Commit, r.Known.Digest, r.Built.Commit, r.Built.Digest, text(r.Outputs)}, " ")
	}
	return all
}

func (w *world) wantLeft(found *Found, want ...string) {
	w.Helper()
	var got []string
	for _, one := range found.Left {
		got = append(got, strings.TrimSpace(one.Why+" "+one.Object+" "+one.Path))
	}
	if !slices.Equal(got, want) {
		w.Errorf("it leaves %q, not %q", got, want)
	}
}

func changed(found *Found) (all []string) {
	for _, v := range found.Values {
		all = append(all, v.Object+" "+v.Path+"="+text(v.New))
	}
	return all
}

func TestOnOnePlatform(t *testing.T) {
	t.Parallel()
	w, restore := builtWorld(t, nil)
	built, before, folder := w.Head(), w.known(), tree(t, w.path("input"))
	unchanged := func(t *testing.T) {
		t.Helper()
		if w.Head() != built || !maps.Equal(w.known(), before) || !maps.Equal(tree(t, w.path("input")), folder) || len(w.states()) != 2 {
			t.Error("something was written")
		}
	}
	run := func(name string, test func(t *testing.T)) {
		t.Run(name, func(t *testing.T) {
			restore()
			test(t)
		})
	}

	run("quiet", func(t *testing.T) { // Proves: CAPTURE-2
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if found.Differs() || found.Writes() || len(found.Left)+len(found.NoAnswer) > 0 || strings.Contains(text(found), "null") {
			t.Error(text(found))
		}
		unchanged(t)
	})

	run("silent, gone and foreign", func(t *testing.T) { // Proves: CAPTURE-7
		w.newer()
		w.answers(answer("KubernetesCluster/west", "unknown", in{"KubernetesCluster.spec.version": "1.2"}), answer("Machine/store-01", "unknown", nil),
			answer("StorageCluster/store", "unknown", nil), answer("ObjectUser/user", "unknown", nil))
		w.Must(os.Remove(w.path(buildtest.File("object/store/ObjectGateway/objects"))))
		w.Change("object/store/StoragePool/volumes", in{"owner": "somebody"})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if got := changed(found); !slices.Equal(got, []string{`KubernetesCluster/hub spec.version="1.1"`}) {
			t.Error(got)
		}
		w.wantLeft(found, "gone ObjectGateway/objects", "gone StoragePool/volumes")
		var silent []string
		for _, e := range found.NoAnswer {
			silent = append(silent, e.Code+" "+e.Object)
			if e.Object == "Machine/store-01" && !strings.Contains(e.Next, "It uses: hardware.") { // Proves: CAPTURE-8
				t.Error("the note does not name the Secret:", e.Next)
			}
			want := "Do not name this one for `bootwright forget`" // an add-on, an engine, or a part of a storage cluster
			switch kind, _, _ := strings.Cut(e.Object, "/"); kind {
			case "StorageCluster":
				want = "When one of them is lost for good, first take it out of the cluster"
			case "KubernetesCluster", "Machine":
				want = "When it is lost for good, run `bootwright forget` with everything that is lost"
			}
			if !strings.Contains(e.Next, want) {
				t.Errorf("for %s that is lost for good, it says %s", e.Object, e.Next)
			}
		}
		for _, want := range []string{"capture.no-answer KubernetesCluster/west", "capture.no-answer Machine/store-01", "capture.no-answer StorageCluster/store", "capture.no-answer ObjectUser/user"} {
			if !slices.Contains(silent, want) {
				t.Errorf("%q does not have %s", silent, want)
			}
		}
		now := w.known()
		for _, id := range []string{"KubernetesCluster/west", "Machine/store-01", "StorageCluster/store", "ObjectGateway/objects", "StoragePool/volumes"} {
			if now[id] != before[id] {
				t.Errorf("the record of %s takes an input that nothing proves", id)
			}
		}
		if now["KubernetesCluster/hub"] == before["KubernetesCluster/hub"] {
			t.Error("the record of the hub does not know the new input")
		}
	})

	run("only some units", func(t *testing.T) { // Proves: CAPTURE-9
		w.newer()
		w.push("platform/base", func(folder string) { write(w, folder, "more.yaml", "") })
		found, err := w.capture(t.Context(), yes, "KubernetesCluster/hub")
		w.Must(err)
		if got := changed(found); !slices.Equal(got, []string{`KubernetesCluster/hub spec.version="1.1"`}) || len(found.Branches) > 0 {
			t.Error(got, found.Branches)
		}
		for id, about := range w.known() {
			if (about == before[id]) == (id == "KubernetesCluster/hub") {
				t.Errorf("%s: %s, before %s", id, about, before[id])
			}
		}
		if text := buildtest.Git(w, w.path("input"), "log", "-1", "--format=%B"); !strings.Contains(text, "KubernetesCluster/hub spec.version") || strings.Contains(text, "1.1") {
			t.Error(text)
		}
	})

	run("a value of the keyring", func(t *testing.T) { // Proves: CAPTURE-8
		w.Change("storage/store", in{"release": "a-password-of-the-hardware"})
		found, err := w.capture(t.Context(), yes)
		if fail.Code(err) != "capture.invalid" || found != nil || !strings.Contains(everything(err), "Secret/hardware") || strings.Contains(everything(err), "a-password") {
			t.Error(found, everything(err))
		}
		unchanged(t)
	})

	for name, change := range map[string]struct {
		want string
		do   func(folder string)
	}{
		"a value of the keyring in a branch": {"Secret/hardware", func(folder string) { write(w, folder, "a.yaml", "key: a-password-of-the-hardware\n") }},
		"a Secret in a branch": {"secrets.in-git", func(folder string) {
			write(w, folder, "a.yaml", "apiVersion: v1\nkind: Secret\nmetadata:\n  name: a\nstringData:\n  a: another\n")
		}},
		"a link in a branch": {"gitops-repos/base/link", func(folder string) { w.Must(os.Symlink("/etc/passwd", filepath.Join(folder, "link"))) }},
	} {
		run(name, func(t *testing.T) { // Proves: CAPTURE-4, CAPTURE-8
			w.newer()
			w.push("platform/base", change.do)
			if _, err := w.capture(t.Context(), yes); fail.Code(err) != "capture.invalid" || !strings.Contains(everything(err), change.want) {
				t.Error(everything(err))
			}
			unchanged(t)
			// The rest does not wait for it.
			found, err := w.capture(t.Context(), yes, "StorageCluster/store")
			w.Must(err)
			if len(found.Values) != 1 {
				t.Error(changed(found))
			}
		})
	}

	run("the platform has what the input cannot say", func(t *testing.T) { // Proves: CAPTURE-4
		w.Change("storage/store", in{"release": "0"})
		found, err := w.capture(t.Context(), yes)
		if fail.Code(err) != "capture.invalid" || !strings.Contains(everything(err), "there is no release 0") || found == nil || len(found.Values) != 1 {
			t.Error(found, everything(err))
		}
		unchanged(t)
	})

	run("files go, and a folder comes where a file was", func(t *testing.T) { // Proves: CAPTURE-3
		w.push("platform/base", func(folder string) {
			w.Must(os.Remove(filepath.Join(folder, "operator/namespace.yaml")))
			write(w, folder, "operator/namespace.yaml/one.yaml", "a: 1\n")
			w.Must(os.RemoveAll(filepath.Join(folder, "forge/common")))
			write(w, folder, "forge/common", "a file\n")
		})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if len(found.Branches) != 1 || !slices.Contains(found.Branches[0].Files, "- operator/namespace.yaml") || !slices.Contains(found.Branches[0].Files, "+ forge/common") {
			t.Error(found.Branches)
		}
		branch := w.TempDir()
		buildtest.Git(w, branch, "clone", "--quiet", w.path("git/platform/base.git"), ".")
		if got := tree(t, w.path("input/gitops-repos/base")); !maps.Equal(got, tree(t, branch)) {
			t.Errorf("the input has %q", slices.Sorted(maps.Keys(got)))
		}
		if dirty := buildtest.Git(w, w.path("input"), "status", "--porcelain"); dirty != "" {
			t.Error(dirty)
		}
	})

	run("a branch is gone, and a login too", func(t *testing.T) { // Proves: CAPTURE-8
		buildtest.Git(w, w.path("git/teams/shared.git"), "update-ref", "-d", "refs/heads/main")
		w.Change("project/platform/base", in{"reader": "another"})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		w.wantLeft(found, "gone GitRepository/shared spec.branch")
		if len(found.NoAnswer) == 0 || found.NoAnswer[0].Object != "GitRepository/base" || !found.Differs() {
			t.Error(found.NoAnswer)
		}
		unchanged(t)
	})

	run("the operator commits while the question waits", func(t *testing.T) { // Proves: CAPTURE-5
		w.newer()
		var theirs string
		_, err := w.capture(t.Context(), func() {
			w.edit("input-files/clusters/west.yaml", "small", "large")
			theirs = w.Commit()
		})
		if fail.Code(err) != "safety.no-consent" || w.Head() != theirs || !maps.Equal(w.known(), before) || len(w.states()) != 2 {
			t.Error(everything(err), w.states())
		}
	})

	run("the operator edits while the question waits", func(t *testing.T) { // Proves: CAPTURE-6
		w.newer()
		_, err := w.capture(t.Context(), func() { w.edit("input-files/clusters/west.yaml", "small", "large") })
		if fail.Code(err) != "input.uncommitted" || w.Head() != built || !maps.Equal(w.known(), before) || len(w.states()) != 2 {
			t.Error(everything(err), w.states())
		}
		_, err = w.capture(t.Context(), yes)
		if fail.Code(err) != "input.uncommitted" {
			t.Error(everything(err))
		}
	})

	run("the operator corrects the input by hand", func(t *testing.T) { // Proves: CAPTURE-5, CAPTURE-7
		w.Change("cluster/west", in{"version": "1.1"})
		w.edit("input-files/clusters/west.yaml", `version: "1.0"`, `version: "1.1"`)
		w.edit("input-files/clusters/west.yaml", "192.0.2.101", "192.0.2.102")
		head := w.Commit()
		if _, err := w.apply(t.Context()); fail.Code(err) != "build.locked" {
			t.Error("apply gives", everything(err))
		}
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		var edits []string
		for _, one := range found.Edited {
			edits = append(edits, fmt.Sprint(one.Unit, " ", one.Path, " ", one.Proved))
		}
		if !slices.Equal(edits, []string{"KubernetesCluster/west spec.endpoints.ingress.address false", "KubernetesCluster/west spec.version true"}) {
			t.Errorf("%q", edits)
		}
		states := w.states()
		if last := states[len(states)-1]; w.Head() != head || len(states) != 3 || last.Commit != head || last.Name != store.Captured || len(last.Unbuilt) != 1 {
			t.Errorf("%+v", states)
		}
		again, err := w.apply(t.Context())
		w.Must(err)
		if len(again) > 0 {
			t.Errorf("apply builds %q", again)
		}
	})
}

func everything(err error) string {
	text := ""
	for _, e := range fail.All(err) {
		text += e.Error() + "\n" + strings.Join(e.Detail, "\n") + "\n" + e.Next + "\n"
	}
	return text
}

// Proves: CAPTURE-6, CAPTURE-7
func TestAnEndAtEachStepIsBroughtToTheEnd(t *testing.T) {
	const parts = 4 // at the same time, each with a platform of its own
	for first := int32(1); first <= parts; first++ {
		t.Run(fmt.Sprint("from step ", first), func(t *testing.T) {
			t.Parallel()
			endAtSteps(t, first, parts)
		})
	}
}

// endAtSteps ends a capture at this step, and at each one that is so many steps after it.
func endAtSteps(t *testing.T, first, between int32) {
	w, restore := builtWorld(t, nil)
	units := []string{"ArtifactServer/media", "GitRepository/base", "KubernetesCluster/hub", "KubernetesCluster/west", "StorageCluster/store"}
	change := func() {
		restore()
		w.newer()
		w.push("platform/base", func(folder string) {
			w.Must(os.Remove(filepath.Join(folder, "probe/common/base/templates/settings.yaml")))
			write(w, folder, "new/one.yaml", "a: 1\n")
		})
	}
	// ended gives what a complete capture leaves. Commits have a time, so only their content counts.
	ended := func() map[string]string {
		all := map[string]string{"files": text(tree(t, w.path("input"))), "status": buildtest.Git(w, w.path("input"), "status", "--porcelain")}
		states := w.states()
		for _, s := range states {
			about := s.Name + " " + buildtest.Git(w, w.path("input"), "rev-parse", s.Commit+"^{tree}")
			for _, u := range s.Unbuilt {
				about += ", " + u.Unit
			}
			all[fmt.Sprint("state ", s.Number)] = about
		}
		for id, r := range w.records() {
			all[id] = fmt.Sprint(r.Known.Digest, r.Built, len(build.Pushed(r)), r.Known.Commit == states[len(states)-1].Commit)
		}
		return all
	}
	change()
	_, err := w.capture(t.Context(), yes, units...)
	w.Must(err)
	want := ended()
	steps := map[string]int{}
	for step := first; ; step += between {
		change()
		name := w.killed(step, units...)
		if name == "" {
			break
		}
		steps[name]++
		if _, err := w.capture(t.Context(), yes, units...); err != nil {
			t.Errorf("after an end at %s: %s", name, everything(err))
			continue
		}
		got := ended()
		for _, about := range slices.Sorted(maps.Keys(want)) {
			if got[about] != want[about] {
				t.Errorf("an end at %s leaves %s as\n%s\nand not\n%s", name, about, got[about], want[about])
			}
		}
		if len(got) != len(want) {
			t.Errorf("an end at %s leaves %d things and not %d", name, len(got), len(want))
		}
	}
	t.Log(steps)
}

// Somebody gives a storage cluster one more member with the tools of its vendor, and takes it out again later. Each time
// `destroy` of the machine knows whether the cluster stands on it.
//
// Proves: CAPTURE-7, DESTROY-81, DESTROY-90
func TestAMemberComesAndGoes(t *testing.T) {
	t.Parallel()
	const machine, cluster = "Machine/store-02", "StorageCluster/store"
	w := newWorld(t)
	first, err := os.ReadFile(w.path("input/input-files/machines/store-01.yaml"))
	w.Must(err)
	write(w, w.path("input"), "input-files/machines/store-02.yaml", strings.NewReplacer("store-01", "store-02", "STORE-01", "STORE-02", "192.0.2.31", "192.0.2.32").Replace(string(first)))
	w.Commit()
	_, err = w.apply(t.Context())
	w.Must(err)
	for _, step := range []struct {
		members []string
		refusal string
	}{{[]string{"store-01", "store-02"}, "destroy.member"}, {[]string{"store-01"}, ""}} {
		w.Change("storage/store", in{"members": step.members})
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if got := changed(found); len(got) != 1 || !strings.HasPrefix(got[0], cluster+" spec.nodes[machineRef=store-02]=") {
			t.Errorf("it writes %q", got)
		}
		goes, err := w.goes(t.Context(), machine)
		if fail.Code(err) != step.refusal || err == nil && !slices.Equal(goes, []string{machine}) {
			t.Errorf("with the members %q, a removal of %s takes %q: %v", step.members, machine, goes, err)
		}
		if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
			t.Errorf("apply builds %q: %v", again, err)
		}
	}
}

// The input gives a finished add-on two more needs, and `capture` accepts that. One stands, and the add-on stands with it.
// The other one was never built. An old need that is new waits as before.
//
// Proves: BUILD-21, CAPTURE-7, CONTEXT-19
func TestANeedThatWasCapturedIsConnectedLater(t *testing.T) {
	t.Parallel()
	const on = " on KubernetesCluster/west"
	const consumer, probe, storage = "AddonBinding/consumer" + on, "AddonBinding/probe" + on, "AddonBinding/storage" + on
	w := newWorld(t)
	w.Commit()
	_, err := w.apply(t.Context())
	w.Must(err)
	again := func(unit string) { // as after a loss and a new build
		w.Must(w.do(t.Context(), "apply", func(o *work) error {
			r := w.records()[unit]
			r.Made = "another one"
			return o.Writer.Put(r)
		}))
	}
	waits := func(want ...string) {
		t.Helper()
		if got := plan.Connects(build.Known(w.records()), nil)[consumer]; !slices.Equal(got, want) {
			t.Errorf("the consumer waits for %q, not for %q", got, want)
		}
	}
	waits()
	again(probe)
	files := map[string]string{}
	withCache(files)
	write(w, w.path("input"), cacheFile, strings.Replace(files[cacheFile], "      - hub\n", "", 1))
	w.edit("input-files/addons/consumer.yaml", "  gitOps:\n", "  dependsOn:\n    - storage\n    - cache\n\n  gitOps:\n")
	w.Commit()
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	waits(cacheOnWest, probe)
	again(storage)
	waits(cacheOnWest, probe, storage)
}

// The first try of a cluster fails. Somebody gives one of its machines to a finished cluster with the tools of the vendor,
// and the operator writes that into the input. After `capture`, nothing that cleans up the first cluster may switch the
// machine off. `forget` is the way out: then the first cluster gets other machines.
//
// Proves: CAPTURE-7, CLUSTERS-37
func TestAMachineThatWentToAnotherCluster(t *testing.T) {
	t.Parallel()
	const west, hub, machine = "KubernetesCluster/west", "KubernetesCluster/hub", "Machine/west-01"
	w := newWorld(t)
	w.edit("input-files/machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n")
	w.Commit()
	w.answers(in{"unit": west, "operation": "wait", "at": "begin", "do": "fail"})
	if _, err := w.apply(t.Context(), west, hub); !strings.Contains(everything(err), "demo.failed") || w.records()[hub].State != store.Done {
		t.Fatal(everything(err))
	}
	w.answers()

	w.Change("cluster/west", in{"members": []string{"machine/west-02"}})
	w.Change("cluster/hub", in{"members": []string{"machine/host-hub-01", "machine/west-01"}})
	w.Change("machine/west-01", in{"disk": w.Thing("machine/host-hub-01")["disk"]})
	first, err := os.ReadFile(w.path("input/input-files/machines/west-01.yaml"))
	w.Must(err)
	write(w, w.path("input"), "input-files/machines/west-03.yaml", strings.NewReplacer("west-01", "west-03", "03:01", "03:03", "192.0.2.22", "192.0.2.24").Replace(string(first)))
	w.edit("input-files/clusters/west.yaml", "machineRef: west-01", "machineRef: west-03")
	w.edit("input-files/clusters/hub.yaml", "      role: controlPlane\n", "      role: controlPlane\n\n    - name: node-2\n      machineRef: west-01\n      role: worker\n\n"+
		"  endpoints:\n    api:\n      address: 192.0.2.110\n\n    ingress:\n      address: 192.0.2.111\n")
	w.Commit()
	_, err = w.capture(t.Context(), yes, hub)
	w.Must(err)
	if needs := w.records()[hub].Needs; !slices.Contains(needs, machine) {
		t.Fatalf("the record names only %q", needs)
	}

	stays := func(command string, err error) {
		t.Helper()
		if !strings.Contains(everything(err), "clusters.machine-taken") || w.Thing("machine/west-01")["power"] != "on" {
			t.Errorf("`%s` ends with %q, and the machine is %v", command, everything(err), w.Thing("machine/west-01")["power"])
		}
	}
	stays("destroy", w.destroy(t.Context(), west))
	_, err = w.apply(t.Context(), west)
	stays("apply", err)

	w.Must(w.do(t.Context(), "forget", func(o *work) error { return o.Writer.Drop(west) }))
	w.Change("machine/west-02", in{"power": "off"}) // by hand, because nobody removed the first try
	built, err := w.apply(t.Context(), west, hub)
	w.Must(err)
	if want := []string{"Machine/west-03", west}; !slices.Equal(built, want) || w.Thing("machine/west-01")["power"] != "on" {
		t.Errorf("apply builds %q, and the machine is %v", built, w.Thing("machine/west-01")["power"])
	}
	w.Must(w.destroy(t.Context()))
	if left := w.Thing("machine/west-01"); left != nil || len(w.records()) > 0 {
		t.Errorf("destroy leaves %v and the records %v", left, w.records())
	}
}

// Proves: CAPTURE-3, COPIES-1
func TestAProjectThatWasNotEmptyIsTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.push("teams/shared", func(folder string) { write(w, folder, "theirs/readme.md", "of the team\n") })
	_, err := w.apply(t.Context())
	if !strings.Contains(everything(err), "handover.not-empty") {
		t.Fatal(everything(err))
	}
	_, err = w.capture(t.Context(), nil, "GitRepository/shared")
	w.Must(err)
	copies, err := w.Store().Copies(t.Context())
	w.Must(err)
	if slices.ContainsFunc(copies, func(one store.Copy) bool { return one.Name == "shared" }) {
		t.Error("the operator can still name another project, and the copy has the content of others:", copies)
	}
	found, err := w.capture(t.Context(), yes, "GitRepository/shared")
	w.Must(err)
	w.wantLeft(found, "notBuilt GitRepository/shared")
	if len(found.Branches) != 1 || !slices.Equal(found.Branches[0].Files, []string{"+ theirs/readme.md"}) {
		t.Error(found.Branches)
	}
	_, err = w.apply(t.Context())
	w.Must(err)
	folder := w.TempDir()
	buildtest.Git(w, folder, "clone", "--quiet", w.path("git/teams/shared.git"), ".")
	if got := tree(t, folder); got["theirs/readme.md"] != "of the team\n" || len(got) < 2 {
		t.Errorf("%q", slices.Sorted(maps.Keys(got)))
	}
}
