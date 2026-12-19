package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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
		write(dir+"/stat", dir+" ("+command+") S 1 "+dir+" 900001 0 0 0 0 0 0 0 0 0 0 0 0 0 1 0 "+start+" 0")
		write(dir+"/comm", command)
		write(dir+"/environ", strings.Join(environ, "\x00"))
	}
}

func writeStopProof(t *testing.T, owner string, s plan.Step, r engine.Record) {
	t.Helper()
	now := time.Now().UTC()
	data, err := json.Marshal(workerStop{Context: owner, Step: s.ID, Operation: r.Operation, Attempt: r.Attempt, Request: r.Request, Pin: r.ApprovedPin, Stopped: true, Checked: now.Add(-time.Minute), Expires: now.Add(10 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	writeEvidence(t, protected.Stopped.Path(owner, digest(s.ID)), data)
}

// Proves: SAFETY-56, SAFETY-60, SAFETY-61, SAFETY-62, SAFETY-S19
func TestControllerProvesTheStopOfALostCommandsWorker(t *testing.T) {
	ctx := t.Context()
	protected.Sandbox(t)
	install := plan.Step{ID: "OpenShiftCluster/ocp-east", Action: "create", Request: "req"}
	binding := plan.Step{ID: "AddonBinding/update/Machine/bastion-01", Action: "ansible", Request: "req"}
	drivers := map[string]engine.Driver{install.ID: observedFixture{}, binding.ID: &localStopFixture{}}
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
	r := engine.Record{Outcome: "unknown", Attempt: 3, Operation: "op-1", Request: "req", ApprovedPin: "pin", StopRequired: true}
	r.Worker = &engine.Worker{Boot: "boot-1", PID: 900001, Start: 5, UID: os.Geteuid(), Marker: worker.Marker}
	check := CheckStopped("ctx-1", drivers, table)

	if err = check(install, r); err != nil {
		t.Fatal("a lost command with no process left must be admitted without a file where the driver observes its remote side", err)
	}
	err = check(binding, r)
	path := protected.Stopped.Path("ctx-1", digest(binding.ID))
	for _, want := range []string{"ended on this controller, but the driver of this step cannot show that its remote work stopped", path, `operation "op-1"`, "attempt 3"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal("a driver that does not observe its remote side must need the stop proof", want, err)
		}
	}
	writeStopProof(t, "ctx-1", binding, r)
	if err = check(binding, r); err != nil {
		t.Fatal("a valid stop proof must admit a stopped worker of a step whose remote side is not observed", err)
	}
	folded := plan.Step{ID: "AddonBinding/lb on OpenShiftCluster/ocp-east/operator", Action: "direct", Request: "req"}
	if err = check(folded, r); err == nil || !strings.Contains(err.Error(), "ended on this controller, but this step has no driver to observe its remote work") || !strings.Contains(err.Error(), protected.Stopped.Path("ctx-1", digest(folded.ID))) {
		t.Fatal("a step without a driver must name that and its stop proof", err)
	}

	process(900010, "ssh", "40", "HOME=/x", nativeexec.WorkerVariable+"="+worker.Marker)
	for _, s := range []plan.Step{install, binding} {
		err = check(s, r)
		if err == nil || !strings.Contains(err.Error(), "attempt 3 of operation op-1 still runs") || !strings.Contains(err.Error(), "900010 (ssh, group 900010, session 900001)") || !strings.Contains(err.Error(), "sudo kill 900010") {
			t.Fatal("a live marked process must block by its id, name, group and session, even past a valid stop proof", s.ID, err)
		}
	}

	process(900001, "bootwright", "5")
	if err = check(install, r); err == nil || !strings.Contains(err.Error(), "900001 (bootwright, group 900001, session 900001), 900010 (ssh") || !strings.Contains(err.Error(), "sudo kill 900001 900010") {
		t.Fatal("the dispatching process must keep the attempt alive and be stopped with the rest", err)
	}

	r.Worker.Boot = "boot-0"
	if err = check(install, r); err != nil {
		t.Fatal("a reboot since the dispatch ends every process of the attempt", err)
	}
	r.Worker.Boot = "boot-1"
	if err = check(plan.Step{ID: "AddonBinding/lb on OpenShiftCluster/ocp-east/pool", Action: "k8s", Request: "req"}, r); err == nil || !strings.Contains(err.Error(), "still runs") {
		t.Fatal("a live marked process of a step without a driver did not block", err)
	}

	if os.Geteuid() != 0 {
		if err = os.RemoveAll(filepath.Join(root, "900001")); err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(filepath.Join(root, "900010", "environ"), 0); err != nil {
			t.Fatal(err)
		}
		if err = check(install, r); err == nil || !strings.Contains(err.Error(), "has a worker that Bootwright cannot check (the environment of process 900010 cannot be read)") {
			t.Fatal("an unreadable process of the worker proved its stop", err)
		}
		writeStopProof(t, "ctx-1", install, r)
		if err = check(install, r); err != nil {
			t.Fatal("past an unreadable process only the stop proof admits, and a valid one does", err)
		}
	}

	r.Worker = nil
	driverless := plan.Step{ID: "Machine/m-1", Action: "create", Request: "req"}
	if err = check(driverless, r); err == nil || !strings.Contains(err.Error(), protected.Stopped.Path("ctx-1", digest(driverless.ID))) || !strings.Contains(err.Error(), "this step has no driver to observe its remote work") {
		t.Fatal("a step without a driver was admitted, or its refusal does not name the stop proof", err)
	}
	// Proves: DESTROY-60
	writeStopProof(t, "ctx-1", driverless, r)
	if err = check(driverless, r); err != nil {
		t.Fatal("a stop proof did not admit a step without a driver, such as a run step that retires with its target", err)
	}
	other := plan.Step{ID: "Machine/m-2", Action: "create", Request: "req"}
	drivers[other.ID] = observedFixture{}
	err = check(other, r)
	path = protected.Stopped.Path("ctx-1", digest(other.ID))
	for _, want := range []string{"recorded no worker identity", path, `step "` + other.ID + `"`, `operation "op-1"`, "attempt 3", `request "req"`, `pin "pin"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal("a record without a worker identity must name the stop proof and its values", want, err)
		}
	}
}

type localStopFixture struct{ engine.Driver }

type observedFixture struct{ engine.Driver }

func (observedFixture) ObservesRemoteWork() {}

// Proves: SAFETY-61
func TestOnlyDriversThatObserveTheirRemoteSideSelfAdmit(t *testing.T) {
	observed := map[string]engine.Driver{
		"clusterInstall": clusterInstall{},
		"inventoryStep":  &inventoryStep{},
	}
	for name, d := range observed {
		if _, ok := d.(engine.RemoteObserved); !ok {
			t.Error(name, "must observe its remote side")
		}
	}
}
