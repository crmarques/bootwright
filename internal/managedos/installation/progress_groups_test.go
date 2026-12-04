package installation

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// roleTasks is where the installation role's entry points live in the
// embedded collection.
const roleTasks = "collections/ansible_collections/bootwright/core/roles/managedos_install_anaconda/tasks/"

// Progress settles only the groups the role reports, against the groups the
// plan declares, so a declared group the role never reports leaves the block's
// count short and its phase shown under another group. Each entry point
// therefore reports every group its verb and removal shape declare, running
// and then ok, in the declared order, and no group they do not declare.
func TestTheRoleReportsEveryGroupThePlanDeclares(t *testing.T) {
	request, _ := onlyRequest(t, labCatalog(registeringProfile(), rhelEntitlement()))
	request.DiskEncryption = &DiskEncryption{}
	request.Update = &Update{}
	const power = "collections/ansible_collections/bootwright/core/roles/machine_power/tasks/"
	start, started := reportedGroups(t, power+"start.yml")
	stop, stopped := reportedGroups(t, power+"stop.yml")
	for _, shape := range []string{"", reconciliation.RecordedGuest, reconciliation.RecordedProbe} {
		verb, file := reconciliation.Destroy, "destroy.yml"
		if shape == "" {
			verb, file = reconciliation.Apply, "apply.yml"
		}
		var declared []string
		for _, group := range shapeGroups(request, shape, removalProbeWait) {
			declared = append(declared, group.ID)
		}
		if verb == reconciliation.Apply {
			declared = declared[:0]
			for _, group := range groups(verb, request) {
				declared = append(declared, group.ID)
			}
		}
		running, settled := reportedGroups(t, roleTasks+file)
		if verb == reconciliation.Destroy {
			other := map[string]string{reconciliation.RecordedGuest: "probe-guest", reconciliation.RecordedProbe: ""}[shape]
			running, settled = slices.DeleteFunc(running, func(group string) bool { return group == other }), slices.DeleteFunc(settled, func(group string) bool { return group == other })
			if shape == reconciliation.RecordedGuest {
				running, settled = append(slices.Clone(start), running...), append(slices.Clone(started), settled...)
			}
			running, settled = append(running, stop...), append(settled, stopped...)
		}
		if !slices.Equal(running, declared) {
			t.Errorf("%s %s reports groups running in the order %q, and the plan declares %q", file, shape, running, declared)
		}
		if !slices.Equal(settled, declared) {
			t.Errorf("%s %s reports groups ok in the order %q, and the plan declares %q", file, shape, settled, declared)
		}
	}
}

// reportedGroups lists, in task order with blocks opened, the groups a task
// file reports running and the groups it reports ok.
func reportedGroups(t *testing.T, path string) (running, settled []string) {
	t.Helper()
	data, ok := ansible.Assets()[path]
	if !ok {
		t.Fatalf("the embedded collection carries no %s", path)
	}
	var tasks []map[string]any
	if err := yaml.Unmarshal(data, &tasks); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var walk func([]map[string]any)
	walk = func(listed []map[string]any) {
		for _, task := range listed {
			report, ok := task["bootwright.core.managedos_install_protocol"].(map[string]any)
			if !ok {
				report, _ = task["bootwright.core.machine_power_protocol"].(map[string]any)
			}
			if report["phase"] == "group" {
				group, _ := report["group"].(string)
				switch report["status"] {
				case "running":
					running = append(running, group)
				case "ok":
					settled = append(settled, group)
				}
			}
			for _, section := range []string{"block", "rescue", "always"} {
				nested, _ := task[section].([]any)
				var opened []map[string]any
				for _, item := range nested {
					if child, ok := item.(map[string]any); ok {
						opened = append(opened, child)
					}
				}
				walk(opened)
			}
		}
	}
	walk(tasks)
	return running, settled
}
