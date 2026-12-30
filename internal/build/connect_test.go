package build

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

const (
	storageOnWest  = "AddonBinding/storage on KubernetesCluster/west"
	probeOnWest    = "AddonBinding/probe on KubernetesCluster/west"
	consumerOnWest = "AddonBinding/consumer on KubernetesCluster/west"
	engineOnWest   = "GitOpsEngine/engine on KubernetesCluster/west"
	forgeOnHub     = "AddonBinding/forge on KubernetesCluster/hub"
)

// uncopied leaves no copy of a repository, as when the folder of the copies was damaged and had to go.
func (w *world) uncopied() {
	w.Helper()
	w.must(os.RemoveAll(filepath.Dir(w.Store().CopiesWork())))
}

// loseStorage loses the storage cluster, whose member stands. Its record is forgotten, with those of what stood in it.
func (w *world) loseStorage() {
	w.Helper()
	w.Lose("storage/store")
	w.forget("StorageCluster/store")
}

// unscarred lets each rule work once more at a point that it has met.
func (w *world) unscarred() {
	w.Helper()
	w.must(os.RemoveAll(w.path("scars")))
	w.must(os.Mkdir(w.path("scars"), 0o755))
}

// logins gives the login of each repository that the engine of a cluster has.
func (w *world) logins(cluster string) (logins map[string]string) {
	w.Helper()
	data, err := os.ReadFile(w.path("logins-" + cluster))
	w.must(err)
	w.must(json.Unmarshal(data, &logins))
	return logins
}

// connects names the units that `plan` connects again.
func (w *world) connects() (units []string) {
	w.Helper()
	r := w.run(w.Context(), "plan")
	if r.failures() != "" {
		w.Fatal(r.failures())
	}
	for _, o := range r.Outcomes {
		if o.Log == "connect" {
			units = append(units, o.Unit)
		}
	}
	return units
}

// connected checks what the storage gives to `west`, and what goes on from there.
func (w *world) connected() {
	w.Helper()
	secret := func(namespace, name, part string) string {
		text, _ := kube.Text(w.APIs["west"].Get(kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: namespace, Name: name}), "data."+part), error(nil)
		value, err := base64.StdEncoding.DecodeString(text)
		w.must(err)
		return string(value)
	}
	key, token := w.Thing("object/store/ObjectUser/user")["key"], w.Thing("probe/KubernetesCluster/west")["token"]
	for what, pair := range map[string][2]any{
		"the login of the probe":    {secret("probe", "login", "password"), key},
		"the token of the probe":    {secret("probe", "token", "token"), token},
		"the token of the consumer": {secret("consumer", "token", "token"), token},
	} {
		if pair[0] != pair[1] {
			w.Errorf("%s is %v, and it must be %v", what, pair[0], pair[1])
		}
	}
	if left := w.connects(); left != nil {
		w.Errorf("these still wait: %q", left)
	}
}

