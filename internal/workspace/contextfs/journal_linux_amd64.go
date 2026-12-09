//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const journalSubtree = "journal"

// Keep attribution from delaying an admitted command on a busy journal.
const journalWait = 250 * time.Millisecond

func (v *lifecycleView) WriteContextJournal(ctx context.Context, write func(operationstore.Area) error) error {
	if v.leaseMode != syscall.LOCK_SH && v.leaseMode != syscall.LOCK_EX {
		return state("context journal writing requires a held context lease")
	}
	return v.withContextJournal(ctx, true, write)
}

func (v *lifecycleView) ReadContextJournal(ctx context.Context, read func(operationstore.Area) error) error {
	return v.withContextJournal(ctx, false, read)
}

// CloseContextJournal publishes under a shared root hold and the journal lock, never a lease.
func (s *Store) CloseContextJournal(ctx context.Context, identity lifecycle.ContextIdentity, write func(operationstore.Area) error) error {
	if !contextName(identity.Name) || write == nil {
		return state("closing a context journal requires a context and a writer")
	}
	return s.withRead(ctx, syscall.LOCK_SH, readScope{absent: contexts.AbsentContext(identity.Name), registered: true, name: identity.Name}, func(root *directory, registry contexts.Registry) error {
		record, err := readyLifecycleRecord(registry, identity.Name)
		if err != nil {
			return err
		}
		container, dir, err := openContext(root, record)
		if err != nil {
			return safeError(err)
		}
		defer container.File.Close()
		defer dir.File.Close()
		born, err := incarnation(record, dir)
		if err != nil {
			return err
		}
		if born != identity.Incarnation || record.OwnershipID != identity.OwnershipID {
			return state("context " + identity.Name + " was replaced before its journal closed")
		}
		active := true
		defer func() { active = false }()
		operations := &operationArea{store: s, subtree: "operations", context: dir, name: identity.Name, owner: record.OwnershipID, active: func() bool { return active }, readOnly: true}
		return safeError(withJournal(ctx, operations, true, write))
	})
}

func (s *Store) AdmitCommand(ctx context.Context, name string) error {
	if operationstore.CommandJournalOf(ctx) == nil {
		return nil
	}
	if !contextName(name) {
		return state("admitting a command requires a context")
	}
	return s.withRead(ctx, syscall.LOCK_SH, readScope{absent: contexts.AbsentContext(name), registered: true, name: name}, func(root *directory, registry contexts.Registry) error {
		record, err := readyLifecycleRecord(registry, name)
		if err != nil {
			return err
		}
		container, dir, err := openContext(root, record)
		if err != nil {
			return safeError(err)
		}
		defer container.File.Close()
		defer dir.File.Close()
		s.admitCommand(ctx, dir, record)
		return nil
	})
}

func (s *Store) admitCommand(ctx context.Context, dir *directory, record contexts.Record) {
	journal := operationstore.CommandJournalOf(ctx)
	if journal == nil {
		return
	}
	born, err := incarnation(record, dir)
	if err != nil {
		return
	}
	identity := lifecycle.ContextIdentity{Name: record.Name, Incarnation: born, OwnershipID: record.OwnershipID}
	journal.Admit(ctx, func(write func(operationstore.Area) error) error {
		active := true
		defer func() { active = false }()
		operations := &operationArea{store: s, subtree: "operations", context: dir, name: record.Name, owner: record.OwnershipID, active: func() bool { return active }, readOnly: true}
		return safeError(withJournal(ctx, operations, true, write))
	}, func(ctx context.Context, write func(operationstore.Area) error) error {
		return s.CloseContextJournal(ctx, identity, write)
	})
}

// Writers keep their context lease and lock only the journal directory, never
// across an effect; the area expires before the directory unlocks.
func (v *lifecycleView) withContextJournal(ctx context.Context, write bool, use func(operationstore.Area) error) error {
	return withJournal(ctx, v.operations, write, use)
}

