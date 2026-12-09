package libvirt

import (
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestALibvirtGuestNamesTheProviderHostItIsAbandonedBeside(t *testing.T) {
	t.Parallel()
	_, remote := remoteMachine(t)
	capability := MachineCapability{}
	if host, guest, err := capability.AbandonHost(remote); err != nil || !guest || host != "hypervisor" {
		t.Fatalf("remote guest host = %q, %v", host, err)
	}
	requests, err := MachineRequests(catalogOf(controller(), provider(), networkConfig(), guest("rhel-01")), "controller", testContext)
	if err != nil || len(requests) != 1 {
		t.Fatalf("requests = %d (%v)", len(requests), err)
	}
	local := projectionBlock(t, requests[0])
	if host, guest, err := capability.AbandonHost(local); err != nil || !guest || host != "" {
		t.Fatalf("controller guest host = %q, %v", host, err)
	}
	if loci := capability.Loci(local); len(loci) != 0 {
		t.Fatalf("a controller guest, whose abandonment always refuses, offers %+v", loci)
	}
	removal, err := capability.Relax(context.Background(), remote, lifecycle.Abandon, remote.Object)
	if err != nil || len(reconciliation.ConsumedBy(removal.Effects)) != 0 || len(removal.Effects) != 2 {
		t.Fatalf("abandonment = %+v, %v", removal, err)
	}
	for _, effect := range removal.Effects {
		onHost := effect.Location == reconciliation.RootOf("hypervisor")
		if onHost != (effect.Disposition.Kind == reconciliation.DispositionRetained && effect.Disposition.Reason == reconciliation.RetainedAbandonment) || !onHost && effect.Disposition.Kind != "" {
			t.Fatalf("an abandoned effect states the wrong disposition: %+v", effect)
		}
	}
	if _, err := capability.Relax(context.Background(), remote, lifecycle.Abandon, "hypervisor"); err == nil {
		t.Fatal("the guest step offered the abandonment of its host")
	}
}

func TestAProviderHostStepIsAbandonedWholeOnlyBesideItsRemoteHost(t *testing.T) {
	t.Parallel()
	remote := provider(field("libvirt", provider().Spec().Get("libvirt").With("machineRef", api.StringValue("hypervisor"))))
	hostBlock := func(catalog api.Catalog) reconciliation.Block {
		requests, err := HostRequests(catalog, "controller", testContext)
		if err != nil || len(requests) != 1 {
			t.Fatalf("requests = %d (%v)", len(requests), err)
		}
		canonical, err := requests[0].Canonical()
		if err != nil {
			t.Fatal(err)
		}
		return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: requests[0].Identity.Block, Kind: HostKind, Implementation: HostImplementation, Object: requests[0].Identity.Object, Request: canonical}}
	}
	capability := HostCapability{}
	if loci := capability.Loci(hostBlock(catalogOf(controller(), provider(), networkConfig(), guest("rhel-01")))); len(loci) != 0 {
		t.Fatalf("the controller's provider step offers %+v", loci)
	}
	block := hostBlock(catalogOf(controller(), remoteHost(), remote, networkConfig(), guest("rhel-01")))
	loci := capability.Loci(block)
	if len(loci) != 1 || loci[0].Machine != "hypervisor" || !loci[0].Whole || loci[0].GuardsOthers || len(loci[0].Methods) != 1 || loci[0].Methods[0] != lifecycle.Abandon {
		t.Fatalf("loci = %+v", loci)
	}
	removal, err := capability.Relax(context.Background(), block, lifecycle.Abandon, "hypervisor")
	if err != nil || len(reconciliation.ConsumedBy(removal.Effects)) != 0 || len(removal.Effects) == 0 {
		t.Fatalf("abandonment = %+v, %v", removal, err)
	}
	for _, effect := range removal.Effects {
		if effect.Disposition.Kind != reconciliation.DispositionRetained {
			t.Fatalf("an abandoned host effect is not retained: %+v", effect)
		}
	}
	if _, err := capability.Relax(context.Background(), block, lifecycle.Abandon, block.Object); err == nil {
		t.Fatal("the provider step offered the abandonment of its provider object")
	}
}
