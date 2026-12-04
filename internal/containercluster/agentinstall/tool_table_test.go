package agentinstall

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	collectionPath   = "collections/ansible_collections/bootwright/core/"
	rolePath         = collectionPath + "roles/containercluster_install_agent/tasks/"
	playbookPath     = collectionPath + "playbooks/containercluster/install_"
	removalGuard     = "not (containercluster_install_agent_observes_removal | bool)"
	installAgentRole = "bootwright.core.containercluster_install_agent"
)

var (
	installerPattern = toolPattern("installer", "openshiftinstall")
	clientPattern    = toolPattern("client", "oc")
)

func toolPattern(variable, material string) *regexp.Regexp {
	return regexp.MustCompile(`containercluster_install_agent_` + variable + `\b|material(\.|\[["']|\.get\(["'])` + material + `\b`)
}

// resolvedFor runs one operation of the install capability with a locator that
// publishes nothing and returns the executables it asked for.
func resolvedFor(t *testing.T, run func(InstallCapability, lifecycle.Execution) error) []string {
	t.Helper()
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	asked := []string{}
	execution.LocateTool = func(_ context.Context, tool evidence.InstalledTool) (string, error) {
		asked = append(asked, tool.Executable)
		return "/published/" + tool.Executable, nil
	}
	_ = run(NewInstall(&fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: installEvidence(t, testDigest, nil)}}), execution)
	return asked
}

// A removal's observation reads the media each node presents and runs neither
// cluster read, so it resolves no executable, and a context whose retained
// client area lacks oc still resolves it.
func TestARemovalObservationResolvesNoTool(t *testing.T) {
	execution, _ := installExecution(t, singleNodeCatalog(), testDigest)
	execution.LocateTool = func(_ context.Context, tool evidence.InstalledTool) (string, error) {
		return "", errors.New("missing " + tool.Executable)
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: installEvidence(t, testDigest, nil)}}
	if _, err := NewInstall(runner).ObserveRemoval(context.Background(), execution); err != nil {
		t.Fatalf("a removal observation with no tool resolvable failed: %v", err)
	}
	if len(runner.requests) != 1 {
		t.Fatalf("adapter invocations = %d", len(runner.requests))
	}
}

// Each operation resolves exactly the executables its row of operationTools
// declares, in that order.
func TestEachOperationResolvesTheToolsItsRowDeclares(t *testing.T) {
	calls := map[string]func(InstallCapability, lifecycle.Execution) error{
		"apply": func(c InstallCapability, e lifecycle.Execution) error {
			_, err := c.Apply(context.Background(), e)
			return err
		},
		"destroy": func(c InstallCapability, e lifecycle.Execution) error {
			_, err := c.Destroy(context.Background(), e)
			return err
		},
		"observe": func(c InstallCapability, e lifecycle.Execution) error {
			_, err := c.Observe(context.Background(), e)
			return err
		},
		"observe-removal": func(c InstallCapability, e lifecycle.Execution) error {
			_, err := c.ObserveRemoval(context.Background(), e)
			return err
		},
	}
	for _, operation := range runs {
		call, ok := calls[operation]
		if !ok {
			t.Fatalf("no call for operation %q", operation)
		}
		row, ok := operationTools[operation]
		if !ok {
			t.Fatalf("operationTools has no row for %q", operation)
		}
		if asked := resolvedFor(t, call); !slices.Equal(asked, row.executables) {
			t.Errorf("%s resolved %v, its row declares %v", operation, asked, row.executables)
		}
	}
	if len(operationTools) != len(runs) {
		t.Errorf("operationTools holds %d rows for %d runs", len(operationTools), len(runs))
	}
}

// A row the table lacks is a defect of the build: it refuses as an
// unconfigured adapter before any tool is resolved or the runner is called.
func TestAnOperationWithNoToolRowRefusesAsAnUnconfiguredAdapter(t *testing.T) {
	execution, request := installExecution(t, singleNodeCatalog(), testDigest)
	asked := []string{}
	execution.LocateTool = func(_ context.Context, tool evidence.InstalledTool) (string, error) {
		asked = append(asked, tool.Executable)
		return "/published/" + tool.Executable, nil
	}
	runner := &fakeRunner{}
	_, err := NewInstall(runner).run(context.Background(), execution, "unlisted", request)
	ds := diagnostics.Of(err)
	if len(ds) != 1 || ds[0].Code != openshiftAdapterUnconfigured.Code || len(asked) != 0 || len(runner.requests) != 0 {
		t.Fatalf("an operation with no row = %v, tools %v, runs %d", err, asked, len(runner.requests))
	}
}

