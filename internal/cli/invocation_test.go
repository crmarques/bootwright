package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestPrivilegeClassificationHasNoInformationOrInvalidEffects(t *testing.T) {
	for _, test := range []struct {
		args []string
		root bool
	}{
		{[]string{"help"}, false},
		{[]string{"version"}, false},
		{[]string{"completion", "bash"}, false},
		{[]string{"__bootwright_complete", "context", ""}, false},
		{[]string{"context", "init", "--help"}, false},
		{[]string{"context", "init"}, false},
		{[]string{"context", "use", "--name", "bad/name"}, false},
		{[]string{"context", "current"}, true},
		{[]string{"context", "list"}, true},
		{[]string{"context", "use", "--name", "test"}, true},
		{[]string{"validate", "--input-dir", "fixtures"}, false},
		{[]string{"validate"}, true},
		{[]string{"render", "effective"}, true},
		{[]string{"render"}, false},
		{[]string{"render", "--output", "json"}, false},
		{[]string{"render", "effective", "--input-dir", "inputs", "--output-dir", "artifacts"}, false},
		{[]string{"render", "effective", "--context", "synthetic", "--output-dir", "artifacts", "--sensitive"}, true},
		{[]string{"install", "--dry-run"}, true},
		{[]string{"install", "--verify"}, true},
		{[]string{"install", "--verify", "--context", "lab"}, true},
		{[]string{"install", "--verify", "--context", "bad/name"}, false},
		{[]string{"install", "--verify", "--dry-run"}, false},
		{[]string{"install", "--verify", "--yes"}, true},
		{[]string{"install", "--dry-run", "--yes"}, true},
		{[]string{"install", "--dry-run", "--context", "lab"}, false},
		{[]string{"apply", "--dry-run"}, true},
		{[]string{"apply", "--dry-run", "--stage", "add-ons"}, true},
		{[]string{"apply", "--dry-run", "--stage", "controller", "--clusters", "one"}, true},
		{[]string{"apply"}, true},
		{[]string{"apply", "--help"}, false},
		{[]string{"apply", "--dry-run"}, true},
		{[]string{"controller", "prerequisites"}, false},
		{[]string{"secret", "encryption", "types"}, false},
	} {
		if got := ClassifyInvocation(test.args); got.RequiresRoot != test.root {
			t.Errorf("%v: got %v", test.args, got)
		}
	}
}

func TestPrivilegeDiagnosticPreservesTheOutputContract(t *testing.T) {
	refusal := diagnostics.Diagnostic{Severity: "error", Code: "runtime.privilege", Message: "sudo invocation failed", Remediation: "run sudo -v"}
	classification := ClassifyInvocation([]string{"render", "effective", "--output", "json"})
	if !classification.RequiresRoot || !classification.JSON {
		t.Fatal(classification)
	}
	var out, errOut bytes.Buffer
	if code := classification.Diagnostic(&out, &errOut, refusal, 1); code != 1 {
		t.Fatal(code)
	}
	var result commandEnvelope
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Command != "render effective" || result.ExitCode != 1 || result.OK || len(result.Diagnostics) != 1 || !reflect.DeepEqual(result.Diagnostics[0], refusal) || errOut.Len() != 0 {
		t.Fatalf("envelope %+v stderr %q", result, errOut.String())
	}
	out.Reset()
	if code := ClassifyInvocation([]string{"render", "effective"}).Diagnostic(&out, &errOut, refusal, 1); code != 1 {
		t.Fatal(code)
	}
	if want := "  error  runtime.privilege\n    sudo invocation failed\n    Next: run sudo -v\n"; out.Len() != 0 || errOut.String() != want {
		t.Fatalf("stdout %q stderr %q, want stderr %q", out.String(), errOut.String(), want)
	}
}

// routeOutcome is what classification decides about the invoking
// environment's route for one invocation shape.
type routeOutcome int

const (
	// readsRoute: admitted, and it acquires or previews acquisition before a
	// context exists.
	readsRoute routeOutcome = iota
	// ignoresRoute: admitted when its command is available, and it acquires
	// nothing before a context exists.
	ignoresRoute
	// notAdmitted: refused or informational, so it grants no effect capability.
	notAdmitted
)

