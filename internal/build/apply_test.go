package build

import (
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// failures names everything that went wrong in a command. A unit that waits for another one is not named.
func (r report) failures() string {
	text := r.Error
	for _, o := range r.Outcomes {
		if !o.Done && o.Err != nil && o.Err.Code != "build.waits" {
			text += "\n" + o.Err.Error() + "\n   " + strings.Join(o.Err.Detail, "\n   ")
		}
	}
	return text
}

// code tells how one unit ended: empty when it is done, or gone.
func (r report) code(unit string) string {
	for _, o := range r.Outcomes {
		if o.Unit == unit && o.Err != nil {
			return o.Err.Code
		}
	}
	return r.Code
}

// action tells what `plan` calls a unit.
func (r report) action(unit string) string {
	at := slices.IndexFunc(r.Outcomes, func(o Outcome) bool { return o.Unit == unit })
	return r.Outcomes[at].Log
}

// build runs `apply` for some units, or for all. It must work.
func (w *world) build(units ...string) {
	w.Helper()
	if r := w.run(w.Context(), "apply", units...); r.failures() != "" {
		w.Fatal(r.failures())
	}
}

// refused runs a command for a unit that must end with this code and change nothing.
func (w *world) refused(code, command, unit string) {
	w.Helper()
	w.fresh("effects")
	r := w.run(w.Context(), command, unit)
	if got := r.code(unit); got != code {
		w.Errorf("%s of %s ends with `%s`, not with `%s`: %s", command, unit, got, code, r.failures())
	}
	if effects := w.fresh("effects"); len(effects) > 0 {
		w.Errorf("%s of %s is refused with `%s`, and changes something: %v", command, unit, code, effects)
	}
	if broken := w.lines("broken"); len(broken) > 0 {
		w.Fatal(broken)
	}
}

func (w *world) record(unit string) store.Record {
	w.Helper()
	records, err := w.Store().Records()
	w.must(err)
	return records[unit]
}

// calls names the calls for some units, without the machines that a flow works on.
func (w *world) called(units ...string) []string {
	return slices.DeleteFunc(w.lines("calls"), func(line string) bool {
		return !slices.ContainsFunc(units, func(unit string) bool { return strings.HasPrefix(line, unit+" ") })
	})
}

// Proves: BUILD-9, BUILD-10, BUILD-14, BUILD-17, BUILD-18
func TestOneUnitHangsAndTheOthersGoOn(t *testing.T) {
	t.Parallel()
	const slow = "StorageCluster/store"
	w := newWorld(t)
	b, end, err := w.open("plan")
	w.must(err)
	work, err := look(t.Context(), b)
	w.must(err)
	end()
	waits := map[string]bool{slow: true} // with everything that needs it
	for _, u := range work.Units {
		if slices.ContainsFunc(slices.Concat(u.Needs, u.After), func(id string) bool { return waits[id] }) {
			waits[u.ID] = true
		}
	}
	if len(waits) < 10 || len(work.Units)-len(waits) < 10 {
		t.Fatalf("%d units wait, and %d do not", len(waits), len(work.Units)-len(waits))
	}

	ctx, stop := context.WithCancelCause(t.Context())
	var left atomic.Int64
	left.Store(int64(len(work.Units) - len(waits)))
	w.show.Started = func(unit string) {
		if ctx.Err() != nil {
			t.Errorf("%s starts after the interrupt", unit)
		}
	}
	w.show.Ended = func(string, error) { left.Add(-1) }
	w.disturb(rule{Unit: slow, Operation: "create", At: "begin", Do: "hang"})
	go func() {
		for end := time.Now().Add(time.Minute); left.Load() > 0 || len(w.lines("disturbed")) == 0; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				stop(errors.New("a unit waits for something that it does not need"))
				return
			}
		}
		stop(errors.New("the operator stops it"))
	}()
	r := w.run(ctx, "apply")
	if r.Error != "the operator stops it" {
		t.Errorf("the command ends with: %s", r.Error)
	}
	for _, o := range r.Outcomes {
		if o.Done == waits[o.Unit] {
			t.Errorf("%s: done is %v: %v", o.Unit, o.Done, o.Err)
		}
	}
	if len(r.Outcomes) != len(work.Units) {
		t.Errorf("it tells of %d units", len(r.Outcomes))
	}
	if r := w.record(slow); r.State != store.Working {
		t.Errorf("the record of the ended unit is %s", r.State)
	}

	// Two units that use the same cluster do not run at the same time, although both are ready.
	w.disturb(rule{Unit: "StoragePool/volumes", Operation: "create", At: "begin", Do: "slow"}, rule{Unit: "ObjectGateway/objects", Operation: "create", At: "begin", Do: "slow"})
	var mu sync.Mutex
	inside := map[string]bool{}
	together := func(unit string, now bool) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(unit, "StoragePool/") || strings.HasPrefix(unit, "Object") {
			if inside[unit] = now; now && inside["StoragePool/volumes"] && inside["ObjectGateway/objects"] {
				t.Error("both units use the cluster at the same time")
			}
		}
	}
	w.show = Show{Started: func(unit string) { together(unit, true) }, Ended: func(unit string, err error) { together(unit, false) }}
	w.build()
	undisturbed(t)
	w.same(w.state(), reference.built)
}