// The storage cluster is lost and built again. The probe has a key of the old one, and the consumer has a token of the
// probe. So both are connected again, one after the other, and people can have changed what Git owns meanwhile.
//
// Proves: BUILD-4, BUILD-18, BUILD-21, BUILD-22, BUILD-23, DESTROY-86
func TestWhatUsesANewThingIsConnectedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	settings := kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "probe", Name: "settings"}
	changed := w.APIs["west"].Get(settings)
	changed["data"].(in)["class"] = "of the people"
	w.APIs["west"].Put(changed)
	objects := func(unit string) (uids []string) {
		for _, o := range w.record(unit).Objects {
			uids = append(uids, o.Kind+" "+o.Name+" "+o.UID)
		}
		return slices.Sorted(slices.Values(uids))
	}
	before, stands := w.record(probeOnWest), objects(probeOnWest)

	w.loseStorage()
	want := []string{"AddonBinding/storage on KubernetesCluster/hub", storageOnWest, probeOnWest, consumerOnWest, forgeOnHub}
	if got := w.connects(); !slices.Equal(sortedUnits(got), sortedUnits(want)) {
		t.Errorf("`plan` connects %q", got)
	}
	w.Change("probe/KubernetesCluster/west", in{"token": buildtest.ID()}) // its program gives another one now
	w.disturb(rule{Unit: probeOnWest, Operation: "program", Outputs: in{"address": "192.0.2.100"}})
	w.fresh("calls")
	w.APIs["west"].Writes = nil
	w.build()
	w.disturb()
	w.connected()

	for _, line := range w.APIs["west"].Writes {
		if !strings.Contains(line, "Secret") {
			t.Errorf("it writes something else than a Secret: %s", line)
		}
	}
	if got := kube.Text(w.APIs["west"].Get(settings), "data.class"); got != "of the people" {
		t.Errorf("what people changed is %q now", got)
	}
	if calls := w.called(probeOnWest); !slices.Equal(calls, []string{probeOnWest + " program"}) {
		t.Errorf("the calls of the probe are %q", calls)
	}
	after := w.record(probeOnWest)
	if after.State != store.Done || after.Made == before.Made || !after.HandedOver.Equal(before.HandedOver) || after.Facts["endpoint"] != "192.0.2.100" ||
		after.Outputs["check/address"] != "192.0.2.100" || !slices.Equal(after.Steps, before.Steps) || !slices.Equal(objects(probeOnWest), stands) {
		t.Errorf("the record was %+v\nand is %+v", before, after)
	}
	for _, call := range w.called("KubernetesCluster/west", engineOnWest, "GitServer/forge") { // nothing that these need is new
		if call != "KubernetesCluster/west read" { // to get into the cluster
			t.Errorf("one gets the call %s", call)
		}
	}
	w.fresh("calls")
	if w.build(); len(w.lines("calls")) > 0 {
		t.Errorf("the next `apply` makes calls: %q", w.lines("calls"))
	}
}

func sortedUnits(units []string) []string { return slices.Sorted(slices.Values(units)) }

// A step fails, in the middle or at the end. The unit stands, so it stays `done` with its values, and nothing of it is
// removed. Its record says why, and the next `apply` goes on. What needs it waits.
//
// Proves: BUILD-18, BUILD-21, BUILD-23
func TestALinkThatFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	w.loseStorage()
	w.build("ObjectUser/user", "StoragePool/volumes")
	old := w.Thing("probe/KubernetesCluster/west")["token"]
	w.Change("probe/KubernetesCluster/west", in{"token": buildtest.ID()})
	fails := func(code, about string) {
		t.Helper()
		before := w.record(probeOnWest)
		r := w.run(t.Context(), "apply")
		after := w.record(probeOnWest)
		if r.code(probeOnWest) != code || r.code(consumerOnWest) != "build.waits" || r.code(forgeOnHub) != "" {
			t.Errorf("%s: %s", about, r.failures())
		}
		if after.State != store.Done || after.Error == nil || after.Error.Code != code || after.Made != before.Made || after.HandedOver.IsZero() || len(after.Objects) != len(before.Objects) {
			t.Errorf("%s: the record is %+v", about, after)
		}
		for _, name := range after.Secrets {
			if w.Value(name).Parts == nil {
				t.Errorf("%s: the keyring has no %s", about, name)
			}
		}
		if waiting := w.record(consumerOnWest); waiting.State != store.Done || waiting.Error != nil {
			t.Errorf("%s: the record of the consumer is %+v", about, waiting)
		}
		if got := w.connects(); !slices.Equal(got, []string{probeOnWest, consumerOnWest}) {
			t.Errorf("%s: `plan` connects %q", about, got)
		}
	}

	w.disturb(rule{Unit: probeOnWest, Operation: "program", At: "begin", Do: "fail"})
	fails("demo.failed", "the program fails")
	alive := w.APIs["west"].Before
	w.APIs["west"].Before = func(verb string, ref kube.Ref) *kubetest.Refusal {
		if ref.Namespace == "probe" && ref.Name == "token" && verb != "get" {
			return &kubetest.Refusal{Status: 403, Reason: "Forbidden", Message: "a rule of the cluster forbids it"}
		}
		return alive(verb, ref)
	}
	fails("addons.refused", "the Secret after the program is refused")
	if token := string(w.Value("probe@west/check/token").Parts["token"]); token == old || token == "" {
		t.Errorf("the keyring does not have what the program gave: %q", token)
	}
	w.APIs["west"].Before = alive

	// An interrupt is no failure, so the record says nothing new.
	before := w.record(probeOnWest)
	ctx, stop := context.WithCancelCause(t.Context())
	w.fresh("disturbed")
	w.unscarred() // the program has failed at this point before
	w.disturb(rule{Unit: probeOnWest, Operation: "program", At: "begin", Do: "hang"})
	go func() {
		for ctx.Err() == nil && len(w.lines("disturbed")) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		stop(errors.New("the operator stops it"))
	}()
	if r := w.run(ctx, "apply"); r.Error != "the operator stops it" {
		t.Errorf("the command ends with `%s`: %s", r.Error, r.failures())
	}
	if after := w.record(probeOnWest); !reflect.DeepEqual(after, before) {
		t.Errorf("the record was %+v\nand is %+v", before, after)
	}
	w.disturb()

	w.build()
	w.connected()
	if after := w.record(probeOnWest); after.Error != nil {
		t.Errorf("the old error stays: %+v", after.Error)
	}
}

