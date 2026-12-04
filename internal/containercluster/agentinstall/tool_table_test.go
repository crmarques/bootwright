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
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	rolePath      = "collections/ansible_collections/bootwright/core/roles/containercluster_install_agent/tasks/"
	playbookPath  = "collections/ansible_collections/bootwright/core/playbooks/containercluster/install_"
	removalGuard  = "observes_removal | bool"
	clientPattern = `containercluster_install_agent_client|material(\.|\[')oc\b`
)

var installerPattern = regexp.MustCompile(`containercluster_install_agent_installer|material(\.|\[')openshiftinstall\b`)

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
		used := map[string]bool{}
		walkPlaybook(t, entry, removal, used)
		want := map[string]bool{}
		for _, executable := range row.executables {
			want[executable] = true
		}
		if fmt.Sprint(used) != fmt.Sprint(want) {
			t.Errorf("%s: the role runs %v, its row declares %v", operation, used, want)
		}
	}
}

func walkPlaybook(t *testing.T, entry string, removal bool, used map[string]bool) {
	t.Helper()
	data, ok := ansible.Assets()[playbookPath+entry+".yml"]
	if !ok {
		t.Fatalf("the embedded collection carries no install_%s.yml playbook", entry)
	}
	var plays []struct {
		Tasks []map[string]any `yaml:"tasks"`
	}
	if err := yaml.Unmarshal(data, &plays); err != nil {
		t.Fatal(err)
	}
	for _, play := range plays {
		for _, task := range play.Tasks {
			if skipped(task, removal) {
				continue
			}
			if role, ok := task["ansible.builtin.import_role"].(map[string]any); ok {
				if from, ok := role["tasks_from"].(string); ok {
					walkTasks(t, from+".yml", removal, used)
				}
			}
		}
	}
}

func walkTasks(t *testing.T, file string, removal bool, used map[string]bool) {
	t.Helper()
	data, ok := ansible.Assets()[rolePath+path.Clean(file)]
	if !ok {
		t.Fatalf("the embedded collection carries no role task file %s", file)
	}
	var tasks []map[string]any
	if err := yaml.Unmarshal(data, &tasks); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	walkList(t, tasks, removal, used)
}

func walkList(t *testing.T, tasks []map[string]any, removal bool, used map[string]bool) {
	t.Helper()
	for _, task := range tasks {
		if skipped(task, removal) {
			continue
		}
		flat := map[string]any{}
		for key, value := range task {
			switch key {
			case "block", "rescue", "always":
				var children []map[string]any
				raw, _ := yaml.Marshal(value)
				if err := yaml.Unmarshal(raw, &children); err != nil {
					t.Fatal(err)
				}
				walkList(t, children, removal, used)
			default:
				flat[key] = value
			}
		}
		text := fmt.Sprint(flat)
		if installerPattern.MatchString(text) {
			used[installerTool] = true
		}
		if regexp.MustCompile(clientPattern).MatchString(text) {
			used[ocExecutable] = true
		}
		for _, key := range []string{"ansible.builtin.import_tasks", "ansible.builtin.include_tasks"} {
			switch included := task[key].(type) {
			case string:
				walkTasks(t, included, removal, used)
			case map[string]any:
				if file, ok := included["file"].(string); ok {
					walkTasks(t, file, removal, used)
				}
			}
		}
	}
}

func skipped(task map[string]any, removal bool) bool {
	return removal && strings.Contains(fmt.Sprint(task["when"]), "not (containercluster_install_agent_"+removalGuard)
}
