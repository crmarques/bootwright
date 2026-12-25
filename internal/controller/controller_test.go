package controller

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/cut"
)

func ok(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, code, text string) *fail.Error {
	t.Helper()
	if fail.Code(err) != code || !strings.Contains(err.Error(), text) {
		t.Fatalf("got %v, want %s with %q", err, code, text)
	}
	return fail.All(err)[0]
}

func write(t testing.TB, path, text string, mode os.FileMode) {
	t.Helper()
	ok(t, os.MkdirAll(filepath.Dir(path), 0o755))
	ok(t, os.WriteFile(path, []byte(text), 0o600))
	ok(t, os.Chmod(path, mode))
}

// definitions has a product with a program of a package and one of the vendor.
func definitions() *definition.Set {
	vendor := definition.Tool{Name: "demo-install", URL: "https://127.0.0.1/pub/{version}/demo-install-linux.tar.gz", VersionFrom: "spec.version"}
	vendor.Signature = &struct {
		List      string `json:"list"`
		Signature string `json:"signature"`
	}{List: "sums.txt.gpg"}
	return &definition.Set{Extensions: map[string]*definition.Extension{"demo": {
		Name: "demo",
		Implementations: map[string]*definition.Implementation{"KubernetesCluster": {
			Extension: "demo", Tools: []definition.Tool{{Name: "iso", Package: "iso-tools"}, vendor},
		}},
	}}}
}

// fakeHost has fake programs. `rpm` knows the packages that are files in `packages/`, and `dnf` adds one, unless it is in
// `absent/`. Each start of dnf is a line in `dnf.log`.
func fakeHost(t testing.TB) Host {
	t.Helper()
	h := Host{Root: t.TempDir(), Owner: os.Getuid()}
	write(t, h.Root+"/etc/os-release", "ID=\"demolinux\"\nID_LIKE=\"other fedora\"\nPRETTY_NAME=\"Demo Linux 9\"\n", 0o644)
	write(t, h.Root+"/sys/fs/selinux/enforce", "1", 0o644)
	for _, folder := range []string{"/run/systemd/system", "/var/lib", "/packages", "/absent"} {
		ok(t, os.MkdirAll(h.Root+folder, 0o755))
	}
	root := "root='" + h.Root + "'\n"
	write(t, h.Root+"/usr/bin/python3", "#!/bin/sh\necho Python 3.9.18\n", 0o755)
	write(t, h.Root+"/usr/bin/rpm", "#!/bin/sh\n"+root+`[ -e "$root/packages/$3" ]`+"\n", 0o755)
	write(t, h.Root+"/usr/bin/dnf", "#!/bin/sh\n"+root+`
echo "$https_proxy|$*" >> "$root/dnf.log"
shift 2
for p; do [ ! -e "$root/absent/$p" ] || { echo "No match for argument: $p"; exit 1; }; done
for p; do : > "$root/packages/$p"; done
`, 0o755)
	for _, name := range []string{"gpg", "gpgv"} {
		ok(t, os.Symlink("/usr/bin/"+name, h.Root+"/usr/bin/"+name))
	}
	return h
}

// Proves: CONTROLLER-1, CONTROLLER-76
func TestAHostThatDoesNotFitIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		spoil      func(Host)
		code, text string
	}{
		"another system": {func(h Host) { write(t, h.Root+"/etc/os-release", "ID=other\nPRETTY_NAME=Other\n", 0o644) }, "controller.unsupported", "Other"},
		"no dnf":         {func(h Host) { ok(t, os.Remove(h.Root+"/usr/bin/dnf")) }, "controller.unsupported", "dnf"},
		"no systemd":     {func(h Host) { ok(t, os.Remove(h.Root+"/run/systemd/system")) }, "controller.unsupported", "systemd"},
		"old Python": {func(h Host) { write(t, h.Root+"/usr/bin/python3", "#!/bin/sh\necho Python 3.6.8\n", 0o755) },
			"controller.unsupported", "3.6 is older"},
		"no Python":  {func(h Host) { ok(t, os.Remove(h.Root+"/usr/bin/python3")) }, "controller.unsupported", "Python"},
		"permissive": {func(h Host) { write(t, h.Root+"/sys/fs/selinux/enforce", "0", 0o644) }, "controller.selinux", "SELinux"},
		"no SELinux": {func(h Host) { ok(t, os.Remove(h.Root+"/sys/fs/selinux/enforce")) }, "controller.selinux", "SELinux"},
	} {
		h := fakeHost(t)
		c.spoil(h)
		_, err := h.Prepare(t.Context(), definitions())
		if fail.Code(err) != c.code || !strings.Contains(err.Error(), c.text) || fail.All(err)[0].Next == "" {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(h.Root + "/dnf.log"); err == nil {
			t.Errorf("%s: dnf was started", name)
		}
	}
}

