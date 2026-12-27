package build

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/cut"
)

// rule says in the file `disturb` where a call goes wrong.
type rule struct {
	Unit      string `json:"unit,omitempty"`
	Operation string `json:"operation,omitempty"`
	At        string `json:"at,omitempty"`      // a point of the module, or `write` with the end of what `saved` tells
	State     string `json:"state,omitempty"`   // of the record
	Do        string `json:"do,omitempty"`      // fail, die, kill, hang, hold, slow, lock, change or note; once at each point
	Code      string `json:"code,omitempty"`    // of `fail`
	Thing     string `json:"thing,omitempty"`   // that somebody else changes, for `change`
	Fields    in     `json:"fields,omitempty"`  // of this thing
	Always    bool   `json:"always,omitempty"`  // each time
	Chance    int    `json:"chance,omitempty"`  // that it hits a point, in percent
	Answer    string `json:"answer,omitempty"`  // of `read`
	Instead   string `json:"instead,omitempty"` // only in place of this answer
	Outputs   in     `json:"outputs,omitempty"`
}

func (w *world) disturb(rules ...rule) { w.Save("disturb", rules) }

// own runs a command in a program of its own, which a rule can kill.
func (w *world) own(command string, units ...string) report {
	w.Helper()
	return w.begin(command, units...)()
}

// begin does the same, and gives what waits for the end.
func (w *world) begin(command string, units ...string) (end func() report) {
	w.Helper()
	text, err := json.Marshal(order{lab.base, w.name, command, units})
	w.must(err)
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), childName+"="+string(text))
	var out, problems bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problems
	w.must(cmd.Start())
	return func() (r report) {
		w.Helper()
		err := cmd.Wait()
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGKILL {
			r.Error = "killed"
			return r
		}
		if err = errors.Join(err, json.Unmarshal(out.Bytes(), &r)); err != nil {
			w.Fatal(err, problems.String())
		}
		return r
	}
}

