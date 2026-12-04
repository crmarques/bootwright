package architecture_test

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// lifecycleFixedTypes are the values a lifecycle invocation fixes before it
// decides: the command an engine serves and the facts a decision read once.
// Nothing writes through them after: a phase that needs another command
// builds a new engine, and only readStanding builds the facts.
var lifecycleFixedTypes = []string{"command", "facts"}

// lifecycleFixedMutators are the builtins and library calls that change
// their first argument in place.
var lifecycleFixedMutators = []string{"delete", "clear", "copy", "append",
	"slices.Sort", "slices.SortFunc", "slices.SortStableFunc", "slices.Reverse", "slices.Delete", "slices.DeleteFunc",
	"slices.Compact", "slices.CompactFunc", "slices.Insert", "slices.Replace", "maps.Copy", "maps.DeleteFunc"}

// lifecycleFixedWrites names each statement of one file that writes through a
// fixed value: an assignment, op-assignment, step or in-place call whose
// target's selector chain passes through a field named command or facts, or
// starts at a parameter or receiver, of a function or a function literal,
// typed command, facts or a pointer to either. A local bound to such a chain
// shares its maps and slices, so a write into one of its elements or an
// in-place call on it counts as a write through the fixed value.
func lifecycleFixedWrites(fileSet *token.FileSet, syntax *ast.File) []string {
	var writes []string
	for _, declaration := range syntax.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		fixed := map[string]string{}
		aliases := map[string]string{}
		lifecycleFixedParameters(fixed, function.Recv, function.Type.Params)
		written := func(target ast.Expr, inPlace bool) {
			through := lifecycleFixedThrough(target, fixed)
			if root, indexed := lifecycleFixedRoot(target); through == "" && aliases[root] != "" && (indexed || inPlace) {
				through = aliases[root]
			}
			if through != "" {
				writes = append(writes, fmt.Sprintf("%s writes the fixed %s", fileSet.Position(target.Pos()), through))
			}
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				lifecycleFixedParameters(fixed, node.Type.Params)
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					if node.Tok != token.DEFINE {
						written(target, false)
					}
				}
				if len(node.Lhs) == len(node.Rhs) {
					for i, value := range node.Rhs {
						if name, ok := node.Lhs[i].(*ast.Ident); ok {
							aliases[name.Name] = cmp.Or(lifecycleFixedThrough(value, fixed), aliases[lifecycleFixedOnly(value)])
						}
					}
				}
			case *ast.IncDecStmt:
				written(node.X, false)
			case *ast.CallExpr:
				if len(node.Args) != 0 && slices.Contains(lifecycleFixedMutators, lifecycleFixedCallee(node.Fun)) {
					written(node.Args[0], true)
				}
			}
			return true
		})
	}
	return writes
}

func lifecycleFixedThrough(target ast.Expr, fixed map[string]string) string {
	for target != nil {
		switch node := target.(type) {
		case *ast.SelectorExpr:
			if slices.Contains(lifecycleFixedTypes, node.Sel.Name) {
				return node.Sel.Name
			}
			target = node.X
		case *ast.IndexExpr:
			target = node.X
		case *ast.StarExpr:
			target = node.X
		case *ast.ParenExpr:
			target = node.X
		case *ast.Ident:
			return fixed[node.Name]
		default:
			return ""
		}
	}
	return ""
}

func lifecycleFixedParameters(fixed map[string]string, lists ...*ast.FieldList) {
	for _, list := range lists {
		if list == nil {
			continue
		}
		for _, field := range list.List {
			kind := field.Type
			if pointer, ok := kind.(*ast.StarExpr); ok {
				kind = pointer.X
			}
			if named, ok := kind.(*ast.Ident); ok && slices.Contains(lifecycleFixedTypes, named.Name) {
				for _, name := range field.Names {
					fixed[name.Name] = named.Name
				}
			}
		}
	}
}

