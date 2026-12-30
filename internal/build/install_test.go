package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// left names what is in some folders of the artifact server.
func (w *world) left() []string {
	w.Helper()
	var names []string
	for _, folder := range []string{"served", "building"} {
		entries, err := os.ReadDir(w.path("services/media", folder))
		w.must(missing(err))
		for _, entry := range entries {
			names = append(names, folder+"/"+entry.Name())
		}
	}
	return names
}

// A command ends in the middle of an install, right after the installer reported the disk that it takes. The next
// command, whatever it is, takes the publication away, saves this disk and then empties the log.
//
// Proves: BUILD-17, CALLS-18, DISKS-8, SERVICES-40
func TestWhatAnInterruptedInstallLeaves(t *testing.T) {
	t.Parallel()
	const unit = "Machine/store-01"
	at := rule{Unit: unit, Operation: "wait", At: "begin"}
	for name, stop := range map[string]func(*world){
		"killed": func(w *world) {
			at.Do = "kill"
			w.disturb(at)
			if r := w.own("apply", unit); r.Error != "killed" {
				w.Fatal(r.failures())
			}
			if len(w.left()) != 2 {
				w.Errorf("the core was killed too late: %v", w.left())
			}
		},
		"interrupted": func(w *world) {
			at.Do = "hang" // the made-up product looks whether the publication goes at once
			w.disturb(at)
			ctx, end := context.WithCancelCause(w.Context())
			go func() {
				for len(w.lines("disturbed")) == 0 && w.Context().Err() == nil {
					time.Sleep(10 * time.Millisecond)
				}
				end(errors.New("the operator stops it"))
			}()
			if r := w.run(ctx, "apply", unit); r.Error != "the operator stops it" {
				w.Error(r.failures())
			}
			if left := w.left(); len(left) != 1 || !strings.HasPrefix(left[0], "building/") {
				w.Errorf("the interrupt leaves %v", left)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.build("ArtifactServer/media")
			stop(w)
			if r := w.record(unit); r.State != store.Working || r.Outputs["rootDisk"] != nil {
				t.Errorf("the record is %+v", r)
			}
			_, end, err := w.open("destroy")
			w.must(err)
			end()
			if disk := plan.DiskName(asMap(w.record(unit).Outputs["rootDisk"])); disk != "serialNumber DISK-STORE-01, sizeBytes 480103981056" {
				t.Errorf("the saved disk is `%s`", disk)
			}
			if log, err := os.Stat(w.path("services/media/log/access.log")); err != nil || log.Size() > 0 || len(w.left()) > 0 {
				t.Errorf("the next command leaves %v, and the log is %v: %v", w.left(), log, err)
			}
			if broken := w.lines("broken"); len(broken) > 0 {
				t.Error(broken)
			}
		})
	}
}

// Proves: SERVICES-40
func TestAPublicationGoesBeforeAnythingElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.build("ArtifactServer/media")
	w.must(os.MkdirAll(w.path("services/media/served/left"), 0o700))
	w.must(os.WriteFile(w.path("services/media/served/left/file"), nil, 0o600))
	records, err := filepath.Glob(w.path("store/contexts", w.name, "records/*.json"))
	w.must(err)
	w.must(os.WriteFile(records[0], []byte("{"), 0o600))
	if _, _, err := w.open("apply"); err == nil {
		t.Error("a record that cannot be read stops nothing")
	}
	if left := w.left(); len(left) > 0 {
		t.Errorf("a machine can still start from %v", left)
	}
}

// second declares `store-02`, a machine like `store-01`.
func (w *world) second() {
	w.Helper()
	file := w.path("input/input-files/machines/store-01.yaml")
	data, err := os.ReadFile(file)
	w.must(err)
	second := strings.NewReplacer("store-01", "store-02", "STORE-01", "STORE-02", "192.0.2.31", "192.0.2.32").Replace(string(data))
	w.must(os.WriteFile(strings.Replace(file, "store-01", "store-02", 1), []byte(second), 0o600))
}