// Proves: BUILD-2, SECRETS-27, SECRETS-28, SECRETS-32, OS-59, CONTROLLER-78, CONTROLLER-84
func TestRefusedBeforeTheFirstEffect(t *testing.T) {
	t.Parallel()
	for name, one := range map[string]struct {
		code  string
		spoil func(w *world)
	}{
		"a Secret without a value": {"secrets.value-missing", func(w *world) {
			w.Ring(func(ring keyring.Ring) error { delete(ring, "Secret/hardware"); return nil })
		}},
		"a value that ended": {"secrets.expired", func(w *world) {
			w.Ring(func(ring keyring.Ring) error {
				v := ring["Secret/hardware"]
				v.Expires = time.Now().Add(-time.Hour)
				ring["Secret/hardware"] = v
				return nil
			})
		}},
		"a value that a unit would replace": {"secrets.value-invalid", func(w *world) {
			w.Set(map[string]map[string]string{"user-key": {"username": "somebody", "password": "of-the-operator"}})
		}},
		"another image":          {"os.image", func(w *world) { w.must(os.WriteFile(w.path("system.iso"), []byte("another"), 0o600)) }},
		"a program is not there": {"demo.download", func(w *world) { w.tools = fail.New("demo.download", "The mirror does not answer.") }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			one.spoil(w)
			r := w.run(t.Context(), "apply")
			if r.Code != one.code || len(r.Outcomes) > 0 {
				t.Errorf("it ends with `%s`: %s", r.Code, r.failures())
			}
			records, err := w.Store().Records()
			w.must(err)
			if effects := w.lines("effects"); len(effects)+len(records) > 0 || w.Value("Secret/authority").Parts != nil {
				t.Errorf("it changes something: %v, %v", effects, records)
			}
		})
	}
}

// A unit would give a value that is there already. The message names a way that exists, and this way works: for a value that
// came before the unit another Secret, and for one that replaced the value of the unit its removal.
//
// Proves: SECRETS-114
func TestTheWayOutOfAValueThatIsThere(t *testing.T) {
	t.Parallel()
	const user, key = "ObjectUser/user", "Secret/user-key"
	w := newWorld(t)
	theirs := func(name string) {
		w.Set(map[string]map[string]string{name: {"username": "mine", "password": "of-the-operator"}})
	}
	says := func(way string) {
		t.Helper()
		b, end, err := w.open("plan")
		w.must(err)
		defer end()
		_, err = look(t.Context(), b, user)
		if all := fail.All(err); len(all) != 1 || all[0].Code != "secrets.value-invalid" || all[0].Object != user || all[0].Next != way {
			t.Fatalf("not %q: %+v", way, all)
		}
	}
	names := func(other string) { // the unit gives this one, and the input declares both
		const name = "  name: user-key\n"
		w.input(edit{"input-files/storage/user.yaml", "accessKeyRef: user-key", "accessKeyRef: " + other},
			edit{"input-files/secrets.yaml", name, "  name: " + other +
				"\nspec:\n  type: usernamePassword\n---\napiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata:\n" + name})
	}
	names("their-key")
	theirs("their-key")
	says("Declare another Secret in the input, and name that one in ObjectUser/user.")
	w.input()
	w.build(user)
	if v := w.Value(key); v.From != user || w.Value("Secret/their-key").From != keyring.Operator {
		t.Errorf("the value is from %q", v.From)
	}

	theirs("user-key")
	w.disturb(rule{Unit: user, Operation: "remove", At: "begin", Do: "fail"})
	if r := w.run(t.Context(), "destroy", user); r.code(user) != "demo.failed" {
		t.Fatal(r.failures())
	}
	w.disturb()
	const removal = "When nobody needs this unit, run `bootwright destroy --name ObjectUser/user`: it deletes the value too."
	says(removal)
	names("another-key") // the next try would first remove what the last one left, and this value with it
	says(removal)
	if r := w.run(t.Context(), "destroy", user); r.failures() != "" || w.Value(key).Parts != nil {
		t.Errorf("the value stays: %s", r.failures())
	}
	w.input()
	w.build(user)
}

// A look can be the first use of a cluster that others run, and so can a command for a machine. No state holds this commit
// yet, and the operator can still correct it, so no record may name it.
//
// Proves: BUILD-2, CLUSTERS-27, MACHINES-41
func TestALookRecordsNothing(t *testing.T) {
	t.Parallel()
	const machine, other = "Machine/tools-01", "KubernetesCluster/other"
	w := newWorld(t)
	w.input(onOther)
	b, end, err := w.open("apply")
	w.must(err)
	work, err := look(t.Context(), b, machine)
	w.must(err)
	if err := b.Power(t.Context(), work.source.model, work.source.model.Object("Machine", "tools-01"), true); err == nil {
		t.Error("a machine that is not there is on")
	}
	end()
	records, err := w.Store().Records()
	w.must(err)
	if calls := w.fresh("calls"); len(records) > 0 || !slices.Contains(calls, other+" read") {
		t.Errorf("after the calls %v there are the records %v", calls, records)
	}
	w.build(machine)
	if r, first := w.record(machine), w.record(other); first.State != store.Done || first.Outputs["uid"] == nil || first.Built.Commit != r.Built.Commit {
		t.Errorf("the record of the cluster is %+v", first)
	}
	if calls := w.fresh("calls"); len(slices.DeleteFunc(calls, func(call string) bool { return call != other+" read" })) != 2 {
		t.Error("the cluster must prove itself again after the question")
	}
}

