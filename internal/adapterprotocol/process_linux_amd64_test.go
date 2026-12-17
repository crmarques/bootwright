//go:build linux && amd64

package adapterprotocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestEntrypointRefusesAnInterpreterThatIsNotTheIsolatedVenvEvenWhenAssertsAreStripped(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	marker := filepath.Join(t.TempDir(), "ran")
	target := filepath.Join(t.TempDir(), "target.py")
	if err := os.WriteFile(target, []byte("open("+strconv.Quote(marker)+", 'w').close()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{{"-I", "-B"}, {"-O", "-I", "-B"}, {"-OO", "-I", "-B"}} {
		_ = os.Remove(marker)
		output, err := exec.Command(python, append(flags, "-c", entrypoint, target)...).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Fatalf("python3 %v: want exit 2, got %v\n%s", flags, err, output)
		}
		if _, statErr := os.Stat(marker); statErr == nil {
			t.Fatalf("python3 %v ran the target in a non-venv interpreter", flags)
		}
	}
}

// cancelingJudge admits every record and asks for its acknowledgement, but
// cancels the run while it judges, so the run's context is done before the
// acknowledgement could be written.
type cancelingJudge struct {
	cancel context.CancelFunc
	spare  bool
}

func (j cancelingJudge) Judge(context.Context, Record, Moment) Verdict {
	j.cancel()
	return Verdict{Valid: true, Acknowledge: true}
}

func (j cancelingJudge) Spare() bool { return j.spare }

func (cancelingJudge) Acknowledged(Record) {}

func (cancelingJudge) Drain(bool) time.Duration { return 2 * time.Second }

