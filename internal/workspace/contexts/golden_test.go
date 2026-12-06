package contexts_test

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// update rewrites each golden this package compares instead of comparing it:
// ./scripts/go test ./internal/workspace/contexts -run Golden -update
var update = flag.Bool("update", false, "rewrite testdata/*.golden from the current output")

// matchesTextGolden compares bytes that are not one compact JSON document, such
// as JSON Lines, YAML or indented JSON, with testdata/<name>.golden byte for
// byte. git diff --check refuses a line ending in a space or tab and a blank
// line at the end of a file, so a golden holding either could never be
// committed.
func matchesTextGolden(t *testing.T, name string, data []byte) {
	t.Helper()
	text := string(data)
	if text == "\n" || strings.HasSuffix(text, "\n\n") {
		t.Fatalf("%s: the bytes end in a blank line, which git diff --check refuses", name)
	}
	for number, line := range strings.Split(text, "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Fatalf("%s: line %d ends in a space or tab, which git diff --check refuses", name, number+1)
		}
	}
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != text {
		t.Errorf("%s differs (-golden +got); rerun with -update if the change is intended:\n%s%s",
			path, lineDiff(string(want), text), firstDifference(string(want), text))
	}
}

// firstDifference quotes both texts around the first byte they differ at,
// which locates a change inside one long line such as an embedded document.
func firstDifference(want, got string) string {
	at := 0
	for at < len(want) && at < len(got) && want[at] == got[at] {
		at++
	}
	excerpt := func(text string) string { return text[max(0, at-40):min(len(text), at+40)] }
	return fmt.Sprintf("first difference at byte %d: golden %q, got %q", at, excerpt(want), excerpt(got))
}

// lineDiff lists the lines only the golden holds (-) and only the output holds
// (+), each numbered in its own text, along a longest common subsequence.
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

// context.yaml is YAML, which no JSON indentation can hold, so the canonical
// configuration a context is created with is compared byte for byte and read
// back through the parser every later command applies to it.
func TestContextConfigurationMatchesItsGolden(t *testing.T) {
	configuration := contexts.DefaultConfiguration("lab")
	data := configuration.Canonical()
	matchesTextGolden(t, "context-configuration", data)
	read, err := contexts.ParseConfiguration("lab", data)
	if err != nil || read != configuration {
		t.Fatalf("the configuration read back as %+v (%v)", read, err)
	}
}

// A context whose edited input no longer declares an object its operations
// realized still owns that object, so neither the deletion refusal nor the
// orphan confirmation names the selected input as the inventory: each names
// bootwright diff --context beside status, which lists what the input dropped,
// and the plan names the exclusive keys the deletion frees (B803). The
// confirmation names each installer work area it leaves, by its object and
// Machine (B829).
func TestTheOrphanedDeletionInventoryGolden(t *testing.T) {
	r := existingRepository(t)
	r.evidence["example"] = []byte(`{"version":1,"operation":"applied","ownership":"retained"}`)
	r.reservations = map[string][]string{"example": {"bmc:192.0.2.1:8000/1", "libvirt-domain:bootwright-example-rhel-01", "media:rhel-9.iso",
		"path:/srv/artifacts/private/sno", "path:/var/lib/bootwright-hosted/example/clusters/compact", "path:/var/lib/bootwright-hosted/example/clusters/sno"}}
	r.workAreas = map[string][]contexts.WorkArea{"example": {
		{Kind: "cluster", Object: "compact", Machine: "controller"},
		{Kind: "cluster", Object: "sno", Machine: "controller"},
		{Kind: "machine", Object: "rhel-01"},
	}}
	r.owned = map[string][]contexts.OwnedObject{"example": {
		{Kind: "Machine", Name: "rhel-01", Life: "abandoned"},
		{Kind: "OpenShiftCluster", Name: "compact", Life: "retained"},
	}}
	edited := desiredstate.Sources{Roots: []string{"/synthetic/input"}, Files: []desiredstate.SourceFile{
		desiredstate.NewSourceFile("/synthetic/input/environment.yaml", []byte(environmentInput)),
	}}
	_, refused := service(t, r, edited).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true})
	if _, err := service(t, r, edited).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true}); err != nil {
		t.Fatal(err)
	}
	reported := diagnostics.Of(refused)
	if len(reported) != 1 || r.deletionPlan == nil {
		t.Fatalf("refusal %#v, plan %+v", reported, r.deletionPlan)
	}
	data, err := json.MarshalIndent(map[string]any{
		"refusal": map[string]string{"message": reported[0].Message, "remediation": reported[0].Remediation},
		"confirm": r.confirmed, "freed": r.deletionPlan.Exclusive, "released": r.deletionPlan.Reservations,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	matchesTextGolden(t, "deletion-orphaned-inventory", append(data, '\n'))
}

func TestTheOrphanRefusalListsSixtyFourObjects(t *testing.T) {
	r := existingRepository(t)
	r.evidence["example"] = []byte(`{"version":1,"operation":"applied","ownership":"retained"}`)
	owned := make([]contexts.OwnedObject, 70)
	for index := range owned {
		owned[index] = contexts.OwnedObject{
			Kind: "Machine", Name: fmt.Sprintf("fixture-%02d", index+1), Life: "realized",
		}
	}
	r.owned = map[string][]contexts.OwnedObject{"example": owned}
	delete := service(t, r, sourceFixture("/synthetic/input"))
	request := contexts.DeleteRequest{Name: "example", Purge: true}
	_, err := delete.Delete(t.Context(), request)
	requireCode(t, err, "context.unsafe-delete")
	refused := diagnostics.Of(err)[0].Message
	request.AllowOrphans = true
	result, err := delete.Delete(t.Context(), request)
	if err != nil || result == nil || !slices.Equal(result.Abandoned, owned) || r.deletionPlan == nil || !slices.Equal(r.deletionPlan.Owned, owned) {
		t.Fatalf("acknowledged abandonment = %+v, plan = %+v, error = %v", result, r.deletionPlan, err)
	}
	preview := contexts.DescribeOwnedObjects("example", r.deletionPlan.Owned)
	for _, text := range []string{refused, preview, r.confirmed} {
		if !strings.Contains(text, "Machine/fixture-64 (realized)") || strings.Contains(text, "Machine/fixture-65") ||
			!strings.Contains(text, "and 6 more, which bootwright status --context example lists") {
			t.Fatalf("the bounded listing reads %q", text)
		}
	}
	data, err := json.MarshalIndent(map[string]string{"refused": refused, "preview": preview, "confirmation": r.confirmed}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	matchesTextGolden(t, "deletion-orphaned-inventory-64", append(data, '\n'))
}

func TestTheAbandonedListConfirmedIsTheListDeleted(t *testing.T) {
	r := existingRepository(t)
	r.evidence["example"] = []byte(`{"version":1,"operation":"applied","ownership":"retained"}`)
	r.owned = map[string][]contexts.OwnedObject{"example": {{Kind: "Machine", Name: "fixture", Life: "unproved"}}}
	r.confirming = func() {
		r.owned["example"][0].Life = "retained"
	}
	result, err := service(t, r, sourceFixture("/synthetic/input")).Delete(t.Context(), contexts.DeleteRequest{
		Name: "example", Purge: true, AllowOrphans: true,
	})
	if err == nil || result != nil || slices.Contains(r.calls, "delete") ||
		!strings.Contains(diagnostics.Of(err)[0].Message, "was being confirmed") {
		t.Fatalf("changed inventory deletion = %+v, error = %v, calls = %v", result, diagnostics.Of(err), r.calls)
	}
}
