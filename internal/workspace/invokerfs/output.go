package invokerfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/workspace/gitexec"
	"golang.org/x/sys/unix"
)

const outputMode = "__bootwright_output"

var (
	ErrNotEmpty = errors.New("output directory must be empty")
	ErrExists   = errors.New("output file already exists, name a file that does not exist")
)

// Writer exports only the requested data. A sudo invocation sends it
// through an anonymous pipe to a process running as the verified invoker.
// The controller does not create or chown files in the operator's tree.
type Writer struct {
	Invoker *Account
}

type File struct {
	Data       []byte
	Executable bool
}

func (w Writer) File(ctx context.Context, name string, data []byte) error {
	return w.write(ctx, "file", name, data)
}

func (w Writer) Package(ctx context.Context, name string, files map[string]File) error {
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	return w.write(ctx, "package", name, data)
}

type cloneSource struct {
	Bundle []byte
	Remote string
}

func (w Writer) Clone(ctx context.Context, name string, bundle []byte, remote string) error {
	data, err := json.Marshal(cloneSource{bundle, remote})
	if err != nil {
		return err
	}
	return w.write(ctx, "clone", name, data)
}

func (w Writer) write(ctx context.Context, kind, name string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a := w.Invoker
	if a == nil || a.UID == os.Geteuid() {
		return write(ctx, kind, name, data)
	}
	if os.Geteuid() != 0 || a.UID <= 0 || a.GID < 0 {
		return errors.New("invalid output account")
	}
	full, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	cmd := nativeexec.Helper(outputMode, nativeexec.Account{UID: uint32(a.UID), GID: uint32(a.GID), Groups: a.Groups})
	cmd.Args = append(cmd.Args, kind, full)
	cmd.Stdin = bytes.NewReader(data)
	result := nativeexec.Run(ctx, cmd)
	if result.Succeeded() {
		return nil
	}
	if result.Outcome == nativeexec.Exited && result.ExitCode == 2 {
		return ErrNotEmpty
	}
	if result.Outcome == nativeexec.Exited && result.ExitCode == 3 {
		return ErrExists
	}
	return errors.New("cannot export to the invoking account")
}

func ServeOutput(args []string) (bool, int) {
	if len(args) == 0 || args[0] != outputMode {
		return false, 0
	}
	if len(args) != 3 || os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || !filepath.IsAbs(args[2]) {
		return true, 1
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return true, 1
	}
	defer clear(data)
	err = write(context.Background(), args[1], args[2], data)
	if errors.Is(err, ErrNotEmpty) {
		return true, 2
	}
	if errors.Is(err, ErrExists) {
		return true, 3
	}
	if err != nil {
		return true, 1
	}
	return true, 0
}

func write(ctx context.Context, kind, name string, data []byte) error {
	if kind == "file" {
		return publishFile(name, data)
	}
	if kind != "package" && kind != "clone" {
		return errors.New("unknown output type")
	}
	name = filepath.Clean(name)
	flags := uint(unix.RENAME_NOREPLACE)
	if info, err := os.Lstat(name); err == nil {
		if !info.IsDir() {
			return ErrNotEmpty
		}
		folder, err := os.Open(name)
		if err != nil {
			return err
		}
		_, err = folder.Readdirnames(1)
		folder.Close()
		if !errors.Is(err, io.EOF) {
			return ErrNotEmpty
		}
		flags = 0
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(name), ".bootwright-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tree := filepath.Join(tmp, "tree")
	if kind == "clone" {
		bundle := filepath.Join(tmp, "history.bundle")
		var source cloneSource
		if json.Unmarshal(data, &source) != nil || len(source.Bundle) == 0 {
			return errors.New("invalid clone source")
		}
		if err = os.WriteFile(bundle, source.Bundle, 0600); err != nil {
			return err
		}
		if err = checkout(ctx, tmp, source.Remote); err != nil {
			return err
		}
		if err = os.Chmod(tree, 0700); err != nil {
			return err
		}
	} else {
		var files map[string]File
		if err = json.Unmarshal(data, &files); err != nil {
			return err
		}
		for path, file := range files {
			if !fs.ValidPath(path) || path == "." {
				return errors.New("invalid package path")
			}
			target := filepath.Join(tree, path)
			if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return err
			}
			mode := os.FileMode(0600)
			if file.Executable {
				mode = 0700
			}
			if err = os.WriteFile(target, file.Data, mode); err != nil {
				return err
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// The kernel also refuses a directory that gained a file since review.
	err = unix.Renameat2(unix.AT_FDCWD, tree, unix.AT_FDCWD, name, flags)
	if errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
		return ErrNotEmpty
	}
	return err
}

func checkout(ctx context.Context, dir, remote string) error {
	// The only source is the bundle in the private staging directory.
	// Drop the temporary remote before the working tree becomes visible.
	actions := [][]string{
		{"clone", "--template=", "--no-tags", "--", "./history.bundle", "tree"},
		{"-C", "tree", "remote", "remove", "origin"},
	}
	if remote != "" {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(remote, "%?#\r\n\\") || !strings.HasSuffix(u.Path, ".git") {
			return errors.New("invalid published remote")
		}
		actions = append(actions, []string{"-C", "tree", "remote", "add", "origin", remote})
	}
	for _, args := range actions {
		if result := nativeexec.Run(ctx, checkoutCommand(dir, args)); !result.Succeeded() {
			return errors.New("local Git checkout failed")
		}
	}
	return nil
}

func checkoutCommand(dir string, args []string) nativeexec.Command {
	lead, env := gitexec.Hardened("/dev/null", "/dev/null")
	return nativeexec.Command{
		Path: gitexec.Path, Dir: dir,
		Args: slices.Concat(lead, args),
		Env:  append(env, "GIT_ALLOW_PROTOCOL=file"),
	}
}

// Publish a completed private file without replacing any existing path.
func publishFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".bootwright-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Link(f.Name(), path); errors.Is(err, fs.ErrExist) {
		return ErrExists
	} else if err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
