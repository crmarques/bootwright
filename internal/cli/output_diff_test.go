package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	stateencoding "github.com/crmarques/bootwright/internal/desiredstate/encoding"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func writeDiff(ctx context.Context, out io.Writer, result *lifecycle.DiffResult, jsonMode bool, yamlEncode, jsonEncode catalogEncoder) error {
	lifecycle.Judge(result)
	_, err := writeDiffStatus(ctx, out, result, diffOptions{json: jsonMode, yamlEncode: yamlEncode, jsonEncode: jsonEncode})
	return err
}

func writeDiffText(t *testing.T, result *lifecycle.DiffResult) string {
	t.Helper()
	var out bytes.Buffer
	if err := writeDiff(context.Background(), &out, result, false, stateencoding.YAML, stateencoding.JSON); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestDiffEscapesHostileNamesAndReasons(t *testing.T) {
	hostile := "evil\x1b[31m\nname\\"
	result := diffRecorded()
	result.Context.Name, result.Context.Revision = hostile, hostile
	result.Operation.ID, result.Operation.Apply, result.Operation.Revision = hostile, hostile, hostile
	result.Plan.Rebuilt = []string{hostile}
	result.Plan.Reason = hostile
	result.Objects[1].Name = hostile
	tabbed := api.NewObject(api.CephPool, "rbd-data", api.Value{}, api.MapValue(
		api.FieldValue{Name: "clusterRef", Value: api.StringValue("ceph\tlab")},
	))
	result.Objects[1].Desired = &tabbed
	result.Objects[1].Blocks = []string{hostile}
	result.Objects[1].Real.Reason, result.Objects[1].Real.Remedy = hostile, hostile
	result.Objects[1].Real.Notes = []string{hostile}
	result.Objects[1].Real.NotCompared = []lifecycle.NotComparedField{{Path: hostile, Class: lifecycle.CoverageUnobserved, Reason: hostile}}
	text := writeDiffText(t, result)
	if strings.ContainsAny(text, "\x1b\r\t") {
		t.Fatalf("text output holds a raw control character: %q", text)
	}
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		switch {
		case line == "", strings.HasPrefix(line, "Context:  "), strings.HasPrefix(line, "Against:  "), strings.HasPrefix(line, "Input:    "),
			strings.HasPrefix(line, "Plan:     "), strings.HasPrefix(line, "Build:    "), strings.HasPrefix(line, "diff "), strings.HasPrefix(line, "# "),
			strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "@@ "), strings.HasPrefix(line, " "),
			strings.HasPrefix(line, "-"), strings.HasPrefix(line, "+"), strings.Contains(line, " objects differ: "), strings.Contains(line, " object differs: "):
		default:
			t.Fatalf("a hostile value began the line %q", line)
		}
	}
	if !strings.Contains(text, `evil\u001b[31m\nname\\`) {
		t.Fatalf("the hostile name is not shown escaped: %q", text)
	}
	var out bytes.Buffer
	if err := writeDiff(context.Background(), &out, result, true, stateencoding.YAML, stateencoding.JSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b") || bytes.Count(out.Bytes(), []byte("\n")) != 1 {
		t.Fatalf("the JSON output holds a raw control character or several lines: %q", out.String())
	}
	var envelope struct {
		Result struct {
			Files []struct {
				Desired string   `json:"desired"`
				Patch   []string `json:"patch"`
			} `json:"files"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	var textPatch []string
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for index, line := range lines {
		if line == "--- desired/storage/pools.yaml" {
			for _, patchLine := range lines[index:] {
				if patchLine == "" {
					break
				}
				textPatch = append(textPatch, patchLine)
			}
		}
	}
	if len(textPatch) < 3 || !strings.Contains(strings.Join(textPatch, "\n"), `\\t`) {
		t.Fatalf("the text patch %q lacks an escaped backslash line", textPatch)
	}
	for _, file := range envelope.Result.Files {
		if file.Desired == "storage/pools.yaml" {
			if !slices.Equal(file.Patch, textPatch) {
				t.Fatalf("JSON patch = %q, want the text patch lines %q", file.Patch, textPatch)
			}
			return
		}
	}
	t.Fatalf("no JSON file lists storage/pools.yaml: %+v", envelope.Result.Files)
}

func TestDiffTreatsObjectsWithEqualEncodingsAsUnchangedWhateverTheirValueOrder(t *testing.T) {
	first := api.NewObject(api.CephClient, "c", api.Value{}, api.MapValue(
		api.FieldValue{Name: "access", Value: api.StringValue("readWrite")},
		api.FieldValue{Name: "clusterRef", Value: api.StringValue("ceph-lab")},
		api.FieldValue{Name: "poolRef", Value: api.StringValue("rbd-data")},
	))
	second := diffClient("c")
	result := diffNone()
	result.Objects = []lifecycle.ObjectDiff{{
		Kind: api.CephClient, Name: "c", Desired: &first,
		Real: lifecycle.RealSide{Source: "applied", State: "present", Object: second},
	}}
	if text := writeDiffText(t, result); !strings.Contains(text, "No differences: 1 object compared.\n") {
		t.Fatalf("equal encodings were reported as different: %q", text)
	}
}

func TestDiffGroupsNotComparedFieldsByClassAndReason(t *testing.T) {
	fields := []lifecycle.NotComparedField{
		{Path: "spec.description", Class: lifecycle.CoverageInert, Reason: "the API declares this field inert"},
		{Path: "spec.mtu", Class: lifecycle.CoverageUnobserved, Reason: "projector not built"},
		{Path: "spec.hardware.bmc.address", Class: lifecycle.CoverageUnobserved, Reason: "read uses the configured address"},
	}
	want := []string{
		"# Network/example: not compared by design: spec.description",
		"# Network/example: not observed: projector not built: spec.mtu",
		"# Network/example: not observed: read uses the configured address: spec.hardware.bmc.address",
	}
	if got := diffUncomparedLines("# Network/example: ", fields); !slices.Equal(got, want) {
		t.Fatalf("lines = %v, want %v", got, want)
	}
}

func TestDiffNamesWhatAnObservedComparisonReadAndDidNotCompare(t *testing.T) {
	result := diffRecorded()
	result.Observed = true
	result.Blocks = lifecycle.DiffBlocks{Observed: 2, Unknown: 1, Unprojected: 3}
	result.Plan.Rebuilt = []string{"ceph-pool-rbd-data"}
	partial := result.Objects[3]
	partial.Real = lifecycle.RealSide{
		Source: "observed", State: "partial", Object: partial.Desired,
		NotCompared: unobservedDiffFields("spec.clusterRef", "spec.role"), Notes: []string{"ceph-pool-rbd-data: pool listed without its size"},
	}
	result.Objects = []lifecycle.ObjectDiff{result.Objects[1], partial}
	text := writeDiffText(t, result)
	for _, want := range []string{
		"Against:  what apply op-3f9a0c12 (done) realized, read live: 2 blocks observed, 1 unknown, 3 not projected\n",
		"Build:    this executable plans 1 block of op-3f9a0c12 differently from the build that froze it; --observe does not read it\n",
		"diff desired/storage/clients.yaml real/storage/clients.yaml\n# CephClient/rbd-reader: plan: same (ceph-client-rbd-reader); realized: done\n# CephClient/rbd-reader: not observed: projector not built: spec.clusterRef, spec.role\n# CephClient/rbd-reader: ceph-pool-rbd-data: pool listed without its size\n",
		"1 object differs: 1 changed, 0 added, 0 removed, 0 unmanaged, 0 unknown; 1 unchanged; 1 compared as applied; 1 object partially realized.\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
}

func TestAnObservingDiffThatReadNothingSaysSo(t *testing.T) {
	result := diffRecorded()
	result.Observed = true
	text := writeDiffText(t, result)
	if want := "Against:  what apply op-3f9a0c12 (done) realized: nothing to observe, so no host was contacted\n"; !strings.Contains(text, want) || strings.Contains(text, "read live") {
		t.Fatalf("output lacks %q:\n%s", want, text)
	}
}

func TestDiffReportsPartialRealizationWithoutComparedFieldDifferences(t *testing.T) {
	for _, state := range []string{"partial", "present"} {
		t.Run(state, func(t *testing.T) {
			result := diffPartial()
			result.Objects[0].Real.State = state
			want := "No differences in compared fields: 1 object compared, 0 as applied; 1 object partially realized.\n"
			if state == "present" {
				want = "No differences: 1 object compared, 0 as applied.\n"
			}
			if text := writeDiffText(t, result); !strings.HasSuffix(text, want) {
				t.Fatalf("comparison lacks footer %q:\n%s", want, text)
			}
			var out bytes.Buffer
			status, err := writeDiffStatus(context.Background(), &out, result, diffOptions{json: true, exitCode: true, yamlEncode: stateencoding.YAML, jsonEncode: stateencoding.JSON})
			drift := 0
			if state == "partial" {
				drift = 3
			}
			if err != nil || status != drift {
				t.Fatalf("JSON status = %d (%v), want %d", status, err, drift)
			}
			var envelope struct {
				Result diffResult
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			comparison, wantFiles := envelope.Result, 0
			if state == "partial" {
				wantFiles = 1
			}
			if comparison.Summary != (diffSummary{None: 1}) || len(comparison.Objects) != 1 {
				t.Fatalf("JSON comparison changed: %+v", comparison)
			}
			object := comparison.Objects[0]
			if object.Difference != string(lifecycle.DifferenceNone) || object.Real.State != state || len(comparison.Files) != wantFiles || string(object.Real.Document) != "null" || string(object.Desired.Document) != "null" {
				t.Fatalf("JSON object changed: %+v", object)
			}
		})
	}
}

func TestDiffSummaryNamesPartialRealizations(t *testing.T) {
	for _, test := range []struct {
		name   string
		result func() *lifecycle.DiffResult
		want   string
	}{
		{"several partial objects", func() *lifecycle.DiffResult {
			result := diffPartial()
			other := result.Objects[0]
			other.Name = "rhel-02"
			other.Real.Object, other.Desired = diffMachine(other.Name), diffMachine(other.Name)
			result.Objects = append(result.Objects, other)
			return result
		}, "No differences in compared fields: 2 objects compared, 0 as applied; 2 objects partially realized.\n"},
		{"partial object compared as applied", func() *lifecycle.DiffResult {
			result := diffPartial()
			result.Objects[0].Real.Source = "applied"
			return result
		}, "No differences in compared fields: 1 object compared, 1 as applied; 1 object partially realized.\n"},
		{"partial beside field differences", diffObserved, "2 objects differ: 1 changed, 0 added, 0 removed, 0 unmanaged, 1 unknown; 2 unchanged; 1 compared as applied; 1 object partially realized.\n"},
		{"partial without a document normalizes to unknown", func() *lifecycle.DiffResult {
			result := diffPartial()
			result.Objects[0].Real.Object = nil
			return result
		}, "1 object differs: 0 changed, 0 added, 0 removed, 0 unmanaged, 1 unknown; 0 unchanged; 0 compared as applied\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if text := writeDiffText(t, test.result()); !strings.HasSuffix(text, test.want) {
				t.Fatalf("comparison lacks footer %q:\n%s", test.want, text)
			}
		})
	}
}

func TestDiffReportsAnEncoderFailureAsAnEncodingFailure(t *testing.T) {
	failing := func(context.Context, api.Catalog) ([]byte, error) { return nil, errors.New("encoder broke") }
	var out bytes.Buffer
	err := writeDiff(context.Background(), &out, diffRecorded(), false, failing, stateencoding.JSON)
	var failure *resultFailure
	if !errors.As(err, &failure) || failure.code != "runtime.encode" || out.Len() != 0 {
		t.Fatalf("err = %v with %q written, want runtime.encode and no output", err, out.String())
	}
	err = writeDiff(context.Background(), &out, diffRecorded(), false, nil, nil)
	if !errors.As(err, &failure) || failure.code != "runtime.encode" || out.Len() != 0 {
		t.Fatalf("an unconfigured encoder: err = %v with %q written", err, out.String())
	}
}

func TestDiffSaysNothingIsRealizedWhenTheContextHoldsNoOperation(t *testing.T) {
	result := &lifecycle.DiffResult{
		Context: lifecycle.ContextIdentity{Name: "lab", Revision: "rev-1"},
		Input:   "none", Plan: lifecycle.DiffPlan{State: "none", Rebuilt: []string{}},
	}
	text := writeDiffText(t, result)
	for _, want := range []string{
		"Against:  nothing; this context holds no operation, so nothing is realized\n",
		"Input:    not applied yet; bootwright status --context lab names the next step\n",
		"Plan:     no apply froze a plan to compare with\n",
		"No differences: 0 objects compared.\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
}

func TestDiffSummaryNamesOneObjectInTheSingular(t *testing.T) {
	for _, test := range []struct {
		name    string
		summary lifecycle.DiffSummary
		objects int
		want    string
	}{
		{"none, one", lifecycle.DiffSummary{None: 1}, 1, "No differences: 1 object compared."},
		{"none, several", lifecycle.DiffSummary{None: 2}, 2, "No differences: 2 objects compared."},
		{"none, zero", lifecycle.DiffSummary{}, 0, "No differences: 0 objects compared."},
		{"one differs", lifecycle.DiffSummary{Changed: 1}, 1, "1 object differs: 1 changed, 0 added, 0 removed, 0 unmanaged, 0 unknown; 0 unchanged"},
		{"one differs of several", lifecycle.DiffSummary{Unknown: 1, None: 2}, 3, "1 object differs: 0 changed, 0 added, 0 removed, 0 unmanaged, 1 unknown; 2 unchanged"},
		{"an unmanaged object differs", lifecycle.DiffSummary{Unmanaged: 1}, 1, "1 object differs: 0 changed, 0 added, 0 removed, 1 unmanaged, 0 unknown; 0 unchanged"},
		{"several differ", lifecycle.DiffSummary{Changed: 1, Added: 1}, 2, "2 objects differ: 1 changed, 1 added, 0 removed, 0 unmanaged, 0 unknown; 0 unchanged"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := diffSummaryLine(&lifecycle.DiffResult{Summary: test.summary}, test.objects, 0); got != test.want {
				t.Fatalf("summary line = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDiffShowsAPresentSideWithoutADocumentAsUnknown(t *testing.T) {
	result := diffNone()
	result.Objects = []lifecycle.ObjectDiff{{
		Kind: api.CephClient, Name: "c", Desired: diffClient("c"),
		Real: lifecycle.RealSide{Source: "applied", State: "present"},
	}}
	text := writeDiffText(t, result)
	if !strings.Contains(text, "1 object differs: 0 changed, 0 added, 0 removed, 0 unmanaged, 1 unknown; 0 unchanged\n") {
		t.Fatalf("a present side with no document did not read unknown:\n%s", text)
	}
	if !strings.Contains(text, "# CephClient/c: the real side holds no document to show\n") || strings.Contains(text, "/dev/null") {
		t.Fatalf("a present side with no document was shown as a hunk or without a reason:\n%s", text)
	}
}

func TestDiffInputNeverNamesAnApplyAsTheNextStep(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*lifecycle.DiffResult)
		want   string
	}{
		{"not applied", func(r *lifecycle.DiffResult) { r.Input, r.Operation = "none", lifecycle.DiffOperation{} }, "Input:    not applied yet; bootwright status --context lab names the next step\n"},
		{"unchanged done", func(r *lifecycle.DiffResult) {}, "Input:    unchanged since op-3f9a0c12; bootwright status --context lab names the next step\n"},
		{"unchanged running", func(r *lifecycle.DiffResult) { r.Operation.State = "running" }, "Input:    unchanged since op-3f9a0c12; bootwright status --context lab names the next step\n"},
		{"destroy in progress", func(r *lifecycle.DiffResult) { r.Operation.Verb, r.Operation.State = "destroy", "running" }, "Input:    unchanged since op-3f9a0c12, which the removal in progress takes back; bootwright status --context lab names the next step\n"},
		{"staged destroy done", func(r *lifecycle.DiffResult) { r.Operation.Verb, r.Operation.ID = "destroy", "op-5d2e9b71" }, "Input:    unchanged since op-3f9a0c12, trimmed by staged destroy op-5d2e9b71; bootwright status --context lab names the next step\n"},
		{"changed", func(r *lifecycle.DiffResult) { r.Input = "changed" }, "Input:    changed since op-3f9a0c12; bootwright apply refuses it until bootwright destroy --context lab takes back what that apply owns\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := diffNone()
			test.mutate(result)
			if text := writeDiffText(t, result); !strings.Contains(text, test.want) {
				t.Fatalf("Input line differs: want %q in %q", test.want, text)
			}
		})
	}
}

func TestDiffExitCodeTellsDriftFromAnUnreadObject(t *testing.T) {
	for _, test := range []struct {
		name   string
		result func() *lifecycle.DiffResult
		args   []string
		want   int
	}{
		{"differences without the flag", diffRecorded, []string{"diff"}, 0},
		{"differences with the flag", diffRecorded, []string{"diff", "--exit-code"}, 3},
		{"an unknown object with the flag", diffUnknown, []string{"diff", "--exit-code"}, 5},
		{"a difference beside an unknown object", diffMixed, []string{"diff", "--exit-code"}, 3},
		{"an unknown object without the flag", diffUnknown, []string{"diff"}, 0},
		{"no difference with the flag", diffNone, []string{"diff", "--exit-code"}, 0},
		{"partial with equal compared fields", diffPartial, []string{"diff", "--observe", "--exit-code"}, 3},
		{"an unknown object in JSON with the flag", diffUnknown, []string{"diff", "--exit-code", "--output", "json"}, 5},
		{"differences in JSON with the flag", diffRecorded, []string{"diff", "--exit-code", "--output", "json"}, 3},
		{"differences in JSON without the flag", diffRecorded, []string{"diff", "--output", "json"}, 0},
		{"no difference in JSON with the flag", diffNone, []string{"diff", "--exit-code", "--output", "json"}, 0},
		{"partial with equal compared fields in JSON", diffPartial, []string{"diff", "--observe", "--exit-code", "--output", "json"}, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := &dispatchRecord{}
			record.result.lifecycleDiff = test.result()
			var out, errOut bytes.Buffer
			code := New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record), EncodeEffectiveYAML: stateencoding.YAML, EncodeEffectiveJSON: stateencoding.JSON}).Run(context.Background(), test.args)
			if code != test.want || errOut.Len() != 0 || out.Len() == 0 {
				t.Fatalf("exit = %d, want %d; stdout %d bytes, stderr %q", code, test.want, out.Len(), errOut.String())
			}
			if !slices.Contains(test.args, "json") {
				return
			}
			var envelope struct {
				OK          bool
				ExitCode    int
				Result      map[string]any
				Diagnostics []diagnostic
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.ExitCode != test.want || envelope.OK != (test.want == 0) || envelope.Result == nil || len(envelope.Diagnostics) != 0 {
				t.Fatalf("envelope ok=%v exitCode=%d result=%v diagnostics=%v", envelope.OK, envelope.ExitCode, envelope.Result != nil, envelope.Diagnostics)
			}
		})
	}
}

func TestDiffExitCodeLeavesTheComparisonUnchanged(t *testing.T) {
	run := func(args ...string) string {
		record := &dispatchRecord{}
		record.result.lifecycleDiff = diffMixed()
		var out, errOut bytes.Buffer
		New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record), EncodeEffectiveYAML: stateencoding.YAML, EncodeEffectiveJSON: stateencoding.JSON}).Run(context.Background(), args)
		return out.String()
	}
	if with, without := run("diff", "--exit-code"), run("diff"); with != without {
		t.Fatalf("--exit-code changed the text comparison:\n%s\nversus\n%s", with, without)
	}
}

// E12-06: an observed diff over a removal names the apply's own state, not
// the removal's.
func TestTheDiffHeaderNamesTheApplysOwnState(t *testing.T) {
	result := diffObserved()
	result.Operation.ID, result.Operation.Verb, result.Operation.State = "op-5d2e9b71", "destroy", "failed"
	text := writeDiffText(t, result)
	if !strings.Contains(text, "Against:  what apply op-3f9a0c12 (done) realized, read live: ") {
		t.Fatalf("the header names another state:\n%s", text)
	}
	result.Blocks = lifecycle.DiffBlocks{}
	if text := writeDiffText(t, result); !strings.Contains(text, "Against:  what apply op-3f9a0c12 (done) realized: nothing to observe") {
		t.Fatalf("the header names another state:\n%s", text)
	}
}
