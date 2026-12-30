package capture

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

const baseRepository = "GitRepository/base"

// needsStorage builds a platform whose add-on `cache` on west uses the storage: a new storage connects it again.
func needsStorage(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.Input(func(files map[string]string) {
		withCache(files)
		files[cacheFile] = strings.Replace(files[cacheFile], "  gitOps:\n", "  dependsOn:\n    - storage\n\n  gitOps:\n", 1)
		files[cacheFile] = strings.Replace(files[cacheFile], "      - hub\n", "", 1)
	})
	w.Commit()
	_, err := w.apply(t.Context())
	w.Must(err)
	return w
}

func (w *world) theTip(project string) string {
	return buildtest.Git(w, w.path("git", project+".git"), "rev-parse", "main")
}

func (w *world) dropCopy(name string) {
	w.Helper()
	about, err := w.store().Open(string(w.core))
	w.Must(err)
	buildtest.Git(w, w.path(), strings.Fields(strings.TrimPrefix(about.OnCopies("tag -d "+name), "sudo git "))...)
}

func (w *world) loseStorage() {
	w.Lose("storage/store")
	w.forget("StorageCluster/store")
}

// notes gives those of `plan` with a code.
func (w *world) notes(code string) (notes fail.List) {
	w.Helper()
	w.Must(w.do(w.Context(), "plan", func(o *work) error {
		todo, err := o.Look(w.Context(), o.in.Commit, o.in.Files, o.in.Model, nil)
		if err == nil {
			notes = slices.DeleteFunc(todo.Notes, func(n *fail.Error) bool { return n.Code != code })
		}
		return err
	}))
	return notes
}

// has wants this version of the add-on on west, and in Git.
func (w *world) has(version string) {
	w.Helper()
	if got := w.Thing("cache/west")["values"].(in)["version"]; got != version {
		w.Errorf("the platform has the version %v, not %s", got, version)
	}
	if got := w.inGit("platform/base")["cache/clusters/west/operator/inputs.yaml"]; !strings.Contains(got, version) {
		w.Errorf("Git does not have the version %s: %s", version, got)
	}
}

// about gives the messages that name a unit and hold a text.
func about(notes fail.List, unit, text string) (all []string) {
	for _, n := range notes {
		if n.Object == unit && strings.Contains(n.Message, text) {
			all = append(all, n.Message+" "+n.Next)
		}
	}
	return all
}

