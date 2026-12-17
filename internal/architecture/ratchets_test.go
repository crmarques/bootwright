package architecture

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var (
	ratchetLower  = flag.Bool("ratchet-lower", false, "lower baseline maximums to the measured counts and drop zeros")
	ratchetRebase = flag.Bool("ratchet-rebase", false, "rewrite the whole baseline from the measured counts, which can raise a maximum")
)

const (
	baselineFile = "testdata/ratchet-baseline.txt"
	modulePath   = "github.com/crmarques/bootwright/"
)

// Shared files are measured per file and rule. A count may fall below its
// recorded maximum but never rise above it. A count below the maximum passes
// and logs a hint. Lower a maximum with -ratchet-lower. Raising one needs its
// own commit that names the reason and the trigger.
var sharedTrees = []string{
	"internal/engine", "internal/plan", "internal/cli", "internal/workspace", "internal/delivery",
}

// A providers file with one of these prefixes belongs to one product.
var productPrefixes = []string{
	"ceph_", "openshift", "kubevirt", "libvirt", "vsphere", "physical", "fdf", "install_agent",
}

// A ratchet rule counts one product-specific pattern per file. The scope of a
// rule is the shared files, plus the production files that extra selects.
// also holds the names that the specification gives for that extra scope.
type ratchetRule struct {
	name  string
	also  []string
	extra func(rel string) bool
	count func(c *ratchetCtx, f *ast.File) []int
}

type ratchetCtx struct {
	fset    *token.FileSet
	drivers map[string]bool
	addons  map[string]bool
}

func under(rel, dir string) bool { return strings.HasPrefix(rel, dir+"/") }

// The CLI row of the Package map, where a command admits what it reads.
var cliRow = []string{"cmd/bootwright", "internal/cli", "internal/desiredstate/inputfs", "internal/workspace/invokerfs"}

func outsideCLI(rel string) bool {
	dir := path.Dir(rel)
	return dir != "internal/desiredstate/blueprint" && !slices.Contains(cliRow, dir)
}

var ratchetRules = []ratchetRule{
	{name: "addon-name", count: countAddonNames, also: []string{"api/v1alpha1", "addons"}, extra: func(rel string) bool {
		return under(rel, "api/v1alpha1") || (strings.HasPrefix(rel, "addons/") && !strings.Contains(strings.TrimPrefix(rel, "addons/"), "/"))
	}},
	{name: "cluster-kind-literal", count: literalCount(func(s string) bool { return strings.Contains(s, "OpenShiftCluster/") })},
	{name: "gitops-engine-name", count: literalCount(func(s string) bool {
		s = strings.ToLower(s)
		return strings.Contains(s, "argoproj") || strings.Contains(s, "argocd")
	})},
	{name: "ibm-name", count: literalCount(func(s string) bool { return strings.Contains(strings.ToLower(s), "ibm") })},
	{name: "cpu-arch", count: countArch},
	{name: "tool-artifact", count: literalCount(toolArtifact)},
	{name: "etc-bootwright", count: literalCount(func(s string) bool { return strings.Contains(s, "/etc/bootwright") })},
	{name: "driver-assertion", count: countAssertions(driverTarget)},
	{name: "interface-probe", count: countAssertions(func(_ *ratchetCtx, e ast.Expr) bool {
		_, ok := e.(*ast.InterfaceType)
		return ok
	})},
	{name: "kind-prefix-test", count: countPrefixCalls(func(_ ast.Expr, lit string) bool { return kindPrefix.MatchString(lit) })},
	{name: "playbook-prefix", count: countPrefixCalls(func(subject ast.Expr, lit string) bool {
		name := strings.ToLower(exprName(subject))
		return (strings.Contains(name, "playbook") || strings.Contains(name, "book")) && bookPrefix.MatchString(lit)
	}), also: []string{"internal/runner"}, extra: func(rel string) bool { return under(rel, "internal/runner") }},
	{name: "addons-import", count: importCount(modulePath + "addons")},
	{name: "anaconda-import", count: importCount(modulePath + "internal/anaconda")},
	{name: "admission-call", count: countAdmissionCalls, also: []string{"CLI"}, extra: outsideCLI},
}

