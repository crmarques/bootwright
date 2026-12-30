package cli

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// asRoot is a variable with a folder. With it, the test program puts this folder in the place of `/`, `/var` and `/run`,
// with everything else of this host in it, and becomes another program. In its own namespaces it can do so as `root`.
const asRoot = "TEST_NEW_ROOT"

func enter(root string, line []string) error {
	entries, err := os.ReadDir("/")
	if err != nil {
		return err
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	for _, entry := range entries {
		to := filepath.Join(root, entry.Name())
		if target, err := os.Readlink("/" + entry.Name()); err == nil {
			if err := os.Symlink(target, to); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		} else if entry.IsDir() && entry.Name() != "var" && entry.Name() != "run" {
			if err := errors.Join(os.MkdirAll(to, 0o755), unix.Mount("/"+entry.Name(), to, "", unix.MS_BIND|unix.MS_REC, "")); err != nil {
				return fmt.Errorf("%s: %w", to, err)
			}
		}
	}
	// The timer of the copies must reach neither systemd nor its folders here.
	quiet := root + "/run/quiet"
	if err := os.WriteFile(quiet, []byte("#!/bin/sh\n"), 0o755); err != nil {
		return err
	}
	for _, name := range []string{"/usr/bin/systemctl", "/usr/sbin/restorecon"} {
		if err := unix.Mount(quiet, root+name, "", unix.MS_BIND, ""); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	for _, folder := range []string{"/etc/systemd/system", "/usr/local"} {
		if err := unix.Mount("tmpfs", root+folder, "tmpfs", 0, "mode=755"); err != nil {
			return fmt.Errorf("%s: %w", folder, err)
		}
	}
	if err := errors.Join(unix.Chroot(root), os.Chdir("/")); err != nil {
		return err
	}
	return syscall.Exec(line[0], line, []string{"PATH=/usr/bin", "LANG=C.UTF-8"})
}

// platform is a controller, and the made-up product of internal/build with its things. One folder is `/` for the program
// that `make build` makes, except that its extensions are that product.
type platform struct {
	*testing.T
	root, world, program, repo string
}

func newPlatform(t *testing.T) *platform {
	root, err := os.MkdirTemp("/dev/shm", "bootwright-root-")
	ok(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	p := &platform{T: t, root: root, world: t.TempDir() + "/worlds/demo", program: filepath.Join(t.TempDir(), "bootwright"), repo: t.TempDir()}
	for _, folder := range []string{"var/lib", "run"} {
		ok(t, os.MkdirAll(filepath.Join(root, folder), 0o755))
	}
	ok(t, os.Mkdir(p.base(), 0o700))
	for _, folder := range []string{"things", "scars", "last"} {
		ok(t, os.MkdirAll(filepath.Join(p.world, folder), 0o755))
	}
	p.build()
	p.input()
	return p
}

func (p *platform) base() string { return p.root + "/var/lib/bootwright" }

// build makes the program with other extensions and add-ons.
func (p *platform) build() {
	source, err := filepath.Abs("../..")
	ok(p, err)
	replace := map[string]string{}
	walk := func(folder string, do func(name string)) {
		ok(p, filepath.WalkDir(folder, func(name string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				do(name)
			}
			return err
		}))
	}
	for _, folder := range []string{"extensions", "addons"} {
		walk(filepath.Join(source, folder), func(name string) { replace[name] = "" })
	}
	product := filepath.Join(source, "internal/build/testdata/build")
	walk(product, func(name string) { replace[source+strings.TrimPrefix(name, product)] = name })
	write(p, p.world+"/root", filepath.Dir(p.world), 0o600)
	replace[source+"/extensions/demo/lib/root"] = p.world + "/root"
	gz, sum := packed(p)
	write(p, p.world+"/render.gz", string(gz), 0o600)
	write(p, p.world+"/render.sha256", sum, 0o600)
	for _, name := range []string{"helm", "kustomize"} {
		for _, ending := range []string{".gz", ".sha256"} {
			replace[source+"/.cache/render/"+name+ending] = p.world + "/render" + ending
		}
	}
	overlay, err := json.Marshal(map[string]any{"Replace": replace})
	ok(p, err)
	write(p, p.world+"/overlay.json", string(overlay), 0o600)
	cmd := exec.Command("go", "build", "-buildvcs=false", "-tags", "render", "-overlay", p.world+"/overlay.json", "-o", p.program, source+"/cmd/bootwright")
	if out, err := cmd.CombinedOutput(); err != nil {
		p.Fatalf("%v %s", err, out)
	}
}

// input takes the storage of the platform of internal/build: a physical machine with a system, and a storage cluster.
func (p *platform) input() {
	certificate := func() keyring.Value {
		ring, _ := p.context().Keyring()
		return ring["Secret/media-tls"]
	}
	web := buildtest.Serve(p, certificate, func(answer http.ResponseWriter, r *http.Request) {
		buildtest.Media(p.base()+"/services/demo/media", answer, r)
	})
	write(p, p.world+"/system.iso", "image", 0o600)
	files, err := buildtest.Input(p.world, web, nil)
	ok(p, err)
	for _, name := range []string{"environment", "secrets", "networks/machines", "networks/plain", "machines/rack", "machines/host-store-01",
		"machines/controller", "machines/store-01", "services/media", "services/system", "storage/store", "storage/volumes", "storage/objects", "storage/user"} {
		name = "input-files/" + name + ".yaml"
		write(p, p.repo+"/"+name, files[name], 0o644)
	}
	git := &bench{t: p.T, repo: p.repo}
	git.git("init", "--quiet", "--initial-branch=main")
	git.commit()
}

func (p *platform) context() *store.Context {
	c, err := store.Store{Base: p.base(), User: os.Getuid()}.Open("demo")
	ok(p, err)
	return c
}

func (p *platform) save(name string, value any) {
	data, err := json.Marshal(value)
	ok(p, err)
	write(p, filepath.Join(p.world, name), string(data), 0o600)
}

// command starts the built program as `root` of its own namespaces.
func (p *platform) command(line string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], append([]string{p.program}, strings.Fields(line)...)...)
	cmd.Env = []string{asRoot + "=" + p.root}
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}}
	return cmd
}