// The role walk: the executables a task of each entry point references are
// exactly the ones the operation's row declares, so the table cannot drift
// from what the role runs. A task a removal observation's guard skips is not
// walked for it.
func TestOperationToolRowsMatchWhatTheRoleRuns(t *testing.T) {
	for operation, row := range operationTools {
		entry, removal := operation, operation == "observe-removal"
		if removal {
			entry = "observe"
		}
		data, ok := ansible.Assets()[playbookPath+entry+".yml"]
		if !ok {
			t.Fatalf("the embedded collection carries no install_%s.yml playbook", entry)
		}
		walk := roleWalk{t: t, load: loadAsset, removal: removal, used: map[string]bool{}}
		walk.playbook(data)
		want := map[string]bool{}
		for _, executable := range row.executables {
			want[executable] = true
		}
		if fmt.Sprint(walk.used) != fmt.Sprint(want) {
			t.Errorf("%s: the role runs %v, its row declares %v", operation, walk.used, want)
		}
	}
}

func loadAsset(file string) ([]byte, bool) {
	data, ok := ansible.Assets()[rolePath+path.Clean(file)]
	return data, ok
}

// roleWalk follows the tasks one entry point of the install role runs and
// records which of the executables the table declares they reference.
type roleWalk struct {
	t       *testing.T
	load    func(string) ([]byte, bool)
	removal bool
	used    map[string]bool
}

func (w roleWalk) playbook(data []byte) {
	w.t.Helper()
	var plays []struct {
		Roles     []any            `yaml:"roles"`
		PreTasks  []map[string]any `yaml:"pre_tasks"`
		Tasks     []map[string]any `yaml:"tasks"`
		PostTasks []map[string]any `yaml:"post_tasks"`
		Handlers  []map[string]any `yaml:"handlers"`
	}
	if err := yaml.Unmarshal(data, &plays); err != nil {
		w.t.Fatal(err)
	}
	for _, play := range plays {
		if len(play.Roles) != 0 {
			w.t.Fatal("a play lists roles, which the role walk does not follow")
		}
		for _, tasks := range [][]map[string]any{play.PreTasks, play.Tasks, play.PostTasks, play.Handlers} {
			w.list(tasks)
		}
	}
}

func (w roleWalk) file(name string) {
	w.t.Helper()
	data, ok := w.load(name)
	if !ok {
		w.t.Fatalf("the embedded collection carries no role task file %s", name)
	}
	var tasks []map[string]any
	if err := yaml.Unmarshal(data, &tasks); err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	w.list(tasks)
}

func (w roleWalk) list(tasks []map[string]any) {
	w.t.Helper()
	for _, task := range tasks {
		if w.skipped(task) {
			continue
		}
		flat := map[string]any{}
		for key, value := range task {
			switch key {
			case "block", "rescue", "always":
				var children []map[string]any
				raw, _ := yaml.Marshal(value)
				if err := yaml.Unmarshal(raw, &children); err != nil {
					w.t.Fatal(err)
				}
				w.list(children)
			default:
				flat[key] = value
			}
		}
		text := fmt.Sprint(flat)
		if installerPattern.MatchString(text) {
			w.used[installerTool] = true
		}
		if clientPattern.MatchString(text) {
			w.used[ocExecutable] = true
		}
		for _, module := range []string{"import_tasks", "include_tasks"} {
			switch included := moduleArgument(task, module).(type) {
			case string:
				w.file(included)
			case map[string]any:
				if file, ok := included["file"].(string); ok {
					w.file(file)
				}
			}
		}
		for _, module := range []string{"import_role", "include_role"} {
			if arguments, ok := moduleArgument(task, module).(map[string]any); ok {
				w.role(arguments)
			}
		}
	}
}

// role admits an included role only when it is the install role's own entry
// point or one the tool-free list names, which TestToolFreeRolesReferenceNoInstallTool
// proves.
func (w roleWalk) role(arguments map[string]any) {
	w.t.Helper()
	name, _ := arguments["name"].(string)
	if name == installAgentRole {
		if from, ok := arguments["tasks_from"].(string); ok && !strings.Contains(from, "{{") {
			w.file(from + ".yml")
			return
		}
		w.t.Fatalf("an included install role entry %v cannot be resolved", arguments)
	}
	if !toolFreeRole(strings.TrimPrefix(name, "bootwright.core.")) {
		w.t.Fatalf("the install role includes %q, which is not on the tool-free list", name)
	}
}

func moduleArgument(task map[string]any, module string) any {
	if value, ok := task["ansible.builtin."+module]; ok {
		return value
	}
	return task[module]
}

