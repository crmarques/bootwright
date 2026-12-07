//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// maxBoundedRuns is how many bounded runs one context's runs area keeps. Each
// run's retained output is bounded at operationstore.MaxAdapterOutputBytes.
const maxBoundedRuns = 16

const (
	runsSubtree       = "runs"
	runPrefix         = "run-"
	outputSuffix      = ".output"
	maxRunAllocations = 16
	runHoldAttempts   = 16
	runHoldPoll       = time.Millisecond
)

func outputNumber(name, prefix string) (int, bool) {
	digits, found := strings.CutPrefix(name, prefix)
	if !found {
		return 0, false
	}
	if digits, found = strings.CutSuffix(digits, outputSuffix); !found {
		return 0, false
	}
	number, err := reconciliation.ParseNumber(digits)
	return number, err == nil
}

func outputName(prefix string, number int) (string, error) {
	digits, err := reconciliation.FormatNumber(number)
	return prefix + digits + outputSuffix, err
}

// OpenRun creates the next run's file exclusively and transfers its shared
// lock to the caller. A failure leaves no file this call created.
func (r *lifecycleRun) OpenRun(ctx context.Context, hold *lifecycle.RunHold) (string, error) {
	if hold == nil {
		return "", state("bounded run output requires a hold")
	}
	var output string
	err := hold.Keep(func() (func() error, error) {
		if err := r.runs.available(ctx, true); err != nil {
			return nil, err
		}
		runs, release, err := r.runs.root(ctx, true)
		if err != nil {
			return nil, err
		}
		defer release()
		name, run, err := r.runs.store.openNextRun(ctx, runs)
		if err != nil {
			return nil, err
		}
		r.mutex.Lock()
		defer r.mutex.Unlock()
		if r.released {
			discardRun(runs, name, run)
			return nil, state("bounded lifecycle run capability has closed")
		}
		output = name
		return run.Close, nil
	})
	if errors.Is(err, lifecycle.ErrRunHoldClosed) {
		err = state(err.Error())
	}
	return output, err
}

func (r *lifecycleRun) release() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.released = true
}

// openNextRun numbers the next run one past the highest the area holds or
// just retired, so a number is never reused while the area lives.
func (s *Store) openNextRun(ctx context.Context, runs *directory) (string, *os.File, error) {
	highest, err := s.retireRuns(ctx, runs)
	if err != nil {
		return "", nil, err
	}
	for attempt := 1; attempt <= maxRunAllocations; attempt++ {
		name, err := outputName(runPrefix, highest+attempt)
		if err != nil {
			return "", nil, contextfsRunsExhausted.Fail("bounded run numbers are exhausted in "+runs.Path,
				"remove "+runs.Path+", then repeat the command")
		}
		run, err := s.createRun(ctx, runs, name)
		if errors.Is(err, syscall.EEXIST) {
			continue
		}
		return name, run, err
	}
	return "", nil, state("bounded run output could not be created exclusively in " + runs.Path)
}

// retireRuns removes the lowest-numbered runs no live run holds until fewer
// than maxBoundedRuns remain, and reports the highest number it listed. Every
// entry not named as a run is neither counted nor removed.
func (s *Store) retireRuns(ctx context.Context, runs *directory) (int, error) {
	names, err := kernel.DirectoryNames(runs, maxOperationEntries)
	if err != nil {
		return 0, state("bounded run storage cannot be listed: " + runs.Path)
	}
	numbers := []int{}
	for _, name := range names {
		if number, valid := outputNumber(name, runPrefix); valid {
			numbers = append(numbers, number)
		}
	}
	slices.Sort(numbers)
	highest, remaining, removed := 0, len(numbers), false
	if len(numbers) != 0 {
		highest = numbers[len(numbers)-1]
	}
	for _, number := range numbers {
		if remaining < maxBoundedRuns {
			break
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		name, _ := outputName(runPrefix, number)
		if retireRun(runs, name) {
			removed, remaining = true, remaining-1
		}
	}
	if removed {
		if err := s.syncDirectory(ctx, runs); err != nil {
			return 0, err
		}
	}
	return highest, nil
}

// retireRun removes one run only while this call holds it exclusively and it
// is the area's own private, singly linked regular file. It reports whether
// the run is gone.
func retireRun(runs *directory, name string) bool {
	file, err := kernel.OpenRelative(runs, name, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	stat, err := kernel.StatHandle(file)
	if err != nil || !kernel.Private(stat, syscall.S_IFREG, runs.Identity.Uid, runs.Identity.Gid) || stat.Dev != runs.Identity.Dev {
		return false
	}
	if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return unlinkVerified(runs, name, stat, false) == nil
}

// createRun creates one run's file exclusively and holds it shared, so a
// retention running beside it never removes it. A file another retention
// removed before the hold was taken refuses, and any failure once the file
// exists removes it.
func (s *Store) createRun(ctx context.Context, runs *directory, name string) (*os.File, error) {
	if err := s.checkpoint(ctx, checkpointCreateFile); err != nil {
		return nil, err
	}
	if err := runs.Verify(); err != nil {
		return nil, err
	}
	location := filepath.Join(runs.Path, name)
	run, err := kernel.OpenRelative(runs, name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL, 0600)
	if errors.Is(err, syscall.EEXIST) {
		return nil, err
	}
	if err != nil {
		return nil, state("bounded run output could not be created exclusively: " + location)
	}
	created, err := kernel.StatHandle(run)
	if err != nil || !kernel.Private(created, syscall.S_IFREG, runs.Identity.Uid, runs.Identity.Gid) || created.Dev != runs.Identity.Dev {
		run.Close()
		discardCreated(runs, name, created)
		return nil, state("bounded run output is not a private file: " + location)
	}
	if holdRun(ctx, run) != nil {
		discardRun(runs, name, run)
		return nil, state("bounded run output could not be held: " + location)
	}
	if current, err := listedEntry(runs, name); err != nil || !kernel.SameIdentity(current, created) {
		run.Close()
		return nil, state("bounded run output was removed before it was held: " + location)
	}
	if err := s.syncDirectory(ctx, runs); err != nil {
		discardRun(runs, name, run)
		return nil, err
	}
	return run, nil
}

// holdRun waits out a liveness probe's or a retention's instant exclusive hold.
func holdRun(ctx context.Context, run *os.File) error {
	for attempt := 1; ; attempt++ {
		err := syscall.Flock(int(run.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) || attempt == runHoldAttempts {
			return err
		}
		timer := time.NewTimer(runHoldPoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// discardRun takes no context, so an interrupted run still cleans up.
func discardRun(runs *directory, name string, run *os.File) {
	stat, err := kernel.StatHandle(run)
	run.Close()
	if err == nil {
		discardCreated(runs, name, stat)
	}
}