// Only an invocation whose parsed flags acquire, or preview acquisition, before
// a context exists may read the invoking environment for a route. A
// context-backed shape takes its Machine's proxy choice, so reading one there
// would give one host two routes, and a local shape would refuse over, and ask
// sudo to forward, a proxy it never uses. The table holds an admitted shape of
// every catalog command and every flag that moves a command between those
// shapes.
func TestOnlyContextFreeAcquisitionConsumesTheInvokingEnvironment(t *testing.T) {
	const (
		source = "https://images.example/image.iso"
		digest = "a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4"
	)
	tests := []struct {
		path  string
		flags []string
		want  routeOutcome
	}{
		// Only install execution reads the acquisition route.
		{"install", nil, readsRoute},
		{"install", []string{"--dry-run"}, ignoresRoute},
		{"install", []string{"--verify"}, ignoresRoute},
		{"install", []string{"--verify", "--context", "lab"}, ignoresRoute},
		{"install", []string{"--yes"}, readsRoute},
		{"install", []string{"--dry-run", "--output", "json"}, ignoresRoute},
		// The media store is host-wide, so only the source decides: a URL is
		// downloaded, a local file is copied.
		{"catalog media add", []string{"--name", "image.iso", "--from-url", source, "--sha256", digest}, readsRoute},
		{"catalog media add", []string{"--name", "image.iso", "--from-url-file", "-", "--sha256", digest}, readsRoute},
		{"catalog media add", []string{"--name", "image.iso", "--from-url-file", "/run/url", "--sha256", digest}, readsRoute},
		{"catalog media add", []string{"--name", "image.iso", "--from-file", "/images/image.iso"}, ignoresRoute},
		{"catalog media add", []string{"--name", "image.iso", "--from-file", "/images/image.iso", "--sha256", digest}, ignoresRoute},
		{"catalog artifact add", []string{"--name", "helm-archive", "--from-file", "/files/helm.tar.gz"}, ignoresRoute},
		{"catalog artifact add", []string{"--name", "helm-archive", "--origin-url", source, "--sha256", digest, "--size", "42"}, ignoresRoute},
		{"catalog artifact list", nil, ignoresRoute},
		{"catalog artifact show", []string{"--name", "helm-archive"}, ignoresRoute},
		{"catalog artifact delete", []string{"--name", "helm-archive"}, ignoresRoute},
		{"catalog media list", nil, ignoresRoute},
		{"catalog media list", []string{"--checksums"}, ignoresRoute},
		{"catalog media delete", []string{"--name", "image.iso"}, ignoresRoute},
		{"catalog artifact purge", []string{"--dry-run"}, ignoresRoute},
		{"catalog media purge", []string{"--force", "--yes"}, ignoresRoute},
		{"rebind-host", nil, ignoresRoute},
		{"uninstall", nil, readsRoute},
		{"uninstall", []string{"--keep-packages"}, ignoresRoute},
		{"uninstall", []string{"--discard-unreadable"}, ignoresRoute},
		// Every other command acquires nothing before a context exists.
		{"context init", []string{"--name", "lab"}, ignoresRoute},
		{"context update", []string{"--name", "lab", "--input-dir", "inputs"}, ignoresRoute},
		{"context use", []string{"--name", "lab"}, ignoresRoute},
		{"context list", nil, ignoresRoute},
		{"context current", nil, ignoresRoute},
		{"context delete", []string{"--name", "lab", "--purge"}, ignoresRoute},
		{"catalog add-ons list", nil, ignoresRoute},
		{"catalog add-ons info", []string{"--name", "metallb"}, ignoresRoute},
		{"secret set", []string{"--name", "demo", "--value-file", "secret.bin"}, ignoresRoute},
		{"secret generate", nil, ignoresRoute},
		{"secret check", nil, ignoresRoute},
		{"secret list", nil, ignoresRoute},
		{"secret info", nil, ignoresRoute},
		{"secret show", []string{"--name", "demo", "--part", "value"}, ignoresRoute},
		{"secret delete", []string{"--name", "demo"}, ignoresRoute},
		{"secret encryption init", nil, ignoresRoute},
		{"secret encryption status", nil, ignoresRoute},
		{"secret encryption rotate", nil, ignoresRoute},
		{"validate", nil, ignoresRoute},
		{"apply", []string{"--dry-run", "--context", "lab"}, ignoresRoute},
		{"destroy", []string{"--dry-run"}, ignoresRoute},
		{"apply", []string{"--dry-run", "--stage", "controller"}, ignoresRoute},
		{"status", nil, ignoresRoute},
		{"history", []string{"--cursor", "next-page"}, ignoresRoute},
		{"logs", nil, ignoresRoute},
		{"logs", []string{"--install", "--follow"}, ignoresRoute},
		{"logs", []string{"--follow", "--output", "json"}, notAdmitted},
		{"diff", nil, ignoresRoute},
		{"render effective", []string{"--input-dir", "inputs", "--output-dir", "artifacts"}, ignoresRoute},
		{"render effective", nil, ignoresRoute},
		{"render acquisitions", nil, ignoresRoute},
		{"render acquisitions", []string{"--input-dir", "inputs"}, ignoresRoute},
		{"render installer", nil, ignoresRoute},
		{"render storage", nil, ignoresRoute},
		{"apply", nil, ignoresRoute},
		{"apply", []string{"--stage", "controller"}, ignoresRoute},
		{"destroy", nil, ignoresRoute},
		{"machine list", nil, ignoresRoute},
		{"machine info", nil, ignoresRoute},
		{"policy set", []string{"--context", "lab", "--file", "policy.yaml"}, ignoresRoute},
		{"policy set", []string{"--context", "lab", "--file", "policy.yaml", "--dry-run"}, ignoresRoute},
		{"policy show", []string{"--context", "lab"}, ignoresRoute},
		{"policy delete", []string{"--context", "lab", "--yes"}, ignoresRoute},
		{"policy permissions", []string{"--context", "lab"}, ignoresRoute},
		{"machine cp", []string{"--name", "demo", "local:source", "remote:destination"}, ignoresRoute},
		{"machine cp", []string{"--name", "demo", "--overwrite", "--output", "json", "remote:source", "local:destination"}, ignoresRoute},
		{"machine rsh", []string{"--name", "demo"}, ignoresRoute},
		{"machine exec", []string{"--name", "demo", "--", "uname"}, ignoresRoute},
		{"machine start", []string{"--name", "demo"}, ignoresRoute},
		{"machine discover", []string{"--name", "demo"}, ignoresRoute},
		{"machine enroll", []string{"--name", "demo"}, ignoresRoute},
		{"machine discover", []string{"--name", "demo", "--dry-run"}, ignoresRoute},
		{"machine discover", []string{"--name", "demo", "--stage", "controller", "--yes"}, ignoresRoute},
		{"machine inventory", []string{"--name", "demo"}, ignoresRoute},
		{"machine stop", []string{"--name", "demo"}, ignoresRoute},
		{"machine restart", []string{"--name", "demo"}, ignoresRoute},
		{"machine media eject", []string{"--name", "demo"}, ignoresRoute},
		{"machine bmc restart", []string{"--name", "demo"}, ignoresRoute},
		{"machine check", []string{"--name", "demo"}, ignoresRoute},
		{diskCheckPath, []string{"--wwn", "0x5000000000000001", "--size-bytes", "8192"}, ignoresRoute},
		{"machine media status", []string{"--name", "demo"}, ignoresRoute},
		{"machine trust", nil, ignoresRoute},
		{"cluster update-admin-creds", nil, ignoresRoute},
		{"cluster sign-on suspend", nil, ignoresRoute},
		{"cluster sign-on resume", nil, ignoresRoute},
		{"cluster list", nil, ignoresRoute},
		{"cluster info", nil, ignoresRoute},
		{"cluster rsh", []string{"--name", "demo"}, ignoresRoute},
		{"cluster exec", []string{"--name", "demo", "--", "uname"}, ignoresRoute},
		{"cluster oc", []string{"--name", "demo", "--", "get", "nodes"}, ignoresRoute},
		{"cluster kubectl", []string{"--name", "demo", "--", "get", "nodes"}, ignoresRoute},
		{"cluster kubeconfig", []string{"--name", "demo"}, ignoresRoute},
		{"cluster keyring", []string{"--name", "demo", "--client", "vm-disks"}, ignoresRoute},
		{"version", nil, notAdmitted},
		{"catalog schema", []string{"--format", "json-schema"}, notAdmitted},
		{"sbom", []string{"--format", "cyclonedx-json"}, notAdmitted},
		{"explain", []string{"--code", "runner.deadline"}, notAdmitted},
		{"help", nil, notAdmitted},
		{"completion bash", nil, notAdmitted},
		{"completion zsh", nil, notAdmitted},
		{"completion fish", nil, notAdmitted},
		{"completion powershell", nil, notAdmitted},
		// An invocation that is not admitted reads no route.
		{"install", []string{"--help"}, notAdmitted},
		{"apply --dry-run", []string{"--context", "Lab"}, notAdmitted},
		{"apply --dry-run", []string{"--stage", "add-ons"}, ignoresRoute},
		{"install --dry-run", []string{"--context", "lab"}, notAdmitted},
		{"catalog media add", []string{"--name", "image.iso", "--from-url", source}, notAdmitted},
		{"catalog media add", []string{"--name", "image.iso", "--from-url", source, "--from-file", "/images/image.iso", "--sha256", digest}, notAdmitted},
	}
	covered := map[string]bool{}
	for _, test := range tests {
		covered[test.path] = true
		args := append(strings.Fields(test.path), test.flags...)
		classified := ClassifyInvocation(args)
		switch test.want {
		case readsRoute:
			if !classified.AmbientRoute || classified.Command != test.path {
				t.Errorf("%v: %+v; want the admitted command to read the route", args, classified)
			}
		case ignoresRoute:
			// An available command must still be admitted, so the result is
			// the flags' decision rather than a refused invocation.
			if classified.AmbientRoute || (privilegedOperation(test.path) && classified.Command != test.path) {
				t.Errorf("%v: %+v; want an admitted invocation that reads no route", args, classified)
			}
		case notAdmitted:
			if classified.RequiresRoot || classified.AmbientRoute || classified.SecretStdin != "" {
				t.Errorf("%v: %+v; want no effect capabilities", args, classified)
			}
		}
	}
	for _, spec := range commandCatalog() {
		if !covered[spec.path] {
			t.Errorf("%s: no route row; add its shapes and each flag that changes what it acquires", spec.path)
		}
	}
}

