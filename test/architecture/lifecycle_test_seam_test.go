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

// lifecycleSeamExceptions is, by lifecycle test file, how many statements
// still write a private field of lifecycle.Service. A test builds its Service
// through NewForTest, or reconfigures it, in seam_test.go; the count only
// falls: a file above its entry fails, a file more than a tenth below it fails
// until the entry is lowered, a file at zero loses its entry, and a file not
// listed must hold none.
var lifecycleSeamExceptions = map[string]int{
	"abandon_test.go":                   3,
	"adapter_warnings_test.go":          5,
	"additive_binding_test.go":          1,
	"additive_journey_test.go":          4,
	"admin_credentials_test.go":         4,
	"admin_logins_test.go":              4,
	"admin_rebound_test.go":             3,
	"admission_test.go":                 5,
	"apply_evidence_test.go":            2,
	"apply_scope_test.go":               1,
	"authorization_test.go":             3,
	"automatic_preparation_test.go":     7,
	"binding_proof_test.go":             10,
	"bound_remedy_test.go":              1,
	"claims_test.go":                    4,
	"closure_test.go":                   6,
	"compact_removal_journey_test.go":   1,
	"consumer_survival_test.go":         2,
	"continuation_proof_test.go":        3,
	"controller_split_test.go":          1,
	"coverage_need_test.go":             2,
	"decision_memo_test.go":             2,
	"dependency_evidence_test.go":       1,
	"destroy_start_test.go":             7,
	"diff_observe_test.go":              24,
	"diff_overlay_test.go":              3,
	"diff_test.go":                      6,
	"discovery_preview_test.go":         2,
	"entry_targets_test.go":             11,
	"erase_relaxation_test.go":          1,
	"execution_contracts_test.go":       5,
	"export_test.go":                    12,
	"finalization_test.go":              8,
	"fresh_destroy_host_test.go":        2,
	"inconclusive_removal_test.go":      1,
	"invocation_scope_test.go":          2,
	"invocation_test.go":                1,
	"job_identity_test.go":              1,
	"journey_test.go":                   25,
	"keep_going_test.go":                4,
	"kept_hosts_test.go":                1,
	"kept_online_test.go":               4,
	"kill_engine_journeys_test.go":      4,
	"kill_harness_test.go":              7,
	"kill_journeys_test.go":             2,
	"lagging_records_test.go":           1,
	"lineage_removal_test.go":           1,
	"lineage_test.go":                   1,
	"listener_inspection_test.go":       4,
	"lost_binding_test.go":              5,
	"lost_records_test.go":              1,
	"machine_family_test.go":            1,
	"next_steps_test.go":                1,
	"online_removal_test.go":            3,
	"other_build_test.go":               7,
	"outdated_clients_test.go":          1,
	"parallelism_test.go":               1,
	"partial_removal_test.go":           2,
	"phases_test.go":                    1,
	"physical_restore_test.go":          3,
	"preparation_closure_test.go":       10,
	"preparation_scope_test.go":         5,
	"preparation_test.go":               1,
	"prestop_removal_test.go":           2,
	"preview_test.go":                   8,
	"produced_inputs_test.go":           4,
	"produced_test.go":                  5,
	"rebind_test.go":                    2,
	"reconciliation_inspection_test.go": 7,
	"registered_power_drive_test.go":    5,
	"registration_test.go":              12,
	"release_guard_test.go":             2,
	"remedy_commands_test.go":           3,
	"removal_check_resolution_test.go":  3,
	"removal_inverse_test.go":           3,
	"removal_preparation_test.go":       1,
	"removal_test.go":                   8,
	"renamed_context_test.go":           2,
	"restore_power_binding_test.go":     5,
	"restore_test.go":                   8,
	"root_reset_test.go":                2,
	"runtime_location_test.go":          3,
	"runtime_test.go":                   3,
	"scheduler_liveness_test.go":        2,
	"scheduler_test.go":                 4,
	"scheduler_throttle_test.go":        3,
	"secret_references_test.go":         1,
	"shared_reservations_test.go":       1,
	"sign_on_test.go":                   3,
	"staged_arms_test.go":               2,
	"staged_clusters_test.go":           2,
	"staged_destroy_test.go":            5,
	"staged_widening_test.go":           6,
	"start_power_test.go":               13,
	"start_reach_journey_test.go":       1,
	"status_live_test.go":               3,
	"status_readiness_test.go":          1,
	"status_resources_test.go":          2,
	"status_rows_test.go":               3,
	"survivors_test.go":                 2,
	"tool_location_test.go":             1,
	"transitions_spec_test.go":          3,
	"unfinished_test.go":                2,
	"unproved_power_exit_test.go":       13,
}