var (
	kindPrefix = regexp.MustCompile(`^[A-Z][A-Za-z]+/$`)
	bookPrefix = regexp.MustCompile(`^[a-z][a-z0-9_]*/[a-z0-9_]*$`)
	toolNames  = []string{"openshift-install", "openshift-clients", "oc", "kubectl", "virtctl", "helm", "kustomize", "cephadm"}
)

func toolArtifact(s string) bool {
	for _, seg := range strings.Split(s, "/") {
		for _, name := range toolNames {
			if seg == name || strings.HasPrefix(seg, name+"-") {
				return true
			}
		}
	}
	return false
}

func lines(c *ratchetCtx, nodes []ast.Node) []int {
	out := make([]int, len(nodes))
	for i, n := range nodes {
		out[i] = c.fset.Position(n.Pos()).Line
	}
	sort.Ints(out)
	return out
}

// stringLits returns the string literals that are values: not import paths or
// struct tags.
func stringLits(f *ast.File) (lits []*ast.BasicLit, values []string) {
	skip := map[*ast.BasicLit]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			skip[n.Path] = true
		case *ast.Field:
			if n.Tag != nil {
				skip[n.Tag] = true
			}
		case *ast.BasicLit:
			if n.Kind == token.STRING && !skip[n] {
				if v, err := strconv.Unquote(n.Value); err == nil {
					lits = append(lits, n)
					values = append(values, v)
				}
			}
		}
		return true
	})
	return lits, values
}

func literalCount(match func(string) bool) func(*ratchetCtx, *ast.File) []int {
	return func(c *ratchetCtx, f *ast.File) []int {
		var nodes []ast.Node
		lits, values := stringLits(f)
		for i, v := range values {
			if match(v) {
				nodes = append(nodes, lits[i])
			}
		}
		return lines(c, nodes)
	}
}

// countAddonNames counts a shipped add-on's name as a literal and any literal
// that an add-on name is compared with.
func countAddonNames(c *ratchetCtx, f *ast.File) []int {
	nodes := map[ast.Node]bool{}
	lits, values := stringLits(f)
	for i, v := range values {
		if c.addons[v] {
			nodes[lits[i]] = true
		}
	}
	isName := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Name" {
			return false
		}
		switch x := sel.X.(type) {
		case *ast.SelectorExpr:
			return x.Sel.Name == "Addon"
		case *ast.Ident:
			return x.Name == "Addon"
		}
		return false
	}
	literal := func(e ast.Expr) {
		if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			nodes[lit] = true
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				if isName(n.X) {
					literal(n.Y)
				}
				if isName(n.Y) {
					literal(n.X)
				}
			}
		case *ast.SwitchStmt:
			if n.Tag != nil && isName(n.Tag) {
				for _, s := range n.Body.List {
					for _, e := range s.(*ast.CaseClause).List {
						literal(e)
					}
				}
			}
		}
		return true
	})
	out := make([]ast.Node, 0, len(nodes))
	for n := range nodes {
		out = append(out, n)
	}
	return lines(c, out)
}

func countArch(c *ratchetCtx, f *ast.File) []int {
	var nodes []ast.Node
	lits, values := stringLits(f)
	for i, v := range values {
		if strings.Contains(v, "x86_64") || strings.Contains(v, "amd64") {
			nodes = append(nodes, lits[i])
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if n.Sel.Name == "GOARCH" {
				nodes = append(nodes, n)
			}
		case *ast.Ident:
			if n.Name == "GOARCH" {
				nodes = append(nodes, n)
			}
		}
		return true
	})
	return lines(c, nodes)
}

func importCount(prefix string) func(*ratchetCtx, *ast.File) []int {
	return func(c *ratchetCtx, f *ast.File) []int {
		var nodes []ast.Node
		for _, spec := range f.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				nodes = append(nodes, spec)
			}
		}
		return lines(c, nodes)
	}
}

