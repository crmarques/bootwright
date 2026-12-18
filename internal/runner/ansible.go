// Package runner invokes a single embedded playbook with a private inventory,
// a verified Python runtime and an acknowledged result channel.
package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/ansible"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/nativefs"
)

type operationKey struct{}

// WithOperationLock keeps subsequent applies out until the lifecycle
// supervisor has also finished draining its process tree.
func WithOperationLock(ctx context.Context, lock *os.File) context.Context {
	return context.WithValue(ctx, operationKey{}, lock)
}

type Ansible struct {
	mu          sync.Mutex
	dir, python string
	installed   bool
}

func (a *Ansible) Close() error {
	if a.dir == "" || a.installed {
		return nil
	}
	err := os.RemoveAll(a.dir)
	a.dir = ""
	return err
}

// Stage an invocation-private runtime. Every archive is checked before
// Python opens it. The host's pip and user site are never used.
func (a *Ansible) stage(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dir != "" {
		return nil
	}
	root, err := os.MkdirTemp("/tmp", "bootwright-")
	if err != nil {
		return err
	}
	defer func() {
		if a.dir == "" {
			os.RemoveAll(root)
		}
	}()
	lock, err := runtimelock.Embedded()
	if err != nil {
		return err
	}
	interpreter, err := stageInterpreter(ctx, lock, pythonABI)
	if err != nil {
		return err
	}
	if err = Prepare(ctx, root, interpreter); err != nil {
		return err
	}
	a.dir = root
	a.python = filepath.Join(root, "runtime/bin/python3")
	return nil
}

// Installed uses only the controller's verified build directory. Job
// secrets and temporary files never enter the shared runtime.
func (a *Ansible) Installed(root string) {
	a.dir = root
	a.python = filepath.Join(root, "runtime/bin/python3")
	a.installed = true
}

// pythonFiles checks the host interpreter against the same ABI lock used by
// the offline installer. Disable site hooks and bytecode generation.
func pythonFiles(ctx context.Context, interpreter string, lock runtimelock.Lock) ([]runtimelock.File, error) {
	abi, err := pythonABI(ctx, interpreter)
	if err != nil {
		return nil, err
	}
	files, ok := lock.Files(abi)
	if !ok {
		return nil, errNoLockedABI
	}
	return files, nil
}

var errNoLockedABI = errors.New("host Python ABI unavailable in runtime lock")

const interpreterProbe = `import os, sys
print("%s.%s" % sys.version_info[:2])
print(os.path.dirname(os.__file__))
print("\n".join(p for p in sys.path if os.path.basename(p) == "lib-dynload"))`

func pythonABI(ctx context.Context, interpreter string) (string, error) {
	return probeBase(ctx, nativefs.Ownership{Owners: nativefs.RootOwner}, interpreter)
}

// probeBase starts the interpreter only after CONTROLLER-42 admitted it, and
// holds it to the directories that were walked.
func probeBase(ctx context.Context, guard nativefs.Ownership, interpreter string) (string, error) {
	dirs, err := baseInterpreter(guard, interpreter)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, interpreter, "-I", "-B", "-S", "-c", interpreterProbe)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "HOME=/dev/null"}
	out, err := nativeexec.Marked(ctx, cmd).Output()
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 || lines[1] != dirs[0] || lines[2] != dirs[1] {
		return "", unsafeInterpreter(interpreter + " loads its standard library from somewhere other than " + dirs[0])
	}
	return lines[0], nil
}

type abiLock interface {
	PythonABIs() []string
	Files(abi string) ([]runtimelock.File, bool)
}

