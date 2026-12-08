package agentinstall

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func renderRoleRefusal(t *testing.T, reasons map[string]error, reason, detail, code string) diagnostics.Diagnostic {
	t.Helper()
	named, ok := reasons[reason].(lifecycle.DetailRefusal)
	if !ok {
		t.Fatalf("%s has no renderer", reason)
	}
	got := diagnostics.Of(named.WithDetail(detail))
	if len(got) != 1 || got[0].Code != code || got[0].Object == nil || len(got[0].Exits) == 0 ||
		got[0].Recovery != got[0].Exits[0].Recovery() || got[0].Certainty == diagnostics.CertaintyNone {
		t.Fatalf("%s refusal = %+v", reason, got)
	}
	return got[0]
}

func TestInstallWaitReasonsNameTheNarrowerDestroyOnlyForVirtualNodes(t *testing.T) {
	_, request, _ := onlyRequests(t, compactCatalog())
	execution := lifecycle.Execution{Context: "edge", Continuation: "bootwright apply --context edge --authorize data-loss=approved"}
	prefix := "bootwright destroy --context edge --dry-run"
	floor := "--from-stage clusters --clusters " + request.Identity.Cluster
	for _, test := range []struct {
		physical bool
		kind     diagnostics.ExitKind
	}{
		{false, diagnostics.ExitStagedDestroy},
		{true, diagnostics.ExitDestroy},
	} {
		request.Nodes[0].Physical = test.physical
		for _, row := range []struct{ reason, detail, code string }{
			{"wait-host-error", "bootstrap-complete", "cluster.install-host-error"},
			{"wait-restore-refused", "before-boot", "cluster.install-restore-refused"},
			{"media-release-unproved", "rendezvous", "cluster.install-media-release-unproved"},
		} {
			got := renderRoleRefusal(t, waitRefusals(execution, request), row.reason, row.detail, row.code)
			if !slices.ContainsFunc(got.Exits, func(exit diagnostics.Exit) bool { return exit.Kind == test.kind }) ||
				!strings.Contains(got.Remediation, prefix) || strings.Contains(got.Remediation, floor) == test.physical ||
				!strings.Contains(got.Remediation, "bootwright apply --context edge --dry-run") ||
				strings.Contains(got.Remediation, execution.Continuation) {
				t.Fatalf("physical=%v: %+v", test.physical, got)
			}
		}
	}
	refused := renderRoleRefusal(t, waitRefusals(execution, request), "media-release-unproved", "unread", "cluster.install-media-release-unproved")
	if strings.Contains(refused.Remediation, "destroy") || !strings.Contains(refused.Remediation, "keep the boot media attached") ||
		!strings.HasSuffix(refused.Remediation, execution.Continuation) {
		t.Fatal(refused)
	}
}

func TestInstallWaitRendersFrozenBudgetsAndBoundedRegistration(t *testing.T) {
	_, request, _ := onlyRequests(t, compactCatalog())
	request.Budgets.BootstrapSeconds = 4710
	execution := lifecycle.Execution{Context: "edge", Continuation: "bootwright apply --context edge --authorize data-loss=approved"}
	got := renderRoleRefusal(t, waitRefusals(execution, request), "wait-stalled",
		"bootstrap-complete:restored:budget-ended:missing.1:node.0.insufficient.has-inventory.private-token:node.999.error:more",
		"cluster.install-stalled")
	for _, text := range []string{"4710-second budget", "bootstrap-complete", "unregistered nodes: " + request.Nodes[1].Name,
		request.Nodes[0].Name + " is insufficient with failing checks has-inventory", "additional registration details", "restored the installer's kubeconfig"} {
		if !strings.Contains(got.Message, text) {
			t.Fatalf("missing %q in %q", text, got.Message)
		}
	}
	if strings.Contains(got.Message, "private-token") || !strings.HasSuffix(got.Remediation, execution.Continuation) {
		t.Fatal(got)
	}
}

func TestMediaRefusalsPreserveTheWorkAreaAndBindCommandsToContext(t *testing.T) {
	media, _, _ := onlyRequests(t, compactCatalog())
	execution := lifecycle.Execution{Context: "edge", Continuation: "bootwright apply --context edge --authorize data-loss=approved"}
	apply := mediaRefusals(execution, media, "apply")
	held := renderRoleRefusal(t, apply, "media-held", "image-absent:inputs-changed:private-token", "cluster.media-held")
	if !strings.Contains(held.Message, "published image is missing") || !strings.Contains(held.Message, "frozen inputs changed") ||
		strings.Contains(held.Message, "private-token") || !strings.Contains(held.Remediation, "preserve the work area") ||
		!strings.Contains(held.Remediation, "bootwright destroy --context edge --dry-run") {
		t.Fatal(held)
	}
	build := renderRoleRefusal(t, apply, "build-refused", "", "cluster.media-build-refused")
	if !strings.Contains(build.Remediation, ".openshift_install.log") || !strings.Contains(build.Remediation, execution.Continuation) {
		t.Fatal(build)
	}
	observe := mediaRefusals(lifecycle.Execution{Context: "edge"}, media, "observe")
	foreign := renderRoleRefusal(t, observe, "media-foreign", "", "cluster.media-foreign")
	if _, unreadable := observe["keep-unreadable"]; len(observe) != 2 || !unreadable || !strings.Contains(foreign.Remediation, "preserve any kept administrator access") ||
		!strings.Contains(foreign.Remediation, "bootwright status --context edge") {
		t.Fatal(foreign)
	}
}

func TestInstallWaitDoesNotReportAReadItsReasonCannotProve(t *testing.T) {
	_, request, _ := onlyRequests(t, compactCatalog())
	reasons := waitRefusals(lifecycle.Execution{Context: "edge"}, request)
	for _, row := range []struct{ reason, detail, code string }{
		{"wait-unclassified", "bootstrap-complete:missing.0", "cluster.install-unclassified"},
		{"wait-stalled", "install-complete:missing.0", "cluster.install-stalled"},
		{"media-release-unproved", "unread:missing.0:restored", "cluster.install-media-release-unproved"},
	} {
		got := renderRoleRefusal(t, reasons, row.reason, row.detail, row.code)
		if strings.Contains(got.Message, request.Nodes[0].Name) || strings.Contains(got.Message, "restored") {
			t.Fatalf("inadmissible %s detail was rendered: %s", row.reason, got.Message)
		}
	}
	got := renderRoleRefusal(t, reasons, "media-release-unproved", "incomplete:missing.1:node.0.error", "cluster.install-media-release-unproved")
	if !strings.Contains(got.Message, "missing declared nodes: "+request.Nodes[1].Name) ||
		strings.Contains(got.Message, request.Nodes[0].Name) || strings.Contains(got.Remediation, "destroy") {
		t.Fatal(got)
	}
}