func TestOnlyAStandardInputSecretSetNamesItsSecretToTheBoundary(t *testing.T) {
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"secret", "set", "--name", "a", "--value-stdin"}, "a"},
		{[]string{"secret", "set", "--name", "a", "--username", "u", "--password-stdin"}, "a"},
		{[]string{"secret", "set", "--name", "a", "--value-file", "f"}, ""},
		{[]string{"secret", "set", "--name", "a", "--value-stdin=false", "--value-file", "f"}, ""},
		{[]string{"secret", "delete", "--name", "a"}, ""},
	} {
		classified := ClassifyInvocation(test.args)
		if !classified.RequiresRoot || classified.SecretStdin != test.want {
			t.Errorf("%v: requires root %v, standard-input Secret %q, want %q", test.args, classified.RequiresRoot, classified.SecretStdin, test.want)
		}
	}
}

// A media download reading its signed URL from standard input is marked for
// the boundary's sudo input-logging guard; a URL file or a command-line URL is
// not, and an invocation naming two sources is a usage error.
func TestOnlyAStandardInputMediaURLIsMarkedForTheBoundary(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, test := range []struct {
		args []string
		want bool
	}{
		{[]string{"catalog", "media", "add", "--name", "i.iso", "--from-url-file", "-", "--sha256", digest}, true},
		{[]string{"catalog", "media", "add", "--name", "i.iso", "--from-url-file", "/run/url", "--sha256", digest}, false},
		{[]string{"catalog", "media", "add", "--name", "i.iso", "--from-url", "https://example.test/i.iso", "--sha256", digest}, false},
	} {
		if classified := ClassifyInvocation(test.args); !classified.RequiresRoot || classified.URLStdin != test.want {
			t.Errorf("%v: requires root %v, URL on standard input %v, want %v", test.args, classified.RequiresRoot, classified.URLStdin, test.want)
		}
	}
	for _, args := range [][]string{
		{"catalog", "media", "add", "--name", "i.iso", "--from-url-file", "-"},
		{"catalog", "media", "add", "--name", "i.iso", "--from-url-file", "-", "--from-url", "https://example.test/i.iso", "--sha256", digest},
	} {
		if code, _, _, record := runRecorded(args); code != 2 || record.calls != 0 {
			t.Errorf("%v: code=%d calls=%d, want a usage error", args, code, record.calls)
		}
	}
}

