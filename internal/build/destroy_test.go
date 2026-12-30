package build

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// Each unit is removed, and before and after that every command that could touch it gets an answer that forbids it.
//
// Proves: SAFETY-1, SAFETY-3, DESTROY-82, DESTROY-85
func TestNothingForeignOrUnknownIsChanged(t *testing.T) {
	t.Parallel()
	for name, world := range map[string]struct{ build, away []string }{
		"storage": {[]string{"StoragePool/volumes"}, []string{"StoragePool/volumes", "StorageCluster/store", "Machine/store-01", "ArtifactServer/media"}},
		"all": {nil, []string{"GitOpsEngine/engine on KubernetesCluster/west", "first GitOpsEngine/engine on KubernetesCluster/hub", "GitRepository/base",
			"first GitRepository/engines", "GitServer/forge", "Machine/tools-01", "KubernetesCluster/west"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.build(world.build...)
			for _, unit := range world.away {
				if other, ok := strings.CutPrefix(unit, "first "); !ok {
					w.touches(unit)
				} else if r := w.run(t.Context(), "destroy", other); r.failures() != "" {
					t.Fatal(r.failures())
				}
			}
		})
	}
}

// touches removes a unit, with every command that could touch it before and after that.
func (w *world) touches(unit string) {
	refused := func(command string, answers ...string) {
		for _, answer := range answers {
			w.disturb(rule{Unit: unit, Operation: "read", Answer: answer})
			w.refused("safety."+answer, command, unit)
		}
		w.disturb()
	}
	answers := []string{"foreign", "unknown"}
	if strings.HasPrefix(unit, "KubernetesCluster/") { // the members prove one that gives no answer (CLUSTERS-22, CLUSTERS-35)
		answers = answers[:1]
	}
	refused("destroy", answers...)
	if r := w.record(unit); r.State != store.Done {
		w.Errorf("%s: a refused `destroy` leaves the record %s", unit, r.State)
	}
	w.disturb(rule{Unit: unit, Operation: "remove", At: "begin", Do: "fail"})
	r := w.run(w.Context(), "destroy", unit)
	if now := w.record(unit); r.code(unit) != "demo.failed" || now.State != store.Failed || now.Error == nil || now.Error.Code != "demo.failed" {
		w.Errorf("%s: a failed removal gives %s, and the record %+v", unit, r.failures(), now)
	}
	refused("apply", answers...)
	if r := w.run(w.Context(), "destroy", unit); r.failures() != "" {
		w.Fatal(r.failures())
	}
	if left, _ := os.ReadDir(w.path("services")); unit == "ArtifactServer/media" && len(left) > 0 {
		w.Errorf("the folder of the server stays: %v", left)
	}
	refused("apply", "foreign", "unknown")
	if r := w.record(unit); r.State != "" {
		w.Errorf("%s: a refused `apply` leaves a record: %+v", unit, r)
	}
}

// Proves: SAFETY-88, ADDONS-45, DESTROY-87
func TestMoreWouldBeLostThanWasShown(t *testing.T) {
	t.Parallel()
	const unit = "AddonBinding/elsewhere on KubernetesCluster/other"
	w := newWorld(t)
	w.build(unit)
	b, end, err := w.open("destroy")
	w.must(err)
	defer end()
	gone, err := b.LookAway(t.Context(), []string{unit})
	w.must(err)
	if len(gone) != 1 || len(gone[0].Loses) > 0 {
		t.Fatalf("it would take %+v", gone)
	}
	theirs := kube.Ref{APIVersion: "v1", Kind: "ConfigMap", Namespace: "storage", Name: "theirs"}
	w.APIs["other"].Put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": in{"name": "theirs", "namespace": "storage"}})
	outcomes, err := b.Destroy(t.Context(), gone)
	w.must(err)
	if outcomes[0].Err == nil || outcomes[0].Err.Code != "safety.no-consent" || w.record(unit).State != store.Done || w.APIs["other"].Get(theirs) == nil {
		t.Errorf("it ends with %+v", outcomes[0])
	}
	gone, err = b.LookAway(t.Context(), []string{unit})
	w.must(err)
	if !slices.Contains(gone[0].Loses, theirs.String()) {
		t.Errorf("the question does not name %s: %v", theirs, gone[0].Loses)
	}
	outcomes, err = b.Destroy(t.Context(), gone)
	w.must(err)
	if !outcomes[0].Done || w.record(unit).State != "" {
		t.Errorf("it ends with %+v", outcomes[0].Err)
	}
	if left := w.APIs["other"].Names(); !slices.Equal(left, []string{"Namespace/kube-system"}) || w.Thing("cluster/other") == nil {
		t.Errorf("on the cluster of others stays %v", left)
	}
}

