package architecture_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The rows a tracked source maps to: three of the architecture.md language
// table, and the repository tools its section states beside the table.
const (
	rowPython         = "Python in the collection"
	rowShell          = "Shell"
	rowCaseRenderer   = "Case renderer"
	rowCaseWorkload   = "Case workload"
	rowRepositoryTool = "Repository tool"

	collectionPlugins = "ansible/collections/ansible_collections/bootwright/core/plugins/"
	scriptsRoot       = "scripts/"
	toolsRoot         = "scripts/tools/"
	scanRecordsRoot   = toolsRoot + "clientassets/scanrecords/"
	e2eRoot           = "e2e/"
	examplesRoot      = "examples/"

	caseRendererShebang = "#!/usr/bin/env bash"
	caseWorkloadShebang = "#!/bin/bash"
)

// toolDataSuffixes are the pinned data files a repository tool reads beside its code:
// locks, requirements and the tool's own page, which are not executable source.
var toolDataSuffixes = []string{".json", ".txt", ".md", "go.mod", "go.sum"}

func isScript(name, firstLine string) bool {
	return strings.HasPrefix(firstLine, "#!") || slices.ContainsFunc([]string{".sh", ".bash", ".py"}, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
}

func inSourceRoot(name string) bool {
	return slices.ContainsFunc([]string{collectionPlugins, scriptsRoot, e2eRoot, examplesRoot}, func(root string) bool { return strings.HasPrefix(name, root) })
}

// sourceRow maps one tracked file under the collection's plugins, scripts/,
// e2e/ or examples/ to the language row that holds it, from its path and first
// line, or reports that no row does. A file under e2e/ or examples/ is a
// source only when it is a script; a bash script directly under e2e/ and a
// Python file or bash script directly under e2e/<case>/app/ have a row. A
// file outside every root is not a source of this map.
func sourceRow(name, firstLine string) (row string, mapped bool) {
	switch {
	case strings.HasPrefix(name, e2eRoot), strings.HasPrefix(name, examplesRoot):
		if !isScript(name, firstLine) {
			return "", true
		}
		if isCaseWorkload(name) {
			return rowCaseWorkload, strings.HasSuffix(name, ".py") || firstLine == caseWorkloadShebang
		}
		return rowCaseRenderer, strings.HasPrefix(name, e2eRoot) && !strings.Contains(strings.TrimPrefix(name, e2eRoot), "/") && firstLine == caseRendererShebang
	case strings.HasPrefix(name, collectionPlugins):
		return rowPython, strings.HasSuffix(name, ".py")
	case strings.HasPrefix(name, toolsRoot):
		if strings.HasSuffix(name, ".py") || strings.HasSuffix(name, ".go") && strings.Contains(strings.TrimPrefix(name, toolsRoot), "/") {
			return rowRepositoryTool, true
		}
		// The scanner consumes these generated inputs as pinned data.
		if entry, found := strings.CutPrefix(name, scanRecordsRoot); found && !strings.Contains(entry, "/") &&
			(strings.HasSuffix(entry, ".json.gz") || strings.HasSuffix(entry, ".gomod")) {
			return rowRepositoryTool, true
		}
		return rowRepositoryTool, slices.ContainsFunc(toolDataSuffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
	case strings.HasPrefix(name, scriptsRoot):
		return rowShell, firstLine == "#!/bin/sh" ||
			name == "scripts/capture-host-facts" && firstLine == caseRendererShebang
	}
	return "", true
}

// isCaseWorkload reports a file directly under e2e/<case>/app/.
func isCaseWorkload(name string) bool {
	parts := strings.Split(strings.TrimPrefix(name, e2eRoot), "/")
	return strings.HasPrefix(name, e2eRoot) && len(parts) == 3 && parts[0] != "" && parts[1] == "app" && parts[2] != ""
}

// unmappedSources lists each tracked source under the collection's plugins,
// scripts/, e2e/ and examples/ that no language row holds, in the order given.
func unmappedSources(files []string, firstLine func(string) string) []string {
	var unmapped []string
	for _, name := range files {
		if !inSourceRoot(name) {
			continue
		}
		if _, mapped := sourceRow(name, firstLine(name)); !mapped {
			unmapped = append(unmapped, name)
		}
	}
	return unmapped
}

func firstLineOf(root string) func(string) string {
	return func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return ""
		}
		line, _, _ := strings.Cut(string(data), "\n")
		return line
	}
}