// The input has the commit of the people, and its binding lacks their value. The add-on is connected with theirs, and
// `capture` takes it afterwards.
//
// Proves: BUILD-22, GIT-89, CAPTURE-7, CAPTURE-10
func TestAValueThatTheBindingLacks(t *testing.T) {
	t.Parallel()
	const file = "gitops-repos/base/cache/clusters/west/operator/inputs.yaml"
	for name, capture := range map[string]func(t *testing.T, w *world){
		"only the repository was captured": func(t *testing.T, w *world) {
			w.loseStorage()
			if _, err := w.apply(t.Context()); !strings.Contains(everything(err), "(git.behind)\n\nRun `bootwright capture`, then") {
				t.Fatal(everything(err))
			}
			_, err := w.capture(t.Context(), yes, baseRepository)
			w.Must(err)
		},
		"the add-on did not answer": func(t *testing.T, w *world) {
			w.loseStorage()
			w.answers(answer(cacheOnWest, "unknown", nil))
			found, err := w.capture(t.Context(), yes)
			w.Must(err)
			if len(found.Values) > 0 || len(found.Branches) == 0 {
				t.Fatal("it takes a value that nothing proves, or no commit:", changed(found))
			}
			// Without its record, `apply` would find the add-on of nobody there (CAPTURE-7).
			if n := slices.IndexFunc(found.NoAnswer, func(e *fail.Error) bool { return e.Object == cacheOnWest }); n < 0 || !strings.Contains(found.NoAnswer[n].Next, "Do not name this one for `bootwright forget`") {
				t.Errorf("only its storage is lost, and it says %v", found.NoAnswer)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := needsStorage(t)
			w.upgrade("west", "4.20", "4.21")
			capture(t, w)
			says := func(who string, notes fail.List) {
				if said := about(notes, cacheOnWest, file); len(notes) != 1 || len(said) != 1 || !strings.Contains(said[0], "`version`") || !strings.HasSuffix(said[0], " Run `bootwright capture`.") {
					t.Errorf("%s says %v", who, notes)
				}
			}
			says("`plan`", w.notes("git.behind"))
			built, notes, err := w.applyAndTell(t.Context())
			w.Must(err)
			if says("`apply`", notes); !slices.Contains(built, cacheOnWest) {
				t.Error("it is not connected:", built)
			}
			w.has("4.21")
			if got := w.records()[cacheOnWest].Facts["installed"]; got != "4.21" {
				t.Errorf("it gives others the version %v", got)
			}

			w.answers() // some add-ons answer only after they are connected
			found, err := w.capture(t.Context(), yes)
			w.Must(err)
			if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.version="4.21"`}) {
				t.Error(got)
			}
			if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
				t.Errorf("a second apply builds %q: %v", again, err)
			}
		})
	}
}

// `destroy` was cut before it removed the add-on, and people had changed a value in Git. `apply` builds it again, with theirs.
//
// Proves: CAPTURE-10, DESTROY-89, GIT-89
func TestAnotherValueAfterACutDestroy(t *testing.T) {
	t.Parallel()
	w := needsStorage(t)
	w.upgrade("west", "4.20", "4.21")
	r := w.records()[cacheOnWest]
	r.State, r.Destroying = store.Working, true
	w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	if _, err := w.apply(t.Context()); !strings.Contains(everything(err), "(git.behind)\n\nRun `bootwright capture`, then") {
		t.Fatal(everything(err))
	}
	found, err := w.capture(t.Context(), yes)
	w.Must(err)
	if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.version="4.21"`}) {
		t.Error(got)
	}
	w.wantLeft(found, "removing "+cacheOnWest)
	_, err = w.apply(t.Context())
	w.Must(err)
	if r := w.records()[cacheOnWest]; r.State != store.Done || r.Destroying {
		t.Errorf("the record is %+v", r)
	}
	w.has("4.21")
}

// The first hand-over was cut, and it can never end with the old value. So people change it in Git first, as `build.locked` says.
//
// Proves: BUILD-6, BUILD-22, CAPTURE-10
func TestAnotherValueAfterACutHandOver(t *testing.T) {
	t.Parallel()
	const west = "GitOpsEngine/engine on KubernetesCluster/west"
	w := newWorld(t)
	w.Input(withCache)
	w.Commit()
	w.answers(in{"unit": west, "operation": "activate", "at": "begin", "do": "fail"})
	if _, err := w.apply(t.Context()); !strings.Contains(everything(err), west) {
		t.Fatal("the hand-over is not cut:", everything(err))
	}
	w.answers()
	if r := w.records()[cacheOnWest]; !r.Offered || !r.HandedOver.IsZero() {
		t.Fatalf("the record is %+v", r)
	}
	w.edit(cacheFile, `version: "4.20"`, `version: "4.21"`)
	w.Commit()
	if _, err := w.apply(t.Context()); !strings.Contains(everything(err), "change them in Git first, run `bootwright capture`, then `bootwright apply`") {
		t.Error("it does not name this way:", everything(err))
	}

	w.edit(cacheFile, `version: "4.21"`, `version: "4.20"`)
	w.Commit()
	w.upgrade("west", "4.20", "4.21")
	found, err := w.capture(t.Context(), yes)
	w.Must(err)
	if got := changed(found); !slices.Equal(got, []string{cacheOnWest + ` spec.inputs.version="4.21"`}) {
		t.Error(got)
	}
	_, err = w.apply(t.Context())
	w.Must(err)
	if r := w.records()[cacheOnWest]; r.Offered || r.HandedOver.IsZero() {
		t.Errorf("it is not handed over: %+v", r)
	}
	w.has("4.21")
}

// Without an end, a value that `capture` only lists would refuse the run for ever.
//
// Proves: GIT-89, CAPTURE-10
func TestAValueThatCaptureCannotWrite(t *testing.T) {
	t.Parallel()
	const folder = "cache/clusters/west/"
	w := needsStorage(t)
	const consumer = "AddonBinding/consumer on KubernetesCluster/west" // its value comes from another add-on
	w.push("teams/shared", func(folder string) {
		file := filepath.Join(folder, "consumer/clusters/west/place/inputs.yaml")
		data, err := os.ReadFile(file)
		w.Must(err)
		w.Must(os.WriteFile(file, []byte(strings.Replace(string(data), "192.0.2.99", "192.0.2.98", 1)), 0o644))
	})
	for _, one := range []struct {
		edit [3]string
		says string
	}{
		{[3]string{folder + "instance/values.yaml", "4.20", "4.21"}, "`version`"},
		{[3]string{folder + "operator/inputs.yaml", `replicas: "3"`, `replicas: many`}, "`replicas`"},
		{[3]string{folder + "operator/inputs.yaml", "many", `"3"`}, ""},
		{[3]string{folder + "instance/values.yaml", "      weight: 10\n", "      weight: 10\n      networkRef: nowhere\n"}, "`zones`"},
		{[3]string{folder + "instance/values.yaml", "cache-instance:\n", "cache-instance: &all\n"}, folder + "instance/values.yaml"},
	} {
		if w.inBranch(one.edit); one.says == "" {
			continue
		}
		found, err := w.capture(t.Context(), yes)
		w.Must(err)
		if len(found.Values) > 0 || len(found.Left) == 0 {
			t.Fatal(one.says, changed(found), found.Left)
		}
		w.loseStorage()
		notes := w.notes("git.behind")
		if !slices.ContainsFunc(notes, func(n *fail.Error) bool { return n.Object == cacheOnWest && strings.Contains(n.Message, one.says) }) {
			t.Errorf("no note about %s: %v", one.says, notes)
		}
		if built, err := w.apply(t.Context()); err != nil || !slices.Contains(built, cacheOnWest) || !slices.Contains(built, consumer) {
			t.Errorf("%s: it is not connected: %q %s", one.says, built, everything(err))
		}
	}
}

// The value comes from another add-on, whose new output is known only while `apply` runs. People have another one in Git.
//
// Proves: BUILD-22, CAPTURE-8
func TestAValueOfAnotherAddOnThanGit(t *testing.T) {
	t.Parallel()
	const file, chart = "gitops-repos/base/cache/clusters/west/operator/inputs.yaml", "gitops-repos/base/cache/clusters/west/instance/values.yaml"
	w := newWorld(t)
	w.Input(func(files map[string]string) {
		withCache(files)
		files[cacheFile] = strings.NewReplacer("      - hub\n", "", "      version: \"4.20\" # with the vendor\n", "",
			"  inputs:\n", "  inputs:\n    from:\n      version:\n        bindingRef: storage\n        outputRef: className\n\n").Replace(files[cacheFile])
	})
	w.Commit()
	_, err := w.apply(t.Context())
	w.Must(err)
	w.upgrade("west", "fast", "4.21")
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	const storage, probe, consumer = "AddonBinding/storage on KubernetesCluster/west", "AddonBinding/probe on KubernetesCluster/west", "AddonBinding/consumer on KubernetesCluster/west"
	w.answers(in{"unit": probe, "operation": "program", "outputs": in{"address": "192.0.2.100"}})
	w.loseStorage()
	planned := w.notes("git.behind")
	_, notes, err := w.applyAndTell(t.Context())
	w.Must(err)
	const version = "Git has \"4.21\" for `version` in `" + file + "` and `" + chart + "`, and " + storage + " gives \"fast\" now."
	if len(about(planned, cacheOnWest, version)) != 1 || len(about(notes, cacheOnWest, version)) != 1 {
		t.Errorf("`plan` says %v, and `apply` %v", planned, notes)
	}
	const server = "Git has \"192.0.2.99\" for `server` in `gitops-repos/shared/consumer/clusters/west/place/inputs.yaml`, and " + probe + " gives \"192.0.2.100\" now."
	if len(about(planned, consumer, "")) != 0 || len(about(notes, consumer, server)) != 1 { // only its program told the new one
		t.Errorf("`plan` says %v, and `apply` %v", planned, notes)
	}
	if values, given := w.Thing("cache/west")["values"].(in), w.records()[cacheOnWest].Facts["installed"]; values["version"] != "fast" || given != "fast" {
		t.Errorf("the program gets %v, and others get %v", values, given)
	}

	w.edit(chart, "4.21", "a-password-of-the-hardware")
	w.Commit()
	w.loseStorage()
	_, notes, err = w.applyAndTell(t.Context())
	w.Must(err)
	if said := about(notes, cacheOnWest, "it holds the value of Secret/hardware"); len(said) != 1 || strings.Contains(said[0], "a-password") {
		t.Error("it does not hide the value of a Secret:", notes)
	}
}

// before does this once, right before the first push to a project arrives.
func (w *world) before(project string, do func()) {
	plain := w.Web.Config.Handler
	var once sync.Once
	w.Web.Config.Handler = http.HandlerFunc(func(answer http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, project+".git") && strings.Contains(r.URL.String(), "receive-pack") {
			once.Do(do)
		}
		plain.ServeHTTP(answer, r)
	})
}

