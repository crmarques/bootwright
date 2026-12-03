package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// lifecycleSeamExceptions is, by lifecycle test file, how many statements and
// literals still set a private field of lifecycle.Service. A test builds its
// Service through NewForTest, or reconfigures it, in seam_test.go, the one file
// the rule does not read. The count only falls: a file above its entry fails,
// a file whose entry exceeds its count by more than a tenth of the entry fails
// until the entry is lowered, a file at zero loses its entry, and a file not
// listed must hold none.
var lifecycleSeamExceptions = map[string]int{
	"controller_precursor_test.go": 1,
	"erase_relaxation_test.go":     1,
	"keep_going_test.go":           6,
	"key_roles_test.go":            1,
	"registered_power_test.go":     1,
	"registration_test.go":         12,
	"restore_test.go":              8,
	"scheduler_liveness_test.go":   1,
	"scheduler_test.go":            4,
	"scheduler_throttle_test.go":   1,
	"stage_tail_export_test.go":    1,
	"staged_destroy_test.go":       5,
	"staged_widening_test.go":      6,
	"transitions_spec_test.go":     3,
}

// lifecycleServiceShape is what the rule reads of lifecycle.Service: the names
// of its unexported fields, the names of the package's struct fields typed
// Service, and the methods that return a Service.
type lifecycleServiceShape struct {
	private, fields, returning map[string]bool
}

// lifecycleSeamWrites counts the statements and composite literals of one file
// that set a private field of Service: an assignment, op-assignment or step of
// a selector chain through a Service value, and a Service literal keyed by one.
// A Service value is a struct field typed Service, a parameter, result or
// variable declared Service, a name defined from one (an address of one, a
// Service literal, a call of a method returning Service, a range over a
// literal slice or map of them), or a variable named service. A Service
// reached through any other route, such as a range over a variable, is not
// seen.
func lifecycleSeamWrites(syntax *ast.File, shape lifecycleServiceShape) int {
	count := 0
	for _, declaration := range syntax.Decls {
		names := lifecycleServiceNames(declaration, shape)
		ast.Inspect(declaration, func(node ast.Node) bool {
			var targets []ast.Expr
			switch node := node.(type) {
			case *ast.AssignStmt:
				if node.Tok != token.DEFINE {
					targets = node.Lhs
				}
			case *ast.IncDecStmt:
				targets = []ast.Expr{node.X}
			case *ast.CompositeLit:
				count += lifecycleServiceLiterals(node, shape.private)
			}
			for _, target := range targets {
				if lifecycleWritesPrivateField(target, names, shape) {
					count++
				}
			}
			return true
		})
	}
	return count
}

// lifecycleServiceLiterals counts the Service literals keyed by a private
// field that one composite literal is or directly holds with its type elided.
func lifecycleServiceLiterals(literal *ast.CompositeLit, private map[string]bool) int {
	keyed := func(candidate *ast.CompositeLit) int {
		for _, element := range candidate.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				if key, ok := pair.Key.(*ast.Ident); ok && private[key.Name] {
					return 1
				}
			}
		}
		return 0
	}
	if lifecycleIsServiceType(literal.Type) {
		return keyed(literal)
	}
	if !lifecycleHoldsServices(literal.Type) {
		return 0
	}
	count := 0
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			element = pair.Value
		}
		if inner, ok := element.(*ast.CompositeLit); ok && inner.Type == nil {
			count += keyed(inner)
		}
	}
	return count
}

// lifecycleHoldsServices says whether a type is a slice, array or map of Service.
func lifecycleHoldsServices(expression ast.Expr) bool {
	switch node := expression.(type) {
	case *ast.ArrayType:
		return lifecycleIsServiceType(node.Elt)
	case *ast.MapType:
		return lifecycleIsServiceType(node.Value)
	}
	return false
}

func lifecycleChain(expression ast.Expr) []string {
	var reversed []string
	for {
		switch node := expression.(type) {
		case *ast.SelectorExpr:
			reversed = append(reversed, node.Sel.Name)
			expression = node.X
		case *ast.IndexExpr:
			expression = node.X
		case *ast.ParenExpr:
			expression = node.X
		case *ast.StarExpr:
			expression = node.X
		case *ast.Ident:
			reversed = append(reversed, node.Name)
			slices.Reverse(reversed)
			return reversed
		default:
			return nil
		}
	}
}

func lifecycleWritesPrivateField(target ast.Expr, names map[string]bool, shape lifecycleServiceShape) bool {
	chain := lifecycleChain(target)
	for index := 0; index+1 < len(chain); index++ {
		if shape.private[chain[index+1]] && ((index == 0 && names[chain[0]]) || (index > 0 && shape.fields[chain[index]])) {
			return true
		}
	}
	return false
}

