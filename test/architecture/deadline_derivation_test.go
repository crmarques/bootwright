package architecture_test

import (
	"go/ast"
	"go/build"
	"go/constant"
	"go/importer"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// literalDeadlineLedger lists the files still passing a deadline the engine's
// run deadline rule does not derive. It only shrinks: each entry is a family
// whose deadline has not moved onto a frozen bound yet.
var literalDeadlineLedger = []string{
	"internal/containercluster/agentinstall/admin_credentials.go",
	"internal/machine/power/check.go",
	"internal/machine/power/hosted.go",
	"internal/machine/power/registered.go",
	"internal/machine/power/service.go",
	"internal/managedos/diskdiscovery/capability.go",
	"internal/managedos/hostfirewall/capability.go",
	"internal/managedos/installation/tree.go",
	"internal/managedos/physicalerase/capability.go",
	"internal/managedos/physicalerase/relaxation.go",
	"internal/managedos/providedhostname/capability.go",
	"internal/managedos/providedregistration/capability.go",
	"internal/managedos/providedtime/capability.go",
	"internal/managedos/providedupdate/capability.go",
	"internal/storage/ceph/admin_credentials.go",
	"internal/storage/ceph/export.go",
	"internal/storage/ceph/host.go",
	"internal/storage/ceph/image.go",
	"internal/storage/ceph/materials.go",
	"internal/storage/ceph/replication.go",
	"internal/storage/ceph/signon.go",
	"internal/storage/ceph/smb.go",
	"internal/substrate/kubevirt/capability.go",
	"internal/substrate/kubevirt/lend.go",
	"internal/substrate/kubevirt/root_reset.go",
	"internal/substrate/kubevirt/start_power.go",
	"internal/substrate/vsphere/capability.go",
}

// uncappedBoundAllowed names the only function that may return a bound no
// family ceiling holds: owner decision D235(3) derives the Agent install's
// deadline from its frozen budgets and never caps it.
var uncappedBoundAllowed = []string{"internal/containercluster/agentinstall.InstallRequest.Bound"}

// deadlineEngine is the engine and its runner, which set a run's deadline from
// the bound its capability derives.
var deadlineEngine = []string{lifecyclePackage, "internal/reconciliation/ansiblerunner"}

type deadlineFacts struct {
	literal  map[string]bool
	uncapped []string
}

// deadlineDerivation type-checks every production package outside the engine
// that names a deadline or an uncapped bound, and reports each file that sets
// a deadline its bound does not derive and each function that returns an
// uncapped bound.
func deadlineDerivation(t *testing.T, module fs.FS) deadlineFacts {
	t.Helper()
	modulePath := moduleDeclaration(t, module)
	platform := build.Default
	platform.GOOS, platform.GOARCH, platform.CgoEnabled = "linux", "amd64", false
	loader := newRequestLoader(t, module, modulePath, productionGoFiles(t, module), platform)
	loader.standard = importer.ForCompiler(loader.fset, "source", nil)
	facts := deadlineFacts{literal: map[string]bool{}}
	for _, dir := range slices.Sorted(maps.Keys(loader.sources)) {
		if slices.Contains(deadlineEngine, dir) || !namesDeadline(loader.sources[dir]) {
			continue
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
		// Errors are expected where code reaches into an empty stand-in
		// package; every module type still resolves from its sources.
		config := types.Config{Importer: loader, Error: func(error) {}, FakeImportC: true}
		_, _ = config.Check(path.Join(modulePath, dir), loader.fset, loader.sources[dir], info)
		check := deadlineCheck{info: info, module: modulePath + "/", engine: modulePath + "/" + lifecyclePackage}
		for _, file := range loader.sources[dir] {
			if check.literals(file) > 0 {
				facts.literal[loader.fset.Position(file.Pos()).Filename] = true
			}
			for _, function := range check.uncapped(file) {
				facts.uncapped = append(facts.uncapped, dir+"."+function)
			}
		}
	}
	slices.Sort(facts.uncapped)
	return facts
}

func namesDeadline(files []*ast.File) bool {
	found := false
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok && (ident.Name == "Deadline" || ident.Name == "Uncapped") {
				found = true
			}
			return !found
		})
	}
	return found
}

// deadlineCheck reads one type-checked package. A deadline is a module struct
// field named Deadline of type time.Duration, whatever struct holds it.
type deadlineCheck struct {
	info           *types.Info
	module, engine string
}