// withData gives two add-ons with their bindings: `data` has a volume claim, and `room` its Namespace, which it makes when the
// cluster does not have it already.
func withData(target, namespace string) map[string]string {
	files := map[string]string{}
	const flow = "  flow:\n    - name: content\n      k8s: {}\n"
	room := flow
	if namespace == "kube-system" {
		room = strings.Replace(flow, " {}", "\n        existing:\n          - apiVersion: v1\n            kind: Namespace\n            name: kube-system", 1)
	}
	for _, one := range []struct{ name, spec, content string }{
		{"room", room + "\n  delivers:\n    - capability: room\n", "Namespace\nmetadata:\n  name: " + namespace + "\n"},
		{"data", "  requires:\n    - room\n\n" + flow, "PersistentVolumeClaim\nmetadata:\n  name: files\n  namespace: " + namespace + "\n"},
	} {
		folder, name := "addons/"+one.name+"/", "\nmetadata:\n  name: "+one.name+"\n\nspec:\n  "
		files[folder+"README.md"] = "# " + one.name + "\n"
		files[folder+"addon.yaml"] = head + "Addon" + name + "description: Data.\n\n  target:\n    kind: KubernetesCluster\n\n" + one.spec
		files[folder+"k8s/content/kustomization.yaml"] = "apiVersion: kustomize.config.k8s.io/v1alpha1\nkind: Component\n\nresources:\n  - content.yaml\n"
		files[folder+"k8s/content/content.yaml"] = "apiVersion: v1\nkind: " + one.content
		files["input-files/addons/"+one.name+".yaml"] = head + "AddonBinding" + name + "addon: " + one.name + "\n\n  targets:\n    kind: " + target
	}
	return files
}

// The volume claim of an add-on stays, and `destroy` says so with its namespace. The next build goes on with it, and its clean-up
// has nothing to say. When the add-on with its Namespace goes too, the question names the claim, and nobody says that it stays.
// A cluster of others stays with what it had before, also when its record goes.
//
// Proves: ADDONS-48
func TestTheDataOfAnAddonStays(t *testing.T) {
	t.Parallel()
	const unit, space, claim = "AddonBinding/data on KubernetesCluster/other", "AddonBinding/room on KubernetesCluster/other", "PersistentVolumeClaim/files in files"
	built := func(namespace string) *world {
		w := newWorld(t)
		w.Input(func(files map[string]string) {
			maps.Copy(files, withData("KubernetesCluster\n\n    names:\n      - other\n", namespace))
		})
		w.build(unit)
		return w
	}
	w := built("files")
	r := w.run(t.Context(), "destroy", unit)
	if r.failures() != "" || w.record(unit).State != "" || !slices.Equal(r.notes(), []string{"addons.data-stays " + unit}) || !strings.Contains(r.Notes[0].Message, claim) {
		t.Errorf("it ends with %s and the notes %+v", r.failures(), r.Notes)
	}
	if left := w.APIs["other"].Names(); !slices.Contains(left, claim) {
		t.Errorf("on the cluster stays %v", left)
	}
	w.build(unit)
	again := w.record(unit)
	again.State = store.Working
	w.Write(func(writer *store.Writer) error { return writer.Put(again) })
	if r := w.run(t.Context(), "apply", unit); r.failures() != "" || len(r.notes()) > 0 || w.record(unit).State != store.Done {
		t.Errorf("a new try ends with %s and the notes %v", r.failures(), r.notes())
	}
	b, end, err := w.open("destroy")
	w.must(err)
	gone, err := b.LookAway(t.Context(), []string{unit, space})
	w.must(err)
	end()
	if len(gone) != 2 || !slices.Equal(gone[1].Loses, []string{claim}) {
		t.Errorf("the question names %+v", gone)
	}
	if r := w.run(t.Context(), "destroy", unit, space); r.failures() != "" || len(r.notes()) > 0 || slices.Contains(w.APIs["other"].Names(), claim) {
		t.Errorf("it ends with %s and the notes %+v, and on the cluster stays %v", r.failures(), r.Notes, w.APIs["other"].Names())
	}
	w = built("kube-system")
	if r := w.run(t.Context(), "destroy", "KubernetesCluster/other"); r.failures() != "" || !slices.Equal(r.notes(), []string{"addons.data-stays " + unit}) {
		t.Errorf("on a cluster of others it ends with %s and the notes %+v", r.failures(), r.Notes)
	}
}

