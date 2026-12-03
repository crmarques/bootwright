package architecture_test

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var (
	decisionTokenPattern = regexp.MustCompile(`\bO?D[0-9]+\b|\bM[0-9]+[a-e]?\b|\bX[0-9]+\b|\bB[0-9]+(?:\.[0-9]+|\s+clause\b)`)
	backupRestorePattern = regexp.MustCompile(`(?i)\brestor\w*\b[^.;]*\bbackup\b|\bbackup\b[^.;]*\brestor\w*\b`)
	formatVerbPattern    = regexp.MustCompile(`%(\[[0-9]+\])?[-+# 0]*[0-9]*(\.[0-9]*)?[a-zA-Z]`)
	recordRestorePattern = regexp.MustCompile(`(?i)\brestor\w*\s+(the|its)\s+((original|recorded|retained|owning|context)\b|(\w+\s+){0,2}(store|records?|evidence|proofs?|custody|binding|keyring|receipts?)\b)`)
	vendorReleasePattern = regexp.MustCompile(`(?i)\bIBM(?: Storage Ceph)?\s+v?[0-9]+(?:\.[0-9]+)+|\btech(?:nology)?\s+preview\b|\bpinned release\b|\bv?[0-9]+\.[0-9]+\.[0-9]+-[0-9]+(?:\.el[0-9]+(?:cp)?)?\b`)
)

const foldedValue = "value"

type operatorString struct {
	path   string
	line   int
	text   string
	folded bool
}

const pythonLiteralScript = `
import ast, json, pathlib, sys

root = pathlib.Path(sys.argv[1])
for path in sorted(root.glob("ansible/collections/ansible_collections/*/*/plugins/**/*.py")):
    tree = ast.parse(path.read_text(encoding="utf-8"), filename=str(path))
    docstrings = set()
    for node in ast.walk(tree):
        if isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef)) and node.body:
            first = node.body[0]
            if isinstance(first, ast.Expr) and isinstance(first.value, ast.Constant) and isinstance(first.value.value, str):
                docstrings.add(id(first.value))
    relative = path.relative_to(root).as_posix()
    for node in ast.walk(tree):
        if isinstance(node, ast.Constant) and isinstance(node.value, str) and id(node) not in docstrings:
            print(json.dumps({"path": relative, "line": node.lineno, "text": node.value}))
`

var (
	operatorStringsOnce   sync.Once
	operatorStringsFound  []operatorString
	operatorStringsFailed error
)

func operatorStrings(t *testing.T) []operatorString {
	t.Helper()
	operatorStringsOnce.Do(func() {
		operatorStringsFound, operatorStringsFailed = scanOperatorStrings(filepath.Join("..", ".."))
	})
	if operatorStringsFailed != nil {
		t.Fatal(operatorStringsFailed)
	}
	var literals []operatorString
	for _, literal := range operatorStringsFound {
		if !literal.folded {
			literals = append(literals, literal)
		}
	}
	return literals
}

func foldedOperatorStrings(t *testing.T) []operatorString {
	t.Helper()
	operatorStrings(t)
	return operatorStringsFound
}

func scanOperatorStrings(root string) ([]operatorString, error) {
	found, err := goOperatorStrings(root)
	if err != nil {
		return nil, err
	}
	python, err := pythonOperatorStrings(root)
	if err != nil {
		return nil, err
	}
	return append(found, python...), nil
}

