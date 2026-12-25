package call

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// leaving starts processes that survive their parent in different ways. Each has its own argument, so that a test finds
// it in /proc without the code under test.
const leaving = `
import os, signal, subprocess, sys, time
NULL = {"stdin": subprocess.DEVNULL, "stdout": subprocess.DEVNULL, "stderr": subprocess.DEVNULL}
def orphan(code):
    # A process whose parent has ended.
    if os.fork() == 0:
        os.setsid()
        code()
        os._exit(0)
print("cgroup", open("/proc/self/cgroup").read().strip())
def leave(names):
    for name in names.split(","):
        kind, argument = name.split("=")
        if kind == "child":
            subprocess.Popen(["sleep", argument], **NULL)
        elif kind == "session":
            subprocess.Popen(["sleep", argument], start_new_session=True, **NULL)
        elif kind == "deaf":
            subprocess.Popen(["env", "--ignore-signal=TERM,HUP,INT", "sleep", argument], start_new_session=True, **NULL)
        elif kind == "orphan":
            orphan(lambda: subprocess.Popen(["sleep", argument], **NULL))
        elif kind == "grandchild":
            # It has no mark any more, but its parent has.
            subprocess.Popen(["sh", "-c", "env -i setsid sleep %s; true" % argument], start_new_session=True, **NULL)
        elif kind == "bare":
            # Neither mark nor parent nor session show whose it is.
            orphan(lambda: subprocess.Popen(["sleep", argument], env={}, start_new_session=True, **NULL))
        elif kind == "moved":
            # It left the cgroup, as "systemd-run --scope" does it.
            place = "/sys/fs/cgroup" + os.path.dirname(open("/proc/self/cgroup").read().strip()[3:]) + "/cgroup.procs"
            subprocess.Popen(["sh", "-c", 'echo $$ > "$0" && exec sleep "$1"', place, argument], start_new_session=True, **NULL)
        elif kind == "holder":
            # It holds the log open.
            subprocess.Popen(["sleep", argument], start_new_session=True, stdin=subprocess.DEVNULL)
    time.sleep(0.3)
`

var kinds = []string{"child", "session", "deaf", "orphan", "grandchild", "holder"}

// plan gives the text for `leave` and the arguments that no running process may have at the end. Nothing can end them
// when the test itself is killed, so all of them end alone after some minutes.
func plan(kinds []string) (text string, arguments []string) {
	var parts []string
	for _, kind := range kinds {
		argument := fmt.Sprintf("%d.%d", 180+rand.IntN(120), 1+rand.Uint32())
		parts, arguments = append(parts, kind+"="+argument), append(arguments, argument)
	}
	return strings.Join(parts, ","), arguments
}

// survivors finds the running processes that have exactly one of the arguments. It asks /proc itself.
func survivors(arguments []string) (found []int) {
	folders, _ := filepath.Glob("/proc/[0-9]*")
	for _, folder := range folders {
		line, _ := os.ReadFile(folder + "/cmdline")
		state, _ := os.ReadFile(folder + "/stat")
		_, after, _ := bytes.Cut(state, []byte(") "))
		if bytes.HasPrefix(after, []byte("Z")) {
			continue
		}
		for argument := range bytes.SplitSeq(line, []byte{0}) {
			if slices.Contains(arguments, string(argument)) {
				pid, _ := strconv.Atoi(filepath.Base(folder))
				found = append(found, pid)
				break
			}
		}
	}
	return found
}