// The root of the group is on a member that goes, so its workload goes too, and is removed on its own. The claim is lost with the
// cluster, so nobody says that it stays.
//
// Proves: ADDONS-48, GROUPS-10
func TestTheDataOfAWorkloadGoesWithItsMember(t *testing.T) {
	t.Parallel()
	const unit = "AddonBinding/data on ClusterGroup/pair"
	w := newWorld(t)
	more := withData("ClusterGroup\n\n    names:\n      - pair\n\n  gitOps:\n    repositoryRef: base\n", "kube-system")
	more["input-files/addons/joined.yaml"] = ""
	w.grouped(pair, more)
	w.build()
	r := w.run(t.Context(), "destroy", hub)
	if r.failures() != "" || w.record(unit).Unit != "" || w.record(west).State != store.Done {
		t.Errorf("it ends with %s, and the records are %+v and %+v", r.failures(), w.record(unit), w.record(west))
	}
	if slices.ContainsFunc(r.notes(), func(note string) bool { return strings.HasPrefix(note, "addons.data-stays") }) {
		t.Errorf("the cluster is gone, and the notes are %+v", r.Notes)
	}
}

// `destroy` is killed when nothing is gone yet. So the thing still looks finished, and `apply` must not take it for that:
// the removal could have gone further than anybody can see. As soon as `apply` begins with a unit, the record says no more
// that `destroy` has begun with it.
//
// Proves: BUILD-15, BUILD-19, DESTROY-89
func TestABegunRemovalIsNotUndone(t *testing.T) {
	t.Parallel()
	const unit, pool = "StorageCluster/store", "StoragePool/volumes"
	w := newWorld(t)
	w.build(pool)
	before := w.Thing("storage/store")["id"]
	for _, c := range []struct {
		command, unit, operation string // where it is killed
		begun                    []string
	}{{"destroy", unit, "remove", []string{unit, pool}}, {"apply", unit, "remove", []string{pool}}, {"apply", pool, "create", nil}} {
		w.disturb(rule{Unit: c.unit, Operation: c.operation, At: "begin", Do: "kill", Always: true})
		if r := w.own(c.command, pool, unit); r.Error != "killed" || w.record(unit).Removing != (c.unit == unit) {
			t.Fatalf("%s, and the record is %+v", r.failures(), w.record(unit))
		}
		if id := w.Thing("storage/store")["id"]; id == nil || (id == before) != (c.unit == unit) {
			t.Fatalf("after `%s`, the cluster is %v, and it was %v", c.command, id, before)
		}
		begun := slices.DeleteFunc([]string{"Machine/store-01", unit, pool}, func(id string) bool { return !w.record(id).Destroying })
		if !slices.Equal(begun, c.begun) {
			t.Errorf("after `%s`, `destroy` has begun with %v", c.command, begun)
		}
	}
	w.disturb()
	w.build(pool)
	if r := w.record(unit); r.State != store.Done || r.Removing || w.Thing("storage/store")["id"] == before {
		t.Errorf("it is the old one, and the record is %+v", r)
	}
}