// dieAfterWrites lets this program kill itself once after each write of the records and the keyring that a rule names.
func (c core) dieAfterWrites() error {
	data, err := os.ReadFile(c.path("disturb"))
	if err != nil {
		return missing(err)
	}
	var rules []rule
	if err := json.Unmarshal(data, &rules); err != nil {
		return err
	}
	ends := map[string]string{} // by unit
	for _, one := range rules {
		if end, write := strings.CutPrefix(one.At, "write "); one.Do == "kill" && (write || one.At == "") {
			ends[one.Unit] = end
		}
	}
	context, err := c.store().Open(c.name)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	last := saved(context)
	cut.At = func(step string) {
		if step != "renamed" && step != "dropped" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		now := saved(context)
		for unit, end := range ends {
			state, _, _ := strings.Cut(now[unit], ",")
			ended := state != store.Working && !strings.HasPrefix(last[unit], state) // what follows is no part of its work
			if now[unit] != last[unit] && !ended && strings.HasSuffix(now[unit], end) && c.scar("write "+unit+" "+now[unit]) {
				note, err := os.OpenFile(c.path("disturbed"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
				if err == nil {
					fmt.Fprintf(note, "kill after write: %s: %s\n", unit, now[unit])
				}
				syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
		}
		last = now
	}
	return nil
}

// saved tells for each unit what its record and the keyring have, without what is another one in each try.
func saved(c *store.Context) map[string]string {
	records, err := c.Records()
	ring, err2 := c.Keyring()
	if err := errors.Join(err, err2); err != nil {
		panic(err)
	}
	all := map[string]string{}
	for unit, r := range records {
		current := true
		for need, made := range r.Uses {
			current = current && (strings.HasPrefix(need, "ClusterGroup/") || made == records[need].Made)
		}
		all[unit] = fmt.Sprintf("%s, uses what stands now %v, outputs %v, facts %d, steps %d, all objects %v, secrets %v, handed over %v", r.State, current,
			slices.Sorted(maps.Keys(r.Outputs)), len(r.Facts), len(r.Steps),
			!slices.ContainsFunc(r.Objects, func(o store.Object) bool { return o.UID == "" }), r.Secrets, !r.HandedOver.IsZero())
	}
	for _, name := range slices.Sorted(maps.Keys(ring)) {
		all[ring[name].From] += ", has " + name
	}
	return all
}

// scar says whether a point is met for the first time, as `first` in world.py.
func (c core) scar(text string) bool {
	sum := sha256.Sum256([]byte(text))
	file, err := os.OpenFile(c.path("scars", hex.EncodeToString(sum[:])), os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		file.Close()
	}
	return !errors.Is(err, fs.ErrExist)
}

// hurt gives the rules that hit each point of some units once: a call fails when it begins, and the whole core dies after
// each effect, each output and each write. For a cluster, also where it works on a member.
func hurt(units ...string) []rule {
	var rules []rule
	for _, unit := range units {
		switch unit {
		case "KubernetesCluster/hub":
			rules = append(rules, hurt("Machine/hub-01")...)
		case "KubernetesCluster/west":
			rules = append(rules, hurt("Machine/west-01")...)
		}
		rules = append(rules, rule{Unit: unit, At: "begin", Do: "fail"}, rule{Unit: unit, Do: "kill"})
	}
	return rules
}

// walk runs a command until every unit is done.
func (w *world) walk(before func(try int), command string, units ...string) {
	w.Helper()
	for i, still := 1, 0; ; i++ {
		before(i)
		met := len(w.lines("disturbed"))
		r := w.own(command, units...)
		if broken := w.lines("broken"); len(broken) > 0 {
			w.Fatal(strings.Join(broken, "\n"))
		}
		if r.failures() == "" {
			w.Log(command, "took", i, "tries,", len(w.lines("disturbed")), "points,", len(w.lines("calls")), "calls")
			return
		}
		if still++; len(w.lines("disturbed")) > met {
			still = 0
		}
		if still > 2 {
			w.Fatalf("try %d of %s failed by itself: %s\n%s", i, command, r.failures(), strings.Join(w.lines("disturbed"), "\n"))
		}
	}
}

// corrections are other inputs for some units. A walk begins with them, corrects them after the second try, and takes
// them back after each second one, until the unit is done.
var corrections = map[string][]edit{
	"Machine/store-01":     {{"input-files/machines/store-01.yaml", "hostRef: host-store-01", "hostRef: host-store-02"}},
	"Machine/tools-01":     {{"input-files/machines/tools-01.yaml", "address: 192.0.2.41", "address: 192.0.2.42"}},
	"ArtifactServer/media": {{"input-files/services/media.yaml", "port: PORT", "port: 1"}},
	"KubernetesCluster/west": {{"input-files/machines/west-02.yaml", "name: west-02", "name: west-03"},
		{"input-files/clusters/west.yaml", "machineRef: west-02", "machineRef: west-03"}},
	"StorageCluster/store": {{"input-files/storage/store.yaml", `release: "1"`, `release: "2"`}},
	"StoragePool/volumes":  {{"input-files/storage/volumes.yaml", "size: 2", "size: 3"}},
	"AddonBinding/probe on KubernetesCluster/west": {
		{"input-files/addons/probe.yaml", "    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n", "    values:\n      class: slow\n"}},
	"GitServer/forge":    {{"input-files/git/forge.yaml", "namespace: platform", "namespace: elsewhere"}},
	"GitRepository/base": {{"input-files/git/base.yaml", "project: platform/base", "project: platform/wrong"}},
}

// Each world hits every point of some units, first in `apply` and then in `destroy`, and ends like one without a failure.
//
// Proves: BUILD-11, BUILD-12, BUILD-13, BUILD-14, BUILD-15, BUILD-16, BUILD-19, CALLS-17, CALLS-18, CALLS-25, CALLS-28,
// CLUSTERS-10, CLUSTERS-35, DESTROY-82, DESTROY-83, DESTROY-85, SAFETY-1, SERVICES-40
func TestCommandsGoOnFromEveryPoint(t *testing.T) {
	t.Parallel()
	for _, units := range [][]string{
		{"Machine/store-01", "StorageCluster/store"},
		{"Machine/tools-01"},
		{"KubernetesCluster/west"},
		{"ArtifactServer/media"},
		{"ObjectUser/user", "AddonBinding/probe on KubernetesCluster/west"},
		{"GitServer/forge", "GitRepository/base"},
		{"GitOpsEngine/engine on KubernetesCluster/west"},
	} {
		t.Run(units[0], func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.walk(func(try int) {
				rules := hurt(units...)
				var edits []edit
				records, err := w.Store().Records()
				w.must(err)
				for _, unit := range units {
					if wrong := corrections[unit]; wrong != nil && records[unit].State != store.Done && (try%4 == 1 || try%4 == 2) {
						edits = append(edits, wrong...)
						rules = append(rules, rule{Unit: unit, Operation: "read", Answer: "partial", Instead: "present"})
					}
				}
				w.input(edits...)
				w.disturb(rules...)
			}, "apply")
			w.disturb()
			if left := w.undeclared(); len(left) > 0 { // only the wrong input had them
				if r := w.own("destroy", left...); r.failures() != "" {
					t.Error(r.failures())
				}
			}
			calls := len(w.lines("calls"))
			if r := w.own("apply"); r.failures() != "" || len(w.lines("calls")) > calls {
				t.Error("another `apply` does something:", r.failures(), w.lines("calls")[calls:])
			}
			undisturbed(t)
			w.same(w.state(), reference.built)

			w.must(os.RemoveAll(w.path("scars")))
			w.must(os.Mkdir(w.path("scars"), 0o755))
			w.disturb(hurt(units...)...)
			w.walk(func(int) {}, "destroy", some...)
			w.same(w.state(), reference.partly)
			w.walk(func(int) {}, "destroy")
			w.same(w.state(), reference.gone)
		})
	}
}

// With BOOTWRIGHT_WIDE, the two tests below stop at every point of a unit, and TestWithoutAPlan runs in as many worlds as
// it says. That takes minutes.
var wide = os.Getenv("BOOTWRIGHT_WIDE") != ""

// stops ends a command for one unit in the middle, and then lets the test turn back. That is at one point, and when the
// tests are wide at each one, until the command works.
func (w *world) stops(command string, at rule, back func()) {
	w.Helper()
	at.Do = "kill"
	rules := []rule{at}
	if wide {
		rules = hurt(at.Unit)
	}
	for tries := 0; ; tries++ {
		w.fresh("disturbed")
		w.disturb(rules...)
		r := w.own(command, at.Unit)
		w.disturb()
		stopped := w.lines("disturbed")
		if len(stopped) == 0 {
			if !wide || r.failures() != "" {
				w.Fatalf("nothing stops `%s` at %+v: %s", command, at, r.failures())
			}
			w.Logf("`%s` of %s was stopped %d times", command, at.Unit, tries)
			return
		}
		if back(); w.Failed() {
			w.Fatalf("this was after: %s", stopped)
		}
		if !wide {
			return
		}
	}
}

// works runs a command that must work.
func (w *world) works(command string, units ...string) report {
	w.Helper()
	r := w.own(command, units...)
	if r.failures() != "" {
		w.Fatalf("`%s` of %v: %s", command, units, r.failures())
	}
	return r
}

// Units are removed, or their removal is killed, and then the operator wants the platform after all. The Git projects were
// left with the content that was captured, and are taken up again. An add-on that has only such content is `present` as
// soon as its cluster is there, and still the new engine must get it.
//
// Proves: BUILD-14, HANDOVER-9, ENGINE-77, GIT-91, GIT-97, SAFETY-83
func TestAnInterruptedRemovalIsBuiltAgain(t *testing.T) {
	t.Parallel()
	onWest := edit{"input-files/addons/content.yaml", "- hub", "- west"}
	w := newWorld(t)
	w.input(onWest)
	w.build()
	for name, project := range map[string]string{"base": "platform/base", "engines": "platform/engines", "shared": "teams/shared"} {
		w.capture(name, project)
	}
	w.input(onWest)
	built := w.state()
	w.works("destroy", some...)
	w.works("apply")
	w.same(w.state(), built)
	const west = "KubernetesCluster/west"
	for _, at := range []rule{
		{Unit: "GitOpsEngine/engine on " + west, At: "after no engine"},
		{Unit: "GitServer/forge", At: "write secrets [GitServer/forge/temporaryCredentials], handed over false"}, // the keyring has it no more
		{Unit: west, At: "begin", Operation: "remove"},
		{Unit: west, At: "after no cluster"},
		{Unit: west, At: "write outputs [], facts 0, steps 0, all objects true, secrets [], handed over false"},
		{Unit: "StorageCluster/store"}, // most of the platform needs it
	} {
		if at.At == "" && !wide {
			continue
		}
		w.stops("destroy", at, func() {
			if r := w.own("apply"); r.failures() != "" {
				t.Error(r.failures())
			}
			w.same(w.state(), built)
		})
		w.works("apply")
	}
}

// An `apply` is killed, and then the operator gives up. What stays is the same as after a build without a failure.
//
// Proves: DESTROY-82, DESTROY-85, DESTROY-88, CLUSTERS-22
func TestAnInterruptedBuildIsRemoved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, at := range []rule{
		{Unit: "Machine/store-01", At: "after power on"},
		{Unit: "StorageCluster/store", At: "after member store-01"},
		{Unit: "KubernetesCluster/hub", At: "write has KubernetesCluster/hub/kubeconfig"},
		{Unit: "KubernetesCluster/west", Operation: "create"},
		{Unit: "AddonBinding/probe on KubernetesCluster/west", Operation: "program"},
		{Unit: "GitServer/forge", At: "after login"},
		{Unit: "GitOpsEngine/engine on KubernetesCluster/west", At: "after activate"},
		{Unit: "GitRepository/base", At: "after login"},
	} {
		w.build(at.Unit)
		if at.Unit == "GitRepository/base" { // its project stays (GIT-97)
			w.capture("base", "platform/base")
			w.input()
		}
		left := func() []string {
			t.Helper()
			uncleared := []string{"host-hub-01", "west-01", "west-02"} // no rule clears the members of a cluster
			for _, note := range w.works("destroy", at.Unit).Notes {
				if note.Code == "destroy.not-cleared" { // the operator does it (DESTROY-88)
					uncleared = append(uncleared, "host-store-01")
				}
			}
			for _, name := range uncleared {
				if machine := w.Thing("machine/" + name); machine != nil {
					machine["disk"] = nil
					w.Put("machine/"+name, machine)
				}
			}
			return w.state()
		}
		want := left()
		w.stops("apply", at, func() { w.same(left(), want) })
	}
}

// undeclared gives the units that `apply` does not know any more.
func (w *world) undeclared() []string {
	var units []string
	for _, note := range w.own("plan").Notes {
		if note.Code == "build.undeclared" {
			units = append(units, note.Object)
		}
	}
	return units
}
