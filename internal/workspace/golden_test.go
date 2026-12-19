package workspace

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
)

// update rewrites every golden of this package instead of comparing it:
// ./scripts/go test -count=1 ./internal/workspace/ -run Golden -update
var update = flag.Bool("update", false, "rewrite testdata/*.golden from the current output")

func matchesGolden(t *testing.T, name, text string) {
	t.Helper()
	if text == "" || !strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\n\n") {
		t.Fatalf("%s: the text must end in exactly one newline", name)
	}
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != text {
		t.Errorf("%s differs; rerun with -update if the change is intended (-golden +got):\n%s", path, lineDiff(string(want), text))
	}
}

// lineDiff lists the lines only the golden holds (-) and only the output holds (+).
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	common := make([][]int, len(w)+1)
	for i := range common {
		common[i] = make([]int, len(g)+1)
	}
	for i := len(w) - 1; i >= 0; i-- {
		for j := len(g) - 1; j >= 0; j-- {
			if w[i] == g[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out strings.Builder
	for i, j := 0, 0; i < len(w) || j < len(g); {
		switch {
		case i < len(w) && j < len(g) && w[i] == g[j]:
			i, j = i+1, j+1
		case i < len(w) && (j == len(g) || common[i+1][j] >= common[i][j+1]):
			fmt.Fprintf(&out, "-%d: %s\n", i+1, w[i])
			i++
		default:
			fmt.Fprintf(&out, "+%d: %s\n", j+1, g[j])
			j++
		}
	}
	return out.String()
}

func synthetic(kind api.Kind, name string, spec any) api.Object {
	return api.Object{Kind: kind, Metadata: api.Metadata{Name: name}, Spec: spec}
}

// Survivors names the objects whose native ownership a recovery must verify
// again. The golden lists them for every tracked example blueprint and states
// the decision for each arm that changes it.
func TestSurvivorsGolden(t *testing.T) {
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := filepath.Glob("../../examples/*/input-files")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, dir := range dirs {
		name := filepath.Base(filepath.Dir(dir))
		if name == "wip" {
			continue
		}
		src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		b, err := blueprint.Resolve(t.Context(), src.Files, packages)
		if err != nil {
			t.Fatalf("%s: %#v", name, err)
		}
		fmt.Fprintf(&out, "example %s\n", name)
		survivors := Survivors(b.Objects)
		if len(survivors) == 0 {
			out.WriteString("  -\n")
		}
		for _, id := range survivors {
			fmt.Fprintf(&out, "  %s\n", id)
		}
	}
	out.WriteString("arms\n")
	for _, arm := range []struct {
		label  string
		object api.Object
	}{
		{"CephCluster", synthetic(api.CephCluster, "x", &api.CephClusterSpec{})},
		{"GitOpsEngine", synthetic(api.GitOpsEngine, "x", &api.GitOpsEngineSpec{})},
		{"GitRepository", synthetic(api.GitRepository, "x", &api.GitRepositorySpec{})},
		{"GitServer managed", synthetic(api.GitServer, "x", &api.GitServerSpec{Managed: &api.ManagedGitServer{}})},
		{"GitServer external", synthetic(api.GitServer, "x", &api.GitServerSpec{External: &api.ExternalGitServer{}})},
		{"Machine install", synthetic(api.Machine, "x", &api.MachineSpec{OS: api.MachineOS{Install: &api.MachineInstall{}}})},
		{"Machine clusterInstalled", synthetic(api.Machine, "x", &api.MachineSpec{OS: api.MachineOS{ClusterInstalled: &struct{}{}}})},
		{"Machine uninstalled", synthetic(api.Machine, "x", &api.MachineSpec{OS: api.MachineOS{Uninstalled: &struct{}{}}})},
		{"Machine provided", synthetic(api.Machine, "x", &api.MachineSpec{OS: api.MachineOS{Provided: &struct{}{}}})},
		{"OpenShiftCluster", synthetic(api.OpenShiftCluster, "x", &api.OpenShiftClusterSpec{})},
		{"Secret", synthetic(api.Secret, "x", &api.SecretSpec{})},
		{"Network", synthetic(api.Network, "x", &api.NetworkSpec{})},
		{"MachineProvider", synthetic(api.MachineProvider, "x", &api.MachineProviderSpec{})},
		{"AddonBinding", synthetic(api.AddonBinding, "x", &api.AddonBindingSpec{})},
	} {
		verdict := "no"
		if len(Survivors([]api.Object{arm.object})) == 1 {
			verdict = "yes"
		}
		fmt.Fprintf(&out, "  %-26s %s\n", arm.label, verdict)
	}
	matchesGolden(t, "survivors.golden", out.String())
}

// Every field of engine.Record is classified as inside or outside the digest
// that the apply checkpoint stores as its evidence. A field added without a
// classification, or classified against what observationDigest does, fails.
var checkpointDigestFields = map[string]bool{
	"PreviousProducer": true, "PreviousRequest": true, "PreviousAttempt": true, "ImmutableMembers": true,
	"RetirementAttempt": false, "RetirementPin": false, "StopRequired": false, "RetirementID": false,
	"InstallRequest": true, "PriorAttempt": false, "PriorRequest": false, "Withdrawal": false, "Continuation": false, "CreationCommit": true,
	"Initial": true, "Profile": false, "ServiceTag": false, "ServiceImage": false,
	"Recipe": false, "Sources": false, "Receiver": false, "Disposition": false,
	"ApprovedPin": true, "Immutable": true, "Action": false, "Receipts": true,
	"Access": false, "Needs": false, "Pins": true, "Object": false, "ObservedAt": false,
	"Registered": false, "Creator": true, "Request": true, "Identity": true,
	"Commit": false, "Operation": false, "Attempt": false, "Outcome": true,
	"Output": false, "Worker": false,
}

func fillValue(v reflect.Value, depth int) {
	if depth > 6 {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillValue(v.Elem(), depth+1)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(time.Unix(1_700_000_000, 0).UTC()))
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fillValue(v.Field(i), depth+1)
			}
		}
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fillValue(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fillValue(key, depth+1)
		fillValue(value, depth+1)
		m.SetMapIndex(key, value)
		v.Set(m)
	}
}

func TestRecordFieldsAreClassifiedForCheckpointDigest(t *testing.T) {
	typ := reflect.TypeFor[engine.Record]()
	digest := func(r engine.Record) string {
		return observationDigest(&engine.State{Records: map[string]engine.Record{"Machine/x": r}})
	}
	var full engine.Record
	fillValue(reflect.ValueOf(&full).Elem(), 0)
	base := digest(full)
	seen := map[string]bool{}
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		seen[name] = true
		inside, classified := checkpointDigestFields[name]
		if !classified {
			t.Errorf("engine.Record.%s is not classified; state whether observationDigest covers it in checkpointDigestFields", name)
			continue
		}
		changed := full
		reflect.ValueOf(&changed).Elem().Field(i).SetZero()
		if moved := digest(changed) != base; moved != inside {
			t.Errorf("engine.Record.%s is classified inside=%t but changing it moves the digest=%t", name, inside, moved)
		}
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for name := range checkpointDigestFields {
			if !yield(name) {
				return
			}
		}
	}) {
		if !seen[name] {
			t.Errorf("checkpointDigestFields names %s, which engine.Record no longer has", name)
		}
	}
}