func goOperatorStrings(root string) ([]operatorString, error) {
	var found []operatorString
	fileSet := token.NewFileSet()
	for _, directory := range []string{"api", "internal", "ansible", filepath.Join("cmd", "bootwright")} {
		err := walkSource(root, directory, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			syntax, err := parser.ParseFile(fileSet, path, nil, 0)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			literals, err := goFileStrings(fileSet, syntax, filepath.ToSlash(relative))
			found = append(found, literals...)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func goFileStrings(fileSet *token.FileSet, syntax *ast.File, relative string) ([]operatorString, error) {
	var found []operatorString
	var err error
	imports := map[*ast.BasicLit]bool{}
	for _, spec := range syntax.Imports {
		imports[spec.Path] = true
	}
	folded := map[*ast.BinaryExpr]bool{}
	ast.Inspect(syntax, func(node ast.Node) bool {
		if sum, ok := node.(*ast.BinaryExpr); ok && sum.Op == token.ADD && !folded[sum] {
			if text, literal := foldSum(sum, folded); literal {
				found = append(found, operatorString{path: relative, line: fileSet.Position(sum.Pos()).Line, text: text, folded: true})
			}
			return true
		}
		literal, ok := node.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING || imports[literal] {
			return true
		}
		text, unquoteErr := strconv.Unquote(literal.Value)
		if unquoteErr != nil {
			err = unquoteErr
			return false
		}
		found = append(found, operatorString{path: relative, line: fileSet.Position(literal.Pos()).Line, text: text})
		return true
	})
	return found, err
}

func foldSum(expression ast.Expr, folded map[*ast.BinaryExpr]bool) (string, bool) {
	switch operand := ast.Unparen(expression).(type) {
	case *ast.BinaryExpr:
		if operand.Op != token.ADD {
			return foldedValue, false
		}
		folded[operand] = true
		left, leftLiteral := foldSum(operand.X, folded)
		right, rightLiteral := foldSum(operand.Y, folded)
		return left + right, leftLiteral || rightLiteral
	case *ast.BasicLit:
		if text, err := strconv.Unquote(operand.Value); err == nil && operand.Kind == token.STRING {
			return text, true
		}
	}
	return foldedValue, false
}

func pythonOperatorStrings(root string) ([]operatorString, error) {
	output, err := exec.Command("python3", "-I", "-B", "-c", pythonLiteralScript, root).Output()
	if err != nil {
		return nil, fmt.Errorf("scanning the collection's string literals: %w", err)
	}
	var found []operatorString
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line == "" {
			continue
		}
		var literal operatorString
		var record struct {
			Path string `json:"path"`
			Line int    `json:"line"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			return nil, err
		}
		literal = operatorString{path: record.Path, line: record.Line, text: record.Text}
		found = append(found, literal)
	}
	return found, nil
}

func operatorStringViolations(literals []operatorString, pattern *regexp.Regexp, rule string) []string {
	var violations []string
	for _, literal := range literals {
		if match := pattern.FindString(literal.text); match != "" {
			violations = append(violations, fmt.Sprintf("%s:%d: product string %q names %s %q; name the object, that Bootwright does not realize it and the next step, and at most its backlog item", literal.path, literal.line, literal.text, rule, match))
		}
	}
	sort.Strings(violations)
	return violations
}

func requireOperatorStringScanned(t *testing.T, literals []operatorString, path string) {
	t.Helper()
	for _, literal := range literals {
		if literal.path == path {
			return
		}
	}
	t.Fatalf("the scan never read a literal of %s", path)
}

func TestOperatorStringsNameNoDecisionOrQuestionID(t *testing.T) {
	literals := operatorStrings(t)
	requireOperatorStringScanned(t, literals, "internal/storage/cephcluster/native_nfs.go")
	requireOperatorStringScanned(t, literals, "ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native.py")
	for _, violation := range operatorStringViolations(literals, decisionTokenPattern, "a decision, question, milestone or slice ID") {
		t.Error(violation)
	}
}

func TestRefusalsNameNoVendorRelease(t *testing.T) {
	literals := operatorStrings(t)
	requireOperatorStringScanned(t, literals, "internal/storage/ceph/materials.go")
	for _, violation := range operatorStringViolations(literals, vendorReleasePattern, "a vendor release or support status") {
		t.Error(violation)
	}
}

func TestOperatorStringGuardsTellReplayedWordingFromItemNames(t *testing.T) {
	forbiddenIDs := []string{
		"NFSv3 is parked by D156 (OD26)",
		"NFSv3 is parked in M2d (B78)",
		"B489 (X57) derives the data-pool caps",
		"the member is refused (D155 clause 9)",
		"see (D152.2)",
		"B81 clause 3",
	}
	forbiddenReleases := []string{
		"pinned release",
		"the cluster was not bootstrapped by Bootwright's pinned release",
		"IBM Storage Ceph 9.9.1",
		"IBM 9.9.1 documents",
		"Technology Preview",
		"NFS RDMA is a tech preview",
		"20.2.1-405.el9cp",
		"v9.9.1-25074",
	}
	allowed := []string{
		"(B78)",
		"waits for B491",
		"parked item B107",
		"IBM Storage Ceph distribution",
		"PowerShell 7.7.0-preview.2",
		"dnf preview",
		"NFS RDMA is not supported by Bootwright yet",
		"the cluster's enable_multiple flag is off; declare one filesystem, or enable the flag outside Bootwright",
	}
	for _, text := range forbiddenIDs {
		if len(operatorStringViolations([]operatorString{{path: "p.go", line: 1, text: text}}, decisionTokenPattern, "rule")) != 1 {
			t.Errorf("%q is not refused as an ID", text)
		}
	}
	for _, text := range forbiddenReleases {
		if len(operatorStringViolations([]operatorString{{path: "p.go", line: 1, text: text}}, vendorReleasePattern, "rule")) != 1 {
			t.Errorf("%q is not refused as a release", text)
		}
	}
	for _, text := range allowed {
		literals := []operatorString{{path: "p.go", line: 1, text: text}}
		for _, pattern := range []*regexp.Regexp{decisionTokenPattern, vendorReleasePattern} {
			if violations := operatorStringViolations(literals, pattern, "rule"); len(violations) != 0 {
				t.Errorf("%q is refused: %v", text, violations)
			}
		}
	}
}

// Bootwright supports no restore of its store, a context's records, a keyring
// or its catalog, so no product string offers one as an exit
// (specs/contexts.md#format-and-restore-boundary).
func TestNoOperatorStringOffersABackupRestore(t *testing.T) {
	literals := operatorStrings(t)
	requireOperatorStringScanned(t, literals, "internal/workspace/contextfs/repository_linux_amd64.go")
	for _, literal := range literals {
		if match := backupRestorePattern.FindString(literal.text); match != "" {
			t.Errorf("%s:%d: product string %q offers a backup restore %q, which no command performs; name a supported exit", literal.path, literal.line, literal.text, match)
		}
	}
	for text, refused := range map[string]bool{
		"restore the whole store from a matching backup":                         true,
		"preserve the entry and restore a matching complete store backup":        true,
		"a store this build created is restored whole from a matching backup":    true,
		"restore the context's keyring from a complete backup, or run status":    true,
		"the captured root backup has no claim identity":                         false,
		"set link-aggregation.mode to active-backup":                             false,
		"delete the context with context delete --purge; a backup is never read": false,
	} {
		if got := backupRestorePattern.MatchString(text); got != refused {
			t.Errorf("%q refused %t, want %t", text, got, refused)
		}
	}
}

// TestNoOperatorStringOffersARecordRestore holds every Go product string,
// runtime remedies passed to Stop.Fail included, to the restore boundary:
// Bootwright restores no store, record, evidence, proof, custody, binding or
// keyring, so no remedy may ask the operator to restore one. A concatenation
// is folded with each non-literal operand read as a word, and so is each fmt
// verb.
func TestNoOperatorStringOffersARecordRestore(t *testing.T) {
	literals := foldedOperatorStrings(t)
	requireOperatorStringScanned(t, literals, "internal/reconciliation/lifecycle/lineage.go")
	for _, literal := range literals {
		if !strings.HasSuffix(literal.path, ".go") {
			continue
		}
		if match := recordRestoreOffer(literal.text); match != "" {
			t.Errorf("%s:%d: product string %q asks for %q, which Bootwright does not support; name a supported exit or pass no remedy to use the catalog's", literal.path, literal.line, literal.text, match)
		}
	}
	for text, refused := range map[string]bool{
		"restore the context store":                                         true,
		"restore the original apply records before continuing removal":      true,
		"restore the original Machine proof before continuing installation": true,
		"restore the original credential custody":                           true,
		"restore its original Secret binding":                               true,
		"restore the recorded binding":                                      true,
		"restore the original apply evidence":                               true,
		"restore the context's keyring, then repeat the operation":          true,
		"restore access to their power state and repeat the command":        false,
		"restore the resource to its declared state outside Bootwright":     false,
		"declare the recorded discovery settings again":                     false,
		"restore the %s records":                                            true,
		"restore %[1]s to its declared state outside Bootwright":            false,
	} {
		if got := recordRestoreOffer(text) != ""; got != refused {
			t.Errorf("%q refused %t, want %t", text, got, refused)
		}
	}
	planted := `package planted

import "fmt"

func remedies(kind string) []string {
	return []string{fmt.Sprintf("restore the %s records", kind), "restore the " + kind + " records", "restore " + ("the " + kind) + " evidence", "declare " + kind + " again"}
}
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "planted.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	found, err := goFileStrings(fileSet, syntax, "planted.go")
	if err != nil {
		t.Fatal(err)
	}
	var refused []string
	for _, literal := range found {
		if recordRestoreOffer(literal.text) != "" {
			refused = append(refused, literal.text)
		}
	}
	want := []string{"restore the %s records", "restore the value records", "restore the value evidence"}
	if !slices.Equal(refused, want) {
		t.Errorf("planted remedies refused %q, want %q", refused, want)
	}
}

func recordRestoreOffer(text string) string {
	return recordRestorePattern.FindString(formatVerbPattern.ReplaceAllString(text, foldedValue))
}
