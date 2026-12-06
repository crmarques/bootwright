package libvirt

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheLibvirtGuestRefusalOnlyStopsAContextMachineByItsDerivedDomain(t *testing.T) {
	execution := lifecycle.Execution{Context: "edge"}
	request := HostRequest{Identity: Identity{Object: "provider", Context: "edge"}}
	reasons := hostRefusals(execution, request, "destroy")
	refused := reasons["network-guests-running"].(lifecycle.DetailRefusal)
	result := diagnostics.Of(refused.WithDetail("network.internal:m.bootwright-edge-node-a:d.bootwright-edge-node-b:m.bootwright-foreign-node-c:d.stray:more"))[0]
	for _, want := range []string{
		"bootwright machine stop --context edge --name node-a",
		"stop or detach foreign domain bootwright-edge-node-b",
		"stop or detach foreign domain bootwright-foreign-node-c",
		"stop or detach foreign domain stray",
		"bootwright status --context edge",
	} {
		if !strings.Contains(result.Remediation, want) {
			t.Fatalf("missing %q in %q", want, result.Remediation)
		}
	}
	if strings.Count(result.Remediation, "bootwright machine stop") != 1 || !strings.Contains(result.Message, "network internal") {
		t.Fatal(result)
	}
}
