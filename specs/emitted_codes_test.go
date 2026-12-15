package specs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A diagnostic code is area.situation, alone or at the start of an error
// string, before ": " or " ".
var codeShape = regexp.MustCompile(`^([a-z][a-z0-9]*)\.([a-z][a-z0-9]*(?:-[a-z0-9]+)*)(?::\s|\s|$)`)

// An error string that starts with a code: "area.code: ..." or "area.code ...".
// It counts for an area that no spec owns yet.
var errorStart = regexp.MustCompile(`^[a-z][a-z0-9]*\.[a-z][a-z0-9]*(?:-[a-z0-9]+)*(?::\s|\s)\S`)

// A call that builds a failure gives the code as its first argument.
var failureCall = regexp.MustCompile(`(?i)failure|refus|diagnostic`)

// Field path roots that start validation messages ("spec.dns must ...") and
// are no diagnostic area. Each entry needs a reason.
var fieldRoots = map[string]string{
	"spec":     "a field path of a kind in a validation message",
	"metadata": "a field path of a kind in a validation message",
	"k8s":      "the k8s block of an Addon in a validation message",
	"vlan":     "an NMState field path in a kickstart message",
}

// Codes that never reach an operator: the code is internal to one package, or
// is rewritten before output. Each entry needs a reason.
var internalCodes = map[string]string{
	"yaml.syntax":           "rewritten to input.invalid by internal/desiredstate/blueprint/resolve.go",
	"secrets.missing":       "an error value that steps match with errors.Is and turn into a wait for a generated Secret; secrets.value-missing is the operator's code",
	"access.target":         "diagnostics.UnknownNames has no production caller; the spec code access.target-not-found covers the refusal when it is wired",
	"cli.unknown-context":   "a message-table entry that no command emits; CLI-35 gives cli.no-context for an unknown context",
	"state.unknown-context": "a message-table entry that no command emits; CLI-35 gives cli.no-context for an unknown context",
}

func TestEveryEmittedCodeHasADiagnosticsRow(t *testing.T) {
	rows, err := load()
	if err != nil {
		t.Fatal(err)
	}
	areas := map[string]bool{}
	for code := range rows {
		areas[strings.SplitN(code, ".", 2)[0]] = true
	}
	stems, err := fs.Glob(documents, "*/*.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range stems {
		areas[strings.TrimSuffix(filepath.Base(path), ".md")] = true
	}
	root := ".."
	found := map[string][]string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "examples" || name == "addons" || name == "ansible") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		record := func(lit *ast.BasicLit, asCode bool) {
			if lit.Kind != token.STRING {
				return
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				return
			}
			match := codeShape.FindStringSubmatch(text)
			if match == nil || (!asCode && !areas[match[1]] && (!errorStart.MatchString(text) || fieldRoots[match[1]] != "")) {
				return
			}
			code := match[1] + "." + match[2]
			found[code] = append(found[code], path)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				record(n, false)
			case *ast.KeyValueExpr:
				if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Code" {
					if lit, ok := n.Value.(*ast.BasicLit); ok {
						record(lit, true)
					}
				}
			case *ast.CallExpr:
				callee := ""
				switch fn := n.Fun.(type) {
				case *ast.Ident:
					callee = fn.Name
				case *ast.SelectorExpr:
					callee = fn.Sel.Name
				}
				if lit, ok := firstArgument(n).(*ast.BasicLit); ok && failureCall.MatchString(callee) {
					record(lit, true)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for code, files := range found {
		if _, ok := rows[code]; ok {
			continue
		}
		if _, ok := internalCodes[code]; ok {
			continue
		}
		slices.Sort(files)
		missing = append(missing, code+" ("+strings.Join(slices.Compact(files), ", ")+")")
	}
	slices.Sort(missing)
	for _, line := range missing {
		t.Errorf("emitted code without a Diagnostics row: %s", line)
	}
	for root := range fieldRoots {
		if areas[root] {
			t.Errorf("%s is a diagnostic area, so it is no field root", root)
		}
	}
	for code := range internalCodes {
		if _, ok := rows[code]; ok {
			t.Errorf("%s has a Diagnostics row, so it is no internal code", code)
		}
	}
}

func firstArgument(call *ast.CallExpr) ast.Expr {
	if len(call.Args) == 0 {
		return nil
	}
	return call.Args[0]
}