// The operator has replaced what the probe gave, and then the storage is lost. The probe stands, so its value is no reason to
// stop the build, and certainly none to remove it. The value stays, and a note names it. Only a probe that is built again
// is refused.
//
// Proves: SECRETS-114, SECRETS-117, BUILD-22
func TestAValueOfTheOperatorStaysWhenItsUnitIsConnected(t *testing.T) {
	t.Parallel()
	const key = "probe@west/check/token"
	w := newWorld(t)
	w.build()
	w.Ring(func(ring keyring.Ring) error {
		return ring.Set(key, keyring.Spec{Type: "opaque", Parts: []string{"token"}}, map[string][]byte{"token": []byte("of-the-operator")})
	})
	w.loseStorage()
	w.Change("probe/KubernetesCluster/west", in{"token": buildtest.ID()})
	w.fresh("calls")
	for _, command := range []string{"plan", "apply"} {
		r := w.run(t.Context(), command)
		if r.failures() != "" {
			t.Fatalf("`%s`: %s", command, r.failures())
		}
		at := slices.IndexFunc(r.Notes, func(e *fail.Error) bool { return e.Code == "secrets.value-invalid" })
		if at < 0 || r.Notes[at].Object != probeOnWest || !strings.Contains(r.Notes[at].Message, "`"+key+"`") || strings.Contains(r.Notes[at].Next, "destroy") {
			t.Errorf("`%s` notes %+v", command, r.Notes)
		}
	}
	if calls := w.called(probeOnWest); !slices.Equal(calls, []string{probeOnWest + " program"}) {
		t.Errorf("the calls of the probe are %q", calls)
	}
	if v := w.Value(key); v.From != keyring.Operator || string(v.Parts["token"]) != "of-the-operator" || !slices.Contains(w.record(probeOnWest).Secrets, key) {
		t.Errorf("the value is from %q now, and the record names %q", v.From, w.record(probeOnWest).Secrets)
	}
	token := w.APIs["west"].Get(kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "consumer", Name: "token"})
	if got := kube.Text(token, "data.token"); got != base64.StdEncoding.EncodeToString([]byte("of-the-operator")) {
		t.Errorf("the consumer has the token %q", got)
	}
	if left := w.connects(); left != nil {
		t.Errorf("these still wait: %q", left)
	}

	w.Write(func(writer *store.Writer) error {
		r := w.record(probeOnWest)
		r.State, r.HandedOver, r.Error = store.Failed, time.Time{}, &store.Failure{Code: "demo.failed", Message: "It failed."}
		return writer.Put(r)
	})
	if r := w.run(t.Context(), "plan"); r.Code != "secrets.value-invalid" {
		t.Errorf("a unit that is built again is not refused: %s", r.failures())
	}
}

