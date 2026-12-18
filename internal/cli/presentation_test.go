package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func captureCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	exit := (App{Out: &out, Err: &stderr}).Run(t.Context(), args)
	return exit, out.String(), stderr.String()
}

func TestHelpTree(t *testing.T) {
	var visit func(*cobra.Command, []string)
	visit = func(cmd *cobra.Command, args []string) {
		exit, out, stderr := captureCLI(t, append(args, "--help")...)
		if exit != 0 || stderr != "" || !strings.Contains(out, "\n\n  Usage:\n\n    ") || !strings.Contains(out, cmd.CommandPath()) || strings.Contains(out, "\n\n\n") || strings.Contains(out, " \n") || !strings.HasPrefix(out, "  ") || strings.TrimRight(out, " \n")+"\n" != out || strings.Contains(out, "\x1b") {
			t.Fatalf("bad help %v: %d %q %q", args, exit, out, stderr)
		}
		if strings.Contains(out, "__bootwright_delegate") {
			t.Fatal("private entry in help")
		}
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			if !strings.Contains(out, "--"+f.Name) {
				t.Errorf("%v missing %s", args, f.Name)
			}
		})
		if !cmd.HasSubCommands() && !strings.Contains(out, "Mode:") {
			t.Errorf("%v missing mode", args)
		}
		if cmd.HasSubCommands() {
			code, bare, errOut := captureCLI(t, args...)
			if code != 2 || bare != out || errOut != "" {
				t.Fatalf("incomplete %v: exit %d, stderr %q", args, code, errOut)
			}
			for _, sub := range cmd.Commands() {
				if sub.Hidden || sub.Name() == "help" {
					continue
				}
				if !strings.Contains(out, sub.Name()) {
					t.Errorf("%v missing %s", args, sub.Name())
				}
				visit(sub, append(args, sub.Name()))
			}
		}
	}
	visit((&command{}).commands(), nil)
}

// Check the reverse direction too. Removing a handler must not leave an
// advertised command or flag behind in the embedded reference.
func TestPublishedGrammar(t *testing.T) {
	data, err := os.ReadFile("../../specs/cli/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	root := (&command{}).commands()
	flag := regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		form := strings.Split(line, "`")[1]
		var words []string
		for _, word := range strings.Fields(form) {
			if strings.ContainsAny(word[:1], "[(-") {
				break
			}
			words = append(words, word)
		}
		cmd, rest, err := root.Find(words)
		if err != nil || len(rest) != 0 || cmd.HasSubCommands() {
			t.Errorf("missing command %s", form)
			continue
		}
		for _, name := range flag.FindAllString(form, -1) {
			if cmd.Flags().Lookup(name[2:]) == nil {
				t.Errorf("missing %s in %s", name, form)
			}
		}
	}
}

func TestUsageGuidance(t *testing.T) {
	for _, args := range []string{"get", "machine check", "git clone --name test", "catalog addon add", "completion --shell wrong", "machine chek", "help typo", "get --color invalid", "get --bogus"} {
		code, out, stderr := captureCLI(t, strings.Fields(args)...)
		if code != 2 || out != "" || strings.Count(stderr, "cli.usage") != 1 || !strings.Contains(stderr, "Usage:") || !strings.Contains(stderr, "--help") {
			t.Errorf("%s: %d %q %q", args, code, out, stderr)
		}
	}
	for _, args := range []string{"machine --help -o json", "machine -o json", "get --bad -o json", "git log --limit invalid -o json"} {
		code, out, stderr := captureCLI(t, strings.Fields(args+" --color always")...)
		var doc document
		if json.Unmarshal([]byte(out), &doc) != nil || doc.Exit != code || stderr != "" || strings.Contains(out, "\\u001b") || (strings.HasPrefix(args, "machine") && !strings.Contains(out, "Usage:")) {
			t.Errorf("%s: %d %q %q", args, code, out, stderr)
		}
	}
	_, plain, _ := captureCLI(t, "get", "--help")
	code, forced, stderr := captureCLI(t, "get", "--bad", "--color", "always", "--help")
	if code != 0 || stderr != "" || !strings.Contains(forced, "\x1b[") || strings.Contains(plain, "\x1b[") {
		t.Fatalf("color and help precedence: %d %q %q", code, forced, stderr)
	}
}

