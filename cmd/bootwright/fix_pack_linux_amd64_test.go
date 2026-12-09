//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	fixPackCrash   = 42
	fixPackContext = "fix-pack"
	fixPackWorker  = "TestFixPackWorker"
)

// TestFixPackContinuation drives the candidate's CLI composition against
// state written by a separately compiled base checkout. The overlay adds
// only the test harness to the base, leaving its production sources intact.
func TestFixPackContinuation(t *testing.T) {
	base := os.Getenv("BOOTWRIGHT_FIX_PACK_BASE")
	if base == "" {
		t.Skip("set BOOTWRIGHT_FIX_PACK_BASE to a baseline checkout with prepared wheels")
	}
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	base, err = filepath.Abs(base)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Join(base, "cmd", "bootwright") == pkg {
		t.Fatal("the baseline must be a separate checkout")
	}

	tmp := t.TempDir()
	baseBinary := filepath.Join(tmp, "baseline.test")
	overlay := filepath.Join(tmp, "overlay.json")
	harness := "fix_pack_linux_amd64_test.go"
	mapping, err := json.Marshal(struct{ Replace map[string]string }{
		Replace: map[string]string{filepath.Join(base, "cmd", "bootwright", harness): filepath.Join(pkg, harness)},
	})
	if err != nil {
		t.Fatal(err)
	}
	fixPackWrite(t, overlay, mapping)
	build := exec.CommandContext(t.Context(), "./scripts/go", "test", "-c", "-overlay", overlay, "-o", baseBinary, "./cmd/bootwright")
	build.Dir = base
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile baseline CLI test binary: %v\n%s", err, output)
	}
	candidate, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	for _, scenario := range []struct {
		name           string
		baseExit       int
		before         string
		baseCalls      string
		candidateCalls string
	}{
		{"failed-apply", 0, "failed", "apply alpha\napply bravo\n", "apply bravo\n"},
		{"interrupted-apply", fixPackCrash, "running", "apply alpha\napply bravo\n", "observe bravo\n"},
		{"interrupted-destroy", fixPackCrash, "running", "apply alpha\napply bravo\ndestroy alpha\ndestroy bravo\n", "observe bravo\n"},
		{"first-destroy", 0, "done", "apply alpha\napply bravo\n", "destroy alpha\ndestroy bravo\n"},
		{"foreign-observation", fixPackCrash, "running", "apply alpha\napply bravo\n", "observe bravo\n"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := t.TempDir()
			fixPackChild(t, baseBinary, root, scenario.name, "baseline", scenario.baseExit)
			before := fixPackOperation(t, root)
			if before.State != scenario.before || before.Executable.Version != "baseline" {
				t.Fatalf("baseline operation is %+v", before)
			}
			plan := fixPackRead(t, filepath.Join(root, "state", "contexts", fixPackContext, "state", "operations", before.ID, "plan.json"))
			callsPath := filepath.Join(root, "calls")
			if got := string(fixPackRead(t, callsPath)); got != scenario.baseCalls {
				t.Fatalf("baseline calls = %q, want %q", got, scenario.baseCalls)
			}

			fixPackChild(t, candidate, root, scenario.name, "candidate", 0)
			after := fixPackOperation(t, root)
			if got := string(fixPackRead(t, callsPath)); got != scenario.baseCalls+scenario.candidateCalls {
				t.Fatalf("calls = %q, want %q", got, scenario.baseCalls+scenario.candidateCalls)
			}
			if !bytes.Equal(plan, fixPackRead(t, filepath.Join(root, "state", "contexts", fixPackContext, "state", "operations", before.ID, "plan.json"))) {
				t.Fatal("candidate rewrote the saved plan")
			}
			if scenario.name == "first-destroy" {
				if after.State != "done" || after.ID == before.ID || after.Source != before.ID || after.Executable.Version != "candidate" {
					t.Fatalf("removal did not link to the baseline apply: %+v", after)
				}
			} else {
				want := "done"
				if scenario.name == "foreign-observation" {
					want = "unknown"
				}
				if after.State != want || after.ID != before.ID || after.PlanDigest != before.PlanDigest ||
					after.Executable != before.Executable || !slices.Equal(after.Bindings, before.Bindings) {
					t.Fatalf("continuation changed operation identity, plan or bindings, or ended in the wrong state: before %+v, after %+v", before, after)
				}
			}
			if scenario.name == "foreign-observation" && string(fixPackRead(t, filepath.Join(root, "bravo"))) != "foreign" {
				t.Fatal("candidate changed the foreign target")
			}
			fixPackAttemptBuild(t, root, after.ID, "candidate", scenario.candidateCalls)
		})
	}
}