func (p *platform) want(line string, code int, texts ...string) string {
	p.Helper()
	var out, complaint bytes.Buffer
	cmd := p.command(line)
	cmd.Stdout, cmd.Stderr = &out, &complaint
	_ = cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
		p.Fatalf("%s: %v, want %d\n%s%s", line, cmd.ProcessState, code, out.String(), complaint.String())
	}
	for _, text := range texts {
		if !strings.Contains(out.String()+complaint.String(), text) {
			p.Errorf("%s: no %q in\n%s%s", line, text, out.String(), complaint.String())
		}
	}
	return out.String()
}

// interrupt starts a command, and stops it when the call of a unit hangs. The records stay as they are then, as after a loss
// of power (BUILD-17).
func (p *platform) interrupt(line, unit, operation, at string) string {
	p.Helper()
	p.save("disturb", []map[string]string{{"unit": unit, "operation": operation, "at": at, "do": "hang"}})
	_ = os.Remove(p.world + "/disturbed")
	cmd := p.command(line)
	var screen bytes.Buffer
	cmd.Stdout, cmd.Stderr = &screen, &screen
	ok(p, cmd.Start())
	p.Cleanup(func() { _ = cmd.Process.Kill() })
	until(p.T, line+" hangs", func() bool {
		data, _ := os.ReadFile(p.world + "/disturbed")
		return len(data) > 0
	})
	ok(p, cmd.Process.Signal(syscall.SIGINT))
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 130 {
		p.Fatal(cmd.ProcessState, screen.String())
	}
	return strings.Join(strings.Fields(screen.String()), " ")
}

// start makes the context, and the machine that a person has put into the rack.
func (p *platform) start() {
	p.Helper()
	p.want("context init --name demo --yes --repository "+p.repo, 0)
	p.want("context use --name demo --yes", 0)
	p.save("about", map[string]any{"id": p.context().ID, "records": p.base() + "/contexts/demo/records",
		"into": []string{"Secret/user-key"}, "kubeconfigs": map[string]string{}})
	p.save("things/machine_host-store-01", map[string]any{"owner": nil, "nativeID": "~0123456789abcdef0123456789abcdef",
		"macAddresses": []string{"02:00:00:00:01:01"}, "power": "off", "medium": nil, "disk": nil})
}

// values gives every secret value.
func (p *platform) values() {
	p.Helper()
	p.want("secret generate --yes", 0)
	write(p, p.world+"/user", "admin", 0o600)
	write(p, p.world+"/password", "a-password-of-the-hardware", 0o600)
	p.want("secret set --name hardware --part username --from-file "+p.world+"/user --part password --from-file "+p.world+"/password --yes", 0)
}

func (p *platform) effects() string {
	data, _ := os.ReadFile(p.world + "/effects")
	return string(data)
}

