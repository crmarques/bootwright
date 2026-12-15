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
	"syscall"
	"time"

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
	if _, err = h.guard.Walk(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Status{}, nil
		}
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

type CheckItem struct {
	Item    string `json:"item"`
	OK      bool   `json:"ok"`
	Problem string `json:"problem,omitempty"`
}

type Check struct {
	Status
	Items []CheckItem `json:"items"`
}

// Failed names each item that did not pass.
func (c Check) Failed() []string {
	var failed []string
	for _, item := range c.Items {
		if !item.OK {
			failed = append(failed, item.Item+" ("+item.Problem+")")
		}
	}
	return failed
}

// Check only reads (CONTROLLER-33). It works on a controller that this
// build has not completely prepared and reports every item on its own.
func (h *Host) Check() (Check, error) {
	unlock, err := h.lockHost(false, false)
	if err != nil {
		return Check{}, err
	}
	defer unlock()
	var result Check
	item := func(name string, err error) {
		entry := CheckItem{Item: name, OK: err == nil}
		if err != nil {
			entry.Problem = err.Error()
		}
		result.Items = append(result.Items, entry)
	}
	result.Status, _ = h.Status()
	for _, dir := range []struct{ name, path string }{{"store directory", h.store.Root}, {"log directory", h.logs}} {
		exists, err := h.directory(dir.path, false)
		if err == nil && !exists {
			err = errors.New("missing")
		} else if err != nil {
			err = errors.New("not private to Bootwright")
		}
		item(dir.name, err)
	}
	item("runtime tree", h.runtimeTree())
	var units Changes
	err = h.inspectUnits(&units)
	if err != nil {
		err = errors.New("not owned by Bootwright")
	} else if len(units.Units) > 0 {
		err = fmt.Errorf("differ from this build: %s", strings.Join(units.Units, ", "))
	}
	item("sync timer units", err)
	return result, nil
}

// runtimeTree compares the runtime tree with the digest of the receipt,
// whichever build wrote it.
func (h *Host) runtimeTree() error {
	data, err := os.ReadFile(filepath.Join(h.store.Root, "installation.json"))
	var r receipt
	if _, walk := h.guard.Walk(filepath.Join(h.store.Root, "installation.json")); walk != nil || err != nil || json.Unmarshal(data, &r) != nil || !strings.HasPrefix(r.Runtime, "runtime-") || filepath.Base(r.Runtime) != r.Runtime {
		return errors.New("no valid installation receipt")
	}
	path := filepath.Join(h.store.Root, r.Runtime)
	if info, err := h.guard.Walk(path); err != nil || !info.IsDir() {
		return errors.New("missing or not private")
	}
	if sum, err := treeDigest(path); err != nil || sum != r.Digest {
		return errors.New("does not match the receipt")
	}
	return nil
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
	return path, nil
}

func (h *Host) Enter(ctx context.Context, ansible *runner.Ansible) (func(), error) {
	return h.enter(ctx, ansible, false)
}

func (h *Host) CatalogMaintenance(ctx context.Context, ansible *runner.Ansible) (func(), error) {
	return h.enter(ctx, ansible, true)
}

func (h *Host) enter(ctx context.Context, ansible *runner.Ansible, exclusive bool) (func(), error) {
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
	base := []string{"git", "openssh-clients", "python3"}
	if interpreter != "/usr/bin/python3" {
		base = append(base, filepath.Base(interpreter))
	}
	for _, rpm := range base {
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
	if len(p.Packages) > 0 {
		if err = h.run(ctx, "dnf", append([]string{"-y", "install"}, p.Packages...)...); err != nil {
			return p, fmt.Errorf("controller.package-unavailable: %s: %w", strings.Join(p.Packages, ", "), err)
		}
		for _, name := range p.Packages {
			if h.run(ctx, "rpm", "-q", "--quiet", name) != nil {
				return p, errors.New("controller.package-unavailable: " + name)
			}
		}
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
func (h *Host) audit(record map[string]string) error {
	record["time"] = time.Now().UTC().Format(time.RFC3339Nano)
	record["account"] = h.store.Account
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(h.logs, "operations.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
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
