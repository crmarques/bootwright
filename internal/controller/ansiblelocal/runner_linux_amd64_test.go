//go:build linux && amd64

package ansiblelocal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// canonicalRecord encodes a record as the collection's canonical writer does:
// a struct's members in declaration order are re-encoded as a map's, sorted.
// No fixture holds a character Go escapes and Python does not.
const fixtureAck = "0123456789abcdef"

// provenStatus is the supervisor's status for a sweep that proved its tree
// ended (controller_supervisor.py PROVEN).
const provenStatus = 123

func canonicalRecord(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var generic any
	if err := decoder.Decode(&generic); err != nil {
		return nil, err
	}
	if record, ok := generic.(map[string]any); ok {
		switch record["phase"] {
		case "loaded", "prepared", "continue":
			record["ack"] = fixtureAck
		}
	}
	return json.Marshal(generic)
}

func TestRunnerProtocolChild(t *testing.T) {
	if len(os.Args) < 2 || !strings.HasPrefix(os.Args[len(os.Args)-1], "controller-child-") {
		return
	}
	mode := strings.TrimPrefix(os.Args[len(os.Args)-1], "controller-child-")
	output, input := os.NewFile(3, "result"), bufio.NewReader(os.NewFile(4, "authorization"))
	// A stopped child ends as a supervisor whose sweep proved its tree ended:
	// it has no descendant left to sweep. The runner closes the
	// acknowledgement channel as it signals, so a child refused its
	// acknowledgement first waits for that signal.
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGTERM)
	emit := func(value any, acknowledge bool) {
		data, _ := canonicalRecord(value)
		_, _ = output.Write(append(data, '\n'))
		if acknowledge {
			line, _ := input.ReadString('\n')
			if line != "proceed "+fixtureAck+"\n" {
				select {
				case <-stopped:
					os.Exit(provenStatus)
				case <-time.After(500 * time.Millisecond):
					os.Exit(19)
				}
			}
		}
	}
	sha := strings.Repeat("a", 64)
	completed := map[string]any{"phase": "completed", "outcome": "unchanged", "evidence": map[string]any{"request": sha, "tools": []map[string]string{fixtureEvidence}, "postcondition": true}}
	if mode == "isolated" || mode == "authorized" || mode == "retaining" {
		stoppedChild(mode, emit, output)
	}
	go func() {
		<-stopped
		os.Exit(provenStatus)
	}()
	if mode == "hang" {
		// Completes the load handshake, then waits. Nothing but a reaped
		// process group ends this child.
		emit(map[string]any{"phase": "loaded"}, true)
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	if mode == "leak" {
		emit(map[string]any{"phase": "loaded"}, true)
		emit(map[string]any{"phase": "prepared", "preparation": map[string]any{"addedSources": []string{fixtureTool.Source.ID}}}, true)
		emit(map[string]any{"phase": "continue"}, true)
		emit(completed, false)
		// A descendant inherits the result channel and outlives this process,
		// so the channel never reaches end of file on its own.
		descendant := exec.Command("/bin/sleep", "3")
		descendant.ExtraFiles = []*os.File{output}
		_ = descendant.Start()
		os.Exit(0)
	}
	emit(map[string]any{"phase": "loaded"}, true)
	if mode == "refused" {
		_, _ = output.Write([]byte("not a record\n"))
		// Only a closed authorization channel answers this wait.
		_, _ = input.ReadString('\n')
		os.Exit(19)
	}
	if strings.HasPrefix(mode, "unreleased") {
		emit(map[string]any{"phase": "prepared", "preparation": map[string]any{"addedSources": []string{"tool-oc"}}}, true)
		if mode != "unreleased-before-continue" {
			emit(map[string]any{"phase": "continue"}, true)
		}
		records := []string{`{"phase":"refused","reason":"` + os.Getenv("BOOTWRIGHT_TEST_REASON") + `"}`}
		if strings.HasPrefix(mode, "unreleased-after-completed") {
			completed, _ := json.Marshal(map[string]any{"phase": "completed", "outcome": "changed", "evidence": map[string]any{"request": sha, "tools": []map[string]string{{"source": "tool-oc", "sha256": strings.Repeat("d", 64), "files": strings.Repeat("e", 64)}}, "postcondition": true}})
			records = append([]string{string(completed)}, records...)
		}
		if mode == "unreleased-after-exit" || mode == "unreleased-after-completed-exit-first" {
			// A descendant writes the records after this process has exited,
			// so the runner reads the failed exit first.
			descendant := exec.Command("/bin/sh", append([]string{"-c", `sleep 0.3; printf '%s\n' "$@" >&3`, "sh"}, records...)...)
			descendant.ExtraFiles = []*os.File{output}
			_ = descendant.Start()
		} else {
			_, _ = output.Write([]byte(strings.Join(records, "\n") + "\n"))
		}
		if mode == "unreleased-after-completed" {
			os.Exit(0)
		}
		os.Exit(2)
	}
	if mode == "mixed" {
		emit(map[string]any{"phase": "continue", "evidence": map[string]bool{}}, false)
		os.Exit(0)
	}
	emit(map[string]any{"phase": "prepared", "preparation": map[string]any{"addedSources": []string{fixtureTool.Source.ID}}}, true)
	fmt.Fprintln(os.Stderr, "private-child-diagnostic")
	emit(map[string]any{"phase": "continue"}, true)
	emit(completed, false)
	os.Exit(0)
}