// countAdmissionCalls counts the uses of blueprint.Resolve outside the CLI
// row (ARCHITECTURE-10).
func countAdmissionCalls(c *ratchetCtx, f *ast.File) []int {
	rel, err := filepath.Rel(repoFile("."), c.fset.Position(f.Pos()).Filename)
	if err != nil || !outsideCLI(filepath.ToSlash(rel)) {
		return nil
	}
	local := ""
	for _, spec := range f.Imports {
		if imported, _ := strconv.Unquote(spec.Path.Value); imported == modulePath+"internal/desiredstate/blueprint" {
			local = "blueprint"
			if spec.Name != nil {
				local = spec.Name.Name
			}
		}
	}
	var nodes []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Name == local && x.Sel.Name == "Resolve" {
				nodes = append(nodes, x)
			}
		case *ast.CallExpr:
			if id, ok := x.Fun.(*ast.Ident); ok && local == "." && id.Name == "Resolve" {
				nodes = append(nodes, x)
			}
		}
		return true
	})
	return lines(c, nodes)
}

func typeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return typeName(e.X)
	case *ast.ParenExpr:
		return typeName(e.X)
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

func exprName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		return exprName(e.Fun)
	}
	return ""
}

func driverTarget(c *ratchetCtx, e ast.Expr) bool { return c.drivers[typeName(e)] }

// countAssertions counts x.(T) and type-switch cases whose T matches.
func countAssertions(match func(*ratchetCtx, ast.Expr) bool) func(*ratchetCtx, *ast.File) []int {
	return func(c *ratchetCtx, f *ast.File) []int {
		var nodes []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.TypeAssertExpr:
				if n.Type != nil && match(c, n.Type) {
					nodes = append(nodes, n)
				}
			case *ast.TypeSwitchStmt:
				for _, s := range n.Body.List {
					for _, e := range s.(*ast.CaseClause).List {
						if match(c, e) {
							nodes = append(nodes, e)
						}
					}
				}
			}
			return true
		})
		return lines(c, nodes)
	}
}

func countPrefixCalls(match func(subject ast.Expr, lit string) bool) func(*ratchetCtx, *ast.File) []int {
	return func(c *ratchetCtx, f *ast.File) []int {
		var nodes []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HasPrefix" && sel.Sel.Name != "CutPrefix" && sel.Sel.Name != "TrimPrefix") {
				return true
			}
			if lit, ok := call.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if v, err := strconv.Unquote(lit.Value); err == nil && match(call.Args[0], v) {
					nodes = append(nodes, call)
				}
			}
			return true
		})
		return lines(c, nodes)
	}
}

func repoFile(rel string) string { return filepath.Join("../..", filepath.FromSlash(rel)) }

