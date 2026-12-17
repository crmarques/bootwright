package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Proves: STATE-76, STATE-S15, SAFETY-52.
func TestReconstructionCredentialsComeFromStandardInput(t *testing.T) {
	names := []string{"blueprint", "ops"}
	for _, tc := range []struct {
		name, input, ops string
		ok               bool
	}{
		{"one line per repository", "ops reader:se:cret\nblueprint reader:token\n", "se:cret", true},
		{"CRLF lines", "blueprint reader:token\r\nops reader:other\r\n", "other", true},
		{"empty input", "", "", false},
		{"no username", "blueprint :token\n", "", false},
		{"no password", "blueprint reader:\n", "", false},
		{"no separator", "blueprint reader\n", "", false},
		{"duplicate repository", "blueprint a:b\nblueprint c:d\n", "", false},
		{"blank line", "blueprint a:b\n\nops c:d\n", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &command{App: App{In: strings.NewReader(tc.input)}, options: options{output: "text"}}
			logins, err := c.readCredentials(names)
			if !tc.ok {
				if code, _ := diagnostics.Carried(err); code != "state.recovery-incomplete" || logins != nil {
					t.Fatal("admitted", logins, err)
				}
				return
			}
			if err != nil || len(logins) != 2 || string(logins["ops"].User) != "reader" || string(logins["ops"].Password) != tc.ops {
				t.Fatal(logins, err)
			}
		})
	}
	c := &command{App: App{}, options: options{output: "text"}}
	if _, err := c.readCredentials(names); !errors.Is(err, diagnostics.ErrRecoveryIncomplete) {
		t.Fatal("no standard input", err)
	}
}
