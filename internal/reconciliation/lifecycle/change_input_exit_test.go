package lifecycle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// WP7.4: an edit over a completed apply that holds a claimed addition names
// first the edit that narrows it to its claimed additions, then the destroy.
func TestAChangedInputRemedyNamesTheEditBeforeADestroy(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t, serverObject("s", "v1"))
	f.root(t)
	f.publish("rev-2", serverObject("s", "v2"), addonBinding("cluster", "nmstate"))
	_, err := apply(f.harness)
	reported := refusedAs(t, err, applyInputChanged, "adds ClusterAddonBinding/binding", "changes ArtifactServer/s")
	edit := diagnostics.Exit{Kind: diagnostics.ExitChangeInput, Args: []string{inputEdit(inputRevert, "ArtifactServer/s spec.image")}}
	if want := []diagnostics.Exit{edit, {Kind: diagnostics.ExitDestroy}}; !reflect.DeepEqual(reported.Exits, want) {
		t.Fatalf("the refusal carries the exits %+v, want %+v", reported.Exits, want)
	}
	want := "narrow the edit to its claimed additions: revert ArtifactServer/s spec.image, keeping ClusterAddonBinding/binding added, then run bootwright apply --context lab; or " + changedRemedy
	if !strings.HasPrefix(reported.Remediation, want) {
		t.Fatalf("the remedy reads %q, want it to start with %q", reported.Remediation, want)
	}
}

// WP7.4 (D-A4-S2): an edit with no claimed addition offers no change-input
// exit, since reverting it leaves a new revision refused the same way.
func TestAChangedInputWithNoClaimedAdditionOffersOnlyTheDestroy(t *testing.T) {
	t.Parallel()
	for name, next := range map[string][]api.Object{
		"a changed object":          {serverObject("s", "v2")},
		"an unclaimed added object": {serverObject("s", "v1"), serverObject("t", "v1")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, serverObject("s", "v1"))
			f.root(t)
			f.publish("rev-2", next...)
			_, err := apply(f.harness)
			reported := refusedAs(t, err, applyInputChanged)
			if want := []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}; !reflect.DeepEqual(reported.Exits, want) {
				t.Fatalf("the refusal carries the exits %+v, want only the destroy", reported.Exits)
			}
			if !strings.HasPrefix(reported.Remediation, changedRemedy) {
				t.Fatalf("the remedy reads %q", reported.Remediation)
			}
		})
	}
}

// changeInputWitness proves the change-input exit of one stop admitted. A
// stop whose raise sites carry the edit as typed Args has a prove that drives
// the harness to the stop, applies each edit its exit names and requires the
// next apply admitted. A stop raised only with its catalog exits names no
// edit (no Args) and says why in plain words; it may have no typed raise.
// A key ending in "." or "-" covers every code it starts, so a catalog group
// names no code.
type changeInputWitness struct {
	prove func(*testing.T)
	why   string
}

var changeInputWitnesses = map[string]changeInputWitness{
	apiHostKeyShared.Code:           {prove: proveDistinctHostKeysAdmitted},
	applyInputChanged.Code:          {prove: proveNarrowedChangesAdmitted},
	applyNotAnAddition.Code:         {why: "the addition itself is refused; its exit is removing the refused addition, before any lineage block changes"},
	applySettleReadsKeptOutput.Code: {why: "the remedy names the dropped step to declare again; that input is the restoring apply's own admission of what the staged destroy took back"},
	applyRestoreAddsNew.Code:        {why: "the remedy names the new steps to drop; the restoring apply admits the input without them (B2194 rest)"},
	"apply.nothing-":                {why: "raised before any operation registers; a fresh apply plans the declared service"},
	"plan.":                         {why: "a planning refusal of the selected input before anything registers; the fixed input plans fresh"},
	"engine.credential-":            {why: "a planning refusal over an input whose credential names no usable cluster or login; nothing registers"},
	"engine.sign-on-":               {why: "a planning refusal over an input whose sign-on names no usable cluster; nothing registers"},
}

func witnessOf(code string) (string, changeInputWitness, bool) {
	if witness, found := changeInputWitnesses[code]; found {
		return code, witness, true
	}
	for key, witness := range changeInputWitnesses {
		if (strings.HasSuffix(key, ".") || strings.HasSuffix(key, "-")) && strings.HasPrefix(code, key) {
			return key, witness, true
		}
	}
	return "", changeInputWitness{}, false
}

// WP7.4: every stop that declares a change-input exit has a witness; a stop
// whose change-input exit carries a typed edit proves each edit admitted by
// driving to it, and a catalog witness belongs to a stop no site raises with
// typed exits.
func TestEveryChangeInputExitIsAdmitted(t *testing.T) {
	typed := typedRaises(t)
	used := map[string]bool{}
	for _, stop := range Stops() {
		if !slices.ContainsFunc(stop.Exits, func(exit diagnostics.Exit) bool { return exit.Kind == diagnostics.ExitChangeInput }) {
			continue
		}
		key, witness, found := witnessOf(stop.Code)
		used[key] = true
		switch {
		case !found:
			t.Errorf("the stop %s declares a change-input exit and has no witness", stop.Code)
		case witness.prove == nil && (witness.why == "" || typed[stop.Code]):
			t.Errorf("the stop %s is raised with typed exits, so its witness must drive to it and prove its edit admitted", stop.Code)
		case witness.prove != nil:
			t.Run(stop.Code, witness.prove)
		}
	}
	for key := range changeInputWitnesses {
		if !used[key] {
			t.Errorf("the witness %s covers no stop that declares a change-input exit", key)
		}
	}
}

