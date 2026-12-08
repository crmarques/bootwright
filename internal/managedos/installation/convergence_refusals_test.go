package installation

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func convergenceDiagnostic(t *testing.T, execution lifecycle.Execution, request Request, reason, detail string) diagnostics.Diagnostic {
	t.Helper()
	renderer, ok := convergenceRefusals(execution, request)[reason].(lifecycle.DetailRefusal)
	if !ok {
		t.Fatalf("reason %s is not a named refusal with detail", reason)
	}
	items := diagnostics.Of(renderer.WithDetail(detail))
	if len(items) != 1 || items[0].Code != "install."+reason || items[0].Object == nil ||
		items[0].Object.Name != request.Identity.Object || items[0].Certainty == diagnostics.CertaintyNone ||
		len(items[0].Exits) == 0 || items[0].Recovery != items[0].Exits[0].Recovery() {
		t.Fatalf("%s diagnostic = %+v", reason, items)
	}
	return items[0]
}

func TestMarkerRefusalsNameTheActionWithItsExactContinuation(t *testing.T) {
	execution := lifecycle.Execution{Context: "edge", Continuation: "bootwright apply --context edge --authorize data-loss=approved"}
	request := Request{Identity: Identity{Object: "worker"}}
	for detail, message := range map[string]string{
		"installed": "network convergence did not begin", "registration": "registration did not begin",
		"update": "the update did not begin", "updated": "pinned host key after restarting",
		"booted": "marker of the earlier installation", "untrusted-sentinel": "marker and identity required",
	} {
		report := convergenceDiagnostic(t, execution, request, "marker-absent", detail)
		if !strings.Contains(report.Message, message) || strings.Contains(report.Message, "untrusted-sentinel") ||
			!strings.HasSuffix(report.Remediation, execution.Continuation) || report.Certainty != diagnostics.CertaintyUnproved {
			t.Fatalf("%s: %+v", detail, report)
		}
	}
}

func TestANetworkConvergenceRefusalNamesItsExit(t *testing.T) {
	const continuation = "bootwright apply --context edge --authorize data-loss=existing"
	execution := lifecycle.Execution{Context: "edge", Continuation: continuation}
	request := Request{Identity: Identity{Object: "worker"}, Address: "192.0.2.20",
		Network: Network{CheckpointSeconds: 300, DocumentPath: "/etc/bootwright/network.yml"}}
	request.Placement.Machine = "publisher"
	preview := "bootwright destroy --context edge --from-stage machines --dry-run"
	removal := "bootwright destroy --context edge --from-stage machines"
	authorization := " --authorize data-loss=" + lifecycle.DigestPlaceholder
	apply := "bootwright apply --context edge"

	for _, row := range []struct {
		name              string
		physical, erase   bool
		removalCorrection string
		applyCorrection   string
		impact            string
	}{
		{"virtual", false, false, removal + authorization, apply, "deletes Machine/worker's virtual disks"},
		{"retained physical", true, false, removal, apply + authorization, "keeps Machine/worker's installed system"},
		{"erased physical", true, true, removal + authorization, apply + authorization, "overwrites the declared disks of Machine/worker"},
	} {
		t.Run(row.name, func(t *testing.T) {
			request.Target.Physical, request.EraseOnRemoval = row.physical, row.erase
			for _, reason := range []string{"network-not-applicable", "network-cut-off", "network-differs"} {
				report := convergenceDiagnostic(t, execution, request, reason, "")
				if report.Exits[0].Kind != diagnostics.ExitStagedDestroy ||
					!slices.Equal(report.Exits[0].Args, []string{"--from-stage", "machines"}) ||
					!strings.HasPrefix(report.Remediation, "first run "+preview) ||
					!strings.Contains(report.Remediation, "takes back every Machine in the context and everything built on them") ||
					!strings.Contains(report.Remediation, "satisfy the power prerequisites in the preview") ||
					!strings.Contains(report.Remediation, "run "+row.removalCorrection+" with the authorizations required by that preview") ||
					!strings.Contains(report.Remediation, row.impact) ||
					!strings.Contains(report.Remediation, "review bootwright apply --context edge --dry-run") ||
					!strings.HasSuffix(report.Remediation, "run "+row.applyCorrection+" with the authorizations required by the new apply preview") {
					t.Fatalf("%s: %+v", reason, report)
				}
				if reason == "network-cut-off" && !strings.Contains(report.Remediation, "192.0.2.20 stays reachable from Machine/publisher") {
					t.Fatal(report)
				}
			}
		})
	}

	for _, reason := range []string{"network-rollback-refused", "network-uncommitted", "network-no-checkpoint"} {
		report := convergenceDiagnostic(t, execution, request, reason, "")
		if report.Exits[0].Kind != diagnostics.ExitRepeat ||
			!strings.HasPrefix(report.Remediation, "run "+continuation) || !strings.Contains(report.Remediation, preview) {
			t.Fatalf("%s: %+v", reason, report)
		}
	}
	if report := convergenceDiagnostic(t, execution, request, "network-refused", "write"); len(report.Exits) != 1 ||
		report.Remediation != "run "+continuation {
		t.Fatal(report)
	}
	drift := convergenceDiagnostic(t, execution, request, "network-drifted", "2")
	if drift.Exits[0].Kind != diagnostics.ExitFixTarget || !strings.Contains(drift.Message, "earlier attempt proved") ||
		!strings.Contains(drift.Message, "2 differences") ||
		!strings.Contains(drift.Remediation, "nmstatectl apply /etc/bootwright/network.yml") ||
		!strings.Contains(drift.Remediation, continuation) || !strings.Contains(drift.Remediation, preview) {
		t.Fatal(drift)
	}
}

