package architecture_test

import (
	"go/ast"
	"go/build"
	"go/constant"
	"go/importer"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

const blockStateType = foldPackage

var blockStateEmptyAllowed = map[string]bool{
	"internal/reconciliation/stage.go:Of":                    true,
	"internal/reconciliation/lifecycle/scheduler.go:durable": true,
	"internal/reconciliation/lifecycle/scheduler.go:reread":  true,
}

func TestABlockStateIsReadOnlyThroughOf(t *testing.T) {
	tree, err := newSourceTree(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, found := range blockStateEmptyComparisons(t, tree) {
		t.Error(found)
	}
}

func TestBlockStateGuardFindsPlantedComparisons(t *testing.T) {
	module := fstest.MapFS{
		"go.mod": {Data: []byte("module example.com/fixture\n\ngo 1.26\n")},
		"internal/reconciliation/state.go": {Data: []byte(`package reconciliation

type BlockState string

type BlockStates map[string]BlockState
`)},
		"internal/reconciliation/stage.go": {Data: []byte(`package reconciliation

func (s BlockStates) Of(id string) BlockState {
	if state, ok := s[id]; ok && state != "" {
		return state
	}
	return "pending"
}

func other(state BlockState) bool { return state == "" }
`)},
		"internal/reconciliation/lifecycle/readers.go": {Data: []byte(`package lifecycle

import "example.com/fixture/internal/reconciliation"

type record struct{ State reconciliation.BlockState }

func raw(states reconciliation.BlockStates, id string) reconciliation.BlockState {
	state := states[id]
	if state == "" {
		state = "pending"
	}
	return state
}

func negated(r record) bool { return r.State != "" }

func switched(state reconciliation.BlockState) int {
	switch state {
	case "":
		return 1
	case "done":
		return 2
	}
	return 0
}

func text(name string) bool { return name == "" }

func unrelated(states reconciliation.BlockStates, id string) bool { return states[id] == "done" }

func recorded(r record) reconciliation.BlockState { return "" }
`)},
		"internal/reconciliation/lifecycle/scheduler.go": {Data: []byte(`package lifecycle

import "example.com/fixture/internal/reconciliation"

func durable(r reconciliation.BlockState) bool { return r == "" }

func other(r reconciliation.BlockState) bool { return r == "" }
`)},
		"internal/reconciliation/lifecycle/readers_test.go": {Data: []byte(`package lifecycle

import "example.com/fixture/internal/reconciliation"

func tested(state reconciliation.BlockState) bool { return state == "" }
`)},
	}
	want := []string{
		"internal/reconciliation/lifecycle/readers.go:15",
		"internal/reconciliation/lifecycle/readers.go:19",
		"internal/reconciliation/lifecycle/readers.go:9",
		"internal/reconciliation/lifecycle/scheduler.go:7",
		"internal/reconciliation/stage.go:10",
	}
	var got []string
	for _, found := range blockStateEmptyComparisons(t, module) {
		got = append(got, strings.SplitN(found, ":", 3)[0]+":"+strings.SplitN(found, ":", 3)[1])
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the guard found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func blockStateEmptyComparisons(t *testing.T, module fs.FS) []string {
	t.Helper()
	modulePath := moduleDeclaration(t, module)
	platform := build.Default
	platform.GOOS, platform.GOARCH, platform.CgoEnabled = "linux", "amd64", false
	loader := newRequestLoader(t, module, modulePath, productionGoFiles(t, module), platform)
	loader.standard = importer.ForCompiler(loader.fset, "source", nil)
	var found []string
	for dir, files := range loader.sources {
		if dir != foldPackage && !importsPackage(files, modulePath+"/"+foldPackage) {
			continue
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
		config := types.Config{Importer: loader, Error: func(error) {}, FakeImportC: true}
		_, _ = config.Check(path.Join(modulePath, dir), loader.fset, files, info)
		for _, file := range files {
			name := loader.fset.Position(file.Pos()).Filename
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || blockStateEmptyAllowed[name+":"+function.Name.Name] {
					continue
				}
				ast.Inspect(function, func(node ast.Node) bool {
					for _, empty := range blockStateEmptyOperands(node, info, modulePath+"/"+blockStateType) {
						found = append(found, name+":"+strconv.Itoa(loader.fset.Position(empty.Pos()).Line)+": compares a BlockState with the empty string; read it through BlockStates.Of, where a lost record is pending")
					}
					return true
				})
			}
		}
	}
	slices.Sort(found)
	return found
}

func blockStateEmptyOperands(node ast.Node, info *types.Info, statePackage string) []ast.Expr {
	var operands []ast.Expr
	switch node := node.(type) {
	case *ast.BinaryExpr:
		if node.Op == token.EQL || node.Op == token.NEQ {
			operands = []ast.Expr{node.X, node.Y}
		}
	case *ast.CaseClause:
		operands = node.List
	}
	var found []ast.Expr
	for _, operand := range operands {
		known, ok := info.Types[operand]
		if !ok || known.Value == nil || known.Value.Kind() != constant.String || constant.StringVal(known.Value) != "" {
			continue
		}
		if named, ok := types.Unalias(known.Type).(*types.Named); ok && named.Obj().Name() == "BlockState" && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == statePackage {
			found = append(found, operand)
		}
	}
	return found
}

func importsPackage(files []*ast.File, importPath string) bool {
	return slices.ContainsFunc(files, func(file *ast.File) bool {
		return slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool {
			imported, _ := strconv.Unquote(spec.Path.Value)
			return imported == importPath
		})
	})
}