// A Git server is not proved absent: its group and its projects stay, and a login of the operator works after it. The first
// login is only there while it is built.
//
// Proves: CALLS-28, DESTROY-85, SECRETS-111, SECRETS-114, SECRETS-115
func TestAGitServerWithTheLoginOfTheOperator(t *testing.T) {
	t.Parallel()
	const unit = "GitServer/forge"
	for when, before := range map[string]bool{"set before the build": true, "replaced after it": false} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.build("AddonBinding/forge on KubernetesCluster/hub")
			theirs := map[string]map[string]string{"forge-token": {"token": "a-token-of-the-operator"}}
			if before {
				w.Set(theirs)
			}
			const first = unit + "/temporaryCredentials"
			w.disturb(rule{Unit: unit, Operation: "create", At: "after login", Do: "fail"})
			if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" || w.Value(first).Parts == nil {
				t.Errorf("%s, and the next try does not know the first login", r.failures())
			}
			w.disturb()
			w.build(unit)
			if w.Value(first).Parts != nil || slices.Contains(w.record(unit).Secrets, first) {
				t.Error("the first login is kept, although the lasting one works")
			}
			w.Set(theirs)
			w.disturb(rule{Unit: unit, Operation: "read", Answer: "present", Instead: "absent"})
			if r := w.run(t.Context(), "destroy", unit); r.failures() != "" || w.record(unit).State != "" || w.Thing("git/forge") != nil {
				t.Errorf("%s, and the record is %+v", r.failures(), w.record(unit))
			}
			if token := w.Value("Secret/forge-token"); (token.Parts != nil) != before { // what the unit gave goes with it
				t.Errorf("the keyring has %+v", token)
			}
		})
	}
}

// notes gives what a command told although nothing failed.
func (r report) notes() []string {
	var all []string
	for _, n := range r.Notes {
		all = append(all, n.Code+" "+n.Object)
	}
	slices.Sort(all)
	return all
}