// The pool of the volumes is built again, and the user of the object store is not. So the probe is connected again, and its
// login has no news. An administrator has changed that one since, and keeps what they made.
//
// Proves: BUILD-22
func TestASecretWithoutNewsStaysAsItIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	login := kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "probe", Name: "login"}
	changed := w.APIs["west"].Get(login)
	changed["data"].(in)["password"] = base64.StdEncoding.EncodeToString([]byte("of the administrator"))
	w.APIs["west"].Put(changed)
	w.Write(func(writer *store.Writer) error {
		r := w.record("StoragePool/volumes")
		r.Made = "another one"
		return writer.Put(r)
	})
	if got := w.connects(); !slices.Contains(got, probeOnWest) || slices.Contains(got, "ObjectUser/user") {
		t.Fatalf("`plan` connects %q", got)
	}
	w.APIs["west"].Writes = nil
	w.build()
	if got := kube.Text(w.APIs["west"].Get(login), "data.password"); got != kube.Text(changed, "data.password") {
		t.Errorf("the password is %q now", got)
	}
	if writes := strings.Join(w.APIs["west"].Writes, "\n"); strings.Contains(writes, "Secret/login") || !strings.Contains(writes, "Secret/token in consumer") {
		t.Errorf("it writes: %s", writes)
	}
	if left := w.connects(); left != nil {
		t.Errorf("these still wait: %q", left)
	}
}

// The command dies in the last look at the probe, after all of its steps. Then the storage is lost. The programs of the probe
// ran against the old one. So it counts as nothing that is complete: they run again, with what the new storage gives.
//
// Proves: BUILD-14, BUILD-19, BUILD-21
func TestATryThatEndedBeforeTheLoss(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.disturb(rule{Unit: probeOnWest, Operation: "read", At: "begin", Do: "kill"})
	if r := w.own("apply"); r.Error != "killed" {
		t.Fatalf("the command is not killed: %+v", r)
	}
	w.disturb()
	before := w.record(probeOnWest)
	if before.State != store.Working || len(before.Steps) != 4 {
		t.Fatalf("the probe has a step left: %+v", before)
	}
	w.loseStorage()
	w.Change("probe/KubernetesCluster/west", in{"token": buildtest.ID()})
	w.fresh("calls")
	w.build()
	if calls := w.called(probeOnWest); !slices.Contains(calls, probeOnWest+" program") || w.record(probeOnWest).Made == before.Made {
		t.Errorf("the calls of the probe are %q", calls)
	}
	w.connected()
}

// `destroy` of an add-on was cut before its first effect, so the add-on is complete after all. What it uses was lost meanwhile
// and is built again, so it is connected too, and says once that Git has another value. Without that loss, nothing
// happens to it. When the connect fails, the add-on is `done` all the same, and does not keep its engine from its work.
//
// Proves: BUILD-4, BUILD-18, BUILD-19, BUILD-21, BUILD-22, BUILD-23, HANDOVER-1
func TestACompleteRunUsesANewThing(t *testing.T) {
	t.Parallel()
	for name, lost := range map[string]bool{"it is new": true, "it is the same": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.build()
			const values = "probe/clusters/west/base/values.yaml"
			file := strings.ReplaceAll(w.branch(w.path("git/platform/base.git"))[values], `\n`, "\n")
			w.people("platform/base", map[string]string{values: strings.Replace(file, "class: ", "class: other-", 1)})
			w.capture("base", "platform/base")
			w.input()
			before := w.record(probeOnWest)
			cut, engine := before, w.record(engineOnWest)
			cut.State, cut.Destroying = store.Working, true
			engine.State = store.Working // so it has work too
			w.Write(func(writer *store.Writer) error { return errors.Join(writer.Put(cut), writer.Put(engine)) })
			if lost {
				w.loseStorage()
			}
			w.build("ObjectUser/user", storageOnWest)
			if says := w.run(t.Context(), "plan").action(probeOnWest); says != "complete" {
				t.Errorf("`plan` says %s", says)
			}
			if lost {
				w.disturb(rule{Unit: probeOnWest, Operation: "program", At: "begin", Do: "fail"})
				r := w.run(t.Context(), "apply")
				if r.code(probeOnWest) != "demo.failed" || r.code(engineOnWest) != "" || w.record(probeOnWest).State != store.Done {
					t.Errorf("a connect fails: %s, and the engine ends with `%s`", r.failures(), r.code(engineOnWest))
				}
				r.Notes = slices.DeleteFunc(r.Notes, func(e *fail.Error) bool { return e.Object != probeOnWest })
				if len(r.Notes) != 2 || !strings.Contains(r.Notes[1].Message, "other-") { // one before the question, one with the work
					t.Errorf("the notes are %q", r.notes())
				}
				w.disturb()
			}
			w.fresh("calls")
			w.build()
			w.connected()
			after := w.record(probeOnWest)
			if again := slices.Contains(w.called(probeOnWest), probeOnWest+" program"); after.State != store.Done || again != lost || (after.Made != before.Made) != lost {
				t.Errorf("its program runs: %v, and the record was %+v\nand is %+v", again, before, after)
			}
		})
	}
}