func TestOfflineUsageBeforeController(t *testing.T) {
	for _, line := range []string{"get", "machine check", "git clone", "git check --candidate=", "machine check --name one,one", "machine check --name one,", "machine power start --name x,", "cluster oc -- get nodes", "context init", "secret reveal --name one", "catalog addon export", "access set", "maintenance replace member", "destroy", "forget", "apply --kind Machine", "apply --ask-credentials demo/login --yes", "preflight --ask-credentials demo/login", "apply --ask-credentials demo"} {
		var out bytes.Buffer
		code := (App{Controller: &controller.Host{}, Out: &out, Err: &out}).Run(t.Context(), strings.Fields(line))
		if code != 2 && code != 255 || !strings.Contains(out.String(), "cli.usage") {
			t.Errorf("%s: %d %s", line, code, out.String())
		}
	}
	_, _, msg := captureCLI(t, "get", "---hidden=private-value")
	if strings.Contains(msg, "private-value") {
		t.Fatal(msg)
	}
	_, _, msg = captureCLI(t, "machine", "chek")
	if !strings.Contains(msg, "Did you mean check?") {
		t.Fatal(msg)
	}
	_, _, msg = captureCLI(t, "git", "log", "--limit", "private-value")
	if strings.Contains(msg, "private-value") || !strings.Contains(msg, "--limit") {
		t.Fatal(msg)
	}
}

func TestHelpDoesNotConsumePayload(t *testing.T) {
	c := &command{}
	cmd, help := c.presentation(c.commands(), []string{"machine", "exec", "--name", "node", "--", "tool", "--help", "-o", "yaml", "--color", "always"})
	if help || commandPath(cmd) != "machine exec" || c.output != "text" || c.color != "auto" {
		t.Fatal("forwarded arguments changed local presentation")
	}
	code, out, stderr := captureCLI(t, "git", "-o", "yaml", "--color", "always")
	var doc map[string]any
	if code != 2 || stderr != "" || strings.Contains(out, "\x1b") || yaml.Unmarshal([]byte(out), &doc) != nil || doc["command"] != "git" {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	_, out, stderr = captureCLI(t, "help", "git")
	_, explicit, _ := captureCLI(t, "git", "-h")
	if stderr != "" || out != explicit {
		t.Fatal("help routes disagree")
	}
}

func TestTextPlanAndResult(t *testing.T) {
	var out, stderr bytes.Buffer
	c := &command{App: App{Out: &out, Err: &stderr}, path: "apply", options: options{output: "text", context: "lab", yes: true}}
	view := &reviewPlan{Objects: []reviewObject{{Kind: "Machine", Name: "node", Steps: []reviewStep{{Name: "provision", Decision: "create", Step: plan.Step{Request: "internal-digest"}}}}}, Effects: []map[string]any{{"class": "trust", "nativeId": "expected-id"}}}
	preview := map[string]any{"plan": view, "acceptanceId": "0123456789ab"}
	if err := c.authorize(preview); err != nil {
		t.Fatal(err)
	}
	if c.report(nil) != 0 {
		t.Fatal(stderr.String())
	}
	for _, field := range []string{"  Plan  context lab\n\n", "\n\n  Steps\n\n", "Machine/node", "provision  create", "expected-id", "0123456789ab"} {
		if strings.Count(out.String(), field) != 1 {
			t.Fatal(out.String())
		}
	}
	if strings.Contains(out.String(), "internal-digest") || strings.Contains(out.String(), "\n\n\n") {
		t.Fatal(out.String())
	}
	out.Reset()
	c.finish(view, &engine.State{}, &engine.Operation{ID: "op-test"})
	if c.report(errors.New("apply.pending-object")) != 1 || !strings.Contains(out.String(), "Machine/node  blocked") || !strings.Contains(out.String(), "Next  bootwright apply --context lab --dry-run") {
		t.Fatal(out.String())
	}
}

func TestHumanOutputOffline(t *testing.T) {
	var out, stderr bytes.Buffer
	app := App{Local: offlineRunner{}, Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &stderr}
	for _, tc := range []struct{ args, contains string }{
		{"context init --name lab --from-dir ../../examples/cloud-platform/input-files --yes", "lab"},
		{"context use --name lab", "lab"}, {"context list", "CURRENT"},
		{"get --kind Machine", "Machine/"}, {"secret list", "missing"}, {"secret list --produced", "No matching credentials"},
		{"git list", "blueprint"}, {"git log --name blueprint", "blueprint"},
		{"apply --dry-run", "Dry run. Nothing changed."}, {"status", "Next     bootwright apply --context lab --dry-run"},
	} {
		out.Reset()
		stderr.Reset()
		code := app.Run(t.Context(), strings.Fields(tc.args))
		if code != 0 || !strings.Contains(out.String(), tc.contains) || strings.Contains(out.String(), "\n\n\n") || strings.Contains(out.String(), " \n") || strings.HasSuffix(out.String(), "\n\n") {
			t.Fatalf("%s: %d %s %.400s", tc.args, code, stderr.String(), out.String())
		}
	}
}

func TestDisplaySafety(t *testing.T) {
	if got := plain("a\\b\t\n\r\x1b\xff"); got != "a\\\\b\\t\\n\\r\\u001b\\xff" {
		t.Fatalf("%q", got)
	}
	for _, tc := range [][3]string{{"failed", "waiting", "failed"}, {"done", "blocked", "blocked"}, {"unknown", "failed", "unknown"}} {
		if combinedOutcome(tc[0], tc[1]) != tc[2] || combinedOutcome(tc[1], tc[0]) != tc[2] {
			t.Fatal(tc)
		}
	}
	c := &command{}
	cmd, _, _ := c.commands().Find([]string{"git", "check"})
	c.path = "git check"
	if err := cmd.ParseFlags([]string{"--candidate", "one=" + strings.Repeat("a", 40), "--candidate", "two=" + strings.Repeat("b", 40)}); err != nil {
		t.Fatal(err)
	}
	if err := c.checkUsage(cmd); err != nil || len(c.candidateCommits) != 2 {
		t.Fatal("missing candidates", err)
	}
}

func TestFixedCompletions(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{"get --kind", "Machine"}, {"maintenance replace disk --kind", "CephCluster"}, {"maintenance replace member --kind", "OpenShiftCluster"}, {"access check --action", "rsh"}, {"schema --view", "effective"}, {"--color", "never"}, {"machine --output", "json"}, {"completion --shell", "zsh"}, {"catalog artifact add --format", "tar.xz"},
	} {
		args := append([]string{"__complete"}, strings.Fields(tc.line)...)
		code, out, stderr := captureCLI(t, append(args, "")...)
		if code != 0 || !strings.Contains(out, tc.want+"\n") || !strings.Contains(out, ":4\n") || strings.Contains(out, "__bootwright_delegate") {
			t.Errorf("%s: %d %q %q", tc.line, code, out, stderr)
		}
	}
}