// Proves: DESTROY-83, DESTROY-85, DESTROY-88, OS-98, OS-99, MACHINES-106, MACHINES-108, MACHINES-113, SAFETY-1, SAFETY-2
func TestASystemThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	const physical, virtual, thing = "Machine/store-01", "Machine/tools-01", "machine/host-store-01"
	w := newWorld(t)
	w.build(physical)

	// Another system answers. So the hardware of the machine is not touched either.
	system := w.Thing(thing)["disk"]
	w.Change(thing, in{"disk": in{"system": "another key", "owner": nil}})
	w.refused("calls.host-key", "destroy", physical)
	if r := w.record(physical); r.State != store.Done {
		t.Errorf("the record is %+v", r)
	}
	w.Change(thing, in{"disk": in{"system": asMap(system)["system"], "owner": "of others"}})
	w.refused("safety.foreign", "destroy", physical)
	w.Change(thing, in{"disk": system})

	// A physical machine that is on can be that of others now. Somebody must look.
	w.Change(thing, in{"silent": true})
	w.refused("safety.machine-on", "destroy", physical)
	if e := w.record(physical).Error; e == nil || e.Code != "safety.machine-on" {
		t.Errorf("the record names %+v", e)
	}
	w.Change(thing, in{"power": "off"})
	stays := func(r report, state string) {
		t.Helper()
		r.Notes = slices.DeleteFunc(r.Notes, func(n *fail.Error) bool { return n.Code == "build.failed" }) // the question says why it starts again
		if r.failures() != "" || !slices.Equal(r.notes(), []string{"destroy.not-cleared " + physical, "os.left " + physical}) || w.record(physical).State != state {
			t.Errorf("it ends with %s and the notes %v", r.failures(), r.notes())
		}
		for _, n := range r.Notes {
			if n.Code == "destroy.not-cleared" && !strings.Contains(n.Message, "DISK-STORE-01") {
				t.Errorf("nothing names the disk: %s", n.Message)
			}
			if again := state != ""; strings.HasPrefix(n.Message, "From the clean-up of the earlier try: ") != again || strings.HasPrefix(n.Next, "Nothing to do when ") != again {
				t.Errorf("%s: %s %s", n.Code, n.Message, n.Next) // `destroy` leaves the usual advice
			}
		}
	}
	w.fresh("requests")
	stays(w.run(t.Context(), "destroy", physical), "")
	if !slices.ContainsFunc(w.lines("requests"), func(line string) bool {
		return strings.HasPrefix(line, physical+": remove ") && strings.Contains(line, "inputs reason")
	}) {
		t.Errorf("the provider does not get why it must wait: %v", w.lines("requests"))
	}
	if machine := w.Thing(thing); machine["power"] != "off" || machine["medium"] != nil || machine["disk"] == nil {
		t.Errorf("the machine is %v", machine)
	}

	// The machine was built on the wrong host, and does not answer there. `apply` on the right one says what stays.
	w.Change(thing, in{"silent": false, "disk": nil})
	w.input(corrections[physical]...)
	w.disturb(rule{Unit: physical, Operation: "power", At: "begin", Do: "fail"})
	if r := w.run(t.Context(), "apply", physical); r.code(physical) != "demo.failed" {
		t.Fatal(r.failures())
	}
	w.disturb()
	w.Change("machine/host-store-02", in{"silent": true})
	w.input()
	stays(w.run(t.Context(), "apply", physical), store.Done)

	// A system answers the look, and is silent when it is to be cleared. The next command goes on without it.
	w.build(virtual)
	w.disturb(rule{Unit: virtual, Operation: "remove", At: "begin", Do: "change", Thing: "machine/tools-01", Fields: in{"silent": true}})
	w.refused("safety.unknown", "destroy", virtual)
	if r := w.record(virtual); r.State != store.Failed || !r.Removing || r.Outputs["hostKey"] == nil {
		t.Errorf("the record is %+v", r)
	}
	r := w.run(t.Context(), "destroy", virtual)
	if r.failures() != "" || !slices.Equal(r.notes(), []string{"os.left " + virtual}) || w.Thing("machine/tools-01") != nil || w.record(virtual).State != "" {
		t.Errorf("it ends with %s and the notes %v", r.failures(), r.notes())
	}

	// Nothing asks one that goes with the cluster of its machine.
	w.build(virtual)
	r = w.run(t.Context(), "destroy", "KubernetesCluster/hub")
	if r.failures() != "" || !slices.Equal(r.notes(), []string{"destroy.not-cleared Machine/hub-01", "os.left " + virtual}) || w.record(virtual).State != "" {
		t.Errorf("it ends with %s and the notes %v", r.failures(), r.notes())
	}
}

