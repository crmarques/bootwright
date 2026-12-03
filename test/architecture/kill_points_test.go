package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	durableStorePackage = "internal/reconciliation/operationstore"
	killPointsGolden    = "internal/reconciliation/lifecycle/testdata/kill-points.golden"
)

// durableWriteMethods are the operation area's methods that change what it
// holds durably.
var durableWriteMethods = []string{"EnsureDirectory", "WriteExclusive", "Replace", "Append", "RemoveDirectory", "RemoveRecord"}

// killPointRegistry names, by "<file>:<function>", every function of the
// operation store that makes a durable write, and the kill points that judge
// it: a pattern that must match a kill point of the reviewed list the kill
// harness reaches (kill-points.golden), the test that kills there itself, or
// "owed: " and why no kill reaches it yet. A function that gains a durable
// write without an entry, an entry naming no such function, and an entry
// whose pattern no reviewed kill point matches all fail, so every new durable
// write registers its kill points here.
var killPointRegistry = map[string]string{
	// The fault wrapper passes each write to the area beneath it.
	"faults.go:faultingArea.Append":          `^append <op>/`,
	"faults.go:faultingArea.EnsureDirectory": `^ensure <op>`,
	"faults.go:faultingArea.RemoveDirectory": `^remove <op>`,
	"faults.go:faultingArea.RemoveRecord":    "owed: no journey unlinks a record",
	"faults.go:faultingArea.Replace":         `^replace `,
	"faults.go:faultingArea.WriteExclusive":  `^write <op>/`,
	// A receipt per call, a continuation's included (audit 009 P1.1).
	"invocations.go:Store.AdmitApplyInvocation":  `^replace apply-invocations\.json#`,
	"invocations.go:Store.FinishApplyInvocation": `^replace apply-invocations\.json#`,
	"logs.go:AdapterOutput.flush":                "TestAdapterOutputRetriesAFailedPublicationAfterItsDelay",
	"logs.go:Log.Append":                         `^append <op>/blocks/[^/]+/attempt-\d{6}\.jsonl#`,
	"logs.go:Log.Close":                          `^append <op>/operation\.jsonl#`,
	"logs.go:Store.OpenLog":                      `^ensure <op>/blocks/[^/]+#`,
	"store.go:Store.Reclaim":                     `^remove <op>#`,
	"store.go:Store.RecordPreparation":           "owed: the kill host records no preparation",
	"store.go:Store.Register":                    `^write <op>/plan\.json#`,
	"store.go:Store.StartAttempt":                `^write <op>/blocks/[^/]+/attempt-\d{6}\.json#`,
	"store.go:Store.StartResolution":             `^write <op>/blocks/[^/]+/attempt-\d{6}-resolution-\d{6}\.json#`,
	"store.go:Store.UpdateOperation":             `^replace <op>/operation\.json#`,
	"store.go:Store.adopt":                       "TestAStartInterruptedBetweenItsWritesIsAdoptedByTheNext",
	// An outcome, an unknown one after a lost link included (audit 009 P1.8,
	// the lost-link journey).
	"store.go:Store.completeRecord":         `^replace <op>/blocks/[^/]+/attempt-\d{6}(-resolution-\d{6})?\.json#`,
	"store.go:Store.ensureOperation":        `^ensure <op>#`,
	"store.go:Store.publishBlock":           `^replace <op>/blocks/[^/]+/state\.json#`,
	"suspension.go:Store.ClearSuspension":   "owed: no journey suspends a sign-on",
	"suspension.go:Store.PublishSuspension": "owed: no journey suspends a sign-on",
}

// TestEveryDurableWriteHasAKillPoint holds every durable write of the operation
// store to a kill point the harness judges.
func TestEveryDurableWriteHasAKillPoint(t *testing.T) {
	root := os.DirFS(filepath.Join("..", ".."))
	for _, found := range killPointViolations(t, root, killPointRegistry) {
		t.Error(found)
	}
}