// fixtureTool is the one tool a fixture request publishes, and
// fixtureEvidence what the role reports for it.
var (
	fixtureTool     = prerequisites.ToolDefinition{Kind: "kubectl", Version: "1.33.0", Source: prerequisites.DependencySource{ID: "tool-kubectl", URL: "https://dl.example.test/kubectl", SHA256: strings.Repeat("d", 64), Bytes: 1}}
	fixtureEvidence = map[string]string{"source": "tool-kubectl", "sha256": strings.Repeat("d", 64), "files": strings.Repeat("e", 64)}
)

// treeOf is the staged tree a fixture runs from: the request's own bundle.
func treeOf(request capabilityRequest) stagedTree {
	return stagedTree{Path: request.PublicationBundle.Path}
}

func runnerFixture(t *testing.T, mode string) (prerequisites.PythonLaunch, capabilityRequest, processBoundary) {
	t.Helper()
	bundle := t.TempDir()
	if err := os.Mkdir(filepath.Join(bundle, "automation"), 0700); err != nil {
		t.Fatal(err)
	}
	launch := prerequisites.PythonLaunch{Program: "/runtime/bin/python", Shim: "/runtime/bootwright-python", Arguments: []string{"-I", "-B"}, Directory: "/runtime", Environment: []string{"LANG=C.UTF-8"}}
	request := capabilityRequest{Version: requestVersion, Identity: strings.Repeat("a", 64), PublicationBundle: bundleLocation{Path: bundle, Writable: true}, Tools: []prerequisites.ToolDefinition{fixtureTool}}
	boundary := processBoundary{owner: os.Geteuid(), jobParent: t.TempDir(), scratchParent: t.TempDir(), command: func(path string, arguments ...string) *exec.Cmd {
		// -u belongs to the boundary: without it the child holds its output
		// back until it exits, and nothing can be followed while it runs.
		if path != launch.Program || !strings.Contains(strings.Join(arguments, "\x00"), "-u\x00-I\x00-B\x00-c") || slices.Contains(arguments, "-S") {
			t.Fatal("qualified isolated Python boundary changed")
		}
		return exec.Command(os.Args[0], "-test.run=^TestRunnerProtocolChild$", "--", "controller-child-"+mode)
	}}
	return launch, request, boundary
}

func TestRunnerDrainsCompletionAfterChildExit(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	published := false
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error {
		published = true
		return nil
	}, nil, nil, boundary)
	if err != nil || result.Outcome != "unchanged" || !published {
		t.Fatalf("completion lost: %s %v", result.Outcome, err)
	}
	entries, err := os.ReadDir(boundary.jobParent)
	if err != nil || len(entries) != 1 || entries[0].Name() != jobsLockName {
		t.Fatalf("invocation files retained beside the jobs lock: %v", entries)
	}
}

// Every protocol phase names the work Ansible is about to do, so each tool
// transfer is visible instead of one silent action.
func TestRunnerReportsProtocolPhasesAsProgress(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var details []string
	progress := func(event prerequisites.ProgressEvent) { details = append(details, event.Status+": "+event.Detail) }
	if _, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, progress, nil, boundary); err != nil {
		t.Fatal(err)
	}
	if want := []string{"running: starting the private Ansible runtime", "running: preparing the target clients", "running: installing kubectl 1.33.0"}; !slices.Equal(details, want) {
		t.Fatalf("progress = %q, want %q", details, want)
	}
}

// The role announces exactly the sources it is about to add, and the stage
// receives them before any tool is installed.
func TestRunnerPublishesTheAddedSourcesBeforeAnyTool(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var published []string
	result, err := runProcess(ctx, launch, treeOf(request), request, func(_ context.Context, sources []string) error {
		published = sources
		return nil
	}, nil, nil, boundary)
	if err != nil || result.Outcome != "unchanged" || !slices.Equal(published, []string{"tool-kubectl"}) {
		t.Fatalf("run = %s (%v) after publishing %v", result.Outcome, err, published)
	}
}

func TestRunnerRefusesCancellationAtDurablePreparation(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { cancel(); return nil }, nil, nil, boundary)
	if !errors.Is(err, context.Canceled) || result.Outcome != "failed" || string(result.Evidence) != `{"intentRecorded":true,"postcondition":false}` {
		t.Fatalf("cancellation lost durable intent: %s %s %v", result.Outcome, result.Evidence, err)
	}
}