// A cluster is lost, and the operator gives an add-on another value before it is built again. Git still has the old one, and
// nobody ever captured that folder. The run is refused before its work, and not only when the engine takes over.
//
// Proves: GIT-89
func TestGitHasTheValueOfBefore(t *testing.T) {
	t.Parallel()
	const values = "probe/clusters/west/base/values.yaml"
	other := edit{"input-files/addons/probe.yaml", "    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n", "    values:\n      class: other\n"}
	w := newWorld(t)
	w.build()
	w.lose("west")
	w.input(other)
	for _, command := range []string{"plan", "apply"} {
		r := w.run(t.Context(), command)
		if note := r.noted("git.behind")[probeOnWest]; note == nil || !strings.Contains(note.Message, "`class` in `gitops-repos/base/"+values+"`") {
			t.Errorf("`%s` does not say it: %s %q", command, r.failures(), r.notes())
		}
		if command == "apply" && (r.code(probeOnWest) != "git.behind" || r.code(storageOnWest) != "") {
			t.Errorf("it ends with %s", r.failures())
		}
	}
	file := strings.ReplaceAll(w.branch(w.path("git/platform/base.git"))[values], `\n`, "\n")
	w.people("platform/base", map[string]string{values: strings.Replace(file, "class: fast", "class: other", 1)})
	w.capture("base", "platform/base")
	w.input(other)
	w.build()
	settings := w.APIs["west"].Get(kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "probe", Name: "settings"})
	if kube.Text(settings, "data.class") != "other" || w.record(probeOnWest).HandedOver.IsZero() {
		t.Errorf("after the correction in Git, it has %v", settings["data"])
	}
}

// People changed Git after the hand-over, and nobody captured it. The program of an add-on works with the values of the
// input, so connecting it now would take the change back.
//
// Proves: BUILD-22, BUILD-23, GIT-89
func TestConnectingTakesNothingBack(t *testing.T) {
	t.Parallel()
	toShared := edit{"input-files/addons/probe.yaml", "repositoryRef: base", "repositoryRef: shared"} // not where the add-on is that it needs
	w := newWorld(t)
	w.input(toShared)
	w.build()
	w.people("teams/shared", map[string]string{"probe/clusters/west/base/note.yaml": "of: the people\n"})
	w.loseStorage()
	before := w.record(probeOnWest)
	if r := w.run(t.Context(), "plan"); r.Error != "" || r.action(probeOnWest) != "connect" || r.noted("git.behind")[probeOnWest] == nil {
		t.Error("`plan` does not say that the branch moved:", r.failures(), r.notes())
	}
	w.fresh("calls")
	w.APIs["west"].Writes = nil
	r := w.run(t.Context(), "apply")
	after := w.record(probeOnWest)
	if r.code(probeOnWest) != "git.behind" || r.code(consumerOnWest) != "build.waits" || r.code(storageOnWest) != "" || r.code(forgeOnHub) != "" {
		t.Error("it is connected, or something else waits for it:", r.failures())
	}
	if after.State != store.Done || after.Error == nil || after.Error.Code != "git.behind" || after.Made != before.Made {
		t.Errorf("the record is %+v", after)
	}
	if calls := w.called(probeOnWest); len(calls) > 0 || slices.ContainsFunc(w.APIs["west"].Writes, func(line string) bool { return strings.Contains(line, "probe") }) {
		t.Errorf("the refused run changes something: %q %q", calls, w.APIs["west"].Writes)
	}
	w.capture("shared", "teams/shared")
	w.input(toShared)
	w.build()
	w.connected()
	if after := w.record(probeOnWest); after.Error != nil {
		t.Errorf("the old error stays: %+v", after.Error)
	}
}

