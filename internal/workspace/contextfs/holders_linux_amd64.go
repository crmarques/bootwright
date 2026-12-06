//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const (
	holdersSuffix      = "-holders"
	maxHolderRecord    = 4 << 10
	maxHolderEntries   = 1024
	maxHolderCommand   = 64
	holderRecordSuffix = ".json"
	holderStageSuffix  = ".partial"
	holderRootLock     = "root"
	holderLeaseLock    = "lease"
	holderExclusive    = "exclusive"
	holderShared       = "shared"
)

type holderRecord struct {
	Lock      string `json:"lock"`
	Mode      string `json:"mode"`
	Context   string `json:"context"`
	Directory uint64 `json:"directory"`
	Command   string `json:"command"`
	PID       int    `json:"pid"`
	Start     uint64 `json:"start"`
	Boot      string `json:"boot"`
	Acquired  string `json:"acquired"`
}

type heldBy struct {
	mode    string
	command string
	pid     int
	since   time.Time
	stopped bool
}

var holderSequence atomic.Uint64

func (s *Store) holdersPath() string {
	switch {
	case s.options.Holders != "":
		return s.options.Holders
	case s.options.Root == "":
		return HolderRoot
	}
	return strings.TrimSuffix(s.options.Root, "/") + holdersSuffix
}

func (s *Store) holderOwner() (uint32, uint32) {
	if s.options.Owner != nil && (s.options.Root != "" || s.options.Holders != "") {
		return s.options.Owner.UID, s.options.Owner.GID
	}
	return 0, 0
}

func (s *Store) openHolders(create bool) (*directory, error) {
	path := s.holdersPath()
	if !canonicalPath(path) || path == "/" {
		return nil, syscall.EINVAL
	}
	var admit func(*os.File) error
	if create {
		admit = func(*os.File) error { return nil }
	}
	file, err := kernel.WalkAbsolute(path, admit)
	if create && errors.Is(err, syscall.EEXIST) {
		file, err = kernel.WalkAbsolute(path, nil)
	}
	if err != nil {
		return nil, err
	}
	stat, err := kernel.StatHandle(file)
	uid, gid := s.holderOwner()
	if err != nil || !kernel.Private(stat, syscall.S_IFDIR, uid, gid) {
		file.Close()
		return nil, syscall.EPERM
	}
	return &directory{File: file, Path: path, Identity: stat}, nil
}

func holderCommand(command string) bool {
	if len(command) > maxHolderCommand {
		return false
	}
	for _, c := range command {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == ' ' || c == '-') {
			return false
		}
	}
	return true
}

func processStat(pid string) (state string, start uint64, err error) {
	data, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return "", 0, err
	}
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return "", 0, syscall.EINVAL
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return "", 0, syscall.EINVAL
	}
	start, err = strconv.ParseUint(fields[19], 10, 64)
	return fields[0], start, err
}

func bootID() (string, error) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(data)), err
}

func (s *Store) recordHolder(lock, mode, name string, inode uint64) func() {
	released := func() {}
	if !holderCommand(s.options.Command) {
		return released
	}
	pid := os.Getpid()
	_, start, err := processStat("self")
	if err != nil {
		return released
	}
	boot, err := bootID()
	if err != nil {
		return released
	}
	data, err := json.Marshal(holderRecord{Lock: lock, Mode: mode, Context: name, Directory: inode, Command: s.options.Command,
		PID: pid, Start: start, Boot: boot, Acquired: time.Now().UTC().Format(time.RFC3339)})
	if err != nil || len(data) > maxHolderRecord {
		return released
	}
	dir, err := s.openHolders(true)
	if err != nil {
		return released
	}
	sweepHolders(dir)
	base := strconv.Itoa(pid) + "-" + strconv.FormatUint(start, 10) + "-" + strconv.FormatUint(holderSequence.Add(1), 10)
	release, ok := kernel.PublishHolder(dir, base+holderStageSuffix, base+holderRecordSuffix, data)
	if !ok {
		dir.File.Close()
		return released
	}
	return sync.OnceFunc(func() {
		release()
		dir.File.Close()
	})
}

func sweepHolders(dir *directory) {
	kernel.SweepHolders(dir, maxHolderEntries, holderRecordSuffix, maxHolderRecord)
	kernel.SweepHolders(dir, maxHolderEntries, holderStageSuffix, maxHolderRecord)
}