func TestRunnerSanitizesInvalidProtocol(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "mixed")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error {
		t.Error("invalid phase published intent")
		return nil
	}, nil, nil, boundary)
	if err == nil || result.Outcome != "failed" || strings.Contains(err.Error(), "private-child-diagnostic") {
		t.Fatalf("invalid protocol accepted: %s %v", result.Outcome, err)
	}
}

// Cancellation must reap the adapter's process group: durable intent alone is
// not installation in progress.
func TestRunnerReapsAnUnauthorizedChildOnCancellation(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "hang")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel only after the child is past its handshake, so the closed
	// authorization pipe cannot end it instead of the reap.
	go func() { time.Sleep(500 * time.Millisecond); cancel() }()
	started := time.Now()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("unauthorized child was not reaped: took %s", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v (outcome %s)", err, result.Outcome)
	}
}

// A refused record ends the protocol at once: the closed authorization channel
// fails an adapter waiting on it instead of leaving it to the ten-minute
// deadline.
func TestAProtocolRefusalReleasesAWaitingAdapter(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "refused")
	boundary.authorizedDrain, boundary.completedDrain = 200*time.Millisecond, 200*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
	if elapsed := time.Since(started); ctx.Err() != nil || elapsed > 5*time.Second {
		t.Fatalf("the refused adapter waited %s for an acknowledgement (%v)", elapsed, err)
	}
	if err == nil || result.Outcome != "failed" {
		t.Fatalf("a refused record left the run %s (%v), want failed", result.Outcome, err)
	}
}

// An adapter that refuses an unstamped oc names the refusal before it fails, so
// the operator is told of the release-stamp check rather than to restore the
// source a rerun reuses. It is named whichever of the record and the failed
// exit the runner reads first, and only for a request that installs the client. Out of
// its place, before that client's continue or after completed, the record is
// refused like any other, again whichever the runner reads first.
func TestAnUnstampedClientRefusalNamesTheReleaseStampCheck(t *testing.T) {
	for _, check := range []struct {
		name, mode, reason, kind string
		named                    bool
		message                  string
	}{
		{"record first", "unreleased", "release-stamp", "openshift-clients", true, ""},
		{"exit first", "unreleased-after-exit", "release-stamp", "openshift-clients", true, ""},
		{"another reason", "unreleased", "source integrity", "openshift-clients", false, "the Ansible capability protocol was invalid"},
		{"another tool", "unreleased", "release-stamp", "helm", false, "the Ansible capability protocol was invalid"},
		{"before the client's continue", "unreleased-before-continue", "release-stamp", "openshift-clients", false, "the Ansible capability protocol was invalid"},
		{"after completed", "unreleased-after-completed", "release-stamp", "openshift-clients", false, "the Ansible capability protocol was invalid"},
		{"after completed, exit first", "unreleased-after-completed-exit-first", "release-stamp", "openshift-clients", false, "the Ansible capability protocol was invalid"},
	} {
		t.Run(check.name, func(t *testing.T) {
			launch, request, boundary := runnerFixture(t, check.mode)
			boundary.completedDrain, boundary.authorizedDrain = 5*time.Second, 5*time.Second
			launch.Environment = append(launch.Environment, "BOOTWRIGHT_TEST_REASON="+check.reason)
			request.Tools = []prerequisites.ToolDefinition{{Kind: check.kind, Version: "4.21.15", Source: prerequisites.DependencySource{ID: "tool-oc", SHA256: strings.Repeat("d", 64), Bytes: 1}}}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
			// Before its continue is acknowledged the adapter installs no
			// client, so the run is failed; after it, unknown.
			found, want := diagnostics.Of(err), "unknown"
			if check.mode == "unreleased-before-continue" {
				want = "failed"
			}
			if len(found) != 1 || result.Outcome != want {
				t.Fatalf("the refused client left the run %s (%v), want %s", result.Outcome, err, want)
			}
			named := found[0].Code == "controller.install" && found[0].Message == "the oc of OpenShift client release 4.21.15 does not name its frozen release" &&
				strings.Contains(found[0].Remediation, "passes the release-stamp check")
			if named != check.named {
				t.Fatalf("diagnostic %+v, want the release-stamp refusal: %v", found[0], check.named)
			}
			if check.message != "" && found[0].Message != check.message {
				t.Fatalf("diagnostic %+v, want %q", found[0], check.message)
			}
		})
	}
}

