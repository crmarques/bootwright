package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/git"
)

// format is the number in every file of a context. Another number means another build of Bootwright (CONTEXT-10). It is 2
// since a record names its try and those that it uses.
const format = 2

// unfinished begins the name of what a writer has not finished yet. A reader leaves such a name out, and the next
// command that changes something removes it.
const unfinished = ".unfinished-"

// writeFile replaces a file completely or not at all. When it returns, the new content is on the disk.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), unfinished)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	cut.At("created")
	if _, err = f.Write(data); err == nil {
		cut.At("written")
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	cut.At("synced")
	return changeFolder(filepath.Dir(path), func() error { return os.Rename(f.Name(), path) })
}

// changeFolder changes a name in a folder while nobody lists it, and brings it to the disk. Some file systems leave a
// file out of a list when it gets a new name meanwhile. The change is safe without that too, so a reader that was stopped
// cannot stop the work.
func changeFolder(path string, change func() error) error {
	dir, err := git.LockFolder(path, unix.LOCK_EX)
	if err != nil && !git.Busy(err) {
		return err
	}
	err = change()
	dir.Close()
	if err != nil {
		return err
	}
	cut.At("renamed")
	return syncFolder(path)
}

// syncFolder brings the names in a folder to the disk. Some file systems, for example of a network, do not know that.
func syncFolder(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.Sync(); errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	return err
}

// syncTree brings a new folder with everything in it to the disk.
func syncTree(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return unix.Syncfs(int(dir.Fd()))
}

// removeUnfinished takes away what a killed command left in a folder.
func removeUnfinished(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), unfinished) {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// readFile reads a private file of a context. A link, a file of another account and one that others may read count as
// damaged: Bootwright writes none of them.
func readFile(path string) ([]byte, error) {
	f, err := openPrivate(path, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func openPrivate(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	// It has no name any more when another command has just replaced it. It is complete all the same.
	if err == nil && (info.Mode() != 0o600 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid()) {
		err = notPrivate("it is no private file of this account")
	} else if err == nil && info.Sys().(*syscall.Stat_t).Nlink > 1 {
		err = errLinked
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// encode gives the text of a file of a context.
func encode(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	return append(data, '\n'), err
}

// decode accepts only what encode writes, byte for byte. So an unknown member, one that is there twice, other
// letters and anything after the end are refused, and nothing is lost without a word.
func decode(data []byte, v any) error {
	var head struct{ Format int }
	if json.Unmarshal(data, &head) == nil && head.Format != format {
		return otherFormat(head.Format)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("it is cut or changed: %v", err)
	}
	if again, err := encode(v); err != nil || !bytes.Equal(again, data) {
		return errors.New("it is not as Bootwright wrote it")
	}
	return nil
}

// notPrivate says that another account had access. The content can be good all the same.
type notPrivate string

func (e notPrivate) Error() string { return string(e) }

// errLinked says that a change under another name would change this file too.
var errLinked = errors.New("it has a second name (a hard link), for example in a backup that `cp -al` made")

// otherFormat is the format of another build of Bootwright.
type otherFormat int

func (e otherFormat) Error() string {
	return fmt.Sprintf("it has the format %d, and this build of Bootwright knows only %d", int(e), format)
}

// damaged refuses a part of a context. The specs give the remedy, which ends with the last export. A smaller problem has
// its own remedy, because an import loses what came after the export.
func damaged(path string, err error) *fail.Error {
	next := ""
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = errors.New("it is missing")
	case errors.As(err, new(notPrivate)):
		next = fmt.Sprintf("Keep it, and find out who had access. When it was only a mistake, run `chown -R root:root %[1]s` and `chmod -R a-x,u=rwX,go= %[1]s` as root. "+
			"Otherwise copy the folder of the context to a safe place, and import the last export after `bootwright context delete --abandon`.", path)
	case errors.Is(err, errLinked):
		next = fmt.Sprintf("When no command of Bootwright runs on this host, give each such file its own copy, as root: "+
			"`find %s -type f -links +1 -exec cp -a {} {}.new \\; -exec mv {}.new {} \\;`.", filepath.Dir(path))
	case errors.As(err, new(otherFormat)):
		next = "Keep it, and use the build of Bootwright that wrote it."
	case errors.As(err, new(syscall.Errno)):
		next = "Keep it. Remove the cause that the message names, then run the command again."
	}
	e := fail.New("context.damaged", "%s cannot be used: %v", path, err)
	e.Next = next
	return e
}

var unitName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ./@_-]{0,999}$`)

// slug makes a file name of a unit: readable, safe, never too long, and different for each unit.
func slug(unit string) string {
	readable := strings.Map(func(c rune) rune {
		if c == '/' || c == ' ' {
			return '_'
		}
		return c
	}, unit)
	return fmt.Sprintf("%.120s-%.6x", readable, sha256.Sum256([]byte(unit)))
}
