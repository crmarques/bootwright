//go:build linux

package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	lifetimeRuntime = "BOOTWRIGHT_TEST_PACKAGE_RUNTIME"
	lifetimeBook    = "BOOTWRIGHT_TEST_PACKAGE_BOOK"
	lifetimeMarker  = "BOOTWRIGHT_TEST_PACKAGE_MARKER"
	lifetimeRelease = "BOOTWRIGHT_TEST_PACKAGE_RELEASE"
)

var lifetimeBooks = map[string]string{
	// The marker names a grandchild in a live worker's group. The failed
	// task is ignored, so only the controller's death stops the second one.
	"worker": `- hosts: localhost
  gather_facts: false
  tasks:
    - ansible.builtin.shell: 'sleep 300 & echo $! > {{ bw.inputs.marker }}.tmp; mv {{ bw.inputs.marker }}.tmp {{ bw.inputs.marker }}; wait'
      ignore_errors: true
    - ansible.builtin.command: sleep 300
`,
	// A meta task's condition runs in the playbook process itself, so the
	// marker names it while no worker is alive. The condition's shell is a
	// child of the playbook process in the play's own group.
	"between": `- hosts: localhost
  gather_facts: false
  tasks:
    - ansible.builtin.command: "true"
    - ansible.builtin.meta: clear_facts
      when: >-
        lookup('pipe', 'echo $PPID > ' ~ bw.inputs.marker ~ '.tmp; mv ' ~ bw.inputs.marker ~ '.tmp ' ~ bw.inputs.marker ~
        '; while [ ! -e ' ~ bw.inputs.release ~ ' ]; do sleep 0.05; done; echo go') == 'go'
    - ansible.builtin.command: sleep 300
`,
}

// TestPackageDiesWithController kills a controller that is running a package
// play and proves that no member of the play's tree outlives it, whether the
// parent-death signal finds a worker running or none.
// Proves: ARCHITECTURE-8.
func TestPackageDiesWithController(t *testing.T) {
	if dir := os.Getenv(lifetimeRuntime); dir != "" {
		a := &Ansible{}
		a.Installed(dir)
		name := os.Getenv(lifetimeBook)
		job := PackageJob{Book: "ansible/" + name + ".yml", Values: map[string]any{"marker": os.Getenv(lifetimeMarker), "release": os.Getenv(lifetimeRelease)}}
		_, err := a.play(t.Context(), job, map[string][]byte{name + ".yml": []byte(lifetimeBooks[name])})
		t.Fatal("the play ended before its controller was killed", err)
	}
	a := &Ansible{}
	defer a.Close()
	if err := a.stage(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"worker", "between"} {
		t.Run(name, func(t *testing.T) { orphanCase(t, a.dir, name) })
	}
}

func orphanCase(t *testing.T, dir, name string) {
	scratch := t.TempDir()
	marker, release := filepath.Join(scratch, "marker"), filepath.Join(scratch, "release")
	controller := exec.Command(os.Args[0], "-test.run=^TestPackageDiesWithController$", "-test.count=1")
	controller.Env = append(os.Environ(), lifetimeRuntime+"="+dir, lifetimeBook+"="+name, lifetimeMarker+"="+marker, lifetimeRelease+"="+release)
	if err := controller.Start(); err != nil {
		t.Fatal(err)
	}
	defer controller.Process.Kill()
	marked := awaitPID(t, controller, marker)
	leader, grandchild := childOf(controller.Process.Pid), marked
	if name == "between" {
		grandchild = 0
		if marked != leader || !catches(leader, syscall.SIGTERM) {
			t.Fatal("the condition did not run in the playbook process", marked, leader)
		}
	}
	defer kill(-leader)
	defer kill(grandchild)
	if leader == 0 || processGroup(leader) != leader || grandchild != 0 && processGroup(grandchild) == 0 {
		t.Fatal("the play did not start in its own process group", leader, grandchild)
	}
	if err := controller.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	state, _ := controller.Process.Wait()
	if status, ok := state.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal("the controller was not killed", state)
	}
	deadline := time.Now().Add(20 * time.Second)
	// The condition's own shell is never released while the playbook is gone,
	// so it must end with the group. A playbook that handled the signal and
	// survived is released, and would then go on to its next task.
	released := name != "between"
	for alive(-leader) || grandchild != 0 && alive(grandchild) {
		if !released && alive(leader) && !catches(leader, syscall.SIGTERM) {
			released = true
			if err := os.WriteFile(release, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the play outlived its controller", alive(-leader), grandchild != 0 && alive(grandchild))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// catches reports whether a live process has a handler for a signal.
func catches(pid int, signal syscall.Signal) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		if mask, ok := strings.CutPrefix(line, "SigCgt:"); ok {
			bits, err := strconv.ParseUint(strings.TrimSpace(mask), 16, 64)
			return err == nil && bits&(1<<(uint(signal)-1)) != 0
		}
	}
	return false
}

// TestPackageSurvivesThreadChurn proves that a play is bound to the thread
// that started it, not to whichever runtime thread exits first.
func TestPackageSurvivesThreadChurn(t *testing.T) {
	a := &Ansible{}
	defer a.Close()
	stop := make(chan struct{})
	var churn sync.WaitGroup
	churn.Add(1)
	go func() {
		defer churn.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			done := make(chan struct{})
			go func() {
				// A locked goroutine that returns ends its OS thread.
				runtime.LockOSThread()
				close(done)
			}()
			<-done
		}
	}()
	defer churn.Wait()
	defer close(stop)
	book := "- hosts: localhost\n  gather_facts: false\n  tasks:\n    - ansible.builtin.command: sleep 1\n    - ansible.builtin.copy: {content: done, dest: '{{ bw.outputs }}/response', mode: '0600'}\n"
	job := PackageJob{Book: "ansible/churn.yml", Outputs: []string{"response"}}
	files, err := a.play(t.Context(), job, map[string][]byte{"churn.yml": []byte(book)})
	if err != nil || string(files["response"]) != "done" {
		t.Fatal("a thread exit ended a healthy play", err)
	}
}

func awaitPID(t *testing.T, controller *exec.Cmd, marker string) int {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(marker); err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil || pid <= 0 {
				t.Fatal("unreadable grandchild marker")
			}
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = controller.Process.Kill()
	_, _ = controller.Process.Wait()
	t.Fatal("the play never started its grandchild")
	return 0
}

func childOf(parent int) int {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if fields := statFields(pid); len(fields) > 1 && fields[1] == strconv.Itoa(parent) {
			return pid
		}
	}
	return 0
}

func processGroup(pid int) int {
	fields := statFields(pid)
	if len(fields) < 3 {
		return 0
	}
	group, _ := strconv.Atoi(fields[2])
	return group
}

// statFields returns the fields after the command name: state, ppid, pgrp.
func statFields(pid int) []string {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil
	}
	_, rest, ok := strings.Cut(string(data), ") ")
	if !ok {
		return nil
	}
	return strings.Fields(rest)
}

// alive treats a zombie as gone: its reaper is outside this test.
func alive(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return false
	}
	if pid > 0 {
		fields := statFields(pid)
		return len(fields) > 0 && fields[0] != "Z"
	}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		member, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if fields := statFields(member); len(fields) > 2 && fields[2] == strconv.Itoa(-pid) && fields[0] != "Z" {
			return true
		}
	}
	return false
}

func kill(pid int) {
	// Zero would signal this test's own group.
	if pid != 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}
