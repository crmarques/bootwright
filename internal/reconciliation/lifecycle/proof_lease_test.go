package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// D12c-F01: east's Linux preflight and west's installation become ready
// together and share no key. The preflight holds east's installation keys from
// its start and keeps them for that installation, so west's installation, which
// shares the install key, never starts between east's proof and its consumer.
func TestALinuxPreflightKeepsItsInstallationsKeysUntilItStarts(t *testing.T) {
	t.Parallel()
	west := dependent("cluster-install-west", "cluster-media-west", "cluster-media-east")
	east := dependent("cluster-install-east", "preflight-east")
	west.Exclusive, east.Exclusive = []string{"container-cluster-install"}, []string{"container-cluster-install"}
	h := scheduled(t, 4, definition("cluster-media-west"), definition("cluster-media-east"), dependent("preflight-east", "cluster-media-east"), west, east)
	h.capability.lessors = []string{"preflight-east"}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	calls := h.capability.calls
	preflight, eastInstall, westInstall := slices.Index(calls, "apply:preflight-east"), slices.Index(calls, "apply:cluster-install-east"), slices.Index(calls, "apply:cluster-install-west")
	if preflight < 0 || eastInstall < 0 || westInstall < 0 || !(preflight < eastInstall && eastInstall < westInstall) {
		t.Fatalf("blocks started as %v, want west's installation after east's preflight and installation", calls)
	}
}

// Each Agent node has its own preflight, and every one of them shares a media
// key with the installation they all lead to. The first preflight's lease does
// not keep the next one from starting, so the installation is never stranded.
func TestPreflightsOfOneInstallationEachStartUnderTheLease(t *testing.T) {
	t.Parallel()
	preflight := func(id string) reconciliation.BlockDefinition {
		value := dependent(id, "cluster-media-east")
		value.Exclusive = []string{"controller-media"}
		return value
	}
	west := dependent("cluster-install-west", "cluster-media-west", "cluster-media-east")
	east := dependent("cluster-install-east", "preflight-one", "preflight-two")
	west.Exclusive, east.Exclusive = []string{"container-cluster-install"}, []string{"container-cluster-install", "controller-media"}
	h := scheduled(t, 4, definition("cluster-media-west"), definition("cluster-media-east"), preflight("preflight-one"), preflight("preflight-two"), west, east)
	h.capability.lessors = []string{"preflight-one", "preflight-two"}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	calls := h.capability.calls
	eastInstall, westInstall := slices.Index(calls, "apply:cluster-install-east"), slices.Index(calls, "apply:cluster-install-west")
	if len(calls) != 6 || eastInstall < 0 || westInstall < eastInstall {
		t.Fatalf("blocks started as %v, want every block once and west's installation after east's", calls)
	}
}
