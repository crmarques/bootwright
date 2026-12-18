package runner

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/nativegate"
)

// Proves: OUTPUT-34, SECRETS-1, SECRETS-6.
func TestRedactorCatchesJSONFormsAndShortLogins(t *testing.T) {
	const login = `p"w\é`
	release := register(map[string][]byte{"password": []byte(login)}, 1)
	defer release()
	stored := register(map[string][]byte{"token": []byte("short")}, minRedactedValue)
	defer stored()
	var out bytes.Buffer
	r := newRedactor(&out, lentSnapshot())
	for _, text := range []string{"raw " + login + "\n", `json "p\"w\\é"` + "\n", `ascii "p\"w\\\u00e9"` + "\n", "token short\n"} {
		_, _ = r.Write([]byte(text))
	}
	r.Close()
	want := "raw [redacted]\njson \"[redacted]\"\nascii \"[redacted]\"\ntoken short\n"
	if out.String() != want {
		t.Fatalf("%q", out.String())
	}
}

// Proves: OUTPUT-34, SECRETS-1, SECRETS-6, PACKAGES-19.
func TestFailedPackageTaskKeepsNoLentLogin(t *testing.T) {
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
- name: Fail with a login
  hosts: localhost
  gather_facts: false
  tasks:
    - name: Report the login
      ansible.builtin.fail:
        msg: "login {{ lookup('ansible.builtin.file', bw.secrets.login.password) }} and {{ lookup('ansible.builtin.file', bw.secrets.login.username) }}"
`
	const password, username = `p"w\é`, "ops"
	var kept bytes.Buffer
	job := PackageJob{Book: "ansible/observe.yaml", Observe: true, RunID: strings.Repeat("b", 64), Books: map[string][]byte{"observe.yaml": []byte(play)},
		Secrets: map[string]map[string][]byte{"login": {"password": []byte(password), "username": []byte(username)}}, Logins: []string{"login"}}
	_, playErr := a.Package(WithOutput(t.Context(), &kept), job)
	if playErr == nil {
		t.Fatal("the play must fail")
	}
	text := kept.String()
	if !strings.Contains(text, "Report the login") || !strings.Contains(text, "login [redacted] and [redacted]") {
		t.Fatal(text)
	}
	var failed *PlayError
	cause := playErr.Error()
	if errors.As(playErr, &failed) && failed.Stop != nil {
		cause += failed.Stop.Message
	}
	for _, leaked := range []string{password, `p\"w\\é`, `p\"w\\\u00e9`, " ops"} {
		if strings.Contains(text, leaked) || strings.Contains(cause, leaked) {
			t.Fatalf("a lent login reached the output as %q: %s", leaked, text)
		}
	}
}
