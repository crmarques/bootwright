package controller

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func fixture(t *testing.T) (*Host, *[]string) {
	t.Helper()
	f := fakeController(t)
	return f.h, &f.calls
}

func TestControllerLifecycle(t *testing.T) {
	h, calls := fixture(t)
	ctx := t.Context()
	if status, err := h.Status(); err != nil || status.Installed {
		t.Fatalf("before install: %+v %v", status, err)
	}
	approvals := 0
	approve := func(p Changes) error { approvals++; return nil }
	if _, err := h.Enter(ctx, &runner.Ansible{}); !errors.Is(err, NotInstalled) {
		t.Fatal(err)
	}
	p, err := h.Setup(ctx, false, true, approve)
	if err != nil || len(*calls) != 0 || !p.Runtime || len(p.Addons) == 0 || !slices.Equal(p.Packages, []string{"git"}) || len(p.Units) != 2 || approvals != 0 {
		t.Fatal(p, err)
	}
	if _, err = os.Stat(h.store.Root); !os.IsNotExist(err) {
		t.Fatal("preview initialized store")
	}
	if _, err = h.Setup(ctx, false, false, approve); err != nil {
		t.Fatal(err)
	}
	if status, err := h.Status(); err != nil || !status.Installed || !status.MatchesBuild || status.Runtime == "" {
		t.Fatalf("after install: %+v %v", status, err)
	}
	if approvals != 1 || !slices.Equal(*calls, []string{"dnf -y install git", "systemctl daemon-reload"}) {
		t.Fatal(approvals, *calls)
	}
	p, err = h.Setup(ctx, false, false, approve)
	if err != nil || !p.Empty() || approvals != 1 || len(*calls) != 2 {
		t.Fatal("repeat", p, err)
	}
	local := &runner.Ansible{}
	unlock, err := h.Enter(ctx, local)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Setup(ctx, false, false, approve); err != busy {
		t.Fatal("concurrent setup", err)
	}
	if err = local.Close(); err != nil {
		t.Fatal(err)
	}
	unlock()
	if err = h.SyncTimers(ctx, "lab", map[string]time.Duration{"platform": time.Minute, "blueprint": 2 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(h.units, "bootwright-sync@lab:platform.timer.d/interval.conf"))
	if err != nil || !strings.Contains(string(data), "OnUnitInactiveSec=60000000us") {
		t.Fatal(string(data), err)
	}
	if check, err := exec.LookPath("systemd-analyze"); err == nil {
		cmd := exec.CommandContext(ctx, check, "verify", "--man=no", filepath.Join(h.units, serviceTemplate), filepath.Join(h.units, timerTemplate))
		cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "SYSTEMD_UNIT_PATH=" + h.units + ":", "HOME=" + t.TempDir()}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("invalid units: %v %.500s", err, out)
		}
	}
	if err = h.SyncTimers(ctx, "lab", nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*calls, "systemctl disable --now bootwright-sync@lab:blueprint.timer") {
		t.Fatal(*calls)
	}
	if err = os.WriteFile(h.exe, []byte("update"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Enter(ctx, local); !errors.Is(err, NotInstalled) {
		t.Fatal("accepted new build", err)
	}
	if _, err = h.Setup(ctx, false, false, approve); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Setup(ctx, true, false, approve); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(h.exe); err != nil {
		t.Fatal("removed executable")
	}
	if _, err = os.Stat(h.store.Root); !os.IsNotExist(err) {
		t.Fatal("store remains")
	}
	p, err = h.Setup(ctx, true, false, approve)
	if err != nil || !p.Empty() {
		t.Fatal("repeat uninstall", err)
	}
}

// Proves: CONTROLLER-27, CONTROLLER-46.
// Proves: STATE-84, STATE-S27.
func TestUninstallAfterAbandonBesideUnreadableClaims(t *testing.T) {
	ctx := t.Context()
	h, _ := fixture(t)
	approve := func(Changes) error { return nil }
	if _, err := h.Setup(ctx, false, false, approve); err != nil {
		t.Fatal(err)
	}
	lab, err := h.store.Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(h.store.Root, "claims.json")
	damaged := []byte("{not json")
	if err = os.WriteFile(ledger, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	release, err := lab.HoldAll()
	if err != nil {
		t.Fatal(err)
	}
	review, err := h.store.InspectAbandon(ctx, lab)
	if err != nil || !slices.Contains(review.CannotRead, "hardware claims") {
		release()
		t.Fatal("unreadable ledger not named", review.CannotRead, err)
	}
	err = h.store.Abandon(ctx, lab, review)
	release()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(ledger); err != nil || !slices.Equal(got, damaged) {
		t.Fatal("ledger changed", err)
	}
	p, err := h.DiscardUnreadable(ctx, true, approve)
	if err != nil || p.Discard == nil || !p.Discard.UnreadableClaims || len(p.Discard.Contexts) != 0 {
		t.Fatal("ledger not listed for discarding", p.Discard, err)
	}
}

func TestUninstallDiscardsUnreadableStore(t *testing.T) {
	ctx := t.Context()
	h, _ := fixture(t)
	approve := func(Changes) error { return nil }
	if _, err := h.Setup(ctx, false, false, approve); err != nil {
		t.Fatal(err)
	}
	lab, err := h.store.Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	contexts := filepath.Join(h.store.Root, "contexts")
	if err = os.WriteFile(filepath.Join(contexts, "lab", "records"), []byte(`{"records":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(contexts, ".delete-leftover"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = h.store.TakeClaim(workspace.MachineClaim{Context: lab.ID, Machine: "srv-01", Endpoint: "https://192.0.2.10", UUID: "uuid-1"}); err != nil {
		t.Fatal(err)
	}
	_, err = h.Setup(ctx, true, false, approve)
	if issues := diagnostics.Of(err); len(issues) == 0 || !slices.ContainsFunc(issues, func(d diagnostics.Diagnostic) bool {
		return strings.Contains(d.Message, "lab") && d.Remediation == "bootwright controller uninstall --discard-unreadable --dry-run"
	}) {
		t.Fatal("unreadable context without its exit", err)
	}
	release, err := lab.Hold()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.DiscardUnreadable(ctx, false, approve); err == nil || !strings.HasPrefix(err.Error(), "safety.object-busy") {
		t.Fatal("discarded under a live lock", err)
	}
	release()
	kept, err := h.store.Init(ctx, "kept", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.DiscardUnreadable(ctx, false, approve)
	if issues := diagnostics.Of(err); len(issues) != 1 || !strings.Contains(issues[0].Message, kept.Name) {
		t.Fatal("discarded a readable context", err)
	}
	if err = os.RemoveAll(filepath.Join(contexts, kept.Name)); err != nil {
		t.Fatal(err)
	}
	p, err := h.DiscardUnreadable(ctx, true, approve)
	want := workspace.Discard{Contexts: []string{"lab"}, Unnamed: 1, Claims: []string{"srv-01"}}
	if err != nil || p.Discard == nil || !reflect.DeepEqual(*p.Discard, want) {
		t.Fatal("review", p.Discard, err)
	}
	changed := false
	if _, err = h.DiscardUnreadable(ctx, false, func(review Changes) error {
		changed = reflect.DeepEqual(*review.Discard, want)
		return nil
	}); err != nil || !changed {
		t.Fatal(err)
	}
	if _, err = os.Stat(h.store.Root); !os.IsNotExist(err) {
		t.Fatal("store remains", err)
	}
}

func TestControllerRefusals(t *testing.T) {
	ctx := t.Context()
	h, _ := fixture(t)
	approve := func(Changes) error { return nil }
	if _, err := h.Setup(ctx, false, false, approve); err != nil {
		t.Fatal(err)
	}
	build, _ := h.build()
	path, err := h.runtimePath(build)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, "unexpected"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Enter(ctx, &runner.Ansible{}); err != NotInstalled {
		t.Fatal("modified runtime accepted")
	}
	if _, err = h.store.Init(ctx, "lab", nil); err != nil {
		t.Fatal(err)
	}
	_, err = h.Setup(ctx, true, false, approve)
	if issues := diagnostics.Of(err); len(issues) != 1 || issues[0].Code != "destroy.in-use" || !strings.Contains(issues[0].Message, "lab") {
		t.Fatal("discarded context", err)
	}
	if err = os.WriteFile(filepath.Join(h.units, timerTemplate), []byte("operator unit"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Setup(ctx, false, false, approve); err != foreign {
		t.Fatal("replaced foreign unit", err)
	}
}

// The production installer uses the same offline wheels as the private
// runner. Run an evidence-only task, then verify the runtime again.
func TestPreparedRuntime(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join("runtimelock/wheels", lock.Installer().Filename)); os.IsNotExist(err) {
		nativegate.Missing(t, "the runtime wheels (run make wheels)")
	}
	h, _ := fixture(t)
	ctx := t.Context()
	h.prepare = func(ctx context.Context, path, python string) error {
		if err := runner.Prepare(ctx, path, python); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(path, "collections/ansible_collections/bootwright/core/playbooks/test.yml"), []byte(`---
- name: Validate the prepared channel
  hosts: bootwright_target
  gather_facts: false
  tasks:
    - name: Open the channel
      bootwright.core.infra_service_protocol:
        kind: managed-service
        phase: loaded

    - name: Report synthetic absence
      bootwright.core.infra_service_protocol:
        kind: managed-service
        phase: completed
        observed: true
        removed: true
        outcome: unchanged
        digest: '{{ digest }}'
        observation: {}
`), 0600)
	}
	if _, err = h.Setup(ctx, false, false, func(Changes) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		local := &runner.Ansible{}
		release, err := h.Enter(ctx, local)
		if err != nil {
			t.Fatal(err)
		}
		result, err := local.Local(ctx, runner.Book{Path: "test.yml", Timeout: time.Minute}, map[string]string{"digest": strings.Repeat("a", 64)})
		release()
		if err != nil || len(result) == 0 {
			t.Fatal("runtime unusable", err)
		}
		if err = local.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// Proves: CONTROLLER-32, CONTROLLER-33
func TestMissingControllerReceipt(t *testing.T) {
	h, _ := fixture(t)
	if _, err := h.directory(h.store.Root, true); err != nil {
		t.Fatal(err)
	}
	if status, err := h.Status(); err != nil || status.Installed {
		t.Fatal(status, err)
	}
	r, err := h.Check(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Failed(), "installation receipt (missing or unreadable)") {
		t.Fatal(r)
	}
}

// Proves: CONTROLLER-33, CONTROLLER-S11
// The check reads a half-prepared controller,
// names each failed item and changes nothing.
func TestCheckNamesFailedItems(t *testing.T) {
	ctx := t.Context()
	h, _ := fixture(t)
	failed := func() []string {
		t.Helper()
		check, err := h.Check(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(check.Items) < 10 {
			t.Fatal(check)
		}
		return check.Failed()
	}
	if got := failed(); len(got) < 4 {
		t.Fatal("empty controller passed", got)
	}
	if _, err := os.Stat(h.store.Root); !os.IsNotExist(err) {
		t.Fatal("check created the store")
	}
	if _, err := h.Setup(ctx, false, false, func(Changes) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := failed(); len(got) != 0 {
		t.Fatal("prepared controller failed", got)
	}
	build, _ := h.build()
	path, err := h.runtimePath(build)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, "unexpected"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := failed(); len(got) != 1 || !strings.HasPrefix(got[0], "runtime tree") {
		t.Fatal("missed the changed runtime tree", got)
	}
	if _, err = h.Enter(ctx, &runner.Ansible{}); err != NotInstalled {
		t.Fatal("changed runtime admitted an operation", err)
	}
	if status, err := h.Status(); err != nil || !status.Installed || status.Build != build {
		t.Fatal("status lost the recorded build", status, err)
	}
	if _, err = os.Stat(filepath.Join(path, "unexpected")); err != nil {
		t.Fatal("check changed the runtime tree")
	}
}

// Proves: CONTROLLER-33, CONTROLLER-37
func TestCheckRejectsDifferentBuild(t *testing.T) {
	h, _ := fixture(t)
	if _, err := h.Setup(t.Context(), false, false, func(Changes) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.exe, []byte("other build"), 0700); err != nil {
		t.Fatal(err)
	}
	report, err := h.Check(t.Context(), nil)
	if err != nil || report.MatchesBuild || len(report.Failed()) == 0 {
		t.Fatal("mismatched installation passed readiness", report, err)
	}
}

// Proves: CONTROLLER-33, CONTROLLER-37
func TestCheckReportsAllPrerequisites(t *testing.T) {
	h, calls := fixture(t)
	if _, err := h.Setup(t.Context(), false, false, func(Changes) error { return nil }); err != nil {
		t.Fatal(err)
	}
	before := len(*calls)
	h.platform = func() (string, error) { return "/usr/bin/python3.12", nil }
	h.python = func(context.Context, string) error { return errors.New("unsupported") }
	h.run = func(_ context.Context, cmd string, args ...string) error {
		if cmd != "rpm" || !slices.Equal(args[:2], []string{"-q", "--quiet"}) {
			t.Fatal(cmd, args)
		}
		return errors.New("missing")
	}
	r, err := h.Check(t.Context(), nil)
	if err != nil || len(r.Failed()) != 6 || before != len(*calls) {
		t.Fatal(err, r)
	}
	for _, item := range r.Items {
		if !item.OK && (item.Remedy == "" || item.Problem == "") {
			t.Fatal(item)
		}
	}
}

// Proves: CONTROLLER-2, CONTROLLER-3, CONTROLLER-38
func TestPreparePackages(t *testing.T) {
	h, calls := fixture(t)
	if _, err := h.directory(h.store.Root, true); err != nil {
		t.Fatal(err)
	}
	if h.PreparePackages(t.Context(), []string{"skopeo", "other"}) == nil || len(*calls) != 0 {
		t.Fatal("unapproved package")
	}
	if h.PreparePackages(t.Context(), []string{"podman"}) == nil || len(*calls) != 0 {
		t.Fatal("unexpected service package during preparation")
	}
	if err := h.PreparePackages(t.Context(), []string{"skopeo"}); err != nil || !slices.Equal(*calls, []string{"dnf -y install skopeo"}) {
		t.Fatal(err, *calls)
	}
	h.run = func(_ context.Context, name string, _ ...string) error {
		if name == "rpm" {
			return errors.New("package missing")
		}
		return nil
	}
	if h.PreparePackages(t.Context(), []string{"skopeo"}) == nil {
		t.Fatal("package was not verified")
	}
}

// Proves: CONTROLLER-27, CONTROLLER-28, CONTROLLER-29, CONTROLLER-30.
func TestUninstallWithoutContexts(t *testing.T) {
	h, _ := fixture(t)
	ctx := t.Context()
	approve := func(Changes) error { return nil }
	if _, err := h.Setup(ctx, false, false, approve); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"client-1", "tool-2"} {
		_, err := h.store.AddArtifact(ctx, name, "local file", "", func(w io.Writer) error {
			_, err := io.WriteString(w, "tool")
			return err
		}, func(workspace.Artifact) (bool, error) { return true, nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	if entries, err := h.store.List(ctx); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	for _, dry := range []bool{true, false} {
		_, err := h.Setup(ctx, true, dry, func(Changes) error {
			t.Fatal("approved removal with catalog entries")
			return nil
		})
		issues := diagnostics.Of(err)
		if len(issues) != 2 {
			t.Fatal(err, issues)
		}
		for i, name := range []string{"client-1", "tool-2"} {
			if issues[i].Code != "destroy.in-use" || !strings.Contains(issues[i].Message, name) || issues[i].Remediation != "bootwright catalog artifact delete --name "+name+" --dry-run" {
				t.Fatal(issues)
			}
		}
	}
	for _, name := range []string{"client-1", "tool-2"} {
		if err := h.store.DeleteCatalog(ctx, name, "", func(workspace.CatalogRemoval) error { return nil }, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.Setup(ctx, true, false, approve); err != nil {
		t.Fatal(err)
	}
}

// Proves: CONTROLLER-13, CONTROLLER-14, CONTROLLER-33.
func TestPrivateControllerFiles(t *testing.T) {
	h, _ := fixture(t)
	for _, dir := range []string{h.logs, h.store.Root} {
		if _, err := h.directory(dir, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		item, path string
		use        func() error
	}{
		{"operation log", filepath.Join(h.logs, "operations.jsonl"), func() error { return h.Log(t.Context(), "check", "test") }},
		{"hardware claims", filepath.Join(h.store.Root, "claims.json"), func() error {
			return h.store.ReserveHardware([]workspace.MachineClaim{{Context: "test", Machine: "Machine/a", Endpoint: "a", UUID: "a"}})
		}},
	} {
		t.Run(tc.item, func(t *testing.T) {
			for _, kind := range []string{"permissions", "symlink", "hardlink", "fifo"} {
				t.Run(kind, func(t *testing.T) {
					target := filepath.Join(t.TempDir(), "original")
					if err := os.WriteFile(target, []byte("[]"), 0600); err != nil {
						t.Fatal(err)
					}
					var err error
					switch kind {
					case "permissions":
						err = os.WriteFile(tc.path, []byte("[]"), 0600)
						if err == nil {
							err = os.Chmod(tc.path, 0644)
						}
					case "symlink":
						err = os.Symlink(target, tc.path)
					case "hardlink":
						err = os.Link(target, tc.path)
					case "fifo":
						err = syscall.Mkfifo(tc.path, 0600)
					}
					if err != nil {
						t.Fatal(err)
					}
					defer os.Remove(tc.path)
					check, err := h.Check(t.Context(), nil)
					if err != nil || !slices.ContainsFunc(check.Items, func(i CheckItem) bool { return i.Item == tc.item && !i.OK && i.Remedy != "" }) {
						t.Errorf("unsafe file missed: %v", err)
					}
					if tc.use() == nil {
						t.Error("accepted unsafe file")
					}
					if kind == "fifo" {
						return
					}
					if data, err := os.ReadFile(tc.path); err != nil || string(data) != "[]" {
						t.Errorf("unsafe file modified: %v", err)
					}
				})
			}
		})
	}
}