// Proves: CONTROLLER-26, MACHINES-41, MACHINES-42, MACHINES-110, MACHINES-111, INPUT-8, BUILD-2, BUILD-4, BUILD-5, BUILD-9, BUILD-14, BUILD-17, BUILD-18, BUILD-19, CAPTURE-5, DESTROY-80, DESTROY-81, DESTROY-89, HANDOVER-13, OUTPUT-10, OUTPUT-12, OUTPUT-32, SAFETY-85, SAFETY-86
func TestFromTheInputToAPlatformAndBack(t *testing.T) {
	p := newPlatform(t)
	storage := p.repo + "/input-files/storage/store.yaml"
	good, err := os.ReadFile(storage)
	ok(t, err)
	write(t, storage, strings.Replace(string(good), `release: "1"`, `release: "0"`, 1), 0o644)
	p.want("validate --repository "+p.repo, 3, "StorageCluster/store spec.config.release: there is no release 0", "file: input-files/storage/store.yaml:17")
	write(t, storage, string(good), 0o644)
	p.want("validate --repository "+p.repo, 0, "The input is valid.")

	p.start()

	p.want("plan", 2, "secrets.value-missing", "Secret/hardware")
	p.values()

	p.want("plan", 0, "Machine/store-01", "StoragePool/volumes", "Next: Run `bootwright apply`.")
	p.want("apply --yes", 2, "This gets lost", "DISK-STORE-01", "safety.no-consent", "--confirm demo")
	if p.effects() != "" {
		t.Fatal("something happened without consent:", p.effects())
	}

	write(p, p.world+"/by-hand", "", 0o600) // the made-up product takes work that has no record
	p.want("machine inspect --name store-01", 0, "02:00:00:00:01:01", "serialNumber DISK-STORE-01, sizeBytes 480103981056", "not reported", "power")
	p.want("machine inspect --name stroe-01", 2, "cli.unknown", "did you mean store-01?")
	p.want("machine inspect --name controller", 2, "machines.refused")
	p.want("machine power --name controller --off --yes", 2, "machines.refused")
	p.want("machine power --name store-01 --off", 2, "This turns off the machine store-01.", "still on after 5 minutes, it cuts the power", "safety.no-consent")
	p.want("machine power --name store-01 --on --yes", 0, "Machine/store-01: done after", "The machine store-01 is on.")
	p.want("machine power --name store-01 --off --yes", 0, "The machine store-01 is off.")
	p.want("machine eject --name Machine/store-01 --yes", 0, "No medium of this context is in the machine store-01.")
	if effects := strings.Fields(p.effects()); !slices.Equal(effects, strings.Fields("Machine/store-01 power: power on Machine/store-01 power: power off")) {
		t.Error(effects)
	}
	if records, err := p.context().Records(); err != nil || len(records) > 0 {
		t.Error("a command for a machine wrote a record:", records, err)
	}
	ok(t, os.Remove(p.world+"/by-hand"))
	p.want("ssh --name store-01", 2, "calls.host-key", "Build the machine first.")
	if out := p.want("ssh --name controller -- echo here; exit 7", 7); out != "here\n" {
		t.Errorf("%q", out)
	}

	p.want("context fetch --context demo", 0, "The context demo has no platform repository yet") // as the timer starts it
	p.want("plan --only StorageCluster/stroe", 2, "cli.unknown", "did you mean StorageCluster/store?")
	if only := p.want("plan --only ArtifactServer/media", 0, "Machine/controller", "2 of 2 units are not done"); strings.Contains(only, "store-01") {
		t.Error(only)
	}
	screen := p.interrupt("apply --confirm demo", "StorageCluster/store", "create", "after begin")
	for _, text := range []string{"Machine/store-01: started", "Machine/store-01: done after", "Interrupted.", "StorageCluster/store: stopped after", "StorageCluster/store interrupted", "StoragePool/volumes waits"} {
		if !strings.Contains(screen, text) {
			t.Errorf("no %q in %s", text, screen)
		}
	}
	if out := p.want("status", 0, "working", "Next: Run `bootwright plan`, then `bootwright apply`."); strings.Count(out, "StorageCluster/store") != 1 {
		t.Error(out)
	}

	logs := len(p.logs())
	p.want("plan", 0, "StorageCluster/store    restart", "This gets lost", "StorageCluster/store with its data",
		"note build.failed: StorageCluster/store: The demo finds it partial.\n"+
			"  next: When `bootwright plan` calls it complete, for example after a repair, nothing gets lost. Else `bootwright apply` builds it again.")
	if len(p.logs()) != logs {
		t.Error("a unit that starts again is no failure of `plan`, and it leaves a log")
	}

	p.save("disturb", []map[string]string{{"unit": "StorageCluster/store", "operation": "create", "at": "after member store-01", "do": "fail"},
		{"unit": "StoragePool/volumes", "operation": "create", "at": "begin", "do": "fail"}})
	p.want("apply --confirm demo", 1, "error demo.failed: StorageCluster/store: The test ends `create` at `after member store-01`.",
		"and one that is complete by then is not built again.")
	if out := p.want("plan", 0, "StorageCluster/store    complete", "StorageCluster/store is complete, and only gets its record."); strings.Contains(out, "gets lost") {
		t.Error(out)
	}
	p.want("apply --yes", 1, "StoragePool/volumes     failed", "error demo.failed: StoragePool/volumes: The test ends `create` at `begin`.",
		"next: Read `bootwright logs --name StoragePool/volumes`")
	p.save("disturb", []any{})
	units := document(t, p.want("apply --yes -o json", 0))["result"].(map[string]any)["units"].([]any) // `create` alone completes the pool
	if one := units[0].(map[string]any); len(units) != 1 || one["unit"] != "StoragePool/volumes" || one["result"] != "done" {
		t.Error(units)
	}
	before := p.effects()
	p.want("apply --confirm other", 2, "names the context other, but this is demo")
	p.want("apply", 0, "Every unit is done already.", "These services run on this controller: ArtifactServer/media", "Secret/login")
	if p.effects() != before {
		t.Error("an `apply` with nothing to do had an effect")
	}
	p.want("status", 0, "Units: 7 done, 0 not done.")
	p.want("plan", 0, "0 of 7 units are not done.", "say the records. `bootwright capture --check` looks at the platform.")
	p.want("secret reveal --name user-key --part username", 0, "user")

	p.want("destroy --all", 2, "Looking at what goes ...", "safety.no-consent", "--confirm demo")
	p.want("destroy --name StorageCluster/store", 2, "it goes together with StorageCluster/store", "data disk serialNumber DATA-STORE-01",
		"but others can still read it with the right tools")
	p.want("destroy --name StorageCluster/store --confirm other", 2, "names the context other, but this is demo")

	// The controller loses its power in the middle of a `destroy`. What it had not begun with is still `done`.
	if screen := p.interrupt("destroy --all --confirm demo", "StorageCluster/store", "remove", "begin"); !strings.Contains(screen, "It goes on with what is left.") {
		t.Error(screen)
	}
	p.save("disturb", []any{})
	begun := "ObjectGateway/objects, ObjectUser/user, StorageCluster/store, StoragePool/volumes"
	names := strings.ReplaceAll(begun, " ", "")
	out := p.want("status", 0, "Units: 3 done, 4 not done.",
		"Next: Run `bootwright destroy --name StorageCluster/store` to go on with the removal, or `bootwright apply` to build what the input files declare.")
	for _, unit := range strings.Split(begun, ", ") {
		if !regexp.MustCompile("(?m)^" + unit + " +removing +`destroy` ended before the result$").MatchString(out) {
			t.Errorf("no word about %s in %s", unit, out)
		}
	}
	if out := p.want("plan", 0, "StorageCluster/store    restart", "note build.failed: StorageCluster/store: Its removal has begun.\n  next: `bootwright apply` builds it again.",
		"Next: Run `bootwright apply`."); strings.Contains(out, "destroy") {
		t.Error(out)
	}
	if out := p.want("capture --check", 0, "`destroy` has begun with these, so they are not compared with the platform: "+begun,
		"Run `bootwright destroy --name "+names+"` to go on with the removal, or `bootwright apply` to build them again."); strings.Contains(out, "Never built") {
		t.Error(out)
	}
	p.want("destroy --name "+names, 2, "safety.no-consent") // as `capture` says
	// With the cluster as `status` says, and one of its machines, whose removal fails.
	p.save("disturb", []any{map[string]any{"unit": "Machine/store-01", "operation": "remove", "at": "begin", "do": "fail"}})
	const both = "destroy --name StorageCluster/store,Machine/store-01 --confirm demo"
	p.want(both, 1, "demo.failed", "Next: Remove the causes below, then run `bootwright destroy --name Machine/store-01`. It goes on with what is left.")
	p.save("disturb", []any{})
	p.want(both, 2, "cli.unknown", "When an earlier try took it away, go on with `bootwright destroy --name Machine/store-01`.")
	p.want("status", 0, "Units: 2 done, 5 not done.", "it is not built", "Next: Run `bootwright logs --name Machine/store-01`, remove the cause")
	p.want("destroy --all --confirm demo", 0, "Next: Run `bootwright apply`", "`bootwright context delete --name demo`")
	p.want("status", 0, "(applied)", "Units: 0 done, 7 not done.", "Next: Run `bootwright plan`, then `bootwright apply`.")
	left, err := os.ReadDir(p.world + "/things")
	ok(t, err)
	if len(left) != 1 || left[0].Name() != "machine_host-store-01" {
		t.Error("something is left:", left)
	}
	if broken, _ := os.ReadFile(p.world + "/broken"); len(broken) > 0 {
		t.Error(string(broken))
	}
	p.want("context delete --name demo --confirm demo", 0)
}

