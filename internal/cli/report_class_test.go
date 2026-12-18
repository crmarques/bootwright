package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: OUTPUT-13, OUTPUT-15, OUTPUT-22, OUTPUT-28
// The class comes from the
// owning row, the exit code from the class, and the phase only fills in for
// a code without a row.
func TestReportTakesClassFromOwningRow(t *testing.T) {
	for _, test := range []struct {
		err      error
		finished bool
		class    string
		exit     int
	}{
		{errors.New("safety.acceptance-required"), false, "refused", 3},
		{errors.New("safety.unknown-state: no answer"), false, "blocked", 1},
		{errors.New("apply.waiting-for-git"), true, "waiting", 4},
		{errors.New("cli.defect: impossible state"), true, "defect", 70},
		{errors.New("versions.release-not-accepted"), false, "blocked", 1},
		{errors.New("plain failure"), false, "defect", 70},
		{errors.New("plain failure"), true, "defect", 70},
		{errors.New("input.invalid"), true, "failed", 1},
		{fmt.Errorf("stopped: %w", context.Canceled), true, "failed", 130},
		{fmt.Errorf("%w: bad flag", usage), false, "usage", 2},
	} {
		var out bytes.Buffer
		c := &command{App: App{Out: &out, Err: &out}, path: "apply", finished: test.finished}
		c.output = "json"
		if code := c.report(test.err); code != test.exit {
			t.Errorf("%v: exit %d, want %d", test.err, code, test.exit)
		}
		var doc document
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Class != test.class || doc.Exit != test.exit {
			t.Errorf("%v: %s", test.err, out.String())
		}
	}
}

// Proves: OUTPUT-15, OUTPUT-22, OUTPUT-23
// Each producer here has a text prefix that differs from the code its chain
// carries. The chain wins; the printed message keeps its text.
func TestReportReadsCodeFromChain(t *testing.T) {
	for _, test := range []struct {
		name     string
		err      error
		finished bool
		code     string
		class    string
		exit     int
	}{
		{"retirement preview wraps a refusal", fmt.Errorf("%s: %w", "Machine/a", diagnostics.ErrForeign), false, "safety.foreign", "blocked", 1},
		{"retirement preview wraps a twin", fmt.Errorf("%s: %w", "Machine/a", diagnostics.ErrIdentityMismatch.Twin()), false, "safety.identity-mismatch", "blocked", 1},
		{"retirement preview wraps a failed check", fmt.Errorf("%s: %w", "Machine/a", diagnostics.ErrCertificate), false, "safety.unknown-state", "blocked", 1},
		{"a wrapped twin of a refused code", fmt.Errorf("restore: %w", diagnostics.ErrRecoveryIncomplete.Detail("snapshot changed")), false, "state.recovery-incomplete", "refused", 3},
		{"a coded member beats the outer text", fmt.Errorf("input.invalid: %s: %w", "dir", diagnostics.ErrContentUnavailable.Detail("service image")), false, "trust.content-unavailable", "blocked", 1},
		{"unproved absence wins over its members", errors.Join(diagnostics.ErrAbsenceNotProved, diagnostics.ErrIdentityMismatch.Twin(), errors.New("lost reply")), true, "destroy.absence-not-proved", "failed", 1},
		{"unproved absence wins after a timer failure", errors.Join(errors.Join(diagnostics.ErrAbsenceNotProved, errors.New("safety.unknown-state")), diagnostics.ErrForeign), true, "destroy.absence-not-proved", "failed", 1},
		{"a coded later member", errors.Join(errors.New("operation changed during review"), diagnostics.ErrGitDiverged), false, "git.diverged", "refused", 3},
		{"the first member's text prefix", errors.Join(errors.New("apply.pending-object: resume"), diagnostics.ErrForeign), false, "apply.pending-object", "blocked", 1},
	} {
		var out bytes.Buffer
		c := &command{App: App{Out: &out, Err: &out}, path: "destroy", finished: test.finished}
		c.output = "json"
		if code := c.report(test.err); code != test.exit {
			t.Errorf("%s: exit %d, want %d", test.name, code, test.exit)
		}
		var doc document
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil || len(doc.Diagnostics) != 1 {
			t.Fatalf("%s: %s", test.name, out.String())
		}
		if d := doc.Diagnostics[0]; d.Code != test.code || d.Class != test.class || doc.Exit != test.exit || d.Message != strings.TrimSpace(strings.TrimPrefix(test.err.Error(), d.Code+":")) {
			t.Errorf("%s: %+v exit %d", test.name, d, doc.Exit)
		}
	}
}