func TestConvergenceRefusalsRenderOnlyKnownDetailAndFrozenBudgets(t *testing.T) {
	execution := lifecycle.Execution{Context: "edge"}
	request := Request{Identity: Identity{Object: "worker"}, Address: "192.0.2.20", Network: Network{CheckpointSeconds: 300},
		Budgets: Budgets{NetworkApply: Budget{Attempts: 24, DelaySeconds: 5}, NetworkReconnect: Budget{Attempts: 12, DelaySeconds: 5}, Reboot: Budget{Attempts: 60, DelaySeconds: 10}}}
	request.Placement.Machine = "publisher"
	for _, row := range []struct {
		reason, detail, message, remedy string
	}{
		{"network-still-running", "before-change", "120 seconds", "bootwright apply --context edge"},
		{"network-still-running", "after-reconnect", "180 seconds", "bootwright apply --context edge"},
		{"network-unanswered", "after-change", "192.0.2.20 did not answer within 390 seconds", "from Machine/publisher"},
		{"network-unanswered", "after-restart", "192.0.2.20 did not answer within 600 seconds", "from Machine/publisher"},
		{"update-restart-unanswered", "wait-ssh", "within 450 seconds", "from Machine/publisher"},
		{"network-differs", "untrusted-sentinel", "differs from its declaration", "--dry-run"},
		{"tooling-not-installed", "untrusted-sentinel", "lacks tools", "--stage controller"},
	} {
		report := convergenceDiagnostic(t, execution, request, row.reason, row.detail)
		if !strings.Contains(report.Message, row.message) || !strings.Contains(report.Remediation, row.remedy) ||
			strings.Contains(report.Message+report.Remediation, "untrusted-sentinel") {
			t.Fatalf("%s: %+v", row.reason, report)
		}
	}
	report := convergenceDiagnostic(t, execution, request, "network-unreadable", "running-read")
	if report.Certainty != diagnostics.CertaintyUnproved || len(report.Exits) != 1 || report.Exits[0].Kind != diagnostics.ExitRepeat ||
		report.Remediation != "run bootwright apply --context edge" {
		t.Fatal(report)
	}
}