// A run whose context is done never acknowledges, whichever way its runner
// ends a canceled tree: the adapter's reader sees its acknowledgement channel
// close instead of proceed. The reader writes the record from a session of
// its own, so neither the group kill nor the adapter's signal ends it before
// it records what it read.
func TestNoAcknowledgementIsWrittenOnceTheRunIsCanceled(t *testing.T) {
	for _, check := range []struct {
		name      string
		admission Admission
		stop      bool
		spare     bool
	}{
		{"a lifecycle run stops its tree", Lifecycle, true, false},
		{"a controller run stops its tree", Controller, false, false},
		{"a controller run spares its tree", Controller, false, true},
	} {
		t.Run(check.name, func(t *testing.T) {
			reply := filepath.Join(t.TempDir(), "reply")
			script := `trap 'exit ` + strconv.Itoa(terminationProven) + `' TERM; setsid sh -c 'printf "{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\n" >&3; exec 3>&-; ` +
				`if read -r line <&4; then printf "%s" "$line"; else printf EOF; fi > "$0.partial"; mv "$0.partial" "$0"' '` + reply + `' </dev/null >/dev/null 2>&1 & ` +
				`exec 3>&- 4<&-; wait`
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			invocation := Invocation{
				Program: "/bin/sh", Automation: t.TempDir(), StopOnBreach: check.stop, Admission: check.admission,
				Command: func(string, ...string) *exec.Cmd { return exec.Command("/bin/sh", "-c", script) },
			}
			ending := Run(ctx, invocation, cancelingJudge{cancel: cancel, spare: check.spare})
			if ending.Kind != Canceled {
				t.Fatalf("the canceled run ended %+v, want canceled", ending)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				read, err := os.ReadFile(reply)
				if err == nil {
					if string(read) != "EOF" {
						t.Fatalf("the adapter read %q after the run was canceled, want its channel closed", read)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("the adapter's reader recorded nothing: %v", err)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// recordingJudge admits every record, asks for its acknowledgement and records
// each one the session reports delivered.
type recordingJudge struct{ acknowledged []string }

func (*recordingJudge) Judge(context.Context, Record, Moment) Verdict {
	return Verdict{Valid: true, Acknowledge: true}
}

func (j *recordingJudge) Acknowledged(record Record) {
	j.acknowledged = append(j.acknowledged, record.Phase)
}

func (*recordingJudge) Spare() bool { return false }

func (*recordingJudge) Drain(bool) time.Duration { return time.Second }

// failingWriter is an acknowledgement channel whose writes fail with err.
type failingWriter struct {
	err    error
	closed bool
}

func (w *failingWriter) Write([]byte) (int, error) { return 0, w.err }

func (w *failingWriter) Close() error {
	w.closed = true
	return nil
}

// An acknowledgement the runner cannot write because no process holds the
// channel's read end authorizes nothing and is no failure of its own: the
// protocol ends and the adapter's exit decides. Any other failed write may have
// reached the adapter, so its delivery is uncertain.
func TestAnUndeliveredAcknowledgementAuthorizesNothing(t *testing.T) {
	for _, check := range []struct {
		name  string
		err   error
		ended bool
	}{
		{"no reader", &fs.PathError{Op: "write", Path: "|1", Err: syscall.EPIPE}, false},
		{"another failure", &fs.PathError{Op: "write", Path: "|1", Err: syscall.EIO}, true},
	} {
		t.Run(check.name, func(t *testing.T) {
			judge, input := &recordingJudge{}, &failingWriter{err: check.err}
			run := &session{judge: judge, input: input}
			run.receive(context.Background(), Record{Phase: "loaded"})
			if len(judge.acknowledged) != 0 {
				t.Fatalf("an undelivered acknowledgement authorized %q", judge.acknowledged)
			}
			if run.ended != check.ended || check.ended && run.ending.Kind != Uncertain {
				t.Fatalf("the write failing with %v ended the run %v (%+v), want ended %v", check.err, run.ended, run.ending, check.ended)
			}
			if !check.ended {
				if !input.closed {
					t.Fatal("an undelivered acknowledgement left the channel open")
				}
				if ending := run.outcome(); ending.Kind != NoResult {
					t.Fatalf("an undelivered acknowledgement ended %+v, want no result", ending)
				}
			}
		})
	}
}

// A delivered acknowledgement is the only one the judge records.
func TestADeliveredAcknowledgementIsRecorded(t *testing.T) {
	judge := &recordingJudge{}
	run := &session{judge: judge, input: &failingWriter{}}
	run.receive(context.Background(), Record{Phase: "loaded"})
	if len(judge.acknowledged) != 1 || run.ended {
		t.Fatalf("a delivered acknowledgement recorded %q and ended %v", judge.acknowledged, run.ended)
	}
}

// stoppingJudge cancels the run once the adapter reports loaded and drains on
// its own bound.
type stoppingJudge struct {
	cancel context.CancelFunc
	drain  time.Duration
}

func (j stoppingJudge) Judge(_ context.Context, record Record, _ Moment) Verdict {
	if record.Phase == "loaded" {
		j.cancel()
	}
	return Verdict{Valid: true}
}

func (stoppingJudge) Spare() bool { return false }

func (stoppingJudge) Acknowledged(Record) {}

func (j stoppingJudge) Drain(bool) time.Duration { return j.drain }

func stoppedRun(t *testing.T, script string, drain time.Duration, output *bytes.Buffer) (Ending, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	invocation := Invocation{
		Program: "/bin/sh", Automation: t.TempDir(), StopOnBreach: true, Admission: Lifecycle,
		Command: func(string, ...string) *exec.Cmd { return exec.Command("/bin/sh", "-c", script) },
	}
	if output != nil {
		invocation.Output = output
	}
	began := time.Now()
	ending := Run(ctx, invocation, stoppingJudge{cancel: cancel, drain: drain})
	return ending, time.Since(began)
}

const loadedRecord = `printf '%s\n' '{"ack":"0123456789abcdef","phase":"loaded"}' >&3; `

// A descendant holding the adapter's output delays Wait by the drain, never
// the group kill: the group dies once the adapter exits.
func TestAGroupKillIsNotDelayedByADescendantHoldingOutput(t *testing.T) {
	script := `sleep 30 & trap 'exit ` + strconv.Itoa(terminationProven) + `' TERM; ` + loadedRecord + `while :; do sleep 0.05; done`
	ending, took := stoppedRun(t, script, 10*time.Second, &bytes.Buffer{})
	if ending.Kind != Canceled || took > 5*time.Second {
		t.Fatalf("the stopped run ended %+v after %v, want canceled well before the 10s drain", ending, took)
	}
}

// A supervisor still ending its tree past the drain is not killed with its
// group: only its exit or the backstop past its own ceiling ends the group.
func TestASupervisorStillSweepingIsNotKilledAtTheDrain(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "swept")
	script := `trap 'sleep 1; : > ` + mark + `; exit ` + strconv.Itoa(terminationProven) + `' TERM; ` + loadedRecord + `while :; do sleep 0.05; done`
	if ending, _ := stoppedRun(t, script, 200*time.Millisecond, nil); ending.Kind != Canceled {
		t.Fatalf("the stopped run ended %+v, want canceled", ending)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("the supervisor was killed before it ended its sweep: %v", err)
	}
}

// A supervisor that never ends is killed with its group at the backstop, and
// nothing proved its tree ended.
func TestTheBackstopKillsASupervisorThatNeverEnds(t *testing.T) {
	script := `trap '' TERM; ` + loadedRecord + `while :; do sleep 0.05; done`
	ending, took := stoppedRun(t, script, 200*time.Millisecond, nil)
	backstop := TerminationCeiling + terminationMargin
	if ending.Kind != Unended || took < backstop || took > backstop+5*time.Second {
		t.Fatalf("the stopped run ended %+v after %v, want unended at the %v backstop", ending, took, backstop)
	}
}

// A supervisor whose sweep passed its bound exits with its own status: the
// stop ended the run, but nothing proved its tree ended.
func TestASupervisorThatCannotProveItsTreeEndedEndsUnended(t *testing.T) {
	script := `trap 'exit ` + strconv.Itoa(terminationUnproven) + `' TERM; ` + loadedRecord + `while :; do sleep 0.05; done`
	if ending, _ := stoppedRun(t, script, 200*time.Millisecond, nil); ending.Kind != Unended {
		t.Fatalf("the stopped run ended %+v, want unended", ending)
	}
	script = `trap 'exit ` + strconv.Itoa(terminationProven) + `' TERM; ` + loadedRecord + `while :; do sleep 0.05; done`
	if ending, _ := stoppedRun(t, script, 200*time.Millisecond, nil); ending.Kind != Canceled {
		t.Fatalf("a stop the supervisor proved ended %+v, want canceled", ending)
	}
}

// Only the supervisor's proven status proves a stopped tree ended. A
// supervisor killed mid-sweep, such as by the OOM killer, or one that ends any
// other way once signaled, may leave workers of its own sessions running.
func TestOnlyTheProvenStatusEndsAStoppedRunCanceled(t *testing.T) {
	for _, trap := range []string{`kill -KILL $$`, `exit 0`, `exit 1`} {
		script := `trap '` + trap + `' TERM; ` + loadedRecord + `while :; do sleep 0.05; done`
		if ending, _ := stoppedRun(t, script, 200*time.Millisecond, nil); ending.Kind != Unended {
			t.Fatalf("a supervisor that ran %q on its stop ended %+v, want unended", trap, ending)
		}
	}
}

// The statuses the runner reads as a proven or unproven end are the ones the
// supervisor exits with.
func TestTheEndStatusesAreTheSupervisors(t *testing.T) {
	source, err := os.ReadFile("../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/controller_supervisor.py")
	if err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]int{"UNPROVEN": terminationUnproven, "PROVEN": terminationProven} {
		if want := "\n" + name + " = " + strconv.Itoa(status) + "\n"; !strings.Contains(string(source), want) {
			t.Fatalf("the supervisor does not declare %q", strings.TrimSpace(want))
		}
	}
}

// Every adapter process inherits the execute's own tree lock at its declared
// descriptor.
// The adapter's end is read before its reap, so a status or signal read
// wrong would prove a stopped tree ended or hide a failed exit.
func TestTheAdaptersEndIsReadBeforeItsReap(t *testing.T) {
	for _, check := range []struct {
		script string
		want   leaderExit
	}{
		{"exit 0", leaderExit{known: true}},
		{"exit 123", leaderExit{status: terminationProven, known: true}},
		{"exit 255", leaderExit{status: 255, known: true}},
		{"kill -KILL $$", leaderExit{signal: syscall.SIGKILL, known: true}},
		{"kill -TERM $$", leaderExit{signal: syscall.SIGTERM, known: true}},
	} {
		command := exec.Command("/bin/sh", "-c", check.script)
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan leaderExit, 1)
		observeExit(command.Process.Pid, exited)
		if got := <-exited; got != check.want {
			t.Fatalf("%q read as %+v, want %+v", check.script, got, check.want)
		}
		_ = command.Wait()
	}
}

func TestTheAdapterInheritsItsTreeLock(t *testing.T) {
	output := &bytes.Buffer{}
	invocation := shellAdapter(t, `readlink /proc/self/fd/`+strconv.Itoa(treeLockDescriptor))
	invocation.Output = output
	runAdapter(t, invocation, &ruleJudge{})
	if !strings.Contains(output.String(), "memfd:bootwright-tree") {
		t.Fatalf("descriptor %d is %q, want the tree lock", treeLockDescriptor, output.String())
	}
}

// An adapter that exits on its own is kept unreaped, so its process group ID
// names no other group, until the run decides whether to stop it. A stop then
// kills the group, reaps the adapter and reads the run canceled only once the
// group is proven empty. An adapter that died by a signal proves nothing.
func TestAStopAfterAnUnstoppedExitKillsTheGroup(t *testing.T) {
	for _, check := range []struct {
		name, exit string
		want       Kind
	}{
		{"an exit", "exit 0", Canceled},
		{"a signal", "kill -KILL $$", Unended},
	} {
		t.Run(check.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			script := `sleep 30 & echo $! > ` + pidFile + `; ` + check.exit
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			invocation := Invocation{
				Program: "/bin/sh", Automation: t.TempDir(), StopOnBreach: true, Admission: Lifecycle,
				Command: func(string, ...string) *exec.Cmd { return exec.Command("/bin/sh", "-c", script) },
			}
			time.AfterFunc(time.Second, cancel)
			ending := Run(ctx, invocation, stoppingJudge{cancel: cancel, drain: 3 * time.Second})
			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Kill(pid, syscall.SIGKILL)
			if ending.Kind != check.want {
				t.Fatalf("the stop after the adapter ran %q ended %+v, want %v", check.exit, ending, check.want)
			}
			// A killed process stays a zombie until its new parent reaps it.
			deadline := time.Now().Add(5 * time.Second)
			for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				if time.Now().After(deadline) {
					t.Fatalf("a stop after the adapter ran %q left its group's process running", check.exit)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestAdapterExitPreservesOnlyTheStatusOrSignal(t *testing.T) {
	for _, tc := range []struct{ script, want string }{
		{"exit 19", "exit status 19"},
		{"kill -TERM $$", "signal SIGTERM"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		err := exec.CommandContext(ctx, "/bin/sh", "-c", tc.script).Run()
		cancel()
		if got := exitOf(err); got != tc.want {
			t.Errorf("exit classification = %q (%v), want %q", got, err, tc.want)
		}
	}
	if got := exitOf(errors.New("unpublished transport detail")); got != "" {
		t.Fatalf("unclassified error was presented as a process exit: %q", got)
	}
}

// putChildStatus writes si_pid, si_uid and si_status as the kernel lays them
// after the code member, so exitOfChild reads the member it names.
func putChildStatus(info *unix.Siginfo, code int32, status int32) {
	field := reflect.TypeOf(*info).Field(4)
	base := unsafe.Add(unsafe.Pointer(info), field.Offset)
	data := unsafe.Slice((*byte)(base), field.Type.Size())
	binary.LittleEndian.PutUint32(data[0:], 4242)
	binary.LittleEndian.PutUint32(data[4:], 1000)
	binary.LittleEndian.PutUint32(data[8:], uint32(status))
	info.Code = code
}

func TestTheSiginfoStatusRoundTripsEveryExitStatusAndSignal(t *testing.T) {
	for status := int32(0); status <= 255; status++ {
		var info unix.Siginfo
		putChildStatus(&info, childExited, status)
		if got := exitOfChild(&info); got != (leaderExit{status: int(status), known: true}) {
			t.Fatalf("exit status %d read as %+v", status, got)
		}
	}
	for signal := int32(1); signal < 65; signal++ {
		for _, code := range []int32{childKilled, childDumped} {
			var info unix.Siginfo
			putChildStatus(&info, code, signal)
			if got := exitOfChild(&info); got != (leaderExit{signal: syscall.Signal(signal), known: true}) {
				t.Fatalf("signal %d with code %d read as %+v", signal, code, got)
			}
		}
	}
}

func TestASiginfoThatIsNotAnEndReadsUnknown(t *testing.T) {
	for _, code := range []int32{0, 4, 5, 6, -1} {
		var info unix.Siginfo
		putChildStatus(&info, code, 7)
		if got := exitOfChild(&info); got != (leaderExit{}) || !got.failed() || got.end() != unprovenEnd {
			t.Errorf("code %d read as %+v", code, got)
		}
	}
}

func TestTheSiginfoLayoutPutsTheStatusAfterThePidAndUid(t *testing.T) {
	field := reflect.TypeOf(unix.Siginfo{}).Field(4)
	if field.Type.Kind() != reflect.Array || field.Type.Len() < 12 || field.Offset != 16 {
		t.Fatalf("Siginfo member 4 is %v at offset %d, want the union at offset 16 holding si_pid, si_uid and si_status", field.Type, field.Offset)
	}
}
