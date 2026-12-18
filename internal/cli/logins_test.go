package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/providers"
)

// Proves: SECRETS-73, OUTPUT-26
func TestLoginHeaderNamesEachSecretAndConsumer(t *testing.T) {
	var out, errs bytes.Buffer
	c := command{App: App{Out: &out, Err: &errs}, path: "apply", options: options{output: "text"}}
	c.announceLogins(c.progress(1))([]providers.Login{{Secret: "Secret/satellite-login", Consumers: []string{
		"rhel-update — AddonBinding/patch on Machine/node-a (satellite)", "rhel-update — AddonBinding/patch on Machine/node-b\x1b (satellite)"}}})
	got := errs.String()
	for _, want := range []string{"Logins needed before the run starts. Bootwright asks for them now and does not stop to ask later.",
		"    Secret/satellite-login for\n", "      rhel-update — AddonBinding/patch on Machine/node-a (satellite)\n", `node-b\u001b`} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lacks %q", got, want)
		}
	}
}
