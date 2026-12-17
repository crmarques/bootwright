package architecture

import (
	"errors"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	architectureSpec = "specs/architecture.md"
	hostRow          = "Host libraries"
)

var codeSpan = regexp.MustCompile("`([^`]+)`")

type mapRow struct {
	name    string
	entries []string
}

func specTable(t *testing.T, heading string) [][]string {
	t.Helper()
	data, err := os.ReadFile(repoFile(architectureSpec))
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	headings, tables, inside, inTable := 0, 0, false, false
	for _, line := range strings.Split(string(data), "\n") {
		row := strings.HasPrefix(line, "|")
		switch {
		case line == heading:
			headings++
			inside = true
		case inside && strings.HasPrefix(line, "#"):
			inside = false
		case inside && row:
			if !inTable {
				tables++
			}
			cells := strings.Split(strings.Trim(line, "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			rows = append(rows, cells)
		}
		inTable = inside && row
	}
	if headings != 1 || tables != 1 || len(rows) < 3 {
		t.Fatalf("%s: want the heading %q once with one table under it, got %d headings and %d tables", architectureSpec, heading, headings, tables)
	}
	return rows[2:]
}

func spans(cell string) []string {
	var out []string
	for _, m := range codeSpan.FindAllStringSubmatch(cell, -1) {
		out = append(out, m[1])
	}
	return out
}

func packageMap(t *testing.T) []mapRow {
	t.Helper()
	var rows []mapRow
	for _, cells := range specTable(t, "#### Package map") {
		if len(cells) < 2 || cells[0] == "" || len(spans(cells[1])) == 0 {
			t.Fatalf("%s: a Package map row needs a name and its packages, got %q", architectureSpec, cells)
		}
		rows = append(rows, mapRow{cells[0], spans(cells[1])})
	}
	return rows
}

// entryPattern turns a map entry into a match on a package path: <name> is
// one path element and a trailing /... also covers the packages below.
func entryPattern(entry string) *regexp.Regexp {
	base, deep := strings.CutSuffix(entry, "/...")
	parts := strings.Split(base, "/")
	for i, part := range parts {
		if part == "<name>" {
			parts[i] = "[^/]+"
		} else {
			parts[i] = regexp.QuoteMeta(part)
		}
	}
	expr := "^" + strings.Join(parts, "/")
	if deep {
		expr += "(/.+)?"
	}
	return regexp.MustCompile(expr + "$")
}

// productionPackages maps every directory of this module that holds a
// production Go file to the imports of those files, for every platform. It
// leaves out what the Go tool leaves out, nested modules, the build tools
// under scripts/tools and a local directory that it may not read.
func productionPackages(t *testing.T) map[string][]string {
	t.Helper()
	root := repoFile(".")
	out := map[string][]string{}
	every := build.Default
	every.UseAllFiles = true
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && errors.Is(err, fs.ErrPermission) {
				return filepath.SkipDir
			}
			return err
		}
		if !d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if rel != "." {
			name := d.Name()
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || rel == "scripts/tools" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
		}
		info, err := every.ImportDir(path, 0)
		var none *build.NoGoError
		switch {
		case errors.As(err, &none):
		case errors.Is(err, fs.ErrPermission):
			return filepath.SkipDir
		case err != nil:
			return err
		case len(info.GoFiles) > 0:
			out[rel] = info.Imports
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mapViolations(rows []mapRow, packages map[string][]string) []string {
	var out []string
	host := -1
	for i, row := range rows {
		if row.name == hostRow {
			host = i
		}
	}
	if host < 0 {
		return []string{"the Package map has no row " + hostRow}
	}
	rowOf := map[string]int{}
	used := map[string]bool{}
	for pkg := range packages {
		var found []string
		for i, row := range rows {
			for _, entry := range row.entries {
				if entryPattern(entry).MatchString(pkg) {
					found = append(found, row.name)
					rowOf[pkg] = i
					used[row.name+"\x00"+entry] = true
				}
			}
		}
		if len(found) != 1 {
			out = append(out, fmt.Sprintf("%s: want exactly one row of the Package map, got %v", pkg, found))
		}
	}
	for _, row := range rows {
		for _, entry := range row.entries {
			if !used[row.name+"\x00"+entry] {
				out = append(out, fmt.Sprintf("row %s names %s, which matches no production package", row.name, entry))
			}
		}
	}
	for pkg, imports := range packages {
		at, ok := rowOf[pkg]
		if !ok {
			continue
		}
		for _, imp := range imports {
			if at < host && (imp == "os/exec" || imp == "net/http" || strings.HasPrefix(imp, "net/http/")) {
				out = append(out, fmt.Sprintf("%s (%s) imports %s, which only %s and the rows below it may import", pkg, rows[at].name, imp, hostRow))
			}
			dep, local := strings.CutPrefix(imp, modulePath)
			if !local {
				continue
			}
			to, known := rowOf[dep]
			switch {
			case !known:
				out = append(out, fmt.Sprintf("%s (%s) imports %s, which is in no row", pkg, rows[at].name, dep))
			case to > at:
				out = append(out, fmt.Sprintf("%s (%s) imports %s (%s), a row below it", pkg, rows[at].name, dep, rows[to].name))
			}
		}
	}
	sort.Strings(out)
	return out
}

// Proves: ARCHITECTURE-11, ARCHITECTURE-18
func TestPackageMap(t *testing.T) {
	for _, violation := range mapViolations(packageMap(t), productionPackages(t)) {
		t.Errorf("%s: %s", architectureSpec, violation)
	}
}

// Proves: ARCHITECTURE-S10
func TestPackageMapRefusesALowerRowAndAnUnlistedPackage(t *testing.T) {
	rows := packageMap(t)
	packages := productionPackages(t)
	edited := map[string][]string{}
	for pkg, imports := range packages {
		edited[pkg] = imports
	}
	edited["internal/plan"] = append(append([]string{}, packages["internal/plan"]...), modulePath+"internal/workspace")
	edited["internal/engine"] = append(append([]string{}, packages["internal/engine"]...), "os/exec", "net/http/httputil")
	edited["internal/unlisted"] = nil
	got := strings.Join(mapViolations(rows, edited), "\n")
	for _, want := range []string{
		"internal/plan (Planner) imports internal/workspace (Context store), a row below it",
		"internal/engine (Step executor) imports os/exec",
		"internal/engine (Step executor) imports net/http/httputil",
		"internal/unlisted: want exactly one row of the Package map, got []",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want a violation %q, got:\n%s", want, got)
		}
	}
	stale := append(append([]mapRow{}, rows...), mapRow{"Gone", []string{"internal/gone"}})
	if got := strings.Join(mapViolations(stale, packages), "\n"); !strings.Contains(got, "row Gone names internal/gone, which matches no production package") {
		t.Errorf("want a stale entry reported, got:\n%s", got)
	}
}
