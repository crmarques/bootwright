package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestEveryLifecycleEndingExitsAsTheTableSays(t *testing.T) {
	refused := diagnostics.NewFailureWithRemediation("context.busy", "another process holds context lab", "", "wait for it to end")
	failed := diagnostics.NewFailureWithRemediation("lifecycle.state", "the apply did not complete", "", "continue it with bootwright apply --context lab")
	internal := &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{{Severity: "error", Code: "runtime.internal", Message: "broken"}}}
	for _, test := range []struct {
		name   string
		args   string
		record func(*dispatchRecord)
		want   int
	}{
		{"apply done", "apply --yes", func(r *dispatchRecord) { r.result.lifecycleOperation = journeyOperation("cli-apply-done-journey") }, 0},
		{"apply paused by choice", "apply --yes --stage substrates", func(r *dispatchRecord) {
			r.result.lifecycleOperation = journeyOperation("cli-apply-paused-stage-journey")
		}, 0},
		{"apply failed", "apply --yes", func(r *dispatchRecord) {
			r.result.lifecycleOperation, r.err = journeyOperation("cli-apply-failed-journey"), failed
		}, 1},
		{"apply unknown", "apply --yes", func(r *dispatchRecord) {
			r.result.lifecycleOperation, r.err = journeyOperation("cli-apply-unknown-journey"), failed
		}, 1},
		{"destroy paused for its Machines", "destroy --yes", func(r *dispatchRecord) {
			r.result.lifecycleOperation, r.err = journeyOperation("cli-destroy-paused-for-stop-journey"), failed
		}, 1},
		{"destroy done", "destroy --yes", func(r *dispatchRecord) { r.result.lifecycleOperation = journeyOperation("cli-destroy-done-journey") }, 0},
		{"apply refused before start", "apply --yes", func(r *dispatchRecord) { r.err = refused }, 4},
		{"destroy refused before start", "destroy --yes", func(r *dispatchRecord) { r.err = refused }, 4},
		{"diff refused before start", "diff", func(r *dispatchRecord) { r.err = refused }, 4},
		{"apply declined", "apply", func(r *dispatchRecord) { r.err = commandUnconfirmed.Fail("the apply was declined", "") }, 4},
		{"apply preview refused", "apply --dry-run", func(r *dispatchRecord) { r.err = refused }, 4},
		{"apply internal failure", "apply --yes", func(r *dispatchRecord) { r.err = internal }, 1},
		{"apply canceled", "apply --yes", func(r *dispatchRecord) { r.err = context.Canceled }, 1},
		{"machine stop refused", "machine stop --name rhel-01 --yes", func(r *dispatchRecord) { r.err = refused }, 1},
	} {
		for _, format := range []string{"", " --output json"} {
			t.Run(test.name+format, func(t *testing.T) {
				record := &dispatchRecord{}
				test.record(record)
				var out, errOut bytes.Buffer
				code := New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record)}).Run(context.Background(), strings.Fields(test.args+format))
				if code != test.want {
					t.Fatalf("%s exits %d, want %d; stderr %q", test.args+format, code, test.want, errOut.String())
				}
				if format == "" {
					return
				}
				var envelope struct {
					OK       bool `json:"ok"`
					ExitCode int  `json:"exitCode"`
				}
				if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
					t.Fatalf("%s wrote %q: %v", test.args+format, out.String(), err)
				}
				if envelope.ExitCode != test.want || envelope.OK != (test.want == 0) {
					t.Fatalf("%s envelope ok %t exitCode %d, want %d", test.args+format, envelope.OK, envelope.ExitCode, test.want)
				}
			})
		}
	}
}

func TestAStopDiagnosticCarriesItsCertainty(t *testing.T) {
	encoded, err := json.Marshal(diagnostics.Of(commandUnconfirmed.Fail("declined", ""))[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(encoded), `"recovery":"authorize","certainty":"none"}`) {
		t.Fatalf("stop diagnostic = %s, want certainty after recovery", encoded)
	}
	plain, err := json.Marshal(diagnostics.Diagnostic{Severity: "warning", Code: "a.warning", Message: "m"})
	if err != nil || strings.Contains(string(plain), "certainty") {
		t.Fatalf("a warning = %s (%v), want no certainty", plain, err)
	}
}
