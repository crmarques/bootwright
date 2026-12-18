package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// unmarkedProcesses names the functions that may start a process without the
// attempt's marker, each with the reason no effect attempt reaches it.
var unmarkedProcesses = map[string]string{
	"internal/cli/delegate.go:elevate":                      "the sudo probe runs before the elevated command dispatches anything",
	"internal/cli/delegate.go:superviseSudo":                "the elevated command is itself the dispatching process of its attempts",
	"internal/runner/enroll.go:closeEnrollmentSocket":       "a three-second control request on a detached context that starts no work",
	"internal/runner/ansible.go:run":                        "the adapter protocol starts the supervisor with adapterEnvironment, which carries the marker",
	"internal/toolpolicy/signertest/signertest.go:New":      "a test signer that no command runs",
	"internal/toolpolicy/signertest/signertest.go:gpg":      "a test signer that no command runs",
	"internal/toolpolicy/signertest/signertest.go:gpgInput": "a test signer that no command runs",
}

// Proves: SAFETY-60
func TestEveryProcessCarriesTheAttemptMarker(t *testing.T) {
	root := repoFile(".")
	used, checked := map[string]bool{}, 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if path == root {
				return nil
			}
			if _, nested := os.Stat(filepath.Join(path, "go.mod")); strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || rel == "scripts" || rel == "internal/nativeexec" || nested == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		execName, markName := importName(file, "os/exec"), importName(file, "github.com/crmarques/bootwright/internal/nativeexec")
		if execName == "" {
			return nil
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			started, marked := 0, 0
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				switch {
				case !ok:
				case pkg.Name == execName && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext"):
					started++
				case markName != "" && pkg.Name == markName && sel.Sel.Name == "Marked":
					marked++
				}
				return true
			})
			key := rel + ":" + fn.Name.Name
			if started == 0 {
				continue
			}
			if _, exempt := unmarkedProcesses[key]; exempt {
				used[key] = true
				continue
			}
			checked++
			if marked < started {
				t.Errorf("%s starts %d process(es) but marks %d with nativeexec.Marked, so a lost command would leave them unseen (SAFETY-60, SAFETY-61)", key, started, marked)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 15 {
		t.Fatalf("only %d functions that start a process were found; the walk missed the runner and its tools", checked)
	}
	for key := range unmarkedProcesses {
		if !used[key] {
			t.Errorf("unmarkedProcesses names %s, which starts no process", key)
		}
	}
}

func importName(file *ast.File, path string) string {
	for _, spec := range file.Imports {
		if value, err := strconv.Unquote(spec.Path.Value); err != nil || value != path {
			continue
		}
		if spec.Name != nil {
			return spec.Name.Name
		}
		return path[strings.LastIndex(path, "/")+1:]
	}
	return ""
}