func lifecycleIsServiceType(expression ast.Expr) bool {
	if star, ok := expression.(*ast.StarExpr); ok {
		expression = star.X
	}
	identifier, ok := expression.(*ast.Ident)
	return ok && identifier.Name == "Service"
}

// lifecycleServiceNames are the identifiers one declaration holds as a Service.
func lifecycleServiceNames(declaration ast.Decl, shape lifecycleServiceShape) map[string]bool {
	names := map[string]bool{"service": true}
	add := func(list []*ast.Ident) {
		for _, name := range list {
			names[name.Name] = true
		}
	}
	var definesService func(ast.Expr) bool
	definesService = func(value ast.Expr) bool {
		switch value := value.(type) {
		case *ast.UnaryExpr:
			return value.Op == token.AND && definesService(value.X)
		case *ast.ParenExpr:
			return definesService(value.X)
		case *ast.CompositeLit:
			return lifecycleIsServiceType(value.Type)
		case *ast.CallExpr:
			switch callee := value.Fun.(type) {
			case *ast.Ident:
				return callee.Name == "New" || callee.Name == "NewForTest"
			case *ast.SelectorExpr:
				return shape.returning[callee.Sel.Name]
			}
		case *ast.SelectorExpr:
			return shape.fields[value.Sel.Name]
		case *ast.Ident:
			return names[value.Name]
		}
		return false
	}
	ast.Inspect(declaration, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Field:
			if lifecycleIsServiceType(node.Type) {
				add(node.Names)
			}
		case *ast.ValueSpec:
			if node.Type != nil && lifecycleIsServiceType(node.Type) {
				add(node.Names)
			} else if node.Type == nil && len(node.Names) == len(node.Values) {
				for index, value := range node.Values {
					if definesService(value) {
						names[node.Names[index].Name] = true
					}
				}
			}
		case *ast.AssignStmt:
			if node.Tok == token.DEFINE && len(node.Lhs) == len(node.Rhs) {
				for index, value := range node.Rhs {
					if name, ok := node.Lhs[index].(*ast.Ident); ok && definesService(value) {
						names[name.Name] = true
					}
				}
			}
		case *ast.RangeStmt:
			if literal, ok := node.X.(*ast.CompositeLit); ok && lifecycleHoldsServices(literal.Type) {
				if element, ok := node.Value.(*ast.Ident); ok {
					names[element.Name] = true
				}
			}
		}
		return true
	})
	return names
}

// lifecycleReadShape reads the unexported field names of Service from
// service.go, the struct fields typed Service and the methods returning one,
// from every file.
func lifecycleReadShape(files map[string]*ast.File) lifecycleServiceShape {
	shape := lifecycleServiceShape{private: map[string]bool{}, fields: map[string]bool{}, returning: map[string]bool{}}
	for name, syntax := range files {
		ast.Inspect(syntax, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.TypeSpec:
				structure, ok := node.Type.(*ast.StructType)
				if !ok {
					return true
				}
				for _, field := range structure.Fields.List {
					for _, fieldName := range field.Names {
						if lifecycleIsServiceType(field.Type) {
							shape.fields[fieldName.Name] = true
						}
						if name == "service.go" && node.Name.Name == "Service" && !fieldName.IsExported() {
							shape.private[fieldName.Name] = true
						}
					}
				}
			case *ast.FuncDecl:
				if node.Recv != nil && len(node.Recv.List) == 1 && lifecycleIsServiceType(node.Recv.List[0].Type) &&
					node.Type.Results != nil && len(node.Type.Results.List) == 1 && lifecycleIsServiceType(node.Type.Results.List[0].Type) {
					shape.returning[node.Name.Name] = true
				}
			}
			return true
		})
	}
	return shape
}

func lifecycleSeamViolations(counts, exceptions map[string]int) []string {
	var violations []string
	files := make([]string, 0, len(counts))
	for file := range counts {
		files = append(files, file)
	}
	sort.Strings(files)
	for _, file := range files {
		count, entry := counts[file], exceptions[file]
		switch {
		case count > entry && entry == 0:
			violations = append(violations, fmt.Sprintf("%s writes a private field of lifecycle.Service %d times; build the Service through NewForTest or reconfigure it in seam_test.go", file, count))
		case count > entry:
			violations = append(violations, fmt.Sprintf("%s writes a private field of lifecycle.Service %d times, above its %d-write exception; migrate the writes, never widen it", file, count, entry))
		case entry > 0 && count == 0:
			violations = append(violations, fmt.Sprintf("%s writes no private field of lifecycle.Service; remove its exception", file))
		case entry > 0 && entry-count > entry/10:
			violations = append(violations, fmt.Sprintf("%s writes a private field of lifecycle.Service %d times, more than a tenth below its %d-write exception; lower it to %d", file, count, entry, count))
		}
	}
	exceptionFiles := make([]string, 0, len(exceptions))
	for file := range exceptions {
		exceptionFiles = append(exceptionFiles, file)
	}
	sort.Strings(exceptionFiles)
	for _, file := range exceptionFiles {
		if _, found := counts[file]; !found {
			violations = append(violations, fmt.Sprintf("seam exception %s names no lifecycle test file", file))
		}
	}
	return violations
}

