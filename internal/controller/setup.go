package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/runner"
)

type Changes struct {
	Packages    []string `json:"packages,omitempty"`
	Addons      []string `json:"addons,omitempty"`
	Units       []string `json:"units,omitempty"`
	Runtime     bool     `json:"runtime,omitempty"`
	Directories []string `json:"directories,omitempty"`
	Remove      bool     `json:"remove,omitempty"`
}

func (p Changes) Empty() bool {
	return !p.Runtime && len(p.Packages)+len(p.Addons)+len(p.Units)+len(p.Directories) == 0
}

type receipt struct {
	Build   string
	Runtime string
	Digest  string
}

type Status struct {
	Installed    bool   `json:"installed"`
	Build        string `json:"build,omitempty"`
	Runtime      string `json:"runtime,omitempty"`
	MatchesBuild bool   `json:"matchesBuild"`
}

// Status reads the installation receipt. Enter verifies the runtime itself.
func (h *Host) Status() (Status, error) {
	exists, err := h.directory(h.store.Root, false)
	if err != nil || !exists {
		return Status{}, err
	}
	path := filepath.Join(h.store.Root, "installation.json")
	// Ownership checks deliberately hide the underlying filesystem error.
	// Distinguish a missing receipt before checking ownership of an existing one.
	if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return Status{}, nil
	}
	if _, err = h.guard.Walk(path); err != nil {
		return Status{}, err
	}
	data, err := os.ReadFile(path)
	var r receipt
	if err != nil || json.Unmarshal(data, &r) != nil || r.Build == "" || !strings.HasPrefix(r.Runtime, "runtime-") || filepath.Base(r.Runtime) != r.Runtime {
		return Status{}, NotInstalled
	}
	build, err := h.build()
	if err != nil {
		return Status{}, err
	}
	return Status{Installed: true, Build: r.Build, Runtime: r.Runtime, MatchesBuild: build == r.Build}, nil
}

func (h *Host) runtimePath(build string) (string, error) {
	data, err := os.ReadFile(filepath.Join(h.store.Root, "installation.json"))
	var r receipt
	if err != nil || json.Unmarshal(data, &r) != nil || r.Build != build || !strings.HasPrefix(r.Runtime, "runtime-") || filepath.Base(r.Runtime) != r.Runtime {
		return "", NotInstalled
	}
	path := filepath.Join(h.store.Root, r.Runtime)
	if info, err := h.guard.Walk(path); err != nil || !info.IsDir() {
		return "", NotInstalled
	}
	if sum, err := treeDigest(path); err != nil || sum != r.Digest {
		return "", NotInstalled
	}
	if h.base != nil {
		if err := h.base(filepath.Join(path, "runtime/bin/python3")); err != nil {
			return "", err
		}
	}
	return path, nil
}

// Runtime is the runner the controller points at its verified build.
type Runtime interface{ Installed(string) }

func (h *Host) Enter(ctx context.Context, ansible Runtime) (func(), error) {
	return h.enter(ctx, ansible, false)
}

func (h *Host) CatalogMaintenance(ctx context.Context, ansible Runtime) (func(), error) {
	return h.enter(ctx, ansible, true)
}

func (h *Host) enter(ctx context.Context, ansible Runtime, exclusive bool) (func(), error) {
	unlock, err := h.lockHost(exclusive, true)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			unlock()
		}
	}()
	for _, dir := range []string{h.store.Root, h.logs} {
		if exists, err := h.directory(dir, false); err != nil || !exists {
			return nil, NotInstalled
		}
	}
	build, err := h.build()
	if err != nil {
		return nil, err
	}
	path, err := h.runtimePath(build)
	if err != nil {
		return nil, err
	}
	var units Changes
	if err = h.inspectUnits(&units); err != nil || len(units.Units) > 0 {
		return nil, NotInstalled
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	ansible.Installed(path)
	ok = true
	return unlock, nil
}

func basePackages(interpreter string) []string {
	base := []string{"git", "openssh-clients", "python3"}
	if interpreter != "" && interpreter != "/usr/bin/python3" {
		base = append(base, filepath.Base(interpreter))
	}
	return base
}

func (h *Host) inspect(ctx context.Context, remove bool) (Changes, string, string, error) {
	p := Changes{Remove: remove}
	for _, dir := range []string{h.store.Root, h.logs} {
		exists, err := h.directory(dir, false)
		if err != nil {
			return p, "", "", err
		}
		if exists == remove {
			p.Directories = append(p.Directories, dir)
		}
	}
	if err := h.inspectUnits(&p); err != nil {
		return p, "", "", err
	}
	if remove {
		return p, "", "", h.store.CanUninstall()
	}
	interpreter, err := h.platform()
	if err != nil {
		return p, "", "", err
	}
	build, err := h.build()
	if err != nil {
		return p, "", "", err
	}
	for _, rpm := range basePackages(interpreter) {
		if err = h.run(ctx, "rpm", "-q", "--quiet", rpm); err != nil {
			if ctx.Err() != nil {
				return p, "", "", ctx.Err()
			}
			p.Packages = append(p.Packages, rpm)
		}
	}
	_, err = h.runtimePath(build)
	p.Runtime = err != nil || slices.ContainsFunc(p.Packages, func(name string) bool { return strings.HasPrefix(name, "python3") })
	p.Addons, err = h.store.DefaultPackages(false)
	if !p.Empty() {
		p.Runtime = true
	}
	return p, build, interpreter, err
}

