package controller

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func approveAll(Changes) error { return nil }

func installed(t *testing.T) *fakeHost {
	t.Helper()
	f := fakeController(t)
	if _, err := f.h.Setup(t.Context(), false, false, approveAll); err != nil {
		t.Fatal(err)
	}
	return f
}

func mkdirs(t *testing.T, mode os.FileMode, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.MkdirAll(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func codes(err error) []string {
	var out []string
	for _, d := range diagnostics.Of(err) {
		out = append(out, d.Code)
	}
	return out
}

func messages(err error) string {
	var out []string
	for _, d := range diagnostics.Of(err) {
		out = append(out, d.Message)
	}
	return strings.Join(out, "\n")
}

func absent(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s remains: %v", path, err)
		}
	}
}

// Proves: CONTROLLER-29, CONTROLLER-30, CONTROLLER-45, CONTROLLER-S17
func TestUninstallRemovesEveryRootAndReadsBack(t *testing.T) {
	f := installed(t)
	h := f.h
	mkdirs(t, 0711, h.roots.staging)
	mkdirs(t, 0700, filepath.Join(h.roots.staging, "runs/bootwright-scratch-1"), filepath.Join(h.roots.hosted, "lab/services/dns/service"))
	write(t, filepath.Join(h.roots.hosted, "lab/services/dns/service/zone.db"), "zone")
	mkdirs(t, 0711, h.roots.images)
	operator := filepath.Join(f.dir, "etc/bootwright/tools.json")
	write(t, operator, "{}")
	neighbour := filepath.Join(f.dir, "lib/operator-data")
	write(t, neighbour, "keep")
	p, err := h.Setup(t.Context(), true, true, approveAll)
	want := []string{h.roots.staging, h.roots.hosted, h.roots.images, h.store.Root, h.logs}
	if err != nil || !slices.Equal(p.Directories, want) || len(p.Units) != 2 {
		t.Fatal(p, err)
	}
	if _, err = h.Setup(t.Context(), true, false, approveAll); err != nil {
		t.Fatal(err)
	}
	absent(t, append(want, filepath.Join(h.units, serviceTemplate), filepath.Join(h.units, timerTemplate))...)
	for _, path := range []string{operator, neighbour, h.exe, filepath.Dir(h.roots.images)} {
		if _, err = os.Stat(path); err != nil {
			t.Errorf("removed %s", path)
		}
	}
	if p, err = h.Setup(t.Context(), true, false, approveAll); err != nil || !p.Empty() {
		t.Fatal("repeat uninstall", p, err)
	}
}

// Proves: CONTROLLER-29, CONTROLLER-43, CONTROLLER-S17
func TestUninstallRefusesWhatAContextLeftBehind(t *testing.T) {
	f := installed(t)
	h := f.h
	disk := filepath.Join(h.roots.images, "lab")
	mkdirs(t, 0711, disk)
	for _, dry := range []bool{true, false} {
		_, err := h.Setup(t.Context(), true, dry, func(Changes) error { t.Fatal("approved a removal with a guest disk"); return nil })
		if !slices.Equal(codes(err), []string{blockedCode}) || !strings.Contains(messages(err), disk) {
			t.Fatal(err, messages(err))
		}
	}
	if err := os.Remove(disk); err != nil {
		t.Fatal(err)
	}
	f.tools["virsh"] = func(args []string) (answer, error) {
		switch args[3] {
		case "list":
			return answer{stdout: []byte("bootwright-lab-node-1\nother-vm\nplain-vm\n")}, nil
		case "pool-list":
			return answer{stdout: []byte("default\nguests\n")}, nil
		case "dumpxml":
			if args[len(args)-1] == "other-vm" {
				return answer{stdout: []byte(`<domain><name>other-vm</name><metadata><bw:owner xmlns:bw="` + ownerNamespace + `"/></metadata></domain>`)}, nil
			}
			return answer{stdout: []byte(`<domain><name>plain-vm</name></domain>`)}, nil
		case "pool-dumpxml":
			if args[len(args)-1] == "guests" {
				return answer{stdout: []byte("<pool><target><path>" + h.roots.images + "/lab</path></target></pool>")}, nil
			}
			return answer{stdout: []byte("<pool><target><path>/var/lib/libvirt/images</path></target></pool>")}, nil
		}
		return answer{}, nil
	}
	f.tools["podman"] = func([]string) (answer, error) {
		return answer{stdout: []byte("bootwright-lab-dns-service\noperator-app\n")}, nil
	}
	write(t, filepath.Join(h.units, "bootwright-lab-dns-service.service"), "[Unit]\n")
	quadlet := filepath.Join(h.roots.quadlets, "bootwright-lab-dns-service.container")
	write(t, quadlet, "[Container]\n")
	write(t, filepath.Join(h.roots.quadlets, "operator.container"), "[Container]\n")
	firewall := filepath.Join(h.roots.firewall, "bootwright-lab-dns-service.xml")
	write(t, firewall, "<service/>")
	connection := filepath.Join(h.roots.connections, "bootwright-lab-trunk.nmconnection")
	write(t, connection, "[connection]\n")
	write(t, h.roots.route, "table inet x {}\n")
	_, err := h.Setup(t.Context(), true, false, approveAll)
	got := messages(err)
	for _, want := range []string{"libvirt domain bootwright-lab-node-1", "libvirt domain other-vm", "libvirt pool guests", "podman container bootwright-lab-dns-service",
		"systemd unit bootwright-lab-dns-service.service", quadlet, firewall, connection, h.roots.route} {
		if !strings.Contains(got, want) {
			t.Errorf("missed %s in %s", want, got)
		}
	}
	for _, foreign := range []string{"plain-vm", "default", "operator-app", "operator.container", serviceTemplate} {
		if strings.Contains(got, foreign) {
			t.Errorf("named %s that Bootwright does not own", foreign)
		}
	}
	if len(diagnostics.Of(err)) != 9 || slices.ContainsFunc(codes(err), func(c string) bool { return c != blockedCode }) {
		t.Fatal(codes(err))
	}
	if _, err = os.Stat(h.store.Root); err != nil {
		t.Fatal("a refused uninstall changed the store")
	}
}