// People change the branch after Bootwright looked at it. Its push goes on from their commit, so the branch ends with one of
// Bootwright, and the input still lacks theirs.
//
// Proves: GIT-89, COPIES-9
func TestPeopleAreFasterThanAPush(t *testing.T) {
	t.Parallel()
	w := needsStorage(t)
	w.edit(cacheFile, "      - west\n", "      - west\n      - hub\n")
	w.Commit()
	theirs := ""
	w.before("platform/base", func() {
		w.upgrade("west", "4.20", "4.21")
		theirs = w.theTip("platform/base")
	})
	_, err := w.apply(t.Context())
	w.Must(err)
	copied, record := w.theCopy("base"), w.records()[baseRepository]
	if tip := w.theTip("platform/base"); theirs == "" || tip == theirs || copied.Commit != tip || copied.Input == tip || record.Outputs["commit"] != tip {
		t.Fatalf("people came with %q, the copy is %+v, and the record %v", theirs, copied, record.Outputs)
	}
	w.loseStorage()
	if notes := w.notes("git.behind"); !slices.ContainsFunc(notes, func(n *fail.Error) bool { return n.Object == cacheOnWest }) {
		t.Errorf("`plan` says %v", notes)
	}
	if _, err := w.apply(t.Context()); !strings.Contains(everything(err), "(git.behind)") {
		t.Error(everything(err))
	}
	w.has("4.21")
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	_, err = w.apply(t.Context())
	w.Must(err)
	w.has("4.21")
}

