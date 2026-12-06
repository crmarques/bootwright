package cli

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// cliResults is every type a command may encode as its JSON result.
var cliResults = []reflect.Type{
	reflect.TypeFor[adminCredentialsPresentation](),
	reflect.TypeFor[signOnPresentation](),
	reflect.TypeFor[clusterHandoffPresentation](),
	reflect.TypeFor[addOnInfoDocument](),
	reflect.TypeFor[addOnsPresentation](),
	reflect.TypeFor[controllerPresentation](),
	reflect.TypeFor[rebindPresentation](),
	reflect.TypeFor[uninstallPresentation](),
	reflect.TypeFor[contextPresentation](),
	reflect.TypeFor[contextListPresentation](),
	reflect.TypeFor[contextAdmissionPresentation](),
	reflect.TypeFor[contextDeletionPresentation](),
	reflect.TypeFor[secretMutationPresentation](),
	reflect.TypeFor[artifactMutation](),
	reflect.TypeFor[artifactList](),
	reflect.TypeFor[catalogPurgePresentation](),
	reflect.TypeFor[mediaMutationPresentation](),
	reflect.TypeFor[encryptionMutationPresentation](),
	reflect.TypeFor[exportResult](),
	reflect.TypeFor[helpPresentation](),
	reflect.TypeFor[versionPresentation](),
	reflect.TypeFor[schemaPresentation](),
	reflect.TypeFor[billOfMaterialsPresentation](),
	reflect.TypeFor[explainPresentation](),
	reflect.TypeFor[acquisitionsPresentation](),
	reflect.TypeFor[planPresentation](),
	reflect.TypeFor[operationPresentation](),
	reflect.TypeFor[machineDiscoveryPresentation](),
	reflect.TypeFor[diskInventoriesPresentation](),
	reflect.TypeFor[diskCheckPresentation](),

	reflect.TypeFor[validationResult](),
	reflect.TypeFor[effectiveResult](),
	reflect.TypeFor[renderPresentation](),
	reflect.TypeFor[statusResult](),
	reflect.TypeFor[diffResult](),
	reflect.TypeFor[historyResult](),
	reflect.TypeFor[updatePolicyResult](),
	reflect.TypeFor[secretCheckResult](),
	reflect.TypeFor[secretListResult](),
	reflect.TypeFor[encryptionStatusResult](),
	reflect.TypeFor[trustResult](),
	reflect.TypeFor[setupPlanResult](),
	reflect.TypeFor[installCheckResult](),
	reflect.TypeFor[machineListPresentation](),
	reflect.TypeFor[machinePowerPresentation](),
	reflect.TypeFor[machineMediaStatusPresentation](),
	reflect.TypeFor[machineCheckPresentation](),
	reflect.TypeFor[machineCopyPresentation](),
	reflect.TypeFor[policySet](),
	reflect.TypeFor[policyShown](),
	reflect.TypeFor[policyDeletion](),
	reflect.TypeFor[policyPermissions](),
	reflect.TypeFor[mediaListPresentation](),
	reflect.TypeFor[clusterListPresentation](),
	reflect.TypeFor[clusterInfoPresentation](),
	reflect.TypeFor[machineInfoPresentation](),
	reflect.TypeFor[secretInfoResult](),
	reflect.TypeFor[logsResult](),
	reflect.TypeFor[logsOutputResult](),
}

// sharedResultLeaves are the only types from outside this package a result may
// hold. The raw effective state is the encoder's own canonical bytes, and the
// diagnostic object is the one the output contract defines for envelope
// diagnostics and validate advisories alike.
var sharedResultLeaves = []reflect.Type{
	reflect.TypeFor[json.RawMessage](),
	reflect.TypeFor[diagnostics.Diagnostic](),
	reflect.TypeFor[diagnostics.SourceLocation](),
	reflect.TypeFor[diagnostics.ObjectIdentity](),
}

// A JSON result is built only from types this package declares and tags in
// the documented shape, so a domain type's field names, omissions and nested
// shape can never become the public contract by being encoded directly. The
// envelope admits only the result marker's implementers, and each one is
// walked to its leaves.
func TestEveryJSONResultIsCLIOwned(t *testing.T) {
	want := make([]string, 0, len(cliResults))
	for _, result := range cliResults {
		want = append(want, result.Name())
	}
	slices.Sort(want)
	if got := markedResultTypes(t); !slices.Equal(got, want) {
		t.Fatalf("result marker receivers = %v, want the table %v", got, want)
	}
	own := reflect.TypeFor[commandEnvelope]().PkgPath()
	for _, result := range cliResults {
		checkResultType(t, result.Name(), result, own, map[reflect.Type]bool{})
	}
}

// markedResultTypes names each receiver of the result marker method declared
// in this package's production sources.
func markedResultTypes(t *testing.T) []string {
	t.Helper()
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	files := token.NewFileSet()
	var receivers []string
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, source, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv == nil || function.Name.Name != "resultKind" {
				continue
			}
			receiver := function.Recv.List[0].Type
			if pointer, ok := receiver.(*ast.StarExpr); ok {
				receiver = pointer.X
			}
			name, ok := receiver.(*ast.Ident)
			if !ok {
				t.Fatalf("%s: the result marker has an unnamed receiver", files.Position(function.Pos()))
			}
			receivers = append(receivers, name.Name)
		}
	}
	slices.Sort(receivers)
	return receivers
}

