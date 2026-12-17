package labs

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/cli"
)

// A journey page holds fenced shell blocks. Only the lines that start with
// "bootwright " or "labs/render.sh " are commands; every other line is the
// operator's own shell.
type command struct {
	file  string
	line  int
	words []string
}

func (c command) String() string {
	return fmt.Sprintf("%s:%d: %s", c.file, c.line, strings.Join(c.words, " "))
}

// journeys maps each journey page to the case whose render its commands name.
// The shared guide names the objects of lab-rhel.
var journeys = map[string]string{
	"journey.md":                  "lab-rhel",
	"lab-rhel/runbook.md":         "lab-rhel",
	"lab-sno/runbook.md":          "lab-sno",
	"lab-3-nodes-ceph/runbook.md": "lab-3-nodes-ceph",
}

// journeySets turn on every switch that a runbook uses, so that each object it
// names exists in the render.
var journeySets = map[string][]string{
	"lab-rhel": {"security.fips=true", "security.tpm2=true", "registration.enabled=true", "registration.updateWithinRelease=true"},
	"lab-sno": append(nmstatePins("addons.nmstate=true"),
		metallbPins("addons.metallb=true")...),
	"lab-3-nodes-ceph": {"ceph.services.nvmeof=true"},
}

func readCommands(t testing.TB, path string) []command {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var found []command
	inShell, joined, start := false, "", 0
	for i, raw := range strings.Split(string(data), "\n") {
		text := strings.TrimSpace(raw)
		if strings.HasPrefix(text, "```") {
			inShell = !inShell && (text == "```sh" || text == "```bash")
			joined = ""
			continue
		}
		if !inShell {
			continue
		}
		if joined == "" {
			start = i + 1
		}
		if strings.HasSuffix(text, "\\") {
			joined += strings.TrimSuffix(text, "\\") + " "
			continue
		}
		joined += text
		if strings.HasPrefix(joined, "bootwright ") || strings.HasPrefix(joined, "labs/render.sh ") {
			found = append(found, command{path, start, shellWords(joined)})
		}
		joined = ""
	}
	return found
}

// shellWords splits one command line the way a shell would for the words that
// these pages use: quotes, backslashes and $(...) inside a word. It stops at
// the first unquoted redirection, pipe, list separator or comment.
func shellWords(line string) []string {
	var words []string
	var word strings.Builder
	inWord := false
	flush := func() {
		if inWord {
			words = append(words, word.String())
		}
		word.Reset()
		inWord = false
	}
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\'':
			inWord = true
			for i++; i < len(runes) && runes[i] != '\''; i++ {
				word.WriteRune(runes[i])
			}
		case r == '"':
			inWord = true
			for i++; i < len(runes) && runes[i] != '"'; i++ {
				if runes[i] == '$' && i+1 < len(runes) && runes[i+1] == '(' {
					depth := 0
					for ; i < len(runes); i++ {
						word.WriteRune(runes[i])
						if runes[i] == '(' {
							depth++
						} else if runes[i] == ')' {
							if depth--; depth == 0 {
								break
							}
						}
					}
					continue
				}
				if runes[i] == '\\' && i+1 < len(runes) {
					i++
				}
				word.WriteRune(runes[i])
			}
		case r == '\\' && i+1 < len(runes):
			i++
			inWord = true
			word.WriteRune(runes[i])
		case r == ' ' || r == '\t':
			flush()
		case r == '#' && !inWord, strings.ContainsRune("|&;<>", r):
			flush()
			return words
		default:
			inWord = true
			word.WriteRune(r)
		}
	}
	flush()
	return words
}

var (
	helpOnce  sync.Mutex
	helpCache = map[string]string{}
)

// treeHelp runs the real command tree's help for a command path. A path that
// is no command, or only a group of commands, has no leaf mode.
func treeHelp(path []string) (string, bool) {
	key := strings.Join(path, " ")
	helpOnce.Lock()
	defer helpOnce.Unlock()
	if out, ok := helpCache[key]; ok {
		return out, out != ""
	}
	var out, errOut bytes.Buffer
	code := (cli.App{Out: &out, Err: &errOut}).Run(context.Background(), append(slices.Clone(path), "--help"))
	text := out.String()
	if code != 0 || !strings.Contains(text, "Mode:") || !strings.Contains(text, "bootwright "+key) {
		text = ""
	}
	helpCache[key] = text
	return text, text != ""
}

func hasFlag(help, flag string) bool {
	name := regexp.QuoteMeta(flag)
	return regexp.MustCompile(`(?m)(^|[\s,])` + name + `($|[\s,=<\[])`).MatchString(help)
}