// stageInterpreter picks the first host interpreter whose ABI the lock
// carries: the platform python3, then one per locked ABI, newest first. The
// candidates are fixed system paths, never PATH.
func stageInterpreter(ctx context.Context, lock abiLock, probe func(context.Context, string) (string, error)) (string, error) {
	candidates := []string{"/usr/bin/python3"}
	for _, abi := range lock.PythonABIs() {
		candidates = append(candidates, "/usr/bin/python"+abi)
	}
	var first error
	for _, candidate := range candidates {
		abi, err := probe(ctx, candidate)
		if err == nil {
			if _, ok := lock.Files(abi); ok {
				return candidate, nil
			}
			err = errNoLockedABI
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if first == nil {
			first = err
		}
	}
	return "", first
}

func CheckPython(ctx context.Context, interpreter string) error {
	lock, err := runtimelock.Embedded()
	if err != nil {
		return err
	}
	_, err = pythonFiles(ctx, interpreter, lock)
	return err
}

func Prepare(ctx context.Context, root, interpreter string) error {
	lock, err := runtimelock.Embedded()
	if err != nil {
		return err
	}
	python := filepath.Join(root, "runtime/bin/python3")
	run := func(binary string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, binary, append([]string{"-I", "-B"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "HOME=" + root, "TMPDIR=" + root, "PIP_CONFIG_FILE=/dev/null"}
		data, err := nativeexec.Marked(ctx, cmd).Output()
		return strings.TrimSpace(string(data)), err
	}
	files, err := pythonFiles(ctx, interpreter, lock)
	if err != nil {
		return err
	}
	if _, err = run(interpreter, "-m", "venv", "--without-pip", "runtime"); err != nil {
		return err
	}
	installer := lock.Installer()
	for _, f := range append(files, installer) {
		data, err := fs.ReadFile(runtimelock.Carried(), f.Filename)
		if err != nil || int64(len(data)) != f.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != f.SHA256 {
			return fmt.Errorf("missing or invalid locked wheel %s", f.Filename)
		}
		if err = os.WriteFile(filepath.Join(root, f.Filename), data, 0600); err != nil {
			return err
		}
	}
	args := []string{"-c", "import runpy,sys; sys.path.insert(0,sys.argv.pop(1)); runpy.run_module('pip',run_name='__main__')", filepath.Join(root, installer.Filename), "--isolated", "--disable-pip-version-check", "install", "--no-cache-dir", "--no-index", "--no-deps", "--no-compile"}
	for _, f := range files {
		args = append(args, f.Filename)
	}
	if _, err = run(python, args...); err != nil {
		return fmt.Errorf("prepare offline Ansible runtime: %w", err)
	}
	for name, data := range ansible.Automation() {
		path := filepath.Join(root, name)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			return err
		}
	}
	if _, err = run(python, "-c", "import ansible, pyVmomi, yaml"); err != nil {
		return errors.New("controller runtime did not load")
	}
	return nil
}

// LocalRunner runs a playbook on the controller host.
type LocalRunner interface {
	Local(context.Context, Book, any) ([]byte, error)
}

func (a *Ansible) Local(ctx context.Context, book Book, variables any) ([]byte, error) {
	return a.run(ctx, book, variables, nil, nil)
}

func (a *Ansible) Prepared(ctx context.Context, book Book, variables any, record func([]byte) error) ([]byte, error) {
	if record == nil {
		return nil, errors.New("missing preparation recorder")
	}
	return a.run(ctx, book, variables, nil, &handoff{record: record})
}

// adapterEnvironment is the whole environment of the supervisor, and so of
// the playbook, its forks, modules and SSH clients (SAFETY-60).
func adapterEnvironment(ctx context.Context, job string) []string {
	return append([]string{"HOME=" + job, "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}, nativeexec.WorkerEnvironment(ctx)...)
}

func (a *Ansible) run(ctx context.Context, book Book, variables any, target map[string]any, observer *handoff) (reply []byte, runErr error) {
	if !filepath.IsLocal(book.Path) || book.Timeout <= 0 {
		return nil, errors.New("invalid playbook")
	}
	if needsScratch(book.Path) {
		vars, release, err := prepareScratch("/var/lib", nativefs.Ownership{Owners: nativefs.RootOwner}, variables)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := release(); err != nil {
				reply = nil
				runErr = errors.Join(runErr, err)
			}
		}()
		variables = vars
	}
	data, err := ansible.ExtraVariables(variables)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, book.Timeout)
	defer cancel()
	if err = a.stage(ctx); err != nil {
		return nil, err
	}
	job, err := os.MkdirTemp("/tmp", "bootwright-job-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(job)
	vars := filepath.Join(job, "vars.json")
	if err = os.WriteFile(vars, data, 0600); err != nil {
		return nil, err
	}
	inventory := filepath.Join(job, "inventory.json")
	hosts, err := lifecycleInventory(book, variables, target)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(inventory, hosts, 0600); err != nil {
		return nil, err
	}
	lock, _ := ctx.Value(operationKey{}).(*os.File)
	if observer == nil {
		observer = &handoff{}
	}
	output := io.Discard
	sink := outputOf(ctx)
	var kept *redactor
	if sink != nil {
		_, _ = fmt.Fprintf(sink, "# playbook %s started %s\n", book.Path, time.Now().UTC().Format(time.RFC3339))
		kept = newRedactor(sink, lentSnapshot())
		output = kept
	}
	result := protocol.Run(ctx, protocol.Invocation{
		Lock:    lock,
		Program: a.python, Automation: a.dir, Playbook: book.Path,
		Environment: adapterEnvironment(ctx, job),
		LocalTemp:   filepath.Join(job, "local"), RemoteTemp: filepath.Join(job, "remote"), Scratch: job,
		Variables: vars, Inventory: inventory, Command: exec.Command, Output: output,
		Lifecycle: true, Admission: protocol.Lifecycle, StopOnBreach: true,
	}, observer)
	if kept != nil {
		kept.Close()
		_, _ = fmt.Fprintf(sink, "# playbook %s ended %s %s\n", book.Path, result.Kind, result.Exit)
	}
	if result.Kind == protocol.Named && (diagnostics.CheckHint(result.Failure) != "" || result.Failure == diagnostics.ErrIdentityMismatch || result.Failure == diagnostics.ErrMediaTrustUnavailable) {
		return nil, result.Failure
	}
	if result.Kind != protocol.Completed {
		if book.Path == enrollBook.Path {
			return nil, enrollmentStop(observer.stop)
		}
		failed := playFailure(result, observer.reason)
		failed.Stop = redactStop(observer.stop)
		failed.Native = redactNative(observer.native)
		return nil, failed
	}
	return json.Marshal(struct {
		Evidence   json.RawMessage `json:"evidence"`
		Projection json.RawMessage `json:"projection,omitempty"`
	}{result.Evidence, result.Projection})
}

func lifecycleInventory(book Book, variables any, target map[string]any) ([]byte, error) {
	name := "managed"
	local := target == nil
	if local {
		name = "localhost"
		target = map[string]any{"ansible_connection": "local"}
	}
	group := map[string]any{"hosts": map[string]any{name: target}}
	children := map[string]any{"bootwright_target": group}
	if book.Inventory == ClusterNodes {
		fields, _ := variables.(map[string]any)
		request, _ := fields["bootwright_cluster_install_request"].(map[string]any)
		nodes, _ := request["nodes"].([]map[string]any)
		if !local || len(nodes) == 0 {
			return nil, errors.New("cluster installer requires local node inventory")
		}
		// Host aliases isolate per-node facts for the controller's machine
		// ports. Input names and addresses must never select a connection.
		aliases := make(map[string]any, len(nodes))
		for i := range nodes {
			aliases[fmt.Sprintf("bootwright_node_%03d", i)] = map[string]any{
				"ansible_host": "localhost", "ansible_connection": "local",
				"bootwright_controller_host": name, "bootwright_node_index": i,
			}
		}
		children["bootwright_nodes"] = map[string]any{"hosts": aliases}
	}
	return json.Marshal(map[string]any{"all": map[string]any{"children": children}})
}

type handoff struct {
	onTerminal                  func()
	stop                        *protocol.Stop
	native                      *protocol.NativeError
	reason                      protocol.Text
	loaded, completed, prepared bool
	record                      func([]byte) error
}

type groupObserverKey struct{}

// WithGroupObserver reports only running group identifiers. Consumers must
// translate known identifiers to fixed descriptions before displaying them.
func WithGroupObserver(ctx context.Context, observe func(string)) context.Context {
	return context.WithValue(ctx, groupObserverKey{}, observe)
}

func (h *handoff) Judge(ctx context.Context, r protocol.Record, m protocol.Moment) protocol.Verdict {
	// Release a private SSH master before the supervisor waits for all
	// descendants of the playbook to exit.
	if h.onTerminal != nil && (r.Stop != nil || r.Phase == "completed" || r.Phase == "refused") {
		h.onTerminal()
		h.onTerminal = nil
	}
	if r.Stop != nil && h.stop == nil {
		h.stop = r.Stop
	}
	if ctx.Err() != nil || !m.Open || h.completed {
		return protocol.Verdict{}
	}
	switch r.Phase {
	case "loaded":
		if h.loaded || m.Exited {
			return protocol.Verdict{}
		}
		return protocol.Verdict{Valid: true, Acknowledge: true}
	case "prepared":
		if !h.loaded || h.prepared || h.record == nil || m.Exited || len(r.Preparation) == 0 {
			return protocol.Verdict{}
		}
		if err := h.record(r.Preparation); err != nil {
			return protocol.Verdict{Valid: true, Failure: err}
		}
		h.prepared = true
		return protocol.Verdict{Valid: true, Acknowledge: true}
	case "group":
		if observe, ok := ctx.Value(groupObserverKey{}).(func(string)); ok && h.loaded && r.Status == "running" {
			observe(r.Group)
		}
		return protocol.Verdict{Valid: h.loaded}
	case "completed":
		if !h.loaded || h.record != nil && !h.prepared {
			return protocol.Verdict{}
		}
		h.completed = true
		return protocol.Verdict{Valid: h.loaded}
	case "refused":
		if h.loaded && h.reason.Empty() {
			h.reason = protocol.NewText(r.Reason)
			h.native = r.NativeError
		}
		return protocol.Verdict{Valid: h.loaded, Failure: refusal(r)}
	}
	return protocol.Verdict{}
}
func (h *handoff) Acknowledged(protocol.Record) { h.loaded = true }
func (*handoff) Spare() bool                    { return false }
func (*handoff) Drain(bool) time.Duration       { return 5 * time.Second }

// Match only the closed tokens emitted by adapter_fault. The refusal's reason
// token and native error reach an operator only as bounded text after
// Bootwright's own, lent values redacted (PlayError); its detail never does.
func refusal(r protocol.Record) error {
	if r.Reason == "hardware-identity-mismatch" && r.Detail == "" {
		return diagnostics.ErrIdentityMismatch
	}
	if r.Reason == "media-trust-unavailable" {
		return diagnostics.ErrMediaTrustUnavailable
	}
	if r.Reason == "adapter-transport" || r.Reason == "target-unanswered" {
		switch r.Detail {
		case "fault:certificate":
			return diagnostics.ErrCertificate
		case "fault:credential":
			return diagnostics.ErrCredential
		case "fault:dns":
			return diagnostics.ErrDNS
		case "fault:unreachable":
			return diagnostics.ErrUnreachable
		case "fault:timeout":
			return diagnostics.ErrTimeout
		case "fault:proxy":
			return diagnostics.ErrProxy
		}
	}
	return errors.New("native step refused")
}