// The clean-up of an `apply` cannot reach the system of the earlier try, and the command ends before a new installer has
// named its disk. The old system is still there, so each later removal says it too. No other call gets the old disk.
//
// Proves: CALLS-17, CALLS-28, DESTROY-88, OS-99
func TestASystemThatACleanUpLeaves(t *testing.T) {
	t.Parallel()
	const (
		disk  = " So it stays on the root disk serialNumber DISK-STORE-01, sizeBytes 480103981056."
		entry = " So an entry that it has on a registration server stays there."
	)
	for unit, c := range map[string]struct{ thing, stays string }{
		"Machine/store-01": {"machine/host-store-01", disk},
		"Machine/tools-01": {"machine/tools-01", ""}, // its disk goes with it
	} {
		// Before `start`, the record has the host key of the new system already, and this one does not answer either.
		for ends, reason := range map[string]string{"media": "Its system was not removed.", "start": "The system does not answer."} {
			t.Run(unit+" "+ends, func(t *testing.T) {
				t.Parallel()
				w := newWorld(t)
				w.disturb(rule{Unit: unit, Operation: "power", At: "begin", Do: "fail"}) // the system is installed
				if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" {
					t.Fatal(r.failures())
				}
				w.Change(c.thing, in{"silent": true})
				w.disturb(rule{Unit: unit, Operation: ends, At: "begin", Do: "fail"})
				w.fresh("requests")
				if r := w.run(t.Context(), "apply", unit); r.code(unit) != "demo.failed" {
					t.Fatal(r.failures())
				}
				for _, line := range w.lines("requests") {
					if strings.Contains(line, "rootDisk") && !strings.Contains(line, ": read ") && !strings.Contains(line, ": remove ") {
						t.Errorf("it gets the disk of the earlier try: %s", line)
					}
				}
				r := w.run(t.Context(), "destroy", unit)
				var says []string
				for _, n := range r.Notes {
					says = append(says, n.Message)
				}
				slices.Sort(says)
				want := []string{reason + entry}
				if c.stays != "" {
					want = append(want, reason+c.stays)
				}
				if got := strings.Join(says, "\n"); r.failures() != "" || got != strings.Join(want, "\n") {
					t.Errorf("it ends with `%s`, and says %q", r.failures(), got)
				}
			})
		}
		t.Run(unit+" removed from inside", func(t *testing.T) { // nothing stays, also when the command ends right after it
			t.Parallel()
			w := newWorld(t)
			w.build(unit)
			w.disturb(rule{Unit: unit, At: "write outputs [macAddresses media medium nativeID started], facts 0, steps 0, all objects true, secrets [], handed over false", Do: "kill"})
			if r := w.own("destroy", unit); r.Error != "killed" {
				t.Fatal(r.failures())
			}
			if r := w.run(t.Context(), "destroy", unit); r.failures() != "" || len(r.Notes) > 0 {
				t.Errorf("it ends with `%s`, and says %v", r.failures(), r.Notes)
			}
		})
	}
}

// The clean-up of an `apply` left the old system of a machine that is a member of a cluster now. The installer of the
// cluster writes its disks, so nobody knows any more what is there.
//
// Proves: DESTROY-88, OS-99
func TestAMemberForgetsItsOldDisk(t *testing.T) {
	t.Parallel()
	const unit = "Machine/hub-01"
	w := newWorld(t)
	w.build(unit)
	left := w.record(unit)
	left.State, left.Outputs["rootDisk"] = store.Working, in{"serialNumber": "DISK-HUB-01"}
	w.Write(func(writer *store.Writer) error { return writer.Put(left) })
	w.build(unit)
	if r := w.run(t.Context(), "destroy", unit); r.failures() != "" || len(r.Notes) > 0 {
		t.Errorf("it ends with `%s`, and says %v", r.failures(), r.Notes)
	}
}

// forget drops the records of units and of what stands in them, as `bootwright forget` does. Nothing gets a call.
func (w *world) forget(units ...string) {
	w.Helper()
	b, end, err := w.open("forget")
	w.must(err)
	defer end()
	gone, unknown := plan.Forget(b.known(), units, func(commit string) (*input.Model, error) { return b.Former(w.Context(), commit) })
	if unknown != nil {
		w.Fatal(unknown)
	}
	for _, g := range gone {
		w.must(b.forget(g.ID))
	}
}