// The server came back from an old backup, and that is right. The way that the message shows ends with its version.
//
// Proves: GIT-89, CAPTURE-10
func TestAnOldServerIsRight(t *testing.T) {
	t.Parallel()
	w := needsStorage(t)
	bare := w.path("git/platform/base.git")
	old := w.theTip("platform/base")
	w.upgrade("west", "4.20", "4.21")
	_, err := w.capture(t.Context(), yes)
	w.Must(err)
	buildtest.Git(w, bare, "update-ref", "refs/heads/main", old)
	w.Change("cache/west", in{"values": merged(w.Thing("cache/west")["values"].(in), in{"version": "4.20"})})
	w.loseStorage()
	_, err = w.apply(t.Context())
	_, command, found := strings.Cut(everything(err), "delete the copy with `sudo git ")
	if command, _, _ = strings.Cut(command, "`, then run `bootwright capture`. After that run the command again."); !found || strings.Contains(command, "`") {
		t.Fatal(everything(err))
	}
	buildtest.Git(w, w.path(), strings.Fields(command)...)
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	_, err = w.apply(t.Context())
	w.Must(err)
	w.has("4.20")
	if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
		t.Errorf("a second apply builds %q: %v", again, err)
	}
}

// The history of the branch was written again, and `capture` took it. So the copy stays at the old one, and says nothing
// about what the input lacks when the server is silent.
//
// Proves: GIT-89, COPIES-2, COPIES-9
func TestACopyThatIsOlderThanTheInput(t *testing.T) {
	t.Parallel()
	w := needsStorage(t)
	bare := w.path("git/platform/base.git")
	old := w.theTip("platform/base")
	buildtest.Git(w, bare, "update-ref", "refs/heads/main", buildtest.Git(w, bare, "commit-tree", "-m", "theirs", "main^{tree}"))
	_, err := w.capture(t.Context(), yes)
	w.Must(err)
	if copied := w.theCopy("base"); copied.Commit != old || copied.Input != w.theTip("platform/base") {
		t.Fatalf("the copy is %+v", copied)
	}
	w.silent("platform/base")
	w.loseStorage()
	if notes := w.notes("git.behind"); len(notes) > 0 {
		t.Error("`plan` says", notes)
	}
	built, err := w.apply(t.Context())
	w.Must(err)
	if !slices.Contains(built, cacheOnWest) {
		t.Error("it is not connected:", built)
	}
}

