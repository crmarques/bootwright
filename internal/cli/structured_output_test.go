package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	containeraccess "github.com/crmarques/bootwright/internal/containercluster/access"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/media"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/encryption"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
	"go.yaml.in/yaml/v3"
)

func structuredDocument(t *testing.T, output string) map[string]any {
	t.Helper()
	decoder := yaml.NewDecoder(strings.NewReader(output))
	var document map[string]any
	if err := decoder.Decode(&document); err != nil {
		t.Fatalf("invalid document: %v\n%s", err, output)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("extra document: %v %v", extra, err)
	}
	if document["schemaVersion"] != "v1alpha1" || strings.Contains(output, "\x1b") {
		t.Fatalf("invalid envelope: %s", output)
	}
	return document
}

func structuredWireDocument(t *testing.T, output, format string) map[string]any {
	t.Helper()
	if format != "json" {
		return structuredDocument(t, output)
	}
	var document map[string]any
	if err := json.Unmarshal([]byte(output), &document); err != nil {
		t.Fatalf("invalid JSON document: %v\n%s", err, output)
	}
	if document["schemaVersion"] != "v1alpha1" || strings.Contains(output, "\x1b") {
		t.Fatalf("invalid envelope: %s", output)
	}
	return document
}

func structuredExitCode(document map[string]any) int {
	switch code := document["exitCode"].(type) {
	case int:
		return code
	case float64:
		if integer := int(code); code == float64(integer) {
			return integer
		}
	}
	return -1
}

func TestEveryCommandHasUniversalStructuredHelp(t *testing.T) {
	for _, spec := range commandCatalog() {
		for _, format := range []string{"json", "yaml"} {
			t.Run(spec.path+"/"+format, func(t *testing.T) {
				args := append(strings.Fields(spec.path), "-o", format)
				args = append(args, "--help")
				code, out, errOut, record := runRecorded(args)
				if code != 0 || errOut != "" || record.calls != 0 {
					t.Fatalf("code %d stderr %q calls %d", code, errOut, record.calls)
				}
				document := structuredWireDocument(t, out, format)
				result := document["result"].(map[string]any)
				target := spec.path
				if target == "help" {
					target = ""
				}
				if document["ok"] != true || result["command"] != target {
					t.Fatalf("help result: %s", out)
				}
			})
		}
	}
}

func TestStructuredHelpIncludesFlagConstraintsAndExamples(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			code, out, errOut, record := runRecorded([]string{"install", "--help", "-o", format})
			if code != 0 || errOut != "" || record.calls != 0 {
				t.Fatalf("code %d stderr %q calls %d", code, errOut, record.calls)
			}
			result := structuredWireDocument(t, out, format)["result"].(map[string]any)
			want := []any{
				map[string]any{"flag": "dry-run", "relation": "conflicts", "other": "verify"},
				map[string]any{"flag": "context", "relation": "requires", "other": "verify"},
			}
			if !reflect.DeepEqual(result["constraints"], want) || !reflect.DeepEqual(result["examples"], []any{"bootwright install --verify --context lab"}) {
				t.Fatalf("help constraints or examples are missing: %s", out)
			}
		})
	}
}

func TestStructuredPresentationAndUsageAreSingleDocuments(t *testing.T) {
	for _, invocation := range []struct {
		args   []string
		code   int
		format string
	}{
		{[]string{"version", "-oyaml"}, 0, "yaml"},
		{[]string{"help", "context", "init", "-o=json"}, 0, "json"},
		{[]string{"completion", "bash", "--output", "yaml"}, 0, "yaml"},
		{[]string{"render", "-o", "yaml"}, 0, "yaml"},
		{[]string{"--output", "yaml", "unknown"}, 2, "yaml"},
		{[]string{"version", "--bad", "-o", "yaml"}, 2, "yaml"},
		{[]string{"context", "init", "-o", "yaml"}, 0, "yaml"},
		{[]string{"version", "--width", "23", "-o", "json"}, 2, "json"},
	} {
		code, out, errOut, record := runRecorded(invocation.args)
		if code != invocation.code || errOut != "" || record.calls != 0 {
			t.Fatalf("%v: code %d stderr %q calls %d stdout %s", invocation.args, code, errOut, record.calls, out)
		}
		document := structuredWireDocument(t, out, invocation.format)
		if structuredExitCode(document) != code || document["ok"] != (code == 0) {
			t.Fatalf("%v: %s", invocation.args, out)
		}
	}
}

