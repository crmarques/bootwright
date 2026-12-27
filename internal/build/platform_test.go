package build

import (
	"encoding/base64"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/kube"
)

// reference is the platform of testdata without a failure: its states after `apply`, after `destroy` of some units and
// after `destroy` of all, and the calls of these three commands.
var reference struct {
	sync.Once
	built, partly, gone []string
	calls               string
}

// some are units that `destroy` takes away while what holds them stays.
var some = []string{"GitServer/forge", "AddonBinding/storage on KubernetesCluster/west", "AddonBinding/elsewhere on KubernetesCluster/other",
	"AddonBinding/welcome on Machine/controller", "Machine/tools-01", "ObjectUser/user",
	"GitOpsEngine/engine on KubernetesCluster/hub", "GitOpsEngine/engine on KubernetesCluster/west"}

func undisturbed(t *testing.T) {
	t.Helper()
	reference.Do(func() {
		w := newWorld(t)
		run := func(command string, units ...string) []string {
			if r := w.run(t.Context(), command, units...); r.failures() != "" || len(w.lines("broken")) > 0 {
				t.Fatal(r.failures(), w.lines("broken"))
			}
			reference.calls += "\n# " + command + "\n" + byUnit(w.fresh("requests"))
			return w.state()
		}
		others := w.APIs["other"].Names()
		reference.built = run("apply")
		w.arrived()
		if r := w.run(t.Context(), "apply"); r.failures() != "" || len(w.lines("requests")) > 0 {
			t.Errorf("a second `apply` makes calls: %s %v", r.failures(), w.lines("requests"))
		}
		reference.partly = run("destroy", some...)
		reference.gone = run("destroy")

		// What `destroy` leaves: nothing of its own, and everything that others have (DESTROY-87, GIT-97, SECRETS-75).
		records, err := w.Store().Records()
		w.must(err)
		ring, err := w.Store().Keyring()
		w.must(err)
		for name, value := range ring {
			if !strings.HasPrefix(name, "Secret/") || strings.Contains(value.From, "/") {
				t.Errorf("the keyring still has %s from %s", name, value.From)
			}
		}
		if now := w.APIs["other"].Names(); len(records) > 0 || !slices.Equal(now, others) || w.Thing("cluster/other") == nil {
			t.Errorf("there are %d records, and on the cluster of others is %v", len(records), now)
		}
		for _, project := range []string{"platform/base", "platform/engines", "teams/shared"} {
			if len(w.branch(w.path("git", project+".git"))) == 0 {
				t.Errorf("the project %s is empty", project)
			}
		}
	})
	if reference.gone == nil {
		t.Fatal("the platform without a failure has one")
	}
}

// arrived checks what one part of the platform gives another. Two worlds with the same mix-up would be equal.
func (w *world) arrived() {
	w.Helper()
	of := func(kind, namespace, name, field string) any {
		return kube.Text(w.APIs["west"].Get(kube.Ref{APIVersion: "v1", Kind: kind, Namespace: namespace, Name: name}), field)
	}
	token, _ := w.Thing("probe/KubernetesCluster/west")["token"].(string)
	for what, pair := range map[string][2]any{
		"the address that the probe gives": {of("ConfigMap", "consumer", "place", "data.address"), "192.0.2.99"},
		"the token that the probe gives":   {of("Secret", "consumer", "token", "data.token"), base64.StdEncoding.EncodeToString([]byte(token))},
		"the class that the storage gives": {of("ConfigMap", "probe", "settings", "data.class"), "fast"},
		"the domain of the cluster":        {of("ConfigMap", "probe", "settings", "data.domain"), "apps.west.example.test"},
		"the spread of a worker":           {w.Thing("machine/west-02")["spread"], in{"group": "west/worker", "enforcement": "preferred"}},
	} {
		if got, want := fmt.Sprint(pair[0]), fmt.Sprint(pair[1]); got != want || got == "" {
			w.Errorf("%s: %q, want %q", what, got, want)
		}
	}
}

// byUnit sorts the calls of a command: by unit, and those of one unit as they came.
func byUnit(requests []string) string {
	unit := func(line string) string { name, _, _ := strings.Cut(line, ": "); return name }
	slices.SortStableFunc(requests, func(a, b string) int { return strings.Compare(unit(a), unit(b)) })
	text, last := "", ""
	for _, line := range requests {
		call, objects, _ := strings.Cut(strings.TrimPrefix(line, unit(line)+": "), "; objects ")
		if head := "\n" + unit(line) + ", with " + objects + "\n"; head != last {
			text += head
			last = head
		}
		text += "  " + call + "\n"
	}
	return text
}

// The file testdata/calls.txt has every call that builds and removes the platform, with the names of all that the module
// gets. So the tables of flows and removals in calls.md can be compared with it.
//
// Proves: CALLS-1, CALLS-2, CALLS-10, CALLS-15, CALLS-17, CALLS-28, CALLS-29, CLUSTERS-36, DESTROY-83, DESTROY-85,
// DESTROY-87, HANDOVER-3, MACHINES-106, OBJECTS-12, SAFETY-28, SECRETS-111
func TestTheCallsOfAPlatform(t *testing.T) {
	t.Parallel()
	undisturbed(t)
	want, err := os.ReadFile("testdata/calls.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(reference.calls) + "\n"; got != string(want) {
		t.Errorf("the calls are not those of testdata/calls.txt:\n%s", got)
	}
}
