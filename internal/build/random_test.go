package build

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/store"
)

// Somebody works without a plan: random commands for random units, an input that is often a wrong one, calls that fail and
// a core that dies. What a record calls `done` must stand all the same, and a few quiet commands then lead to the usual
// platform. BOOTWRIGHT_WIDE says in how many worlds: 20 take some minutes, and fewer find little. The log of a world tells
// what happened there.
//
// Proves: BUILD-14, BUILD-15, CLUSTERS-35, DESTROY-85, SAFETY-1
func TestWithoutAPlan(t *testing.T) {
	worlds, _ := strconv.Atoi(os.Getenv("BOOTWRIGHT_WIDE"))
	if worlds == 0 {
		t.Skip("BOOTWRIGHT_WIDE says in how many worlds")
	}
	t.Parallel()
	undisturbed(t)
	for n := range worlds {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.build() // and take over what goes to Git: a project that stays must not stop the next `apply` (GIT-91)
			for name, project := range map[string]string{"base": "platform/base", "engines": "platform/engines", "shared": "teams/shared"} {
				w.capture(name, project)
			}
			w.input()
			b, end, err := w.open("plan")
			w.must(err)
			work, err := look(t.Context(), b)
			w.must(err)
			end()
			run := func(command string, units ...string) (failures string) {
				t.Helper()
				failures = w.own(command, units...).failures()
				t.Logf("%s %q: %s %q", command, units, failures, w.fresh("disturbed"))
				w.stands()
				return failures
			}
			for range 30 {
				var edits []edit
				var rules []rule
				if chance := []int{0, 5, 10}[rand.IntN(3)]; chance > 0 {
					rules = []rule{{Do: "kill", Chance: chance}, {Do: "fail", Chance: chance}}
				}
				records, err := w.context().Records()
				w.must(err)
				for _, unit := range slices.Sorted(maps.Keys(corrections)) {
					if records[unit].State != store.Done && rand.IntN(5) == 0 {
						edits = append(edits, corrections[unit]...)
						rules = append(rules, rule{Unit: unit, Operation: "read", Answer: "partial", Instead: "present"})
					}
				}
				w.input(edits...)
				w.disturb(rules...)
				var units []string
				for range rand.IntN(3) {
					units = append(units, work.Units[rand.IntN(len(work.Units))].ID)
				}
				run([]string{"apply", "apply", "destroy"}[rand.IntN(3)], units...)
			}

			w.input()
			w.disturb()
			for try := 1; ; try++ {
				failures := run("apply")
				if left := w.undeclared(); len(left) > 0 { // only a wrong input had them
					failures += run("destroy", left...)
				}
				if failures == "" {
					break
				}
				if strings.Contains(failures, "(calls.host-key)") { // the system of an earlier try runs again, and a person turns it off
					w.change("machine/host-store-01", in{"power": "off"})
					w.change("machine/host-store-02", in{"power": "off"})
				}
				if try == 4 {
					t.Fatal("it does not go on")
				}
			}
			w.change("machine/host-store-02", in{"disk": nil}) // the operator clears what a silent system left there (DESTROY-88)
			w.same(w.state(), reference.built)
			if run("destroy") != "" {
				t.Error("the platform stays")
			}
			w.same(w.state(), reference.gone)
		})
	}
}

// stands checks that finished units are what their records say, and that no call saw a broken rule.
func (w *world) stands() {
	w.Helper()
	if broken := w.lines("broken"); len(broken) > 0 {
		w.Fatal(strings.Join(broken, "\n"))
	}
	records, err := w.context().Records()
	w.must(err)
	for id, r := range records {
		if r.State != store.Done {
			continue
		}
		field, needs := "cluster", []string(nil)
		switch id {
		case "KubernetesCluster/hub", "KubernetesCluster/west":
			needs = r.Needs
		case "Machine/store-01", "Machine/tools-01":
			field, needs = "owner", []string{id}
		case "AddonBinding/content on KubernetesCluster/hub":
			if !r.HandedOver.IsZero() && asMap(w.thing("engine/hub")["applications"])["content"] == nil {
				w.Errorf("%s belongs to Git, but no engine has it", id)
			}
		}
		for _, need := range needs {
			name, ok := strings.CutPrefix(need, "Machine/")
			if !ok {
				continue
			}
			machine := w.thing("machine/" + name)
			if machine == nil {
				machine = w.thing("machine/host-" + name)
			}
			if machine["power"] != "on" || asMap(machine["disk"])[field] != w.context().ID+"/"+id {
				w.Errorf("%s is done, but %s is %v", id, need, machine)
			}
		}
	}
}
