package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

// playbookEntry runs ansible-playbook so that SIGTERM ends the playbook's
// whole process group once Ansible has passed the signal to its workers,
// which sit in groups of their own. Ansible then re-raises the signal on
// itself alone, which would leave its own children, such as a lookup's
// shell, running; the entry ignores that re-raise and kills the group.
const playbookEntry = `import os, runpy, signal
leader, install, stopping = os.getpid(), signal.signal, []
def ending(forward):
    def end(signum, frame):
        if os.getpid() != leader:
            os._exit(128 + signum)
        stopping.append(signum)
        install(signum, signal.SIG_IGN)
        if callable(forward):
            forward(signum, frame)
        os.killpg(0, signal.SIGKILL)
    return end
def guarded(signum, handler):
    if signum == signal.SIGTERM and os.getpid() == leader:
        handler = signal.SIG_IGN if stopping else ending(handler) if callable(handler) else handler
    return install(signum, handler)
signal.signal = guarded
install(signal.SIGTERM, ending(None))
runpy.run_module('ansible.cli.playbook', run_name='__main__', alter_sys=True)
`

// PackageJob contains only inputs authorized for this step. Nothing from
// the invocation is logged or returned except its declared output files.
type PackageJob struct {
	Package                 addons.Package
	Book, RunID, OC         string
	Observe                 bool
	Values, Objects, Target map[string]any
	Groups                  map[string]map[string]SSH
	Secrets                 map[string]map[string][]byte
	// Logins names the Secrets that are operator logins (SECRETS-6), whose
	// parts are redacted at any length.
	Logins                   []string
	Recorded                 map[string][]byte
	Kubeconfig, VendorScript []byte
	Outputs                  []string
	// Books carries embedded playbooks, keyed below ansible/, for a job that
	// belongs to no add-on package; Package then supplies none.
	Books map[string][]byte
}

func (a *Ansible) Package(ctx context.Context, j PackageJob) (map[string][]byte, error) {
	rel, found := strings.CutPrefix(j.Book, "ansible/")
	if !fs.ValidPath(j.Book) || !found {
		return nil, errors.New("invalid package playbook")
	}
	books := j.Books
	if books == nil {
		if _, ok := j.Package.File(j.Book); !ok {
			return nil, errors.New("missing package playbook")
		}
		books = map[string][]byte{}
		for path, file := range j.Package.Tree("ansible") {
			books[path] = file.Data
		}
	} else if _, ok := books[rel]; !ok {
		return nil, errors.New("missing package playbook")
	}
	return a.play(ctx, j, books)
}