func readHolder(dir *directory, name string) (holderRecord, bool) {
	file, ok := kernel.OpenHolder(dir, name, maxHolderRecord)
	if !ok {
		return holderRecord{}, false
	}
	defer file.Close()
	if !errors.Is(syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK) {
		return holderRecord{}, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxHolderRecord+1))
	if err != nil || len(data) > maxHolderRecord {
		return holderRecord{}, false
	}
	var record holderRecord
	if canonicaljson.DecodeClosed(data, &record) != nil {
		return holderRecord{}, false
	}
	return record, true
}

func (s *Store) holdersOf(lock, name string, inode uint64) []heldBy {
	dir, err := s.openHolders(false)
	if err != nil {
		return nil
	}
	defer dir.File.Close()
	boot, err := bootID()
	if err != nil {
		return nil
	}
	var held []heldBy
	for _, entry := range kernel.HolderNames(dir, maxHolderEntries, holderRecordSuffix) {
		record, ok := readHolder(dir, entry)
		if !ok || record.Lock != lock || record.Context != name || record.Directory != inode || record.Boot != boot || record.PID <= 0 || !holderCommand(record.Command) {
			continue
		}
		state, start, err := processStat(strconv.Itoa(record.PID))
		if err != nil || start != record.Start {
			continue
		}
		since, err := time.Parse(time.RFC3339, record.Acquired)
		if err != nil {
			continue
		}
		held = append(held, heldBy{mode: record.Mode, command: record.Command, pid: record.PID, since: since, stopped: state == "T" || state == "t"})
	}
	return held
}

func holderText(held []heldBy, unrecorded string) string {
	if len(held) == 0 {
		return unrecorded
	}
	named := make([]string, 0, len(held))
	for _, holder := range held {
		command := "bootwright"
		if holder.command != "" {
			command += " " + holder.command
		}
		pid := strconv.Itoa(holder.pid)
		text := command + " (pid " + pid + ", since " + holder.since.Local().Format("15:04:05")
		if holder.stopped {
			text += ", process stopped: resume it with kill -CONT " + pid + " or end it; the kernel then frees the lock"
		}
		named = append(named, text+")")
	}
	return "held by " + strings.Join(named, " and ")
}

func (s *Store) mutationHolders(name string, dir *directory) []contexts.Holder {
	var holders []contexts.Holder
	for _, holder := range s.holdersOf(holderLeaseLock, name, dir.Identity.Ino) {
		if holder.mode == holderExclusive {
			holders = append(holders, contexts.Holder{Command: holder.command, PID: holder.pid, Since: holder.since, Stopped: holder.stopped})
		}
	}
	return holders
}

func (s *Store) leaseHolder(name string, dir *directory) string {
	return holderText(s.holdersOf(holderLeaseLock, name, dir.Identity.Ino), "holder unknown")
}

func (s *Store) rootHolder(root *directory) string {
	return holderText(s.holdersOf(holderRootLock, "", root.Identity.Ino), "held by a read command or an unrecorded holder")
}

func (s *Store) holdRoot(ctx context.Context, root *directory) (func(), error) {
	if err := awaitRoot(ctx, s, root, syscall.LOCK_EX); err != nil {
		return nil, err
	}
	release := s.recordHolder(holderRootLock, holderExclusive, "", root.Identity.Ino)
	return sync.OnceFunc(func() {
		release()
		syscall.Flock(int(root.File.Fd()), syscall.LOCK_UN)
	}), nil
}

func (s *Store) contextHolder(record contexts.Record) string {
	return holderText(s.holdersOf(holderLeaseLock, record.Name, record.DirectoryInode), "holder unknown")
}

func (s *Store) namedBusy(err error, name string, dir *directory) error {
	var busy *kernel.BusyError
	if !errors.As(err, &busy) {
		return err
	}
	return kernel.Busy("context " + name + " is held by another command, " + s.leaseHolder(name, dir))
}

func (s *Store) removeIdleHolders() {
	path := s.holdersPath()
	dir, err := s.openHolders(false)
	if err != nil {
		return
	}
	sweepHolders(dir)
	dir.File.Close()
	parent, err := kernel.WalkAbsolute(filepath.Dir(path), nil)
	if err != nil {
		return
	}
	defer parent.Close()
	unlinkAt(&directory{File: parent, Path: filepath.Dir(path)}, filepath.Base(path), true)
}