func TestEveryLifecycleOperationTakesEnrollmentInput(t *testing.T) {
	invocations := map[string][]string{
		"apply":            {"apply", "--context", "lab"},
		"destroy":          {"destroy", "--context", "lab"},
		"machine enroll":   {"machine", "enroll", "--context", "lab", "--name", "host"},
		"machine discover": {"machine", "discover", "--context", "lab", "--name", "node", "--stage", "controller"},
	}
	for _, spec := range commandCatalog() {
		if !spec.operation {
			continue
		}
		args, listed := invocations[spec.path]
		if !listed {
			t.Fatalf("lifecycle operation %q has no enrollment-input case", spec.path)
		}
		t.Run(spec.path, func(t *testing.T) {
			if class := ClassifyInvocation(args); !class.RequiresRoot || !class.EnrollmentInput {
				t.Fatalf("%q can start an enrollment without its password prompt: %+v", spec.path, class)
			}
			if ClassifyInvocation(append(slices.Clone(args), "--dry-run")).EnrollmentInput {
				t.Fatalf("%q --dry-run takes enrollment input", spec.path)
			}
		})
	}
}

func TestExpectPlanRejectsEmptyAndInvalidDigestsBeforeDispatch(t *testing.T) {
	for _, verb := range []string{"apply", "destroy"} {
		for _, digest := range []string{"", "invalid", strings.Repeat("A", 64)} {
			code, _, errOut, record := runRecorded([]string{verb, "--expect-plan", digest, "--yes"})
			if code != 2 || record.calls != 0 || !strings.Contains(errOut, "--expect-plan") {
				t.Fatalf("%s expects digest %q: code %d, calls %d, stderr %q", verb, digest, code, record.calls, errOut)
			}
		}
	}
}