// Proves: OUTPUT-35, OUTPUT-36, OUTPUT-S17
func TestReportTakesNoCodeFromUnlistedText(t *testing.T) {
	for _, err := range []error{
		errors.New("example.test: lookup failed"),
		fmt.Errorf("quay.io: %w", errors.New("no such host")),
		errors.Join(errors.New("example.test: first"), errors.New("registry.example: second")),
	} {
		for _, finished := range []bool{false, true} {
			var out bytes.Buffer
			c := &command{App: App{Out: &out, Err: &out}, path: "apply", finished: finished}
			c.output = "json"
			exit := c.report(err)
			var doc document
			if json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 1 {
				t.Fatalf("%v: %s", err, out.String())
			}
			d := doc.Diagnostics[0]
			if !listed(d.Code) || d.Code != "cli.defect" || d.Class != "defect" || exit != 70 || doc.Exit != 70 || d.Message != err.Error() || d.Next == "" {
				t.Errorf("%v: %+v exit %d", err, d, exit)
			}
		}
	}
	if !listed("cli.no-context") || listed("example.test") || listed("") {
		t.Fatal("listed does not follow the Diagnostics rows")
	}
}

// Proves: STATE-89, OUTPUT-35, OUTPUT-36
func TestUndecodableClaimLedgerHasAListedCode(t *testing.T) {
	store := workspace.Store{Root: t.TempDir()}
	if err := os.WriteFile(filepath.Join(store.Root, "claims.json"), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := store.CheckClaims()
	var out bytes.Buffer
	c := &command{App: App{Out: &out, Err: &out}, path: "controller check", options: options{output: "json"}}
	if code := c.report(err); code != 1 {
		t.Fatalf("%v: exit %d %s", err, code, out.String())
	}
	var doc document
	if json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Code != "state.claims-damaged" || !strings.Contains(doc.Diagnostics[0].Message, "claims.json") {
		t.Fatal(out.String())
	}
}

// Proves: CLI-35, OUTPUT-35
func TestSelectRefusesAnotherContextWithAListedCode(t *testing.T) {
	store := workspace.Store{Root: t.TempDir()}
	err := store.Select(workspace.Context{Name: "lab"})
	if code, ok := errorCode(err); !ok || code != "cli.no-context" {
		t.Fatalf("%v: %q %v", err, code, ok)
	}
}

// Proves: OUTPUT-S13, OUTPUT-25, OUTPUT-31
func TestBlockedPreview(t *testing.T) {
	steps := []engine.Decision{
		{Step: "ArtifactServer/media", Decision: "blocked", Reason: "safety.foreign"},
		{Step: "Machine/a", Decision: "blocked", Reason: "safety.unknown-state", Note: "TLS certificate verification failed.", Pin: "private-pin"},
		{Step: "Machine/b", Decision: "blocked", Reason: "safety.unknown-state", Note: "TLS certificate verification failed."},
		{Step: "Machine/ready", Decision: "unchanged"},
		{Step: "Cluster/check", Decision: "blocked", Reason: "apply.pending-object", Progress: engine.CheckProgress{
			Step: "Cluster/check", Target: "Cluster/example", Check: "readiness", Last: "unavailable", Next: "Verify access.", Code: "apply.pending-object",
		}},
		{Step: "Machine/c", Decision: "blocked", Reason: "native verification unavailable"},
	}
	for _, format := range []string{"text", "json", "yaml"} {
		var out, stderr bytes.Buffer
		c := &command{App: App{Out: &out, Err: &stderr}, path: "apply"}
		c.context, c.output = "lab", format
		err := c.blockedPreview(steps)
		if err == nil || c.report(errors.Join(err, nil)) != 1 || (format == "text") != (out.Len() == 0) || (format != "text") != (stderr.Len() == 0) {
			t.Fatal(format, out.String(), stderr.String())
		}
		all := out.String() + stderr.String()
		if strings.Contains(all, "private-pin") || strings.Contains(all, "Machine/ready") || strings.Count(all, "TLS certificate") != 1 || !strings.Contains(all, "readiness") || !strings.Contains(all, "native verification unavailable") {
			t.Fatal(all)
		}
		if format == "json" {
			var doc document
			if json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 4 || doc.Diagnostics[0].Code != "safety.foreign" || doc.Diagnostics[2].Details["target"] != "Cluster/example" || doc.Diagnostics[3].Code != "safety.unknown-state" {
				t.Fatal(all)
			}
		}
		for _, step := range steps {
			if step.Decision == "blocked" {
				var ok bool
				_, all, ok = strings.Cut(all, step.Step)
				if !ok {
					t.Fatal(format, step.Step, all)
				}
			}
		}
		if c.blockedPreview(steps[3:4]) != nil {
			t.Fatal("blocked a ready plan")
		}
	}
}

// Proves: OS-61, OUTPUT-25.
func TestBlockedPreviewRemedyReplacesGenericNext(t *testing.T) {
	steps := []engine.Decision{
		{Step: "AddonBinding/update on Machine/a", Decision: "blocked", Reason: "safety.unknown-state", Note: "Repository r uses https://one.example.com", Next: "Set contentBaseURL of update, then run bootwright apply --context <context>"},
		{Step: "Machine/b", Decision: "blocked", Reason: "safety.unknown-state", Note: "Other"},
	}
	var out, stderr bytes.Buffer
	c := &command{App: App{Out: &out, Err: &stderr}, path: "apply"}
	c.context, c.output = "lab", "json"
	err := c.blockedPreview(steps)
	if err == nil || c.report(err) != 1 {
		t.Fatal("expected a blocked plan")
	}
	var doc document
	if json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 2 ||
		doc.Diagnostics[0].Next != "Set contentBaseURL of update, then run bootwright apply --context lab" ||
		doc.Diagnostics[1].Next != "bootwright preflight --observe --context lab" {
		t.Fatal(out.String(), stderr.String())
	}
}

// A stalled check whose failure carries its own remedy keeps it in place of
// the logs hint; any other failed effect points at its logs.
//
// Proves: OUTPUT-25, MACHINES-58.
func TestStalledCheckKeepsItsRemedy(t *testing.T) {
	c := &command{}
	c.context = "lab"
	c.hints.raw = map[string]string{"Machine/a/inventory": "bootwright logs --context lab --operation op-1 --raw --step Machine/a/inventory --attempt 1"}
	p := engine.CheckProgress{Step: "Machine/a/inventory", Code: "apply.pending-object", Cause: "listener returned HTTP 403",
		Next: "bootwright operation resume --context <context> --id op-1", Remedied: true}
	if d := c.stalledCheck(p, "failed"); d.Next != "bootwright operation resume --context lab --id op-1" {
		t.Fatal(d.Next)
	}
	p.Remedied = false
	if d := c.stalledCheck(p, "failed"); d.Next != c.hints.raw[p.Step] {
		t.Fatal(d.Next)
	}
}

// Proves: CONTROLLER-28, OUTPUT-18, OUTPUT-19.
func TestUninstallDiagnostic(t *testing.T) {
	store := workspace.Store{Root: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(store.Root, "catalog", "artifacts", "tool-1"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"text", "json", "yaml"} {
		var out, stderr bytes.Buffer
		c := command{App: App{Out: &out, Err: &stderr}, path: "controller uninstall", options: options{output: mode}}
		if c.report(store.CanUninstall()) != 3 {
			t.Fatal(out.String(), stderr.String())
		}
		text := out.String() + stderr.String()
		if !strings.Contains(text, "destroy.in-use") || !strings.Contains(text, "bootwright catalog artifact delete --name tool-1 --dry-run") || strings.Contains(text, "control-plane") {
			t.Fatal(text)
		}
	}
}

// Proves: TRUST-28, OUTPUT-18
func TestCatalogDeleteNamesTheContext(t *testing.T) {
	err := errors.New("destroy.in-use: catalog artifact rhel-9 is used by context prd (MachineImage/rhel-9 in the blueprint); remove that use, or delete the context with bootwright context delete --name prd (--abandon gives it up with what it owns; preview with --dry-run), then run the same command again")
	var out, stderr bytes.Buffer
	c := command{App: App{Out: &out, Err: &stderr}, path: "catalog artifact delete", options: options{output: "json"}}
	if c.report(err) != 3 {
		t.Fatal(out.String(), stderr.String())
	}
	var doc document
	if json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 1 {
		t.Fatal(out.String())
	}
	d := doc.Diagnostics[0]
	if d.Code != "destroy.in-use" || !strings.HasPrefix(d.Message, "catalog artifact rhel-9 is used by context prd (MachineImage/rhel-9 in the blueprint)") || strings.Contains(d.Message, "in use.") || d.Next != "bootwright explain --code destroy.in-use" {
		t.Fatalf("%+v", d)
	}
}

// Proves: MACHINES-60, MACHINES-65, OUTPUT-31.
func TestClusterRootPolicyGuidance(t *testing.T) {
	c := command{path: "apply", options: options{context: "lab"}}
	d := engine.Decision{Step: "OpenShiftCluster/east", Decision: "blocked", Reason: "safety.isolation-required", Note: "/etc/bootwright/inventory/trial/node.json — missing root inspection"}
	decisions := []engine.Decision{d}
	explainRootPolicy(decisions, "example-commit", false)
	ds := c.blockedPreview(decisions).(diagnosticBatch)
	if !strings.Contains(ds[0].Message, "requireBlank") || !strings.Contains(ds[0].Message, "onInstall: overwrite") || !strings.Contains(ds[0].Message, "git update --from-dir <rendered-dir> --dry-run") || !strings.Contains(ds[0].Next, "get --context lab --kind Machine") {
		t.Fatal(ds)
	}
}

// Proves: MACHINES-60, ACCESS-18, OUTPUT-31.
func TestApplyPrerequisites(t *testing.T) {
	c := command{path: "apply", options: options{context: "lab"}}
	decisions := []engine.Decision{
		{Step: "Machine/node", Decision: "blocked", Reason: "safety.isolation-required", Note: "/etc/bootwright/inventory/test/node.json — missing root inspection"},
		{Step: "Machine/host", Decision: "blocked", Reason: "access.not-ready"},
	}
	explainRootPolicy(decisions, "pinned-commit", true)
	err := c.blockedPreview(decisions)
	ds, ok := err.(diagnosticBatch)
	if !ok || len(ds) != 2 || !strings.Contains(ds[0].Message, "pinned-commit") || !strings.Contains(ds[0].Message, "operation list") || ds[0].Next != "bootwright get --context lab --kind Machine --name node -o yaml" || !strings.Contains(ds[1].Next, "machine enroll --context lab --name host") {
		t.Fatal(err, ds)
	}
}

// Proves: ACCESS-4, ACCESS-18, ACCESS-28, OUTPUT-18, OUTPUT-19.
func TestAccessRemediesFollowOperation(t *testing.T) {
	for _, tc := range []struct{ path, code, want string }{
		{"machine enroll", "access.not-ready", "lifecycle"},
		{"machine cp", "access.not-ready", "SSH"},
		{"machine trust", "access.not-ready", "SSH"},
		{"machine exec", "access.not-ready", "SSH"},
		{"cluster rsh", "access.not-ready", "SSH"},
		{"cluster exec", "access.not-ready", "SSH"},
		{"cluster oc", "access.not-ready", "kubeconfig"},
		{"cluster kubectl", "access.not-ready", "kubeconfig"},
		{"cluster oc", "access.not-applicable", "Ceph"},
		{"machine enroll", "access.not-applicable", "provided"},
	} {
		c := command{path: tc.path, options: options{context: "lab", name: "node"}}
		d := diagnostic{Code: tc.code, Class: "refused", Message: tc.code}
		c.guidance(&d)
		if !strings.Contains(d.Message, tc.want) || d.Next == "" || tc.want != "kubeconfig" && (strings.Contains(d.Message+d.Next, "kubeconfig") || strings.Contains(d.Next, "OpenShiftCluster")) || tc.want != "Ceph" && strings.Contains(d.Message, "Ceph") {
			t.Errorf("%s: %+v", tc.path, d)
		}
	}
}