// checkTree holds one command to the command tree: the command path, each flag
// before a "--", and the API kind that --kind names.
func checkTree(c command) error {
	if c.words[0] == "labs/render.sh" {
		return checkRender(c)
	}
	rest := c.words[1:]
	var path []string
	for len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		path = append(path, rest[0])
		rest = rest[1:]
	}
	help, ok := treeHelp(path)
	if !ok {
		return fmt.Errorf("%q is not a bootwright command", strings.Join(path, " "))
	}
	for i := 0; i < len(rest); i++ {
		word := rest[i]
		if word == "--" {
			break
		}
		if !strings.HasPrefix(word, "-") {
			continue
		}
		flag, _, _ := strings.Cut(word, "=")
		if !hasFlag(help, flag) {
			return fmt.Errorf("%q has no flag %s", strings.Join(path, " "), flag)
		}
		if flag == "--kind" && i+1 < len(rest) && !strings.Contains(rest[i+1], "$") {
			if !slices.Contains(api.Kinds(), api.Kind(rest[i+1])) {
				return fmt.Errorf("%q is no API kind", rest[i+1])
			}
		}
	}
	return nil
}

// checkRender holds a render.sh line to its case and the keys of its values.
func checkRender(c command) error {
	if len(c.words) < 2 {
		return fmt.Errorf("render.sh names no case")
	}
	values, err := os.ReadFile(filepath.Join(c.words[1], "values.yaml"))
	if err != nil {
		return fmt.Errorf("unknown case %s", c.words[1])
	}
	var tree map[string]any
	if err := yaml.Unmarshal(values, &tree); err != nil {
		return err
	}
	for i := 2; i < len(c.words); i++ {
		switch c.words[i] {
		case "--out-dir", "--values":
			i++
		case "--set":
			i++
			if i == len(c.words) {
				return fmt.Errorf("--set has no value")
			}
			key, _, ok := strings.Cut(c.words[i], "=")
			if !ok {
				return fmt.Errorf("--set %s has no value", c.words[i])
			}
			if !strings.Contains(key, "$") && !hasKey(tree, strings.Split(key, ".")) {
				return fmt.Errorf("--set %s: values.yaml of %s has no such key", key, c.words[1])
			}
		default:
			return fmt.Errorf("render.sh has no flag %s", c.words[i])
		}
	}
	return nil
}

func hasKey(tree map[string]any, path []string) bool {
	next, ok := tree[path[0]]
	if !ok {
		return false
	}
	if len(path) == 1 {
		return true
	}
	child, ok := next.(map[string]any)
	return ok && hasKey(child, path[1:])
}

func journeyPage(t testing.TB, page string) []command {
	t.Helper()
	commands := readCommands(t, page)
	if len(commands) == 0 {
		t.Fatalf("%s holds no bootwright command", page)
	}
	return commands
}

// Proves: REHEARSAL-8
func TestJourneyCommandsAreInTheTree(t *testing.T) {
	for page := range journeys {
		t.Run(page, func(t *testing.T) {
			for _, c := range journeyPage(t, page) {
				if err := checkTree(c); err != nil {
					t.Errorf("%s: %v", c, err)
				}
			}
		})
	}
}