// Proves: CONTROLLER-77, CONTROLLER-7, CONTROLLER-13, CONTROLLER-33, CLI-38
func TestInstall(t *testing.T) {
	h, set := fakeHost(t), definitions()
	write(t, h.Root+"/packages/git", "", 0o644)
	wantCode(t, h.Ready(), "controller.not-ready", "is missing")
	state := func() string {
		var s []string
		for _, p := range h.Check(t.Context(), set) {
			if !p.Ready {
				if p.Remedy == "" {
					t.Errorf("%s has no remedy", p.Name)
				}
				s = append(s, p.Name)
			}
		}
		return strings.Join(s, ", ")
	}
	if got := state(); got != "Packages, Folders, Key of demo" && got != "Packages, Folders, Disk space, Key of demo" {
		t.Fatal(got)
	}
	work, err := h.Prepare(t.Context(), set)
	ok(t, err)
	if len(work.Packages) != 3 || work.Packages["git"] != nil || !slices.Equal(work.Packages["iso-tools"], []string{"demo"}) || len(work.Folders) != 2 {
		t.Fatal(work)
	}
	ok(t, h.Install(t.Context(), work, call.Proxy{HTTPS: "http://proxy.example.test:3128"}))
	ok(t, h.Ready())
	log, _ := os.ReadFile(h.Root + "/dnf.log")
	if string(log) != "http://proxy.example.test:3128|install --assumeyes gnupg2 iso-tools openssh-clients\n" {
		t.Fatalf("%s", log)
	}
	if work, err = h.Prepare(t.Context(), set); err != nil || !work.Empty() {
		t.Fatal(work, err)
	}
	ok(t, os.Chmod(h.Base(), 0o777))
	wantCode(t, h.Ready(), "controller.not-ready", "0700")
	if work, err = h.Prepare(t.Context(), set); err != nil || !slices.Equal(work.Folders, []string{h.Base()}) {
		t.Fatal(work, err)
	}
	ok(t, h.Install(t.Context(), work, call.Proxy{}))
	ok(t, h.Ready())
}

// Proves: CONTROLLER-13, OUTPUT-46
func TestWhatAnotherAccountPutIntoTheFolderIsRefused(t *testing.T) {
	if !isRoot(t) {
		return
	}
	h := fakeHost(t)
	work, err := h.Prepare(t.Context(), definitions())
	ok(t, err)
	ok(t, h.Install(t.Context(), work, call.Proxy{}))
	for _, name := range []string{"runtime", "downloads", "services", "contexts"} {
		path := h.Base() + "/" + name
		ok(t, os.MkdirAll(path, 0o755))
		ok(t, h.Ready())
		for wrong, change := range map[string]func() error{
			"belongs to another account":     func() error { return os.Chown(path, 1234, 1234) },
			"can be changed by other":        func() error { return os.Chmod(path, 0o775) },
			"can be changed by others, also": func() error { return os.Chmod(path, 0o757) },
			"is a link":                      func() error { return errors.Join(os.Rename(path, h.Root+"/kept"), os.Symlink(h.Root+"/kept", path)) },
		} {
			ok(t, change())
			wrong, _, _ = strings.Cut(wrong, "s, also")
			e := wantCode(t, h.Ready(), "controller.not-ready", path+" "+wrong)
			if remove := name == "runtime" || name == "downloads"; strings.Contains(e.Next, "remove it") != remove || strings.Contains(e.Next, "Keep") == remove {
				t.Errorf("%s %s: %s", name, wrong, e.Next) // the contexts are the records and secret values
			}
			if wrong == "is a link" {
				ok(t, errors.Join(os.Remove(path), os.Rename(h.Root+"/kept", path)))
			}
			ok(t, errors.Join(os.Chown(path, 0, 0), os.Chmod(path, 0o755)))
			ok(t, h.Ready())
		}
	}
}

// isRoot says whether the test runs as root. When not, it runs this test again as root of a namespace with more than one
// account, and that must pass.
func isRoot(t *testing.T) bool {
	if os.Geteuid() == 0 {
		return true
	}
	out, err := exec.Command("unshare", "--user", "--map-root-user", "--map-auto", "--mount", os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()+" ") {
		t.Errorf("as root of a namespace (this needs newuidmap, and this account in /etc/subuid and /etc/subgid): %v\n%s", err, out)
	}
	return false
}