// Only a part of the platform is wanted now. The rest waits for a command that takes it.
//
// Proves: BUILD-5, BUILD-21
func TestAPartIsConnected(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	w.loseStorage()
	w.build("ObjectUser/user")
	w.fresh("calls")
	w.build(probeOnWest)
	// The machines of west are virtual ones, and need the storage add-on of hub. So only these two are left out.
	if got := w.connects(); !slices.Equal(got, []string{consumerOnWest, forgeOnHub}) {
		t.Errorf("`plan` still connects %q", got)
	}
	if calls := w.called(probeOnWest); !slices.Contains(calls, probeOnWest+" program") {
		t.Errorf("the probe gets the calls %q", calls)
	}
	w.build()
	w.connected()
}

// The command dies after each effect, output and write while it connects. A unit that stood stands all the time.
//
// Proves: BUILD-17, BUILD-23, CALLS-17
func TestConnectingGoesOnFromEveryPoint(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build()
	w.loseStorage()
	w.Change("probe/KubernetesCluster/west", in{"token": buildtest.ID(), "size": "large"}) // so that the program changes something
	w.unscarred()
	w.disturb(hurt("ObjectUser/user", probeOnWest, consumerOnWest)...)
	w.walk(func(int) {
		for _, unit := range []string{storageOnWest, probeOnWest, consumerOnWest, engineOnWest, "KubernetesCluster/west"} {
			if r := w.record(unit); r.State != store.Done || r.HandedOver.IsZero() && r.Unit == probeOnWest {
				t.Fatalf("the record of %s is %+v", unit, r)
			}
		}
	}, "apply")
	points := strings.Join(w.lines("disturbed"), "\n")
	for _, point := range []string{"fail " + probeOnWest + " program", "kill " + probeOnWest + " program", "kill after write: " + consumerOnWest + ": done, uses what stands now true"} {
		if !strings.Contains(points, point) {
			t.Errorf("nothing happened at `%s`:\n%s", point, points)
		}
	}
	w.disturb()
	w.connected()
	undisturbed(t)
	w.same(w.state(), reference.built)
}

// One machine of a cluster is lost and built again. The cluster stands with the other one, and nothing that uses it follows.
//
// Proves: BUILD-21
func TestAMemberIsBuiltAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.input(onOther)
	w.build("KubernetesCluster/west")
	for _, thing := range []string{"machine/west-02", "disk/west-02"} {
		w.must(os.Remove(w.path(buildtest.File(thing))))
	}
	w.forget("Machine/west-02")
	alone := func() map[string]string {
		b, end, err := w.open("plan")
		w.must(err)
		defer end()
		work, err := look(t.Context(), b, "KubernetesCluster/west")
		w.must(err)
		return b.Alone(work)
	}
	if alone := alone(); len(alone) != 1 || alone["Machine/west-02"] != "KubernetesCluster/west" {
		t.Errorf("the machines without their cluster are %q", alone)
	}
	w.fresh("calls")
	w.build("KubernetesCluster/west")
	if calls := w.called("KubernetesCluster/west"); len(calls) > 0 || w.record("Machine/west-02").State != store.Done {
		t.Errorf("the cluster gets the calls %q, and the record is %+v", calls, w.record("Machine/west-02"))
	}
	if alone := alone(); len(alone) > 0 {
		t.Errorf("a finished machine is no news: %q", alone)
	}
}

