package architecture

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/specs"
)

var (
	uncodedLower  = flag.Bool("uncoded-lower", false, "lower the uncoded error baseline to the measured counts and drop zeros")
	uncodedRebase = flag.Bool("uncoded-rebase", false, "rewrite the uncoded error baseline from the measured counts, which can raise a maximum")
)

const uncodedBaseline = "testdata/uncoded-errors.txt"

// An error text without a listed code ends a command as cli.defect
// (OUTPUT-36). errors.New and fmt.Errorf with a literal text that starts with
// no listed code, and that wraps no other error, count per file. A count may
// fall but never rise.
func uncodedErrors(t *testing.T) map[string]int {
	listed := func(text string) bool {
		code, _, _ := strings.Cut(text, ":")
		row, err := specs.Explain(code)
		return err == nil && row.Code == code
	}
	counts := map[string]int{}
	for _, root := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(repoFile(root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(repoFile("."), path)
			rel = filepath.ToSlash(rel)
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				name := callName(call.Fun)
				if name != "errors.New" && name != "fmt.Errorf" {
					return true
				}
				text, ok := leading(call.Args[0])
				if !ok || name == "fmt.Errorf" && strings.Contains(text, "%w") || listed(text) {
					return true
				}
				counts[rel]++
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return counts
}

func readUncoded(t *testing.T) map[string]int {
	data, err := os.ReadFile(uncodedBaseline)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for n, line := range strings.Split(string(data), "\n") {
		body, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(body)
		if len(fields) == 0 {
			continue
		}
		max, err := strconv.Atoi(fieldAt(fields, 1))
		if len(fields) != 2 || err != nil || max < 1 {
			t.Fatalf("%s:%d: want 'file maximum' with a positive maximum", uncodedBaseline, n+1)
		}
		if _, dup := out[fields[0]]; dup {
			t.Fatalf("%s:%d: duplicate %s", uncodedBaseline, n+1, fields[0])
		}
		out[fields[0]] = max
	}
	return out
}

func writeUncoded(t *testing.T, counts map[string]int) {
	var b strings.Builder
	b.WriteString("# Shrink-only baseline (OUTPUT-36): file, maximum count of error texts\n")
	b.WriteString("# without a listed diagnostic code. A file that is not listed has the\n")
	b.WriteString("# maximum 0. Give a new error the code of a Diagnostics row. Lower numbers with\n")
	b.WriteString("#   ./scripts/go test ./internal/architecture -run Uncoded -uncoded-lower\n")
	b.WriteString("# Raising a number needs its own commit that names the reason.\n\n")
	for _, file := range slices.Sorted(func(yield func(string) bool) {
		for file := range counts {
			if !yield(file) {
				return
			}
		}
	}) {
		fmt.Fprintf(&b, "%-64s %4d\n", file, counts[file])
	}
	if err := os.WriteFile(uncodedBaseline, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Proves: OUTPUT-35, OUTPUT-36
func TestUncodedErrorTextsOnlyShrink(t *testing.T) {
	got := uncodedErrors(t)
	base := readUncoded(t)
	if *uncodedLower || *uncodedRebase {
		next := map[string]int{}
		for file, n := range got {
			if n > base[file] && !*uncodedRebase {
				t.Errorf("%s: %d is above the maximum %d; -uncoded-lower never raises", file, n, base[file])
			}
			next[file] = n
		}
		if !t.Failed() {
			writeUncoded(t, next)
		}
		return
	}
	files := slices.Sorted(func(yield func(string) bool) {
		seen := map[string]bool{}
		for _, m := range []map[string]int{got, base} {
			for file := range m {
				if !seen[file] {
					seen[file] = true
					if !yield(file) {
						return
					}
				}
			}
		}
	})
	for _, file := range files {
		switch n, max := got[file], base[file]; {
		case n > max:
			t.Errorf("%s: %d error texts without a listed code, above the maximum %d of %s. Start the new text with the code of a Diagnostics row, or carry a typed code", file, n, max, uncodedBaseline)
		case n < max:
			t.Logf("hint: %s has %d, below the maximum %d; lower it with -uncoded-lower", file, n, max)
		}
	}
}