// A record the adapter wrote before its failed exit may be read after it. The
// runner judges it as if it had read it first, so a record it refuses or cannot
// read fails the run as a protocol breach whichever it reads first. One read
// first holds the adapter until the refusal closes its acknowledgement channel;
// one read after is written by a descendant once the adapter is reaped. Records
// it accepts after the exit leave that failure and move the protocol on, so a
// completed is judged after its loaded, prepared or continue, but nothing is
// published, authorized or reported for them: the preparation report follows
// only a loaded read before the exit, intent only a prepared read before it,
// and no continue read after it reports the installation it authorizes.
// The drain's close of a channel a descendant holds is the runner's own read
// and no record, so it leaves the failed exit too.
func TestARecordReadAfterTheFailedExitIsJudgedAsIfReadFirst(t *testing.T) {
	const handoff = `printf '{"ack":"0123456789abcdef","phase":"loaded"}\n' >&3; read -r reply <&4; `
	acknowledged := func(record string) string {
		return `printf '` + record + `' >&3; read -r reply <&4; `
	}
	readFirst := func(records string) string {
		return handoff + `printf '` + records + `' >&3; read -r reply <&4; exit 2`
	}
	// The writer waits for the adapter's exit, not its reap: the runner keeps
	// an adapter that exited on its own unreaped until its records are read.
	afterTheExit := func(records string) string {
		return `adapter=$$; (exec >/dev/null 2>&1 4<&-; while read -r _ _ state _ < "/proc/$adapter/stat" && [ "$state" != Z ]; do sleep 0.01; done; sleep 0.05; printf '` + records + `' >&3) & exec 3>&- 4<&-; exit 2`
	}
	readAfter := func(records string) string { return handoff + afterTheExit(records) }
	record := func(value any) string {
		data, err := canonicalRecord(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(data) + `\n`
	}
	sha := strings.Repeat("a", 64)
	prepared := record(map[string]any{"phase": "prepared", "preparation": map[string]any{"addedSources": []string{fixtureTool.Source.ID}}})
	completed := record(map[string]any{"phase": "completed", "outcome": "changed", "evidence": map[string]any{"request": sha, "tools": []map[string]string{fixtureEvidence}, "postcondition": true}})
	const (
		malformed  = `not a record\n`
		misplaced  = `{"phase":"refused","reason":"release-stamp"}\n`
		incomplete = "the Ansible structured result was incomplete"
		invalid    = "the Ansible capability protocol was invalid"
		failedExit = "Ansible did not complete the authorized dependency operation"
	)
	for _, check := range []struct {
		name, script, code, message string
		drain                       time.Duration
		request                     func(*capabilityRequest)
		released, published         bool
	}{
		{"a malformed record read first", readFirst(malformed), "controller.unknown", incomplete, 5 * time.Second, nil, true, false},
		{"a malformed record read after the exit", readAfter(malformed), "controller.unknown", incomplete, 5 * time.Second, nil, true, false},
		{"a record out of its place read first", readFirst(misplaced), "controller.unknown", invalid, 5 * time.Second, nil, true, false},
		{"a record out of its place read after the exit", readAfter(misplaced), "controller.unknown", invalid, 5 * time.Second, nil, true, false},
		{"valid records read after the exit", readAfter(prepared + `{"ack":"13579bdf2468ace0","phase":"continue"}\n` + completed), "controller.install", failedExit, 5 * time.Second, nil, true, false},
		{"a loaded record read after the exit", afterTheExit(`{"ack":"0123456789abcdef","phase":"loaded"}\n` + prepared + `{"ack":"13579bdf2468ace0","phase":"continue"}\n` + completed), "controller.install", failedExit, 5 * time.Second, nil, false, false},
		{"a continue record read after the exit", handoff + acknowledged(prepared) + afterTheExit(`{"ack":"13579bdf2468ace0","phase":"continue"}\n`+completed), "controller.install", failedExit, 5 * time.Second, nil, true, true},
		{"a channel the drain closes after the exit", handoff + `(exec >/dev/null 2>&1 4<&-; sleep 5) & exit 2`, "controller.install", failedExit, 200 * time.Millisecond, nil, true, false},
	} {
		t.Run(check.name, func(t *testing.T) {
			launch, request, boundary := runnerFixture(t, "unused")
			if check.request != nil {
				check.request(&request)
			}
			boundary.completedDrain, boundary.authorizedDrain = check.drain, check.drain
			boundary.command = func(string, ...string) *exec.Cmd { return exec.Command("/bin/sh", "-c", check.script) }
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			published := false
			var details []string
			result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error {
				published = true
				return nil
			}, func(event prerequisites.ProgressEvent) { details = append(details, event.Detail) }, nil, boundary)
			if ctx.Err() != nil {
				t.Fatalf("the adapter ran until the deadline (%v)", err)
			}
			found := diagnostics.Of(err)
			if len(found) != 1 || found[0].Code != check.code || found[0].Message != check.message {
				t.Fatalf("the run reported %+v (%v), want %s %q", found, err, check.code, check.message)
			}
			// A record read after the exit is never acknowledged, so it
			// authorizes no effect and the run records failed.
			outcome := "failed"
			if result.Outcome != outcome || published != check.published {
				t.Fatalf("the run left %s with intent published %v, want %s with %v", result.Outcome, published, outcome, check.published)
			}
			progress := []string{"starting the private Ansible runtime"}
			if check.released {
				progress = append(progress, "preparing the target clients")
			}
			if !slices.Equal(details, progress) {
				t.Fatalf("the run reported %q, want %q", details, progress)
			}
		})
	}
}