func killAll(pids []int) {
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// both runs a test with a cgroup, if this host lets the account make one, and without.
func both(t *testing.T, test func(t *testing.T, p *Place, kinds []string)) {
	t.Run("cgroup", func(t *testing.T) {
		p := place(t)
		_ = os.MkdirAll(p.Private, 0o700)
		g := &group{id: "0123456789abcdef"}
		folder, err := g.newCgroup(p.Private + "/cgroup")
		_ = os.Remove(p.Private + "/cgroup")
		if err != nil {
			t.Skip("this account cannot make a cgroup here: ", err)
		}
		folder.Close()
		if err := g.removeCgroup(); err != nil {
			t.Fatal(err)
		}
		test(t, p, append([]string{"bare", "moved"}, kinds...))
	})
	t.Run("no cgroup", func(t *testing.T) {
		p := place(t)
		p.noCgroup = true
		test(t, p, kinds)
	})
}

// Proves: CALLS-16, CALLS-18, BUILD-17: at the end of a call, nothing of it runs any more.
func TestNothingSurvivesACall(t *testing.T) {
	const ignore = "    signal.signal(signal.SIGTERM, signal.SIG_IGN)\n"
	for _, test := range []struct {
		name, code string
		want       func(error) bool
		slow       bool // it uses the whole grace
	}{
		{"it ends well", "    pass\n", func(err error) bool { return err == nil }, false},
		{"it fails", "    raise ValueError('x')\n", hasCode("build.failed"), false},
		{"it dies", "    os.kill(os.getpid(), 9)\n", hasCode("calls.no-result"), false},
		{"its time is over", "    call.step('Sleeps')\n    time.sleep(600)\n", hasCode("calls.time-limit"), false},
		{"its time is over and it is deaf", ignore + "    while True: time.sleep(600)\n", hasCode("calls.time-limit"), true},
		{"it is stopped", "    call.step('stop')\n    time.sleep(600)\n", func(err error) bool { return errors.Is(err, errStopped) }, false},
		{"it is stopped and deaf", ignore + "    call.step('stop')\n    while True: time.sleep(600)\n", func(err error) bool { return errors.Is(err, errStopped) }, true},
		{"nobody keeps its output", "    call.keep(a=1)\n    time.sleep(600)\n", hasCode("calls.no-result"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			both(t, func(t *testing.T, p *Place, kinds []string) {
				left, arguments := plan(kinds)
				t.Cleanup(func() { killAll(survivors(arguments)) })
				looked := t.TempDir() + "/looked"
				c := module(t, "create", leaving+fmt.Sprintf(`
def create(call):
    leave(%q)
    call.step('left')
    while not os.path.exists(%q): time.sleep(0.01)
%s`, left, looked, test.code), Output{Name: "a", Optional: true})
				p.Grace = time.Minute
				if test.slow {
					p.Grace = time.Second
				}
				if strings.Contains(test.name, "time") {
					c.Limit = 5 * time.Second
				}
				ctx, stop := context.WithCancelCause(t.Context())
				defer stop(nil)
				var ran []int
				c.Step = func(text string) {
					switch text {
					case "left":
						for end := time.Now().Add(time.Minute); len(ran) < len(arguments) && time.Now().Before(end); {
							ran = survivors(arguments)
						}
						if err := os.WriteFile(looked, nil, 0o600); err != nil {
							t.Error(err)
						}
					case "stop":
						stop(errStopped)
					}
				}
				var log bytes.Buffer
				c.Log = &log
				start := time.Now()
				_, err := p.Run(ctx, c)
				took := time.Since(start)
				if found := survivors(arguments); len(found) > 0 {
					t.Errorf("%d processes survived: %v", len(found), found)
				}
				if len(ran) != len(arguments) {
					t.Errorf("the test proves nothing: only %d of %d processes ran", len(ran), len(arguments))
				}
				if !test.want(err) {
					t.Errorf("got the error %v", err)
				}
				if test.slow != (took > p.Grace) {
					t.Errorf("it took %s with %s of grace", took, p.Grace)
				}
				_, cgroup, _ := strings.Cut(log.String(), "cgroup 0::")
				cgroup, _, _ = strings.Cut(cgroup, "\n")
				if _, err := os.Stat(cgroupRoot + cgroup); strings.Contains(cgroup, "/bootwright-") == p.noCgroup || !p.noCgroup && err == nil {
					t.Errorf("the cgroup of the call was `%s`, and is there still", cgroup)
				}
				if !strings.Contains(log.String(), "had still running: ") {
					t.Errorf("the log does not name them:\n%s", log.String())
				}
			})
		})
	}
}

var errStopped = errors.New("stopped by the operator")

func hasCode(code string) func(error) bool {
	return func(err error) bool { return err != nil && strings.Contains(err.Error(), "("+code+")") }
}

// A planted fault shows that the check of the test above works.
func TestTheCheckFindsASurvivor(t *testing.T) {
	endGroup = func(*group, time.Duration) ([]string, error) { return nil, nil }
	defer func() { endGroup = (*group).end }()
	p := place(t)
	p.noCgroup = true
	left, arguments := plan([]string{"child", "session", "deaf", "orphan", "grandchild"})
	c := module(t, "create", leaving+fmt.Sprintf("def create(call):\n    leave(%q)\n", left))
	if _, err := p.Run(t.Context(), c); err != nil {
		t.Error(err)
	}
	found := survivors(arguments)
	if len(found) != len(arguments) {
		t.Errorf("found %d of %d processes that nobody ended", len(found), len(arguments))
	}
	killAll(found)
}

// Without a cgroup, a process that nothing connects to the call is not found. It must not hold up the core.
func TestAProcessThatIsNotFound(t *testing.T) {
	p := place(t)
	p.noCgroup = true
	left, arguments := plan([]string{"bare"})
	c := module(t, "create", leaving+fmt.Sprintf("def create(call):\n    NULL.pop('stderr')\n    leave(%q)\n", left))
	start := time.Now()
	if _, err := p.Run(t.Context(), c); err != nil {
		t.Error(err)
	}
	found := survivors(arguments)
	if took := time.Since(start); len(found) != 1 || took > 10*time.Second {
		t.Errorf("found %v after %s", found, took)
	}
	killAll(found)
}

// Proves: CALLS-16: the process group hears SIGTERM and can clean up. After the grace, what is left gets SIGKILL, also
// what has a session of its own.
func TestTheProcessGroupIsToldFirst(t *testing.T) {
	folder := t.TempDir()
	left, arguments := plan([]string{"session", "deaf"})
	t.Cleanup(func() { killAll(survivors(arguments)) })
	c := module(t, "create", leaving+fmt.Sprintf(`
def create(call):
    leave(%q)
    for name, own in ("group", False), ("other", True):
        text = "trap 'sleep 0.5; touch %s/%%s; exit' TERM; touch %s/ready-%%s; while :; do sleep 0.05; done" %% (name, name)
        subprocess.Popen(["sh", "-c", text], start_new_session=own, **NULL)
    signal.signal(signal.SIGTERM, lambda *_: None)
    while True:
        time.sleep(0.05)
`, left, folder, folder))
	p := place(t)
	p.Grace, c.Limit = 3*time.Second, 3*time.Second
	_, _, err := run(t, p, c)
	failure(t, err, "calls.time-limit", "")
	files, _ := filepath.Glob(folder + "/*")
	for i, file := range files {
		files[i] = filepath.Base(file)
	}
	expect(t, strings.Join(files, " "), "group ready-group ready-other")
	if found := survivors(arguments); len(found) > 0 {
		t.Errorf("%d processes survived", len(found))
	}
}

// What a killed module leaves mounted in its folder belongs to others. This needs root of an own namespace.
func TestAMountIsNotEmptied(t *testing.T) {
	if os.Geteuid() != 0 {
		out, err := exec.Command("unshare", "--map-root-user", "--mount", os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v").CombinedOutput()
		if !strings.Contains(string(out), t.Name()) {
			t.Skipf("this account cannot make a namespace: %v: %s", err, out)
		}
		if err != nil || !strings.Contains(string(out), "--- PASS") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	others := t.TempDir() + "/two words"
	if err := os.MkdirAll(others+"/precious", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"work", "private"} {
		p := place(t)
		_, log, err := run(t, p, module(t, "create", fmt.Sprintf(`
import os, subprocess
def create(call):
    folder = call.%s + "/a folder"
    os.mkdir(folder)
    subprocess.run(["mount", "--bind", %q, folder], check=True)
    os.kill(os.getpid(), 9)
`, folder, others)))
		failure(t, err, "calls.no-result", "killed")
		if !strings.Contains(log, "not removed: a call that ended left something mounted at ") || !strings.Contains(log, "/a folder. Unmount it") {
			t.Errorf("the log says:\n%s", log)
		}
		if err := p.CleanUp(); err == nil || !strings.Contains(err.Error(), "/a folder. Unmount it") {
			t.Errorf("CleanUp gives %v", err)
		}
		if _, err := os.Stat(others + "/precious"); err != nil {
			t.Fatal(err)
		}
		at, _ := filepath.Glob(p.Large + "/*/work/a folder")
		if folder == "private" {
			at, _ = filepath.Glob(p.Private + "/*/private/a folder")
		}
		if len(at) != 1 {
			t.Fatalf("it is mounted at %v", at)
		}
		if err := syscall.Unmount(at[0], 0); err != nil {
			t.Fatal(err)
		}
		if err := p.CleanUp(); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(at[0]); err == nil {
			t.Error("the folder is there still")
		}
	}
}

// Proves: CALLS-16: the message says what it waited for.
func TestTimeLimit(t *testing.T) {
	clean := t.TempDir() + "/clean"
	c := module(t, "wait", fmt.Sprintf(`
import time
from bootwright import run
def wait(call):
    print("the last line")
    call.step("Waits for 2 of 3")
    try:
        time.sleep(600)
    finally:
        run.command(["touch", %q])
`, clean))
	c.Limit = time.Second
	_, _, err := run(t, place(t), c)
	found := failure(t, err, "calls.time-limit", "`wait` did not end within 1s. Its last step was: Waits for 2 of 3")
	if !slices.Equal(found.Detail, []string{"the last line", "[touch] $ touch " + clean}) { // nothing of the launcher
		t.Errorf("the detail is %q", found.Detail)
	}
	if _, err := os.Stat(clean); err != nil {
		t.Error("the module could not clean up")
	}
}

// What is complete when the signal comes is not lost.
func TestACompleteCallIsNotStopped(t *testing.T) {
	p := place(t)
	p.Files = launcher(t, `
import signal
def end(*_):
    open(sys.argv[1] + "/result.json", "w").write('{"ok": true}')
    os._exit(0)
signal.signal(signal.SIGTERM, end)
print('{"step": "ready"}', flush=True)
while True:
    time.sleep(0.05) # Python runs the handler only after a sleep that began before it looked`)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	c := module(t, "create", "")
	c.Step = func(string) { stop() }
	if _, err := p.Run(ctx, c); err != nil {
		t.Error(err)
	}
}

const childName = "BOOTWRIGHT_TEST_CHILD"

// child is a core that a test kills: `<files>|<private>|<large>|<folder of the module>|<cgroup or not>`.
func child() {
	words := strings.Split(os.Getenv(childName), "|")
	p := &Place{Context: "platform", Files: words[0], Private: words[1], Large: words[2], Python: python(), noCgroup: words[4] == "no cgroup"}
	_, err := p.Run(context.Background(), &Call{Unit: "Machine/a", Operation: Operation{Name: "create"}, Limit: time.Hour, Log: os.Stderr,
		Modules: []Module{{Folder: words[3], File: "Machine/main.py"}},
		Secrets: map[string]map[string]Private{"login": {"password": secret("fixture-password")}},
		Step:    func(text string) { fmt.Println(text) }})
	fmt.Println(err)
	os.Exit(1)
}

// Proves: CALLS-18.
func TestCleanUpAfterACoreThatWasKilled(t *testing.T) {
	both(t, func(t *testing.T, p *Place, kinds []string) {
		left, arguments := plan(kinds)
		t.Cleanup(func() { killAll(survivors(arguments)) })
		told := t.TempDir() + "/told"
		c := module(t, "create", leaving+fmt.Sprintf(`
def create(call):
    leave(%q)
    signal.signal(signal.SIGTERM, lambda *_: open(%q, "w").close())
    open(call.work + "/large", "w").close()
    call.step("ready")
    for _ in range(180): # it is deaf, and must not outlive a test that is killed or finds a fault
        time.sleep(1)
`, left, told))
		mode := "cgroup"
		if p.noCgroup {
			mode = "no cgroup"
		}
		start := func() (*exec.Cmd, io.Reader) {
			core := exec.Command(os.Args[0])
			core.Env = append(os.Environ(), childName+"="+strings.Join([]string{p.Files, p.Private, p.Large, c.Modules[0].Folder, mode}, "|"))
			out, err := core.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := core.Start(); err != nil {
				t.Fatal(err)
			}
			line := make([]byte, 6)
			if _, err := io.ReadFull(out, line); err != nil || string(line) != "ready\n" {
				t.Fatalf("got %q, %v", line, err)
			}
			return core, out
		}
		core, _ := start()
		if err := p.CleanUp(); err != nil {
			t.Error(err)
		}
		if found := survivors(arguments); len(found) != len(arguments) {
			t.Errorf("cleaning up touched a call that runs: %d of %d processes are left", len(found), len(arguments))
		}
		_ = core.Process.Kill()
		_ = core.Wait()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(told); err == nil {
				break
			}
		}
		if _, err := os.Stat(told); err != nil {
			t.Error("the module did not hear that the core is gone")
		}
		if found := survivors(arguments); len(found) != len(arguments) {
			t.Errorf("the test proves nothing: only %d of %d processes are left", len(found), len(arguments))
		}
		cgroup := t.TempDir()
		if files, _ := filepath.Glob(p.Private + "/*/cgroup"); len(files) == 1 {
			data, _ := os.ReadFile(files[0])
			cgroup = string(data)
		} else if !p.noCgroup {
			t.Fatalf("got %v", files)
		}
		if err := p.CleanUp(); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(cgroup); err == nil && !p.noCgroup {
			t.Errorf("%s is there still", cgroup)
		}
		if found := survivors(arguments); len(found) > 0 {
			t.Errorf("%d processes survived", len(found))
		}
		// After a new start of the controller only the folder on disk is left. Anything else there is not ours.
		if err := os.MkdirAll(p.Large+"/0123456789abcdef/work", 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(p.Large+"/other", 0o700); err != nil {
			t.Fatal(err)
		}
		if err := p.CleanUp(); err != nil {
			t.Error(err)
		}
		if err := os.Remove(p.Large + "/other"); err != nil {
			t.Error(err)
		}
	})
}

// A process that starts others all the time must not win the race. Its loop ends with this test: else a test that is
// killed fills the process limit of the account.
func TestAProcessThatStartsOthers(t *testing.T) {
	both(t, func(t *testing.T, p *Place, _ []string) {
		_, arguments := plan([]string{"storm"})
		t.Cleanup(func() { killAll(survivors(arguments)) })
		c := module(t, "create", leaving+fmt.Sprintf(`
def create(call):
    for _ in range(4):
        subprocess.Popen(["sh", "-c", "while kill -0 $1; do setsid sleep $0 & sleep 0.002; done", %q, "%d"], start_new_session=True, **NULL)
    time.sleep(0.5)
`, arguments[0], os.Getpid()))
		if _, err := p.Run(t.Context(), c); err != nil {
			t.Error(err)
		}
		if found := survivors(arguments); len(found) > 0 {
			t.Errorf("%d processes survived", len(found))
		}
	})
}