// TestTheKillPointRuleFindsPlantedViolations proves the rule against a module
// that plants an unregistered write, a registered one whose pattern reaches no
// kill point, a registered one whose test does not exist, and an entry naming
// no write; a test file, a read and a strings.Replace are not reported.
func TestTheKillPointRuleFindsPlantedViolations(t *testing.T) {
	module := fstest.MapFS{
		durableStorePackage + "/store.go": {Data: []byte(`package operationstore

import (
	"context"
	"strings"
)

type Area interface {
	Read(context.Context, string, int) ([]byte, bool, error)
	Replace(context.Context, string, []byte, []byte) error
	WriteExclusive(context.Context, string, []byte) error
	Append(context.Context, string, []byte) error
}

type Store struct{ area Area }

func (s Store) Judged(ctx context.Context) error { return s.area.Replace(ctx, "index.json", nil, nil) }

func (s Store) Unjudged(ctx context.Context) error { return s.area.WriteExclusive(ctx, "new.json", nil) }

func (s Store) Untested(ctx context.Context) error { return s.area.Append(ctx, "log", nil) }

func (s Store) Unreached(ctx context.Context) error { return s.area.Append(ctx, "other", nil) }

func (s Store) Reads(ctx context.Context) error {
	_, _, err := s.area.Read(ctx, strings.Replace("a", "a", "b", 1), 0)
	return err
}
`)},
		durableStorePackage + "/store_test.go": {Data: []byte(`package operationstore

import "context"

func planted(ctx context.Context, s Store) error { return s.area.Append(ctx, "test", nil) }
`)},
		killPointsGolden: {Data: []byte("a\n  replace index.json#1\n")},
		"internal/reconciliation/lifecycle/kill_test.go": {Data: []byte("package lifecycle\n\nfunc TestKilledThere(t *testing.T) {}\n")},
	}
	registry := map[string]string{
		"store.go:Store.Judged":    `^replace index\.json#`,
		"store.go:Store.Untested":  "TestNoSuchKill",
		"store.go:Store.Unreached": `^append other#`,
		"store.go:Store.Gone":      `^write gone#`,
	}
	got := killPointViolations(t, module, registry)
	want := []string{
		"store.go:Store.Gone is registered but makes no durable write: remove its entry",
		"store.go:Store.Unjudged makes a durable write with no kill point: register it in killPointRegistry",
		"store.go:Store.Unreached names " + "`^append other#`" + ", which no reviewed kill point matches",
		"store.go:Store.Untested names TestNoSuchKill, which no test defines",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("violations = %q, want %q", got, want)
	}
	registry["store.go:Store.Unjudged"] = "TestKilledThere"
	registry["store.go:Store.Untested"] = "TestKilledThere"
	registry["store.go:Store.Unreached"] = `^replace `
	delete(registry, "store.go:Store.Gone")
	if got := killPointViolations(t, module, registry); len(got) != 0 {
		t.Fatalf("a registry naming every write reports %q", got)
	}
}

// killPointViolations names every function of the operation store that makes
// a durable write and the registry does not judge, every entry naming no such
// function, and every entry whose kill points do not exist.
func killPointViolations(t *testing.T, root fs.FS, registry map[string]string) []string {
	t.Helper()
	writers := durableWriters(t, root)
	golden, err := fs.ReadFile(root, killPointsGolden)
	if err != nil {
		t.Fatal(err)
	}
	var points []string
	for _, line := range strings.Split(string(golden), "\n") {
		if point, indented := strings.CutPrefix(line, "  "); indented {
			points = append(points, point)
		}
	}
	tests := definedTests(t, root)
	var found []string
	for _, writer := range writers {
		if _, registered := registry[writer]; !registered {
			found = append(found, writer+" makes a durable write with no kill point: register it in killPointRegistry")
		}
	}
	for writer, judged := range registry {
		switch {
		case !slices.Contains(writers, writer):
			found = append(found, writer+" is registered but makes no durable write: remove its entry")
		case strings.HasPrefix(judged, "owed: "):
			if strings.TrimSpace(strings.TrimPrefix(judged, "owed: ")) == "" {
				found = append(found, writer+" is owed a kill point but names no reason")
			}
		case strings.HasPrefix(judged, "Test"):
			if !tests[judged] {
				found = append(found, writer+" names "+judged+", which no test defines")
			}
		default:
			pattern := regexp.MustCompile(judged)
			if !slices.ContainsFunc(points, pattern.MatchString) {
				found = append(found, writer+" names `"+judged+"`, which no reviewed kill point matches")
			}
		}
	}
	slices.Sort(found)
	return found
}

// durableWriters names, as "<file>:<receiver>.<function>", every production
// function of the operation store that calls a durable write method on a
// value rather than a package.
func durableWriters(t *testing.T, root fs.FS) []string {
	t.Helper()
	entries, err := fs.ReadDir(root, durableStorePackage)
	if err != nil {
		t.Fatal(err)
	}
	var writers []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := fs.ReadFile(root, path.Join(durableStorePackage, name))
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, data, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		imported := map[string]bool{}
		for _, spec := range file.Imports {
			local := path.Base(strings.Trim(spec.Path.Value, `"`))
			if spec.Name != nil {
				local = spec.Name.Name
			}
			imported[local] = true
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil || !writesDurably(function.Body, imported) {
				continue
			}
			writers = append(writers, name+":"+functionName(function))
		}
	}
	slices.Sort(writers)
	return writers
}

func writesDurably(body *ast.BlockStmt, imported map[string]bool) bool {
	writes := false
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return !writes
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !slices.Contains(durableWriteMethods, selector.Sel.Name) {
			return true
		}
		if receiver, named := selector.X.(*ast.Ident); named && imported[receiver.Name] {
			return true
		}
		writes = true
		return false
	})
	return writes
}

func functionName(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return function.Name.Name
	}
	receiver := function.Recv.List[0].Type
	if star, pointer := receiver.(*ast.StarExpr); pointer {
		receiver = star.X
	}
	if generic, indexed := receiver.(*ast.IndexExpr); indexed {
		receiver = generic.X
	}
	if named, ok := receiver.(*ast.Ident); ok {
		return named.Name + "." + function.Name.Name
	}
	return function.Name.Name
}

// definedTests names every Test function the repository's Go test files under
// internal/ define.
func definedTests(t *testing.T, root fs.FS) map[string]bool {
	t.Helper()
	defined := regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(`)
	tests := map[string]bool{}
	err := fs.WalkDir(root, "internal", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(name, "_test.go") {
			return err
		}
		data, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		for _, match := range defined.FindAllSubmatch(data, -1) {
			tests[string(match[1])] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tests
}