// A record the collection's canonical writer never emits, such as one spaced
// after its colon, breaks the protocol: the run fails controller.unknown and
// nothing is released for it.
func TestAControllerRunEndsUnknownOnANonCanonicalRecord(t *testing.T) {
	result, found := scriptedRun(t, `printf '{"phase": "loaded"}\n' >&3; read -r reply <&4; exit 2`, nil)
	if len(found) != 1 || found[0].Code != "controller.unknown" || found[0].Message != "the Ansible structured result was incomplete" {
		t.Fatalf("a non-canonical record reported %+v", found)
	}
	if result.Outcome != "failed" {
		t.Fatalf("a non-canonical record left the run %s", result.Outcome)
	}
}

// A run canceled while Go judges loaded never acknowledges it: the adapter
// reads its closed channel instead of proceed, the run ends canceled with an
// unknown outcome, and, since nothing native was authorized, the adapter's
// group is killed. The reader writes the record from a session of its own, so
// the group kill cannot end it before it records what it read.
func TestACanceledControllerRunNeverAcknowledges(t *testing.T) {
	directory := t.TempDir()
	reply, descendant := filepath.Join(directory, "reply"), filepath.Join(directory, "descendant")
	script := `sleep 30 </dev/null >/dev/null 2>&1 3>&- 4<&- & cat "/proc/$!/stat" > '` + descendant + `'; ` +
		`setsid sh -c 'printf "{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\n" >&3; exec 3>&-; ` +
		`if read -r line <&4; then printf "%s" "$line"; else printf EOF; fi > "$0.partial"; mv "$0.partial" "$0"' '` + reply + `' </dev/null >/dev/null 2>&1 & ` +
		`exec 3>&- 4<&-; trap 'exit ` + strconv.Itoa(provenStatus) + `' TERM; wait`
	launch, request, boundary := runnerFixture(t, "unused")
	boundary.completedDrain, boundary.authorizedDrain = 2*time.Second, 2*time.Second
	boundary.command = func(string, ...string) *exec.Cmd { return exec.Command("/bin/sh", "-c", script) }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	loaded := func(event prerequisites.ProgressEvent) {
		if event.Detail == "preparing the target clients" {
			cancel()
		}
	}
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, loaded, nil, boundary)
	if !errors.Is(err, context.Canceled) || result.Outcome != "unknown" {
		t.Fatalf("the canceled run left %s (%v), want unknown and canceled", result.Outcome, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		read, err := os.ReadFile(reply)
		if err == nil {
			if string(read) != "EOF" {
				t.Fatalf("the adapter read %q after the run was canceled, want its channel closed", read)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the adapter's reader recorded nothing: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	recorded, err := os.ReadFile(descendant)
	if err != nil {
		t.Fatal(err)
	}
	identity := fixtureProcess(t, recorded)
	deadline = time.Now().Add(5 * time.Second)
	for {
		current, err := os.ReadFile("/proc/" + identity[0] + "/stat")
		if fixtureGone(err) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		process := fixtureProcess(t, current)
		if process[2] != identity[2] || process[1] == "Z" || process[1] == "X" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the adapter's descendant %s remained runnable after cancellation", identity[0])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// fixtureGone reports a process record that no longer exists. A process reaped
// after its record was opened fails the read with ESRCH rather than ENOENT
// (proc_single_show in the kernel's fs/proc/base.c).
func fixtureGone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// A process reaped while its record is read is gone, not a failed probe; any
// other read failure stays one.
func TestAFixtureProcessReapedDuringItsReadIsGone(t *testing.T) {
	for _, check := range []struct {
		err  error
		gone bool
	}{
		{&os.PathError{Op: "open", Path: "/proc/1/stat", Err: syscall.ENOENT}, true},
		{&os.PathError{Op: "read", Path: "/proc/1/stat", Err: syscall.ESRCH}, true},
		{&os.PathError{Op: "read", Path: "/proc/1/stat", Err: syscall.EACCES}, false},
		{nil, false},
	} {
		if gone := fixtureGone(check.err); gone != check.gone {
			t.Errorf("a record read failing with %v is gone %t, want %t", check.err, gone, check.gone)
		}
	}
}

// A killed orphan may remain a zombie until its adopter reaps it. Match its
// start-time as well as its PID so a later process cannot prolong this check.
func fixtureProcess(t *testing.T, stat []byte) [3]string {
	t.Helper()
	pid, _, ok := strings.Cut(string(stat), " (")
	end := bytes.LastIndexByte(stat, ')')
	fields := strings.Fields(string(stat[end+1:]))
	if !ok || end < 0 || len(fields) < 20 {
		t.Fatalf("invalid fixture process record: %q", stat)
	}
	return [3]string{pid, fields[0], fields[19]}
}

// Tool staging must not land in the ambient temporary directory: the child
// gets private durable scratch that is removed when the run ends.
func TestRunnerStagesInPrivateDurableScratch(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	parent := boundary.scratchParent
	var child *exec.Cmd
	inner := boundary.command
	boundary.command = func(path string, arguments ...string) *exec.Cmd {
		child = inner(path, arguments...)
		return child
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary); err != nil {
		t.Fatal(err)
	}
	var scratch string
	for _, entry := range child.Env {
		if strings.HasPrefix(entry, "TMPDIR=") {
			scratch = strings.TrimPrefix(entry, "TMPDIR=")
		}
	}
	if scratch == "" || filepath.Dir(scratch) != parent {
		t.Fatalf("child TMPDIR = %q, want a directory under %q", scratch, parent)
	}
	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Fatalf("staging scratch survived the run: %v", err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging parent retained %v (%v)", entries, err)
	}
}

func clientTools(sizes ...int64) []prerequisites.ToolDefinition {
	tools := make([]prerequisites.ToolDefinition, 0, len(sizes))
	for index, size := range sizes {
		tools = append(tools, prerequisites.ToolDefinition{Kind: "kubectl", Source: prerequisites.DependencySource{ID: "tool-" + strconv.Itoa(index), Bytes: size}})
	}
	return tools
}

// A run's deadline is its base plus each tool's acquisition deadline, and a
// closure past the ceiling is refused before Ansible starts.
func TestAClientStageDeadlineIsDerivedFromItsSources(t *testing.T) {
	for name, check := range map[string]struct {
		tools   []prerequisites.ToolDefinition
		want    time.Duration
		refused bool
	}{
		"no tools":         {nil, runTimeout, false},
		"two tools":        {clientTools(1, 44_433_552), runTimeout + 121*time.Second + 205*time.Second, false},
		"past the ceiling": {clientTools(1<<30, 1<<30, 1<<30, 1<<30), clientStageCeiling, true},
	} {
		request := capabilityRequest{Tools: check.tools}
		if got := runDeadline(request); got != check.want {
			t.Errorf("%s: runDeadline = %s, want %s", name, got, check.want)
		}
		if err := requireClientStageCeiling(request); (err != nil) != check.refused {
			t.Errorf("%s: the ceiling check returned %v, want refused %v", name, err, check.refused)
		}
	}
	if runTimeout != 600*time.Second || clientStageCeiling != 7_200*time.Second {
		t.Fatalf("runTimeout %s and clientStageCeiling %s changed; the exact seconds above assume 10 minutes and 2 hours", runTimeout, clientStageCeiling)
	}
}

// Four 1 GiB clients need 600 + 4 x 2,168 = 9,272 seconds, past the 7,200 the
// ceiling allows, so the run refuses before a single invocation file exists.
func TestAClientClosureBeyondTheCeilingRefusesBeforeAnsibleStarts(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	request.Tools = clientTools(1<<30, 1<<30, 1<<30, 1<<30)
	var called []string
	boundary.command = func(path string, arguments ...string) *exec.Cmd {
		called = append(called, path)
		return exec.Command("/bin/false")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
	var classified *diagnostics.Failure
	if !errors.As(err, &classified) || len(classified.Diagnostics) != 1 || classified.Diagnostics[0].Code != "controller.unsupported" || result.Outcome != "failed" {
		t.Fatalf("a closure past the ceiling ran: %s %v", result.Outcome, err)
	}
	if want := "the selected target clients total 4294967296 bytes, whose acquisition deadlines exceed the controller stage's 2-hour ceiling"; classified.Diagnostics[0].Message != want {
		t.Fatalf("refusal = %q, want %q", classified.Diagnostics[0].Message, want)
	}
	if len(called) != 0 {
		t.Fatalf("Ansible was started for a refused closure: %v", called)
	}
	for _, parent := range []string{boundary.jobParent, boundary.scratchParent} {
		if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
			t.Fatalf("%s holds %v (%v) after a refusal", parent, entries, err)
		}
	}
}

func TestStagingCapacityRefusesBeforeEffects(t *testing.T) {
	scratch := t.TempDir()
	if err := requireScratchCapacity(scratch, capabilityRequest{}); err != nil {
		t.Fatalf("an empty closure was refused: %v", err)
	}
	small := capabilityRequest{Tools: []prerequisites.ToolDefinition{{Source: prerequisites.DependencySource{Bytes: 1}}}}
	if err := requireScratchCapacity(scratch, small); err != nil {
		t.Fatalf("a one-byte closure was refused: %v", err)
	}
	huge := capabilityRequest{Tools: []prerequisites.ToolDefinition{{Source: prerequisites.DependencySource{Bytes: 1 << 60}}}}
	if err := requireScratchCapacity(scratch, huge); err == nil {
		t.Fatal("a closure larger than the filesystem was accepted")
	}
}

// A leaked descendant keeps the result channel open after Ansible exits. The
// run must still end on its own bound instead of waiting for that descendant.
func TestRunnerBoundsDrainWhenDescendantRetainsResultChannel(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "leak")
	boundary.authorizedDrain, boundary.completedDrain = 200*time.Millisecond, 200*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	started := time.Now()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
	elapsed := time.Since(started)
	if ctx.Err() != nil {
		t.Fatal("run outlived its own drain bound and hit the test deadline")
	}
	var classified *diagnostics.Failure
	if !errors.As(err, &classified) || len(classified.Diagnostics) == 0 || !strings.Contains(classified.Diagnostics[0].Message, "retained the result channel") {
		t.Fatalf("retained channel was not reported: %s %v", result.Outcome, err)
	}
	// Every acknowledgement was delivered, so the leaked channel leaves the
	// installation unproved.
	if result.Outcome != "unknown" {
		t.Fatalf("retained channel claimed a proved outcome: %s", result.Outcome)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("drain bound was not applied: %s", elapsed)
	}
}

// The controller stage runs as one lifecycle block, so what its Ansible prints
// belongs to that block's attempt. A run given no retention discards it rather
// than letting it reach the operator's terminal.
func TestRunnerRetainsWhatAnsiblePrintsWhenGivenSomewhereToPutIt(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var retained strings.Builder
	result, err := runProcess(ctx, launch, treeOf(request), request,
		func(context.Context, []string) error { return nil }, nil, &retained, boundary)
	if err != nil || result.Outcome != "unchanged" {
		t.Fatalf("run = %s (%v)", result.Outcome, err)
	}
	if !strings.Contains(retained.String(), "private-child-diagnostic") {
		t.Fatalf("retained = %q, want what the run printed", retained.String())
	}
}

// stoppedChild is an adapter that cancellation or its own descendants stop.
// isolated starts a worker in a session of its own after its loaded record,
// as an Ansible worker is, and on termination ends it as the supervisor's
// handler does. retaining completes, closes its result channel and leaves a descendant in a session of
// its own holding its output.
func stoppedChild(mode string, emit func(any, bool), output *os.File) {
	terminated := make(chan os.Signal, 1)
	signal.Notify(terminated, syscall.SIGTERM)
	sha := strings.Repeat("a", 64)
	emit(map[string]any{"phase": "loaded"}, true)
	switch mode {
	case "isolated":
		worker := exec.Command("/bin/sh", "-c", `sleep 1.5; echo alive > "$BOOTWRIGHT_TEST_TRANSACTION"`)
		worker.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if worker.Start() != nil {
			os.Exit(20)
		}
		_ = os.WriteFile(os.Getenv("BOOTWRIGHT_TEST_WORKER"), []byte(strconv.Itoa(worker.Process.Pid)), 0600)
		<-terminated
		_ = worker.Process.Kill()
		_ = worker.Wait()
		os.Exit(provenStatus)
	}
	emit(map[string]any{"phase": "prepared", "preparation": map[string]any{"addedSources": []string{fixtureTool.Source.ID}}}, true)
	emit(map[string]any{"phase": "continue"}, true)
	emit(map[string]any{"phase": "completed", "outcome": "unchanged", "evidence": map[string]any{"request": sha, "tools": []map[string]string{fixtureEvidence}, "postcondition": true}}, false)
	_ = output.Close()
	holder := exec.Command("/bin/sleep", "5")
	holder.Stdout = os.Stdout
	holder.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if holder.Start() != nil {
		os.Exit(20)
	}
	_ = os.WriteFile(os.Getenv("BOOTWRIGHT_TEST_WORKER"), []byte(strconv.Itoa(holder.Process.Pid)), 0600)
	os.Exit(0)
}

// recordedProcess is the process ID a fixture recorded in path, or zero.
func recordedProcess(path string) int {
	recorded, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(string(recorded))
	return pid
}

// An adapter that answers the acknowledgement channel by closing it lets no
// acknowledgement through, so nothing was authorized, and the outcome is its
// exit's whichever of the two the runner reads first: a failed exit stays the
// failed exit. Read first, the record meets a channel no process holds; read
// after, a descendant that holds only the result channel writes it once the
// adapter has exited.
func TestAnAcknowledgementAfterAFailedExitKeepsThatExit(t *testing.T) {
	for _, check := range []struct{ name, script string }{
		{"record first", `exec 4<&-; printf '{"ack":"0123456789abcdef","phase":"loaded"}\n' >&3; sleep 0.3; exit 3`},
		{"exit first", `exec 4<&-; /bin/sh -c 'sleep 0.3; printf "%s\n" "$0" >&3' '{"ack":"0123456789abcdef","phase":"loaded"}' </dev/null >/dev/null 2>&1 & exit 3`},
	} {
		t.Run(check.name, func(t *testing.T) {
			result, found := scriptedRun(t, check.script, nil)
			if len(found) != 1 || found[0].Code != "controller.install" || found[0].Message != "Ansible did not complete the authorized dependency operation" {
				t.Fatalf("an acknowledgement nothing could receive reported %+v", found)
			}
			if result.Outcome != "failed" {
				t.Fatalf("an acknowledgement nothing could receive left the run %s", result.Outcome)
			}
		})
	}
}

// A continue record whose acknowledgement no adapter process could receive
// authorizes no installation: the run, whose preparation was already
// published, records failed rather than an unknown installation, whichever of
// the record and the failed exit the runner reads first.
func TestAnUndeliveredContinueAcknowledgementAuthorizesNoInstallation(t *testing.T) {
	prepared, err := canonicalRecord(map[string]any{"phase": "prepared", "preparation": map[string]any{"addedSources": []string{fixtureTool.Source.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	handoff := `printf '{"ack":"0123456789abcdef","phase":"loaded"}\n' >&3; read -r reply <&4; printf '%s\n' '` + string(prepared) + `' >&3; read -r reply <&4; exec 4<&-; `
	for _, check := range []struct{ name, script string }{
		{"record first", handoff + `printf '{"ack":"13579bdf2468ace0","phase":"continue"}\n' >&3; sleep 0.3; exit 3`},
		{"exit first", handoff + `/bin/sh -c 'sleep 0.3; printf "%s\n" "$0" >&3' '{"ack":"13579bdf2468ace0","phase":"continue"}' </dev/null >/dev/null 2>&1 & exit 3`},
	} {
		t.Run(check.name, func(t *testing.T) {
			result, found := scriptedRun(t, check.script, nil)
			if len(found) != 1 || found[0].Code != "controller.install" || found[0].Message != "Ansible did not complete the authorized dependency operation" {
				t.Fatalf("an undelivered continue acknowledgement reported %+v", found)
			}
			if result.Outcome != "failed" {
				t.Fatalf("an undelivered continue acknowledgement left the run %s, want failed", result.Outcome)
			}
		})
	}
}

// Cancellation signals the supervisor, which ends every descendant, including a worker in a session of
// its own that a group kill never reaches.
func TestCancellingAControllerRunEndsItsSessionIsolatedWorker(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "isolated")
	boundary.completedDrain, boundary.authorizedDrain = 200*time.Millisecond, 200*time.Millisecond
	directory := t.TempDir()
	marker, worker := filepath.Join(directory, "transaction"), filepath.Join(directory, "worker")
	launch.Environment = append(launch.Environment, "BOOTWRIGHT_TEST_TRANSACTION="+marker, "BOOTWRIGHT_TEST_WORKER="+worker)
	t.Cleanup(func() {
		if pid := recordedProcess(worker); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var canceled time.Time
	// Cancel 300 ms in, and never before the worker runs.
	go func() {
		time.Sleep(300 * time.Millisecond)
		for deadline := time.Now().Add(5 * time.Second); recordedProcess(worker) == 0 && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		canceled = time.Now()
		cancel()
	}()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
	if elapsed := time.Since(canceled); elapsed > 2*time.Second {
		t.Fatalf("the canceled run returned after %s", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("the canceled run reported %s (%v)", result.Outcome, err)
	}
	pid := recordedProcess(worker)
	if pid == 0 {
		t.Fatal("the adapter started no worker")
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the session-isolated worker outlived the canceled run")
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the session-isolated worker %d still runs: %v", pid, err)
	}
}

// A descendant in a session of its own that still holds Ansible's output after
// it exits is cut at the drain: the run returns at its bound, and the
// completed record it read is no result.
func TestARunReturnsAtItsDrainWhenADescendantHoldsItsOutput(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "retaining")
	boundary.completedDrain, boundary.authorizedDrain = 200*time.Millisecond, 200*time.Millisecond
	holder := filepath.Join(t.TempDir(), "holder")
	launch.Environment = append(launch.Environment, "BOOTWRIGHT_TEST_WORKER="+holder)
	t.Cleanup(func() {
		if pid := recordedProcess(holder); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	result, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("the run waited %s on a descendant holding its output", elapsed)
	}
	found := diagnostics.Of(err)
	if len(found) != 1 || found[0].Code != "controller.unknown" || found[0].Message != "Ansible descendants retained its output after it exited" {
		t.Fatalf("retained output reported %+v (%v)", found, err)
	}
	// Its tool was authorized, so the installation is unproved.
	if result.Outcome != "unknown" {
		t.Fatalf("retained output left the run %s", result.Outcome)
	}
	if recordedProcess(holder) == 0 {
		t.Fatal("the adapter left no descendant holding its output")
	}
}