func TestStructuredSessionsRefuseBeforeOpening(t *testing.T) {
	for _, command := range []string{"machine rsh", "machine exec", "cluster rsh", "cluster exec"} {
		for _, format := range []string{"json", "yaml"} {
			args := append(strings.Fields(command), "--output", format)
			args = append(args, "--name", "demo")
			if strings.HasSuffix(command, "exec") {
				args = append(args, "--", "uptime")
			}
			code, out, errOut, record := runRecorded(args)
			if code != 2 || errOut != "" || record.calls != 0 {
				t.Fatalf("%v: %d %q %q calls %d", args, code, out, errOut, record.calls)
			}
			structuredWireDocument(t, out, format)
			if ClassifyInvocation(args).RequiresRoot {
				t.Fatalf("refused session acquired privilege: %v", args)
			}
		}
	}
	// Payload text must not select Bootwright's format for incomplete help.
	code, out, errOut, _ := runRecorded([]string{"machine", "exec", "uptime", "--output", "yaml"})
	if code != 0 || !strings.HasPrefix(out, "  bootwright / machine exec\n") || errOut != "" {
		t.Fatalf("payload selected output: %q %q", out, errOut)
	}
}

func TestYAMLUsesJSONNamesAndPreservesIntegerPrecision(t *testing.T) {
	var out bytes.Buffer
	writer := WithPresentation(&out, PresentationOptions{Format: "yaml"})
	const size = int64(9007199254740993)
	if err := writeStructuredResult(writer, "catalog media add", mediaMutationPresentation{Name: "demo.iso", Outcome: "stored", Size: size}, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	document := structuredDocument(t, out.String())
	result := document["result"].(map[string]any)
	if result["size"] != int(size) || result["name"] != "demo.iso" || result["sha256"] != nil {
		t.Fatal(result)
	}
	if document["logs"] == nil || document["diagnostics"] == nil {
		t.Fatal(document)
	}
	out.Reset()
	if err := writeDiagnostics(writer, io.Discard, "validate", []diagnostic{{Severity: "error", Code: "api.required", Message: "missing input"}}, 1, true, nil); err != nil {
		t.Fatal(err)
	}
	document = structuredDocument(t, out.String())
	if document["result"] != nil {
		t.Fatal(document)
	}
}

func TestStructuredContextAndPlanUseReturnedFacts(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		for _, test := range []struct {
			args   []string
			result commandResult
			field  string
		}{
			{[]string{"context", "list"}, commandResult{list: &contexts.ListResult{Contexts: []contexts.Summary{{Name: "demo", Mode: contexts.Ready, Current: true, Configured: true}}}}, "contexts"},
			{[]string{"context", "current"}, commandResult{current: &contexts.CurrentResult{Context: contexts.Summary{Name: "demo", Mode: contexts.Ready}}}, "context"},
			{[]string{"context", "use", "--name", "demo"}, commandResult{use: &contexts.UseResult{Context: contexts.Summary{Name: "demo", Mode: contexts.Ready}}}, "context"},
			{[]string{"context", "init", "--name", "demo"}, commandResult{admission: &contexts.AdmissionResult{Context: contexts.Summary{Name: "demo", Mode: contexts.Ready}}}, "filesCopied"},
			{[]string{"context", "update", "--name", "demo", "--input-dir", "input", "--yes"}, commandResult{admission: &contexts.AdmissionResult{Context: contexts.Summary{Name: "demo", Mode: contexts.Ready}, FilesCopied: 3, InputChanged: true}}, "filesCopied"},
			{[]string{"context", "delete", "--name", "demo", "--purge", "--yes"}, commandResult{deletion: &contexts.DeleteResult{Name: "demo", Outcome: "deleted", OrphansAbandoned: true}}, "orphansAbandoned"},
			{[]string{"apply", "--dry-run"}, commandResult{lifecyclePlan: &lifecycle.PlanResult{Context: lifecycle.ContextIdentity{Name: "demo"}, Verb: "apply", Steps: []lifecycle.PlanStep{{ID: "prepare", Description: "Prepare demo", Stage: "machines", After: []int{1}, Wave: 2}}, Startable: 1, Deferred: 2, Waves: 2, Bound: 8, Receipt: lifecycle.Receipt{Operation: "none", Verb: "apply", State: "preview", Next: "apply"}}}, "steps"},
		} {
			args := outputAfterPath(t, test.args, format)
			record := &dispatchRecord{result: test.result}
			code, out, errOut := runSecretResult(args, record)
			if code != 0 || errOut != "" || record.calls != 1 {
				t.Fatalf("%v: %d %s %q", args, code, out, errOut)
			}
			document := structuredWireDocument(t, out, format)
			result := document["result"].(map[string]any)
			if _, present := result[test.field]; !present {
				t.Fatalf("missing result fact %s: %s", test.field, out)
			}
		}
	}
}