// The cluster with the Git server burns down, and nobody has captured what is in Git. The other cluster stands with its
// engine, which knows neither the new server nor its logins. Nothing there is new, and still the engine gets every login
// that it reads with, and Git gets the content of both clusters again.
//
// Proves: BUILD-20, BUILD-21, BUILD-22, BUILD-23, DESTROY-86, GIT-90, HANDOVER-9
func TestAClusterIsLostAndBuiltAgain(t *testing.T) {
	t.Parallel()
	for name, copies := range map[string]bool{"with the copies": true, "without a copy": false} {
		t.Run(name, func(t *testing.T) { t.Parallel(); isLostAndBuiltAgain(t, copies) })
	}
}

func isLostAndBuiltAgain(t *testing.T, copies bool) {
	fresh := newWorld(t)
	fresh.input(onOther)
	fresh.build()
	w := newWorld(t)
	w.input(onOther)
	w.build()
	before := w.record(engineOnWest)

	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil}) // new hardware
	w.forget("Machine/hub-01")
	if !copies {
		w.uncopied()
	}
	if got := w.connects(); !slices.Equal(got, []string{engineOnWest}) {
		t.Errorf("`plan` connects %q", got)
	}
	w.fresh("calls")
	w.APIs["west"].Writes = nil
	w.disturb(rule{Unit: engineOnWest, Operation: "activate", At: "begin", Do: "fail"})
	if r := w.run(t.Context(), "apply"); r.code(engineOnWest) != "demo.failed" || w.record(engineOnWest).State != store.Done || w.record(engineOnWest).Error == nil {
		t.Errorf("%s, and the record is %+v", r.failures(), w.record(engineOnWest))
	}
	if got := w.connects(); !slices.Equal(got, []string{engineOnWest}) {
		t.Errorf("after the failure, `plan` connects %q", got)
	}
	w.build()
	if after := w.record(engineOnWest); after.State != store.Done || after.Error != nil || after.Made == before.Made {
		t.Errorf("the record is %+v", after)
	}
	for _, call := range w.called(storageOnWest, probeOnWest, consumerOnWest, "KubernetesCluster/west") {
		if !strings.HasSuffix(call, " read") {
			t.Errorf("what does not use the lost cluster gets the call %s", call)
		}
	}
	if len(w.APIs["west"].Writes) > 0 {
		t.Errorf("these objects of west change: %q", w.APIs["west"].Writes)
	}
	logins := w.logins("west")
	for name, want := range map[string]any{"base": w.Thing("project/platform/base")["reader"], "engines": w.Thing("project/platform/engines")["reader"], "shared": "a-token-that-reads"} {
		if logins[name] != want {
			t.Errorf("the engine reads %s with %q, and its login is %q", name, logins[name], want)
		}
	}
	w.same(w.state(), fresh.state())
}

// The storage and the cluster with the Git server are lost at once. An add-on of west cannot be connected, but it is `done`
// all the same. So it does not keep the engine from its new logins.
//
// Proves: BUILD-21, BUILD-23, HANDOVER-1
func TestAnEngineDoesNotWaitForALink(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.input(onOther)
	w.build()
	before := w.record(engineOnWest)
	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
	w.forget("Machine/hub-01")
	w.loseStorage()
	w.disturb(rule{Unit: probeOnWest, Operation: "program", At: "begin", Do: "fail"})
	r := w.run(t.Context(), "apply")
	if r.code(probeOnWest) != "demo.failed" || r.code(consumerOnWest) != "build.waits" || r.code(engineOnWest) != "" || w.record(engineOnWest).Made == before.Made {
		t.Errorf("%s, and the engine ends with `%s`", r.failures(), r.code(engineOnWest))
	}
	if got := w.connects(); !slices.Equal(got, []string{probeOnWest, consumerOnWest}) {
		t.Errorf("`plan` still connects %q", got)
	}
	w.build()
	w.connected()
}

