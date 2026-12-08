//go:build linux && amd64

package ansiblelocal

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

// A controller run's tree that outlived its invocation still holds its job
// lock, which the next controller run tests before any effect: it refuses
// until that tree ends, then sweeps the job with its scratch and runs.
func TestAControllerRunsSuccessorRefusesWhileItsTreeHoldsTheLock(t *testing.T) {
	launch, request, boundary := runnerFixture(t, "complete")
	earlier, err := claimJob(boundary.jobParent)
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(boundary.scratchParent, scratchPrefix+earlier.suffix()+"-1")
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	orphan := exec.Command("/bin/sleep", "30")
	orphan.ExtraFiles = []*os.File{earlier.lock}
	if err := orphan.Start(); err != nil {
		t.Fatal(err)
	}
	defer orphan.Process.Kill()
	earlier.lock.Close()
	successor := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := runProcess(ctx, launch, treeOf(request), request, func(context.Context, []string) error { return nil }, nil, nil, boundary)
		return err
	}
	var scoped *prerequisites.ScopedFailure
	if err := successor(); !errors.As(err, &scoped) || scoped.Code != "controller.conflict" {
		t.Fatalf("the successor beside a running tree returned %v, want controller.conflict", err)
	}
	if _, err := os.Stat(earlier.path); err != nil {
		t.Fatalf("the refused successor removed the held job: %v", err)
	}
	_ = orphan.Process.Signal(syscall.SIGKILL)
	_ = orphan.Wait()
	if err := successor(); err != nil {
		t.Fatalf("the successor after the tree ended returned %v", err)
	}
	for _, gone := range []string{earlier.path, scratch} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s survived the sweep: %v", gone, err)
		}
	}
}

// A job whose processes outlive the run's settle stays for the next sweep.
func TestAHeldJobIsKeptPastItsSettle(t *testing.T) {
	parent := t.TempDir()
	job, err := claimJob(parent)
	if err != nil {
		t.Fatal(err)
	}
	holder := exec.Command("/bin/sleep", "30")
	holder.ExtraFiles = []*os.File{job.lock}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer holder.Process.Kill()
	job.settle(50 * time.Millisecond)
	if _, err := os.Stat(job.path); err != nil {
		t.Fatalf("a held job was removed at its settle: %v", err)
	}
}