func lifecycleTestFiles(t *testing.T) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(lifecycleDirectory)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*ast.File{}
	fileSet := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") {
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

func TestLifecycleTestsWritePrivateServiceFieldsOnlyThroughTheSeam(t *testing.T) {
	files := lifecycleTestFiles(t)
	shape := lifecycleReadShape(files)
	if !shape.private["options"] || !shape.fields["service"] || !shape.returning["reconfigured"] {
		t.Fatalf("the Service shape reads private fields %v, Service-typed fields %v and methods returning one %v", shape.private, shape.fields, shape.returning)
	}
	counts := map[string]int{}
	for name, syntax := range files {
		if strings.HasSuffix(name, "_test.go") && name != "seam_test.go" {
			counts[name] = lifecycleSeamWrites(syntax, shape)
		}
	}
	for _, violation := range lifecycleSeamViolations(counts, lifecycleSeamExceptions) {
		t.Error(violation)
	}
}

func TestAPlantedPrivateServiceWriteFails(t *testing.T) {
	const planted = `package lifecycle

type harness struct{ service Service }

func plant(h *harness, local Service) {
	h.service.options.Lock = nil
	h.service.capabilities = nil
	local.guard = nil
	local.options.Throttle++
	h.workspace.area.files["x"] = nil
	local.Plan(nil, nil)
	mine := h.service
	mine.binder = nil
	h.reconfigure(func(c *TestConfig) { c.Options.Lock = nil })
	alias := &h.service
	alias.capabilities = nil
	var bare = h.service
	bare.guard = nil
	relaxed := h.service.relaxingFor()
	relaxed.options.Lock = nil
	for _, each := range []Service{{}} {
		each.host = nil
	}
	_ = Service{capabilities: nil}
	_ = []Service{{options: Options{}}, {}}
	_ = Service{}
}
`
	syntax, err := parser.ParseFile(token.NewFileSet(), "planted_test.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	shape := lifecycleServiceShape{
		fields:    map[string]bool{"service": true},
		private:   map[string]bool{"options": true, "capabilities": true, "guard": true, "binder": true, "workspace": true, "host": true},
		returning: map[string]bool{"relaxingFor": true},
	}
	got := lifecycleSeamWrites(syntax, shape)
	if got != 11 {
		t.Fatalf("the planted file holds 11 private writes, the rule counts %d", got)
	}
	violations := lifecycleSeamViolations(map[string]int{"planted_test.go": got}, nil)
	if len(violations) != 1 || !strings.Contains(violations[0], "planted_test.go writes a private field of lifecycle.Service 11 times") {
		t.Fatalf("violations = %q", violations)
	}
}

func TestLifecycleSeamViolations(t *testing.T) {
	cases := []struct {
		name       string
		counts     map[string]int
		exceptions map[string]int
		want       []string
	}{
		{"no writes", map[string]int{"a_test.go": 0}, nil, nil},
		{"within its exception", map[string]int{"a_test.go": 10}, map[string]int{"a_test.go": 10}, nil},
		{"a tenth below", map[string]int{"a_test.go": 9}, map[string]int{"a_test.go": 10}, nil},
		{"above its exception", map[string]int{"a_test.go": 11}, map[string]int{"a_test.go": 10},
			[]string{"a_test.go writes a private field of lifecycle.Service 11 times, above its 10-write exception; migrate the writes, never widen it"}},
		{"more than a tenth below", map[string]int{"a_test.go": 8}, map[string]int{"a_test.go": 10},
			[]string{"a_test.go writes a private field of lifecycle.Service 8 times, more than a tenth below its 10-write exception; lower it to 8"}},
		{"a small entry falls at once", map[string]int{"a_test.go": 2}, map[string]int{"a_test.go": 3},
			[]string{"a_test.go writes a private field of lifecycle.Service 2 times, more than a tenth below its 3-write exception; lower it to 2"}},
		{"at zero", map[string]int{"a_test.go": 0}, map[string]int{"a_test.go": 1},
			[]string{"a_test.go writes no private field of lifecycle.Service; remove its exception"}},
		{"a missing file", map[string]int{}, map[string]int{"gone_test.go": 1},
			[]string{"seam exception gone_test.go names no lifecycle test file"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lifecycleSeamViolations(tc.counts, tc.exceptions); !slices.Equal(got, tc.want) {
				t.Fatalf("violations = %q, want %q", got, tc.want)
			}
		})
	}
}