func TestStructuredExportsPreserveBytesAndWarnings(t *testing.T) {
	for _, format := range []string{"text", "json", "yaml"} {
		value := []byte{0, 255, '\n', '\\', 128}
		material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: value})
		record := &dispatchRecord{result: commandResult{secretReveal: &custody.RevealResult{Material: material, Part: secrets.ValuePart}}}
		code, out, errOut := runSecretResult([]string{"secret", "show", "--name", "demo", "--part", "value", "--output", format}, record)
		if code != 0 || errOut != "" {
			t.Fatalf("%s: %d %q %q", format, code, out, errOut)
		}
		if format == "text" {
			if !bytes.Equal([]byte(out), value) {
				t.Fatalf("raw bytes changed: %q", out)
			}
		} else {
			document := structuredWireDocument(t, out, format)
			export := document["result"].(map[string]any)["export"].(map[string]any)
			decoded, err := base64.StdEncoding.DecodeString(export["content"].(string))
			if err != nil || export["encoding"] != "base64" || !bytes.Equal(decoded, value) {
				t.Fatalf("export changed: %s", out)
			}
		}
	}
	for _, format := range []string{"json", "yaml"} {
		value := []byte("apiVersion: v1\n")
		record := &dispatchRecord{result: commandResult{kubeconfig: &containeraccess.KubeconfigResult{Cluster: "demo", Unproved: true, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: value})}}}
		code, out, errOut := runSecretResult([]string{"cluster", "kubeconfig", "--name", "demo", "--output", format}, record)
		if code != 0 || errOut != "" {
			t.Fatalf("%s: %d %q %q", format, code, out, errOut)
		}
		document := structuredWireDocument(t, out, format)
		if len(document["diagnostics"].([]any)) != 1 {
			t.Fatalf("warning missing: %s", out)
		}
		export := document["result"].(map[string]any)["export"].(map[string]any)
		if export["content"] != string(value) || export["encoding"] != "utf-8" {
			t.Fatalf("text bytes changed: %s", out)
		}
	}
}

func TestStructuredLifecycleFailuresAndInterruptionsKeepEvidence(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		for _, interrupted := range []bool{false, true} {
			for _, verb := range []string{"apply", "destroy"} {
				operation := &lifecycle.OperationResult{Context: lifecycle.ContextIdentity{Name: "demo"}, Verb: verb, Blocks: []lifecycle.BlockResult{{ID: "prepare", State: "unknown", Attempts: 1}}, Logs: []string{"operations/op-demo/logs/runtime.log"}, LogLocation: "/private/operator/logs", NextCommand: "bootwright " + verb + " --context demo", Receipt: lifecycle.Receipt{Operation: "op-demo", Verb: verb, State: "running", Next: "continue-" + verb}}
				record := &dispatchRecord{result: commandResult{lifecycleOperation: operation}, err: diagnostics.NewFailure("lifecycle.state", "operation did not settle", "")}
				var cancel context.CancelCauseFunc
				if interrupted {
					record.afterCall = func() { cancel(ErrInterrupted) }
				}
				var out, errOut bytes.Buffer
				runner := New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record), BeginOperation: func(ctx context.Context) (context.Context, func()) {
					ctx, cancel = context.WithCancelCause(ctx)
					return ctx, func() { cancel(nil) }
				}})
				code := runner.Run(context.Background(), []string{verb, "--yes", "--output", format})
				want := 1
				if interrupted {
					want = 130
				}
				if code != want || errOut.Len() != 0 || strings.Contains(out.String(), operation.LogLocation) {
					t.Fatalf("%s: %d %s %q", format, code, out.String(), errOut.String())
				}
				document := structuredWireDocument(t, out.String(), format)
				if structuredExitCode(document) != want || document["result"] == nil || len(document["logs"].([]any)) != 1 {
					t.Fatal(document)
				}
			}
		}
	}
}

