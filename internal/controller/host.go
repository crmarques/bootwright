package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
)

const enoughSpace = 20 << 30

// Host is the host where Bootwright runs. The zero value is the real one.
type Host struct {
	Root  string // a test gives a folder that holds every path of this package; empty is the real host
	Owner int    // the account that owns the folders of Bootwright: root, except in a test
}

// Base is the folder of all contexts, services and downloads.
func (h Host) Base() string { return h.Root + "/var/lib/bootwright" }

// Private is the folder in memory for the running command of a context.
func (h Host) Private(context string) string { return filepath.Join(h.memory(), context) }

func (h Host) memory() string { return h.Root + "/run/bootwright" }

func (h Host) keyFile(extension string) string {
	return h.Root + "/etc/bootwright/keys/" + extension + ".asc"
}

// Program finds a program of a package (CONTROLLER-22). It gives an empty text when there is none.
func (h Host) Program(name string) string {
	for _, folder := range []string{"/usr/bin/", "/usr/sbin/"} {
		if info, err := os.Stat(h.Root + folder + name); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return h.Root + folder + name
		}
	}
	return ""
}

// run starts a program of the host in a new environment and gives what it printed.
func (h Host) run(ctx context.Context, env []string, name string, args ...string) (string, error) {
	program := h.Program(name)
	if program == "" {
		return "", fmt.Errorf("the program %s is missing", name)
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = append([]string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C.UTF-8", "HOME=/root"}, env...)
	// Its own process group: Ctrl-C ends Bootwright, which then ends the program.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 30 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	return strings.TrimSpace(out.String()), err
}

// Point is one line of `controller check`.
type Point struct {
	Name   string `json:"name"`
	Ready  bool   `json:"ready"`
	Found  string `json:"found"`
	Remedy string `json:"remedy,omitempty"`
}

// Check looks at each point and changes nothing (CONTROLLER-33).
func (h Host) Check(ctx context.Context, set *definition.Set) []Point {
	var points []Point
	add := func(name, good string, err error) {
		p := Point{Name: name, Ready: err == nil, Found: good}
		if err != nil {
			one := fail.All(err)[0]
			p.Found, p.Remedy = one.Message, one.Next
			for _, line := range one.Detail {
				p.Found += "\n" + line
			}
		}
		points = append(points, p)
	}
	system, err := h.supported(ctx)
	add("Host", system, err)
	add("SELinux", "enforcing", h.enforcing())
	missing, err := h.missingPackages(ctx, set)
	if err == nil && len(missing) > 0 {
		e := notReady("missing: %s", strings.Join(slices.Sorted(maps.Keys(missing)), ", "))
		e.Next = "Run `bootwright controller install`."
		err = e
	}
	add("Packages", "all there", err)
	add("Folders", h.Base(), h.Ready())
	space, err := h.space()
	add("Disk space", space, err)
	for _, extension := range needsKey(set) {
		_, err := h.key(ctx, extension)
		add("Key of "+extension, h.keyFile(extension), err)
	}
	return points
}

var pythonVersion = regexp.MustCompile(`^Python 3\.([0-9]+)`)

// supported names the system, or says why Bootwright cannot run here (CONTROLLER-1).
func (h Host) supported(ctx context.Context) (string, error) {
	refuse := func(format string, args ...any) error {
		e := fail.New("controller.unsupported", format, args...)
		e.Next = "Use an x86_64 host with Fedora or an enterprise distribution of its family."
		return e
	}
	var kernel unix.Utsname
	if err := unix.Uname(&kernel); err != nil {
		return "", err
	}
	if machine := unix.ByteSliceToString(kernel.Machine[:]); machine != "x86_64" {
		return "", refuse("this host is %s, not x86_64", machine)
	}
	release, _ := os.ReadFile(h.Root + "/etc/os-release")
	facts := map[string]string{}
	for line := range strings.Lines(string(release)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		facts[name] = strings.Trim(value, `"'`)
	}
	family := strings.Fields(facts["ID"] + " " + facts["ID_LIKE"])
	if !slices.Contains(family, "fedora") { // each distribution of the family names it in ID_LIKE
		return "", refuse("%q is no Fedora and no enterprise distribution of its family", facts["PRETTY_NAME"])
	}
	if h.Program("dnf") == "" {
		return "", refuse("the program dnf is missing")
	}
	if _, err := os.Stat(h.Root + "/run/systemd/system"); err != nil {
		return "", refuse("systemd does not run here")
	}
	python, err := h.run(ctx, nil, "python3", "--version")
	if m := pythonVersion.FindStringSubmatch(python); err != nil || m == nil {
		return "", refuse("Python 3.9 or newer is missing")
	} else if minor, _ := strconv.Atoi(m[1]); minor < 9 {
		return "", refuse("%s is older than 3.9", m[0])
	}
	return facts["PRETTY_NAME"] + ", " + python, nil
}

func (h Host) enforcing() error {
	if data, err := os.ReadFile(h.Root + "/sys/fs/selinux/enforce"); err == nil && strings.TrimSpace(string(data)) == "1" {
		return nil
	}
	e := fail.New("controller.selinux", "SELinux does not enforce its rules on this host")
	e.Next = "Set SELinux to enforcing in /etc/selinux/config, restart the host, then run `bootwright controller install`."
	return e
}

// fips refuses a program that needs the FIPS mode of the kernel (CONTROLLER-25).
func (h Host) fips(program string) *fail.Error {
	if data, _ := os.ReadFile(h.Root + "/proc/sys/crypto/fips_enabled"); strings.TrimSpace(string(data)) == "1" {
		return nil
	}
	e := fail.New("controller.fips-required", "the program %s works only on a controller in FIPS mode", program)
	e.Next = "Use a controller in FIPS mode, or declare this object without FIPS."
	return e
}

func (h Host) space() (string, error) {
	folder := h.Base()
	for {
		if _, err := os.Stat(folder); err == nil || folder == "/" {
			break
		}
		folder = filepath.Dir(folder)
	}
	var s unix.Statfs_t
	if err := unix.Statfs(folder, &s); err != nil {
		return "", &fs.PathError{Op: "statfs", Path: folder, Err: err}
	}
	free := s.Bavail * uint64(s.Bsize)
	text := fmt.Sprintf("%d GiB free", free>>30)
	if free < enoughSpace {
		e := notReady("only %s below %s", text, folder)
		e.Next = fmt.Sprintf("Make at least 20 GiB free there. Below %s, only `downloads` can go: the rest holds records and secret values.", h.Base())
		return "", e
	}
	return text, nil
}

func notReady(format string, args ...any) *fail.Error {
	return fail.New("controller.not-ready", format, args...)
}

// Ready checks the folder that holds all contexts (CONTROLLER-13). Each command with a context calls it first.
func (h Host) Ready() error {
	if err := h.trusted(filepath.Dir(h.Base())); err != nil {
		return err
	}
	info, err := os.Lstat(h.Base())
	if errors.Is(err, fs.ErrNotExist) {
		e := notReady("the folder %s is missing", h.Base())
		e.Next = "Run `bootwright controller install`. When this host had contexts, find their folder first: perhaps its disk is not mounted."
		return e
	}
	if err != nil {
		return err
	}
	if info.Mode() != fs.ModeDir|0o700 || ownerOf(info) != h.Owner {
		e := notReady("%s must be a folder of root with the mode 0700", h.Base())
		e.Next = fmt.Sprintf("Keep what is in it, and find out who had access. When it was only a mistake, run `chown root:root %s` as root, then `bootwright controller install`, which sets the mode again.", h.Base())
		return e
	}
	return h.onlyOwn()
}

// onlyOwn refuses what another account can change, or put into the folder while its mode was wrong. That account could
// change it also now, when a program of it still works in there. Only what Bootwright brings again is to be removed: the
// rest holds the records and secret values of every context.
func (h Host) onlyOwn() error {
	entries, err := os.ReadDir(h.Base())
	if err != nil {
		return err
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) { // another command works
			continue
		}
		if err != nil {
			return err
		}
		path, wrong := filepath.Join(h.Base(), entry.Name()), ""
		switch {
		case info.Mode().Type() == fs.ModeSymlink:
			wrong = "is a link"
		case ownerOf(info) != h.Owner:
			wrong = "belongs to another account than root"
		case info.Mode().Perm()&0o022 != 0:
			wrong = "can be changed by other accounts than root"
		default:
			continue
		}
		e := notReady("%s %s", path, wrong)
		switch {
		case entry.Name() == "runtime" || entry.Name() == "downloads":
			e.Next = "Find out who had access. Then remove it as root: Bootwright brings it again."
		case wrong == "is a link":
			e.Next = "Keep what it leads to, and find out who made the link. When it was only a mistake, move the folder to the place of the link, or mount it there."
		default:
			e.Next = fmt.Sprintf("Keep it, and find out who had access. When it was only a mistake, run `chown root:root %s` and `chmod go-w %s` as root. "+
				"Otherwise move it to a safe place, run `bootwright controller install`, and import the last export.", path, path)
		}
		return e
	}
	return nil
}

// trusted refuses a path when another account than root can change it, or a folder on the way to it. It goes this way as
// the system does: name after name, also behind each link.
func (h Host) trusted(path string) error {
	at, rest, links := "/", strings.Split(path, "/"), 0
	for {
		info, err := os.Lstat(at)
		if err != nil {
			return err
		}
		if info.Mode().Type() == fs.ModeSymlink {
			target, err := os.Readlink(at)
			if links++; err == nil && links > 40 {
				err = &fs.PathError{Op: "readlink", Path: at, Err: unix.ELOOP}
			}
			if err != nil {
				return err
			}
			if at = filepath.Dir(at); filepath.IsAbs(target) {
				at = "/"
			}
			rest = append(strings.Split(target, "/"), rest...)
		} else if strings.HasPrefix(at+"/", h.Root+"/") && (ownerOf(info) != h.Owner || info.Mode().Perm()&0o022 != 0) {
			e := notReady("another account than root can change %s", at)
			e.Next = fmt.Sprintf("Look who changed it. Then run `chown root:root %s` and `chmod go-w %s` as root.", at, at)
			return e
		}
		if len(rest) == 0 {
			return nil
		}
		at, rest = filepath.Join(at, rest[0]), rest[1:] // `at` has no link in it, so `..` is really the folder above
	}
}

func ownerOf(info fs.FileInfo) int { return int(info.Sys().(*syscall.Stat_t).Uid) }