// Proves: BUILD-11, CALLS-17
func TestWithoutARecordNothingChanges(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can write everywhere")
	}
	const unit = "StorageCluster/store"
	w := newWorld(t)
	w.build("Machine/store-01")
	records := w.path("store/contexts", w.name, "records")
	w.must(os.Chmod(records, 0o500))
	w.refused("internal", "apply", unit)
	w.must(os.Chmod(records, 0o700))
	w.disturb(rule{Unit: unit, Operation: "create", At: "begin", Do: "lock"}) // `create` gives an id before it makes something
	w.refused("internal", "apply", unit)
	w.must(os.Chmod(records, 0o700))
	w.disturb()
	w.build(unit)
}

// Proves: BUILD-12, BUILD-13, CALLS-4, DEFINITIONS-8, DEFINITIONS-38
func TestNothingIsDoneByMistake(t *testing.T) {
	t.Parallel()
	const storage, cluster = "StorageCluster/store", "KubernetesCluster/hub"
	w := newWorld(t)
	w.build("Machine/store-01")
	for _, one := range []struct {
		code string
		rule rule
	}{
		{"demo.failed", rule{Unit: storage, Operation: "create", At: "after begin", Do: "fail", Always: true}},
		{"calls.no-result", rule{Unit: storage, Operation: "create", At: "after begin", Do: "die", Always: true}},
		{"calls.no-result", rule{Unit: storage, Operation: "create", Outputs: in{"clusterID": 5}}},
		{"calls.no-result", rule{Unit: storage, Operation: "read", Answer: "present", Instead: "present", Outputs: in{"clusterID": nil}}}, // it is left out
		{"build.failed", rule{Unit: storage, Operation: "read", Answer: "partial", Instead: "present"}},
		{"calls.not-as-declared", rule{Unit: storage, Operation: "read", Answer: "present", Instead: "present",
			Outputs: in{"declared": in{"StorageCluster.spec.config.release": "2"}}}},
		{"calls.not-as-declared", rule{Unit: cluster, Operation: "read", Answer: "present", Instead: "present", // nobody knows its version
			Outputs: in{"declared": in{"KubernetesCluster.spec.versoin": "1.0", "StorageCluster.spec.version": "1.0"}}}},
	} {
		unit := one.rule.Unit
		w.disturb(one.rule)
		r := w.run(t.Context(), "apply", unit)
		now := w.record(unit)
		if r.code(unit) != one.code || now.State != store.Failed || now.Error == nil || now.Error.Code != one.code || now.Error.Message == "" {
			t.Errorf("%+v: it ends with `%s`, and the record says %s: %+v", one.rule, r.code(unit), now.State, now.Error)
		}
		if text, err := os.ReadFile(w.path("store/contexts", w.name, "logs", now.Log)); err != nil {
			t.Errorf("%+v: the log %s: %v %s", one.rule, now.Log, err, text)
		}
	}
	w.disturb()
	w.build(storage, cluster)
	if r := w.record("Machine/store-01"); len(r.Outputs) == 0 || len(r.Facts) > 0 {
		t.Errorf("others can read what no definition lists: %v of %v", r.Facts, r.Outputs)
	}
}

// A `destroy` was cut before it began to remove this cluster, and the `apply` after it fails at a medium.
//
// Proves: BUILD-19, DESTROY-89
func TestAFinishedClusterIsNotRemovedAnyMore(t *testing.T) {
	t.Parallel()
	const unit, member = "KubernetesCluster/hub", "Machine/hub-01"
	w := newWorld(t)
	w.build(unit)
	r := w.record(unit)
	r.State, r.Destroying = store.Working, true
	of := w.record(member)
	of.Outputs["medium"] = "of the install"
	w.Write(func(writer *store.Writer) error { return errors.Join(writer.Put(r), writer.Put(of)) })
	w.disturb(rule{Unit: member, Operation: "eject", At: "begin", Do: "fail"})
	if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" || w.record(unit).Destroying {
		t.Errorf("%s, and the record is %+v", r.failures(), w.record(unit))
	}
}