// A runbook that invents a command, a flag, a kind or a value key fails the
// tree check. Proves: REHEARSAL-8
func TestJourneyCheckRefusesInventedCommands(t *testing.T) {
	for line, want := range map[string]string{
		"bootwright apply --stage controller":                          "has no flag --stage",
		"bootwright get --kind Machine --bogus x":                      "has no flag --bogus",
		"bootwright machine exec --name rhel-01 --become -- id":        "has no flag --become",
		"bootwright machine lst --name rhel-01":                        "is not a bootwright command",
		"bootwright machine --name rhel-01":                            "is not a bootwright command",
		"bootwright history":                                           "is not a bootwright command",
		"bootwright get --kind Mashine --name rhel-01":                 "is no API kind",
		"bootwright destroy --all --authorize data-loss":               "has no flag --authorize",
		"labs/render.sh lab-rhel --set security.fipz=true":             "no such key",
		"labs/render.sh lab-rhel --set security.fips.deep=true":        "no such key",
		"labs/render.sh lab-nowhere":                                   "unknown case",
		"labs/render.sh lab-rhel --stage x":                            "has no flag --stage",
		"bootwright apply --kind Machine --name rhel-01 --dry-run -x":  "has no flag -x",
		"bootwright secret set --name a --value hunter2":               "has no flag --value",
		"bootwright cluster oc --name sno --bogus -- get nodes":        "has no flag --bogus",
		"bootwright catalog artifact add --name x --from-file f --now": "has no flag --now",
	} {
		err := checkTree(command{"probe.md", 1, shellWords(line)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want an error with %q", line, err, want)
		}
	}
	for _, line := range []string{
		"bootwright cluster oc --name sno -- get nodes --bogus",
		"bootwright machine exec --name rhel-01 -- ls --all",
		"bootwright status -o json > \"$EVIDENCE/status.json\"",
	} {
		if err := checkTree(command{"probe.md", 1, shellWords(line)}); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
}

func TestShellWords(t *testing.T) {
	for line, want := range map[string][]string{
		`bootwright get --kind Machine`:                           {"bootwright", "get", "--kind", "Machine"},
		`bootwright status -o json > "$E/status.json"`:            {"bootwright", "status", "-o", "json"},
		`bootwright x --a "$(cat "$H/f")" --b 'c d' # note`:       {"bootwright", "x", "--a", `$(cat "$H/f")`, "--b", "c d"},
		`bootwright x --name rhel-01,rhel-02 -- sh -c 'a; b'`:     {"bootwright", "x", "--name", "rhel-01,rhel-02", "--", "sh", "-c", "a; b"},
		`bootwright x | grep y`:                                   {"bootwright", "x"},
		`bootwright x --set "a=$B" --out-dir "$HOME/lab-renders"`: {"bootwright", "x", "--set", "a=$B", "--out-dir", "$HOME/lab-renders"},
	} {
		if got := shellWords(line); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", line, got, want)
		}
	}
}

// secretParts are the parts of a declared Secret by type and of a produced
// value by kind, as the secrets spec lists them.
var secretParts = map[string][]string{
	"token":            {"token"},
	"usernamePassword": {"username", "password"},
	"caBundle":         {"ca.crt"},
	"tlsCertificate":   {"tls.crt", "tls.key", "ca.crt"},
	"sshKeyPair":       {"ssh-privatekey", "ssh-publickey"},
	"dockerConfigJson": {".dockerconfigjson"},
}

var producedParts = map[api.Kind][]string{
	api.OpenShiftCluster: {"kubeconfig", "kubeadmin-password", "installer-state"},
	api.CephCluster:      {"admin-keyring", "admin-config"},
	api.CephClient:       {"key"},
}

type target struct {
	objects  map[string]bool
	secrets  map[string]string
	text     string
	context  string
	packages []string
}

func loadTarget(t testing.TB, name string) target {
	t.Helper()
	dir := renderCase(t, name, journeySets[name]...)
	b, err := admit(t, dir)
	if err != nil {
		t.Fatalf("render %s does not validate:\n%s", name, describe(err))
	}
	got := target{objects: map[string]bool{}, secrets: map[string]string{}}
	for _, o := range b.Objects {
		got.objects[string(o.Kind)+"/"+o.Metadata.Name] = true
		switch o.Kind {
		case api.Environment:
			got.context = o.Metadata.Name
		case api.Secret:
			got.secrets[o.Metadata.Name] = o.Spec.(*api.SecretSpec).Type
		}
	}
	var text strings.Builder
	for _, root := range []string{dir, renderCase(t, name)} {
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			text.Write(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	got.text = text.String()
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range catalog {
		got.packages = append(got.packages, p.Ref.Name)
	}
	return got
}

func flagValues(c command, flag string) []string {
	var values []string
	for i, w := range c.words {
		if w == "--" {
			break
		}
		if w == flag && i+1 < len(c.words) {
			values = append(values, c.words[i+1])
		}
	}
	return values
}

func literal(list string) []string {
	var names []string
	for _, name := range strings.Split(list, ",") {
		if name != "" && !strings.Contains(name, "$") {
			names = append(names, name)
		}
	}
	return names
}

// checkTarget holds the names of one command to the render of its case.
func checkTarget(c command, want target) []error {
	if c.words[0] != "bootwright" {
		return nil
	}
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	group := c.words[1]
	names := func(flag string) (out []string) {
		for _, v := range flagValues(c, flag) {
			out = append(out, literal(v)...)
		}
		return out
	}
	switch group {
	case "machine":
		for _, n := range names("--name") {
			if !want.objects["Machine/"+n] {
				fail("no Machine %s in the render", n)
			}
		}
	case "cluster":
		for _, n := range names("--name") {
			if !want.objects["OpenShiftCluster/"+n] && !want.objects["CephCluster/"+n] {
				fail("no cluster %s in the render", n)
			}
		}
		for _, n := range names("--node") {
			if !want.objects["Machine/"+n] {
				fail("no node Machine %s in the render", n)
			}
		}
	case "secret":
		for _, n := range names("--name") {
			typ, ok := want.secrets[n]
			if !ok {
				fail("no Secret %s in the render", n)
				continue
			}
			for _, part := range names("--part") {
				if !slices.Contains(secretParts[typ], part) {
					fail("Secret %s of type %s has no part %s", n, typ, part)
				}
			}
		}
		for _, of := range names("--of") {
			kind, _, _ := strings.Cut(of, "/")
			if !want.objects[of] {
				fail("no object %s in the render", of)
			}
			for _, part := range names("--part") {
				if !slices.Contains(producedParts[api.Kind(kind)], part) {
					fail("%s produces no part %s", kind, part)
				}
			}
		}
	case "catalog":
		if c.words[2] == "artifact" && c.words[3] == "add" {
			for _, n := range names("--name") {
				if !strings.Contains(want.text, n) {
					fail("no object of the render names the artifact %s", n)
				}
			}
		}
		if c.words[2] == "addon" && c.words[3] == "show" {
			for _, n := range names("--name") {
				if !slices.Contains(want.packages, n) {
					fail("the catalog has no add-on %s", n)
				}
			}
		}
	case "context":
		for _, n := range names("--name") {
			if n != want.context {
				fail("context %s is not the Environment %s of the render", n, want.context)
			}
		}
	default:
		for _, kind := range names("--kind") {
			for _, n := range names("--name") {
				if kind == "Machine" || group == "machine" {
					continue
				}
				if !want.objects[kind+"/"+n] {
					fail("no %s/%s in the render", kind, n)
				}
			}
		}
	}
	for _, from := range names("--from") {
		if strings.HasPrefix(from, "labs/") {
			if _, err := os.Stat(filepath.Join("..", from)); err != nil {
				fail("--from %s does not exist", from)
			}
		}
	}
	return errs
}

func TestJourneyTargetsExistInTheRender(t *testing.T) {
	requireHelm(t)
	targets := map[string]target{}
	for _, name := range []string{"lab-rhel", "lab-sno", "lab-3-nodes-ceph"} {
		targets[name] = loadTarget(t, name)
	}
	for page, name := range journeys {
		t.Run(page, func(t *testing.T) {
			for _, c := range journeyPage(t, page) {
				for _, err := range checkTarget(c, targets[name]) {
					t.Errorf("%s: %v", c, err)
				}
			}
		})
	}
}

// A line that names an object the render lacks fails. Proves: REHEARSAL-8
func TestJourneyCheckRefusesInventedTargets(t *testing.T) {
	requireHelm(t)
	want := loadTarget(t, "lab-sno")
	for line, text := range map[string]string{
		"bootwright machine exec --name rhel-99 -- id":                                   "no Machine rhel-99",
		"bootwright cluster oc --name nowhere -- get nodes":                              "no cluster nowhere",
		"bootwright get --kind OpenShiftCluster --name sno2":                             "no OpenShiftCluster/sno2",
		"bootwright secret set --name no-such --from-file f":                             "no Secret no-such",
		"bootwright secret reveal --name machine-key --part password --output-file f":    "has no part password",
		"bootwright secret reveal --of OpenShiftCluster/sno --part token":                "produces no part token",
		"bootwright catalog artifact add --name missing.iso --from-file f":               "names the artifact missing.iso",
		"bootwright catalog addon show --name no-such":                                   "no add-on no-such",
		"bootwright context init --name other --from-dir d":                              "is not the Environment lab-sno",
		"bootwright machine cp --name sno-01 --from labs/lab-sno/checks --to /var/tmp/x": "does not exist",
	} {
		errs := checkTarget(command{"probe.md", 1, shellWords(line)}, want)
		if len(errs) == 0 || !strings.Contains(errs[0].Error(), text) {
			t.Errorf("%q: got %v, want an error with %q", line, errs, text)
		}
	}
}

var (
	checkScript = regexp.MustCompile(`lab-checks/([A-Za-z0-9._-]+\.sh)`)
	phases      = []string{"validate", "context init", "apply", "destroy --all", "context delete"}
)

// A runbook covers the whole journey, and every check script of its case is
// named by it. Proves: REHEARSAL-8
func TestRunbooksCoverTheJourney(t *testing.T) {
	for _, name := range caseNames(t) {
		page := filepath.Join(name, "runbook.md")
		commands := readCommands(t, page)
		var lines []string
		for _, c := range commands {
			lines = append(lines, strings.Join(c.words[1:], " "))
		}
		joined := "\n" + strings.Join(lines, "\n")
		for _, phase := range phases {
			if !strings.Contains(joined, "\n"+phase) {
				t.Errorf("%s has no %q step", page, phase)
			}
		}
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		named := map[string]bool{}
		for _, m := range checkScript.FindAllStringSubmatch(string(data), -1) {
			named[m[1]] = true
			if _, err := os.Stat(filepath.Join(name, "checks", m[1])); err != nil {
				t.Errorf("%s names the script %s, which the case lacks", page, m[1])
			}
		}
		scripts, _ := filepath.Glob(filepath.Join(name, "checks", "*.sh"))
		for _, script := range scripts {
			if !named[filepath.Base(script)] {
				t.Errorf("%s is named by no step of %s", script, page)
			}
		}
		if !strings.Contains(string(data), "## Needs a live run") {
			t.Errorf("%s does not say what needs a live run", page)
		}
	}
}