// literals counts each deadline set from anything but a derived bound: the
// Deadline method of an engine Bound, or another deadline passed on. A
// composite literal, keyed or not and with its type named or elided, an
// assignment, a tuple assignment and an update are each read; so is an engine
// Bound whose work or grace is a constant.
func (c deadlineCheck) literals(file *ast.File) int {
	found := 0
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CompositeLit:
			for _, value := range c.fieldValues(node, "Deadline") {
				if !c.derived(value) {
					found++
				}
			}
			if c.isBound(c.info.TypeOf(node)) {
				for _, field := range []string{"Work", "Grace"} {
					for _, value := range c.fieldValues(node, field) {
						if tv, ok := c.info.Types[value]; ok && tv.Value != nil && constant.Sign(tv.Value) != 0 {
							found++
						}
					}
				}
			}
		case *ast.AssignStmt:
			for index, target := range node.Lhs {
				if c.isDeadline(c.selected(target)) && (node.Tok != token.ASSIGN || len(node.Lhs) != len(node.Rhs) || !c.derived(node.Rhs[index])) {
					found++
				}
			}
		case *ast.IncDecStmt:
			if c.isDeadline(c.selected(node.X)) {
				found++
			}
		}
		return true
	})
	return found
}

// uncapped names each function that builds or sets an engine Bound marked
// Uncapped by anything but the constant false.
func (c deadlineCheck) uncapped(file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		marks := false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CompositeLit:
				if c.isBound(c.info.TypeOf(node)) {
					for _, value := range c.fieldValues(node, "Uncapped") {
						marks = marks || !constantFalse(c.info.Types[value])
					}
				}
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					field := c.selected(target)
					marks = marks || field != nil && field.Name() == "Uncapped" && field.Pkg() != nil && field.Pkg().Path() == c.engine
				}
			}
			return true
		})
		if marks {
			found = append(found, functionName(function))
		}
	}
	return found
}

func constantFalse(tv types.TypeAndValue) bool {
	return tv.Value != nil && tv.Value.Kind() == constant.Bool && !constant.BoolVal(tv.Value)
}

// fieldValues returns the values a struct literal gives the named field.
func (c deadlineCheck) fieldValues(literal *ast.CompositeLit, name string) []ast.Expr {
	structure, ok := underlyingStruct(c.info.TypeOf(literal))
	if !ok {
		return nil
	}
	var values []ast.Expr
	for index, element := range literal.Elts {
		if pair, keyed := element.(*ast.KeyValueExpr); keyed {
			if key, ok := pair.Key.(*ast.Ident); ok && key.Name == name {
				values = append(values, pair.Value)
			}
		} else if index < structure.NumFields() && structure.Field(index).Name() == name {
			values = append(values, element)
		}
	}
	return values
}

func underlyingStruct(kind types.Type) (*types.Struct, bool) {
	if kind == nil {
		return nil, false
	}
	if pointer, ok := kind.Underlying().(*types.Pointer); ok {
		kind = pointer.Elem()
	}
	structure, ok := kind.Underlying().(*types.Struct)
	return structure, ok
}

// selected is the struct field a selector expression names, or nil.
func (c deadlineCheck) selected(expression ast.Expr) *types.Var {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	selection := c.info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return nil
	}
	field, _ := selection.Obj().(*types.Var)
	return field
}