func productFile(name string) bool {
	for _, p := range productPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func goFiles(t *testing.T, dir string, recursive bool) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(repoFile(dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != repoFile(dir) && (!recursive || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			rel, _ := filepath.Rel(repoFile("."), path)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(dir, err)
	}
	return out
}

// sharedFiles lists the files every rule covers.
func sharedFiles(t *testing.T) []string {
	var out []string
	for _, tree := range sharedTrees {
		out = append(out, goFiles(t, tree, true)...)
	}
	for _, f := range goFiles(t, "internal/providers", false) {
		if !productFile(filepath.Base(f)) {
			out = append(out, f)
		}
	}
	return out
}

func parse(t *testing.T, fset *token.FileSet, rel string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(fset, repoFile(rel), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// driverTypes names every type with an Act method in the packages that hold
// drivers.
func driverTypes(t *testing.T, fset *token.FileSet) map[string]bool {
	out := map[string]bool{}
	for _, dir := range []string{"internal/providers", "internal/workspace", "internal/services"} {
		for _, rel := range goFiles(t, dir, false) {
			for _, decl := range parse(t, fset, rel).Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv != nil && fn.Name.Name == "Act" && len(fn.Recv.List) == 1 {
					out[typeName(fn.Recv.List[0].Type)] = true
				}
			}
		}
	}
	return out
}

func addonNames(t *testing.T) map[string]bool {
	paths, err := filepath.Glob(repoFile("addons/*/addon.yaml"))
	if err != nil || len(paths) == 0 {
		t.Fatal("no add-on packages found", err)
	}
	out := map[string]bool{}
	for _, p := range paths {
		out[filepath.Base(filepath.Dir(p))] = true
	}
	return out
}

type counted struct {
	rule, file string
}

type entry struct {
	max  int
	note string
}

func measure(t *testing.T) (map[counted][]int, map[counted]bool) {
	fset := token.NewFileSet()
	ctx := &ratchetCtx{fset: fset, drivers: driverTypes(t, fset), addons: addonNames(t)}
	shared := map[string]bool{}
	for _, f := range sharedFiles(t) {
		shared[f] = true
	}
	trees := map[string]bool{}
	for dir := range productionPackages(t) {
		for _, f := range goFiles(t, dir, false) {
			for _, r := range ratchetRules {
				if r.extra != nil && r.extra(f) {
					trees[f] = true
				}
			}
		}
	}
	parsed := map[string]*ast.File{}
	get := func(rel string) *ast.File {
		if parsed[rel] == nil {
			parsed[rel] = parse(t, fset, rel)
		}
		return parsed[rel]
	}
	got := map[counted][]int{}
	covered := map[counted]bool{}
	for _, r := range ratchetRules {
		files := map[string]bool{}
		for f := range shared {
			files[f] = true
		}
		if r.extra != nil {
			for f := range trees {
				if r.extra(f) {
					files[f] = true
				}
			}
		}
		for f := range files {
			covered[counted{r.name, f}] = true
			if hits := r.count(ctx, get(f)); len(hits) > 0 {
				got[counted{r.name, f}] = hits
			}
		}
	}
	return got, covered
}

func readBaseline(t *testing.T) map[counted]entry {
	data, err := os.ReadFile(baselineFile)
	if err != nil {
		t.Fatal(err)
	}
	out := map[counted]entry{}
	known := map[string]bool{}
	for _, r := range ratchetRules {
		known[r.name] = true
	}
	for n, line := range strings.Split(string(data), "\n") {
		body, note, _ := strings.Cut(line, "#")
		fields := strings.Fields(body)
		if len(fields) == 0 {
			continue
		}
		max, err := strconv.Atoi(fieldAt(fields, 2))
		if len(fields) != 3 || err != nil || max < 1 || !known[fields[0]] {
			t.Fatalf("%s:%d: want 'rule file maximum [# note]' with a known rule and a positive maximum", baselineFile, n+1)
		}
		key := counted{fields[0], fields[1]}
		if _, dup := out[key]; dup {
			t.Fatalf("%s:%d: duplicate %s %s", baselineFile, n+1, key.rule, key.file)
		}
		out[key] = entry{max, strings.TrimSpace(note)}
	}
	return out
}

func fieldAt(f []string, i int) string {
	if i < len(f) {
		return f[i]
	}
	return ""
}

func writeBaseline(t *testing.T, table map[counted]entry) {
	var keys []counted
	for k := range table {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].rule != keys[j].rule {
			return keys[i].rule < keys[j].rule
		}
		return keys[i].file < keys[j].file
	})
	var b strings.Builder
	b.WriteString("# Shrink-only ratchet baseline (ARCHITECTURE-15): rule, file, maximum count.\n")
	b.WriteString("# A file or rule that is not listed has the maximum 0. Lower numbers with\n")
	b.WriteString("#   ./scripts/go test ./internal/architecture -run Ratchet -ratchet-lower\n")
	b.WriteString("# Raising a number or adding a row needs its own commit that names the reason\n")
	b.WriteString("# and the trigger in the note.\n")
	prev := ""
	for _, k := range keys {
		if k.rule != prev {
			b.WriteString("\n")
			prev = k.rule
		}
		e := table[k]
		line := fmt.Sprintf("%-22s %-48s %3d", k.rule, k.file, e.max)
		if e.note != "" {
			line += "  # " + e.note
		}
		b.WriteString(line + "\n")
	}
	if err := os.WriteFile(baselineFile, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Proves: ARCHITECTURE-15.
// Product knowledge in shared files only shrinks.
func TestRatchets(t *testing.T) {
	got, covered := measure(t)
	base := readBaseline(t)

	if *ratchetRebase || *ratchetLower {
		next := map[counted]entry{}
		for k, hits := range got {
			old, listed := base[k]
			switch {
			case *ratchetRebase:
				next[k] = entry{len(hits), old.note}
			case listed && len(hits) <= old.max:
				next[k] = entry{len(hits), old.note}
			case listed:
				t.Errorf("%s %s: %d is above the maximum %d; -ratchet-lower never raises", k.rule, k.file, len(hits), old.max)
			default:
				t.Errorf("%s %s: %d with no baseline row; -ratchet-lower never adds", k.rule, k.file, len(hits))
			}
		}
		if !t.Failed() {
			writeBaseline(t, next)
		}
		return
	}

	var keys []counted
	for k := range got {
		keys = append(keys, k)
	}
	for k := range base {
		if _, ok := got[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].rule != keys[j].rule {
			return keys[i].rule < keys[j].rule
		}
		return keys[i].file < keys[j].file
	})
	for _, k := range keys {
		n, max := len(got[k]), base[k].max
		switch {
		case n > max:
			t.Errorf("%s: %s %d over the maximum %d at lines %v. Remove the product knowledge from the shared file or, with its own commit that names the reason and trigger, raise %s", k.file, k.rule, n, max, got[k], baselineFile)
		case n < max:
			if !covered[k] {
				t.Logf("hint: %s %s is out of scope or gone; drop its row from %s", k.rule, k.file, baselineFile)
				continue
			}
			t.Logf("hint: %s %s is %d, below the maximum %d; lower it with -ratchet-lower", k.rule, k.file, n, max)
		}
	}
}

// Every shared tree, product prefix and rule is named in the specification,
// and the specification names no rule that the test does not count.
func TestRatchetScopeIsSpecified(t *testing.T) {
	data, err := os.ReadFile(repoFile(architectureSpec))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, tree := range sharedTrees {
		if !strings.Contains(text, "`"+tree+"`") {
			t.Errorf("%s does not name the shared tree %s", architectureSpec, tree)
		}
	}
	for _, prefix := range productPrefixes {
		if !strings.Contains(text, "`"+prefix) {
			t.Errorf("%s does not name the product prefix %s", architectureSpec, prefix)
		}
	}
	listed := map[string][]string{}
	for _, cells := range specTable(t, "#### Ratchets") {
		if names := spans(cells[0]); len(names) == 1 && len(cells) == 3 {
			listed[names[0]] = spans(cells[2])
		}
	}
	for _, r := range ratchetRules {
		also, ok := listed[r.name]
		if !ok {
			t.Errorf("%s does not list the ratchet rule %s", architectureSpec, r.name)
		}
		if want := slices.Sorted(slices.Values(r.also)); ok && !slices.Equal(slices.Sorted(slices.Values(also)), want) {
			t.Errorf("%s: the rule %s also covers %v, and the test covers %v", architectureSpec, r.name, also, want)
		}
		delete(listed, r.name)
	}
	for name := range listed {
		t.Errorf("%s lists the ratchet rule %s, which no test counts", architectureSpec, name)
	}
	for _, row := range packageMap(t) {
		if row.name == "CLI" && !slices.Equal(slices.Sorted(slices.Values(row.entries)), slices.Sorted(slices.Values(cliRow))) {
			t.Errorf("%s: the CLI row holds %v, and admission-call leaves out %v", architectureSpec, row.entries, cliRow)
		}
	}
}