func fixPackChild(t *testing.T, binary, root, scenario, build string, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^"+fixPackWorker+"$", "-test.v")
	cmd.Env = append(os.Environ(), "BOOTWRIGHT_FIX_PACK_ROOT="+root, "BOOTWRIGHT_FIX_PACK_CASE="+scenario, "BOOTWRIGHT_FIX_PACK_BUILD="+build)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var exited *exec.ExitError
		if !errors.As(err, &exited) {
			t.Fatal(err)
		}
		code = exited.ExitCode()
	}
	if code != want {
		t.Fatalf("%s %s exited %d, want %d\n%s", build, scenario, code, want, out)
	}
}

type fixPackBuild struct {
	Version string
}

type fixPackRecord struct {
	ID, State, Source, PlanDigest string
	Executable                    fixPackBuild
	Bindings                      []string
}

func fixPackOperation(t *testing.T, root string) fixPackRecord {
	t.Helper()
	dir := filepath.Join(root, "state", "contexts", fixPackContext, "state", "operations")
	var index struct{ Current string }
	if err := json.Unmarshal(fixPackRead(t, filepath.Join(dir, "index.json")), &index); err != nil || index.Current == "" {
		t.Fatalf("read operation index: %v", err)
	}
	var operation fixPackRecord
	if err := json.Unmarshal(fixPackRead(t, filepath.Join(dir, index.Current, "operation.json")), &operation); err != nil {
		t.Fatal(err)
	}
	return operation
}

