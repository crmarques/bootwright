package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/runbook"
)

// runbookCommand writes how a person does the first build.
func runbookCommand(s *session) error {
	folder, err := filepath.Abs(s.get("--to"))
	if err != nil {
		return err
	}
	place, in, err := s.today()
	if err != nil {
		return err
	}
	s.notes = append(s.notes, in.Model.Notes...)
	if err := build.Free(s.context, in.Model); err != nil {
		return err
	}
	commit, err := s.context.LastChange(s.ctx, in.Commit)
	if err != nil {
		return err
	}
	book, err := runbook.Make(s.ctx, runbook.Input{
		Context: s.context.Name, ID: s.context.ID, Repository: s.context.Repository, Commit: commit, Files: in.Files, Model: in.Model,
		Calls: place, Services: s.Host.Base() + "/services/" + s.context.Name, Direct: direct(in.Model, ownProfile(in.Model)),
	})
	if err != nil {
		return err
	}
	if err := s.asCaller(func() error { return book.Write(folder) }); err != nil {
		return err
	}
	s.done(map[string]any{"folder": folder, "files": len(book)}, "The runbook is in "+folder+".",
		"Read "+filepath.Join(folder, "README.md")+". Use the runbook or `bootwright apply`, never both at the same time.")
	return nil
}

// asCaller does file work with the rights of the person who called. So what it makes is theirs, and no link in a folder of
// theirs leads root to other files. The work starts no goroutine and no program: only its own thread has these rights.
func (s *session) asCaller(work func() error) error {
	if s.User == os.Geteuid() {
		return work()
	}
	group, err := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err != nil {
		return fmt.Errorf("sudo did not name the group of the account %d", s.User)
	}
	ended := make(chan error)
	go func() {
		runtime.LockOSThread() // nothing unlocks it, so the thread ends with this work
		_, _, failed := unix.RawSyscall(unix.SYS_SETGROUPS, 0, 0, 0)
		unix.SetfsgidRetGid(group)
		unix.SetfsuidRetUid(s.User)
		if now, _ := unix.SetfsuidRetUid(-1); failed != 0 || now != s.User {
			ended <- errors.New("root cannot take the file rights of your account")
			return
		}
		ended <- work()
	}()
	return <-ended
}