// The records of a machine and of what stands in it go. A machine that only got its installer from there stays `done`, with
// a need that has no record any more, and each command works on.
//
// Proves: DESTROY-81, DESTROY-86, CONTEXT-19
func TestAUnitWhoseNeedIsForgotten(t *testing.T) {
	p := newPlatform(t)
	p.start()
	p.values()
	p.want("apply --confirm demo", 0)
	p.want("forget --name Machine/controller", 2, "ArtifactServer/media   it stands in Machine/controller", "Machine/store-01   ArtifactServer/media", "safety.no-consent")
	p.want("forget --name Machine/controller --confirm demo", 0, "Forgotten: ArtifactServer/media, Machine/controller.")
	p.want("status", 0, "Units: 5 done, 2 not done.", "ArtifactServer/media   new", "Next: Run `bootwright plan`, then `bootwright apply`.")
	p.want("capture --check", 0, "Never built to the end, so not compared with the platform: ArtifactServer/media, Machine/controller")
	p.want("capture --yes", 0)
	p.want("state list", 0, "applied")
	p.want("state show --state 1", 0, "State 1: applied")
	p.want("plan", 0, "2 of 7 units are not done")
	cmd := p.command("export --to " + p.world + "/demo.export")
	cmd.Stdin = strings.NewReader("a long passphrase\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, out)
	}
	p.want("destroy --name Machine/store-01", 2, "StorageCluster/store    it stands in Machine/store-01", "it goes together with StorageCluster/store")
	p.want("destroy --all --confirm demo", 0)
	if records, err := p.context().Records(); err != nil || len(records) > 0 {
		t.Error("these stay:", records, err)
	}
}