// Two machines behind one hardware controller start one after the other.
//
// Proves: MACHINES-104, MACHINES-105
func TestOneDriveServesOneStart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.second()
	w.input(edit{"input-files/machines/host-store-02.yaml", "https://192.0.2.203/v1/Systems/1", "https://192.0.2.201:443/v1/Systems/2"})
	var rules []rule
	units := []string{"Machine/store-01", "Machine/store-02"}
	for _, unit := range units {
		rules = append(rules, rule{Unit: unit, Operation: "start", At: "after insert", Do: "slow"})
	}
	w.disturb(rules...)
	w.build(units...) // the made-up product fails when both use the drive
	if met := w.lines("disturbed"); len(met) != 2 {
		t.Errorf("only %v was slow", met)
	}
}

// After `wait` the core asks until the machine is off. A provider that is silent for a moment is asked again. A refused
// login is not, because repeated ones lock the account.
//
// Proves: SAFETY-3, MACHINES-107, CALLS-31
func TestTheWaitForTheEndOfAnInstall(t *testing.T) {
	t.Parallel()
	const unit = "Machine/store-01"
	for code, want := range map[string]string{
		"demo.no-answer": "", "safety.unknown": "", "calls.time-limit": "", "demo.refused": "demo.refused",
	} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.build("ArtifactServer/media")
			w.disturb(rule{Unit: unit, Operation: "read", State: "working", At: "begin", Do: "fail", Code: code})
			r := w.run(t.Context(), "apply", unit)
			calls := w.called(unit)
			asked := calls[slices.Index(calls, unit+" wait")+1:]
			if end := slices.IndexFunc(asked, func(call string) bool { return call != unit+" read" }); end >= 0 {
				asked = asked[:end]
			}
			if r.code(unit) != want || (len(asked) == 1) != (want != "") {
				t.Errorf("it asks %d times and ends with %s", len(asked), r.failures())
			}
		})
	}
}

// Here the installer ended and turned its machine off, but `wait` is held, as if no report had come. The time between two
// looks is the same for all tests, so this one runs alone.
//
// Proves: OS-101
func TestAMachineThatIsOffDuringItsInstall(t *testing.T) {
	const unit = "Machine/store-01"
	usual := Look
	t.Cleanup(func() { Look = usual })
	Look = 20 * time.Millisecond
	for name, c := range map[string]struct {
		restarts bool
		code     string // of a look that fails
		looks    int
		want     string
	}{
		"off":             {looks: 2, want: "os.installer-unfinished"},
		"restarts":        {looks: 5, restarts: true},
		"no answer":       {looks: 5, code: "demo.no-answer"},
		"a refused login": {looks: 1, code: "demo.refused"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.build("ArtifactServer/media")
			w.Change("machine/host-store-01", in{"restarts": c.restarts})
			w.Save("hold-wait", true)
			rules := []rule{{Unit: unit, Operation: "wait", At: "begin", Do: "hold"}}
			if c.code != "" {
				rules = append(rules, rule{Unit: unit, Operation: "read", State: "working", At: "begin", Do: "fail", Code: c.code, Always: true})
			}
			w.disturb(rules...)
			ended := make(chan report, 1)
			go func() { ended <- w.run(t.Context(), "apply", unit) }()
			looks := func() int {
				calls := w.called(unit)
				started := max(0, slices.Index(calls, unit+" start"))
				return len(slices.DeleteFunc(calls[started:], func(call string) bool { return started == 0 || call != unit+" read" }))
			}
			for end := time.Now().Add(10 * time.Second); looks() < c.looks && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			if c.want == "" {
				time.Sleep(200 * time.Millisecond) // for one look too many
				w.disturb()
			}
			if n := looks(); n < c.looks || c.looks == 1 && n > 1 {
				t.Errorf("it looks %d times", n)
			}
			release := func() { os.Remove(w.path("hold-wait")) }
			if c.want == "" {
				release()
			}
			defer time.AfterFunc(10*time.Second, release).Stop() // or this test never ends
			r := <-ended
			if r.code(unit) != c.want {
				t.Errorf("it ends with %q", r.failures())
			}
			if log := w.record(unit).Log; c.want != "" && !strings.Contains(log, "wait") {
				t.Errorf("the failure names the log %s", log)
			}
		})
	}
}