// Proves: CONTROLLER-43, CONTROLLER-46
func TestDiscardAdmitsOnlyTheDiscardedSyncTimers(t *testing.T) {
	f := installed(t)
	h := f.h
	if _, err := h.store.Init(t.Context(), "lab", nil); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(h.store.Root, "contexts/lab/records"), `{"records":{}}`)
	write(t, filepath.Join(h.syncRoot(), "lab:blueprint"), "BW_CONTEXT=lab\nBW_REPO=blueprint\n")
	units := "bootwright-sync@lab:blueprint.timer loaded active waiting\nbootwright-sync@lab:blueprint.service loaded inactive dead\n"
	other := "bootwright-sync@kept:blueprint.timer loaded active waiting\n"
	f.tools["systemctl"] = func(args []string) (answer, error) {
		if args[0] == "list-units" {
			return answer{stdout: []byte(units + other)}, nil
		}
		return answer{code: 1}, nil
	}
	_, err := h.DiscardUnreadable(t.Context(), true, approveAll)
	if got := messages(err); !slices.Equal(codes(err), []string{blockedCode}) || !strings.Contains(got, "bootwright-sync@kept:blueprint.timer") || strings.Contains(got, "@lab:") {
		t.Fatal(err, got)
	}
	other = ""
	p, err := h.DiscardUnreadable(t.Context(), true, approveAll)
	if err != nil || p.Discard == nil || !slices.Equal(p.Discard.SyncTimers, []string{"lab:blueprint"}) {
		t.Fatal(p.Discard, err)
	}
	if _, err = h.DiscardUnreadable(t.Context(), false, approveAll); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "systemctl disable --now bootwright-sync@lab:blueprint.timer") {
		t.Fatal(f.calls)
	}
	absent(t, h.store.Root)
}