// Proves: CALLS-4
func TestAFieldThatReadLeavesOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	b, end, err := w.open("plan")
	w.must(err)
	defer end()
	s, err := present(t.Context(), b)
	w.must(err)
	for _, one := range []struct {
		unit, module string
		reads        []string
		declared     in // what is there and right
	}{
		{"KubernetesCluster/west", "KubernetesCluster", []string{"nodes[].role", "nodes[].fqdn", "endpoints.api.address", "config.labels", "networks"},
			in{`nodes[name="node-1"].role`: "controlPlane", "nodes[name=node-2].role": "worker", "endpoints.api.address": "192.0.2.100", "config.labels": "small"}},
		{"Machine/store-01", "MachineOS", []string{"version"}, in{"version": s.model.Object("MachineOS", "system").Get("spec.version")}},
	} {
		work := b.try(s, plan.Find(s.model, one.unit))
		about := work.declares(one.module)
		about.Spec["networks"] = in{} // it says nothing
		with, declared := work.service(one.module, work.Object).with, in{}
		with.Reads = nil
		for _, path := range one.reads {
			with.Reads = append(with.Reads, one.module+".spec."+path)
		}
		for path, value := range one.declared {
			declared[one.module+".spec."+path] = value
		}
		found := &call.Result{Answer: "present", Outputs: in{"declared": declared}}
		if err := work.asDeclared(found); err != nil {
			t.Errorf("%s: all is as declared, and it says %v", one.unit, err)
		}
		for path, value := range declared {
			delete(declared, path)
			_, field, _ := strings.Cut(general(path), ".")
			want := about.ID() + " " + field + ": `read` does not say what it is."
			if err := work.asDeclared(found); fail.Code(err) != "calls.not-as-declared" || !strings.Contains(err.Error(), want) {
				t.Errorf("without %s it says %v", path, err)
			}
			declared[path] = value
		}
	}
}

// Proves: BUILD-19, DESTROY-89
func TestAUnitThatIsFinishedAfterAllIsOnlyRead(t *testing.T) {
	t.Parallel()
	const unit = "StorageCluster/store"
	w := newWorld(t)
	w.build("Machine/store-01")
	w.disturb(rule{Unit: unit, Operation: "create", At: "after member store-01", Do: "kill"})
	if r := w.own("apply", unit); r.Error != "killed" || w.record(unit).State != store.Working {
		t.Fatalf("%s, and its record is %s", r.failures(), w.record(unit).State)
	}
	r := w.record(unit)
	r.Destroying = true // and a `destroy` was cut before it began to remove what this unit goes with
	w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	w.fresh("calls")
	w.build(unit)
	if got := w.called(unit); !slices.Equal(got, []string{unit + " read", unit + " read"}) { // one for the question, and one after it
		t.Errorf("it is not only read: %v", got)
	}
	if r := w.record(unit); r.State != store.Done || r.Outputs["clusterID"] != w.Thing("storage/store")["id"] {
		t.Errorf("the record: %+v", r)
	}
}

// The members install each other, also when the command ends. What the last step sets is still missing then.
//
// Proves: BUILD-19, CALLS-17
func TestAClusterThatIsFinishedAfterAllGetsItsLastStep(t *testing.T) {
	t.Parallel()
	const unit = "KubernetesCluster/hub"
	w := newWorld(t)
	w.disturb(rule{Unit: unit, Operation: "create", At: "begin", Do: "kill"})
	if r := w.own("apply", unit); r.Error != "killed" || w.record(unit).State != store.Working {
		t.Fatalf("%s, and its record is %s", r.failures(), w.record(unit).State)
	}
	w.disturb(rule{Unit: unit, Operation: "create", At: "begin", Do: "fail", Always: true})
	if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" || w.record(unit).State != store.Failed {
		t.Errorf("%s, and its record is %s", r.failures(), w.record(unit).State)
	}
	w.disturb()
	w.fresh("calls")
	w.build(unit)
	if got := w.called(unit); !slices.Equal(got, []string{unit + " read", unit + " read", unit + " create"}) || w.record(unit).State != store.Done {
		t.Errorf("its record is %s, after %v", w.record(unit).State, got)
	}
	if hub := w.Thing("cluster/hub"); hub["closed"] != true {
		t.Errorf("the last step has no effect: %v", hub)
	}
}

// The cluster went on alone after a cut `wait`, so nothing gave its identity. The record gets it from `read`: later calls
// tell by it that this is the same cluster, and that all its steps ran.
//
// Proves: BUILD-19, CLUSTERS-14
func TestAClusterThatWentOnAloneIsKnownByItsIdentity(t *testing.T) {
	t.Parallel()
	const unit = "KubernetesCluster/hub"
	w := newWorld(t)
	w.disturb(rule{Unit: unit, Operation: "wait", At: "begin", Do: "kill"})
	if r := w.own("apply", unit); r.Error != "killed" || w.record(unit).Outputs["clusterID"] != nil {
		t.Fatalf("%s, and its record is %+v", r.failures(), w.record(unit))
	}
	for i := 0; i < 500 && w.Thing("cluster/hub") == nil; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	w.disturb(rule{Unit: unit, Operation: "create", At: "begin", Do: "fail", Always: true})
	if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" || w.record(unit).Outputs["clusterID"] != nil {
		t.Errorf("%s: its last step is missing, and its record is %+v", r.failures(), w.record(unit))
	}
	w.disturb()
	w.fresh("calls")
	w.build(unit)
	if r := w.record(unit); r.State != store.Done || r.Outputs["clusterID"] == nil || r.Outputs["clusterID"] != w.Thing("cluster/hub")["id"] {
		t.Errorf("its record is %+v, after %v", r, w.called(unit))
	}
}

// asked gives what the question says about one unit.
func asked(work *Work, unit string) *plan.Unit {
	return work.Units[slices.IndexFunc(work.Units, func(u *plan.Unit) bool { return u.ID == unit })]
}