// Proves: SERVICES-41
func TestAFailureNamesTheWayOnlyWithoutAReport(t *testing.T) {
	t.Parallel()
	const machine, cluster = "Machine/store-01", "KubernetesCluster/hub"
	for name, c := range map[string]struct {
		rule
		says bool
	}{
		"start":                       {rule{Unit: machine, Operation: "start", At: "after insert", Code: "demo.failed"}, true},
		"after the reports":           {rule{Unit: machine, Operation: "wait", At: "begin", Code: "demo.failed"}, false},
		"cluster, by the installer":   {rule{Unit: cluster, Operation: "wait", At: "begin", Code: "demo.failed"}, false},
		"cluster, medium is not read": {rule{Unit: cluster, Operation: "wait", At: "begin", Code: "calls.medium-not-read"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			rules := []rule{c.rule}
			rules[0].Do, rules[0].Always = "fail", true
			if c.Unit == cluster { // a real member reports nothing, so the log is emptied before `wait` reads it
				rules = []rule{{Unit: cluster, Operation: "wait", At: "begin", Do: "hold"}, rules[0]}
				w.Save("hold-wait", true)
				go func() {
					for !slices.Contains(w.called(cluster), cluster+" wait") && t.Context().Err() == nil {
						time.Sleep(10 * time.Millisecond)
					}
					_ = errors.Join(os.Truncate(w.path("services/media/log/access.log"), 0), os.Remove(w.path("hold-wait")))
				}()
			}
			w.disturb(rules...)
			if r := w.run(t.Context(), "apply", c.Unit); r.code(c.Unit) != c.Code {
				t.Fatal(r.failures())
			}
			detail := strings.Join(w.record(c.Unit).Error.Detail, " ")
			if strings.Contains(detail, "proves the server") != c.says {
				t.Errorf("the failure says: %s", detail)
			}
		})
	}
}

// Proves: SAFETY-12
func TestAMachineOfAnotherContext(t *testing.T) {
	t.Parallel()
	const unit = "Machine/store-01"
	w := newWorld(t)
	w.build("ArtifactServer/media")
	another, err := w.store().Init(t.Context(), "another", w.path("input"))
	w.must(err)
	has := func(outputs in) {
		t.Helper()
		writer, err := another.Lock("test")
		w.must(err)
		defer writer.Unlock()
		theirs := w.record("ArtifactServer/media")
		theirs.Unit, theirs.Owner, theirs.Outputs = "Machine/theirs", another.ID+"/Machine/theirs", outputs
		w.must(writer.Put(theirs))
	}
	has(in{"macAddresses": []any{"02:00:00:00:01:01"}})
	if r := w.run(t.Context(), "apply", unit); r.Code != "safety.duplicate" || len(r.Outcomes) > 0 || !strings.Contains(r.Error, "`another`") {
		t.Errorf("the input is not refused: %s", r.failures())
	}
	has(in{"nativeID": w.Thing("machine/host-store-01")["nativeID"]}) // its ports are others now
	w.refused("safety.duplicate", "apply", unit)
	records := w.path("store/contexts/another/records")
	w.must(os.WriteFile(filepath.Join(records, "half.json"), []byte("{"), 0o600))
	if r := w.run(t.Context(), "apply", unit); r.Error == "" {
		t.Error("nobody can say what the other context has recorded, and that stops nothing")
	}
	w.must(os.Remove(filepath.Join(records, "half.json")))
	has(in{"nativeID": "another", "macAddresses": []any{"02:00:00:00:01:09"}})
	w.build(unit)

	// The other context gets a member of our cluster. The cluster still shuts it down from inside, and nothing more.
	const cluster = "KubernetesCluster/hub"
	w.build(cluster)
	has(in{"nativeID": w.Thing("machine/host-hub-01")["nativeID"]})
	w.fresh("effects")
	if r := w.run(t.Context(), "destroy", cluster); r.code(cluster) != "safety.duplicate" {
		t.Errorf("the removal of the cluster ends with %s", r.failures())
	}
	if effects := w.fresh("effects"); !slices.Equal(effects, []string{cluster + " remove: no cluster"}) {
		t.Errorf("the removal of the cluster does %v", effects)
	}
	has(in{"nativeID": "another"})
	if r := w.run(t.Context(), "destroy", cluster); r.failures() != "" {
		t.Error(r.failures())
	}
}

