package runner

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/nativeexec"
)

// Proves: SAFETY-60
func TestRunnerProcessesCarryTheAttemptMarker(t *testing.T) {
	mark := nativeexec.WorkerVariable + "=m-9"
	ctx := nativeexec.WithWorker(t.Context(), "m-9")
	out, err := Cluster{config: []byte("apiVersion: v1\n"), binary: "/usr/bin/env"}.run(ctx, nil)
	if err != nil || !slices.Contains(strings.Split(strings.TrimSpace(string(out)), "\n"), mark) {
		t.Fatal("a cluster tool did not inherit the marker", string(out), err)
	}
	if out, err = (Cluster{config: []byte("apiVersion: v1\n"), binary: "/usr/bin/env"}).run(t.Context(), nil); err != nil || strings.Contains(string(out), nativeexec.WorkerVariable) {
		t.Fatal("a cluster tool outside an attempt carries a marker", string(out), err)
	}
	if env := adapterEnvironment(ctx, "/job"); !slices.Contains(env, mark) || !slices.Contains(env, "HOME=/job") {
		t.Fatal("the playbook supervisor does not carry the marker", env)
	}
}