func lifecycleFixedCallee(callee ast.Expr) string {
	switch node := callee.(type) {
	case *ast.Ident:
		return node.Name
	case *ast.SelectorExpr:
		if pkg, ok := node.X.(*ast.Ident); ok {
			return pkg.Name + "." + node.Sel.Name
		}
	}
	return ""
}

// lifecycleFixedRoot names the local a selector or index chain starts at and
// whether the chain indexes a map or slice on the way.
func lifecycleFixedRoot(target ast.Expr) (string, bool) {
	indexed := false
	for {
		switch node := target.(type) {
		case *ast.SelectorExpr:
			target = node.X
		case *ast.IndexExpr:
			indexed = true
			target = node.X
		case *ast.StarExpr:
			target = node.X
		case *ast.ParenExpr:
			target = node.X
		case *ast.Ident:
			return node.Name, indexed
		default:
			return "", indexed
		}
	}
}

// lifecycleFixedOnly names the local a plain chain starts at, for an alias
// bound to another alias.
func lifecycleFixedOnly(value ast.Expr) string {
	root, _ := lifecycleFixedRoot(value)
	return root
}

func TestLifecycleNeverWritesTheCommandOrTheFactsAfterFixingThem(t *testing.T) {
	fileSet := token.NewFileSet()
	for name, syntax := range lifecycleProductionFiles(t, fileSet) {
		for _, write := range lifecycleFixedWrites(fileSet, syntax) {
			t.Errorf("%s: %s", name, write)
		}
	}
}

func TestAPlantedWriteOfTheCommandOrTheFactsFails(t *testing.T) {
	const planted = `package lifecycle

func plant(s engine, d decider, read facts, asked command) {
	s.command.keepGoing = true
	s.command = command{}
	d.command.floor.clusters[0] = "c"
	read.held.finalizing = false
	read.states["a"] = "done"
	asked.keepGoing = true
	fixed := command{}
	fixed.keepGoing = true
	s.invocation = nil
	held := read.held
	held.additive = true
}
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "planted.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	writes := lifecycleFixedWrites(fileSet, syntax)
	if len(writes) != 6 || !strings.Contains(writes[0], "planted.go:4:2 writes the fixed command") || !strings.Contains(writes[3], "planted.go:7:2 writes the fixed facts") || !strings.Contains(writes[5], "planted.go:9:2 writes the fixed command") {
		t.Fatalf("the planted file holds 6 writes through a fixed value, the rule names %q", writes)
	}
}

func lifecycleProductionFiles(t *testing.T, fileSet *token.FileSet) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(lifecycleDirectory)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*ast.File{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		syntax, err := parser.ParseFile(fileSet, filepath.Join(lifecycleDirectory, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = syntax
	}
	return files
}

func TestAPlantedWriteThroughAnAliasOfTheCommandOrTheFactsFails(t *testing.T) {
	const planted = `package lifecycle

import "slices"

func plant(s engine, d decider, read facts) {
	methods := d.command.relaxing.methods
	methods["srv"] = "abandon"
	copied := s.command
	copied.relaxing.methods["srv"] = "abandon"
	clusters := d.command.floor.clusters
	clusters[0] = "other"
	slices.Sort(d.command.floor.clusters)
	delete(read.states, "provider")
	clear(read.attempts)
	states := read.states
	states["provider"] = "failed"
	set := func(c *command) { c.keepGoing = true }
	set(&s.command)
	held := read.held
	held.additive = true
	fresh := maps.Clone(read.states)
	fresh["provider"] = "failed"
}
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "planted.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	writes := lifecycleFixedWrites(fileSet, syntax)
	if len(writes) != 8 || !strings.Contains(writes[0], "planted.go:7:2 writes the fixed command") || !strings.Contains(writes[4], "planted.go:13:9 writes the fixed facts") || !strings.Contains(writes[7], "planted.go:17:28 writes the fixed command") {
		t.Fatalf("the planted file holds 8 writes through an alias, a builtin, an in-place call or a function literal, the rule names %q", writes)
	}
}
