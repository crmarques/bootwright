// Package controller prepares and admits a single build on a Linux controller.
package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/controller/ambientroute"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

var (
	NotInstalled   = errors.New("controller.not-installed: run bootwright controller install")
	unsupported    = errors.New("controller.unsupported")
	foreign        = diagnostics.ErrForeign.Detail("controller path is not private or belongs to another installation")
	busy           = errors.New("safety.context-busy")
	executablePath = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
)

type Host struct {
	store                  workspace.Store
	logs, units, lock, exe string
	roots                  hostRoots
	guard                  nativefs.Ownership
	run                    func(context.Context, string, ...string) error
	query                  func(context.Context, string, ...string) (answer, error)
	prepare                func(context.Context, string, string) error
	platform               func() (string, error)
	python                 func(context.Context, string) error
	base                   func(string) error
}

// hostRoots are the fixed paths, outside the store and logs, that uninstall
// removes (CONTROLLER-29) or reads for owned objects (CONTROLLER-43).
type hostRoots struct {
	hosted, staging, images                string
	quadlets, firewall, connections, route string
	libvirtRun                             string
}

func New(store workspace.Store) *Host {
	exe, _ := os.Executable()
	return &Host{store: store, logs: "/var/log/bootwright", units: "/etc/systemd/system", lock: "/run/bootwright-controller.lock", exe: exe,
		roots: hostRoots{hosted: "/var/lib/bootwright-hosted", staging: "/var/lib/bootwright-staging", images: "/var/lib/libvirt/images/bootwright",
			quadlets: "/etc/containers/systemd", firewall: "/etc/firewalld/services", connections: "/etc/NetworkManager/system-connections",
			route: "/etc/bootwright/routing", libvirtRun: "/run/libvirt"},
		guard: nativefs.Ownership{Owners: nativefs.RootOwner}, prepare: runner.Prepare, platform: interpreter, python: runner.CheckPython, base: runner.CheckBase, run: run, query: query}
}

func interpreter() (string, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return "", unsupported
	}
	release, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "", unsupported
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(release), "\n") {
		name, v, ok := strings.Cut(line, "=")
		if ok {
			values[name] = strings.Trim(v, "\"'")
		}
	}
	for _, binary := range []string{"dnf", "rpm", "systemctl"} {
		info, err := os.Stat("/usr/bin/" + binary)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
			return "", unsupported
		}
	}
	if values["ID"] == "fedora" {
		return "/usr/bin/python3", nil
	}
	for _, id := range strings.Fields(values["ID"] + " " + values["ID_LIKE"]) {
		if id == "rhel" {
			if strings.HasPrefix(values["VERSION_ID"], "9.") || values["VERSION_ID"] == "9" {
				return "/usr/bin/python3.12", nil
			}
			return "/usr/bin/python3", nil
		}
	}
	return "", unsupported
}

type outputKey struct{}

// withOutput sends a host command's output to w, a bounded log (CONTROLLER-14).
func withOutput(ctx context.Context, w io.Writer) context.Context {
	return context.WithValue(ctx, outputKey{}, w)
}

func run(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/"+name, args...)
	cmd.Dir = "/"
	cmd.Env = childEnvironment(ctx, name)
	if w, ok := ctx.Value(outputKey{}).(io.Writer); ok {
		cmd.Stdout, cmd.Stderr = w, w
	}
	return nativeexec.Marked(ctx, cmd).Run()
}

type answer struct {
	stdout, stderr []byte
	code           int
}

type capped struct {
	data  []byte
	limit int
	over  bool
}

func (c *capped) Write(p []byte) (int, error) {
	if len(c.data)+len(p) > c.limit {
		c.over = true
		return 0, errOverflow
	}
	c.data = append(c.data, p...)
	return len(p), nil
}

var errOverflow = errors.New("output exceeds its bound")

// query runs a read-only host tool with bounded output. A missing tool
// answers fs.ErrNotExist so that a caller can tell absence from failure.
func query(ctx context.Context, name string, args ...string) (answer, error) {
	path := "/usr/bin/" + name
	if _, err := os.Lstat(path); err != nil {
		return answer{}, err
	}
	stdout, stderr := &capped{limit: 16 << 20}, &capped{limit: 64 << 10}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = "/"
	cmd.Env = append(childEnvironment(ctx, name), "LC_ALL=C.UTF-8")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := nativeexec.Marked(ctx, cmd).Run()
	if stdout.over {
		return answer{}, errOverflow
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.Exited() {
		return answer{stdout.data, stderr.data, exit.ExitCode()}, nil
	}
	return answer{stdout.data, stderr.data, 0}, err
}

// Only dnf can reach outside, and only a route that the command put in ctx
// reaches it.
func childEnvironment(ctx context.Context, name string) []string {
	env := []string{"HOME=/root", "PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8", "SYSTEMD_PAGER=cat"}
	if name == "dnf" {
		env = append(env, ambientroute.FromContext(ctx).Environment()...)
	}
	return env
}

// The build digest covers the executable, embedded wheels and automation.
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err = io.Copy(sum, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sum.Sum(nil)), nil
}

func (h *Host) build() (string, error) {
	info, err := h.guard.Walk(h.exe)
	if h.guard.Top == "" {
		running, e := os.Stat("/proc/self/exe")
		if e != nil || err != nil || !os.SameFile(info, running) {
			return "", unsupported
		}
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 || !executablePath.MatchString(h.exe) {
		return "", unsupported
	}
	return hashFile(h.exe)
}

// Pin the complete staged tree, including interpreter links and mode bits.
func treeDigest(dir string) (string, error) {
	sum := sha256.New()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var content string
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			content, err = os.Readlink(path)
		case info.IsDir():
		case info.Mode().IsRegular():
			content, err = hashFile(path)
		default:
			return foreign
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(sum, "%q %o %q\n", strings.TrimPrefix(path, dir), info.Mode(), content)
		return nil
	})
	return fmt.Sprintf("%x", sum.Sum(nil)), err
}

func (h *Host) lockHost(exclusive, create bool) (func(), error) {
	flags := os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if create {
		flags |= os.O_CREATE
	}
	f, err := os.OpenFile(h.lock, flags, 0600)
	if os.IsNotExist(err) && !create {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || h.guard.AdmitsInfo(info) != nativefs.Admitted {
		f.Close()
		return nil, foreign
	}
	if syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, busy
	}
	return func() { f.Close() }, nil
}

const ownership = "Bootwright controller v1alpha1\n"

func (h *Host) directory(path string, create bool) (bool, error) {
	if _, err := h.guard.Walk(filepath.Dir(path)); err != nil {
		return false, foreign
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if !create {
			return false, nil
		}
		if err = os.Mkdir(path, 0700); err != nil {
			return false, err
		}
		return true, publish(context.Background(), path, ".bootwright", []byte(ownership), 0600)
	}
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || h.guard.AdmitsInfo(info) != nativefs.Admitted {
		return false, foreign
	}
	marker, err := os.ReadFile(filepath.Join(path, ".bootwright"))
	if err != nil || string(marker) != ownership {
		return false, foreign
	}
	return true, nil
}

func publish(ctx context.Context, dir, name string, data []byte, mode fs.FileMode) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return nativefs.Publish(ctx, root, name, data, nativefs.Publication{Mode: mode, Prefix: ".bootwright-"})
}