// A site is lost, and `forget` drops what stood there. What only used it stays `done`, also with a need that has no record
// any more, and `destroy` still works on it.
//
// Proves: CLUSTERS-22, DESTROY-81, DESTROY-86
func TestWhatStaysAfterALoss(t *testing.T) {
	t.Parallel()
	const west, hub = " on KubernetesCluster/west", " on KubernetesCluster/hub"
	for name, c := range map[string]struct{ forget, goes, stays []string }{
		"the storage, and a member of a cluster": {[]string{"StorageCluster/store", "Machine/west-01"}, []string{"ObjectUser/user", "StoragePool/volumes"},
			[]string{"Machine/store-01", "KubernetesCluster/west", "AddonBinding/storage" + west, "AddonBinding/probe" + west, "GitOpsEngine/engine" + west}},
		"the cluster with the Git server": {[]string{"Machine/hub-01"}, []string{"KubernetesCluster/hub", "GitServer/forge", "GitRepository/base", "GitOpsEngine/engine" + hub},
			[]string{"StorageCluster/store", "KubernetesCluster/west", "AddonBinding/probe" + west, "GitOpsEngine/engine" + west}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.input(onOther)
			w.build()
			w.forget(c.forget...)
			for _, unit := range slices.Concat(c.forget, c.goes) {
				if r := w.record(unit); r.State != "" {
					t.Errorf("the record of %s is %+v", unit, r)
				}
			}
			for _, unit := range c.stays {
				if r := w.record(unit); r.State != store.Done {
					t.Errorf("the record of %s is %+v", unit, r)
				}
			}
			w.fresh("requests")
			if r := w.run(t.Context(), "destroy"); r.failures() != "" {
				t.Fatal(r.failures())
			}
			for _, line := range w.fresh("requests") {
				if slices.ContainsFunc(slices.Concat(c.forget, c.goes), func(unit string) bool { return strings.HasPrefix(line, unit+": ") }) {
					t.Errorf("a thing that nobody knows any more gets a call: %s", line)
				}
			}
			if records, err := w.Store().Records(); err != nil || len(records) > 0 {
				t.Errorf("these records stay: %v %v", records, err)
			}
		})
	}
}

// A cluster with members on two others goes with them. While one of these stands, no record goes: without the other one, a
// later `destroy` could not tell that a part of this cluster is gone already.
//
// Proves: DESTROY-83
func TestWhatGoesWithTwoClusters(t *testing.T) {
	t.Parallel()
	const one, two, inside = "KubernetesCluster/one", "KubernetesCluster/two", "KubernetesCluster/inside"
	w := newWorld(t)
	w.Write(func(writer *store.Writer) error {
		var errs []error
		for _, unit := range []string{one, two, inside} {
			built := store.Source{Commit: strings.Repeat("0", 40), Digest: "x"}
			errs = append(errs, writer.Put(store.Record{Unit: unit, State: store.Working, Built: built}))
		}
		return errors.Join(errs...)
	})
	b, end, err := w.open("destroy")
	w.must(err)
	defer end()
	removal := func(unit string, with ...string) *plan.Removal {
		return &plan.Removal{Unit: &plan.Unit{ID: unit}, With: with}
	}
	r := &removing{Builder: b, all: []*plan.Removal{removal(inside, one, two), removal(one), removal(two)}, gone: map[string]bool{}}
	w.must(r.settle(one))
	if len(b.records) != 3 {
		t.Errorf("after the first one there are only the records %v", b.records)
	}
	w.must(r.settle(two))
	if len(b.records) != 0 {
		t.Errorf("at the end there are the records %v", b.records)
	}
}

// Only what a cluster shuts down from inside is proved ours.
//
// Proves: CLUSTERS-22, DESTROY-88, MACHINES-106, MACHINES-113
func TestAMemberThatRunsIsNotCut(t *testing.T) {
	t.Parallel()
	const unit, member, thing = "KubernetesCluster/hub", "Machine/hub-01", "machine/host-hub-01"
	w := newWorld(t)
	w.build(unit)
	w.disturb(rule{Unit: unit, Operation: "read", Answer: "unknown"})
	w.refused("safety.machine-on", "destroy", unit)
	w.disturb()
	w.Change("cluster/hub", in{"members": []string{}}) // the machine has left the cluster
	r := w.run(t.Context(), "destroy", unit)
	if r.code(unit) != "safety.machine-on" || w.Thing(thing)["power"] != "on" || !strings.Contains(r.failures(), member) {
		t.Errorf("it ends with %s, and the machine is %v", r.failures(), w.Thing(thing))
	}
	w.Change(thing, in{"power": "off"}) // the operator has looked
	r = w.run(t.Context(), "destroy", unit)
	if r.failures() != "" || !slices.Equal(r.notes(), []string{"destroy.not-cleared " + member}) || w.record(unit).State != "" {
		t.Errorf("it ends with %s and the notes %v", r.failures(), r.notes())
	}
}
