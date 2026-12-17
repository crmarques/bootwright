//go:build linux && amd64

package privilege

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func listing(defaults, specific, options string) []byte {
	report := "Matching Defaults entries for operator on host-a:\n    " + defaults + "\n\n"
	if specific != "" {
		report += "Runas and Command-specific defaults for operator:\n    " + specific + "\n\n"
	}
	report += "User operator may run the following commands on host-a:\n\nSudoers entry: /etc/sudoers\n    RunAsUsers: ALL\n"
	if options != "" {
		report += "    Options: " + options + "\n"
	}
	return []byte(report + "    Commands:\n\tALL\n")
}

// Proves: SECRETS-55.
func TestLoggingIsFoundWhereverSudoListsIt(t *testing.T) {
	for _, test := range []struct {
		name          string
		report        []byte
		input, output string
	}{
		{"matching defaults", listing("!visiblepw, env_reset,\n    log_input, secure_path=/usr/sbin\\:/usr/bin", "", ""), "log_input", ""},
		{"matching defaults stdin", listing("env_reset, log_stdin", "", ""), "log_stdin", ""},
		{"matching defaults ttyin", listing("env_reset, log_ttyin", "", ""), "log_ttyin", ""},
		{"runas binding ttyin", listing("env_reset", "Defaults>root log_ttyin", ""), "log_ttyin", ""},
		{"command binding with arguments", listing("env_reset", "Defaults!/usr/local/bin/bootwright secret set log_ttyin", ""), "log_ttyin", ""},
		{"runas binding with several members", listing("env_reset", "Defaults>root, admin log_input", ""), "log_input", ""},
		{"several members, one with arguments", listing("env_reset", "Defaults!/usr/bin/vi /etc/x, /usr/local/bin/bootwright log_stdin", ""), "log_stdin", ""},
		{"later option after a member with arguments", listing("env_reset", "Defaults!/usr/bin/vi /etc/x !lecture, log_input", ""), "log_input", ""},
		{"rule options", listing("env_reset", "", "!authenticate, log_input"), "log_input", ""},
		{"negated", listing("env_reset, !log_input, !log_output", "", ""), "", ""},
		{"negated after a member with arguments", listing("env_reset", "Defaults!/usr/local/bin/bootwright secret set !log_stdin, !lecture", ""), "", ""},
		{"negated in a several-member binding", listing("env_reset", "Defaults>root, admin !log_input", ""), "", ""},
		{"quoted value", listing("env_reset, secure_path=\"/x/log_input\"", "", ""), "", ""},
		{"quoted value with a blank", listing("env_reset", "Defaults>root env_keep=\"A log_input\"", ""), "", ""},
		{"output only", listing("env_reset, log_output", "", "!authenticate, log_output"), "", "log_output"},
		{"output stdout rule", listing("env_reset", "", "!authenticate, log_stdout"), "", "log_stdout"},
		{"output ttyout binding", listing("env_reset", "Defaults>root log_ttyout", ""), "", "log_ttyout"},
		{"both", listing("log_input, log_output", "", ""), "log_input", "log_output"},
		{"none", listing("!visiblepw, env_reset", "", "!authenticate"), "", ""},
		{"empty", nil, "", ""},
	} {
		got := ParseLogging(test.report)
		if !got.Listed || got.InputLogged() != test.input || got.OutputLogged() != test.output {
			t.Errorf("%s: %+v, want input %q output %q\n%s", test.name, got, test.input, test.output, test.report)
		}
	}
	if got := ParseLogging(listing("env_reset, secure_path=\"/x, log_input", "", "")); got.Listed || got.InputLogged() == "" || got.OutputLogged() == "" {
		t.Errorf("an unbalanced list is read as a policy: %+v", got)
	}
}

// Proves: SECRETS-55.
func TestUnlistedPolicyRefusesBothDirections(t *testing.T) {
	report := listing("env_reset", "", "")
	answer := func(err error, data []byte) func(context.Context, string, io.Writer) error {
		return func(ctx context.Context, account string, out io.Writer) error {
			if _, ok := ctx.Deadline(); !ok || account != "operator" {
				t.Fatalf("listing without a bound or for %q", account)
			}
			out.Write(data)
			return err
		}
	}
	if got := sudoLogging(t.Context(), "operator", answer(nil, report)); !got.Listed || got.InputLogged() != "" || got.OutputLogged() != "" {
		t.Fatalf("a listed policy without logging: %+v", got)
	}
	for name, got := range map[string]Logging{
		"failed listing":   sudoLogging(t.Context(), "operator", answer(errors.New("exit status 1"), report)),
		"oversized report": sudoLogging(t.Context(), "operator", answer(nil, []byte(strings.Repeat("x", 64*1024+1)))),
		"missing account":  sudoLogging(t.Context(), "", answer(nil, report)),
		"option as name":   sudoLogging(t.Context(), "-ll", answer(nil, report)),
	} {
		if got.Listed || got.InputLogged() != "unlisted" || got.OutputLogged() != "unlisted" {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A partial sudo environment names no account to list, so it stays unlisted
// without running sudo; no sudo metadata at all means no sudo log.
// Proves: SECRETS-55.
func TestSudoMetadataDecidesWhetherToList(t *testing.T) {
	for _, key := range []string{"SUDO_UID", "SUDO_GID", "SUDO_USER", "SUDO_COMMAND"} {
		t.Setenv(key, "")
	}
	if got := (Resolver{}).SudoLogging(t.Context()); !got.Listed || got.InputLogged() != "" {
		t.Fatalf("an invocation without sudo: %+v", got)
	}
	t.Setenv("SUDO_GID", "1000")
	if got := (Resolver{}).SudoLogging(t.Context()); got.Listed {
		t.Fatalf("a partial sudo environment: %+v", got)
	}
}