// Only the engine is connected again, and nothing would push the content once more. The engine would wait for it.
//
// Proves: GIT-91, ENGINE-66
func TestAnEngineWithoutTheBranchOfItsRuns(t *testing.T) {
	t.Parallel()
	const engine = "GitOpsEngine/engine on KubernetesCluster/west"
	w := needsStorage(t)
	w.push("platform/base", func(folder string) { write(w, folder, "team/app.yaml", "a: 1\n") })
	_, err := w.capture(t.Context(), yes)
	w.Must(err)
	w.fetch()
	r := w.records()["GitRepository/engines"]
	r.Made = "another one"
	w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	buildtest.Git(w, w.path("git/platform/base.git"), "update-ref", "-d", "refs/heads/main")
	_, err = w.apply(t.Context())
	if text := everything(err); !strings.Contains(text, engine+": The branch of "+baseRepository+" does not exist on the server any more. (git.refused)") ||
		!strings.Contains(text, "`bootwright forget --name "+baseRepository+"`") {
		t.Fatal(text)
	}
	w.forget(baseRepository)
	_, err = w.apply(t.Context())
	w.Must(err)
	if got := w.inGit("platform/base"); got["team/app.yaml"] != "a: 1\n" {
		t.Errorf("the branch did not come back: %q", got)
	}
}

// People push on top of the copy between the look and the first push. Nothing may ask to delete that branch.
//
// Proves: GIT-91, COPIES-8
func TestPeopleAreFasterThanTheFirstPush(t *testing.T) {
	t.Parallel()
	const unit = "GitRepository/shared"
	w, _ := builtWorld(t, nil)
	w.fetch()
	w.forget(unit)
	write(w, w.path("input"), "gitops-repos/shared/more.yaml", "b: 1\n")
	w.Commit()
	theirs := ""
	w.before("teams/shared", func() {
		theirs = w.push("teams/shared", func(folder string) { write(w, folder, "apps/new.yaml", "a: 1\n") })
	})
	for range 2 { // the first time after the look, and then before it
		_, err := w.apply(t.Context())
		if text := everything(err); theirs == "" || !strings.Contains(text, "(git.behind)\n\nRun `bootwright capture`, then") || strings.Contains(text, "delete") || w.theTip("teams/shared") != theirs {
			t.Fatal(theirs, text)
		}
	}
	_, err := w.capture(t.Context(), yes)
	w.Must(err)
	_, err = w.apply(t.Context())
	w.Must(err)
	if got := w.inGit("teams/shared"); got["apps/new.yaml"] != "a: 1\n" {
		t.Errorf("Git has %q", got)
	}
	buildtest.Git(w, w.path("git/teams/shared.git"), "merge-base", "--is-ancestor", theirs, "main")
}