// skipped is true for a task the removal observation's guard keeps from
// running: the guard alone, or one element of a list of conditions that all
// must hold. A condition that merely mentions the guard is not skipped.
func (w roleWalk) skipped(task map[string]any) bool {
	if !w.removal {
		return false
	}
	switch when := task["when"].(type) {
	case string:
		return strings.TrimSpace(when) == removalGuard
	case []any:
		for _, condition := range when {
			if text, ok := condition.(string); ok && strings.TrimSpace(text) == removalGuard {
				return true
			}
		}
	}
	return false
}

// toolFreeRole names the roles the install role may include without the walk
// following them: the substrate arms and what they include, and the artifact
// listener proof.
func toolFreeRole(name string) bool {
	return strings.HasPrefix(name, "substrate_") || name == "machine_ssh_identity" || name == "infrastructureservices_artifact_listener"
}

var includedRole = regexp.MustCompile(`(?m)^\s*name:\s*['"]?bootwright\.core\.([a-z_]+)['"]?\s*$`)

// The roles the install role includes without walking them reference no
// install tool anywhere, and include only roles of the same list.
func TestToolFreeRolesReferenceNoInstallTool(t *testing.T) {
	checked := 0
	for file, data := range ansible.Assets() {
		rest, ok := strings.CutPrefix(file, collectionPath+"roles/")
		if !ok {
			continue
		}
		role, _, _ := strings.Cut(rest, "/")
		if !toolFreeRole(role) {
			continue
		}
		checked++
		text := string(data)
		if installerPattern.MatchString(text) || clientPattern.MatchString(text) {
			t.Errorf("%s references an install tool, so the role %s is not tool-free", file, role)
		}
		for _, match := range includedRole.FindAllStringSubmatch(text, -1) {
			if !toolFreeRole(match[1]) {
				t.Errorf("%s includes the role %s, which is not on the tool-free list", file, match[1])
			}
		}
	}
	if checked == 0 {
		t.Fatal("no tool-free role file was checked")
	}
}

// The walk reads a task's guard and a tool's spelling strictly: a condition
// that only mentions the removal guard still runs, and every spelling of the
// material lookup is a reference.
func TestTheRoleWalkReadsGuardsAndSpellingsStrictly(t *testing.T) {
	walk := func(removal bool, tasks string) map[string]bool {
		w := roleWalk{t: t, load: func(string) ([]byte, bool) { return nil, false }, removal: removal, used: map[string]bool{}}
		var list []map[string]any
		if err := yaml.Unmarshal([]byte(tasks), &list); err != nil {
			t.Fatal(err)
		}
		w.list(list)
		return w.used
	}
	for name, test := range map[string]struct {
		removal bool
		tasks   string
		want    map[string]bool
	}{
		"the exact guard skips the task":              {true, "- name: x\n  when: not (containercluster_install_agent_observes_removal | bool)\n  ansible.builtin.debug:\n    msg: '{{ containercluster_install_agent_client }}'\n", map[string]bool{}},
		"a list holding the guard skips it":           {true, "- name: x\n  when:\n    - a\n    - not (containercluster_install_agent_observes_removal | bool)\n  ansible.builtin.debug:\n    msg: '{{ containercluster_install_agent_client }}'\n", map[string]bool{}},
		"a condition containing the guard still runs": {true, "- name: x\n  when: not (containercluster_install_agent_observes_removal | bool) or other\n  ansible.builtin.debug:\n    msg: '{{ containercluster_install_agent_client }}'\n", map[string]bool{ocExecutable: true}},
		"the guard skips nothing outside a removal":   {false, "- name: x\n  when: not (containercluster_install_agent_observes_removal | bool)\n  ansible.builtin.debug:\n    msg: '{{ containercluster_install_agent_client }}'\n", map[string]bool{ocExecutable: true}},
		"a get lookup of oc":                          {false, "- name: x\n  ansible.builtin.debug:\n    msg: \"{{ bootwright_cluster_install_material.get('oc') }}\"\n", map[string]bool{ocExecutable: true}},
		"a quoted index of the installer":             {false, "- name: x\n  ansible.builtin.debug:\n    msg: \"{{ bootwright_cluster_install_material[\\\"openshiftinstall\\\"] }}\"\n", map[string]bool{installerTool: true}},
		"a single-quoted index of oc":                 {false, "- name: x\n  ansible.builtin.debug:\n    msg: \"{{ bootwright_cluster_install_material['oc'] }}\"\n", map[string]bool{ocExecutable: true}},
	} {
		if got := walk(test.removal, test.tasks); fmt.Sprint(got) != fmt.Sprint(test.want) {
			t.Errorf("%s: walk found %v, want %v", name, got, test.want)
		}
	}
}