// lifecycleSeamWrites counts the statements of one file that assign, op-assign
// or step a selector chain through a Service value into one of its private
// fields. A Service value is a field of the package's structs typed Service, a
// parameter, result or variable declared Service, or a name defined from one.
func lifecycleSeamWrites(syntax *ast.File, fields, private map[string]bool) int {
	count := 0
	for _, declaration := range syntax.Decls {
		names := lifecycleServiceNames(declaration, fields)
		ast.Inspect(declaration, func(node ast.Node) bool {
			var targets []ast.Expr
			switch statement := node.(type) {
			case *ast.AssignStmt:
				if statement.Tok != token.DEFINE {
					targets = statement.Lhs
				}
			case *ast.IncDecStmt:
				targets = []ast.Expr{statement.X}
			}
			for _, target := range targets {
				if lifecycleWritesPrivateField(target, names, fields, private) {
					count++
				}
			}
			return true
		})
	}
	return count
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

func lifecycleWritesPrivateField(target ast.Expr, names, fields, private map[string]bool) bool {
	chain := lifecycleChain(target)
	for index := 0; index+1 < len(chain); index++ {
		if private[chain[index+1]] && ((index == 0 && names[chain[0]]) || (index > 0 && fields[chain[index]])) {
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
func lifecycleServiceNames(declaration ast.Decl, fields map[string]bool) map[string]bool {
	names := map[string]bool{}
	add := func(list []*ast.Ident) {
		for _, name := range list {
			names[name.Name] = true
		}
	}
	definesService := func(value ast.Expr) bool {
		switch value := value.(type) {
		case *ast.CallExpr:
			callee, ok := value.Fun.(*ast.Ident)
			return ok && (callee.Name == "New" || callee.Name == "NewForTest")
		case *ast.SelectorExpr:
			return fields[value.Sel.Name]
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
			}
		case *ast.AssignStmt:
			if node.Tok == token.DEFINE && len(node.Lhs) == len(node.Rhs) {
				for index, value := range node.Rhs {
					if name, ok := node.Lhs[index].(*ast.Ident); ok && definesService(value) {
						names[name.Name] = true
					}
				}
			}
		}
		return true
	})
	return names
}

// lifecycleServiceShape reads the field names of Service from service.go and
// the names of the package's struct fields typed Service from every file.
func lifecycleServiceShape(t *testing.T, files map[string]*ast.File) (fields, private map[string]bool) {
	t.Helper()
	fields, private = map[string]bool{}, map[string]bool{}
	for name, syntax := range files {
		ast.Inspect(syntax, func(node ast.Node) bool {
			spec, ok := node.(*ast.TypeSpec)
			if !ok {
				return true
			}
			structure, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range structure.Fields.List {
				for _, fieldName := range field.Names {
					if lifecycleIsServiceType(field.Type) {
						fields[fieldName.Name] = true
					}
					if name == "service.go" && spec.Name.Name == "Service" && !fieldName.IsExported() {
						private[fieldName.Name] = true
					}
				}
			}
			return true
		})
	}
	return fields, private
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
		case entry > 0 && entry*10 > count*11:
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
	fields, private := lifecycleServiceShape(t, files)
	if !private["options"] || !fields["service"] {
		t.Fatalf("the Service shape reads private fields %v and Service-typed fields %v", private, fields)
	}
	counts := map[string]int{}
	for name, syntax := range files {
		if strings.HasSuffix(name, "_test.go") {
			counts[name] = lifecycleSeamWrites(syntax, fields, private)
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
}
`
	syntax, err := parser.ParseFile(token.NewFileSet(), "planted_test.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]bool{"service": true}
	private := map[string]bool{"options": true, "capabilities": true, "guard": true, "binder": true, "workspace": true}
	got := lifecycleSeamWrites(syntax, fields, private)
	if got != 5 {
		t.Fatalf("the planted file holds 5 private writes, the rule counts %d", got)
	}
	violations := lifecycleSeamViolations(map[string]int{"planted_test.go": got}, nil)
	if len(violations) != 1 || !strings.Contains(violations[0], "planted_test.go writes a private field of lifecycle.Service 5 times") {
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
		{"a tenth below", map[string]int{"a_test.go": 10}, map[string]int{"a_test.go": 11}, nil},
		{"above its exception", map[string]int{"a_test.go": 11}, map[string]int{"a_test.go": 10},
			[]string{"a_test.go writes a private field of lifecycle.Service 11 times, above its 10-write exception; migrate the writes, never widen it"}},
		{"more than a tenth below", map[string]int{"a_test.go": 9}, map[string]int{"a_test.go": 12},
			[]string{"a_test.go writes a private field of lifecycle.Service 9 times, more than a tenth below its 12-write exception; lower it to 9"}},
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
