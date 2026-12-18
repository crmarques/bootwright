package runner

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/nativegate"
)

// Proves: OUTPUT-34, SECRETS-1.
func TestRedactorCatchesValuesAcrossWrites(t *testing.T) {
	const secret = "fixture-password-0123"
	release := register(map[string][]byte{"password": []byte(secret + "\n"), "kubeconfig": []byte("users:\n- user:\n    token: sha256~fixture-token-value-abcdef\n")}, minRedactedValue)
	var out bytes.Buffer
	r := newRedactor(&out, lentSnapshot())
	release()
	for _, chunk := range []string{"before fixture-pass", "word-0123 middle ", "token sha256~fixture-tok", "en-value-abcdef after"} {
		if _, err := r.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	r.Close()
	got := out.String()
	if got != "before [redacted] middle token [redacted] after" {
		t.Fatal(got)
	}
	if lentSnapshot() != nil {
		t.Fatal("a released value stayed registered")
	}
	if redactString("short words stay") != "short words stay" {
		t.Fatal("text without lent values changed")
	}
}

func TestRedactorCoversOverlappingValues(t *testing.T) {
	var out bytes.Buffer
	r := newRedactor(&out, [][]byte{[]byte("ghijklmnopqr"), []byte("abcdefghij")})
	_, _ = r.Write([]byte("<abcdefghijklmnopqr>"))
	r.Close()
	if out.String() != "<[redacted]>" {
		t.Fatal(out.String())
	}
}

// Proves: OUTPUT-34.
func TestOutputIsBoundedWithAMarker(t *testing.T) {
	name := filepath.Join(t.TempDir(), "attempt-000001.output")
	create := func() (*os.File, error) { return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600) }
	if kept, err := NewOutput(create, 10).Finish(); kept || err != nil {
		t.Fatal("an output with no write kept a file", kept, err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("an output with no write created its file")
	}
	o := NewOutput(create, 10)
	if n, err := o.Write([]byte("0123456789abcdef")); n != 16 || err != nil {
		t.Fatal(n, err)
	}
	_, _ = o.Write([]byte("more"))
	if kept, err := o.Finish(); !kept || err != nil || !o.Truncated() {
		t.Fatal(kept, err)
	}
	_, _ = o.Write([]byte("after"))
	data, _ := os.ReadFile(name)
	if !strings.HasPrefix(string(data), "0123456789\n# output truncated") || strings.Contains(string(data), "more") {
		t.Fatal(string(data))
	}
}

// Proves: OUTPUT-38, OUTPUT-34.
func TestANoteIsKeptWholeOrReportedLost(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "attempt-000001.output")
	create := func() (*os.File, error) { return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600) }
	o := NewOutput(create, 16)
	if !o.Note("# note one\n") || o.Note("# note two\n") {
		t.Fatal("a note past the bound was reported kept")
	}
	_, _ = o.Finish()
	if o.Note("# after\n") {
		t.Fatal("a note after the finish was reported kept")
	}
	if data, _ := os.ReadFile(name); string(data) != "# note one\n" {
		t.Fatalf("%q", data)
	}
	refused := NewOutput(func() (*os.File, error) { return nil, os.ErrPermission }, 16)
	if refused.Note("# lost\n") {
		t.Fatal("a note whose file never opened was reported kept")
	}
	cut := NewOutput(func() (*os.File, error) { return os.Create(filepath.Join(dir, "cut.output")) }, 4)
	_, _ = cut.Write([]byte("0123456789"))
	if cut.Note("x") {
		t.Fatal("a note after the cut was reported kept")
	}
}

