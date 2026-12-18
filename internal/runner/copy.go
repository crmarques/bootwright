package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/sftp"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/parallel"
)

var CopyRefused = errors.New("access.copy-refused")
var CopyUnknown = errors.New("access.copy-unknown")

type Copy struct {
	Destination string
	Directories []string
	Files       []desiredstate.SourceFile
	Overwrite   bool
}

func (h SSH) sftp(ctx context.Context) (*sftp.Client, func(), error) {
	args, release, err := h.files()
	if err != nil {
		return nil, nil, err
	}
	args = append(args, "-e", "none", "-T", "-s", "-p", strconv.Itoa(h.Port), "-l", h.User, "--", h.Address, "sftp")
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "LC_ALL=C"}
	in, err := cmd.StdinPipe()
	if err != nil {
		release()
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		release()
		return nil, nil, err
	}
	if err = nativeexec.Marked(ctx, cmd).Start(); err != nil {
		release()
		return nil, nil, err
	}
	client, err := sftp.NewClientPipe(out, in)
	stop := func() {
		_ = cmd.Process.Kill()
		if client != nil {
			_ = client.Close()
		}
		_ = cmd.Wait()
		release()
	}
	if err != nil {
		stop()
		if !matchesHostKey(ctx, h) {
			return nil, nil, Untrusted
		}
		return nil, nil, InvalidAccess
	}
	return client, stop, nil
}

func (c Copy) preflight(client *sftp.Client) error {
	dst := c.Destination
	if !path.IsAbs(dst) || path.Clean(dst) != dst || dst == "/" || strings.ContainsRune(dst, 0) {
		return CopyRefused
	}
	extension := "hardlink@openssh.com"
	if c.Overwrite {
		extension = "posix-rename@openssh.com"
	}
	if _, ok := client.HasExtension(extension); !ok {
		return CopyRefused
	}
	var parents []string
	for p := path.Dir(dst); p != "/"; p = path.Dir(p) {
		parents = append(parents, p)
	}
	slices.Reverse(parents)
	for _, p := range parents {
		info, err := client.Lstat(p)
		if err != nil || !info.IsDir() {
			return CopyRefused
		}
	}
	for _, dir := range c.Directories {
		if !fs.ValidPath(dir) {
			return CopyRefused
		}
		info, err := client.Lstat(path.Join(dst, dir))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() {
			return CopyRefused
		}
	}
	for _, f := range c.Files {
		if !fs.ValidPath(f.Path()) {
			return CopyRefused
		}
		info, err := client.Lstat(path.Join(dst, f.Path()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !c.Overwrite || !info.Mode().IsRegular() {
			return CopyRefused
		}
	}
	return nil
}

// The staging file and its final name share a directory. Hard linking
// provides an atomic no-replace operation even after a successful preflight.
func (c Copy) publish(client *sftp.Client, file desiredstate.SourceFile) error {
	dest := path.Join(c.Destination, file.Path())
	staged := path.Join(path.Dir(dest), ".bootwright-"+rand.Text())
	f, err := client.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	defer client.Remove(staged)
	if err = f.Chmod(0600 | os.FileMode(file.Mode()&0100)); err == nil {
		_, err = f.Write(file.Bytes())
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if c.Overwrite {
		return client.PosixRename(staged, dest)
	}
	return client.Link(staged, dest)
}

type CopyResult struct {
	Machine string `json:"machine"`
	Outcome string `json:"outcome"`
}

func (c Copy) Transfer(ctx context.Context, hosts map[string]SSH, names []string, dry bool) ([]CopyResult, error) {
	return c.transfer(ctx, hosts, names, dry, SSH.sftp)
}

func (c Copy) transfer(ctx context.Context, hosts map[string]SSH, names []string, dry bool, open func(SSH, context.Context) (*sftp.Client, func(), error)) ([]CopyResult, error) {
	results := make([]CopyResult, len(names))
	clients := make([]*sftp.Client, len(names))
	stops := make([]func(), len(names))
	defer func() {
		for _, stop := range stops {
			if stop != nil {
				stop()
			}
		}
	}()
	err := parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		name := names[i]
		client, stop, err := open(hosts[name], ctx)
		if err != nil {
			return err
		}
		stops[i] = stop
		if err = c.preflight(client); err != nil {
			return err
		}
		clients[i] = client
		results[i] = CopyResult{name, "pending"}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if dry {
		return results, nil
	}
	err = parallel.Run(ctx, make([]parallel.Task, len(clients)), parallel.StopOnError, func(ctx context.Context, i int) error {
		client := clients[i]
		results[i].Outcome = "unknown"
		if c.preflight(client) != nil {
			return CopyUnknown
		}
		for _, dir := range c.Directories {
			p := path.Join(c.Destination, dir)
			info, err := client.Lstat(p)
			if errors.Is(err, fs.ErrNotExist) {
				if client.Mkdir(p) != nil || client.Chmod(p, 0700) != nil {
					return CopyUnknown
				}
			} else if err != nil || !info.IsDir() {
				return CopyUnknown
			}
		}
		for _, f := range c.Files {
			if err := c.publish(client, f); err != nil {
				return CopyUnknown
			}
		}
		results[i].Outcome = "done"
		return nil
	})
	return results, err
}