func (a *Ansible) play(ctx context.Context, j PackageJob, books map[string][]byte) (map[string][]byte, error) {
	if err := a.stage(ctx); err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("/dev/shm", "bootwright-package-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	out := filepath.Join(root, "results")
	if err = os.Mkdir(out, 0700); err != nil {
		return nil, err
	}
	write := func(path string, data []byte) error {
		if !fs.ValidPath(path) {
			return fs.ErrInvalid
		}
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		return os.WriteFile(name, data, 0600)
	}
	for path, file := range books {
		if err = write("ansible/"+path, file); err != nil {
			return nil, err
		}
	}
	target := map[string]any{}
	for k, v := range j.Target {
		target[k] = v
	}
	bw := map[string]any{"addonRun": map[string]string{"id": j.RunID}, "inputs": j.Values, "target": target, "objects": j.Objects, "outputs": out}
	if len(j.Kubeconfig) > 0 {
		if err = write("access", j.Kubeconfig); err != nil {
			return nil, err
		}
		target["kubeconfig"] = filepath.Join(root, "access")
		binary, err := nativeexec.Qualify(j.OC)
		if err != nil {
			return nil, err
		}
		target["oc"] = binary
	}
	if len(j.VendorScript) > 0 {
		if err = write("vendor", j.VendorScript); err != nil {
			return nil, err
		}
		bw["vendorScript"] = filepath.Join(root, "vendor")
	}
	private := map[string]map[string]string{}
	for key, parts := range j.Secrets {
		borrow := Lend
		if slices.Contains(j.Logins, key) {
			borrow = lendLogin
		}
		paths, release, err := borrow(parts)
		if err != nil {
			return nil, err
		}
		defer release()
		private[key] = paths
	}
	bw["secrets"] = private
	recorded, release, err := Lend(j.Recorded)
	if err != nil {
		return nil, err
	}
	defer release()
	bw["recordedOutputs"] = recorded
	extra, err := ansible.ExtraVariables(map[string]any{"bw": bw})
	if err != nil {
		return nil, err
	}
	if err = write("vars.json", extra); err != nil {
		return nil, err
	}
	children := map[string]any{}
	for group, members := range j.Groups {
		if group == "all" || group == "ungrouped" || len(members) == 0 {
			return nil, fs.ErrInvalid
		}
		hosts := map[string]any{}
		for name, host := range members {
			if name == "localhost" || host.Address == "" {
				return nil, fs.ErrInvalid
			}
			args, release, err := host.files()
			if err != nil {
				return nil, err
			}
			defer release()
			hosts[name] = host.inventory(args)
		}
		children[group] = map[string]any{"hosts": hosts}
	}
	inventory, err := json.Marshal(map[string]any{"all": map[string]any{"hosts": map[string]any{"localhost": map[string]any{"ansible_connection": "local", "ansible_become": false, "ansible_python_interpreter": a.python}}, "children": children}})
	if err != nil {
		return nil, err
	}
	if err = write("inventory.json", inventory); err != nil {
		return nil, err
	}
	if err = write("ansible.cfg", []byte("[defaults]\ninventory_unparsed_is_failed=True\n")); err != nil {
		return nil, err
	}
	// The default callback leaves out what a no_log result raised, and the
	// redactor replaces every lent value (OUTPUT-34).
	var output io.Writer
	sink := outputOf(ctx)
	var kept *redactor
	if sink != nil {
		_, _ = fmt.Fprintf(sink, "# playbook %s started %s\n", j.Book, time.Now().UTC().Format(time.RFC3339))
		// The kubeconfig is written, not lent, and holds a credential too.
		parts := append(lentSnapshot(), redactedParts(j.Kubeconfig, minRedactedValue)...)
		slices.SortFunc(parts, func(a, b []byte) int { return len(b) - len(a) })
		kept = newRedactor(sink, parts)
		output = kept
	}
	// Ansible forwards SIGTERM to workers that sit in process groups of
	// their own, so a group kill alone would orphan them. The play is bound
	// to the locked thread that starts it and ends with the controller.
	ended := nativeexec.Run(ctx, nativeexec.Command{
		Path: a.python, Args: []string{"-I", "-B", "-c", playbookEntry, "-i", "inventory.json", "-e", "@vars.json", j.Book},
		Dir:    root,
		Env:    []string{"PATH=/usr/bin:/usr/sbin", "HOME=" + root, "TMPDIR=" + root, "LC_ALL=C.UTF-8", "ANSIBLE_CONFIG=" + root + "/ansible.cfg", "ANSIBLE_LOCAL_TEMP=" + root + "/tmp", "ANSIBLE_HOST_KEY_CHECKING=True", "ANSIBLE_RETRY_FILES_ENABLED=False", "ANSIBLE_NOCOLOR=1", "ANSIBLE_INVENTORY_UNPARSED_IS_FAILED=True", "ANSIBLE_HOST_PATTERN_MISMATCH=error"},
		Stdout: output, Stderr: output,
		Interrupt: syscall.SIGTERM, ParentDeath: syscall.SIGTERM, WaitDelay: 5 * time.Second,
	})
	if kept != nil {
		kept.Close()
		_, _ = fmt.Fprintf(sink, "# playbook %s ended %s\n", j.Book, packageFailure(ended).Exit)
	}
	if !ended.Succeeded() {
		return nil, packageFailure(ended)
	}
	files, err := os.ReadDir(out)
	if err != nil {
		return nil, err
	}
	result := map[string][]byte{}
	for _, e := range files {
		name := e.Name()
		if !(j.Observe && name == "observation") && !slices.Contains(j.Outputs, name) {
			return nil, errors.New("unexpected package output")
		}
		data, err := readOutput(filepath.Join(out, name))
		if err != nil {
			return nil, err
		}
		result[name] = data
	}
	if j.Observe {
		if len(result["observation"]) == 0 {
			return nil, errors.New("missing package observation")
		}
	} else {
		for _, key := range j.Outputs {
			if len(result[key]) == 0 {
				return nil, fmt.Errorf("missing package output %s", key)
			}
		}
	}
	return result, nil
}

func readOutput(name string) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > desiredstate.MaxFileBytes || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, fs.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, desiredstate.MaxFileBytes+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, fs.ErrInvalid
	}
	return data, nil
}
