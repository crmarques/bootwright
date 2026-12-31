package runbook

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"go.yaml.in/yaml/v3"
)

// Each shipped example gives a whole runbook: a page for each unit, blocks that bash can read, links that lead somewhere,
// and values only on the start page. The real modules write these pages. Their own tests follow them. For the content of
// the add-ons, the blocks run here.
//
// Proves: RUNBOOK-5, RUNBOOK-7, RUNBOOK-9, RUNBOOK-37
func TestTheShippedExamples(t *testing.T) {
	examples, err := os.ReadDir("../../examples")
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range examples {
		t.Run(one.Name(), func(t *testing.T) {
			t.Parallel()
			example, _ := filepath.Abs("../../examples/" + one.Name())
			files := os.DirFS(example)
			set, err := definition.Load(bootwright.Files, files)
			if err != nil {
				t.Fatal(err)
			}
			model, err := input.Load(files, set, plan.Order)
			if err != nil {
				t.Fatal(err)
			}
			unpacked, err := call.Unpack(bootwright.Files, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			b, all, err := follow(t.Context(), Input{Context: "demo", ID: "0123456789abcdef", Repository: example, Commit: strings.Repeat("c0ffee", 7)[:40],
				Files: files, Model: model, Calls: &call.Place{Files: unpacked, Private: t.TempDir(), Large: t.TempDir()}, Services: "/srv/services"})
			if err != nil {
				t.Fatal(err)
			}
			book, err := b.write(all)
			if err != nil {
				t.Fatal(err)
			}
			b.sameContent(t, all, book)
			units, err := plan.Make(model, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			pages := slices.DeleteFunc(slices.Sorted(maps.Keys(book)), func(name string) bool { return !isPage.MatchString(name) })
			if len(pages) != len(units.Units) {
				t.Errorf("%d pages for %d units", len(pages), len(units.Units))
			}
			for _, name := range append(pages, "README.md") {
				book.readable(t, name)
			}
			for name, page := range book { // a person must see what is missing, and `kubectl wait` does not say it
				if checks := bytes.Count(page, []byte("wait --timeout 0")); checks > 0 && !bytes.Contains(page, []byte(" needs ")) {
					t.Errorf("%s waits, and does not say for what", name)
				}
			}
			for name := range book { // the folder of an engine has a text about itself, which is no YAML
				if folder, _ := path.Split(name); strings.Contains(folder, "/files/clusters/") && strings.HasSuffix(name, ".yaml") && !bytes.HasPrefix(book[folder+"README.md"], []byte("# Applications of `")) {
					t.Errorf("%s has the text %q beside it", name, book[folder+"README.md"])
				}
			}
			for _, p := range all {
				p.startsOnce(t)
			}
			if start := string(book["README.md"]); !strings.Contains(start, "check out the one of this\nrunbook with `git checkout \"$COMMIT\"`") ||
				!strings.Contains(start, "were followed only on virtual machines") {
				t.Error("the last step does not name the commit that it needs, or the start page does not say on what it was followed")
			}
			if added := isAdded.Find(book["README.md"]); !bytes.Contains(added, []byte("`podman`")) || bytes.Contains(added, []byte("`jq`")) {
				t.Errorf("the start page does not say which programs `controller install` brings: %q", added)
			}
			for _, name := range []string{"helm", "kubectl"} {
				needed := bytes.Contains(book["README.md"], []byte("`"+name+"`, `")) || bytes.Contains(book["README.md"], []byte("`"+name+"`."))
				if got := bytes.Contains(book["README.md"], []byte(fromProject[name].address)); got != needed {
					t.Errorf("%s: needed %v, and the start page says where it comes from: %v", name, needed, got)
				}
			}
			for _, found := range isValue.FindAllSubmatch(book["README.md"], -1) {
				text := string(found[2])
				if strings.Trim(text, "abcdefghijklmnopqrstuvwxyz-") == "" || slices.ContainsFunc(model.Objects(), func(o *input.Object) bool { return o.Name == text }) {
					continue // it can also be a word of a text, a key or the name of an object
				}
				for name, data := range book {
					if name != "README.md" && bytes.Contains(data, found[2]) {
						t.Errorf("%s has the value of %s: %s", name, found[1], found[2])
					}
				}
			}
		})
	}
}

var (
	isPage  = regexp.MustCompile(`^[0-9]+-[A-Z][^/]*\.md$`)
	isValue = regexp.MustCompile(`(?m)^value (\w+) '?([^' ]{8,})'?(?:  #.*)?$`)
	isAdded = regexp.MustCompile("Of these, `bootwright controller install` installs [^.]*")
	isLink  = regexp.MustCompile(`\]\(([^)#]+)[^)]*\)`)
	isBlock = regexp.MustCompile("(?ms)^```sh\n(.*?)^```$")
	isAlone = regexp.MustCompile(`(?m)^grep -qxF -- '(.*)' <<< "\$\{(\w+)\}"`)
	isOwn   = regexp.MustCompile(`(?m)(?:^|[|;&(]) *bootwright ([a-z]+)`) // a call, and not the word in a message
)

// startsOnce looks for a block that could lead to a second start of an installer.
//
// Proves: RUNBOOK-14
func (p *page) startsOnce(t *testing.T) {
	first, last := -1, -1
	for i, s := range p.steps {
		if strings.HasPrefix(s.Title, "Make a private folder") {
			first = i
		}
		if len(s.Makes) == 1 && strings.HasSuffix(s.Makes[0], "_STARTED") {
			last = i
		}
	}
	if (first < 0) != (last < 0) || last >= 0 && first > last {
		t.Errorf("%s: the folder for the medium is in block %d, and the last start in block %d", p.name(), first+1, last+1)
	}
	for i := max(first, 0); i <= last; i++ {
		if s := p.steps[i]; len(s.unless) == 0 && !strings.Contains(s.Run, "\n  unstarted "+s.Makes[0]+"\n") {
			t.Errorf("%s: block %d does not see that an installer was started before", p.name(), i+1)
		}
	}
}

// readable looks at the blocks and the links of a page.
func (b Book) readable(t *testing.T, name string) {
	t.Helper()
	var blocks []byte
	for _, found := range isBlock.FindAllSubmatch(b[name], -1) {
		blocks = append(blocks, found[1]...)
	}
	check := exec.Command("bash", "-n")
	check.Stdin = bytes.NewReader(blocks)
	if said, err := check.CombinedOutput(); err != nil || len(blocks) == 0 {
		t.Errorf("bash cannot read %s: %v\n%s", name, err, said)
	}
	for _, found := range isOwn.FindAllSubmatch(blocks, -1) {
		if own := string(found[1]); own != "secret" && own != "context" && own != "runbook" {
			t.Errorf("%s calls `bootwright %s`", name, own)
		}
	}
	for _, found := range isLink.FindAllSubmatch(isBlock.ReplaceAll(b[name], nil), -1) {
		to := string(found[1])
		if !strings.Contains(to, "://") && b[to] == nil && !slices.ContainsFunc(slices.Collect(maps.Keys(b)), func(one string) bool { return strings.HasPrefix(one, path.Clean(to)+"/") }) {
			t.Errorf("%s has a link to %s, and nothing is there", name, to)
		}
	}
}

// sameContent runs the blocks that render the content of an add-on until the renderer would begin. Then there must be the
// files that `apply` renders. A value that a page makes is a text with everything that YAML and the shell could take wrong.
func (b *book) sameContent(t *testing.T, pages []*page, book Book) {
	t.Helper()
	folder, state, out := t.TempDir(), t.TempDir(), t.TempDir()
	values, made := state+"/runbook/demo-0123456789abcdef/values/", map[string]string{}
	if err := errors.Join(book.Write(folder), os.MkdirAll(values, 0o700)); err != nil {
		t.Fatal(err)
	}
	alone := map[string]string{} // what an earlier block proved
	for _, p := range pages {
		for _, s := range p.steps {
			for _, found := range isAlone.FindAllStringSubmatch(s.Run, -1) {
				alone[found[2]] += found[1] + "\n"
			}
		}
	}
	for name, v := range b.all {
		if v.value == nil {
			made[name] = fmt.Sprintf("%s: \"a\" \\ 'b' # c\nand ${A} `d` {e: [f]} %%", name)
			if strings.HasSuffix(name, "_ALONE") {
				made[name] = alone[name]
			}
			if err := os.WriteFile(values+name, []byte(made[name]), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	real := func(value any) any {
		return replaced(b.real(value), func(one any) any {
			if text, ok := one.(string); ok {
				return inText.ReplaceAllStringFunc(text, func(name string) string { return made[bare(name)] })
			}
			return one
		})
	}
	start := string(isBlock.FindSubmatch(book["README.md"])[1])
	blocks := strings.Replace(strings.TrimSuffix(start, "\nready\n"), "source ./functions.sh\n", "source "+folder+`/functions.sh
secret() { printf -v "$1_FILE" %s "$PRIVATE/$1"; runbook_secret[$1]="cat '$VALUES$1'"; }
later() { secret "$1"; }
optional() { secret "$1"; }
content() { mkdir -p -- "$2"; cp -r -- "$REPOSITORY/$1/." "$2"; }
kubectl() { cp -r -- "$FILES" "$OUT/$STEP"; }
chart() { kubectl; }
apply() { exit 0; }
`, 1)
	wanted := map[string]map[string][]byte{}
	for _, p := range pages {
		if p.unit.Run == nil {
			continue
		}
		run := p.hand.Run(p.unit.Run)
		run.Values, run.Facts = real(run.Values).(in), real(run.Facts).(in)
		for _, s := range run.Addon.Flow {
			if s.K8s == nil || s.K8s.Source == "repository" {
				continue
			}
			files, err := run.Files(s, func(from definition.PlacedSecret) (map[string][]byte, error) {
				parts := map[string][]byte{}
				for name, value := range p.hand.Secret(from) {
					parts[name] = []byte(real(string(value)).(string))
				}
				return parts, nil
			})
			at := slices.IndexFunc(p.steps, func(one *step) bool { return one.Title == "Apply `"+s.Name+"`" })
			if err != nil || at < 0 {
				t.Fatalf("%s, the step %s: %v", p.name(), s.Name, err)
			}
			name := p.name() + "-" + s.Name
			wanted[name] = files
			blocks += "\nSTEP='" + name + "'\n" + p.steps[at].block(fmt.Sprintf("%s/%d", p.name(), at+1))
		}
	}
	cmd := exec.Command("bash", "--norc", "--noprofile")
	cmd.Stdin, cmd.Env = strings.NewReader(blocks), append(os.Environ(), "OUT="+out, "VALUES="+values, "XDG_STATE_HOME="+state, "XDG_RUNTIME_DIR="+t.TempDir())
	said, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, said)
	}
	for name, files := range wanted {
		found := map[string][]byte{}
		_ = fs.WalkDir(os.DirFS(out+"/"+name), ".", func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && !strings.HasPrefix(path, ".") && path != "objects.yaml" {
				found[path], err = os.ReadFile(out + "/" + name + "/" + path)
			}
			return err
		})
		if has, want := slices.Sorted(maps.Keys(found)), slices.Sorted(maps.Keys(files)); !slices.Equal(has, want) {
			t.Errorf("%s: `apply` renders %v, and the page %v\n%s", name, want, has, said)
		}
		for path, data := range files {
			var has, want any
			if bytes.Equal(data, found[path]) {
				continue
			}
			if err := errors.Join(yaml.Unmarshal(found[path], &has), yaml.Unmarshal(data, &want)); err != nil || !reflect.DeepEqual(has, want) {
				t.Errorf("%s: `apply` has %s with\n%s\nand the page\n%s\n%v", name, path, data, found[path], err)
			}
		}
	}
}

// Proves: RUNBOOK-9
func TestTheProgramsOfThePagesAreThoseOfTheBuild(t *testing.T) {
	pins, err := os.ReadFile("../../scripts/tools/helm/go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for name, module := range map[string]string{"helm": "helm.sh/helm/v3 v", "kubectl": "k8s.io/kubectl v0"} {
		_, rest, _ := strings.Cut(string(pins), "\t"+module)
		version, _, _ := strings.Cut(rest, " ")
		if name == "kubectl" {
			version = "1" + version // the library 0.x belongs to the program 1.x
		}
		if version == "" || !strings.Contains(fromProject[name].address, "v"+version+"/") && !strings.Contains(fromProject[name].address, "v"+version+"-") {
			t.Errorf("%s: the build has %q, and the start page gets %s. Correct the address and the checksum.", name, version, fromProject[name].address)
		}
	}
}

// Proves: RUNBOOK-9
func TestTheBlockThatGetsPrograms(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"bash", "mktemp", "mv", "rm"} {
		file, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(file, filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	const around = `begin() { :; }
finally() { trap "rm -rf -- '$folder'" EXIT; }
curl() { echo x > "$folder/file"; local last=${*: -1}; echo "gets ${last##*/}"; }
sha256sum() { local sum; read -r sum; [ "$SUM" != "${sum%% *}" ]; }
tar() { echo x > "$folder/helm"; }
sudo() { echo "installs ${*: -1}"; }
`
	helm := "gets helm-v3.19.4-linux-amd64.tar.gz\ninstalls /usr/local/bin/helm\n"
	kubectl := "gets kubectl\ninstalls /usr/local/bin/kubectl\n"
	for _, one := range []struct{ there, wrong, want string }{
		{"", "", helm + kubectl},
		{"kubectl", "", helm},
		{"helm", "", kubectl},
		{"", fromProject["helm"].sum, "gets helm-v3.19.4-linux-amd64.tar.gz\n"},
		{"", fromProject["kubectl"].sum, helm + "gets kubectl\n"},
	} {
		if one.there != "" {
			if err := os.WriteFile(filepath.Join(folder, one.there), []byte("#!/bin/bash\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		run := exec.Command(filepath.Join(folder, "bash"), "-c", around+fetches([]string{"helm", "kubectl"}))
		run.Env = []string{"PATH=" + folder, "SUM=" + one.wrong}
		out, err := run.Output()
		if string(out) != one.want || (err != nil) != (one.wrong != "") {
			t.Errorf("there is %q, and the wrong sum is %q: %v\n%s", one.there, one.wrong, err, out)
		}
		os.Remove(filepath.Join(folder, one.there))
	}
}
