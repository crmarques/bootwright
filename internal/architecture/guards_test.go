package architecture

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	guardColumn  = 3
	guardHeading = "#### Extension points"
)

var (
	goTest      = regexp.MustCompile(`(?m)^func (Test\w+)\(`)
	pythonLine  = regexp.MustCompile(`(?m)^(?:class (\w+)|([ \t]*)def (test_\w+)\()`)
	goGuard     = regexp.MustCompile(`^Test\w+\*?$`)
	pythonGuard = regexp.MustCompile(`^(?:\w+\.)?test_\w+$`)
)

// testNames lists every Go test by name, and every Python test as
// Class.test_name or, at module level, test_name.
func testNames(t *testing.T) (goTests, pythonTests map[string]bool) {
	t.Helper()
	root := repoFile(".")
	goTests, pythonTests = map[string]bool{}, map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			if _, nested := os.Stat(filepath.Join(path, "go.mod")); strings.HasPrefix(d.Name(), ".") || nested == nil {
				return filepath.SkipDir
			}
			return nil
		}
		python := strings.HasSuffix(path, ".py") && strings.HasPrefix(d.Name(), "test_")
		if !python && !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !python {
			for _, m := range goTest.FindAllSubmatch(data, -1) {
				goTests[string(m[1])] = true
			}
			return nil
		}
		class := ""
		for _, m := range pythonLine.FindAllSubmatch(data, -1) {
			switch {
			case len(m[1]) > 0:
				class = string(m[1])
			case len(m[2]) == 0:
				class = ""
				pythonTests[string(m[3])] = true
			case class != "":
				pythonTests[class+"."+string(m[3])] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return goTests, pythonTests
}

func TestExtensionGuardsExist(t *testing.T) {
	goTests, pythonTests := testNames(t)
	for _, cells := range specTable(t, guardHeading) {
		if len(cells) <= guardColumn {
			t.Fatalf("%s: a row of Extension points has no guard: %q", architectureSpec, cells)
		}
		named := 0
		for _, guard := range spans(cells[guardColumn]) {
			switch {
			case goGuard.MatchString(guard):
				prefix, family := strings.CutSuffix(guard, "*")
				found := goTests[prefix]
				for name := range goTests {
					found = found || family && strings.HasPrefix(name, prefix)
				}
				if !found {
					t.Errorf("%s: the guard %s of %q names no Go test", architectureSpec, guard, cells[0])
				}
				named++
			case pythonGuard.MatchString(guard):
				if !pythonTests[guard] {
					t.Errorf("%s: the guard %s of %q names no Python test", architectureSpec, guard, cells[0])
				}
				named++
			}
		}
		if named == 0 {
			t.Errorf("%s: the guard of %q names no test", architectureSpec, cells[0])
		}
	}
}