// A machine burns down with its storage cluster, and gets built again. An add-on of the operator stands on another machine and
// has a login of the lost cluster. So it is connected again, and each command says so until that has gone well.
//
// Proves: BUILD-4, BUILD-18, BUILD-21, BUILD-22, BUILD-23, CONTEXT-19, DESTROY-86
func TestALostClusterIsBuiltAgain(t *testing.T) {
	p := newPlatform(t)
	for name, text := range map[string]string{
		"addons/guest/README.md": "# guest\n\nAn add-on that logs in.\n",
		"addons/guest/addon.yaml": `apiVersion: bootwright.io/v1alpha1
kind: Addon
metadata:
  name: guest

spec:
  description: Keeps a login.

  target:
    kind: Machine

  inputs:
    secrets:
      - name: login
        type: usernamePassword
        description: The login.

  flow:
    - name: enter
      program:
        path: enter.py

        config:
          file: ` + p.world + `/guest
`,
		"addons/guest/programs/enter.py": `"""Keeps a login."""

import os

from bootwright.call import Failure


def program(call):
    file = call.inputs["config"]["file"]
    if os.path.exists(file + "-closed"):
        raise Failure("addons.program", "The door is closed.")
    with open(file, "w", encoding="utf-8") as stream:
        stream.write(call.secret("login", "password"))


def read(call):
    return call.answer("present" if os.path.exists(call.inputs["config"]["file"]) else "absent")


def remove(call):
    if os.path.exists(call.inputs["config"]["file"]):
        os.remove(call.inputs["config"]["file"])
`,
		"input-files/addons/guest.yaml": `apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: guest

spec:
  addon: guest

  targets:
    kind: Machine

    names:
      - controller

  inputs:
    secrets:
      login: user-key
`,
	} {
		write(t, p.repo+"/"+name, text, 0o644)
	}
	(&bench{t: t, repo: p.repo}).commit()
	p.start()
	p.values()
	p.want("apply --confirm demo", 0)
	login := func() (has, wants string) {
		t.Helper()
		data, err := os.ReadFile(p.world + "/guest")
		ok(t, err)
		ring, err := p.context().Keyring()
		ok(t, err)
		return string(data), string(ring["Secret/user-key"].Parts["password"])
	}
	old, _ := login()

	for _, pattern := range []string{"storage_*", "object_*"} {
		things, err := filepath.Glob(p.world + "/things/" + pattern)
		if err != nil || len(things) == 0 {
			t.Fatal(pattern, things, err)
		}
		for _, thing := range things {
			ok(t, os.Remove(thing))
		}
	}
	p.save("things/machine_host-store-01", map[string]any{"owner": nil, "nativeID": "~fedcba9876543210fedcba9876543210",
		"macAddresses": []string{"02:00:00:00:01:01"}, "power": "off", "medium": nil, "disk": nil})
	p.want("forget --name Machine/store-01 --confirm demo", 0, "Forgotten: ", "StorageCluster/store", "ObjectUser/user")

	const guest = "AddonBinding/guest@controller"
	p.want("status", 0, "Units: 3 done, 5 not done.", guest+"   it gets connected to ObjectUser/user again", "Next: Run `bootwright plan`, then `bootwright apply`.")
	p.want("plan", 0, guest+"   connect ", "5 of 8 units are not done.", guest+" stands, and gets connected again, because ObjectUser/user is new.")
	if plan := document(t, p.want("plan -o json", 0))["result"].(map[string]any); fmt.Sprint(plan["connects"]) != "[map[new:[ObjectUser/user] unit:"+guest+"]]" {
		t.Error(plan["connects"])
	}

	// The new cluster stands, but the add-on does not get in.
	write(t, p.world+"/guest-closed", "", 0o600)
	p.want("apply --confirm demo", 1, guest+" stands, and gets connected again, because ObjectUser/user is new.", "The door is closed.", "Next: Remove the causes below")
	if has, wants := login(); has != old || wants == old {
		t.Errorf("the add-on has %q, and the keyring %q", has, wants)
	}
	p.want("status", 0, "Units: 8 done, 0 not done.", "it gets connected to ObjectUser/user again. The last try: The door is closed.", "Next: Run `bootwright logs --name "+guest+"`, remove the cause, then run `bootwright apply`.")
	p.want("plan", 0, "Every unit is done, and 1 will be connected again.", "Next: Run `bootwright apply`.")
	p.want("apply", 2, "safety.no-consent")

	ok(t, os.Remove(p.world+"/guest-closed"))
	p.want("apply --confirm demo", 0, guest+"   done")
	if has, wants := login(); has != wants || has == old {
		t.Errorf("the add-on has %q, and the keyring %q", has, wants)
	}
	if out := p.want("status", 0, "(applied)", "Units: 8 done, 0 not done."); strings.Contains(out, "again") || strings.Contains(out, "bootwright apply") {
		t.Error(out)
	}
	if out := p.want("apply", 0, "Every unit is done already."); strings.Contains(out, "again") {
		t.Error(out)
	}
}

