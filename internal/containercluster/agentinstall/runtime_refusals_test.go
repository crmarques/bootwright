package agentinstall

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

func TestRuntimeRefusalsNameTheExactNodeAndRecovery(t *testing.T) {
	_, request, _ := onlyRequests(t, compactCatalog())
	refused := runtimeRefusals("lab", "bootwright apply --context lab --authorize data-loss", request)
	for _, reason := range []string{"media-missing", "private-delivery", "controller-read", "media-insert", "media-eject", "node-unreachable"} {
		reported := diagnostics.Of(refused[nodeRefusal(reason, 2)])
		if len(reported) != 1 || reported[0].Code != "openshift.node-refused" || reported[0].Object == nil || reported[0].Object.Name != request.Nodes[2].Machine || !strings.Contains(reported[0].Message, request.Nodes[2].Name) || !strings.Contains(reported[0].Message, request.Nodes[2].Address) || reported[0].Remediation == "" {
			t.Fatalf("%s: %+v", reason, reported)
		}
	}
}

func TestRootVolumeRefusalNamesOnlyTheNodeAndTheApply(t *testing.T) {
	_, request, _ := onlyRequests(t, compactCatalog())
	node := &request.Nodes[2]
	node.Physical = true
	node.Hardware = &Hardware{RootVolumeRef: &substrate.VolumeRef{StorageID: "raid-controller", VolumeID: "private-volume-id"}}
	execution := lifecycle.Execution{Context: "edge", Continuation: "bootwright apply --context edge --authorize data-loss=approved"}
	refusals := rootVolumeRefusals(execution, request)
	got := diagnostics.Of(refusals[nodeRefusal("root-volume-mismatch", 2)])
	if len(refusals) != 1 || len(got) != 1 || got[0].Code != "cluster.root-volume-mismatch" ||
		got[0].Object == nil || got[0].Object.Name != node.Machine || !strings.Contains(got[0].Message, node.Name) ||
		!strings.Contains(got[0].Remediation, "rebuild the cluster boot media") || !strings.HasSuffix(got[0].Remediation, execution.Continuation) ||
		strings.Contains(got[0].Message+got[0].Remediation, "private-volume-id") {
		t.Fatalf("root volume refusal = %+v", got)
	}
}

func TestAnExpiredPreflightRefusalAsksForRenewal(t *testing.T) {
	catalog, _ := preflightCatalog()
	_, request, _ := onlyRequests(t, catalog)
	refusals := preflightRefusals(request)
	expired := lifecycle.ProofExpired{}
	if len(refusals) != 2 || !errors.As(refusals[nodeRefusal("preflight-expired", 1)], &expired) || !slices.Equal(expired.Objects, []string{request.Nodes[1].Machine}) {
		t.Fatalf("preflight refusals = %v", refusals)
	}
	if got := diagnostics.Of(expired); len(got) != 1 || got[0].Object == nil || got[0].Object.Name != request.Nodes[1].Machine {
		t.Fatalf("the expiry names %+v", got)
	}
	if _, refused := refusals[nodeRefusal("preflight-expired", 2)]; refused {
		t.Fatal("a node without a Linux preflight has an expiry refusal")
	}
}

func TestPreBootVIPRefusalsNameEveryFrozenSlot(t *testing.T) {
	_, request, _ := onlyRequests(t, compactCatalog())
	command := "bootwright apply --context lab --authorize data-loss=approved"
	refusals := preBootRefusals("lab", command, request)
	if len(request.VIPs) != 3 {
		t.Fatalf("the install fixture needs all three slots: %+v", request.VIPs)
	}
	for _, vip := range request.VIPs {
		got := diagnostics.Of(refusals["vip-answered-"+vip.Slot])
		if len(got) != 1 || got[0].Code != "cluster.preboot-vip-refused" || got[0].Certainty != diagnostics.CertaintyPossible ||
			!strings.Contains(got[0].Message, request.Identity.Cluster+" "+vip.Slot+" VIP "+vip.Address) ||
			!strings.Contains(got[0].Remediation, "free the frozen VIP "+vip.Address) ||
			!strings.HasSuffix(got[0].Remediation, command) {
			t.Fatalf("VIP refusal for %+v = %+v", vip, got)
		}
	}
	if _, exists := refusals["vip-answered-other"]; exists {
		t.Fatal("a slot outside the frozen request has a refusal reason")
	}
}