// The cluster with the Git server is lost, and the one beside it stands. What its engine would remove, because the first
// push takes it out of Git, is said before.
//
// Proves: COPIES-10
func TestWhatTheFirstPushTakesAway(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.Input(withCache)
	w.edit("input-files/machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n") // west needs nothing of hub
	write(w, w.path("input"), "gitops-repos/base/team/one.yaml", "a: 1\n")
	write(w, w.path("input"), "gitops-repos/base/team/two.yaml", "a: 1\n")
	w.Commit()
	_, err := w.apply(t.Context())
	w.Must(err)
	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil}) // new hardware
	w.Must(os.RemoveAll(w.path("git/platform")))
	w.forget("Machine/hub-01")
	restore := w.keep()
	says := func(want ...string) {
		t.Helper()
		var said []string
		for _, note := range w.notes("copies.replaced") {
			said = append(append(said, note.Object), note.Detail...)
			if !strings.Contains(note.Message, w.theCopy(strings.TrimPrefix(note.Object, "GitRepository/")).Fetched.Format(time.RFC3339)) {
				t.Error("it does not say how old the copy is:", note.Message)
			}
		}
		if !slices.Equal(said, want) {
			t.Errorf("`plan` says %q, not %q", said, want)
		}
	}
	says()

	// The input has another content than the copy, and the run on west is forgotten but still declared.
	w.edit("gitops-repos/base/team/one.yaml", "a: 1", "a: 2")
	w.Must(os.Remove(w.path("input/gitops-repos/base/team/two.yaml")))
	write(w, w.path("input"), "gitops-repos/base/team/three.yaml", "a: 1\n") // it is new, so it replaces nothing
	w.Commit()
	says(baseRepository, "changes `team/one.yaml`", "takes away `team/two.yaml`")
	w.forget(cacheOnWest)
	says(baseRepository, "changes `team/one.yaml`", "takes away `cache/clusters/west/`", "takes away `team/two.yaml`",
		"GitRepository/engines", "takes away `clusters/west/cache-instance.yaml`", "takes away `clusters/west/cache-operator.yaml`")
	if note := w.notes("copies.replaced")[0]; !strings.Contains(note.Message, "changes 1 of its files and takes away 5") {
		t.Error(note.Message)
	}

	// A run that nobody declares, and that was only forgotten. With a `capture` it stays.
	restore()
	w.forget(cacheOnWest)
	w.edit(cacheFile, "      - west\n", "")
	w.Commit()
	says(baseRepository, "takes away `cache/clusters/west/`",
		"GitRepository/engines", "takes away `clusters/west/cache-instance.yaml`", "takes away `clusters/west/cache-operator.yaml`")
	before := w.theCopy("base").Commit
	_, err = w.capture(t.Context(), yes)
	w.Must(err)
	says()
	w.Must(os.Remove(w.path("input/gitops-repos/base/probe/clusters/west/base/values.yaml"))) // a run that stands keeps its folder
	w.Commit()
	says()
	_, err = w.apply(t.Context())
	w.Must(err)
	if changes := buildtest.Git(w, w.path("git/platform/base.git"), "log", "--format=", "--name-status", "--diff-filter=a", before+"..main"); changes != "" {
		t.Error("nobody said this before:", changes)
	}
}

// The files of the engines are made again, so the add-on is handed over once more. It is checked with the value of Git.
//
// Proves: BUILD-22, ENGINE-69
func TestAHandOverOfAValueThatTheBindingLacks(t *testing.T) {
	t.Parallel()
	w := needsStorage(t)
	w.upgrade("west", "4.20", "4.21")
	_, err := w.capture(t.Context(), yes, baseRepository)
	w.Must(err)
	buildtest.Git(w, w.path("git/platform/engines.git"), "update-ref", "-d", "refs/heads/main")
	w.forget("GitRepository/engines")
	w.dropCopy("engines")
	before := w.records()[cacheOnWest].HandedOver
	time.Sleep(1100 * time.Millisecond) // a record knows only seconds
	_, err = w.apply(t.Context())
	w.Must(err)
	if after := w.records()[cacheOnWest].HandedOver; !after.After(before) {
		t.Fatal("it is not handed over once more:", before, after)
	}
	w.has("4.21")
}

// The last try did not end well, or only its end is missing. Neither goes on with the value of the binding.
//
// Proves: GIT-89
func TestATryWithAnotherValueThanGit(t *testing.T) {
	t.Parallel()
	for real, action := range map[string]plan.Action{"4.21": plan.Restart, "4.20": plan.Complete} { // that the platform has
		t.Run(string(action), func(t *testing.T) {
			t.Parallel()
			w := needsStorage(t)
			w.upgrade("west", "4.20", "4.21")
			w.Change("cache/west", in{"values": merged(w.Thing("cache/west")["values"].(in), in{"version": real})})
			_, err := w.capture(t.Context(), yes, baseRepository)
			w.Must(err)
			r := w.records()[cacheOnWest]
			if r.State, r.Error = store.Failed, (&store.Failure{Code: "demo.failed", Message: "It failed."}); action == plan.Restart {
				r.HandedOver = time.Time{}
			}
			w.Write(func(writer *store.Writer) error { return writer.Put(r) })
			w.Must(w.do(t.Context(), "plan", func(o *work) error {
				todo, err := o.Look(t.Context(), o.in.Commit, o.in.Files, o.in.Model, nil)
				if err == nil && (len(about(todo.Notes, cacheOnWest, "`version`")) != 1 || !slices.ContainsFunc(todo.Units, func(u *plan.Unit) bool { return u.ID == cacheOnWest && u.Action == action })) {
					t.Errorf("`plan` says %v", todo.Notes)
				}
				return err
			}))
			_, err = w.apply(t.Context())
			if now := w.records()[cacheOnWest]; !strings.Contains(everything(err), "(git.behind)") || now.State != store.Failed || now.Error.Code != "git.behind" {
				t.Errorf("the record is %+v: %s", now, everything(err))
			}
			if version := w.Thing("cache/west")["values"].(in)["version"]; version != real {
				t.Errorf("a refused run gets the version %v", version)
			}
			_, err = w.capture(t.Context(), yes)
			w.Must(err)
			_, err = w.apply(t.Context())
			w.Must(err)
			w.has("4.21")
		})
	}
}