// Setup holds the controller lock from inspection through publication.
// A prepared build becomes usable only after the final receipt is durable.
func (h *Host) Setup(ctx context.Context, remove, dry bool, approve func(Changes) error) (Changes, error) {
	unlock, err := h.lockHost(true, !dry)
	if err != nil {
		return Changes{}, err
	}
	defer unlock()
	p, build, python, err := h.inspect(ctx, remove)
	if err != nil || dry || p.Empty() {
		return p, err
	}
	if err = approve(p); err != nil {
		return p, err
	}
	if remove {
		return p, h.uninstall(ctx, p)
	}
	for _, dir := range p.Directories {
		if _, err = h.directory(dir, true); err != nil {
			return p, err
		}
	}
	if err = h.Log(ctx, "install", "started"); err != nil {
		return p, err
	}
	if err = publish(ctx, h.store.Root, "installation.json", nil, 0600); err != nil {
		return p, err
	}
	if err = h.installPackages(ctx, p.Packages); err != nil {
		return p, err
	}
	dir, err := os.MkdirTemp(h.store.Root, "runtime-")
	if err != nil {
		return p, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	if err = h.prepare(ctx, dir, python); err != nil {
		return p, err
	}
	sum, err := treeDigest(dir)
	if err != nil {
		return p, err
	}
	if _, err = h.store.DefaultPackages(true); err != nil {
		return p, err
	}
	if err = h.writeUnits(ctx, p); err != nil {
		return p, err
	}
	if current, err := h.build(); err != nil || current != build {
		return p, NotInstalled
	}
	data, err := json.Marshal(receipt{build, filepath.Base(dir), sum})
	if err != nil {
		return p, err
	}
	if err = publish(ctx, h.store.Root, "installation.json", data, 0600); err != nil {
		return p, err
	}
	keep = true
	return p, h.Log(ctx, "install", "completed")
}

func (h *Host) Log(ctx context.Context, command, outcome string) error {
	return h.audit(map[string]string{"command": command, "outcome": outcome})
}
func (h *Host) AuditSession(ctx context.Context, command, machine, grant, outcome string) error {
	return h.audit(map[string]string{"command": command, "machine": machine, "grant": grant, "outcome": outcome})
}

// packageLog creates the output file of one package installation beside the
// controller's operation log, readable only by root (CONTROLLER-14).
func (h *Host) packageLog() (*os.File, error) {
	dir, err := nativefs.OpenNoFollow(h.logs, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := "packages-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".output"
	fd, err := nativefs.OpenBeneath(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_APPEND|unix.O_NOCTTY, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), filepath.Join(h.logs, name)), nil
}

func (h *Host) operationLog(write bool) (*os.File, error) {
	return nativefs.OpenPrivate(filepath.Join(h.logs, "operations.jsonl"), write)
}

func (h *Host) audit(record map[string]string) error {
	record["time"] = time.Now().UTC().Format(time.RFC3339Nano)
	record["account"] = h.store.Account
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	f, err := h.operationLog(true)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write(append(data, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (h *Host) uninstall(ctx context.Context, p Changes) error {
	if err := h.store.CanUninstall(); err != nil {
		return err
	}
	if slices.Contains(p.Directories, h.logs) {
		if err := h.Log(ctx, "uninstall", "started"); err != nil {
			return err
		}
	}
	if err := h.writeUnits(ctx, p); err != nil {
		return err
	}
	for _, dir := range p.Directories {
		if ok, err := h.directory(dir, false); err != nil || !ok {
			return foreign
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}

func (h *Host) installPackages(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	out := runner.NewOutput(h.packageLog, runner.MaxOutputBytes)
	err := h.run(withOutput(ctx, out), "dnf", append([]string{"-y", "install"}, names...)...)
	_, _ = out.Finish()
	if err != nil {
		return fmt.Errorf("controller.package-unavailable: %s: %w", strings.Join(names, ", "), err)
	}
	for _, name := range names {
		if h.run(ctx, "rpm", "-q", "--quiet", name) != nil {
			return errors.New("controller.package-unavailable: " + name)
		}
	}
	return nil
}

// PreparePackages admits only fixed names required by native providers.
func (h *Host) PreparePackages(ctx context.Context, names []string) error {
	for _, name := range names {
		switch name {
		case "skopeo", "lorax", "xorriso", "squashfs-tools", "e2fsprogs", "binutils", "dracut":
		default:
			return unsupported
		}
	}
	return h.installPackages(ctx, names)
}