// Proves: CONTROLLER-43
func TestTheOwnedObjectProofFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *fakeHost)
	}{
		{"virsh missing beside a libvirt socket", func(t *testing.T, f *fakeHost) {
			// A socket path must fit sun_path (108 bytes) whatever TMPDIR is.
			run, err := os.MkdirTemp("/tmp", "bw-run-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(run) })
			f.h.roots.libvirtRun = run
			listener, err := net.Listen("unix", filepath.Join(run, "libvirt-sock"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { listener.Close() })
		}},
		{"systemctl missing", func(_ *testing.T, f *fakeHost) {
			f.tools["systemctl"] = func([]string) (answer, error) { return answer{}, fs.ErrNotExist }
		}},
		{"virsh fails", func(_ *testing.T, f *fakeHost) {
			f.tools["virsh"] = func([]string) (answer, error) { return answer{code: 1, stderr: []byte("failed to connect")}, nil }
		}},
		{"podman answers garbage", func(_ *testing.T, f *fakeHost) {
			f.tools["podman"] = func([]string) (answer, error) { return answer{stdout: []byte("bad\x00name\n")}, nil }
		}},
		{"unit listing fails", func(_ *testing.T, f *fakeHost) {
			f.tools["systemctl"] = func([]string) (answer, error) { return answer{code: 1, stderr: []byte("bus")}, nil }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := installed(t)
			tc.setup(t, f)
			_, err := f.h.Setup(t.Context(), true, true, approveAll)
			if !slices.Equal(codes(err), []string{blockedCode}) || !strings.Contains(messages(err), "Cannot prove") {
				t.Fatal(err, messages(err))
			}
		})
	}
}

// Proves: CONTROLLER-29
func TestUninstallRefusesAnUnsafeRoot(t *testing.T) {
	f := installed(t)
	mkdirs(t, 0777, f.h.roots.hosted)
	if err := os.Symlink(f.dir, f.h.roots.staging); err != nil {
		t.Fatal(err)
	}
	_, err := f.h.Setup(t.Context(), true, false, approveAll)
	if got := messages(err); len(codes(err)) != 2 || !strings.Contains(got, f.h.roots.hosted) || !strings.Contains(got, f.h.roots.staging) {
		t.Fatal(err, got)
	}
	if _, err = os.Stat(f.dir); err != nil {
		t.Fatal("followed the link")
	}
}

// Proves: CONTROLLER-30, CONTROLLER-44, CONTROLLER-45, CONTROLLER-S18
func TestUninstallRemovesOnlyThePackagesItAdded(t *testing.T) {
	f := installed(t)
	h := f.h
	if f.rpms["git.x86_64"] == "" || f.rpms["perl-Git.noarch"] == "" {
		t.Fatal("install added", f.rpms)
	}
	l, _, err := h.readLedger()
	if err != nil || l.Pending != nil || len(l.Added) != 2 {
		t.Fatal(l, err)
	}
	f.add("git-svn.noarch")
	f.requires["git-svn.noarch"] = []string{"perl(Git)"}
	f.provides["perl(Git)"] = "perl-Git.noarch"
	p, err := h.Setup(t.Context(), true, true, approveAll)
	if err != nil || !slices.Equal(p.Packages, []string{"git-1.0-1.x86_64"}) {
		t.Fatal(p, err)
	}
	f.stuck = true
	_, err = h.Setup(t.Context(), true, false, approveAll)
	if !slices.Equal(codes(err), []string{incompleteCode}) || !strings.Contains(messages(err), "git.x86_64") {
		t.Fatal(err, messages(err))
	}
	if _, err = os.Stat(h.store.Root); err != nil {
		t.Fatal("an incomplete removal took the package record")
	}
	logs, _ := filepath.Glob(filepath.Join(h.logs, "packages-*.output"))
	if len(logs) < 2 {
		t.Fatal("removal output not kept", logs)
	}
	f.stuck = false
	if _, err = h.Setup(t.Context(), true, false, approveAll); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "dnf -y remove --setopt=clean_requirements_on_remove=False -- git-1.0-1.x86_64") {
		t.Fatal(f.calls)
	}
	for _, key := range []string{"perl-Git.noarch", "git-svn.noarch", "openssh-clients.x86_64", "python3.x86_64"} {
		if f.rpms[key] == "" {
			t.Errorf("removed %s", key)
		}
	}
	if f.rpms["git.x86_64"] != "" {
		t.Fatal("kept git")
	}
}

// Proves: CONTROLLER-44
func TestUninstallKeepsAPackageInstalledAgain(t *testing.T) {
	f := installed(t)
	delete(f.rpms, "git.x86_64")
	f.add("git.x86_64")
	p, err := f.h.Setup(t.Context(), true, true, approveAll)
	if err != nil || !slices.Equal(p.Packages, []string{"perl-Git-1.0-1.noarch"}) {
		t.Fatal(p, err)
	}
}

// Proves: CONTROLLER-44
func TestAnUnfinishedPackageRecordBlocksUntilInstallCompletesIt(t *testing.T) {
	f := installed(t)
	h := f.h
	l, _, err := h.readLedger()
	if err != nil {
		t.Fatal(err)
	}
	l.Pending = &pendingPackages{Names: []string{"git"}, Before: []string{"gnupg2.x86_64", "openssh-clients.x86_64", "python3.x86_64"}}
	if err = h.writeLedger(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	_, err = h.Setup(t.Context(), true, true, approveAll)
	if !slices.Equal(codes(err), []string{blockedCode}) || !strings.Contains(diagnostics.Of(err)[0].Remediation, "controller install") {
		t.Fatal(err)
	}
	p, err := h.Setup(t.Context(), false, false, approveAll)
	if err != nil || !slices.Equal(p.Packages, []string{"git"}) {
		t.Fatal(p, err)
	}
	if l, _, err = h.readLedger(); err != nil || l.Pending != nil || len(l.Added) != 2 {
		t.Fatal(l, err)
	}
	if _, err = h.Setup(t.Context(), true, false, approveAll); err != nil {
		t.Fatal(err)
	}
}