// Proves: CONTROLLER-41, CLI-38
func TestRootDoesNothingWithoutTheProxyOfTheCaller(t *testing.T) {
	p := newPlatform(t)
	for path, code := range map[string]int{"": 0, "/dev/shm/bootwright-proxy-0": 2, "/etc/passwd": 2} {
		cmd := p.command("x")
		cmd.Args = []string{os.Args[0], "/usr/bin/env", proxyPath + "=" + path, p.program, "context", "list", "-o", "json"}
		out, _ := cmd.Output()
		result := document(t, string(out))
		if said := fmt.Sprint(result["diagnostics"]); cmd.ProcessState.ExitCode() != code || strings.Contains(said, "cannot take the proxy variables") != (code == 2) {
			t.Errorf("%q: %v %s", path, cmd.ProcessState, out)
		}
	}
}

// Proves: CAPTURE-5, CAPTURE-6, CAPTURE-7, CAPTURE-9, CAPTURE-10, OUTPUT-12
func TestCapture(t *testing.T) {
	p := newPlatform(t)
	p.start()
	p.values()
	const same = "What was built is as the input files say."
	p.want("apply --confirm demo --only Machine/store-01", 0)
	if out := p.want("capture --check", 0, same); !regexp.MustCompile(`Never built to the end, so not compared with the platform: .*StorageCluster/store`).MatchString(out) || strings.Contains(out, "Machine/store-01") {
		t.Error(out)
	}
	p.want("apply --confirm demo", 0)
	for _, line := range []string{"capture --check", "capture --yes"} {
		if out := p.want(line, 0, same); strings.Contains(out, "Never built") {
			t.Error(out)
		}
	}

	p.save("disturb", []map[string]any{{"unit": "StorageCluster/store", "operation": "read", "answer": "present",
		"outputs": map[string]any{"declared": map[string]any{"StorageCluster.spec.config.release": "2"}}}})
	p.want("capture --check", 3, "These values go into the files:", "input-files/storage/store.yaml:17")
	if result := document(t, p.want("capture --check -o json", 3))["result"].(map[string]any)["found"].(map[string]any); len(result["values"].([]any)) != 1 {
		t.Error(result)
	}
	p.want("capture --check --name Machine/store-01", 0)
	differs := map[string]any{"unit": "StorageCluster/store", "operation": "read", "answer": "present",
		"outputs": map[string]any{"declared": map[string]any{"StorageCluster.spec.config.release": "2"}}}
	silent := map[string]any{"unit": "ArtifactServer/media", "operation": "read", "answer": "unknown"}
	p.save("disturb", []any{silent})
	for _, line := range []string{"capture --check", "capture"} {
		if out := p.want(line, 1, "ArtifactServer/media"); strings.Contains(out, same) {
			t.Error("no answer counts as equal:", out)
		}
	}
	p.save("disturb", []any{differs, silent})
	p.want("capture --check", 1, "These values go into the files:", "ArtifactServer/media")
	p.save("disturb", []any{differs})
	p.want("capture --name StorageCluster/stroe", 2, "did you mean StorageCluster/store?")
	p.want("capture", 2, "This makes one commit", "safety.no-consent")
	file := p.repo + "/input-files/storage/store.yaml"
	if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), `release: "1"`) {
		t.Error("the file changed without consent:", err)
	}
	p.want("capture --yes", 0, "This is commit ", "Next: Run `bootwright state show --state 2`.")
	if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), `release: "2"`) {
		t.Errorf("%s %v", data, err)
	}
	p.want("capture --check", 0)
	p.want("apply", 0, "Every unit is done already.")
	p.want("state show --state 2", 0, "State 2: captured", "StorageCluster/store", `"1"`, `"2"`)

	// A repository has another value than the binding of an add-on (CAPTURE-10).
	web := httptest.NewServer(nil) // only its address counts
	defer web.Close()
	files, err := buildtest.Input(p.world, web, nil)
	ok(t, err)
	for _, name := range []string{"clusters/other", "git/outside", "git/shared", "git/engines", "git/engine", "addons/engine"} {
		name = "input-files/" + name + ".yaml"
		write(t, p.repo+"/"+name, strings.NewReplacer("serverRef: forge", "serverRef: outside", "      - hub\n      - west\n", "      - other\n").Replace(files[name]), 0o644)
	}
	file = p.repo + "/input-files/addons/cache.yaml"
	write(t, file, "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: cache\n\nspec:\n  addon: cache\n\n  targets:\n    kind: KubernetesCluster\n\n    names:\n      - other\n\n"+
		"  gitOps:\n    repositoryRef: shared\n\n  inputs:\n    values:\n      version: \"4.20\"\n", 0o644)
	inGit := p.repo + "/gitops-repos/shared/cache/clusters/other/operator/inputs.yaml"
	write(t, inGit, "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: inputs\n\ndata:\n  version: \"4.21\"\n", 0o644)
	git := &bench{t: t, repo: p.repo}
	git.commit()
	const run = "capture --name AddonBinding/cache@other"
	p.want(run+" --check", 3, "AddonBinding/cache@other", "spec.inputs.version", `"4.20"`, `"4.21"`, "input-files/addons/cache.yaml:20")
	p.want(run+" --yes", 0, "This is commit ")
	if data, err := os.ReadFile(file); err != nil || !strings.HasSuffix(string(data), "version: \"4.21\"\n") {
		t.Errorf("%s %v", data, err)
	}
	p.want(run+" --check", 0)
	write(t, inGit, "data: [\n", 0o644)
	git.commit()
	p.want(run+" --check", 3, "unreadable", "gitops-repos/shared/cache/clusters/other/operator/inputs.yaml:")

	write(t, file, "changed", 0o644)
	p.want("capture --yes", 2, "input.uncommitted")
}