func (c deadlineCheck) isDeadline(field *types.Var) bool {
	if field == nil || field.Name() != "Deadline" || field.Pkg() == nil || !strings.HasPrefix(field.Pkg().Path(), c.module) {
		return false
	}
	named, ok := field.Type().(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "time" && named.Obj().Name() == "Duration"
}

func (c deadlineCheck) isBound(kind types.Type) bool {
	if kind == nil {
		return false
	}
	if pointer, ok := kind.(*types.Pointer); ok {
		kind = pointer.Elem()
	}
	named, ok := kind.(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == c.engine && named.Obj().Name() == "Bound"
}

func (c deadlineCheck) derived(value ast.Expr) bool {
	switch value := ast.Unparen(value).(type) {
	case *ast.CallExpr:
		selector, ok := ast.Unparen(value.Fun).(*ast.SelectorExpr)
		if !ok || len(value.Args) != 0 {
			return false
		}
		selection := c.info.Selections[selector]
		return selection != nil && selection.Kind() == types.MethodVal && selection.Obj().Name() == "Deadline" && c.isBound(selection.Recv())
	case *ast.SelectorExpr:
		return c.isDeadline(c.selected(value))
	}
	return false
}

// TestNoCapabilityPassesALiteralDeadline holds every capability to the run
// deadline rule: a deadline is its frozen request's derived bound, never a
// literal or a code constant, outside the families the ledger still names;
// and only the Agent install returns a bound no family ceiling holds.
func TestNoCapabilityPassesALiteralDeadline(t *testing.T) {
	tree, err := newSourceTree(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	facts := deadlineDerivation(t, tree)
	for path := range facts.literal {
		if !slices.Contains(literalDeadlineLedger, path) {
			t.Errorf("%s passes a deadline its request's bound does not derive; derive it from frozen budgets", path)
		}
	}
	for _, path := range literalDeadlineLedger {
		if !facts.literal[path] {
			t.Errorf("%s derives every deadline now; remove it from literalDeadlineLedger", path)
		}
	}
	t.Run("only the Agent install is uncapped", func(t *testing.T) {
		if !slices.Equal(facts.uncapped, uncappedBoundAllowed) {
			t.Fatalf("uncapped bounds come from %v, want only %v", facts.uncapped, uncappedBoundAllowed)
		}
	})
}

// TestTheLiteralDeadlineCheckFindsPlantedDeadlines proves the check by type,
// not by name, against a module that plants each way to set a deadline: a
// named, an unqualified and an elided literal, a tuple and an update, a
// constant bound, and a Deadline method of something that is no engine Bound.
func TestTheLiteralDeadlineCheckFindsPlantedDeadlines(t *testing.T) {
	module := fstest.MapFS{
		"go.mod": {Data: []byte("module example.com/fixture\n\ngo 1.26\n")},
		"internal/reconciliation/lifecycle/deadline.go": {Data: []byte(`package lifecycle

import "time"

type Bound struct {
	Work, Grace, Ceiling time.Duration
	Uncapped             bool
}

func (b Bound) Deadline() time.Duration { return b.Work + b.Grace }

type Invocation struct{ Deadline time.Duration }

func engine() Invocation { return Invocation{Deadline: time.Hour} }
`)},
		"internal/a/a.go": {Data: []byte(`package a

import (
	"time"

	"example.com/fixture/internal/reconciliation/lifecycle"
)

type invocation struct{ Deadline time.Duration }

type config struct{ Deadline time.Duration }

type request struct{ hours time.Duration }

func (request) Bound() lifecycle.Bound { return lifecycle.Bound{Work: time.Hour} }

func (r request) derive() lifecycle.Bound { return lifecycle.Bound{Work: r.hours, Ceiling: time.Hour} }

type other struct{}

type fake struct{}

func (other) Bound() fake { return fake{} }

func (fake) Deadline() time.Duration { return time.Hour }

func pair() (time.Duration, error) { return time.Hour, nil }

func run(r request, c config, ran lifecycle.Invocation) error {
	_ = lifecycle.Invocation{Deadline: time.Hour}
	_ = lifecycle.Invocation{Deadline: r.derive().Deadline()}
	_ = lifecycle.Invocation{Deadline: other{}.Bound().Deadline()}
	_ = invocation{Deadline: 3 * time.Minute}
	_ = invocation{time.Minute}
	_ = []lifecycle.Invocation{{Deadline: time.Minute}}
	_ = config{Deadline: c.Deadline}
	var err error
	ran.Deadline, err = pair()
	ran.Deadline = r.derive().Deadline()
	ran.Deadline += time.Minute
	c.Deadline = time.Minute
	_ = lifecycle.Bound{Work: r.hours, Uncapped: true}
	return err
}

func capped(r request) lifecycle.Bound { return lifecycle.Bound{Work: r.hours, Uncapped: false} }
`)},
	}
	facts := deadlineDerivation(t, module)
	if want := map[string]bool{"internal/a/a.go": true}; !maps.Equal(facts.literal, want) {
		t.Fatalf("the check found literal deadlines in %v, want %v", facts.literal, want)
	}
	if !slices.Equal(facts.uncapped, []string{"internal/a.run"}) {
		t.Fatalf("the check found uncapped bounds in %v, want only internal/a.run", facts.uncapped)
	}
	loaderModule := moduleDeclaration(t, module)
	platform := build.Default
	platform.GOOS, platform.GOARCH, platform.CgoEnabled = "linux", "amd64", false
	loader := newRequestLoader(t, module, loaderModule, productionGoFiles(t, module), platform)
	loader.standard = importer.ForCompiler(loader.fset, "source", nil)
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	config := types.Config{Importer: loader, Error: func(error) {}}
	_, _ = config.Check(loaderModule+"/internal/a", loader.fset, loader.sources["internal/a"], info)
	check := deadlineCheck{info: info, module: loaderModule + "/", engine: loaderModule + "/" + lifecyclePackage}
	if got := check.literals(loader.sources["internal/a"][0]); got != 9 {
		t.Fatalf("the check found %d literal deadlines, want the 9 planted", got)
	}
}