func typedRaises(t *testing.T) map[string]bool {
	t.Helper()
	files := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var parsed []*ast.File
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			file, err := parser.ParseFile(files, entry.Name(), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			parsed = append(parsed, file)
		}
	}
	names := map[string]string{}
	for _, file := range parsed {
		ast.Inspect(file, func(node ast.Node) bool {
			spec, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for index, value := range spec.Values {
				literal, ok := value.(*ast.CompositeLit)
				if !ok || index >= len(spec.Names) {
					continue
				}
				for _, element := range literal.Elts {
					field, ok := element.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, named := field.Key.(*ast.Ident)
					code, literal := field.Value.(*ast.BasicLit)
					if named && literal && key.Name == "Code" {
						names[spec.Names[index].Name], _ = strconv.Unquote(code.Value)
					}
				}
			}
			return true
		})
	}
	typed := map[string]bool{}
	for _, file := range parsed {
		ast.Inspect(file, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "FailWith" {
					if receiver, ok := selector.X.(*ast.Ident); ok && names[receiver.Name] != "" {
						typed[names[receiver.Name]] = true
					}
				}
			}
			return true
		})
	}
	return typed
}

// proveNarrowedChangesAdmitted drives apply.input-changed over edits with and
// without a claimed addition; each change-input exit it raises names edits
// that, applied to the input, leave an additive apply the engine admits.
func proveNarrowedChangesAdmitted(t *testing.T) {
	for name, test := range map[string]struct {
		before, after []api.Object
		offered       bool
	}{
		"a changed object beside an addition": {before: []api.Object{serverObject("s", "v1")}, after: []api.Object{serverObject("s", "v2"), addonBinding("cluster", "nmstate")}, offered: true},
		"an unclaimed object beside an addition": {before: []api.Object{serverObject("s", "v1")},
			after: []api.Object{serverObject("s", "v1"), serverObject("t", "v1"), addonBinding("cluster", "nmstate")}, offered: true},
		"a removed object beside an addition": {before: []api.Object{serverObject("s", "v1"), serverObject("t", "v1")},
			after: []api.Object{serverObject("s", "v1"), addonBinding("cluster", "nmstate")}, offered: true},
		"a changed object alone": {before: []api.Object{serverObject("s", "v1")}, after: []api.Object{serverObject("s", "v2")}},
		"an unnamed Secret beside an addition": {before: []api.Object{serverObject("s", "v1")},
			after: []api.Object{serverObject("s", "v2"), addonBinding("cluster", "nmstate"), witnessSecret("unrelated")}, offered: true},
		"an added Secret beside a changed object": {before: []api.Object{serverObject("s", "v1")}, after: []api.Object{serverObject("s", "v2"), witnessSecret("x")}},
		"a claimed and an unclaimed edit of one object": {before: []api.Object{serverObject("s", "v1"), addonBinding("cluster", "nmstate")},
			after: []api.Object{serverObject("s", "v1"), addonBinding("cluster-b", "nmstate", "metallb")}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, test.before...)
			f.root(t)
			f.publish("rev-2", test.after...)
			_, err := apply(f.harness)
			reported := refusedAs(t, err, applyInputChanged)
			var edits []diagnostics.Exit
			for _, exit := range reported.Exits {
				if exit.Kind == diagnostics.ExitChangeInput {
					edits = append(edits, exit)
				}
			}
			for _, exit := range edits {
				f.publish("rev-3", narrowedInput(t, test.before, test.after, exit.Args)...)
				result, err := apply(f.harness)
				if err != nil || result.Receipt.State != "done" {
					t.Fatalf("the input narrowed by %q was not admitted: %+v (%+v)", renderExit(testContextName, exit), result, diagnostics.Of(err))
				}
				if head, _ := headPlan(t, f.harness); head.Predecessor == "" {
					t.Fatalf("the input narrowed by %q ran no additive apply", renderExit(testContextName, exit))
				}
			}
			if (len(edits) != 0) != test.offered {
				t.Fatalf("the refusal offers the change-input exits %+v", edits)
			}
		})
	}
}

// narrowedInput applies the edits a change-input exit names to after: remove
// drops the object, restore and revert put back the object before declared.
// The witnesses' edits touch whole objects, so an object-level edit is exact.
func narrowedInput(t *testing.T, before, after []api.Object, edits []string) []api.Object {
	t.Helper()
	held := map[string]api.Object{}
	for _, object := range before {
		held[object.Identity()] = object
	}
	narrowed := slices.Clone(after)
	for _, edit := range edits {
		action, target, _ := strings.Cut(edit, " ")
		identity, _, _ := strings.Cut(target, " ")
		narrowed = slices.DeleteFunc(narrowed, func(object api.Object) bool { return object.Identity() == identity })
		switch action {
		case inputRemove:
		case inputRestore, inputRevert:
			object, found := held[identity]
			if !found {
				t.Fatalf("the edit %q names no object the frozen input declared", edit)
			}
			narrowed = append(narrowed, object)
		default:
			t.Fatalf("the edit %q has no action", edit)
		}
	}
	return narrowed
}

func witnessSecret(name string) api.Object {
	return api.NewObject(api.Secret, name, api.Value{}, api.MapValue(api.FieldValue{Name: "type", Value: api.StringValue("token")}))
}