func TestResolvePresentationPreservesInjectedCapabilities(t *testing.T) {
	columns := func() int { return 120 }
	options := ResolvePresentation([]string{"version", "--color", "always", "--width", "48", "--detail", "full", "--ascii", "-o", "yaml"}, PresentationOptions{Columns: columns, NoColor: true, Dumb: true})
	if options.Format != "yaml" || options.Color != "always" || options.Detail != "full" || options.Width != 48 || !options.ASCII || !options.NoColor || !options.Dumb || options.Columns() != 120 || options.Command != "version" {
		t.Fatalf("options %+v", options)
	}
	classification := ClassifyInvocation([]string{"context", "list", "-o", "yaml"})
	if !classification.RequiresRoot || !classification.JSON || classification.Format != "yaml" {
		t.Fatal(classification)
	}
	var out, errOut bytes.Buffer
	if code := classification.Diagnostic(&out, &errOut, diagnostic{Severity: "error", Code: "runtime.privilege", Message: "refused"}, 1); code != 1 || errOut.Len() != 0 {
		t.Fatalf("boundary %d %q", code, errOut.String())
	}
	structuredDocument(t, out.String())
}

func TestJSONEffectiveResultPreservesNextLineCharacter(t *testing.T) {
	const value = "before\u0085after"
	raw, err := json.Marshal([]map[string]string{{"annotation": value}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := WithPresentation(&out, PresentationOptions{Format: "json"})
	if err := writeStructuredResult(writer, "render effective", effectiveResult{EffectiveState: json.RawMessage(raw)}, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	var document struct {
		Result struct {
			EffectiveState []map[string]string
		}
	}
	if err := json.Unmarshal(out.Bytes(), &document); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	got := document.Result.EffectiveState
	if len(got) != 1 || got[0]["annotation"] != value {
		t.Fatalf("JSON changed the next-line character: %q", got)
	}
}

func TestYAMLAcceptsRawEffectiveJSONWithoutRetypingStrings(t *testing.T) {
	var out bytes.Buffer
	writer := WithPresentation(&out, PresentationOptions{Format: "yaml"})
	if err := writeStructuredResult(writer, "render effective", effectiveResult{EffectiveState: json.RawMessage(`[{"string":"1e3","number":9007199254740993,"empty":[]}]`)}, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	document := structuredDocument(t, out.String())
	object := document["result"].(map[string]any)["effectiveState"].([]any)[0].(map[string]any)
	if object["string"] != "1e3" || object["number"] != int(9007199254740993) || object["empty"] == nil {
		t.Fatal(object)
	}
}

func TestYAMLKeepsRawDocumentStringsAndKeysExact(t *testing.T) {
	labels := map[string]string{
		"del": "a\x7fb", "nel": "a\u0085b", "c1": "x\u0080y", "c1-end": "a\u009fb", "nonchar": "\ufffe\uffff", "ls": "a\u2028b",
		"on": "x", "1:20": "y", "yes": "z", "~": "w", "0x1f": "v", "app.example/name": "u",
	}
	raw, err := json.Marshal([]map[string]any{{"metadata": map[string]any{"labels": labels}}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := WithPresentation(&out, PresentationOptions{Format: "yaml"})
	if err := writeStructuredResult(writer, "render effective", effectiveResult{EffectiveState: json.RawMessage(raw)}, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	document := structuredDocument(t, out.String())
	object := document["result"].(map[string]any)["effectiveState"].([]any)[0].(map[string]any)
	got := object["metadata"].(map[string]any)["labels"].(map[string]any)
	want := map[string]any{}
	for key, value := range labels {
		want[key] = value
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("labels = %q, want %q\n%s", got, want, out.String())
	}
	for _, key := range []string{"on", "1:20", "yes", "~", "0x1f"} {
		if !strings.Contains(out.String(), `"`+key+`": `) {
			t.Errorf("key %q is not quoted:\n%s", key, out.String())
		}
	}
	if !strings.Contains(out.String(), "app.example/name: ") || !strings.Contains(out.String(), "effectiveState:") {
		t.Errorf("a plain key was quoted:\n%s", out.String())
	}
}

func TestStructuredControllerRetainsNextAndExecutionEvidence(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		for _, failed := range []bool{false, true} {
			report := controllerReport("unchanged", false)
			report.Route, report.Next, report.ContextName, report.Machine = "direct", "bootwright install", "demo", "controller"
			report.Progress = []prerequisites.ActionProgress{{ID: "python-runtime", Phase: "observed", Outcome: "unchanged"}}
			report.LogLocation = "/private/operator/setup-log"
			record := &dispatchRecord{result: commandResult{controller: report}}
			want := 0
			if failed {
				report.Outcome = "not-ready"
				record.err = diagnostics.NewFailure("controller.prerequisites", "missing prerequisites", "")
				want = 1
			}
			code, out, errOut := runSecretResult([]string{"install", "--output", format}, record)
			if code != want || errOut != "" || strings.Contains(out, report.LogLocation) {
				t.Fatalf("%s: %d %s %q", format, code, out, errOut)
			}
			shown := structuredWireDocument(t, out, format)["result"].(map[string]any)
			if shown["next"] != report.Next || shown["context"] != report.ContextName || len(shown["progress"].([]any)) != 1 {
				t.Fatal(shown)
			}
		}
	}
}

func TestStructuredInstallModesHaveDistinctResults(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		plan := setupDryRun(prerequisites.Platform{OS: "fedora", Release: "43", Architecture: "amd64"})
		code, out, errOut := runSecretResult([]string{"install", "--dry-run", "--output", format}, &dispatchRecord{result: commandResult{controller: plan}})
		if code != 0 || errOut != "" {
			t.Fatalf("%s dry run: %d %s %q", format, code, out, errOut)
		}
		shown := structuredWireDocument(t, out, format)["result"].(map[string]any)
		if shown["outcome"] != "planned" || shown["checks"] != nil || len(shown["actions"].([]any)) != len(plan.Actions) || len(shown["files"].([]any)) != len(plan.Files) {
			t.Fatal(shown)
		}

		check := controllerReport("ready", false)
		code, out, errOut = runSecretResult([]string{"install", "--verify", "--output", format}, &dispatchRecord{result: commandResult{controller: check}})
		if code != 0 || errOut != "" {
			t.Fatalf("%s check: %d %s %q", format, code, out, errOut)
		}
		shown = structuredWireDocument(t, out, format)["result"].(map[string]any)
		if shown["outcome"] != "ready" || shown["actions"] != nil || shown["files"] != nil || len(shown["checks"].([]any)) != len(check.Checks) {
			t.Fatal(shown)
		}
	}
}

func TestStructuredMutationsUseMetadataResults(t *testing.T) {
	selection := secretstore.Selection{Type: "local-keyring", Store: secretResultComponent("local-v1"), KeyCustody: secretResultComponent("local-keyfile-v1")}
	for _, format := range []string{"json", "yaml"} {
		for _, test := range []struct {
			args   []string
			result commandResult
			field  string
		}{
			{[]string{"secret", "set", "--name", "demo", "--value-file", "value", "--yes"}, commandResult{secretMutation: &custody.MutationResult{Context: secretResultContext(), Name: "demo", Changed: 1, Parts: []secrets.Part{secrets.ValuePart}}}, "parts"},
			{[]string{"secret", "generate"}, commandResult{secretMutation: &custody.MutationResult{Context: secretResultContext(), Changed: 1, ChangedNames: []string{"demo"}}}, "changedNames"},
			{[]string{"secret", "delete", "--name", "demo", "--yes"}, commandResult{secretMutation: &custody.MutationResult{Context: secretResultContext(), Name: "demo", Changed: 1}}, "changed"},
			{[]string{"catalog", "media", "add", "--name", "demo.iso", "--from-file", "image", "--yes"}, commandResult{mediaMutation: &media.MutationResult{Name: "demo.iso", Outcome: "stored", Size: 42}}, "size"},
			{[]string{"catalog", "media", "delete", "--name", "demo.iso", "--yes"}, commandResult{mediaMutation: &media.MutationResult{Name: "demo.iso", Outcome: "deleted"}}, "outcome"},
			{[]string{"secret", "encryption", "init"}, commandResult{encryptionMutation: &encryption.MutationResult{Context: secretResultContext(), Implementation: selection, ActiveKey: "key-1", Changed: true}}, "implementation"},
			{[]string{"secret", "encryption", "rotate", "--yes"}, commandResult{encryptionMutation: &encryption.MutationResult{Context: secretResultContext(), Implementation: selection, ActiveKey: "key-2", Changed: true, RetiredKeys: []string{"key-1"}, ReencryptedParts: 2, ReencryptedVersions: 1}}, "reencryptedParts"},
			{[]string{"apply", "--yes"}, commandResult{lifecycleOperation: &lifecycle.OperationResult{Verb: "apply", Receipt: lifecycle.Receipt{Operation: "op-demo", Verb: "apply", State: "done", Next: "none"}}}, "receipt"},
			{[]string{"destroy", "--yes"}, commandResult{lifecycleOperation: &lifecycle.OperationResult{Verb: "destroy", Receipt: lifecycle.Receipt{Operation: "op-demo", Verb: "destroy", State: "done", Next: "none"}}}, "receipt"},
		} {
			record := &dispatchRecord{result: test.result}
			args := outputAfterPath(t, test.args, format)
			code, out, errOut := runSecretResult(args, record)
			if code != 0 || errOut != "" || record.calls != 1 {
				t.Fatalf("%v: %d %s %q calls %d", args, code, out, errOut, record.calls)
			}
			shown := structuredWireDocument(t, out, format)["result"].(map[string]any)
			if _, present := shown[test.field]; !present {
				t.Fatalf("%v: missing %s: %s", args, test.field, out)
			}
		}
	}
}

func TestStructuredWriterFailuresDoNotAppendFallbacks(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		writer := &partialSecretWriter{}
		var errOut bytes.Buffer
		code := New(Config{Out: writer, ErrOut: &errOut}).Run(context.Background(), []string{"version", "--output", format})
		if code != 1 || errOut.Len() != 0 || strings.Contains(writer.String(), "runtime.internal") {
			t.Fatalf("%s: %d %q %q", format, code, writer.String(), errOut.String())
		}
	}
	for _, args := range [][]string{{"version", "--output", "invalid", "--help"}, {"help", "--output", "invalid"}} {
		code, out, errOut, record := runRecorded(args)
		if code != 0 || out == "" || errOut != "" || record.calls != 0 {
			t.Fatalf("explicit help precedence %v: %d %q %q", args, code, out, errOut)
		}
	}
}

func TestYAMLQuotesEveryStringValue(t *testing.T) {
	for _, value := range []string{"on", "yes", "no", "off", "y", "1:20", "null", "~"} {
		var out bytes.Buffer
		writer := WithPresentation(&out, PresentationOptions{Format: "yaml"})
		if err := writeDiagnostics(writer, io.Discard, value, nil, 1, true, []string{value}); err != nil {
			t.Fatal(err)
		}
		quoted := `"` + value + `"`
		if !strings.Contains(out.String(), "command: "+quoted+"\n") || !strings.Contains(out.String(), "- "+quoted+"\n") {
			t.Fatalf("%s: unquoted string: %s", value, out.String())
		}
		document := structuredDocument(t, out.String())
		if document["command"] != value || document["logs"].([]any)[0] != value {
			t.Fatalf("%s: retyped: %v", value, document)
		}
		out.Reset()
		if err := writeStructuredResult(writer, "catalog media add", mediaMutationPresentation{Name: value}, nil, nil, 0); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "name: "+quoted+"\n") || structuredDocument(t, out.String())["result"].(map[string]any)["name"] != value {
			t.Fatalf("%s: unquoted result: %s", value, out.String())
		}
	}
}

func exportedContent(t *testing.T, output, format string) []byte {
	t.Helper()
	export := structuredWireDocument(t, output, format)["result"].(map[string]any)["export"].(map[string]any)
	content, _ := export["content"].(string)
	switch export["encoding"] {
	case "utf-8":
		return []byte(content)
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			t.Fatalf("invalid base64: %s", output)
		}
		return decoded
	}
	t.Fatalf("unknown encoding: %s", output)
	return nil
}

func TestStructuredExportsCarryControlBytesExactly(t *testing.T) {
	for _, content := range []string{"\tkey\n", "a\u0085b", "a\x7fb", "a\x01b"} {
		value := []byte(content)
		for _, format := range []string{"json", "yaml"} {
			material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: bytes.Clone(value)})
			record := &dispatchRecord{result: commandResult{secretReveal: &custody.RevealResult{Material: material, Part: secrets.ValuePart}}}
			code, out, errOut := runSecretResult([]string{"secret", "show", "--name", "demo", "--part", "value", "--output", format}, record)
			if code != 0 || errOut != "" {
				t.Fatalf("%q %s: %d %q %q", content, format, code, out, errOut)
			}
			if got := exportedContent(t, out, format); !bytes.Equal(got, value) {
				t.Fatalf("%q %s: secret bytes changed to %q: %s", content, format, got, out)
			}
			kubeconfig := &containeraccess.KubeconfigResult{Cluster: "demo", Unproved: true, Material: secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: bytes.Clone(value)})}
			code, out, errOut = runSecretResult([]string{"cluster", "kubeconfig", "--name", "demo", "--output", format}, &dispatchRecord{result: commandResult{kubeconfig: kubeconfig}})
			if code != 0 || errOut != "" {
				t.Fatalf("%q %s: %d %q %q", content, format, code, out, errOut)
			}
			if got := exportedContent(t, out, format); !bytes.Equal(got, value) {
				t.Fatalf("%q %s: kubeconfig bytes changed to %q: %s", content, format, got, out)
			}
		}
	}
}