// Only the content of the repository was captured, and then the cluster is lost. The programs would install the version of
// the binding, and Git has another one. Both ways that the message shows end well.
//
// Proves: GIT-89, CAPTURE-10, COPIES-10
func TestABuildWithAnotherValueThanGit(t *testing.T) {
	t.Parallel()
	const file, chart = "cache/clusters/west/operator/inputs.yaml", "cache/clusters/west/instance/values.yaml"
	for name, c := range map[string]struct {
		lost    bool // the repository too, and only its copy is left
		way     string
		version string
	}{
		"Git is right":                         {false, "Run `bootwright capture`, then `apply` again.", "4.21"},
		"the binding is right":                 {false, "When the binding is right, correct Git before that.", "4.20"},
		"a copy is right":                      {true, "Run `bootwright capture`, then `apply` again.", "4.21"},
		"the binding is right, and Git a copy": {true, "When the binding is right, correct Git before that.", "4.20"},
		"the binding is right, and nothing was pushed": {true, "When the binding is right, delete `gitops-repos/base/cache/clusters/west/instance/` and " +
			"`gitops-repos/base/cache/clusters/west/operator/` and commit that. Then run `apply` again.", "4.20"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := needsStorage(t)
			w.upgrade("west", "4.20", "4.21")
			_, err := w.capture(t.Context(), yes, baseRepository)
			w.Must(err)
			w.Lose("cluster/west")
			for _, machine := range []string{"machine/west-01", "machine/west-02"} { // others for them
				w.Change(machine, in{"power": "off", "disk": nil})
			}
			w.forget("KubernetesCluster/west")
			if c.lost {
				buildtest.Git(w, w.path("git/platform/base.git"), "update-ref", "-d", "refs/heads/main")
				w.forget(baseRepository)
			}

			said := about(w.notes("git.behind"), cacheOnWest, "`version` in `gitops-repos/base/"+file+"` and `gitops-repos/base/"+chart+"`")
			if len(said) != 1 {
				t.Fatalf("`plan` says %q", said)
			}
			if deletes := strings.Contains(c.way, "delete"); !deletes {
				if _, err = w.apply(t.Context()); strings.Count(everything(err), "(git.behind)") != 1 || w.Thing("cache/west") != nil {
					t.Fatal(everything(err))
				}
				if _, begun := w.records()[cacheOnWest]; begun {
					t.Error("the refused run has a record")
				}
				said[0] = everything(err)
			}
			if !strings.Contains(said[0], c.way) {
				t.Fatalf("it does not show the way %q: %s", c.way, said[0])
			}
			switch {
			case strings.Contains(c.way, "delete"):
				w.Must(os.RemoveAll(w.path("input/gitops-repos/base/cache/clusters/west/instance")))
				w.Must(os.RemoveAll(w.path("input/gitops-repos/base/cache/clusters/west/operator")))
				w.Commit()
			case strings.Contains(c.way, "correct"):
				w.inBranch([3]string{file, "4.21", "4.20"}, [3]string{chart, "4.21", "4.20"})
				fallthrough
			default:
				_, err = w.capture(t.Context(), yes)
				w.Must(err)
			}
			if said := w.notes("git.behind"); len(said) > 0 {
				t.Error("`plan` still says", said)
			}
			_, err = w.apply(t.Context())
			w.Must(err)
			w.has(c.version)
			if again, err := w.apply(t.Context()); err != nil || len(again) > 0 {
				t.Errorf("a second apply builds %q: %v", again, err)
			}
		})
	}
}