// The same, but the engine files were captured, and perhaps the content too. So the new server gets what Git had, and Git has
// owned the add-ons of west all the time.
//
// Proves: BUILD-22, BUILD-23, GIT-90
func TestACapturedClusterIsLost(t *testing.T) {
	t.Parallel()
	for name, captured := range map[string]map[string]string{
		"everything":       {"base": "platform/base", "engines": "platform/engines"},
		"the engine files": {"engines": "platform/engines"},
	} {
		t.Run(name, func(t *testing.T) { t.Parallel(); capturedIsLost(t, captured) })
	}
}

func capturedIsLost(t *testing.T, captured map[string]string) {
	w := newWorld(t)
	w.input(onOther)
	w.build()
	const file = "probe/clusters/west/base/note.yaml"
	if captured["base"] != "" {
		w.people("platform/base", map[string]string{file: "of the people"})
	}
	for name, project := range captured {
		w.capture(name, project)
	}
	engines, base := w.branch(w.path("git/platform/engines.git")), w.branch(w.path("git/platform/base.git"))
	w.input(onOther)
	before := map[string]store.Record{storageOnWest: w.record(storageOnWest), probeOnWest: w.record(probeOnWest), consumerOnWest: w.record(consumerOnWest)}

	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
	w.forget("Machine/hub-01")
	w.disturb(hurt("GitRepository/base", "GitRepository/engines")...)
	w.walk(func(int) {}, "apply")
	w.disturb()
	for unit, was := range before {
		if now := w.record(unit); !now.HandedOver.Equal(was.HandedOver) || now.Offered || now.Made != was.Made {
			t.Errorf("the record of %s was %+v\nand is %+v", unit, was, now)
		}
	}
	if now := w.branch(w.path("git/platform/base.git")); !maps.Equal(now, base) {
		t.Errorf("Git had %q\nand has %q", base, now)
	}
	if now := w.branch(w.path("git/platform/engines.git")); !maps.Equal(now, engines) {
		t.Errorf("the engine files were %q\nand are %q", engines, now)
	}
	if one := w.copy("base"); one.Input != one.Commit {
		t.Errorf("Bootwright pushed it, and the copy says %+v", one)
	}
	if login := w.logins("west")["base"]; login == "" || login != w.Thing("project/platform/base")["reader"] {
		t.Errorf("the engine reads with %q", login)
	}
}

// While Git is built again, a cluster that has some of its content gives no answer. The copy still has this content. Without
// one it follows as soon as the cluster answers.
//
// Proves: COPIES-10, GIT-90, GIT-95
func TestAClusterIsSilentWhenGitIsNew(t *testing.T) {
	t.Parallel()
	for name, copies := range map[string]bool{"with the copies": true, "without a copy": false} {
		t.Run(name, func(t *testing.T) { t.Parallel(); silentWhenGitIsNew(t, copies) })
	}
}

func silentWhenGitIsNew(t *testing.T, copies bool) {
	fresh := newWorld(t)
	fresh.input(onOther)
	fresh.build()
	w := newWorld(t)
	w.input(onOther)
	w.build()
	w.Lose("cluster/hub")
	w.Change("machine/host-hub-01", in{"power": "off", "disk": nil})
	w.forget("Machine/hub-01")
	if !copies {
		w.uncopied()
	}
	alive := w.APIs["west"].Before
	w.APIs["west"].Before = func(string, kube.Ref) *kubetest.Refusal { return &kubetest.Refusal{Status: 503, Message: "it is dead"} }
	r := w.run(t.Context(), "apply")
	told := func(n *fail.Error) bool { return strings.Contains(n.Message, "The content of "+storageOnWest+" ") }
	if r.code("GitRepository/base") != "" || r.code(engineOnWest) != "safety.unknown" || slices.ContainsFunc(r.Notes, told) == copies || w.record(storageOnWest).State != store.Done {
		t.Errorf("%s, and the notes %q", r.failures(), r.notes())
	}
	if _, there := w.branch(w.path("git/platform/base.git"))["storage-class/clusters/west/class/kustomization.yaml"]; there != copies {
		t.Error("the content of the silent cluster is in Git:", there)
	}
	w.APIs["west"].Before = alive
	w.build()
	w.same(w.state(), fresh.state())
}
