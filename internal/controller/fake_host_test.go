package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/workspace"
)

// fakeHost is a synthetic controller: a root tree beneath a temporary
// directory, an rpm database and the listings of the host tools.
type fakeHost struct {
	h        *Host
	dir      string
	calls    []string
	rpms     map[string]string
	provides map[string]string
	requires map[string][]string
	tools    map[string]func(args []string) (answer, error)
	clock    int
	stuck    bool
}

func fakeController(t *testing.T) *fakeHost {
	t.Helper()
	dir := t.TempDir()
	h := New(workspace.Store{Root: filepath.Join(dir, "store"), Account: "tester"})
	h.guard = nativefs.Ownership{Top: dir, Owners: nativefs.AccountOwner(uint32(os.Geteuid()))}
	h.exe = filepath.Join(dir, "bootwright")
	h.logs = filepath.Join(dir, "logs")
	h.units = filepath.Join(dir, "units")
	h.lock = filepath.Join(dir, "lock")
	h.roots = hostRoots{
		hosted: filepath.Join(dir, "lib/bootwright-hosted"), staging: filepath.Join(dir, "lib/bootwright-staging"),
		images: filepath.Join(dir, "lib/libvirt/images/bootwright"), quadlets: filepath.Join(dir, "etc/containers/systemd"),
		firewall: filepath.Join(dir, "etc/firewalld/services"), connections: filepath.Join(dir, "etc/NetworkManager/system-connections"),
		route: filepath.Join(dir, "etc/bootwright/routing"), libvirtRun: filepath.Join(dir, "run/libvirt"),
	}
	for _, path := range []string{h.units, filepath.Join(dir, "lib"), filepath.Join(dir, "etc")} {
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(h.exe, []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}
	h.platform = func() (string, error) { return "/usr/bin/python3", nil }
	h.python = func(context.Context, string) error { return nil }
	h.base = func(string) error { return nil }
	h.prepare = func(ctx context.Context, path, python string) error {
		return os.WriteFile(filepath.Join(path, "runtime-test"), []byte(python), 0600)
	}
	f := &fakeHost{h: h, dir: dir, provides: map[string]string{}, requires: map[string][]string{}, tools: map[string]func([]string) (answer, error){},
		rpms: map[string]string{"gnupg2.x86_64": "gnupg2.x86_64 0:2.3.3-1 100", "openssh-clients.x86_64": "openssh-clients.x86_64 0:9.9-1 100", "python3.x86_64": "python3.x86_64 0:3.14-1 100"}}
	h.run = f.run
	h.query = f.query
	return f
}

func (f *fakeHost) has(name string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Keys(f.rpms)), func(key string) bool { return strings.HasPrefix(key, name+".") })
}

func (f *fakeHost) add(key string) {
	f.clock++
	name, arch, _ := strings.Cut(key, ".")
	f.rpms[key] = fmt.Sprintf("%s.%s 0:1.0-1 %d", name, arch, 1000+f.clock)
}

func (f *fakeHost) run(ctx context.Context, cmd string, args ...string) error {
	if cmd == "rpm" {
		if !f.has(args[len(args)-1]) {
			return errors.New("missing")
		}
		return nil
	}
	f.calls = append(f.calls, cmd+" "+strings.Join(args, " "))
	if w, ok := ctx.Value(outputKey{}).(io.Writer); ok {
		_, _ = io.WriteString(w, "dnf "+strings.Join(args, " ")+"\n")
	}
	if cmd == "dnf" && args[1] == "install" {
		for _, name := range args[2:] {
			if !f.has(name) {
				f.add(name + ".x86_64")
			}
			if name == "git" && !f.has("perl-Git") {
				f.add("perl-Git.noarch")
			}
		}
	}
	if cmd == "dnf" && args[1] == "remove" && !f.stuck {
		labels := args[slices.Index(args, "--")+1:]
		maps.DeleteFunc(f.rpms, func(_, line string) bool { return slices.Contains(labels, nvra(line)) })
	}
	return nil
}

func (f *fakeHost) query(ctx context.Context, name string, args ...string) (answer, error) {
	if tool, ok := f.tools[name]; ok {
		return tool(args)
	}
	switch name {
	case "rpm":
		return f.rpm(args), nil
	case "systemctl":
		if args[0] != "list-unit-files" {
			return answer{}, nil
		}
		entries, err := os.ReadDir(f.h.units)
		if err != nil {
			return answer{}, err
		}
		var out strings.Builder
		for _, entry := range entries {
			if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), ownedPrefix) {
				fmt.Fprintf(&out, "%s disabled disabled\n", entry.Name())
			}
		}
		if out.Len() == 0 {
			return answer{code: 1}, nil
		}
		return answer{stdout: []byte(out.String())}, nil
	}
	return answer{}, fs.ErrNotExist
}

func (f *fakeHost) rpm(args []string) answer {
	switch {
	case args[0] == "--query" && args[1] == "--all":
		return answer{stdout: []byte(strings.Join(slices.Sorted(maps.Values(f.rpms)), "\n") + "\n")}
	case args[0] == "--query" && args[1] == "--whatprovides":
		return answer{stdout: []byte(f.provides[args[len(args)-1]] + "\n")}
	case args[0] == "--erase":
		labels := args[3:]
		var out strings.Builder
		for key, line := range f.rpms {
			if slices.Contains(labels, nvra(line)) {
				continue
			}
			for _, need := range f.requires[key] {
				if provider, ok := f.rpms[f.provides[need]]; ok && slices.Contains(labels, nvra(provider)) {
					fmt.Fprintf(&out, "\t%s is needed by (installed) %s\n", need, nvra(line))
				}
			}
		}
		if out.Len() > 0 {
			return answer{stderr: []byte("error: Failed dependencies:\n" + out.String()), code: 1}
		}
		return answer{}
	}
	return answer{code: 2}
}