// things gives the real things, without what Bootwright knows about them.
func (w *world) things() []string {
	return slices.DeleteFunc(w.state(), func(line string) bool { return !strings.HasPrefix(line, "thing ") })
}

// halfMade gives a world in which everything of a unit is made and saved, but the last `read` still finds it half made.
func halfMade(t *testing.T, unit string) *world {
	w := newWorld(t)
	w.disturb(rule{Unit: unit, Operation: "read", Answer: "partial", Instead: "present"})
	if r := w.run(t.Context(), "apply", unit); r.code(unit) != "build.failed" {
		t.Fatal(r.failures())
	}
	return w
}

// keeps does what a question showed. This would remove the unit, and the question did not say so.
func (w *world) keeps(unit string, b *Builder, work *Work) {
	w.Helper()
	before := w.things()
	w.fresh("effects")
	outcomes, err := b.Apply(w.Context(), work)
	w.must(err)
	if r := (report{Outcomes: outcomes}); r.code(unit) != "safety.no-consent" || w.record(unit).State != store.Failed {
		w.Errorf("it ends with `%s`, and the record says %s: %s", r.code(unit), w.record(unit).State, r.failures())
	}
	if effects := w.fresh("effects"); len(effects) > 0 {
		w.Errorf("nobody agreed to %v", effects)
	}
	w.same(w.things(), before)
}

// A person repairs a failed unit, so the question calls it complete, and nobody agrees to lose it. Then it breaks again.
//
// Proves: BUILD-19, SAFETY-88
func TestAUnitThatBreaksAfterTheQuestion(t *testing.T) {
	t.Parallel()
	for unit, now := range map[string]string{"Machine/store-01": "partial", "Machine/hub-01": "partial", // no data goes with this one
		"StorageCluster/store": "partial", "KubernetesCluster/hub": "unknown", "GitServer/forge": "partial"} { // `create` alone would complete this one
		t.Run(unit, func(t *testing.T) {
			t.Parallel()
			w := halfMade(t, unit)
			w.disturb()
			b, end, err := w.open("apply")
			w.must(err)
			work, err := look(t.Context(), b, unit)
			w.must(err)
			if u := asked(work, unit); u.Action != plan.Complete || len(u.Loses) > 0 || len(work.Notes) > 0 {
				t.Errorf("the question calls it %s, and names as lost %q, with %v", u.Action, u.Loses, work.Notes)
			}
			w.disturb(rule{Unit: unit, Operation: "read", Answer: now, Instead: "present"})
			w.keeps(unit, b, work)
			end()
			if r := w.run(t.Context(), "plan", unit); r.action(unit) != "restart" {
				t.Errorf("the next question calls it %s", r.action(unit))
			}
			w.disturb()
			w.build(unit)
			if effects := w.fresh("effects"); len(effects) > 0 {
				t.Errorf("it is complete again, and `apply` changes something: %v", effects)
			}
		})
	}
}

// The question hides that a thing gets lost with its data, by a mistake in the package plan, and then also the disks that
// are written. The work does not believe it.
//
// Proves: SAFETY-86, SAFETY-88
func TestAQuestionThatHidesALoss(t *testing.T) {
	t.Parallel()
	for unit, edits := range map[string][]edit{"Machine/store-01": nil, "StorageCluster/store": nil, "KubernetesCluster/hub": nil,
		"StoragePool/volumes": {{"input-files/storage/volumes.yaml", "size: 2", "size: 3"}}} { // so `create` alone is not enough
		t.Run(unit, func(t *testing.T) {
			t.Parallel()
			w := halfMade(t, unit)
			w.input(edits...)
			for _, hidden := range []int{1, 2} {
				b, end, err := w.open("apply")
				w.must(err)
				work, err := look(t.Context(), b, unit)
				w.must(err)
				u := asked(work, unit)
				if u.Action != plan.Restart || len(u.Loses) == 0 {
					t.Fatalf("the question calls it %s, and names as lost %q", u.Action, u.Loses)
				}
				u.Loses = u.Loses[min(hidden, len(u.Loses)):]
				w.keeps(unit, b, work)
				end()
			}
		})
	}
}

// The question says that `create` alone completes a pool, so nobody agrees to lose it. The work finds that this is not so:
// its product cannot repeat it, or a removal has begun, and nobody knows what that left.
//
// Proves: BUILD-15, SAFETY-88
func TestAPoolThatCreateAloneDoesNotComplete(t *testing.T) {
	t.Parallel()
	const unit = "StoragePool/volumes"
	w := halfMade(t, unit)
	b, end, err := w.open("apply")
	w.must(err)
	defer end()
	work, err := look(t.Context(), b, unit)
	w.must(err)
	u := asked(work, unit)
	if u.Action != plan.Restart || len(u.Loses) > 0 {
		t.Fatalf("the question calls it %s, and names as lost %q", u.Action, u.Loses)
	}
	with := u.Object.Implementation("StorageObject")
	with.Repeatable = false
	w.keeps(unit, b, work)
	with.Repeatable = true
	w.must(b.change(unit, func(r *store.Record) { r.Removing = true }))
	w.keeps(unit, b, work)
}