// Proves: STATE-5, STATE-8, STATE-9
func TestInitDefault(t *testing.T) {
	var out, stderr bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &stderr}
	run := func(args string, success bool, want string) {
		t.Helper()
		out.Reset()
		stderr.Reset()
		code := app.Run(t.Context(), strings.Fields("context init "+args))
		if (code == 0) != success {
			t.Fatalf("%s: %d %s %s", args, code, out.String(), stderr.String())
		}
		got, err := app.Store.OptionalContext("")
		if err != nil || got.Name != want {
			t.Fatalf("%s: selected %q, want %q: %v", args, got.Name, want, err)
		}
	}
	run("--name first --default --yes", true, "first")
	run("--name second --yes", true, "first")
	run("--name third --default --dry-run -o json", true, "first")
	if !strings.Contains(out.String(), `"default":true`) {
		t.Fatal(out.String())
	}
	run("--name third --default", false, "first")
	run("--name second --default --yes", false, "first")
	run("--name third --default --from-dir ../../examples/cloud-platform/input-files --yes", true, "third")
	app.Store.Account = "other"
	if got, err := app.Store.OptionalContext(""); err != nil || got.Name != "" {
		t.Fatalf("shared default: %v %v", got, err)
	}
}

// Proves: OUTPUT-1, OUTPUT-5, OUTPUT-7
func TestHumanBlocks(t *testing.T) {
	c := &command{App: App{Out: &bytes.Buffer{}}, path: "context init", options: options{output: "text", makeDefault: true}}
	got, err := c.render(workspace.Context{Name: "lab", ID: "ctx-test"})
	if err != nil || got != "  ✓ Context initialized\n\n    Name     lab\n    ID       ctx-test\n    Current  yes\n    Next     bootwright controller check --context lab\n" {
		t.Fatalf("%q %v", got, err)
	}
	c.path = "context list"
	got, err = c.render([]workspace.Entry{{Name: "lab", Current: true, ID: "ctx-test", Keyring: true}})
	if err != nil || !strings.HasPrefix(got, "  NAME   CURRENT   ") || !strings.Contains(got, "\n  lab    yes") {
		t.Fatal(got, err)
	}
	c.path = "controller check"
	var report controller.Check
	report.Record("runtime", true, "", "")
	report.Record("kustomize", false, "missing", "Import the approved archive.")
	report.Record("release targets", false, "missing", "Import the approved archive.")
	got, err = c.render(report)
	if err != nil || strings.Count(got, "Import the approved archive.") != 1 || !strings.Contains(got, "Scope") || !strings.Contains(got, "host only") || !strings.Contains(got, "\n\n  Checks\n\n  [OK]") || !strings.Contains(got, "\n  [FAIL]") {
		t.Fatal(got, err)
	}
	c.path = "operation show"
	got, err = c.render(map[string]any{"managedRecords": 2, "repositories": map[string]string{"a\nb": "one\x1b"}})
	if err != nil || strings.Contains(got, ": ") || !strings.Contains(got, `a\nb`) || !strings.Contains(got, `one\u001b`) {
		t.Fatal(got, err)
	}
	c.color = "always"
	colored, err := c.render(map[string]any{"managedRecords": 2, "repositories": map[string]string{"a\nb": "one\x1b"}})
	if err != nil || colored == got || regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(colored, "") != got {
		t.Fatal(colored, err)
	}
}