// Two contexts begin with one machine at the same moment, so the first look of each finds nothing in the records of the
// other. Before the start of the machine each one looks again: then the later one sees the other, or both do. The one that
// was stopped cannot touch the machine with `destroy` either, whatever its record says.
//
// Proves: SAFETY-12, SAFETY-1, MACHINES-106
func TestOneMachineInTwoContexts(t *testing.T) {
	t.Parallel()
	const unit, thing = "Machine/store-01", "machine/host-store-01"
	for together, code := range map[bool]string{false: "", true: "safety.duplicate"} {
		t.Run(fmt.Sprintf("together until the start is %v", together), func(t *testing.T) {
			t.Parallel()
			first, second := newWorld(t), newWorld(t)
			both, w := []*world{first, second}, first
			w.must(os.Rename(second.path("store/contexts", second.name), w.path("store/contexts", second.name))) // one controller has both
			w.must(os.RemoveAll(second.path("store")))
			w.must(os.Symlink(w.path("store"), second.path("store")))
			w.must(os.Remove(second.path(buildtest.File(thing))))
			w.must(os.Symlink(w.path(buildtest.File(thing)), second.path(buildtest.File(thing))))
			var ends []func() report
			for _, w := range both {
				w.build("ArtifactServer/media")
				var rules []rule
				for _, operation := range []string{"create", "media"} { // before the record has the identity, and after that
					w.Save("hold-"+operation, true)
					rules = append(rules, rule{Unit: unit, Operation: operation, At: "begin", Do: "hold"})
				}
				w.disturb(rules...)
				ends = append(ends, w.begin("apply", unit))
			}
			held := func(points int) {
				t.Helper()
				for end := time.Now().Add(time.Minute); len(first.lines("disturbed")) < points || len(second.lines("disturbed")) < points; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatalf("they do not come to point %d", points)
					}
				}
			}
			next := func(w *world, operation string) { w.must(os.Remove(w.path("hold-" + operation))) }

			held(1)
			next(first, "create")
			if together {
				next(second, "create")
				held(2)
			}
			next(first, "media")
			if r := ends[0](); r.code(unit) != code {
				t.Errorf("the first one ends with %s", r.failures())
			}
			stays := func(fields in, try func()) {
				t.Helper()
				w.Change(thing, fields)
				before := w.Thing(thing)
				if try(); !reflect.DeepEqual(w.Thing(thing), before) {
					t.Errorf("the machine is %v, not %v", w.Thing(thing), before)
				}
			}
			if !together {
				next(second, "create")
			}
			stays(in{"power": "off"}, func() { // so its power says nothing
				next(second, "media")
				if r := ends[1](); r.code(unit) != "safety.duplicate" {
					t.Errorf("the second one ends with %s", r.failures())
				}
			})
			destroy := func(code string) {
				t.Helper()
				for _, fields := range []in{{"power": "on"}, {"silent": true}, {"power": "off"}, {"silent": false}} {
					stays(fields, func() { t.Helper(); second.refused(code, "destroy", unit) })
				}
			}
			destroy("safety.duplicate")
			r := second.record(unit) // it installed this machine long ago
			r.State, r.Error = store.Done, nil
			r.Outputs["started"], r.Outputs["medium"] = "2025-01-31T08:00:00Z", "an old one"
			second.Write(func(writer *store.Writer) error { return writer.Put(r) })
			destroy("safety.duplicate")

			second.Write(func(writer *store.Writer) error { return writer.Drop(unit) }) // `forget`
			first.build(unit)
			if system := asMap(w.Thing(thing)["disk"])["owner"]; system != w.record(unit).Owner {
				t.Errorf("the machine has the system of %v", system)
			}
			destroy("") // nothing says any more that it was ever there
		})
	}
}