// Proves: BUILD-2, BUILD-15, BUILD-19, DESTROY-89, SAFETY-86
func TestWhatTheQuestionSaysAboutAFailedUnit(t *testing.T) {
	t.Parallel()
	const machine, storage, pool, cluster, media = "Machine/store-01", "StorageCluster/store", "StoragePool/volumes", "KubernetesCluster/hub", "ArtifactServer/media"
	w := newWorld(t)
	w.build(pool, cluster)
	says := func(unit, answer string, outputs in) rule {
		return rule{Unit: unit, Operation: "read", Answer: answer, Instead: "present", Outputs: outputs}
	}
	for _, one := range []struct {
		unit   string
		rule   rule
		record func(*store.Record)
		edits  []edit
		says   string // the action, whether something gets lost, and why
		reads  int
	}{
		{unit: storage, says: "complete", reads: 1},
		{unit: storage, rule: says(storage, "partial", nil), says: "restart loses: The test says so. (build.failed)", reads: 1},
		{unit: storage, rule: says(storage, "unknown", nil), says: "restart loses: The test says so. (safety.unknown)", reads: 1},
		{unit: storage, rule: says(storage, "present", in{"declared": in{"StorageCluster.spec.config.release": "2"}}), reads: 1,
			says: "restart loses: StorageCluster/store spec.config.release: it is 2, and declared is 1. (calls.not-as-declared)"},
		{unit: storage, edits: []edit{{"input-files/storage/store.yaml", `release: "1"`, `release: "2"`}}, reads: 1,
			says: "restart loses: Its input changed after its last try. (build.failed)"},
		{unit: storage, record: func(r *store.Record) { r.Removing = true }, says: "restart loses: Its removal has begun. (build.failed)", reads: 1},
		{unit: cluster, says: "complete", reads: 1},
		{unit: cluster, rule: says(cluster, "unknown", nil), says: "restart loses: The test says so. (safety.unknown)", reads: 1},
		{unit: cluster, record: func(r *store.Record) { delete(r.Outputs, "apiURL") }, reads: 1,
			says: "restart loses: Its record is not complete, so only a new build can finish it. (build.failed)"},
		{unit: machine, says: "complete", reads: 2}, // its provider, and its system
		// `create` alone completes the pool (BUILD-15).
		{unit: pool, rule: says(pool, "partial", nil), says: "restart", reads: 1},
		{unit: pool, edits: []edit{{"input-files/storage/volumes.yaml", "size: 2", "size: 3"}}, reads: 1,
			says: "restart loses: Its input changed after its last try. (build.failed)"},
		{unit: pool, record: func(r *store.Record) { r.Removing = true }, says: "restart loses: Its removal has begun. (build.failed)", reads: 1},
		// Nothing gets lost with this one, and only what `destroy` has begun is worth a word (DESTROY-89).
		{unit: media, record: func(r *store.Record) { r.Removing = true }, says: "restart", reads: 1},
		{unit: media, record: func(r *store.Record) { r.Removing, r.Destroying = true, true }, says: "restart: Its removal has begun. (build.failed)", reads: 1},
		{unit: media, record: func(r *store.Record) { r.Destroying = true }, says: "complete", reads: 1}, // what it goes with still stands
	} {
		w.input(one.edits...)
		w.disturb(one.rule)
		was := w.record(one.unit)
		r := was
		r.State, r.Error, r.Outputs = store.Failed, &store.Failure{Code: "build.failed", Message: "It failed late."}, maps.Clone(was.Outputs)
		if one.record != nil {
			one.record(&r)
		}
		w.Write(func(writer *store.Writer) error { return writer.Put(r) })
		w.fresh("calls")
		w.fresh("effects")
		b, end, err := w.open("plan")
		w.must(err)
		work, err := look(t.Context(), b, one.unit)
		w.must(err)
		end()
		u := asked(work, one.unit)
		got := string(u.Action)
		if len(u.Loses) > 0 {
			got += " loses"
		}
		for _, note := range work.Notes {
			if note.Object != one.unit {
				t.Errorf("%s: a note about another unit: %v", one.unit, note)
			}
			got += ": " + note.Message + " (" + note.Code + ")"
		}
		reads := slices.Repeat([]string{one.unit + " read"}, one.reads)
		if calls, effects := w.fresh("calls"), w.fresh("effects"); got != one.says || !slices.Equal(calls, reads) || len(effects) > 0 {
			t.Errorf("%s: the question says %q and not %q, after %v, with the effects %v", one.unit, got, one.says, calls, effects)
		}
		w.Write(func(writer *store.Writer) error { return writer.Put(was) })
	}
}

// Proves: SAFETY-2, SAFETY-26, MACHINES-104, MACHINES-41, MACHINES-106
func TestAMachineThatSomebodyUses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build("ArtifactServer/media")
	w.Change("machine/host-store-01", in{"power": "on"})
	w.refused("safety.machine-on", "apply", "Machine/store-01")
	w.Change("machine/host-store-01", in{"power": "off", "medium": in{"owner": "somebody", "from": "url"}})
	w.refused("safety.foreign", "apply", "Machine/store-01")
	if r := w.record("Machine/store-01"); r.State != "" {
		t.Errorf("it has a record: %+v", r)
	}

	// A member is looked at again when the turn of its cluster comes, and when a failed cluster starts again.
	const cluster, member = "KubernetesCluster/hub", "machine/host-hub-01"
	w.build("Machine/hub-01")
	w.Change(member, in{"power": "on"})
	w.refused("safety.machine-on", "apply", cluster)
	w.refused("safety.machine-on", "apply", cluster)
	w.Change(member, in{"power": "off", "medium": in{"owner": "somebody", "from": "url"}})
	w.refused("safety.foreign", "apply", cluster)
	w.Change(member, in{"medium": nil})
	w.build(cluster)
}

