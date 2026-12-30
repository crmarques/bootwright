package controller

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store"
)

// core is who needs a package that no extension names.
const core = "Bootwright"

// Work is what `controller install` has to do. An empty one means that the host has everything.
type Work struct {
	Packages map[string][]string `json:"packages,omitempty"` // each missing package, and which extensions need it
	Folders  []string            `json:"folders,omitempty"`  // to make, or to give the right mode
}

// packages gives every package that this build needs, with who needs it (CONTROLLER-77).
func packages(set *definition.Set) map[string][]string {
	needed := map[string][]string{"git": {core}, "openssh-clients": {core}, "gnupg2": {core}, "openssl": {core}}
	for _, name := range slices.Sorted(maps.Keys(set.Extensions)) {
		for _, implementation := range set.Extensions[name].Implementations {
			for _, tool := range implementation.Tools {
				if tool.Package != "" && !slices.Contains(needed[tool.Package], name) {
					needed[tool.Package] = append(needed[tool.Package], name)
				}
			}
		}
	}
	return needed
}

func (h Host) missingPackages(ctx context.Context, set *definition.Set) (map[string][]string, error) {
	missing := packages(set)
	for name := range missing {
		if h.Program("rpm") == "" {
			return nil, notReady("the program rpm is missing, so no package can be checked")
		}
		// Also a package that has got another name counts.
		if _, err := h.run(ctx, nil, "rpm", "--query", "--whatprovides", name); ctx.Err() != nil {
			return nil, err
		} else if err == nil {
			delete(missing, name)
		}
	}
	return missing, nil
}

// Prepare says what Install has to do. It refuses a host that does not fit, and changes nothing.
func (h Host) Prepare(ctx context.Context, set *definition.Set) (Work, error) {
	var work Work
	if _, err := h.supported(ctx); err != nil {
		return work, err
	}
	if err := h.enforcing(); err != nil {
		return work, err
	}
	if err := h.trusted(filepath.Dir(h.Base())); err != nil {
		return work, err
	}
	missing, err := h.missingPackages(ctx, set)
	if err != nil {
		return work, err
	}
	work.Packages = missing
	for _, folder := range []string{h.Base(), h.Base() + "/contexts"} {
		info, err := os.Lstat(folder)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return work, err
		case !info.IsDir() || ownerOf(info) != h.Owner:
			return work, notReady("%s is no folder of root: Bootwright does not touch it", folder)
		case info.Mode().Perm() == 0o700:
			continue
		}
		work.Folders = append(work.Folders, folder)
	}
	return work, nil
}

// Empty says that there is nothing to do (CONTROLLER-7).
func (w Work) Empty() bool { return len(w.Packages)+len(w.Folders) == 0 }

// Install does the work. The proxy is that of the shell (CLI-38).
func (h Host) Install(ctx context.Context, work Work, proxy call.Proxy) error {
	names := slices.Sorted(maps.Keys(work.Packages))
	if len(names) > 0 {
		if err := h.addPackages(ctx, work, names, proxy); err != nil {
			return err
		}
	}
	for _, folder := range work.Folders {
		if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := os.Chmod(folder, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// addPackages asks for all packages at once. When that fails, it asks for each alone, to name the ones that cannot be
// had (CONTROLLER-2).
func (h Host) addPackages(ctx context.Context, work Work, names []string, proxy call.Proxy) error {
	var env []string
	for name, value := range map[string]string{"http_proxy": proxy.HTTP, "https_proxy": proxy.HTTPS, "no_proxy": proxy.Exceptions} {
		if value != "" {
			env = append(env, name+"="+value)
		}
	}
	add := func(names ...string) (string, error) {
		return h.run(ctx, env, "dnf", append([]string{"install", "--assumeyes"}, names...)...)
	}
	if _, err := add(names...); err == nil || ctx.Err() != nil {
		return err
	}
	var findings fail.List
	for _, name := range names {
		out, err := add(name)
		if ctx.Err() != nil {
			return err
		}
		if err != nil {
			e := fail.New("controller.package-missing", "dnf cannot install the package %s, which %s needs", name, strings.Join(work.Packages[name], " and "))
			e.Detail = lastLines(out, 5)
			e.Next = "Give the host a repository with this package, then run `bootwright controller install` again."
			findings = append(findings, e)
		}
	}
	return findings.Err()
}

func lastLines(text string, n int) []string {
	lines := strings.Split(text, "\n")
	return lines[max(0, len(lines)-n):]
}

// Leftovers names the folders and files that Uninstall removes. It refuses while a context exists (CONTROLLER-79).
func (h Host) Leftovers() ([]string, error) {
	contexts, err := (store.Store{Base: h.Base()}).List()
	if err != nil {
		return nil, err
	}
	if len(contexts) > 0 {
		e := fail.New("controller.in-use", "this controller still has %d context(s)", len(contexts))
		for _, entry := range contexts {
			e.Detail = append(e.Detail, entry.Context.Name)
		}
		return nil, e
	}
	var folders []string
	for _, folder := range []string{h.Base(), h.removed(), h.memory()} {
		if _, err := os.Lstat(folder); err == nil {
			folders = append(folders, folder)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return append(folders, h.timerFiles()...), nil
}

// removed is the name that Uninstall gives the folder of all contexts first. One of a killed command stays until the next.
func (h Host) removed() string { return h.Base() + ".removed" }

// Uninstall removes the folders. A link is removed, and never followed (CONTROLLER-80). A context that another command
// makes meanwhile is there before, and then Uninstall refuses, or it is in a new folder.
func (h Host) Uninstall(ctx context.Context) error {
	if _, err := h.Leftovers(); err != nil {
		return err
	}
	for _, path := range []string{h.Base(), h.Base() + "/contexts"} { // the lock would be behind it
		if info, err := os.Lstat(path); err == nil && info.Mode().Type() == fs.ModeSymlink {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	release, err := (store.Store{Base: h.Base()}).Exclusive(ctx)
	if err != nil {
		return err
	}
	defer release()
	if _, err := h.Leftovers(); err != nil {
		return err
	}
	names, err := h.timers()
	if err != nil {
		return err
	}
	if err := h.stopTimers(ctx, names...); err != nil {
		return err
	}
	if err := os.RemoveAll(h.removed()); err != nil {
		return err
	}
	if err := os.Rename(h.Base(), h.removed()); errors.Is(err, unix.EBUSY) {
		e := notReady("a disk is mounted at %s", h.Base())
		e.Next = "Unmount it, then run the command again. What is on the disk stays there."
		return e
	} else if err != nil {
		return err
	}
	return errors.Join(os.RemoveAll(h.removed()), os.RemoveAll(h.memory()))
}