// Proves: CONTEXT-20
func TestALookHidesNoLogOfABuild(t *testing.T) {
	p := newPlatform(t)
	p.start()
	p.values()
	const unit = "StorageCluster/store"
	last := func(command string) {
		t.Helper()
		if out := p.want("logs --name "+unit, 0); !strings.HasPrefix(out, "# bootwright "+command+" | "+unit+" | ") {
			t.Errorf("not the log of %s: %s", command, out)
		}
	}
	p.want("plan", 0)
	p.want("logs", 0, "There is no log yet.")
	p.want("apply --confirm demo", 0)
	built := p.want("logs --name "+unit, 0, "# bootwright apply | "+unit+" | create")
	for _, line := range []string{"capture --check", "capture --yes", "capture", "plan", "machine inspect --name store-01"} {
		p.want(line, 0)
		if out := p.want("logs --name "+unit, 0); out != built {
			t.Errorf("after %s: %s", line, out)
		}
	}
	differs := map[string]any{"unit": unit, "operation": "read", "answer": "present",
		"outputs": map[string]any{"declared": map[string]any{"StorageCluster.spec.config.release": "2"}}}
	p.save("disturb", []any{differs})
	p.want("capture --check", 3)
	last("apply")
	p.want("capture", 2, "safety.no-consent")
	last("apply")

	before := len(p.logs())
	p.save("disturb", []any{map[string]any{"unit": "Machine/store-01", "operation": "read", "at": "begin", "do": "fail"}})
	p.want("machine inspect --name store-01", 2, "demo.failed")
	p.save("disturb", []any{map[string]any{"unit": unit, "operation": "read", "answer": "unknown"}})
	p.want("capture --check", 1, unit)
	p.save("disturb", []any{map[string]any{"unit": unit, "operation": "read", "at": "begin", "do": "hang"}})
	ok(t, os.RemoveAll(p.world+"/disturbed"))
	cmd := p.command("capture --check")
	ok(t, cmd.Start())
	until(t, "the look waits", func() bool {
		data, _ := os.ReadFile(p.world + "/disturbed")
		return len(data) > 0
	})
	ok(t, cmd.Process.Signal(syscall.SIGINT))
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 130 {
		t.Error(cmd.ProcessState)
	}
	if after := p.logs(); len(after) != before+3 {
		t.Error("what went wrong has no log:", after)
	}

	p.save("disturb", []any{})
	p.want("destroy --name StoragePool/volumes --confirm demo", 0)
	p.want("status", 0, "(applied)", "Units: 6 done, 1 not done.", "StoragePool/volumes   new", "Next: Run `bootwright plan`, then `bootwright apply`.")
	ok(t, os.Remove(p.repo+"/input-files/storage/user.yaml"))
	(&bench{t: t, repo: p.repo}).commit()
	before = len(p.logs())
	p.want("plan", 0, "build.undeclared", "StoragePool/volumes")
	if after := p.logs(); len(after) != before {
		t.Error("a good plan leaves a log:", after)
	}
	for _, line := range []string{"apply", "destroy --name StorageCluster/store,ObjectGateway/objects,ObjectUser/user"} {
		if p.want(line, 2, "safety.no-consent"); len(p.logs()) != before {
			t.Error("a question that was answered with no leaves a log:", line, p.logs())
		}
	}
	p.save("disturb", []any{map[string]any{"unit": "StoragePool/volumes", "operation": "read", "at": "begin", "do": "fail"}})
	p.want("plan", 0, "demo.failed")
	if after := p.logs(); len(after) != before+1 {
		t.Error("the look that failed has no log:", after)
	}
	p.interrupt("destroy --name ObjectUser/user --confirm demo", "ObjectUser/user", "remove", "begin")
	p.want("capture --check", 0, "`destroy` has begun with these, so they are not compared with the platform: ObjectUser/user") // no file declares it any more
}

