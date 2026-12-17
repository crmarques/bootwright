package gitexec

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The only production Git execs. Adding one is a reviewed change to this list.
var sites = []string{
	"internal/workspace/git.go:gitCommand",
	"internal/workspace/invokerfs/output.go:checkoutCommand",
	"internal/workspace/publication.go:transferCommand",
}

var execCalls = []string{"Command", "CommandContext", "LookPath", "StartProcess", "Exec"}

func TestGitExecsUseTheHardenedBase(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var found []string
	for _, top := range []string{"addons", "ansible", "api", "cmd", "internal", "scripts", "specs"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, file)
			found = append(found, check(t, file, filepath.ToSlash(rel))...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(found)
	found = slices.Compact(found)
	if !slices.Equal(found, sites) {
		t.Errorf("Git exec sites are %q, want %q", found, sites)
	}
}

func check(t *testing.T, file, rel string) []string {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	visit := func(fn string) func(ast.Node) bool {
		return func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if value, _ := strconv.Unquote(n.Value); value == Path && rel != "internal/workspace/gitexec/gitexec.go" {
					t.Errorf("%s: %s names %s outside gitexec", rel, fn, Path)
				}
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok && x.Name == "gitexec" {
					found = append(found, rel+":"+fn)
				}
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains(execCalls, sel.Sel.Name) {
					for _, arg := range n.Args {
						if isGit(arg) {
							t.Errorf("%s: %s executes Git without gitexec", rel, fn)
						}
					}
				}
			case *ast.KeyValueExpr:
				if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Path" && isGit(n.Value) {
					t.Errorf("%s: %s executes Git without gitexec", rel, fn)
				}
			}
			return true
		}
	}
	for _, decl := range parsed.Decls {
		name := ""
		if fn, ok := decl.(*ast.FuncDecl); ok {
			name = fn.Name.Name
		}
		ast.Inspect(decl, visit(name))
	}
	return found
}

func isGit(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	value, _ := strconv.Unquote(lit.Value)
	return path.Base(value) == "git"
}

func TestHardenedBase(t *testing.T) {
	args, env := Hardened("/home", "/home/config")
	if !slices.Equal(args, []string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null"}) ||
		!slices.Equal(env, []string{"PATH=/usr/bin:/bin", "HOME=/home", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/home/config", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}) {
		t.Errorf("args %q env %q", args, env)
	}
	if len(args) != cap(args) || len(env) != cap(env) {
		t.Error("a caller's append must not share the base's backing array")
	}
}
