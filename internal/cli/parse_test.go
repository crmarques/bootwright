package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
)

// Proves: CLI-1, CLI-7, OUTPUT-46
func TestWrongLines(t *testing.T) {
	for line, want := range map[string]string{
		"-o json":                           "the command comes first",
		"stat":                              "there is no command `stat` | did you mean status?",
		"context":                           "there is no command `context` | there is `context init` | there is `context list` | there is `context use`",
		"context int":                       "there is no command `context int` | there is `context init`",
		"contxt init":                       "there is no command `contxt init` | did you mean context init?",
		"status now":                        "the word at place 1 after `status` has no flag in front of it",
		"status --nme x":                    "`status` has no flag `--nme`",
		"status --contxt x":                 "`status` has no flag `--contxt` | did you mean --context?",
		"status -name x":                    "`status` has no flag `-name`",
		"status --context":                  "the flag `--context` needs a value: --context <name>",
		"status --context -o json":          "the flag `--context` needs a value",
		"status --context=":                 "the flag `--context` needs a value",
		"status --context a -- ls":          "`status` has no flag `--`",
		"status -o yaml":                    "the flag `-o` needs a value: -o <text|json>",
		"status --yes":                      "`status` has no flag `--yes`",
		"validate --effective=yes":          "the flag `--effective` takes no value",
		"validate --effective x":            "the word at place 2",
		"context use":                       "the flag `--name <name>` is missing",
		"context use --name a --name=b":     "the flag `--name` is given twice",
		"context use --name a --confirm a":  "`context use` has no flag `--confirm`",
		"context delete --name a --yes":     "`context delete` has no flag `--yes`",
		"explain":                           "`explain` needs exactly one of `--code` and `--kind`",
		"explain --code a --kind b":         "`explain` needs exactly one of",
		"secret set --name a hunter2":       "the word at place 3",
		"machine power --name a":            "`machine power` needs exactly one of `--on` and `--off`",
		"machine power --name a --on --off": "`machine power` needs exactly one of `--on` and `--off`",
		"ssh --name a uptime":               "the word at place 3 after `ssh` has no flag in front of it",
		"secret reveal --name a -o json":    "`secret reveal` has no flag `-o`",
		"secret set --name a --value b":     "`secret set` has no flag `--value`",
	} {
		_, err := parse(commands(), strings.Fields(line))
		if err == nil {
			t.Errorf("%s: no error", line)
			continue
		}
		e := fail.All(err)[0]
		if got := strings.Join(append([]string{e.Message}, e.Detail...), " | "); !strings.HasPrefix(got, want) || e.Code != "cli.usage" {
			t.Errorf("%s:\n got %s: %s\nwant %s", line, e.Code, got, want)
		}
		if !strings.Contains(e.Next, "--help") {
			t.Errorf("%s: the next command is %q", line, e.Next)
		}
		if strings.Contains(e.Message, "hunter2") {
			t.Errorf("%s: the message repeats what can be a password", line)
		}
	}
}

func TestGoodLines(t *testing.T) {
	typed, err := parse(commands(), []string{"secret", "set", "--part", "username", "--from-file=a=b", "--name", "login", "--part=password", "--from-file", "c"})
	if err != nil || typed.name != "secret set" || typed.get("--name") != "login" ||
		!slices.Equal(typed.flags["--part"], []string{"username", "password"}) || !slices.Equal(typed.flags["--from-file"], []string{"a=b", "c"}) {
		t.Fatal(typed, err)
	}
	if typed, err := parse(commands(), []string{"context", "use", "-h"}); err != nil || !typed.help {
		t.Fatal(typed, err)
	}
	if !typed.usesContext() || typed.has("--context") {
		t.Fatal("a command of a context does not say so")
	}
	for line, want := range map[string]bool{
		"validate": true, "validate --repository x": false, "addon list": false, "addon list --context x": true, "context list": false,
	} {
		if typed, err := parse(commands(), strings.Fields(line)); err != nil || typed.usesContext() != want {
			t.Error(line, err)
		}
	}
}

// Every row of the table must be usable: a flag that nothing reads is a defect that no other test sees.
func TestTheTableOfCommands(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range commands() {
		if seen[c.name] || c.run == nil || !strings.HasSuffix(c.does, ".") {
			t.Error(c.name, "is there twice, does nothing or has no sentence")
		}
		seen[c.name] = true
		names := c.flagNames()
		slices.Sort(names)
		if len(slices.Compact(names)) != len(c.flagNames()) {
			t.Error(c.name, "has a flag twice")
		}
		for _, f := range c.allFlags() {
			if f.does == "" || !strings.HasPrefix(f.name, "-") {
				t.Error(c.name, f.name)
			}
		}
	}
}

// Proves: CLI-21
func TestNearestNames(t *testing.T) {
	e := fail.All(unknown("unit", "Machine/stor-01", []string{"Machine/store-02", "Machine/store-01", "Secret/x"}))[0]
	if e.Code != "cli.unknown" || len(e.Detail) != 2 || e.Detail[0] != "did you mean Machine/store-01?" {
		t.Fatal(e, e.Detail)
	}
	many := make([]string, 30)
	for i := range many {
		many[i] = strings.Repeat("z", i+10)
	}
	if e = fail.All(unknown("unit", "a", many))[0]; len(e.Detail) != 21 || e.Detail[20] != "and 10 more" {
		t.Fatal(e.Detail)
	}
}

func TestUnitNames(t *testing.T) {
	known := []string{"AddonBinding/storage on KubernetesCluster/west", "AddonBinding/storage on StorageCluster/west", "GitOpsEngine/main on KubernetesCluster/hub", "Machine/store-01"}
	for name, want := range map[string]string{
		"Machine/store-01": known[3], "GitOpsEngine/main@hub": known[2], "main@hub": "", "storage@west": "",
		"AddonBinding/storage on StorageCluster/west": known[1],
	} {
		got, err := pick(name, known)
		if want == "" && err == nil || want != "" && (err != nil || got[0] != want) {
			t.Error(name, got, err)
		}
	}
	if _, err := pick("storage@west", known[:1]); err != nil {
		t.Error(err)
	}
}
