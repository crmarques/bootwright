package build

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
)

// onOther lets the virtual machines run on the cluster of others. So a test with them builds less.
var onOther = edit{"input-files/machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n"}

// another gives one more cluster an API with a login.
func (w *world) another(name string) {
	w.Helper()
	w.APIs[name] = kubetest.Start(w.TB)
	w.APIs[name].Before = func(string, kube.Ref) *kubetest.Refusal { return w.Arrive(name) }
	data, err := os.ReadFile(w.path("about"))
	w.must(err)
	var about in
	w.must(json.Unmarshal(data, &about))
	asMap(about["kubeconfigs"])[name] = string(w.APIs[name].Kubeconfig)
	w.Save("about", about)
}

// removed runs a `destroy` that must work.
func (w *world) removed(units ...string) {
	w.Helper()
	if r := w.run(w.Context(), "destroy", units...); r.failures() != "" || w.record(units[0]).State != "" {
		w.Fatal(r.failures())
	}
}

// The first try of a cluster fails, and its machines stand. A correction that would leave them another way than declared,
// or in the records of two clusters, is refused. The way out that `apply` names then works.
//
// Proves: BUILD-7, CLUSTERS-37, DESTROY-90, PROVIDERS-70
func TestACorrectedClusterOnFinishedMachines(t *testing.T) {
	t.Parallel()
	const west, east, machine = "KubernetesCluster/west", "KubernetesCluster/east", "Machine/west-01"
	const file = "input-files/clusters/west.yaml"
	renamed := []edit{onOther, {file, "metadata:\n  name: west", "metadata:\n  name: east"}}
	for _, name := range []string{"storage", "engine", "probe", "consumer"} {
		renamed = append(renamed, edit{"input-files/addons/" + name + ".yaml", "- west", "- east"})
	}
	w := newWorld(t)
	spread := func(as string) {
		t.Helper()
		if got := w.Thing("machine/west-01")["spread"]; !reflect.DeepEqual(got, in{"group": "west/controlPlane", "enforcement": as}) {
			t.Errorf("the machine is spread as %v, not %s", got, as)
		}
	}
	w.input(onOther, edit{file, "\n  endpoints:\n", "\n  placement:\n    spread:\n      - role: controlPlane\n        across: host\n        enforcement: required\n\n  endpoints:\n"})
	w.disturb(rule{Unit: west, Operation: "media", At: "begin", Do: "fail"})
	if r := w.run(t.Context(), "apply", west); r.code(west) != "demo.failed" || w.record(machine).State != store.Done {
		t.Fatal(r.failures())
	}
	w.disturb()
	spread("required")
	w.input(renamed...)
	w.refused("clusters.machine-taken", "apply", east)
	w.input(onOther)
	w.refused("build.locked", "apply", west)
	w.refused("destroy.member", "destroy", machine)
	w.removed(machine, west)
	w.build(west)
	spread("preferred")

	w.input(renamed...)
	w.refused("clusters.machine-taken", "apply", east)
	w.removed(west)
	w.another("east")
	w.build(east)
	if w.Thing("cluster/east") == nil || w.Thing("machine/west-01")["power"] != "on" || w.Thing("machine/west-02")["power"] != "on" {
		t.Errorf("the cluster is %v, and its members are %v and %v", w.Thing("cluster/east"), w.Thing("machine/west-01"), w.Thing("machine/west-02"))
	}
	w.input(onOther)
	w.refused("clusters.machine-taken", "apply", west)
}

// A machine gets another name in the input. Its host is the same, and so is what stands on it.
//
// Proves: SAFETY-12
func TestAnotherNameForAMachine(t *testing.T) {
	t.Parallel()
	const old, renamed, other, thing = "Machine/store-01", "Machine/store-09", "Machine/hub-01", "machine/host-store-01"
	for name, rules := range map[string][]rule{"done": {}, "failed": {{Unit: old, Operation: "wait", At: "begin", Do: "fail"}}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.disturb(rules...)
			if r := w.run(t.Context(), "apply", old); (r.code(old) == "") != (name == "done") {
				t.Fatal(r.failures())
			}
			w.disturb()
			w.input(edit{"input-files/machines/store-01.yaml", "metadata:\n  name: store-01", "metadata:\n  name: store-09"},
				edit{"input-files/storage/store.yaml", "machineRef: store-01", "machineRef: store-09"})
			w.refused("safety.duplicate", "apply", renamed)
			w.Change(thing, in{"power": "off"}) // so its power says nothing
			w.refused("safety.duplicate", "apply", renamed)

			// Two records can also come from elsewhere, such as `context take`. Then nobody knows whose machine it is.
			r := w.record(old)
			r.Unit, r.Owner = other, w.Store().ID+"/"+other
			w.Write(func(writer *store.Writer) error { return writer.Put(r) })
			w.refused("safety.duplicate", "destroy", old)
			w.refused("safety.duplicate", "destroy", other)
			w.Write(func(writer *store.Writer) error { return writer.Drop(other) }) // `forget`

			w.removed(old)
			w.build(renamed)
			if system := asMap(w.Thing(thing)["disk"])["owner"]; system != w.record(renamed).Owner {
				t.Errorf("the machine has the system of %v", system)
			}
		})
	}
}