func fixPackAttemptBuild(t *testing.T, root, id, version, candidateCalls string) {
	t.Helper()
	records, err := filepath.Glob(filepath.Join(root, "state", "contexts", fixPackContext, "state", "operations", id, "blocks", "*", "attempt-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var written []string
	for _, path := range records {
		var attempt struct {
			Build struct{ Executable fixPackBuild }
			Block string
		}
		if err := json.Unmarshal(fixPackRead(t, path), &attempt); err != nil {
			t.Fatal(err)
		}
		if attempt.Build.Executable.Version == version {
			written = append(written, attempt.Block)
		}
	}
	var want []string
	for call := range strings.Lines(candidateCalls) {
		_, name, _ := strings.Cut(strings.TrimSpace(call), " ")
		want = append(want, artifactserver.BlockID(name))
	}
	slices.Sort(written)
	slices.Sort(want)
	if !slices.Equal(written, want) {
		t.Fatalf("records written by %s = %v, want %v", version, written, want)
	}
}

// TestFixPackWorker is a child process. It wires the real CLI, compiler,
// context store and artifact server capability to a file-backed synthetic host.
func TestFixPackWorker(t *testing.T) {
	root := os.Getenv("BOOTWRIGHT_FIX_PACK_ROOT")
	if root == "" {
		t.Skip("run through TestFixPackContinuation")
	}
	scenario, build := os.Getenv("BOOTWRIGHT_FIX_PACK_CASE"), os.Getenv("BOOTWRIGHT_FIX_PACK_BUILD")
	if build != "baseline" && build != "candidate" {
		t.Fatal("unknown fix-pack worker build")
	}
	state := filepath.Join(root, "state")
	repository := testRepository(state)
	deps := testContextWiring(t, state)
	deps.Repository, deps.Workspace, deps.Trust = repository, repository, repository
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	deps.Controller.Lock = runtimeLock(lock)
	host := fixPackHost{root: root, scenario: scenario, baseline: build == "baseline"}
	deps.Lifecycle = lifecycleDependencies{
		Workspace: repository, Setup: repository, Selection: deps.Selection,
		Host: testLifecycleHost{}, Guard: testLifecycleGuard{}, Presenter: testLifecyclePresenter{},
		Executable:   lifecycle.Executable{Version: build, SHA256: strings.Repeat("c", 64)},
		Capabilities: capabilityResolver{{kind: artifactserver.Kind, implementation: artifactserver.Implementation, family: managedservice.Family, capability: artifactserver.New(host, systemClock{})}},
	}
	services := assembleServices(deps)
	apply := []string{"apply", "--context", fixPackContext, "--yes", "--parallelism", "1"}
	destroy := []string{"destroy", "--context", fixPackContext, "--yes", "--parallelism", "1"}

	if build == "baseline" {
		inputDir := filepath.Join(root, "input")
		if err := os.Mkdir(inputDir, 0700); err != nil {
			t.Fatal(err)
		}
		input := filepath.Join(inputDir, "input.yaml")
		content := syntheticEnvironment + "\n---\n" + serviceHost
		for i, name := range []string{"alpha", "bravo"} {
			content += fmt.Sprintf("\n---\napiVersion: bootwright.io/v1alpha1\nkind: ArtifactServer\nmetadata: {name: %s}\nspec:\n  management: managed\n  machineRef: service-host\n  bindAddress: 192.0.2.10\n  listeners: [{name: http, protocol: http, port: %d}]\n  image: {public: 'example.test/http@sha256:%s'}\n", name, 8080+i, strings.Repeat("a", 64))
		}
		fixPackWrite(t, input, []byte(content))
		contextRun(t, services, 0, "context", "init", "--name", fixPackContext, "-f", input)
		publishCompletedSetup(t, repository)
		want := 0
		if scenario == "failed-apply" {
			want = 1
		}
		contextRun(t, services, want, apply...)
		if scenario == "interrupted-destroy" {
			contextRun(t, services, 0, destroy...)
		}
		return
	}

	status, _ := contextRun(t, services, 0, "status", "--context", fixPackContext, "--output", "json")
	if !json.Valid([]byte(status)) {
		t.Fatalf("status did not return a JSON document: %s", status)
	}
	verb, want := apply, 0
	switch scenario {
	case "first-destroy", "interrupted-destroy":
		verb = destroy
	case "foreign-observation":
		fixPackWrite(t, filepath.Join(root, "bravo"), []byte("foreign"))
		want = 1
	}
	preview, _ := contextRun(t, services, 0, verb[0], "--context", fixPackContext, "--dry-run", "--output", "json")
	if !json.Valid([]byte(preview)) {
		t.Fatalf("%s preview did not return a JSON document: %s", verb[0], preview)
	}
	contextRun(t, services, want, verb...)
}

type fixPackHost struct {
	root, scenario string
	baseline       bool
}

func (h fixPackHost) Run(_ context.Context, run lifecycle.RunRequest) (lifecycle.RunResult, error) {
	request, err := artifactserver.DecodeRequest(run.Canonical)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	name := request.Identity.Service
	if name != "alpha" && name != "bravo" {
		return lifecycle.RunResult{}, fmt.Errorf("unexpected synthetic target %q", name)
	}
	path := filepath.Join(h.root, name)
	calls, err := os.OpenFile(filepath.Join(h.root, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	_, writeErr := fmt.Fprintln(calls, run.Operation, name)
	if err := errors.Join(writeErr, calls.Close()); err != nil {
		return lifecycle.RunResult{}, err
	}
	marker, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return lifecycle.RunResult{}, err
	}
	if len(marker) != 0 && string(marker) != run.Digest {
		return lifecycle.RunResult{}, diagnostics.NewFailure("engine.no-outcome", "synthetic target has foreign ownership", "")
	}
	present := len(marker) != 0
	outcome := reconciliation.OutcomeUnchanged
	switch run.Operation {
	case "apply":
		if h.baseline && name == "bravo" && h.scenario == "failed-apply" {
			return lifecycle.RunResult{}, diagnostics.NewFailure("runner.exited-before-load", "synthetic apply failed before mutation", "")
		}
		if err := os.WriteFile(path, []byte(run.Digest), 0600); err != nil {
			return lifecycle.RunResult{}, err
		}
		if h.baseline && name == "bravo" && slices.Contains([]string{"interrupted-apply", "foreign-observation"}, h.scenario) {
			os.Exit(fixPackCrash)
		}
		present, outcome = true, reconciliation.OutcomeChanged
	case "destroy":
		if err := os.Remove(path); err != nil {
			return lifecycle.RunResult{}, err
		}
		if h.baseline && name == "bravo" && h.scenario == "interrupted-destroy" {
			os.Exit(fixPackCrash)
		}
		present, outcome = false, reconciliation.OutcomeChanged
	case lifecycle.ObserveOperation:
	default:
		return lifecycle.RunResult{}, fmt.Errorf("unexpected synthetic operation %q", run.Operation)
	}

	evidence := artifactserver.Evidence{Request: adapterprotocol.Digest(run.Digest), Absent: !present, Postcondition: true, Listeners: []artifactserver.ListenerEvidence{}}
	if present {
		evidence.Unit, evidence.Container, evidence.ContentRoot, evidence.StartedAfterFiles = "active", adapterprotocol.NewImageText(request.Image), true, true
		for _, target := range request.ProbeTargets() {
			evidence.Listeners = append(evidence.Listeners, artifactserver.ListenerEvidence{
				Name: adapterprotocol.NewNameText(target.Name), Address: adapterprotocol.NewAddressText(target.Address), Port: target.Port, Protocol: artifactserver.ListenerProtocol(target.Protocol), Status: adapterprotocol.NewValueText("HTTP/1.1 200 OK"),
			})
		}
	}
	data, err := json.Marshal(evidence)
	return lifecycle.RunResult{Outcome: outcome, Evidence: data}, err
}

func fixPackWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func fixPackRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