// schema writes the advisory JSON Schema document itself in text mode and
// places it in result.schema beside result.format in JSON mode, calling no
// service.
func TestSchemaWritesTheAdvisoryExport(t *testing.T) {
	code, out, errOut, record := runRecorded([]string{"catalog", "schema", "--format", "json-schema"})
	var document map[string]any
	if code != 0 || errOut != "" || record.calls != 0 || json.Unmarshal([]byte(out), &document) != nil || document["$schema"] != api.JSONSchemaDialect {
		t.Fatalf("schema: code %d stderr %q calls %d stdout %.200s", code, errOut, record.calls, out)
	}
	code, out, _, _ = runRecorded([]string{"catalog", "schema", "--format", "json-schema", "-o", "json"})
	result, _ := structuredWireDocument(t, out, "json")["result"].(map[string]any)
	schema, _ := result["schema"].(map[string]any)
	if code != 0 || result["format"] != "json-schema" || schema["$schema"] != api.JSONSchemaDialect {
		t.Fatalf("schema -o json: code %d stdout %.300s", code, out)
	}
}

// sbom writes the CycloneDX document itself in text mode and places it in
// result.bom beside result.format in JSON mode, calling no service; an
// executable that composes none refuses rather than writing an empty one.
func TestBillOfMaterialsWritesTheCycloneDXDocument(t *testing.T) {
	compose := func() (BillOfMaterials, error) {
		return BillOfMaterials{Name: "bootwright", Components: []BOMComponent{{Ref: "go:stdlib@1.26.10", Type: "library", Name: "stdlib", Version: "1.26.10"}}}, nil
	}
	run := func(config Config, args ...string) (int, string) {
		var out, errOut bytes.Buffer
		config.Out, config.ErrOut = &out, &errOut
		return New(config).Run(context.Background(), args), out.String()
	}
	code, out := run(Config{BillOfMaterials: compose}, "sbom", "--format", "cyclonedx-json")
	var document map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &document) != nil || document["bomFormat"] != "CycloneDX" {
		t.Fatalf("sbom: code %d stdout %.200s", code, out)
	}
	code, out = run(Config{BillOfMaterials: compose}, "sbom", "--format", "cyclonedx-json", "-o", "json")
	result, _ := structuredWireDocument(t, out, "json")["result"].(map[string]any)
	bom, _ := result["bom"].(map[string]any)
	if code != 0 || result["format"] != "cyclonedx-json" || bom["bomFormat"] != "CycloneDX" {
		t.Fatalf("sbom -o json: code %d stdout %.300s", code, out)
	}
	if code, _ := run(Config{}, "sbom", "--format", "cyclonedx-json"); code != 1 {
		t.Fatalf("an executable with no bill of materials exited %d", code)
	}
}
