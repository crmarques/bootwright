//go:build linux && amd64

package ansiblerunner

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

func TestRetainedOutputRedactsLentMaterial(t *testing.T) {
	var output bytes.Buffer
	request := adapterRequest(t, &output)
	request.Material = map[string]secrets.Material{
		"test-login": secrets.NewMaterial(map[secrets.Part][]byte{secrets.PasswordPart: []byte("password-canary")}),
		"test-key":   secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("key-line-canary")}),
	}
	request.Materials = []lifecycle.MaterialFile{
		{Name: "login", Variable: "login", Secret: "test-login", Part: secrets.PasswordPart},
		{Name: "key", Variable: "key", Secret: "test-key", Part: secrets.PrivateKeyPart},
	}
	defer request.Material["test-login"].Clear()
	defer request.Material["test-key"].Clear()

	var recorded []operationstore.Warning
	request.Warn = func(_ context.Context, warnings []operationstore.Warning) {
		recorded = append(recorded, warnings...)
	}
	runner := outputRunner(t, "printf '%s' 'before password-'; sleep 0.01; printf '%s\\n' 'canary'; printf '%s\\n' 'key-line-canary' >&2", nil)
	if _, err := runner.Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	want := "before [redacted:test-login/password]\n[redacted:test-key/private-key]\n"
	if output.String() != want {
		t.Fatalf("output = %q, want %q", output.String(), want)
	}
	if len(recorded) != 1 || recorded[0].Code != lifecycle.OutputRedactedWarning ||
		!strings.Contains(recorded[0].Message, "Secret/test-login") || strings.Contains(recorded[0].Message, "password-canary") {
		t.Fatalf("warnings = %+v", recorded)
	}
}

func TestARedactedResolutionLogsInsteadOfWarning(t *testing.T) {
	var output bytes.Buffer
	request := adapterRequest(t, &output)
	request.Operation = lifecycle.ObserveOperation
	request.ReadOnly = true
	request.Material = map[string]secrets.Material{
		"test-value": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("value-canary")}),
	}
	defer request.Material["test-value"].Clear()
	var records []operationstore.LogRecord
	request.Log = func(_ context.Context, record operationstore.LogRecord) error {
		records = append(records, record)
		return nil
	}
	runner := outputRunner(t, "printf '%s %s' 'value-canary' 'value-canary'", nil)
	runner.playbooks[request.Implementation+"/"+request.Operation] = "apply.yml"
	if _, err := runner.Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if output.String() != "[redacted:test-value/value] [redacted:test-value/value]" {
		t.Fatalf("output = %q", output.String())
	}
	if len(records) != 1 || records[0].Event != lifecycle.OutputRedactedWarning ||
		!strings.Contains(records[0].Detail, "Secret/test-value") || strings.Contains(records[0].Detail, "value-canary") {
		t.Fatalf("log records = %+v", records)
	}
}

func TestRedactorKeepsShortPartsAndFlushesItsTail(t *testing.T) {
	var output bytes.Buffer
	lent := secrets.NewMaterial(map[secrets.Part][]byte{
		secrets.ValuePart:      []byte("short-7"),
		secrets.PasswordPart:   []byte("abcdefgh"),
		secrets.PrivateKeyPart: []byte("abcdefgh-longer"),
	})
	defer lent.Clear()
	redacted := newRedactor(&output, map[string]secrets.Material{"test": lent})
	parts := redacted.parts
	prefix := strings.Repeat("x", redactionChunk-len("short-7 abc"))
	for _, chunk := range []string{prefix + "short-7 abc", "defgh-longer abcd"} {
		if _, err := redacted.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	pending := redacted.pending[redacted.head:]
	if string(pending) != "abcd" {
		t.Fatalf("pending suffix = %q, want %q", pending, "abcd")
	}
	if err := redacted.Close(); err != nil {
		t.Fatal(err)
	}
	retained, hasPrefix := strings.CutPrefix(output.String(), prefix)
	if want := "short-7 [redacted:test/private-key] abcd"; !hasPrefix || retained != want {
		t.Fatalf("output preserved the prefix=%t, and kept %d bytes, want the prefix followed by %q",
			hasPrefix, output.Len(), want)
	}
	for _, part := range parts {
		if bytes.Count(part.value, []byte{0}) != len(part.value) {
			t.Fatal("the redactor kept a lent part")
		}
	}
	if bytes.Count(pending, []byte{0}) != len(pending) {
		t.Fatal("the redactor kept pending adapter output")
	}
}

func TestRedactorPublishesCleanOutputAndCoversOverlappingMatches(t *testing.T) {
	for split := 0; split <= len("abcdefghijkl"); split++ {
		var output bytes.Buffer
		lent := secrets.NewMaterial(map[secrets.Part][]byte{
			secrets.PasswordPart:   []byte("abcdefgh"),
			secrets.PrivateKeyPart: []byte("efghijkl"),
		})
		redacted := newRedactor(&output, map[string]secrets.Material{"test": lent})
		const clean = "the task reported progress\n"
		if _, err := redacted.Write([]byte(clean)); err != nil || output.String() != clean {
			t.Fatalf("clean output before close = %q, %v", output.String(), err)
		}
		const joined = "abcdefghijkl"
		for _, chunk := range []string{joined[:split], joined[split:], " after"} {
			if _, err := redacted.Write([]byte(chunk)); err != nil {
				t.Fatal(err)
			}
		}
		if err := redacted.Close(); err != nil {
			t.Fatal(err)
		}
		lent.Clear()
		if want := clean + "[redacted:test/password] after"; output.String() != want {
			t.Fatalf("split at %d retained %q, want %q", split, output.String(), want)
		}
	}
}

func TestRedactionMetadataOmitsALabelThatContainsLentMaterial(t *testing.T) {
	var output bytes.Buffer
	request := adapterRequest(t, &output)
	request.Material = map[string]secrets.Material{
		"test-value": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("test-value")}),
	}
	defer request.Material["test-value"].Clear()
	var messages []string
	request.Warn = func(_ context.Context, warnings []operationstore.Warning) {
		for _, warning := range warnings {
			messages = append(messages, warning.Message)
		}
	}
	runner := outputRunner(t, "printf '%s' 'test-value'", nil)
	if _, err := runner.Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if output.String() != "[redacted]" || len(messages) != 1 || strings.Contains(messages[0], "test-value") {
		t.Fatalf("marker or reporting revealed lent bytes: %q, %v", output.String(), messages)
	}
}

func TestRedactorRejectsMarkersThatCouldRecreateLentMaterial(t *testing.T) {
	for _, sample := range []struct {
		value, adapter, retained string
	}{
		{"token=[redacted", "token=token=[redacted", "token=***"},
		{"/value]TAIL", "/value]TAILTAIL", "[redacted]TAIL"},
	} {
		var output bytes.Buffer
		lent := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(sample.value)})
		redacted := newRedactor(&output, map[string]secrets.Material{"test": lent})
		if _, err := redacted.Write([]byte(sample.adapter)); err != nil {
			t.Fatal(err)
		}
		if err := redacted.Close(); err != nil {
			t.Fatal(err)
		}
		lent.Clear()
		if output.String() != sample.retained || strings.Contains(output.String(), sample.value) {
			t.Fatalf("retained %q, want %q", output.String(), sample.retained)
		}
	}
}