// Proves: SAFETY-83, DESTROY-86
func TestAForgottenThingIsForeign(t *testing.T) {
	t.Parallel()
	const unit = "ObjectUser/user"
	w := newWorld(t)
	w.build(unit)
	want := w.state()
	w.Write(func(writer *store.Writer) error { return writer.Drop(unit) })
	if w.Value("Secret/user-key").Parts != nil {
		t.Error("the login that it gave stays")
	}
	w.refused("safety.foreign", "apply", unit)
	if r := w.record(unit); r.State != "" {
		t.Errorf("it has a record: %+v", r)
	}
	w.must(os.Remove(w.path(buildtest.File("object/store/" + unit)))) // the operator removes it by hand
	w.build(unit)
	w.same(w.state(), want)
}

// Proves: CLUSTERS-35, MACHINES-106, MACHINES-107
func TestAClusterThatDoesNotAnswerStartsAgain(t *testing.T) {
	t.Parallel()
	const unit, member = "KubernetesCluster/hub", "Machine/hub-01"
	w := newWorld(t)
	w.disturb(rule{Unit: unit, Operation: "wait", At: "begin", Do: "fail"})
	if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" {
		t.Fatal(r.failures())
	}
	if m := w.Thing("machine/host-hub-01"); m["power"] != "on" || m["medium"] == nil {
		t.Errorf("a failed install stays as it is, for a look at it: %v", m)
	}
	w.disturb(rule{Unit: unit, Operation: "read", Answer: "unknown", Instead: "present"})
	since := func(started any) {
		r := w.record(member)
		r.Outputs["started"] = started
		w.Write(func(writer *store.Writer) error { return writer.Put(r) })
		w.must(os.Remove(w.path("last", "Machine_hub-01"))) // there the world compares it with what `start` gave
	}
	started := w.record(member).Outputs["started"]
	since(time.Now().Add(-7 * time.Hour).UTC().Format(time.RFC3339)) // others can use it now, also with our medium in it
	w.refused("safety.machine-on", "apply", unit)
	since(started)
	w.fresh("effects")
	r := w.run(t.Context(), "apply", unit)
	want := []string{"power: power off", "eject: eject", "start: insert", "start: power on", "eject: eject"}
	for i := range want {
		want[i] = member + " " + want[i]
	}
	want = append(want, unit+" create: closes")
	if got := w.fresh("effects"); !slices.Equal(got, want) || r.code(unit) != "safety.unknown" {
		t.Errorf("it ends with %s after %v", r.failures(), got)
	}
}

// Proves: INPUT-8, CALLS-2, CALLS-30
func TestValidateAsksEachImplementation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.input(edit{"input-files/storage/store.yaml", `release: "1"`, `release: "old"`})
	b, end, err := w.open("plan")
	w.must(err)
	defer end()
	files := os.DirFS(w.path("input"))
	set, err := definition.Load(b.Files, files)
	w.must(err)
	m, err := input.Load(files, set, Validate(t.Context(), b.Calls))
	w.must(err)
	if len(m.Notes) != 1 || m.Notes[0].Code != "demo.old" || m.Notes[0].Object != "StorageCluster/store" {
		t.Errorf("it notes: %+v", m.Notes)
	}
	w.input(edit{"input-files/storage/store.yaml", `release: "1"`, `release: "0"`})
	_, err = input.Load(files, set, Validate(t.Context(), b.Calls))
	found := fail.All(err)
	if len(found) != 1 || found[0].Object != "StorageCluster/store" || found[0].Path != "spec.config.release" || found[0].File != "input-files/storage/store.yaml" || found[0].Line == 0 {
		t.Errorf("it finds: %+v", found)
	}
	for _, line := range w.lines("requests") {
		if !strings.Contains(line, ": validate, ") || strings.Contains(line, "; secrets") || strings.Contains(line, "; hosts") || strings.Contains(line, "; record") {
			t.Errorf("a pure call gets more than its object: %s", line)
		}
	}
}

