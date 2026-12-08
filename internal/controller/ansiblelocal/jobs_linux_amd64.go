package ansiblelocal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

const (
	jobBirthPrefix = "bootwright-controller-new-"
	jobPrefix      = "bootwright-controller-run-"
	scratchPrefix  = "bootwright-controller-scratch-"
	jobLockName    = "lock"
	jobsLockName   = "bootwright-controller.lock"
	settlePoll     = 10 * time.Millisecond
)

type controllerJob struct {
	path, scratch string
	lock          *os.File
}

func sweepAndClaim(ctx context.Context, jobParent, scratchParent string, owner int) (controllerJob, error) {
	jobs, err := os.OpenFile(filepath.Join(jobParent, jobsLockName), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return controllerJob{}, failure("controller.install", "private Ansible invocation storage is unavailable")
	}
	defer jobs.Close()
	if !privateFile(jobs, owner) {
		return controllerJob{}, failure("controller.install", "private Ansible invocation storage is unavailable")
	}
	if err := lockJobs(ctx, jobs); err != nil {
		return controllerJob{}, err
	}
	if err := sweepJobs(jobParent, scratchParent, owner); err != nil {
		return controllerJob{}, err
	}
	claimed, err := claimJob(jobParent)
	if err != nil {
		return controllerJob{}, failure("controller.install", "private Ansible invocation storage is unavailable")
	}
	return claimed, nil
}

func claimJob(parent string) (controllerJob, error) {
	birth, err := os.MkdirTemp(parent, jobBirthPrefix)
	if err != nil {
		return controllerJob{}, err
	}
	lock, err := os.OpenFile(filepath.Join(birth, jobLockName), os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err == nil {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	path := filepath.Join(parent, jobPrefix+strings.TrimPrefix(filepath.Base(birth), jobBirthPrefix))
	if err == nil {
		err = os.Rename(birth, path)
	}
	if err != nil {
		if lock != nil {
			lock.Close()
		}
		os.RemoveAll(birth)
		return controllerJob{}, err
	}
	return controllerJob{path: path, lock: lock}, nil
}

func (job controllerJob) suffix() string {
	return strings.TrimPrefix(filepath.Base(job.path), jobPrefix)
}

func (job controllerJob) settle(bound time.Duration) {
	probe, err := os.OpenFile(filepath.Join(job.path, jobLockName), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	syscall.ForkLock.RLock()
	job.lock.Close()
	syscall.ForkLock.RUnlock()
	if err != nil {
		return
	}
	defer probe.Close()
	deadline := time.Now().Add(bound)
	for !lockFree(probe) {
		if !time.Now().Before(deadline) {
			return
		}
		time.Sleep(settlePoll)
	}
	if job.scratch != "" {
		os.RemoveAll(job.scratch)
	}
	os.RemoveAll(job.path)
}

func lockFree(lock *os.File) bool {
	err := syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if err == nil {
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	}
	return err == nil
}

func sweepJobs(jobParent, scratchParent string, owner int) error {
	entries, err := os.ReadDir(jobParent)
	if err != nil {
		return failure("controller.install", "private Ansible invocation storage is unavailable")
	}
	for _, entry := range entries {
		if birth, crashed := strings.CutPrefix(entry.Name(), jobBirthPrefix); crashed && birth != "" {
			if _, private := privateDirectory(filepath.Join(jobParent, entry.Name()), owner); private {
				os.RemoveAll(filepath.Join(jobParent, entry.Name()))
			}
			continue
		}
		suffix, ok := strings.CutPrefix(entry.Name(), jobPrefix)
		if !ok || suffix == "" {
			continue
		}
		path := filepath.Join(jobParent, entry.Name())
		lock, ok := privateLock(path, owner)
		if !ok {
			continue
		}
		free := lockFree(lock)
		lock.Close()
		if !free {
			return &prerequisites.ScopedFailure{
				Code:       "controller.conflict",
				Message:    "an earlier controller run's processes still run and hold its job lock " + filepath.Join(path, jobLockName),
				Correction: "Wait for them to end, or end the processes that hold " + filepath.Join(path, jobLockName) + ", then repeat this command",
				Command:    "repeat this command",
			}
		}
		scratch, _ := filepath.Glob(filepath.Join(scratchParent, scratchPrefix+suffix+"-*"))
		for _, directory := range scratch {
			if _, private := privateDirectory(directory, owner); private {
				os.RemoveAll(directory)
			}
		}
		os.RemoveAll(path)
	}
	return nil
}

func privateDirectory(path string, owner int) (*syscall.Stat_t, bool) {
	listed, err := os.Lstat(path)
	if err != nil || !listed.IsDir() {
		return nil, false
	}
	stat, ok := listed.Sys().(*syscall.Stat_t)
	return stat, ok && int(stat.Uid) == owner && stat.Mode&0077 == 0
}

func privateLock(job string, owner int) (*os.File, bool) {
	if _, ok := privateDirectory(job, owner); !ok {
		return nil, false
	}
	lock, err := os.OpenFile(filepath.Join(job, jobLockName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	if !privateFile(lock, owner) {
		lock.Close()
		return nil, false
	}
	return lock, true
}

func privateFile(file *os.File, owner int) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && int(stat.Uid) == owner && stat.Mode&0077 == 0
}

func lockJobs(ctx context.Context, jobs *os.File) error {
	for {
		err := syscall.Flock(int(jobs.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR):
			return failure("controller.install", "private Ansible invocation storage is unavailable")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(settlePoll):
		}
	}
}