// Proves: CALLS-30
func TestANoteOfACall(t *testing.T) {
	t.Parallel()
	const unit = "StorageCluster/store"
	w := newWorld(t)
	w.build("Machine/store-01")
	w.disturb(rule{Unit: unit, Operation: "create", At: "begin", Do: "note"}, rule{Unit: unit, Operation: "create", At: "after begin", Do: "fail"})
	r := w.run(t.Context(), "apply", unit)
	if r.code(unit) != "demo.failed" || !slices.Equal(r.notes(), []string{"demo.note " + unit}) || r.Notes[0].Message != "The test has a note." {
		t.Errorf("it ends with %s and the notes %v", r.failures(), r.Notes)
	}
}

// The same command builds the unit again after the clean-up. So the notes of this say that they are about the earlier try,
// and the usual advice is not enough. A note of the new try itself, and one about something of others, keep theirs. The
// reason in the question says when nothing gets lost.
// TestASystemThatDoesNotAnswer has a new try on another host.
//
// Proves: BUILD-15, CALLS-30
func TestWhatACleanUpSays(t *testing.T) {
	t.Parallel()
	const (
		from   = "From the clean-up of the earlier try: "
		others = from + "The test has a note."
	)
	for unit, c := range map[string]struct{ fails, thing, want string }{
		"Machine/store-01": {fails: "power", thing: "machine/host-store-01", want: from + "The system does not answer. So an entry that it has on a registration server stays there." +
			" Nothing to do when `Machine/store-01` is built on the same host again and registers with the same server. Else delete the named entry there.\n" +
			from + "The system does not answer. So it stays on the root disk serialNumber DISK-STORE-01, sizeBytes 480103981056." +
			" Nothing to do when `Machine/store-01` is built again with the named disk. Else clear it before its machine is used elsewhere.\n" + others + "\nThe system does not answer."},
		"Machine/tools-01": {fails: "power", thing: "machine/tools-01", want: from +
			"The system does not answer. So an entry that it has on a registration server stays there.\n" + others + "\nThe system does not answer."},
		"StorageCluster/store": {fails: "create", want: others + "\nThe test has a note.\n`read` finds that it is absent." +
			" When `bootwright plan` calls it complete, for example after a repair, nothing gets lost. Else `bootwright apply` builds it again."},
	} {
		t.Run(unit, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.disturb(rule{Unit: unit, Operation: c.fails, At: "begin", Do: "fail"})
			if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" {
				t.Fatal(r.failures())
			}
			rules := []rule{{Unit: unit, Operation: "remove", At: "begin", Do: "note"}}
			if c.thing != "" {
				w.Change(c.thing, in{"silent": true})
				rules = append(rules, rule{Unit: unit, Operation: "media", At: "begin", Do: "fail"}) // the command ends early
			} else {
				rules = append(rules, rule{Unit: unit, Operation: "create", At: "after begin", Do: "note"})
			}
			w.disturb(rules...)
			var says []string
			for _, n := range w.run(t.Context(), "apply", unit).Notes {
				says = append(says, strings.TrimSpace(n.Message+" "+n.Next))
			}
			slices.Sort(says)
			if got := strings.Join(says, "\n"); got != c.want {
				t.Errorf("it says\n%s\nand not\n%s", got, c.want)
			}
			if unit != "Machine/store-01" {
				return
			}
			// When it ends well, its disk and its entry are in use again.
			w.Change(c.thing, in{"silent": true})
			w.disturb(rule{Unit: unit, Operation: "start", At: "begin", Do: "change", Thing: c.thing, Fields: in{"silent": false}})
			r := w.run(t.Context(), "apply", unit)
			if said := strings.Join(r.notes(), " "); r.failures() != "" || strings.Contains(said, "destroy.not-cleared") || strings.Contains(said, "os.left") {
				t.Errorf("it ends with %s and the notes %s", r.failures(), said)
			}
		})
	}
}
