package runbook

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
)

var small = Book{"functions.sh": functions, "README.md": []byte("start"), "take.json": []byte("{}"), "01-Machine-a.md": []byte("a page"),
	"01-Machine-a/1/deep/file": []byte("of the page")}

// tree gives what is below a folder. A folder ends with a stroke.
func tree(t *testing.T, folder string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(folder), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			files[name+"/"] = ""
		} else if err == nil {
			var data []byte
			data, err = os.ReadFile(filepath.Join(folder, name))
			files[name] = string(data)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Proves: RUNBOOK-24
func TestAnEmptyFolderGetsTheRunbook(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "new", "runbook")
	if err := errors.Join(small.Write(folder), os.Mkdir(folder+"-2", 0o700), small.Write(folder+"-2")); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"./": "", "01-Machine-a/": "", "01-Machine-a/1/": "", "01-Machine-a/1/deep/": ""}
	for name, data := range small {
		want[name] = string(data)
	}
	for _, folder := range []string{folder, folder + "-2"} {
		if got := tree(t, folder); !maps.Equal(got, want) {
			t.Errorf("got %q instead of %q", got, want)
		}
	}
}

// Proves: RUNBOOK-24
func TestAFolderWithSomethingStaysAsItIs(t *testing.T) {
	for name, fill := range map[string]func(at string) error{
		"an earlier runbook":          func(at string) error { return small.Write(at) },
		"a hidden file":               func(at string) error { return os.WriteFile(at+"/.notes", nil, 0o600) },
		"a folder":                    func(at string) error { return os.Mkdir(at+"/notes", 0o700) },
		"no folder":                   func(at string) error { return errors.Join(os.Remove(at), os.WriteFile(at, nil, 0o600)) },
		"a folder that takes no file": func(at string) error { return os.Chmod(at, 0o500) },
	} {
		t.Run(name, func(t *testing.T) {
			folder := filepath.Join(t.TempDir(), "runbook")
			if err := errors.Join(os.Mkdir(folder, 0o700), fill(folder)); err != nil {
				t.Fatal(err)
			}
			before := tree(t, filepath.Dir(folder))
			if err := small.Write(folder); fail.Code(err) != "runbook.folder" || !strings.Contains(err.Error(), folder) {
				t.Errorf("no refusal that names the place: %v", err)
			}
			if after := tree(t, filepath.Dir(folder)); !maps.Equal(before, after) {
				t.Errorf("a refusal changes something: %q instead of %q", after, before)
			}
		})
	}
}

// Also a text with braces is a value. The shell of the person would put another one in its place.
//
// Proves: RUNBOOK-37
func TestAValueWithTheNameOfAVariable(t *testing.T) {
	n := newNames()
	shown := n.mask("Bucket/a", nil, "spec", "A", in{"motd": "I am ${HOME}", "tags": []any{"${A_MOTD}", ""}})
	if want := (in{"motd": "${A_MOTD}", "tags": []any{"${A_TAGS_1}", ""}}); !reflect.DeepEqual(shown, want) || n.value("A_MOTD") != "I am ${HOME}" {
		t.Errorf("%v instead of %v", shown, want)
	}
}

// `begin` names the variables of the commands. `fill` finds those of the files, so each one there must be a variable of
// the runbook.
//
// Proves: RUNBOOK-29
func TestTheVariablesOfABlock(t *testing.T) {
	b := &book{names: newNames()}
	for _, name := range []string{"A_PORT", "A_HOST", "A_OTHER"} {
		b.add(variable{name: name, of: "Bucket/a", value: "x"})
	}
	b.add(variable{name: "LOGIN", of: "Secret/login", file: true, hidden: true})
	s := &step{Title: "Do it", Run: `tool "${A_HOST}" --login "${LOGIN_FILE}" < "$FILES/a"`, Files: map[string]string{"a": "${A_PORT} ${LOGIN} $HOME"}}
	if err := b.uses(s, "Bucket/a", maps.Clone(b.all)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.needs, []string{"A_HOST", "LOGIN_FILE"}) || !slices.Equal(s.inFiles, []string{"A_PORT", "LOGIN"}) {
		t.Errorf("the commands have %v, and the files %v", s.needs, s.inFiles)
	}
	s.unless = []string{"B_STARTED"}
	if got := s.block("01-x/1"); !strings.HasPrefix(got, "(\nset -e\nbegin A_HOST LOGIN_FILE\nunstarted B_STARTED\nfill 01-x/1 a\n\ntool ") {
		t.Error(got)
	}
	err := b.uses(&step{Title: "Do it", Files: map[string]string{"a": "${HOME}"}}, "Bucket/a", b.all)
	if err == nil || err.Code != "calls.no-result" || !strings.Contains(err.Message, "has a file with `${HOME}`") {
		t.Error("a file with a variable of the shell: ", err)
	}
}

// A page can have only work by hand. The last step gets a commit for it too.
//
// Proves: RUNBOOK-15, RUNBOOK-46
func TestAPageWithoutCommands(t *testing.T) {
	p := &page{steps: []*step{{Title: "Connect the cable"}}}
	if p.dated(); p.begun != "COMMIT" || p.steps[0].begun != "" {
		t.Errorf("the page has the commit %q, and its step keeps %q", p.begun, p.steps[0].begun)
	}
}

// A number of the input stays one in YAML. In a ConfigMap it is a text.
//
// Proves: RUNBOOK-7
func TestANumberInAFile(t *testing.T) {
	n := newNames()
	n.add(variable{name: "PORT", value: int64(443)})
	n.add(variable{name: "HOST", value: "443"})
	for name, want := range map[string]string{"values.yaml": "${PORT}", "inputs.yaml": "'${PORT}'"} {
		got := n.unquoted(n.unmarked("clusters/a/"+name, `port: "\x01${PORT}", host: "\x01${HOST}", url: "\x01https://${HOST}:${PORT}"`))
		if want := `port: ` + want + `, host: "${HOST}", url: "https://${HOST}:${PORT}"`; got != want {
			t.Errorf("%s: %s instead of %s", name, got, want)
		}
	}
}