// Proves: MACHINES-109, OS-26
func TestHowAMachineIsReached(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for name, one := range map[string][2]string{"one": {"user: admin, port: 2222, addressRef: main", "main"}, "two": {"user: root, privilege: root", "ssh"}, "three": {"user: admin", "main"}} {
		w.must(os.WriteFile(w.path("input/input-files/machines", name+".yaml"), []byte("apiVersion: bootwright.io/v1alpha1\nkind: Machine\nmetadata:\n  name: "+name+
			"\nspec:\n  os:\n    provided: {}\n  access:\n    ssh: {keyPairRef: login, hostKey: ssh-ed25519 "+name+", "+one[0]+"}\n  network:\n    contacts:\n      - name: "+one[1]+
			"\n        address: 192.0.2.77\n"), 0o600))
	}
	w.input()
	b, end, err := w.open("plan")
	w.must(err)
	defer end()
	s, err := present(t.Context(), b)
	w.must(err)
	key := call.Private{Value: []byte("a key"), Hide: call.Hidden}
	b.ring[keyring.Name("login")] = keyring.Value{Type: "sshKeyPair", Parts: map[string][]byte{"ssh-privatekey": key.Value}}
	b.records["Machine/tools-01"] = store.Record{Outputs: in{"hostKey": "ssh-ed25519 BBBB"}}
	for name, want := range map[string]call.Host{
		"one":        {Address: "192.0.2.77", Port: 2222, User: "admin", Key: key, HostKey: "ssh-ed25519 one", Sudo: true},
		"two":        {Address: "192.0.2.77", Port: 22, User: "root", Key: key, HostKey: "ssh-ed25519 two"},
		"three":      {Address: "three.example.test", Port: 22, User: "admin", Key: key, HostKey: "ssh-ed25519 three", Sudo: true},
		"tools-01":   {Address: "192.0.2.41", Port: 22, User: "lifecycle", Key: key, HostKey: "ssh-ed25519 BBBB", Sudo: true},
		"controller": {Local: true, Address: "controller.example.test", Port: 22},
	} {
		u := plan.Find(s.model, "Machine/"+name)
		if got := b.try(s, u).host(u.Object); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, and not %+v", name, got, want)
		}
	}
}

// An add-on did not finish, and its binding names another one now. With the first one goes its namespace, and in that is a
// volume of others. So the question names it, and nobody deletes it when it came after the question.
//
// Proves: ADDONS-41, SAFETY-86, SAFETY-88
func TestWhatOthersHaveInAHalfMadeAddOn(t *testing.T) {
	t.Parallel()
	const unit = "AddonBinding/elsewhere on KubernetesCluster/other"
	theirs := kube.Ref{APIVersion: "v1", Kind: "PersistentVolumeClaim", Namespace: "storage", Name: "data-of-others"}
	w := newWorld(t)
	w.disturb(rule{Unit: unit, At: "write steps 1, all objects true, secrets [], handed over false", Do: "kill"})
	if r := w.own("apply", unit); r.Error != "killed" {
		t.Fatal(r.failures())
	}
	w.disturb()
	w.input(edit{"input-files/addons/elsewhere.yaml", "addon: storage-class", "addon: engine"})
	loses := func(b *Builder) (*Work, bool) {
		work, err := look(t.Context(), b, unit)
		w.must(err)
		at := slices.IndexFunc(work.Units, func(u *plan.Unit) bool { return u.ID == unit })
		return work, slices.ContainsFunc(work.Units[at].Loses, func(text string) bool { return strings.Contains(text, theirs.Name) })
	}
	b, end, err := w.open("apply")
	w.must(err)
	work, named := loses(b)
	w.APIs["other"].Put(kube.Object{"apiVersion": "v1", "kind": theirs.Kind, "metadata": in{"name": theirs.Name, "namespace": theirs.Namespace}})
	outcomes, err := b.Apply(t.Context(), work)
	w.must(err)
	if r := (report{Outcomes: outcomes}); named || r.code(unit) != "safety.no-consent" || w.APIs["other"].Get(theirs) == nil {
		t.Errorf("%s, and the volume is %v", r.failures(), w.APIs["other"].Get(theirs))
	}
	end()
	b, end, err = w.open("apply")
	w.must(err)
	defer end()
	if work, named = loses(b); !named {
		t.Error("the question does not name what others lose")
	}
	outcomes, err = b.Apply(t.Context(), work)
	w.must(err)
	if r := (report{Outcomes: outcomes}); r.failures() != "" || w.APIs["other"].Get(theirs) != nil {
		t.Errorf("%s, and the volume is %v", r.failures(), w.APIs["other"].Get(theirs))
	}
}

// Proves: SAFETY-2, CLUSTERS-29
func TestAnAddOnLeavesObjectsOfOthers(t *testing.T) {
	t.Parallel()
	const unit = "AddonBinding/elsewhere on KubernetesCluster/other"
	w := newWorld(t)
	w.APIs["other"].Limited = true
	if r := w.run(t.Context(), "apply", unit); r.code(unit) != "clusters.login" || len(w.APIs["other"].Writes) > 0 {
		t.Errorf("a login without the rights of an administrator writes %v: %s", w.APIs["other"].Writes, r.failures())
	}
	w.APIs["other"].Limited = false
	w.APIs["other"].Put(kube.Object{"apiVersion": "v1", "kind": "Namespace", "metadata": in{"name": "storage"}})
	w.APIs["other"].Put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": in{"name": "class", "namespace": "storage"}, "data": in{"name": "theirs"}})
	r := w.run(t.Context(), "apply", unit)
	if r.code(unit) != "safety.foreign" {
		t.Error(r.failures())
	}
	if now := w.APIs["other"].Get(kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "storage", Name: "class"}); kube.Text(now, "data.name") != "theirs" {
		t.Errorf("it changed the object: %v", now)
	}
}
