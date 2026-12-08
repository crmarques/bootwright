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

// A crash between a job's birth and its rename leaves a birth directory no
// run will claim; the next sweep removes it.
func TestASweepRemovesAJobBirthACrashLeft(t *testing.T) {
	parent, scratch := t.TempDir(), t.TempDir()
	birth := filepath.Join(parent, jobBirthPrefix+"1234")
	if err := os.Mkdir(birth, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(birth, jobLockName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := sweepJobs(parent, scratch, os.Geteuid()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(birth); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the sweep left the crashed birth: %v", err)
	}
}

// Sweeping and claiming hold one lock, so two controller runs started together
// never both find the parent empty and both claim a job.
func TestTheSweepAndTheClaimHoldTheJobsLock(t *testing.T) {
	parent, scratch := t.TempDir(), t.TempDir()
	held, err := os.OpenFile(filepath.Join(parent, jobsLockName), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	claimed := make(chan error, 1)
	go func() {
		job, err := sweepAndClaim(context.Background(), parent, scratch, os.Geteuid())
		if err == nil {
			job.lock.Close()
		}
		claimed <- err
	}()
	select {
	case err := <-claimed:
		t.Fatalf("a claim went ahead while another run held the jobs lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	_ = syscall.Flock(int(held.Fd()), syscall.LOCK_UN)
	if err := <-claimed; err != nil {
		t.Fatalf("the claim after the lock was released returned %v", err)
	}
}

// A run waiting for another run's sweep ends with its own cancellation: a
// stuck sweep never holds every later run uncancellably.
func TestAClaimWaitingForTheJobsLockEndsWithItsContext(t *testing.T) {
	parent, scratch := t.TempDir(), t.TempDir()
	held, err := os.OpenFile(filepath.Join(parent, jobsLockName), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	claimed := make(chan error, 1)
	go func() {
		_, err := sweepAndClaim(ctx, parent, scratch, os.Geteuid())
		claimed <- err
	}()
	select {
	case err := <-claimed:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the canceled claim returned %v, want its cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a claim waiting for the jobs lock ignored its cancellation")
	}
}

// A file whose status cannot be read is not private, and reading it panics
// nothing.
func TestAFileWhoseStatusCannotBeReadIsNotPrivate(t *testing.T) {
	file, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if privateFile(file, os.Geteuid()) {
		t.Fatal("a closed file read as private")
	}
}
