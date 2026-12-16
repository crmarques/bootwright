package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: OUTPUT-3, OUTPUT-5, OUTPUT-30, CLI-10, CLI-23
func TestListViews(t *testing.T) {
	var out, stderr bytes.Buffer
	app := App{Local: offlineRunner{}, Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &stderr}
	run := func(t *testing.T, args string) string {
		t.Helper()
		out.Reset()
		stderr.Reset()
		if code := app.Run(t.Context(), strings.Fields(args)); code != 0 || stderr.Len() != 0 {
			t.Fatalf("%s: %d %s %s", args, code, out.String(), stderr.String())
		}
		return out.String()
	}
	run(t, "context init --name lab --default --from-dir ../../examples/cloud-platform/input-files --yes")
	for _, tc := range []struct{ args, header, detail string }{
		{"context list", "NAME CURRENT ID KEYRING BLUEPRINT", "Head"},
		{"git list", "NAME BRANCH STATE LAST SYNC", "Compatible"},
		{"secret list", "NAME STATUS TYPE EXPIRY", "Parts"},
		{"catalog addon list", "NAME VERSION BYTES", "SHA-256"},
		{"get --kind Machine", "OBJECT OUTCOME", "Labels"},
		{"catalog artifact list", "No artifacts.", ""},
		{"operation list", "No recorded operations.", ""},
		{"secret list --produced", "No matching credentials.", ""},
		{"get --kind Machine -l absent=test", "No matching objects.", ""},
	} {
		t.Run(tc.args, func(t *testing.T) {
			if !strings.Contains(run(t, tc.args+" --help"), "--detailed") {
				t.Fatal("missing --detailed help")
			}
			summary := run(t, tc.args)
			line, _, _ := strings.Cut(summary, "\n")
			if strings.Join(strings.Fields(line), " ") != tc.header {
				t.Fatalf("wrong header %q", line)
			}
			details := run(t, tc.args+" --detailed")
			if tc.detail == "" {
				if details != summary {
					t.Fatal(details)
				}
			} else if !strings.Contains(details, "\n    "+tc.detail+" ") || strings.Contains(details, line+"\n") {
				t.Fatalf("wrong detail layout %.400s", details)
			}
			for _, format := range []string{"json", "yaml"} {
				args := tc.args + " -o " + format
				if run(t, args) != run(t, args+" --detailed") {
					t.Errorf("%s changed the document", args)
				}
			}
		})
	}
}

// Proves: OUTPUT-5, OUTPUT-26, OUTPUT-30, SECRETS-1
func TestListFields(t *testing.T) {
	at := time.Date(2030, 2, 3, 4, 5, 6, 0, time.UTC)
	digest := strings.Repeat("b", 64)
	for _, tc := range []struct {
		path                   string
		result                 any
		header, compact, extra string
	}{
		{"secret list", map[string]any{"secrets": []map[string]any{
			{"name": "first", "status": "missing", "type": "token"},
			{"name": "second", "status": "present", "type": "token", "parts": []string{"token"}, "expiry": "expires-soon", "expires": at, "value": "never-print"},
		}}, "NAME", "expires-soon", at.Format(time.RFC3339)},
		{"secret list", map[string]any{"produced": []map[string]any{
			{"object": "Service/test", "version": "v1", "parts": []string{"access"}, "expiry": "expired", "expires": at},
		}}, "OBJECT", "expired", "access"},
		{"operation list", []workspace.OperationSummary{{ID: "op-test", Command: "apply", Started: at, Account: "tester"}}, "OPERATION", "incomplete", "tester"},
		{"catalog artifact list", []workspace.Artifact{{Name: "archive", Format: "tar.gz", Digest: digest, Origin: "outside\ntext"}}, "NAME", "tar.gz", "outside\\ntext"},
		{"catalog addon list", []addons.Package{{Ref: api.AddonRef{Name: "service", Version: "v1"}, Digest: digest}}, "NAME", "v1", digest},
	} {
		c := &command{App: App{Out: &bytes.Buffer{}}, path: tc.path}
		if m, ok := tc.result.(map[string]any); ok {
			c.produced = m["produced"] != nil
		}
		for _, detailed := range []bool{false, true} {
			c.detailed = detailed
			got, err := c.render(tc.result)
			if err != nil || strings.HasPrefix(got, "  "+tc.header+" ") == detailed || !strings.Contains(got, tc.compact) || strings.Contains(got, tc.extra) != detailed || strings.Contains(got, "never-print") {
				t.Fatalf("%s detailed=%t: %q %v", tc.path, detailed, got, err)
			}
			if strings.Contains(got, " \n") || strings.Contains(got, "\n\n\n") || strings.HasSuffix(got, "\n\n") || !strings.HasSuffix(got, "\n") {
				t.Fatal(got)
			}
			if tc.compact == "expires-soon" && detailed {
				want := "  first\n    Status   missing\n    Type     token\n    Expiry   —\n    Parts    —\n    Expires  —\n\n" +
					"  second\n    Status   present\n    Type     token\n    Expiry   expires-soon\n    Parts    token\n    Expires  2030-02-03T04:05:06Z\n"
				if got != want {
					t.Fatalf("unexpected secret blocks %q", got)
				}
			}
		}
	}
}

// Proves: OUTPUT-5, OUTPUT-26, OUTPUT-30
func TestListWidth(t *testing.T) {
	name := strings.Repeat("n", 63)
	id := "ctx-" + strings.Repeat("a", 32)
	c := &command{App: App{Out: &bytes.Buffer{}}, path: "context list", options: options{output: "text", color: "always"}}
	got, err := c.render([]workspace.Entry{{Name: name, ID: id, Head: "detail-only"}})
	if err != nil || !strings.Contains(got, name) || !strings.Contains(got, id) || !strings.Contains(got, "Current") || strings.Contains(got, "detail-only") {
		t.Fatalf("narrow view %q %v", got, err)
	}
	headers := []string{"Name", "ID"}
	rows := [][]string{{name, id}}
	if tableWidths(headers, rows, 103) != nil || tableWidths(headers, rows, 104) == nil {
		t.Fatal("expected two spaces of indentation and three between columns")
	}
}