// Proves: CONTROLLER-13
func TestNobodyElseCanWriteAboveTheFolder(t *testing.T) {
	for name, make := range map[string]func(h Host) (open string){
		"without a link": func(h Host) string { return h.Root + "/var" },
		"behind a link": func(h Host) string {
			ok(t, os.MkdirAll(h.Root+"/data/more/lib", 0o755))
			ok(t, errors.Join(os.Remove(h.Root+"/var/lib"), os.Symlink(h.Root+"/data/more/lib", h.Root+"/var/lib")))
			return h.Root + "/data/more"
		},
		"behind two links": func(h Host) string {
			ok(t, os.MkdirAll(h.Root+"/data/lib", 0o755))
			ok(t, os.MkdirAll(h.Root+"/links", 0o755))
			ok(t, errors.Join(os.Remove(h.Root+"/var/lib"), os.Symlink("../links/lib", h.Root+"/var/lib"), os.Symlink("../data/lib", h.Root+"/links/lib")))
			return h.Root + "/links"
		},
		"behind a link through a second link": func(h Host) string {
			ok(t, errors.Join(os.MkdirAll(h.Root+"/data/open/deep", 0o755), os.MkdirAll(h.Root+"/data/open/lib", 0o755)))
			ok(t, errors.Join(os.Remove(h.Root+"/var/lib"), os.Symlink(h.Root+"/data/open/deep", h.Root+"/var/hop"), os.Symlink("hop/../lib", h.Root+"/var/lib")))
			return h.Root + "/data/open"
		},
	} {
		h := fakeHost(t)
		open := make(h)
		work, err := h.Prepare(t.Context(), definitions())
		ok(t, err)
		ok(t, h.Install(t.Context(), work, call.Proxy{}))
		ok(t, h.Ready())
		ok(t, os.Chmod(open, 0o777))
		_, err = h.Prepare(t.Context(), definitions())
		for _, err := range []error{h.Ready(), err} {
			if fail.Code(err) != "controller.not-ready" || !strings.Contains(err.Error(), "can change "+open) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

func TestLinksWithoutAnEndAreAnError(t *testing.T) {
	h := fakeHost(t)
	ok(t, errors.Join(os.Remove(h.Root+"/var/lib"), os.Symlink("other", h.Root+"/var/lib"), os.Symlink("lib", h.Root+"/var/other")))
	if err := h.Ready(); !errors.Is(err, unix.ELOOP) {
		t.Fatal(err)
	}
}

// Proves: CONTROLLER-2
func TestAPackageThatCannotBeHadIsNamed(t *testing.T) {
	h := fakeHost(t)
	write(t, h.Root+"/absent/iso-tools", "", 0o644)
	work, err := h.Prepare(t.Context(), definitions())
	ok(t, err)
	e := wantCode(t, h.Install(t.Context(), work, call.Proxy{}), "controller.package-missing", "iso-tools, which demo needs")
	if !slices.Contains(e.Detail, "No match for argument: iso-tools") {
		t.Fatal(e.Detail)
	}
	if work, err = h.Prepare(t.Context(), definitions()); err != nil || len(work.Packages) != 1 {
		t.Fatal("the other packages are not there", work, err)
	}
}

// Proves: CONTROLLER-79, CONTROLLER-80
func TestUninstall(t *testing.T) {
	h := fakeHost(t)
	work, err := h.Prepare(t.Context(), definitions())
	ok(t, err)
	ok(t, h.Install(t.Context(), work, call.Proxy{}))
	s := store.Store{Base: h.Base(), User: os.Getuid()}
	repository := t.TempDir()
	h2 := Host{} // the real Git
	if out, err := h2.run(t.Context(), nil, "git", "init", "--quiet", repository); err != nil {
		t.Fatal(out)
	}
	c, err := s.Init(t.Context(), "lab", repository)
	ok(t, err)
	e := wantCode(t, h.Uninstall(t.Context()), "controller.in-use", "1 context")
	if !slices.Equal(e.Detail, []string{"lab"}) {
		t.Fatal(e.Detail)
	}
	ok(t, s.Delete(t.Context(), "lab", c.ID, nil, false))
	write(t, h.Root+"/elsewhere/kept", "x", 0o600)
	write(t, h.Private("lab")+"/old", "x", 0o600)

	release, err := s.Exclusive(t.Context()) // an `import` makes a context
	ok(t, err)
	short, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if err := h.Uninstall(short); !errors.Is(err, context.DeadlineExceeded) || h.Ready() != nil {
		t.Fatal("it did not wait for the other command:", err, h.Ready())
	}
	release()

	ok(t, os.Symlink(h.Root+"/elsewhere", h.Base()+"/link"))
	ok(t, h.Uninstall(t.Context()))
	for _, folder := range []string{h.Base(), h.memory()} {
		if _, err := os.Lstat(folder); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(folder, err)
		}
	}
	if _, err := os.Stat(h.Root + "/elsewhere/kept"); err != nil {
		t.Fatal("a link was followed")
	}
	if folders, err := h.Leftovers(); err != nil || folders != nil {
		t.Fatal(folders, err)
	}
}

// The folder goes away at once, so another command makes its context before, or in a new folder.
//
// Proves: CONTROLLER-79, CONTROLLER-80
func TestAnUninstallNeverTakesANewContext(t *testing.T) {
	h := fakeHost(t)
	s := store.Store{Base: h.Base(), User: os.Getuid()}
	var release func()
	t.Cleanup(func() { cut.At = func(string) {} })
	cut.At = func(step string) {
		if step == "lock opened" { // the folder goes away with this lock, and another command makes a new one
			cut.At = func(string) {}
			ok(t, os.Rename(h.Base(), h.removed()))
			var err error
			release, err = s.Exclusive(t.Context())
			ok(t, err)
		}
	}
	short, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	if _, err := s.Exclusive(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("two commands have the lock:", err)
	}
	release()

	stuck := h.Base() + "/runtime/stuck" // the end of the removal is late, or never comes
	write(t, stuck+"/file", "x", 0o600)
	ok(t, os.Chmod(stuck, 0o500))
	if err := h.Uninstall(t.Context()); os.Geteuid() != 0 && !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	repository := t.TempDir()
	if out, err := (Host{}).run(t.Context(), nil, "git", "init", "--quiet", repository); err != nil {
		t.Fatal(out)
	}
	c, err := s.Init(t.Context(), "lab", repository)
	ok(t, err)
	wantCode(t, h.Uninstall(t.Context()), "controller.in-use", "1 context")
	ok(t, s.Delete(t.Context(), "lab", c.ID, nil, false))
	if folders, err := h.Leftovers(); err != nil || os.Geteuid() != 0 && !slices.Equal(folders, []string{h.Base(), h.removed()}) {
		t.Fatal(folders, err)
	}
	_ = os.Chmod(h.removed()+"/runtime/stuck", 0o700)
	ok(t, h.Uninstall(t.Context()))
	if folders, err := h.Leftovers(); err != nil || folders != nil {
		t.Fatal(folders, err)
	}
}

// Proves: CONTROLLER-80
func TestAnUninstallChangesNothingBehindALink(t *testing.T) {
	for link, file := range map[string]string{"": "/contexts/.unfinished-work/notes", "/contexts": "/.unfinished-work/notes"} {
		h := fakeHost(t)
		elsewhere := h.Root + "/elsewhere"
		write(t, elsewhere+file, "of somebody else", 0o600)
		ok(t, os.MkdirAll(filepath.Dir(h.Base()+link), 0o700))
		ok(t, os.Symlink(elsewhere, h.Base()+link))
		before, err := exec.Command("find", elsewhere).Output()
		ok(t, err)
		ok(t, h.Uninstall(t.Context()))
		if after, err := exec.Command("find", elsewhere).Output(); err != nil || string(after) != string(before) {
			t.Errorf("the link %q: %v\n%s\n%s", link, err, before, after)
		}
		if _, err := os.Lstat(h.Base()); !errors.Is(err, fs.ErrNotExist) {
			t.Error("it stays:", err)
		}
	}
}

// Proves: CONTROLLER-80
func TestAnUninstallKeepsAMountedDisk(t *testing.T) {
	if !isRoot(t) {
		return
	}
	h := fakeHost(t)
	write(t, h.Base()+"/downloads/kept", "x", 0o600)
	ok(t, exec.Command("mount", "--bind", h.Base(), h.Base()).Run())
	e := wantCode(t, h.Uninstall(t.Context()), "controller.not-ready", "a disk is mounted at "+h.Base())
	if _, err := os.Stat(h.Base() + "/downloads/kept"); err != nil || !strings.Contains(e.Next, "Unmount it") {
		t.Error(err, e.Next)
	}
	ok(t, exec.Command("umount", h.Base()).Run())
	ok(t, h.Uninstall(t.Context()))
}

func TestAnInterruptEndsTheProgram(t *testing.T) {
	h := fakeHost(t)
	write(t, h.Root+"/usr/bin/dnf", "#!/bin/sh\nexec sleep 60\n", 0o755)
	work, err := h.Prepare(t.Context(), definitions())
	ok(t, err)
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := h.Install(ctx, work, call.Proxy{}); err != context.Canceled {
		t.Fatal(err)
	}
}