// Proves: OUTPUT-33, OUTPUT-34, SECRETS-1.
func TestFailedPlayKeepsRedactedOutput(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("../controller/runtimelock/wheels/" + lock.Installer().Filename); os.IsNotExist(err) {
		nativegate.Missing(t, "the runtime wheels (run make wheels)")
	}
	a := &Ansible{}
	defer a.Close()
	if err := a.stage(t.Context()); err != nil {
		t.Fatal(err)
	}
	const play = `---
- name: Fail a hidden task
  hosts: bootwright_target
  gather_facts: false
  tasks:
    - name: Open the result channel
      bootwright.core.infra_service_protocol:
        kind: managed-service
        phase: loaded

    - name: Print the lent value
      ansible.builtin.debug:
        msg: "lent {{ lookup('ansible.builtin.file', lent_path) }} end"

    - name: Fail with a hidden value
      ansible.builtin.fail:
        msg: "hidden {{ hidden }}"
      no_log: true
`
	const book = "containercluster/output_fixture.yml"
	if err := os.WriteFile(filepath.Join(a.dir, "collections/ansible_collections/bootwright/core/playbooks", book), []byte(play), 0600); err != nil {
		t.Fatal(err)
	}
	const lentValue, hidden = "fixture-lent-secret-4711", "fixture-hidden-value-0815"
	paths, release, err := Lend(map[string][]byte{"password": []byte(lentValue)})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	name := filepath.Join(t.TempDir(), "attempt-000001.output")
	out := NewOutput(func() (*os.File, error) { return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600) }, 64<<10)
	_, playErr := a.Local(WithOutput(t.Context(), out), Book{book, short, Plain}, map[string]any{"lent_path": paths["password"], "hidden": hidden})
	if kept, err := out.Finish(); !kept || err != nil {
		t.Fatal("no output kept", err)
	}
	var failed *PlayError
	if !errors.As(playErr, &failed) || failed.Stop == nil || failed.Stop.Task != "Fail with a hidden value" {
		t.Fatal("the failed task was not named", playErr)
	}
	info, err := os.Stat(name)
	if err != nil || info.Mode().Perm() != 0600 || info.Size() == 0 || info.Size() > 64<<10 {
		t.Fatal("retained output", info, err)
	}
	data, _ := os.ReadFile(name)
	text := string(data)
	if !strings.HasPrefix(text, "# playbook "+book+" started ") || !strings.Contains(text, "# playbook "+book+" ended failed-exit") ||
		!strings.Contains(text, "lent [redacted] end") || !strings.Contains(text, "Fail with a hidden value") {
		t.Fatal(text)
	}
	if strings.Contains(text, lentValue) || strings.Contains(text, hidden) || strings.Contains(playErr.Error(), hidden) {
		t.Fatal("a secret value reached the retained output", text)
	}
}

// Proves: OUTPUT-34, STATE-79, SECRETS-1, PACKAGES-19.
func TestPackagePlayKeepsRedactedOutput(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("../controller/runtimelock/wheels/" + lock.Installer().Filename); os.IsNotExist(err) {
		nativegate.Missing(t, "the runtime wheels (run make wheels)")
	}
	a := &Ansible{}
	defer a.Close()
	const play = `---
- name: Observe with a login
  hosts: localhost
  gather_facts: false
  tasks:
    - name: Print the lent value
      ansible.builtin.debug:
        msg: "lent {{ lookup('ansible.builtin.file', bw.secrets.login.password) }} end"

    - name: Hide a result
      ansible.builtin.debug:
        msg: fixture-hidden-value-0815
      no_log: true

    - name: Write the observation
      ansible.builtin.copy:
        content: present
        dest: "{{ bw.outputs }}/observation"
        mode: "0600"
`
	const lentValue = "fixture-lent-secret-4711"
	var kept bytes.Buffer
	job := PackageJob{Book: "ansible/observe.yaml", Observe: true, RunID: strings.Repeat("a", 64), Books: map[string][]byte{"observe.yaml": []byte(play)},
		Secrets: map[string]map[string][]byte{"login": {"password": []byte(lentValue)}}}
	files, err := a.Package(WithOutput(t.Context(), &kept), job)
	if err != nil || string(files["observation"]) != "present" {
		t.Fatal(err, files)
	}
	text := kept.String()
	if !strings.HasPrefix(text, "# playbook ansible/observe.yaml started ") || !strings.Contains(text, "# playbook ansible/observe.yaml ended exit status 0") ||
		!strings.Contains(text, "lent [redacted] end") || !strings.Contains(text, "Hide a result") {
		t.Fatal(text)
	}
	if strings.Contains(text, lentValue) || strings.Contains(text, "fixture-hidden-value-0815") {
		t.Fatal("a secret value reached the retained output", text)
	}
	kept.Reset()
	if _, err = a.Package(t.Context(), job); err != nil || kept.Len() != 0 {
		t.Fatal("a play without a sink keeps nothing", err)
	}
}
