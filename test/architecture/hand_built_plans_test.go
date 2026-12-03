package architecture_test

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// handBuiltPlan matches a cmd/bootwright test that builds a whole plan itself:
// calling a capability's Plan, resolving requirements, ordering the controller
// stage or freezing an apply plan, instead of lifecycle.PlanOffline.
var handBuiltPlan = regexp.MustCompile(`reconciliation\.NewPlan\(reconciliation\.Apply|reconciliation\.ResolveRequirements|lifecycle\.DependOnController\(|\bcapability\.Plan\(`)

// handBuiltPlans are the cmd/bootwright tests that still build plans by hand,
// each with the number of hand-built steps it holds; a listing only shrinks as
// tests move to lifecycle.PlanOffline (audit 010 TG-W2).
var handBuiltPlans = map[string]int{
	"cmd/bootwright/additive_example_linux_amd64_test.go":         2,
	"cmd/bootwright/addon_example_linux_amd64_test.go":            3,
	"cmd/bootwright/addon_package_admission_linux_amd64_test.go":  1,
	"cmd/bootwright/block_identity_golden_linux_amd64_test.go":    2,
	"cmd/bootwright/capability_contract_test.go":                  5,
	"cmd/bootwright/ceph_completion_linux_amd64_test.go":          1,
	"cmd/bootwright/ceph_concurrency_linux_amd64_test.go":         2,
	"cmd/bootwright/ceph_matrix_linux_amd64_test.go":              2,
	"cmd/bootwright/ceph_provided_tiebreaker_linux_amd64_test.go": 3,
	"cmd/bootwright/claims_linux_amd64_test.go":                   2,
	"cmd/bootwright/controller_unsupported_linux_amd64_test.go":   1,
	"cmd/bootwright/description_policy_linux_amd64_test.go":       1,
	"cmd/bootwright/destroy_order_linux_amd64_test.go":            1,
	"cmd/bootwright/discovery_refinement_test.go":                 2,
	"cmd/bootwright/example_block_file_linux_amd64_test.go":       1,
	"cmd/bootwright/example_nfs_linux_amd64_test.go":              1,
	"cmd/bootwright/example_nvmeof_linux_amd64_test.go":           1,
	"cmd/bootwright/example_object_linux_amd64_test.go":           1,
	"cmd/bootwright/example_physical_ceph_linux_amd64_test.go":    1,
	"cmd/bootwright/example_pools_linux_amd64_test.go":            1,
	"cmd/bootwright/example_services_linux_amd64_test.go":         1,
	"cmd/bootwright/external_target_linux_amd64_test.go":          4,
	"cmd/bootwright/host_key_evidence_test.go":                    1,
	"cmd/bootwright/ingress_fixtures_linux_amd64_test.go":         2,
	"cmd/bootwright/lab_baremetal_delivery_test.go":               3,
	"cmd/bootwright/lab_baremetal_example_test.go":                1,
	"cmd/bootwright/lab_compact_example_test.go":                  2,
	"cmd/bootwright/lab_rhel_concurrency_linux_amd64_test.go":     2,
	"cmd/bootwright/lab_rhel_example_test.go":                     6,
	"cmd/bootwright/lab_rhel_session_test.go":                     1,
	"cmd/bootwright/lab_sno_example_test.go":                      2,
	"cmd/bootwright/lifecycle_exit_test.go":                       1,
	"cmd/bootwright/media_records_test.go":                        2,
	"cmd/bootwright/mirror_order_linux_amd64_test.go":             8,
	"cmd/bootwright/network_contract_linux_amd64_test.go":         2,
	"cmd/bootwright/object_user_handoff_linux_amd64_test.go":      1,
	"cmd/bootwright/physical_ceph_matrix_linux_amd64_test.go":     2,
	"cmd/bootwright/physical_ceph_retirement_linux_amd64_test.go": 1,
	"cmd/bootwright/request_templates_linux_amd64_test.go":        1,
	"cmd/bootwright/storage_resources_linux_amd64_test.go":        2,
	"cmd/bootwright/surviving_consumer_linux_amd64_test.go":       1,
	"cmd/bootwright/wiring_artifacts_linux_amd64_test.go":         2,
	"cmd/bootwright/wiring_discovery_linux_amd64_test.go":         3,
	"cmd/bootwright/wiring_enrollment_linux_amd64_test.go":        3,
	"cmd/bootwright/wiring_host_ports_test.go":                    2,
	"cmd/bootwright/wiring_managed_firewall_linux_amd64_test.go":  9,
}

// handBuiltPlanViolations compares the hand-built steps each test file holds
// with the listing: an unlisted file, a grown count and a stale count fail.
func handBuiltPlanViolations(sources map[string]string, listed map[string]int) []string {
	var violations []string
	for name, source := range sources {
		found, allowed := len(handBuiltPlan.FindAllString(source, -1)), listed[name]
		switch {
		case found > allowed:
			violations = append(violations, fmt.Sprintf("%s builds %d plan steps by hand, and handBuiltPlans allows %d; plan through lifecycle.PlanOffline", name, found, allowed))
		case found < allowed:
			violations = append(violations, fmt.Sprintf("%s builds %d plan steps by hand, and handBuiltPlans lists %d; lower the listing", name, found, allowed))
		}
	}
	for name := range listed {
		if _, found := sources[name]; !found {
			violations = append(violations, "handBuiltPlans lists "+name+", which is no cmd/bootwright test")
		}
	}
	slices.Sort(violations)
	return violations
}

// A cmd/bootwright test plans through lifecycle.PlanOffline, the entry the
// engine plans through, so a whole plan no test builds by hand can drift from
// the one apply freezes.
func TestNoNewCommandTestBuildsAPlanByHand(t *testing.T) {
	sources := map[string]string{}
	for _, name := range repositoryFiles(t) {
		if path.Dir(name) != "cmd/bootwright" || !strings.HasSuffix(name, "_test.go") {
			continue
		}
		content, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(content)
	}
	if len(sources) < 100 {
		t.Fatalf("the rule reads %d cmd/bootwright tests", len(sources))
	}
	for _, violation := range handBuiltPlanViolations(sources, handBuiltPlans) {
		t.Error(violation)
	}
}

func TestTheHandBuiltPlanRuleRejectsAPlantedPlan(t *testing.T) {
	planted := "plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)"
	sources := map[string]string{"cmd/bootwright/new_test.go": planted, "cmd/bootwright/listed_test.go": planted + "\n" + planted}
	got := handBuiltPlanViolations(sources, map[string]int{"cmd/bootwright/listed_test.go": 1, "cmd/bootwright/gone_test.go": 1})
	want := []string{
		"cmd/bootwright/listed_test.go builds 2 plan steps by hand, and handBuiltPlans allows 1; plan through lifecycle.PlanOffline",
		"cmd/bootwright/new_test.go builds 1 plan steps by hand, and handBuiltPlans allows 0; plan through lifecycle.PlanOffline",
		"handBuiltPlans lists cmd/bootwright/gone_test.go, which is no cmd/bootwright test",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("violations = %q, want %q", got, want)
	}
	if got := handBuiltPlanViolations(map[string]string{"cmd/bootwright/listed_test.go": "lifecycle.PlanOffline("}, map[string]int{"cmd/bootwright/listed_test.go": 1}); len(got) != 1 || !strings.Contains(got[0], "lower the listing") {
		t.Fatalf("a stale listing reports %q", got)
	}
}