func checkResultType(t *testing.T, path string, typ reflect.Type, own string, seen map[reflect.Type]bool) {
	t.Helper()
	if slices.Contains(sharedResultLeaves, typ) {
		return
	}
	if typ.Name() != "" && typ.PkgPath() != "" && typ.PkgPath() != own {
		t.Errorf("%s is %s, a type declared outside internal/cli", path, typ)
		return
	}
	if seen[typ] {
		return
	}
	seen[typ] = true
	switch typ.Kind() {
	case reflect.Interface:
		t.Errorf("%s is the interface %s, whose encoded shape no result declares", path, typ)
	case reflect.Pointer, reflect.Slice, reflect.Array:
		checkResultType(t, path+"[]", typ.Elem(), own, seen)
	case reflect.Map:
		checkResultType(t, path+"{key}", typ.Key(), own, seen)
		checkResultType(t, path+"{}", typ.Elem(), own, seen)
	case reflect.Struct:
		for index := range typ.NumField() {
			field := typ.Field(index)
			if _, tagged := field.Tag.Lookup("json"); field.IsExported() && !tagged {
				t.Errorf("%s.%s has no json tag", path, field.Name)
			}
			checkResultType(t, path+"."+field.Name, field.Type, own, seen)
		}
	}
}

// A presentation group is never a JSON result member (specs/cli/output.md,
// Multi-machine presentation): a block that ran groups lists the documented
// block members only.
func TestAnOperationBlockCarriesNoGroupsMember(t *testing.T) {
	result := &lifecycle.OperationResult{Verb: "apply", Blocks: []lifecycle.BlockResult{{ID: "media", Description: "serve media", Stage: "infrastructure-services", State: "done", Outcome: "changed", Attempts: 1,
		Groups: []lifecycle.GroupResult{{BlockID: "media", GroupID: "pull-image", Description: "acquire the pinned server image", Status: "done", Machines: 1}}}}}
	data, err := json.Marshal(displayOperation(result).Blocks)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []map[string]json.RawMessage
	if err := json.Unmarshal(data, &blocks); err != nil || len(blocks) != 1 {
		t.Fatalf("blocks = %s (%v)", data, err)
	}
	members := slices.Sorted(maps.Keys(blocks[0]))
	if want := []string{"attempts", "description", "id", "outcome", "stage", "state"}; !slices.Equal(members, want) {
		t.Fatalf("an operation block carries %v, want %v", members, want)
	}
}

func TestEveryEnvelopeIsBuiltByTheConstructor(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "output.go" {
			continue
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if ok {
				if typ, ok := literal.Type.(*ast.Ident); ok && typ.Name == "commandEnvelope" {
					t.Errorf("%s builds an envelope outside newEnvelope", set.Position(literal.Pos()))
				}
			}
			return true
		})
	}
}

func TestEachResultMemberKeepsOneTypePerCommand(t *testing.T) {
	for _, spec := range commandCatalog() {
		types := map[string]string{}
		for _, result := range spec.results {
			walkResultMemberTypes(reflect.TypeOf(result), "", func(path, kind string) {
				if prior, exists := types[path]; exists && prior != kind {
					t.Errorf("bootwright %s can encode %s as %s or %s", spec.path, path, prior, kind)
				}
				types[path] = kind
			})
		}
	}
}

func walkResultMemberTypes(typ reflect.Type, path string, visit func(string, string)) {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ == reflect.TypeFor[json.RawMessage]() {
		return
	}
	switch typ.Kind() {
	case reflect.Struct:
		if path != "" {
			visit(path, "object")
		}
		for index := range typ.NumField() {
			field := typ.Field(index)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if field.IsExported() && name != "" && name != "-" {
				prefix := path
				if prefix != "" {
					prefix += "."
				}
				walkResultMemberTypes(field.Type, prefix+name, visit)
			}
		}
	case reflect.Map:
		visit(path, "object")
		walkResultMemberTypes(typ.Elem(), path+".*", visit)
	case reflect.Slice, reflect.Array:
		if typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Uint8 {
			visit(path, "string")
		} else {
			visit(path, "array")
			walkResultMemberTypes(typ.Elem(), path+"[]", visit)
		}
	case reflect.Bool:
		visit(path, "boolean")
	case reflect.String:
		visit(path, "string")
	default:
		visit(path, "number")
	}
}

func TestEveryResultNamesItsKindFirst(t *testing.T) {
	seen := map[string]reflect.Type{}
	for _, typ := range cliResults {
		result := reflect.Zero(typ).Interface().(jsonResult)
		kind := result.resultKind()
		for i := range typ.NumField() {
			field := typ.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if field.IsExported() && name == "kind" {
				t.Errorf("result %s declares the reserved member kind", typ)
			}
		}
		if other, found := seen[kind]; kind == "" || found {
			t.Errorf("result %s has kind %q also used by %v", typ, kind, other)
		}
		seen[kind] = typ
		encoded, err := json.Marshal(newEnvelope("example", 0, result, nil, nil).Result)
		if err != nil || !strings.HasPrefix(string(encoded), `{"kind":"`+kind+`"`) {
			t.Errorf("result %s does not start with its kind: %s (%v)", typ, encoded, err)
		}
	}
	for _, spec := range commandCatalog() {
		kinds := map[string]bool{}
		for _, result := range spec.results {
			kind := result.resultKind()
			if kinds[kind] {
				t.Errorf("bootwright %s uses kind %q twice", spec.path, kind)
			}
			kinds[kind] = true
		}
	}
}