func withJournal(ctx context.Context, operations *operationArea, write bool, use func(operationstore.Area) error) error {
	if err := operations.available(ctx, false); err != nil {
		return err
	}
	active := true
	journal := &operationArea{
		store: operations.store, subtree: journalSubtree, context: operations.context,
		name: operations.name, owner: operations.owner, active: func() bool { return active && operations.active() },
		readOnly: !write, cached: write,
	}
	call := func() error {
		defer func() { active = false }()
		return use(journal)
	}
	dir, release, err := journal.root(ctx, write)
	if !write && errors.Is(err, syscall.ENOENT) {
		journal.missingRoot = true
		return call()
	}
	if err != nil {
		return err
	}
	defer release()
	bounded, cancel := context.WithTimeout(ctx, journalWait)
	defer cancel()
	how := syscall.LOCK_SH
	if write {
		how = syscall.LOCK_EX
	}
	if err := awaitRootWithin(ctx, bounded, dir, how, func() string { return "context journal is held by another command" }); err != nil {
		return err
	}
	defer syscall.Flock(int(dir.File.Fd()), syscall.LOCK_UN)
	journal.heldRoot = dir
	if write {
		if err := journal.store.collectStages(ctx, dir, operationstore.MaxJournalEntries+maxContextStateStages,
			operationstore.MaxJournalRecordBytes, true, -1); err != nil {
			return err
		}
	}
	return call()
}

func (a *operationArea) HoldRecord(ctx context.Context, target string) (func(), error) {
	file, err := a.lockRecord(ctx, target, syscall.LOCK_SH)
	if err != nil {
		return nil, err
	}
	return sync.OnceFunc(func() { file.Close() }), nil
}

func (a *operationArea) RecordHeld(ctx context.Context, target string) (bool, error) {
	file, err := a.lockRecord(ctx, target, syscall.LOCK_EX)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, file.Close()
}

func (a *operationArea) lockRecord(ctx context.Context, target string, how int) (*os.File, error) {
	if err := a.available(ctx, false); err != nil {
		return nil, err
	}
	if a.subtree != journalSubtree || a.heldRoot == nil || !operationstore.IsJournalRecordName(target) {
		return nil, state("only a journal event under the journal lock can be held")
	}
	file, ok := kernel.OpenHolder(a.heldRoot, target, operationstore.MaxJournalRecordBytes)
	if !ok {
		return nil, state("context journal event " + target + " cannot be opened to hold")
	}
	if err := syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// journalEntries checks the flat subtree; a read skips unpublished stages.
func (a *operationArea) journalEntries(ctx context.Context, target string, includeStages bool) ([]operationstore.Entry, error) {
	if target != "" {
		return nil, state("context journal has no nested directories")
	}
	dir, release, err := a.root(ctx, false)
	if err != nil {
		return nil, err
	}
	defer release()
	names, err := kernel.DirectoryNames(dir, operationstore.MaxJournalEntries+maxContextStateStages)
	if err != nil {
		return nil, state("context journal directory cannot be listed")
	}
	var entries []operationstore.Entry
	stages, records := 0, 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stage := stageName(name, true)
		if !stage && !operationstore.IsJournalRecordName(name) {
			return nil, unsafeEntry(dir, name, errors.New("its name is not a context journal record"))
		}
		stat, present, err := a.resolveEntry(ctx, dir, name)
		if err != nil {
			return nil, unsafeEntry(dir, name, err)
		}
		if !present {
			continue
		}
		if stat.Dev != dir.Identity.Dev || !kernel.Private(stat, syscall.S_IFREG, dir.Identity.Uid, dir.Identity.Gid) ||
			stat.Size > operationstore.MaxJournalRecordBytes {
			return nil, unsafeEntry(dir, name, errors.New("the journal requires a bounded private file on its own device"))
		}
		if stage {
			stages++
			if stages > maxContextStateStages {
				return nil, state("context journal publication stages exceed their limit")
			}
			if !includeStages {
				continue
			}
		} else {
			records++
			if records > operationstore.MaxJournalEntries {
				return nil, state("context journal records exceed their limit")
			}
		}
		entries = append(entries, operationstore.Entry{Name: name, Size: stat.Size})
	}
	return entries, nil
}