// TestEveryCollectionAndScriptSourceMapsToALanguageRow holds new logic to the
// language table: a plugin that is not Python, a script that is not POSIX
// shell, a tool file that is neither Python nor pinned data, and a script
// under e2e/ or examples/ other than the bash case renderer or a case
// workload have no row. The owner-run host facts capture is the named Bash
// script under scripts/.
func TestEveryCollectionAndScriptSourceMapsToALanguageRow(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, name := range unmappedSources(repositoryFiles(t), firstLineOf(root)) {
		t.Errorf("%s maps to no row of the specs/architecture.md language table: a collection plugin is a .py file, a script under scripts/ starts with #!/bin/sh except the host facts capture, and a file under scripts/tools/ is Python, a Go package of the tools module or pinned data. Under e2e/ or examples/, the supported scripts are the Bash case renderer and Python or #!/bin/bash workloads in e2e/<case>/app/", name)
	}
}

// TestLanguageRowsNameTheRowsTheMapUses keeps the map and the spec together:
// the table holds each row the map names, and the section states the
// repository-tool rule once.
func TestLanguageRowsNameTheRowsTheMapUses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n### Language responsibility\n")
	if !found {
		t.Fatal("specs/architecture.md has no Language responsibility section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, row := range []string{rowPython, rowShell, rowCaseRenderer, rowCaseWorkload} {
		if !strings.Contains(section, "\n| "+row+" |") {
			t.Errorf("the Language responsibility table has no %s row, which the source map uses", row)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(section), " "), "Repository tools under `scripts/tools/`") {
		t.Error("the Language responsibility section does not state the repository-tool rule the source map uses")
	}
}

func TestSourceMapRefusesAnUnmappedFile(t *testing.T) {
	lines := map[string]string{
		"scripts/go":                                "#!/bin/sh",
		"scripts/bash-script":                       "#!/usr/bin/env bash",
		"scripts/python-script":                     "#!/usr/bin/env python3",
		"scripts/hooks/stop-check":                  "#!/bin/sh",
		"scripts/tools/focus.py":                    "\"\"\"Launcher.\"\"\"",
		"scripts/tools/ansible-requirements.txt":    "",
		"scripts/tools/go.mod":                      "",
		"scripts/tools/launcher.rb":                 "",
		"scripts/tools/runtimewheels/main.go":       "// Command runtimewheels places the wheels.",
		"scripts/tools/loose.go":                    "package tools",
		collectionPlugins + "modules/a.py":          "",
		collectionPlugins + "modules/a.yml":         "",
		collectionPlugins + "module_utils/b.sh":     "#!/bin/sh",
		"internal/anything/outside.rb":              "",
		"ansible/collections/other/plugins/x.rb":    "",
		"specs/architecture.md":                     "",
		"scripts/tools/ansible-test-artifacts.json": "",
		scanRecordsRoot + "helm.json.gz":            "",
		scanRecordsRoot + "virtctl.gomod":           "",
		scanRecordsRoot + "nested/helm.json.gz":     "",
		scanRecordsRoot + "unknown.gz":              "",
		"scripts/tools/unknown.json.gz":             "",
		"e2e/render.sh":                             caseRendererShebang,
		"e2e/README.md":                             "# End-to-end cases",
		"e2e/lab-rhel/runbook.md":                   "",
		"e2e/lab-rhel/templates/_helpers.tpl":       "",
		"e2e/check.sh":                              "#!/bin/sh",
		"e2e/prepare":                               "#!/usr/bin/env python3",
		"e2e/lab-rhel/helper.sh":                    caseRendererShebang,
		"e2e/lab-rhel/app/server.py":                "\"\"\"Sample server.\"\"\"",
		"e2e/lab-rhel/app/setup.sh":                 caseWorkloadShebang,
		"e2e/lab-rhel/app/setup-sh.sh":              "#!/bin/sh",
		"e2e/lab-rhel/app/nested/client.py":         "",
		"e2e/app/client.py":                         "",
		"examples/ceph/app/server.py":               "",
		"examples/README.md":                        "",
		"examples/ceph/cluster.yaml":                "",
		"examples/run.sh":                           caseRendererShebang,
	}
	var files []string
	for name := range lines {
		files = append(files, name)
	}
	slices.Sort(files)
	got := unmappedSources(files, func(name string) string { return lines[name] })
	want := []string{
		collectionPlugins + "module_utils/b.sh",
		collectionPlugins + "modules/a.yml",
		"e2e/app/client.py",
		"e2e/check.sh",
		"e2e/lab-rhel/app/nested/client.py",
		"e2e/lab-rhel/app/setup-sh.sh",
		"e2e/lab-rhel/helper.sh",
		"e2e/prepare",
		"examples/ceph/app/server.py",
		"examples/run.sh",
		"scripts/bash-script",
		"scripts/python-script",
		scanRecordsRoot + "nested/helm.json.gz",
		scanRecordsRoot + "unknown.gz",
		"scripts/tools/launcher.rb",
		"scripts/tools/loose.go",
		"scripts/tools/unknown.json.gz",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("unmapped = %q, want %q", got, want)
	}
}
