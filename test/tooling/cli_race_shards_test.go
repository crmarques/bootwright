package tooling_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type cliRaceSelection struct {
	run, skip *regexp.Regexp
}

func TestHostedCLIRaceShardsPartitionTheDeclaredTests(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/check.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix struct {
					Group []string
				}
			}
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	groups := map[string]cliRaceSelection{}
	for _, group := range workflow.Jobs["race"].Strategy.Matrix.Group {
		if group == "cli" || strings.HasPrefix(group, "cli-") {
			if _, exists := groups[group]; exists {
				t.Fatalf("the matrix repeats CLI race shard %q", group)
			}
			groups[group] = dryRunCLIShard(t, group)
		}
	}
	if len(groups) < 2 {
		t.Fatalf("the workflow declares only %d CLI race shards", len(groups))
	}
	tests := cliRaceEntrypoints(t)
	counts := map[string]int{}
	for name := range tests {
		var matched []string
		for group, filter := range groups {
			if (filter.run == nil || filter.run.MatchString(name)) && (filter.skip == nil || !filter.skip.MatchString(name)) {
				matched = append(matched, group)
				counts[group]++
			}
		}
		if len(matched) != 1 {
			t.Errorf("%s runs in %v, want exactly one CLI race shard", name, matched)
		}
	}
	for group := range groups {
		if counts[group] == 0 {
			t.Errorf("CLI race shard %q selects no tests", group)
		}
	}
}

func cliRaceEntrypoints(t *testing.T) map[string]bool {
	t.Helper()
	const directory = "../../cmd/bootwright"
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	entrypoint := regexp.MustCompile("^(Test|Fuzz|Example)([^a-z]|$)")
	tests := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(directory, entry.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range file.Decls {
			if f, ok := node.(*ast.FuncDecl); ok && f.Recv == nil && entrypoint.MatchString(f.Name.Name) && f.Name.Name != "TestMain" {
				tests[f.Name.Name] = true
			}
		}
	}
	return tests
}

func dryRunCLIShard(t *testing.T, group string) cliRaceSelection {
	t.Helper()
	command := exec.Command("make", "--no-print-directory", "-n", "race", "RACE_GROUP="+group)
	command.Dir = "../.."
	data, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("resolve CLI race shard %q: %v\n%s", group, err, data)
	}
	selection := cliRaceSelection{}
	flag := regexp.MustCompile(" -(run|skip) '([^']*)'")
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "./scripts/go test -race ") || !strings.HasSuffix(line, " ./cmd/bootwright/...") {
			continue
		}
		for _, match := range flag.FindAllStringSubmatch(line, -1) {
			pattern, err := regexp.Compile(match[2])
			if err != nil {
				t.Fatalf("invalid CLI race shard %q %s expression: %v", group, match[1], err)
			}
			if match[1] == "run" {
				selection.run = pattern
			} else {
				selection.skip = pattern
			}
		}
		return selection
	}
	t.Fatalf("CLI shard %q does not race-test the CLI package: %s", group, data)
	return selection
}
