package providers

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/protected"
)

func processTable(t *testing.T, boot string) (string, func(pid int, command, start string, environ ...string)) {
	t.Helper()
	root := t.TempDir()
	write := func(name, data string) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("sys/kernel/random/boot_id", boot)
	return root, func(pid int, command, start string, environ ...string) {
		dir := strconv.Itoa(pid)
		write(dir+"/stat", dir+" ("+command+") S 1 1 1 0 0 0 0 0 0 0 0 0 0 0 0 0 1 0 "+start+" 0")
		write(dir+"/comm", command)
		write(dir+"/environ", strings.Join(environ, "\x00"))
	}
}

// Proves: SAFETY-56, SAFETY-60, SAFETY-61, SAFETY-62, SAFETY-S19
func TestControllerProvesTheStopOfALostCommandsWorker(t *testing.T) {
	ctx := t.Context()
	s := plan.Step{ID: "AddonBinding/update/Machine/bastion-01", Action: "ansible", Request: "req"}
	drivers := map[string]engine.Driver{s.ID: &localStopFixture{}}
	root, process := processTable(t, "boot-1")
	process(os.Getpid(), "bootwright", "77")
	table := nativeexec.Processes{Root: root}

	dispatched, worker, err := Dispatch(table)(ctx)
	if err != nil || worker == nil || worker.Boot != "boot-1" || worker.PID != os.Getpid() || worker.Start != 77 {
		t.Fatal("no worker identity recorded before dispatch", worker, err)
	}
	if env := nativeexec.WorkerEnvironment(dispatched); len(env) != 1 || env[0] != nativeexec.WorkerVariable+"="+worker.Marker {
		t.Fatal("the processes of the attempt are not marked", env)
	}
	r := engine.Record{Outcome: "unknown", Attempt: 3, Operation: "op-1", Request: "req", ApprovedPin: "pin", StopRequired: true, Worker: worker}
	check := CheckStopped("ctx-1", drivers, table)

	r.Worker = &engine.Worker{Boot: "boot-1", PID: 900001, Start: 5, UID: os.Geteuid(), Marker: worker.Marker}
	if err = check(s, r); err != nil {
		t.Fatal("a lost command with no process left must be admitted without a file", err)
	}

	process(900010, "ssh", "40", "HOME=/x", nativeexec.WorkerVariable+"="+worker.Marker)
	err = check(s, r)
	if err == nil || !strings.Contains(err.Error(), "attempt 3 of operation op-1 still runs") || !strings.Contains(err.Error(), "900010 (ssh)") || !strings.Contains(err.Error(), "sudo kill 900010") {
		t.Fatal("a live marked process must block by its id and name", err)
	}

	process(900001, "bootwright", "5")
	if err = check(s, r); err == nil || !strings.Contains(err.Error(), "900001 (bootwright), 900010 (ssh)") {
		t.Fatal("the dispatching process must keep the attempt alive", err)
	}

	r.Worker.Boot = "boot-0"
	if err = check(s, r); err != nil {
		t.Fatal("a reboot since the dispatch ends every process of the attempt", err)
	}

	r.Worker = nil
	err = check(s, r)
	path := protected.Stopped.Path("ctx-1", digest(s.ID))
	for _, want := range []string{"recorded no worker identity", path, `step "` + s.ID + `"`, `operation "op-1"`, "attempt 3", `request "req"`, `pin "pin"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal("a record without a worker identity must name the stop proof and its values", want, err)
		}
	}
}

type localStopFixture struct{ engine.Driver }