// Proves: CLI-15
func TestCompletionAfterFlags(t *testing.T) {
	for _, request := range []string{"__complete", "__completeNoDesc"} {
		for _, tc := range []struct{ line, partial, want string }{
			{"context delete --name lab", "-", "--dry-run"},
			{"context delete --name=lab --dry-run", "--a", "--accept"},
			{"context delete --name lab --output", "", "json"},
			{"apply --context lab --kind", "Ma", "Machine"},
		} {
			args := append([]string{request}, strings.Fields(tc.line)...)
			code, out, stderr := captureCLI(t, append(args, tc.partial)...)
			if code != 0 || !strings.Contains(out, tc.want) || strings.Contains(out, "--name") || strings.Contains(stderr, "[Error]") {
				t.Fatalf("%q: %d %q %q", args, code, out, stderr)
			}
		}
	}
	code, _, stderr := captureCLI(t, "context", "delete", "--name", "lab", "--name", "lab", "--dry-run")
	if code != 2 || !strings.Contains(stderr, "flag cannot be repeated") {
		t.Fatalf("duplicate accepted: %d %s", code, stderr)
	}
}

// Proves: OUTPUT-1, OUTPUT-5, OUTPUT-8.
func TestHeadingGaps(t *testing.T) {
	strip := regexp.MustCompile("\x1b\\[[0-9;]*m")
	for _, mode := range []string{"never", "always"} {
		for _, tc := range []struct{ line, header string }{
			{"version", ""},
			{"apply --help", "Usage:"},
			{"machine check", "Usage:"},
			{"explain --code cli.empty-selection", "Action"},
			{"validate --from-dir ../../examples/standalone/input-files", ""},
		} {
			_, out, stderr := captureCLI(t, append(strings.Fields(tc.line), "--color", mode)...)
			text := strip.ReplaceAllString(out+stderr, "")
			if strings.HasPrefix(text, "\n") || strings.HasSuffix(text, "\n\n") || !strings.HasSuffix(text, "\n") || strings.Contains(text, "\n\n\n") || strings.Contains(text, " \n") {
				t.Errorf("%s: %q", tc.line, text)
			}
			if tc.header != "" && !strings.Contains(text, "\n\n  "+tc.header+"\n\n    ") {
				t.Errorf("%s: %q", tc.line, text)
			}
		}
	}
}

// Proves: OUTPUT-5.
func TestDiagnosticBlockSpacing(t *testing.T) {
	for _, preview := range []bool{false, true} {
		for _, merged := range []bool{false, true} {
			out, err := os.CreateTemp(t.TempDir(), "transcript")
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			c := command{App: App{Out: out, Err: &stderr}, path: "git check", options: options{output: "text"}}
			if merged {
				c.Err = out
			}
			if preview {
				c.shown = "  Review\n"
				_, _ = out.WriteString(c.shown)
			}
			c.notes = []diagnostic{{Class: "note", Code: "git.enrollment-required", Message: "Pending", Next: "review"}}
			c.result = copyCheck{}
			if c.report(nil) != 0 {
				t.Fatal("report failed")
			}
			if err := out.Close(); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(out.Name())
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			if !strings.HasPrefix(text, c.shown) || strings.HasPrefix(text, "\n") || strings.HasPrefix(stderr.String(), "\n") || strings.Contains(text, "\n\n\n") || !strings.HasSuffix(text, "Git check\n") {
				t.Fatalf("out %q, err %q", text, stderr.String())
			}
			if merged && (!strings.Contains(text, "review\n\n  ✓ Git check") || preview && !strings.Contains(text, "Review\n\n  ○ note")) {
				t.Fatal(text)
			}
		}
	}
}