// logs gives the folders with logs.
func (p *platform) logs() []os.DirEntry {
	p.Helper()
	all, err := os.ReadDir(p.context().LogPath("."))
	ok(p, err)
	return all
}

func (p *platform) tags() string {
	p.Helper()
	out, err := exec.Command("/usr/bin/git", "-C", p.repo, "tag", "--list").CombinedOutput()
	ok(p, err)
	return string(out)
}

// Proves: OUTPUT-12, BUILD-2
func TestARefusalComesBeforeTheFirstEffect(t *testing.T) {
	p := newPlatform(t)
	p.start()
	change := func(do func(ring keyring.Ring) error) {
		t.Helper()
		w, err := p.context().Lock("secret set")
		ok(t, err)
		defer w.Unlock()
		ok(t, w.ChangeKeyring(do))
	}
	refused := func(text string) {
		t.Helper()
		p.want("plan --only ArtifactServer/media", 2, text)
		if p.want("apply --only ArtifactServer/media --yes", 2, text); p.tags() != "" {
			t.Error("refused, and the commit has a mark:", p.tags())
		}
	}
	change(func(ring keyring.Ring) error { // of an earlier declaration
		return ring.Set("Secret/media-tls", keyring.Spec{Type: "token"}, map[string][]byte{"": []byte("a-token")})
	})
	refused("Secret/media-tls")
	change(func(ring keyring.Ring) error {
		delete(ring, "Secret/media-tls")
		crt, key := oldAuthority(t)
		return ring.Set("Secret/authority", keyring.Spec{Type: "tlsCertificate"}, map[string][]byte{"tls.crt": crt, "tls.key": key})
	})
	refused("Secret/authority")
	change(func(ring keyring.Ring) error { delete(ring, "Secret/authority"); return nil })

	// The keyring breaks after the last check, so only the mark of the commit is made.
	person, program := pseudoTerminal(t)
	cmd := p.command("apply --only ArtifactServer/media")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = program, program, program
	cmd.SysProcAttr.Setsid, cmd.SysProcAttr.Setctty = true, true
	ok(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	screen := watch(person)
	screen.wait(t, "Type yes to go on: ")
	write(t, p.base()+"/contexts/demo/keyring", "broken", 0o600)
	_, err := screen.WriteString("yes\n")
	ok(t, err)
	if _ = cmd.Wait(); cmd.ProcessState.ExitCode() != 1 || p.tags() == "" {
		t.Error("the commit has its mark, so it is no refusal:", cmd.ProcessState, p.tags())
	}
}

func oldAuthority(t *testing.T) (crt, key []byte) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ok(t, err)
	about := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "old"}, NotBefore: time.Now().AddDate(0, 0, -2),
		NotAfter: time.Now().AddDate(0, 0, -1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, about, about, private.Public(), private)
	ok(t, err)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(private)
	ok(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
}
